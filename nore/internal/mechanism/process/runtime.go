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
	creating  map[string]*poolCreation
	retiring  map[string]*workerPool
	logger    *slog.Logger
	closed    bool
	closeDone chan struct{}
	closeErr  error
}

// poolCreation is a per-identity startup reservation. Generation-pin
// acquisition may perform filesystem or cross-process locking and must never
// run while Provider.mu is held. The reservation prevents duplicate pools.
type poolCreation struct {
	done   chan struct{}
	cancel context.CancelFunc
	err    error
	// retry tells waiters that the reservation owner cancelled its own
	// context; live waiters should retry acquisition with their own context.
	retry bool
}

// New returns a process provider ready to manage capability runtime workers.
func New(logger *slog.Logger) *Provider {
	if logger == nil {
		logger = slog.Default()
	}
	return &Provider{
		pools:     make(map[string]*workerPool),
		creating:  make(map[string]*poolCreation),
		retiring:  make(map[string]*workerPool),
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
	if ctx == nil {
		ctx = context.Background()
	}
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
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, fmt.Errorf("process runtime provider is closed")
		}
		instance, err := newLegacyInstance(spec, r.logger)
		r.mu.Unlock()
		return instance, err
	case capabilityrt.ProtocolV1:
		maxWorkers := spec.MaxWorkers
		if maxWorkers <= 0 {
			maxWorkers = defaultMaxWorkers
		}
		key := instanceKey(spec.Type, spec.Version, spec.Digest)

		for {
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
				// The pool has closed admission but may still own live worker
				// processes or containment handles. Keep its identity retired
				// until shutdownDone closes; a replacement must not overlap it.
				delete(r.pools, key)
				if r.retiring[key] == nil {
					r.retiring[key] = existing
				}
			}
			if retiring := r.retiring[key]; retiring != nil {
				r.mu.Unlock()
				select {
				case <-retiring.shutdownDone:
					// A completed shutdown can still have failed to terminate a
					// worker or release containment. Do not treat completion as
					// permission to overlap that uncertain pool with a replacement.
					if retiring.shutdownErr != nil {
						return nil, fmt.Errorf("capability runtime %s: previous worker pool shutdown failed; refusing replacement: %w", spec.Type, retiring.shutdownErr)
					}
					r.mu.Lock()
					if r.retiring[key] == retiring {
						delete(r.retiring, key)
					}
					r.mu.Unlock()
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if creating := r.creating[key]; creating != nil {
				r.mu.Unlock()
				select {
				case <-creating.done:
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if creating.err != nil {
						// The caller that owned the reservation may cancel its
						// request while another caller is waiting. That cancellation
						// must not fail an otherwise-live waiter: let it compete to
						// create the pool with its own context.
						if creating.retry {
							continue
						}
						return nil, creating.err
					}
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			acquireCtx, cancelAcquire := context.WithCancel(ctx)
			creating := &poolCreation{done: make(chan struct{}), cancel: cancelAcquire}
			r.creating[key] = creating
			r.mu.Unlock()

			var generationPin io.Closer
			var acquireErr error
			if spec.AcquireGenerationPin != nil {
				generationPin, acquireErr = spec.AcquireGenerationPin(acquireCtx)
			}
			if acquireErr == nil {
				acquireErr = acquireCtx.Err()
			}
			// Capture retry eligibility before cleanup can block. A caller that
			// cancels after an independent acquisition failure must not turn that
			// failure into a retryable creator cancellation for other waiters.
			retryWaiters := acquireErr != nil && ctx.Err() != nil && errors.Is(acquireErr, ctx.Err())
			cancelAcquire()
			if acquireErr != nil && generationPin != nil {
				if closeErr := generationPin.Close(); closeErr != nil {
					// A failed rollback is not safe to retry: the old generation
					// pin remains retained and the acquisition failure must be
					// surfaced to every waiter on this reservation.
					retryWaiters = false
					retainWorkerGenerationPin(generationPin)
					acquireErr = errors.Join(acquireErr, fmt.Errorf("release generation pin after failed pool creation: %w", closeErr))
				}
				generationPin = nil
			}

			var pool *workerPool
			if acquireErr == nil {
				pool = newWorkerPool(spec, protocol, maxWorkers,
					r.logger.With("capability_runtime", spec.Type, "version", spec.Version, "digest", spec.Digest),
					generationPin)
				pool.onShutdown = func() {
					r.mu.Lock()
					if r.pools[key] == pool {
						delete(r.pools, key)
					}
					// onShutdown runs at teardown initiation, not completion.
					// Publish the retirement barrier before releasing the provider
					// lock so concurrent Start calls cannot overlap pool lifetimes.
					if r.retiring[key] == nil {
						r.retiring[key] = pool
					}
					r.mu.Unlock()
					// Retire the barrier after completion even if this runtime
					// identity is never started again. Start may also remove it
					// first; the identity check makes both paths race-safe.
					go func(retired *workerPool) {
						<-retired.shutdownDone
						// Keep failed retirements indexed as a fail-closed tombstone.
						// A future Start must not mistake unresolved cleanup for a
						// reusable runtime identity.
						if retired.shutdownErr != nil {
							return
						}
						r.mu.Lock()
						if r.retiring[key] == retired {
							delete(r.retiring, key)
						}
						r.mu.Unlock()
					}(pool)
				}
			}

			r.mu.Lock()
			if r.closed {
				closedErr := fmt.Errorf("process runtime provider is closed")
				if acquireErr != nil {
					acquireErr = errors.Join(closedErr, acquireErr)
				} else {
					acquireErr = closedErr
				}
			}
			// Treat this check under the provider lock as the publication
			// boundary. A caller cancelled while the pin was being acquired or
			// the pool was being constructed must release the pin, not publish
			// a pool that its initiating Start can no longer own.
			if acquireErr == nil {
				acquireErr = ctx.Err()
			}
			if acquireErr == nil {
				r.pools[key] = pool
			}
			r.mu.Unlock()

			// Keep the reservation visible until every acquired pin has either
			// transferred to a published pool or been released. Provider.Close
			// joins this reservation before reporting completion.
			if acquireErr != nil && generationPin != nil {
				if closeErr := generationPin.Close(); closeErr != nil {
					// The rejected pool's pin could not be released, so waiters
					// must not start another acquisition as if rollback succeeded.
					retryWaiters = false
					retainWorkerGenerationPin(generationPin)
					acquireErr = errors.Join(acquireErr, fmt.Errorf("release generation pin after rejected pool creation: %w", closeErr))
				}
			}

			r.mu.Lock()
			delete(r.creating, key)
			creating.err = acquireErr
			creating.retry = retryWaiters
			close(creating.done)
			r.mu.Unlock()

			if acquireErr != nil {
				return nil, acquireErr
			}
			return newWorkerPoolInstance(pool), nil
		}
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
	if !r.closed {
		// Closing is terminal. Remove the pools from the index before
		// launching teardown so a concurrent Start cannot escape this pass.
		r.closed = true
		pools := make([]*workerPool, 0, len(r.pools))
		for _, p := range r.pools {
			pools = append(pools, p)
		}
		creations := make([]*poolCreation, 0, len(r.creating))
		for _, creation := range r.creating {
			creations = append(creations, creation)
		}
		// Pools removed from the active index may still be completing a
		// final-holder shutdown. Provider.Close must join those retirements
		// too, or it can report completion while old workers remain alive.
		retirements := make([]*workerPool, 0, len(r.retiring))
		for _, retirement := range r.retiring {
			retirements = append(retirements, retirement)
		}
		r.pools = make(map[string]*workerPool)
		for _, creation := range creations {
			creation.cancel()
		}
		go r.shutdownPools(ctx, pools, creations, retirements)
	}
	done := r.closeDone
	r.mu.Unlock()

	select {
	case <-done:
		r.mu.RLock()
		err := r.closeErr
		r.mu.RUnlock()
		return err
	case <-ctx.Done():
		select {
		case <-done:
			r.mu.RLock()
			err := r.closeErr
			r.mu.RUnlock()
			return err
		default:
			return ctx.Err()
		}
	}
}

// shutdownPools waits for the actual completion of every pool teardown. It
// does not confuse a caller timing out while waiting with teardown completing.
func (r *Provider) shutdownPools(ctx context.Context, pools []*workerPool, creations []*poolCreation, retirements []*workerPool) {
	// Start existing pool teardown immediately; a blocked pin acquisition for
	// another identity must not delay shutdown of already-published workers.
	done := make([]<-chan struct{}, 0, len(pools))
	for _, pool := range pools {
		done = append(done, pool.beginShutdown(ctx))
	}
	// A Start reservation remains responsible for releasing a pin acquired
	// after provider closure. Do not publish Close completion until it exits.
	for _, creation := range creations {
		<-creation.done
	}
	for _, completed := range done {
		<-completed
	}
	var shutdownErrs []error
	// Join pools whose final instance already initiated shutdown and whose
	// active-index entry was removed before Provider.Close acquired the lock.
	for _, retired := range retirements {
		<-retired.shutdownDone
		if retired.shutdownErr != nil {
			shutdownErrs = append(shutdownErrs, retired.shutdownErr)
		}
	}

	for _, pool := range pools {
		if pool.shutdownErr != nil {
			shutdownErrs = append(shutdownErrs, pool.shutdownErr)
		}
	}
	if len(shutdownErrs) > 0 {
		r.closeErr = fmt.Errorf("close process runtime: %w", errors.Join(shutdownErrs...))
	}
	close(r.closeDone)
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
