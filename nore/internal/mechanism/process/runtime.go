// Package process implements the first-party process provider: the provider.Provider
// that hosts capability runtimes as OS child processes.
//
// Two transports are supported, selected by the capability runtime's declared protocol:
//
//   - neuron/capability-runtime-v1 (canonical): the capability runtime process speaks gRPC
//     over a Unix domain socket (see packages/executor-sdks/golang). The provider
//     maintains a pool of long-lived worker processes, leasing requests to
//     available workers. This provides warm runtimes, connection reuse,
//     bounded concurrency, health checking, and graceful shutdown.
//   - neuron/capability-runtime-v1-json (legacy): the capability runtime speaks the one-shot
//     stdin/stdout JSON protocol. Each execution spawns a fresh process,
//     feeds it the JSON request on stdin, and reads the JSON response from
//     stdout. This is the transport used by WASI capability runtimes and by process
//     capability runtimes that predate the gRPC protocol.
//
// The protocol negotiation happens during the Initialize handshake for gRPC
// workers: the runtime sends the protocol version and capability runtime identity, and
// the capability runtime responds with its supported version and capabilities.
//
// The process provider hosts Capability Runtime artifacts directly in the N.O.R.E.
// address space as child processes and is a trusted first-party built-in.
package process

import (
	"context"
	"errors"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"github.com/neuron-runtime/neuron/shared/types/provider"
	"github.com/neuron-runtime/neuron/shared/version"
)

const (
	// defaultMaxWorkers is the default maximum number of concurrent gRPC
	// worker processes per capability runtime type when the manifest does not specify
	// maxWorkers.
	defaultMaxWorkers = 1

	// defaultShutdownTimeout is the maximum time to wait for graceful
	// shutdown before forcefully killing a worker process.
	defaultShutdownTimeout = 10 * time.Second

	// defaultStartTimeout is the maximum time to wait for a worker to
	// signal readiness and complete the Initialize handshake.
	defaultStartTimeout = 30 * time.Second
)

// Provider hosts capability runtime processes and manages their lifecycle. It
// implements provider.Provider and declares the "process" runtime kind.
type Provider struct {
	mu        sync.RWMutex
	pools     map[string]*workerPool
	logger    *slog.Logger
	closed    bool
	closeDone chan struct{}
	closeErr  error
}

// New returns a process provider ready to manage capability runtime workers.
func New(logger *slog.Logger) *Provider {
	if logger == nil {
		logger = slog.Default()
	}
	return &Provider{
		pools:     make(map[string]*workerPool),
		logger:    logger,
		closeDone: make(chan struct{}),
	}
}

// Descriptor identifies this provider and the runtime kinds and invocation
// protocols it supports. The process provider runs on the host platform, so it
// declares no platform constraint.
func (r *Provider) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		Name:                       capabilityrt.RuntimeKindProcess,
		Version:                    version.String(),
		ProtocolVersion:            provider.ProtocolVersion,
		RuntimeKinds:               []string{capabilityrt.RuntimeKindProcess},
		CapabilityRuntimeProtocols: []string{capabilityrt.ProtocolV1, capabilityrt.ProtocolJSONV1},
	}
}

// Start launches a capability runtime instance backed by a pool of long-lived
// worker processes. The pool is created lazily on the first request. Start
// rejects new instances after Provider.Close begins.
func (r *Provider) Start(ctx context.Context, spec provider.Spec) (provider.Instance, error) {
	if spec.Entrypoint == "" {
		return nil, fmt.Errorf("capability runtime %s: no entrypoint", spec.Type)
	}
	if _, err := os.Stat(spec.Entrypoint); err != nil {
		return nil, fmt.Errorf("capability runtime %s: entrypoint %s: %w", spec.Type, spec.Entrypoint, err)
	}

	protocol := spec.Protocol
	if protocol == "" {
		protocol = capabilityrt.ProtocolV1
	}

	switch protocol {
	case capabilityrt.ProtocolJSONV1:
		// Legacy stdin/stdout JSON transport: each execution spawns a fresh
		// process. This is the transport used by WASI capability runtimes and by
		// process capability runtimes that predate the gRPC protocol.
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, fmt.Errorf("process runtime provider is closed")
		}
		instance, err := newLegacyInstance(spec, r.logger)
		r.mu.Unlock()
		return instance, err
	case capabilityrt.ProtocolV1:
		// Canonical gRPC transport over Unix domain sockets with a pool of
		// long-lived worker processes.
		maxWorkers := spec.MaxWorkers
		if maxWorkers <= 0 {
			maxWorkers = defaultMaxWorkers
		}

		key := instanceKey(spec.Type, spec.Version, spec.Digest)

		// Pools are shared by immutable capability runtime identity (type, version, digest) so that every instance
		// of an assembly reuses the same warm workers instead of paying process
		// startup per instance. Sharing makes the pool's lifetime a joint
		// responsibility: it is refcounted by its holders and torn down only
		// when the last holder releases it. Replacing or closing the pool
		// outright here would terminate workers that other live instances are
		// still executing on.
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, fmt.Errorf("process runtime provider is closed")
		}
		if existing, ok := r.pools[key]; ok {
			if existing.tryAcquire() {
				r.mu.Unlock()
				return newWorkerPoolInstance(existing), nil
			}
			// The final holder may have begun shutdown before its onShutdown
			// callback removes the pool from this index. Replace the stale entry
			// now; the old callback checks identity and cannot delete this pool.
			delete(r.pools, key)
		}
		var generationPin io.Closer
		if spec.AcquireGenerationPin != nil {
			pin, err := spec.AcquireGenerationPin(ctx)
			if err != nil {
				r.mu.Unlock()
				return nil, fmt.Errorf("capability runtime %s: acquire worker-pool generation pin: %w", spec.Type, err)
			}
			generationPin = pin
		}
		pool := newWorkerPool(spec, protocol, maxWorkers,
			r.logger.With("capability_runtime", spec.Type, "version", spec.Version, "digest", spec.Digest),
			generationPin)
		// Deregister the pool when it tears down, so the next Start for this
		// capability runtime builds a fresh pool instead of receiving a closed
		// one whose workers are already gone. The identity check matters: a
		// teardown racing a later Start must not evict the newer pool.
		pool.onShutdown = func() {
			r.mu.Lock()
			if r.pools[key] == pool {
				delete(r.pools, key)
			}
			r.mu.Unlock()
		}
		r.pools[key] = pool
		r.mu.Unlock()

		return newWorkerPoolInstance(pool), nil
	default:
		return nil, fmt.Errorf("capability runtime %s: unsupported protocol %q (supported: %q, %q)",
			spec.Type, protocol, capabilityrt.ProtocolV1, capabilityrt.ProtocolJSONV1)
	}
}

// Close is terminal and shuts down every pool this provider manages, regardless
// of how many holders each pool has. Concurrent callers join the same shutdown.
// Per-instance teardown goes through provider.Instance.Close and only releases
// one holder; it does not reopen the provider.
func (r *Provider) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.Lock()
	if r.closed {
		done := r.closeDone
		r.mu.Unlock()
		select {
		case <-done:
			return r.closeErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Closing is terminal. Mark the provider closed before removing its pools
	// from the index so a concurrent Start cannot create a pool that escapes
	// this shutdown pass.
	r.closed = true
	done := r.closeDone
	pools := make([]*workerPool, 0, len(r.pools))
	for _, p := range r.pools {
		pools = append(pools, p)
	}
	r.pools = make(map[string]*workerPool)
	r.mu.Unlock()

	// Pools are independent lifecycle domains. Shut them down concurrently so
	// one unresponsive Executor cannot serialize the shutdown budget for every
	// other Executor hosted by this provider.
	var shutdowns sync.WaitGroup
	errs := make(chan error, len(pools))
	for _, pool := range pools {
		shutdowns.Add(1)
		go func(pool *workerPool) {
			defer shutdowns.Done()
			if err := pool.shutdown(ctx); err != nil {
				errs <- err
			}
		}(pool)
	}
	shutdowns.Wait()
	close(errs)

	var shutdownErrs []error
	for err := range errs {
		shutdownErrs = append(shutdownErrs, err)
	}
	if len(shutdownErrs) > 0 {
		r.closeErr = fmt.Errorf("close process runtime: %w", errors.Join(shutdownErrs...))
	}
	close(done)
	return r.closeErr
}

func instanceKey(typ, version, digest string) string {
	return typ + "\x00" + version + "\x00" + digest
}

// resolveEntrypoint returns the absolute entrypoint for a frozen capability runtime,
// handling both manifest-relative and absolute paths.
func resolveEntrypoint(rootDir, entrypoint string) string {
	if filepath.IsAbs(entrypoint) {
		return entrypoint
	}
	return filepath.Join(rootDir, filepath.FromSlash(entrypoint))
}
