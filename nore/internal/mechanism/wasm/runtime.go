// Package wasm implements the first-party WASM provider: the provider.Provider
// that hosts capability runtimes as WebAssembly modules using wazero, the
// pure-Go WASI runtime. It speaks the same stdin/stdout JSON protocol as process
// capability runtimes: a WASI command that reads a JSON Request from stdin and
// writes a JSON Response to stdout works identically when run as a native process
// or as a WASM module.
//
// Why not gRPC: WASI preview1 has no socket interface, so a gRPC server
// cannot run inside a WASI module. The stdin/stdout JSON protocol is the
// natural transport for WASM capability runtimes. The provider.Provider
// interface abstracts this difference: callers see the same Execute/Health/Close
// contract regardless of whether the provider is process or wasm.
//
// Each execution instantiates a fresh sandboxed module from a shared,
// precompiled module cached per entrypoint. Concurrent executions are safe
// and never serialize on the compile cache: instantiating from a compiled
// module is guarded by the wazero runtime, and each execution owns its own
// module instance with its own stdin/stdout buffers.
package wasm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"github.com/neuron-runtime/neuron/shared/types/provider"
	"github.com/neuron-runtime/neuron/shared/version"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	// defaultTimeout bounds every execution when the caller context has no
	// deadline. A runaway pure-compute WASI module is interrupted by wazero's
	// WithCloseOnContextDone.
	defaultTimeout = 10 * time.Minute
	// compileTimeout bounds the compilation of a capability runtime module.
	//
	// Compilation is deliberately bounded by its own, generous budget rather
	// than by the per-execution deadline. It is cold-start work performed once
	// per module and shared by every instance, and on a large module it can take
	// seconds. If it ran under the execution deadline, a caller that configured
	// a short execution timeout could never make a first call succeed, because
	// the budget would be consumed compiling before the module ever ran.
	compileTimeout = 2 * time.Minute
)

// sharedRuntime is created once per process and reused by every instance.
// It owns the wazero. (compilation engine and WASI host function
// bridge) plus an in-memory cache of compiled modules keyed by the frozen
// entrypoint path.
//
// Why shared: a wazero. holds the compiled-code engine and the module
// registry. Creating one per instance wastes memory and, with the compiler
// engine, recompiles native code. Compiled modules are immutable and safe to
// instantiate concurrently, so executions never serialize on this structure:
// each execution instantiates its own sandboxed module from the cached
// CompiledModule against the shared runtime.
//
// WithCloseOnContextDone makes wazero insert periodic checks so that an
// in-flight function call is interrupted (and its module closed) when the
// context passed to Call is canceled or reaches its deadline. This is how a
// runaway pure-compute WASI module gets killed cleanly on timeout.
var sharedProcessRuntime = sync.OnceValues(func() (*wasmRuntime, error) {
	rt := wazero.NewRuntimeWithConfig(
		context.Background(),
		wazero.NewRuntimeConfig().WithCloseOnContextDone(true),
	)
	if _, err := wasi_snapshot_preview1.Instantiate(context.Background(), rt); err != nil {
		_ = rt.Close(context.Background())
		return nil, fmt.Errorf("instantiate wasi: %w", err)
	}
	return &wasmRuntime{rt: rt, compiled: map[string]wazero.CompiledModule{}}, nil
})

// wasmRuntime is the process-wide wazero runtime and compiled-module cache.
type moduleCompile struct {
	done   chan struct{}
	module wazero.CompiledModule
	err    error
}

type wasmRuntime struct {
	rt wazero.Runtime

	mu           sync.RWMutex // guards compiled modules, compilation and lifecycle
	compiled     map[string]wazero.CompiledModule
	compiledInfo map[string]os.FileInfo
	compiledHash map[string][32]byte
	compiling    map[string]*moduleCompile
	retired      []wazero.CompiledModule

	// closeMu coordinates shutdown attempts without making callers wait
	// on a mutex that cannot observe their own cancellation context.
	closeMu      sync.Mutex
	closeRunning bool
	closeDone    chan struct{}
	active       int
	closing      bool
	closed       bool
	drained      chan struct{}
	drainClosed  bool
}

// beginOperation admits work while the process-wide runtime is live. Shutdown
// closes admission before waiting, so no new compile or execution can race the
// final runtime teardown.
func (w *wasmRuntime) beginOperation() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closing || w.closed {
		return errors.New("WASI runtime is closing or closed")
	}
	w.active++
	return nil
}

// endOperation releases an admitted operation and wakes shutdown when the
// final active operation has left the runtime.
func (w *wasmRuntime) endOperation() {
	w.mu.Lock()
	if w.active == 1 && len(w.retired) > 0 {
		// Keep this operation admitted while retired compiled modules are
		// closed. Shutdown must not close the Wazero runtime concurrently.
		retired := w.retired
		w.retired = nil
		w.mu.Unlock()

		var failed []wazero.CompiledModule
		for _, mod := range retired {
			if err := mod.Close(context.Background()); err != nil {
				failed = append(failed, mod)
			}
		}

		w.mu.Lock()
		w.retired = append(w.retired, failed...)
	}
	w.active--
	if w.closing && w.active == 0 && !w.drainClosed {
		close(w.drained)
		w.drainClosed = true
	}
	w.mu.Unlock()
}

// retireCachedModule removes a stale artifact from future lookups and defers
// closing its compiled code until all operations that could have obtained it
// have drained. The cache identity check prevents a stale observer from
// retiring a newer compilation installed by another caller.
func (w *wasmRuntime) retireCachedModule(entrypoint string, expected wazero.CompiledModule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if current, ok := w.compiled[entrypoint]; !ok || current != expected {
		return
	}
	delete(w.compiled, entrypoint)
	delete(w.compiledInfo, entrypoint)
	delete(w.compiledHash, entrypoint)
	w.retired = append(w.retired, expected)
}

// compiledModule returns the compiled module for a frozen entrypoint path,
// compiling and caching it on first use. Concurrent callers for the same
// entrypoint join one in-flight compilation instead of allocating duplicate
// compiler work. A waiter can cancel independently; cancellation of the caller
// that leads compilation causes active waiters to retry with their own context.
func (w *wasmRuntime) compiledModule(ctx context.Context, entrypoint string, maxBytes ...int64) (wazero.CompiledModule, error) {
	var moduleLimit int64
	if len(maxBytes) > 0 {
		moduleLimit = maxBytes[0]
	}
	retriedArtifactChange := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		// Warm-cache lookups remain concurrent. Only a cache miss needs the
		// exclusive lock used to elect one compilation leader per entrypoint.
		w.mu.RLock()
		mod, ok := w.compiled[entrypoint]
		info := w.compiledInfo[entrypoint]
		digest := w.compiledHash[entrypoint]
		w.mu.RUnlock()
		if ok {
			current, err := os.Stat(entrypoint)
			if err != nil {
				w.retireCachedModule(entrypoint, mod)
				return nil, fmt.Errorf("stat cached WASI module %s: %w", entrypoint, err)
			}
			if !sameModuleFile(info, current) || verifyFrozenModuleDigest(entrypoint, info, digest) != nil {
				w.retireCachedModule(entrypoint, mod)
				return nil, fmt.Errorf("%w: WASI module entrypoint %s changed after compilation; frozen module artifacts must not be modified", errModuleArtifactChanged, entrypoint)
			}
			if err := enforceModuleSizeLimit(entrypoint, current.Size(), moduleLimit); err != nil {
				return nil, err
			}
			return mod, nil
		}

		w.mu.Lock()
		// Another caller may have populated the cache after the read-locked
		// miss and before this caller acquired the write lock.
		if mod, ok := w.compiled[entrypoint]; ok {
			info := w.compiledInfo[entrypoint]
			digest := w.compiledHash[entrypoint]
			w.mu.Unlock()
			current, err := os.Stat(entrypoint)
			if err != nil {
				w.retireCachedModule(entrypoint, mod)
				return nil, fmt.Errorf("stat cached WASI module %s: %w", entrypoint, err)
			}
			if !sameModuleFile(info, current) || verifyFrozenModuleDigest(entrypoint, info, digest) != nil {
				w.retireCachedModule(entrypoint, mod)
				return nil, fmt.Errorf("%w: WASI module entrypoint %s changed after compilation; frozen module artifacts must not be modified", errModuleArtifactChanged, entrypoint)
			}
			if err := enforceModuleSizeLimit(entrypoint, current.Size(), moduleLimit); err != nil {
				return nil, err
			}
			return mod, nil
		}
		if call, ok := w.compiling[entrypoint]; ok {
			w.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-call.done:
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if errors.Is(call.err, context.Canceled) || errors.Is(call.err, context.DeadlineExceeded) {
					// The leader's context ended. A live waiter should get its
					// own chance to compile rather than inherit that cancellation.
					continue
				}
				if call.err != nil {
					// A module-size rejection is specific to the leader's
					// instance policy. A waiter may have a different ceiling,
					// so it must retry and evaluate its own policy.
					if errors.Is(call.err, errModuleSizeLimit) {
						continue
					}
					// The leader may have compiled an artifact that was replaced
					// before publication. Give each waiter one fresh snapshot
					// attempt against the path's current artifact; do not make a
					// changing path cause an unbounded retry loop.
					if errors.Is(call.err, errModuleArtifactChanged) && !retriedArtifactChange {
						retriedArtifactChange = true
						continue
					}
					return nil, call.err
				}
				// Re-enter the cache path rather than returning the leader's
				// module directly. Each waiter must enforce its own artifact
				// ceiling, including when the leader had no ceiling configured.
				continue
			}
		}

		if w.compiling == nil {
			w.compiling = make(map[string]*moduleCompile)
		}
		call := &moduleCompile{done: make(chan struct{})}
		w.compiling[entrypoint] = call
		w.mu.Unlock()

		bin, afterRead, err := readFrozenModule(entrypoint, moduleLimit)
		if err == nil {
			err = ctx.Err()
		}
		var compiled wazero.CompiledModule
		if err == nil {
			compiled, err = w.rt.CompileModule(ctx, bin)
		}
		// Compilation can take long enough for an artifact to be replaced after
		// the read. Never cache bytecode under a path that now names another file.
		if err == nil {
			err = verifyFrozenModule(entrypoint, afterRead, bin)
		}
		var cleanupErr error
		if err != nil && compiled != nil {
			cleanupErr = compiled.Close(context.Background())
			err = errors.Join(err, cleanupErr)
		}

		w.mu.Lock()
		// A failed close still owns a live compiled-module resource. Retain
		// its handle so operation drain or provider shutdown can retry cleanup
		// instead of losing the only reference to it.
		if cleanupErr != nil {
			w.retired = append(w.retired, compiled)
		}
		if err == nil {
			if w.compiled == nil {
				w.compiled = make(map[string]wazero.CompiledModule)
			}
			if w.compiledInfo == nil {
				w.compiledInfo = make(map[string]os.FileInfo)
			}
			if w.compiledHash == nil {
				w.compiledHash = make(map[string][32]byte)
			}
			w.compiled[entrypoint] = compiled
			w.compiledInfo[entrypoint] = afterRead
			w.compiledHash[entrypoint] = sha256.Sum256(bin)
		}
		call.module = compiled
		call.err = err
		delete(w.compiling, entrypoint)
		close(call.done)
		w.mu.Unlock()
		return compiled, err
	}
}

// readFrozenModule reads from one open file descriptor and verifies that the
// entrypoint still names that file after the read. This avoids a stat/read
// pathname race and prevents a replacement from being compiled under the
// original path's cache identity.
func readFrozenModule(entrypoint string, maxBytes ...int64) ([]byte, os.FileInfo, error) {
	var moduleLimit int64
	if len(maxBytes) > 0 {
		moduleLimit = maxBytes[0]
	}
	file, err := os.Open(entrypoint)
	if err != nil {
		return nil, nil, fmt.Errorf("open WASI module %s: %w", entrypoint, err)
	}
	before, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("stat opened WASI module %s: %w", entrypoint, err)
	}
	if !before.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, fmt.Errorf("WASI module entrypoint %s is not a regular file", entrypoint)
	}
	if err := enforceModuleSizeLimit(entrypoint, before.Size(), moduleLimit); err != nil {
		_ = file.Close()
		return nil, nil, err
	}

	bin, readErr := readModuleBytes(file, entrypoint, moduleLimit)
	afterRead, statErr := file.Stat()
	closeErr := file.Close()
	if err := errors.Join(readErr, statErr, closeErr); err != nil {
		return nil, nil, fmt.Errorf("read WASI module %s: %w", entrypoint, err)
	}
	if !sameModuleFile(before, afterRead) {
		return nil, nil, fmt.Errorf("%w: WASI module entrypoint %s changed while being read", errModuleArtifactChanged, entrypoint)
	}
	current, err := os.Stat(entrypoint)
	if err != nil {
		return nil, nil, errors.Join(errModuleArtifactChanged, fmt.Errorf("stat WASI module path %s after read: %w", entrypoint, err))
	}
	if !sameModuleFile(afterRead, current) {
		return nil, nil, fmt.Errorf("%w: WASI module entrypoint %s was replaced while being read", errModuleArtifactChanged, entrypoint)
	}
	return bin, afterRead, nil
}

// verifyFrozenModule reopens the entrypoint after compilation and verifies
// both its filesystem identity and content. Metadata alone is insufficient:
// an in-place rewrite can preserve the inode, size, and modification time
// while changing the bytes that the compiler consumed.
func verifyFrozenModule(entrypoint string, expectedInfo os.FileInfo, expectedBytes []byte) error {
	return verifyFrozenModuleDigest(entrypoint, expectedInfo, sha256.Sum256(expectedBytes))
}

// verifyFrozenModuleDigest verifies a cached artifact against the digest of
// the exact bytes originally compiled. It streams at most one byte beyond the
// expected length, detecting both content changes and appended data.
func verifyFrozenModuleDigest(entrypoint string, expectedInfo os.FileInfo, expectedDigest [32]byte) error {
	file, err := os.Open(entrypoint)
	if err != nil {
		return errors.Join(errModuleArtifactChanged, fmt.Errorf("open WASI module %s after compilation: %w", entrypoint, err))
	}
	before, statErr := file.Stat()
	if statErr != nil {
		_ = file.Close()
		return errors.Join(errModuleArtifactChanged, fmt.Errorf("stat WASI module %s after compilation: %w", entrypoint, statErr))
	}
	if !sameModuleFile(expectedInfo, before) {
		_ = file.Close()
		return fmt.Errorf("%w: WASI module entrypoint %s changed while being compiled", errModuleArtifactChanged, entrypoint)
	}
	digest := sha256.New()
	_, readErr := io.Copy(digest, io.LimitReader(file, expectedInfo.Size()+1))
	after, afterErr := file.Stat()
	closeErr := file.Close()
	if err := errors.Join(readErr, afterErr, closeErr); err != nil {
		return errors.Join(errModuleArtifactChanged, fmt.Errorf("verify WASI module %s after compilation: %w", entrypoint, err))
	}
	current, pathErr := os.Stat(entrypoint)
	if pathErr != nil {
		return errors.Join(errModuleArtifactChanged, fmt.Errorf("stat WASI module path %s after compilation: %w", entrypoint, pathErr))
	}
	if !sameModuleFile(before, after) || !sameModuleFile(after, current) {
		return fmt.Errorf("%w: WASI module entrypoint %s changed while being compiled", errModuleArtifactChanged, entrypoint)
	}
	if !bytes.Equal(digest.Sum(nil), expectedDigest[:]) {
		return fmt.Errorf("%w: WASI module entrypoint %s contents changed while being compiled", errModuleArtifactChanged, entrypoint)
	}
	return nil
}

// sameModuleFile compares the filesystem identity and version metadata used to
// bind a compiled module to its frozen artifact. Size and modification time
// detect in-place rewrites; SameFile detects atomic replacement at the path.
// readModuleBytes enforces the configured ceiling while reading, not only
// from the initial file size. This also bounds memory if an artifact grows
// after the descriptor's initial Stat call.
func readModuleBytes(file io.Reader, entrypoint string, limit int64) ([]byte, error) {
	if limit <= 0 || limit == int64(^uint64(0)>>1) {
		return io.ReadAll(file)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, enforceModuleSizeLimit(entrypoint, int64(len(data)), limit)
	}
	return data, nil
}

var errModuleSizeLimit = errors.New("WASI module exceeds configured module size limit")
var errModuleArtifactChanged = errors.New("WASI module artifact changed during compilation")

func enforceModuleSizeLimit(entrypoint string, size, limit int64) error {
	if limit > 0 && size > limit {
		return fmt.Errorf("%w: %s is at least %d bytes; configured module limit is %d bytes", errModuleSizeLimit, entrypoint, size, limit)
	}
	return nil
}

func sameModuleFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// hasCompiled reports whether an entrypoint is already present in the shared
// compiled-module cache. It is used only for opt-in profiling.
func (w *wasmRuntime) hasCompiled(entrypoint string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	_, ok := w.compiled[entrypoint]
	return ok
}

// close prevents new operations, waits for admitted Start, Health and Execute
// calls to drain, then releases compiled modules and the runtime. A canceled
// wait leaves admission closed so a later shutdown attempt can finish teardown.
func (w *wasmRuntime) close(ctx context.Context) error {
	for {
		w.closeMu.Lock()
		if w.closeRunning {
			done := w.closeDone
			w.closeMu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-done:
				// The previous attempt may have timed out or failed while
				// releasing resources. Re-check state and, if still needed,
				// become the next shutdown owner.
				continue
			}
		}
		w.closeRunning = true
		done := make(chan struct{})
		w.closeDone = done
		w.closeMu.Unlock()

		err := w.closeAttempt(ctx)

		w.closeMu.Lock()
		w.closeRunning = false
		w.closeDone = nil
		close(done)
		w.closeMu.Unlock()
		return err
	}
}

// closeAttempt is executed by exactly one shutdown caller at a time. The
// coordination mutex is not held while draining or closing Wazero resources,
// allowing concurrent callers to observe their own contexts.
func (w *wasmRuntime) closeAttempt(ctx context.Context) error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	if !w.closing {
		w.closing = true
		w.drained = make(chan struct{})
		if w.active == 0 {
			close(w.drained)
			w.drainClosed = true
		}
	}
	drained := w.drained
	w.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-drained:
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	var closeErrs []error
	failedRetired := make([]wazero.CompiledModule, 0, len(w.retired))
	for _, mod := range w.retired {
		if err := mod.Close(ctx); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("close retired compiled module: %w", err))
			failedRetired = append(failedRetired, mod)
		}
	}
	w.retired = failedRetired
	for key, mod := range w.compiled {
		if err := mod.Close(ctx); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("close compiled module %s: %w", key, err))
			continue
		}
		delete(w.compiled, key)
		delete(w.compiledInfo, key)
		delete(w.compiledHash, key)
	}
	if err := w.rt.Close(ctx); err != nil {
		closeErrs = append(closeErrs, fmt.Errorf("close WASI runtime: %w", err))
	} else {
		// A successful runtime close releases any compiled modules whose
		// individual Close call failed. If runtime close also fails, retain
		// those handles so a later shutdown attempt can retry them.
		clear(w.compiled)
		clear(w.compiledInfo)
		clear(w.compiledHash)
		w.retired = nil
		w.closed = true
	}
	return errors.Join(closeErrs...)
}

// Provider hosts WASM capability runtime modules. It implements
// provider.Provider and declares the "wasm" runtime kind.
type Provider struct {
	shared *wasmRuntime
}

// New returns a WASM provider using the process-global wazero runtime.
func New() (*Provider, error) {
	rt, err := sharedProcessRuntime()
	if err != nil {
		return nil, err
	}
	return &Provider{shared: rt}, nil
}

// Descriptor identifies this provider and the runtime kinds and invocation
// protocols it supports. A WASI module is portable, so the provider declares the
// portable "wasm32-wasi" platform rather than the host platform, and it supports
// only the stdin/stdout JSON protocol because WASI preview1 has no sockets.
func (r *Provider) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		Name:                       capabilityrt.RuntimeKindWasm,
		Version:                    version.String(),
		ProtocolVersion:            provider.ProtocolVersion,
		RuntimeKinds:               []string{capabilityrt.RuntimeKindWasm},
		CapabilityRuntimeProtocols: []string{capabilityrt.ProtocolJSONV1},
		Platforms:                  []string{capabilityrt.PlatformWasm},
	}
}

// Start validates the frozen capability runtime and returns an Instance ready for
// execution. The module is compiled lazily on first Execute (warm start),
// but the entrypoint existence is checked here so Start fails fast when
// the artifact is missing or invalid.
func (r *Provider) Start(ctx context.Context, spec provider.Spec) (provider.Instance, error) {
	if err := r.shared.beginOperation(); err != nil {
		return nil, fmt.Errorf("capability runtime %s: %w", spec.Type, err)
	}
	defer r.shared.endOperation()

	if spec.Entrypoint == "" {
		return nil, fmt.Errorf("capability runtime %s: no entrypoint", spec.Type)
	}
	limits, err := parseOutputLimits(spec.Config)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: output limits: %w", spec.Type, err)
	}
	requestLimit, err := parseRequestLimit(spec.Config)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: request limits: %w", spec.Type, err)
	}
	moduleLimit, err := parseModuleLimit(spec.Config)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: module limits: %w", spec.Type, err)
	}
	executionLimit, err := parseExecutionLimit(spec.Config)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: execution limits: %w", spec.Type, err)
	}
	executionTimeout, err := parseExecutionTimeout(spec.Config)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: execution limits: %w", spec.Type, err)
	}
	if executionTimeout == 0 {
		executionTimeout = defaultTimeout
	}
	executionWaiterLimit, err := parseExecutionWaiterLimit(spec.Config)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: execution limits: %w", spec.Type, err)
	}
	if executionWaiterLimit > 0 && executionLimit == 0 {
		return nil, fmt.Errorf("capability runtime %s: execution_limits.max_waiters requires max_concurrent", spec.Type)
	}
	if _, err := os.Stat(spec.Entrypoint); err != nil {
		return nil, fmt.Errorf("capability runtime %s: entrypoint %s: %w", spec.Type, spec.Entrypoint, err)
	}

	// A WASI module always speaks the stdin/stdout JSON protocol; it cannot run
	// a gRPC server because WASI preview1 has no sockets.
	protocol := spec.Protocol
	if protocol == "" {
		protocol = capabilityrt.ProtocolJSONV1
	}
	if protocol != capabilityrt.ProtocolJSONV1 {
		return nil, fmt.Errorf("capability runtime %s: unsupported WASM protocol %q", spec.Type, protocol)
	}

	return &instance{
		type_:              spec.Type,
		version:            spec.Version,
		entrypoint:         spec.Entrypoint,
		protocol:           protocol,
		rootDir:            spec.RootDir,
		runtime:            r,
		timeout:            executionTimeout,
		outputLimits:       limits,
		requestLimit:       requestLimit,
		moduleLimit:        moduleLimit,
		executionAdmission: newExecutionAdmission(executionLimit, executionWaiterLimit),
	}, nil
}

// Close releases the shared compiled-module cache and the process-global wazero
// runtime.
//
// This is process-wide and irreversible: the runtime is created once via
// sync.OnceValues, so closing it permanently disables the WASM provider for
// every instance in the process. Shutdown rejects new Start, Health and Execute
// operations, waits for admitted operations to finish (bounded by ctx), then
// tears down the shared runtime. It is not a per-instance teardown, and callers
// must not use it to release one instance.
func (r *Provider) Close(ctx context.Context) error {
	return r.shared.close(ctx)
}

// outputLimits are optional host-owned capture ceilings. A zero value means
// no ceiling was supplied; this preserves existing behavior until V1 policy
// approves defaults. Limits affect retained host output, not guest execution.
type outputLimits struct {
	stdoutBytes   int64
	stderrBytes   int64
	combinedBytes int64
}

// parseOutputLimits reads provider-specific host configuration. The nested
// output_limits object accepts stdout_bytes, stderr_bytes and combined_bytes
// as positive integral byte counts. Unknown keys are rejected to catch typos.
func parseOutputLimits(config map[string]any) (outputLimits, error) {
	var limits outputLimits
	if len(config) == 0 {
		return limits, nil
	}
	raw, ok := config["output_limits"]
	if !ok {
		return limits, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return limits, fmt.Errorf("output_limits must be an object")
	}
	for key, value := range values {
		limit, err := parsePositiveByteLimit(value)
		if err != nil {
			return limits, fmt.Errorf("%s: %w", key, err)
		}
		switch key {
		case "stdout_bytes":
			limits.stdoutBytes = limit
		case "stderr_bytes":
			limits.stderrBytes = limit
		case "combined_bytes":
			limits.combinedBytes = limit
		default:
			return limits, fmt.Errorf("unknown output limit %q", key)
		}
	}
	return limits, nil
}

// parseRequestLimit reads the optional host-owned serialized request ceiling.
// The request is encoded before compilation or module instantiation so rejected
// payloads cannot consume compiler work or guest resources.
func parseRequestLimit(config map[string]any) (int64, error) {
	if len(config) == 0 {
		return 0, nil
	}
	raw, ok := config["request_limits"]
	if !ok {
		return 0, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("request_limits must be an object")
	}
	var limit int64
	for key, value := range values {
		if key != "max_bytes" {
			return 0, fmt.Errorf("unknown request limit %q", key)
		}
		parsed, err := parsePositiveByteLimit(value)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", key, err)
		}
		limit = parsed
	}
	return limit, nil
}

// parseExecutionLimit reads an optional per-instance concurrent execution
// ceiling. It limits simultaneous guest invocations, not queued callers.
func parseExecutionLimit(config map[string]any) (int, error) {
	if len(config) == 0 {
		return 0, nil
	}
	raw, ok := config["execution_limits"]
	if !ok {
		return 0, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("execution_limits must be an object")
	}
	var limit int64
	for key, value := range values {
		if key == "max_waiters" || key == "timeout_ms" {
			continue // parsed separately so each setting has its own validation.
		}
		if key != "max_concurrent" {
			return 0, fmt.Errorf("unknown execution limit %q", key)
		}
		parsed, err := parsePositiveByteLimit(value)
		if err != nil {
			return 0, fmt.Errorf("%s: must be a positive integer: %w", key, err)
		}
		limit = parsed
	}
	maxInt := int64(int(^uint(0) >> 1))
	if limit > maxInt {
		return 0, fmt.Errorf("max_concurrent exceeds the platform capacity")
	}
	return int(limit), nil
}

// parseExecutionWaiterLimit reads the optional bound on callers queued
// behind max_concurrent. Omission preserves the existing unbounded wait queue.
func parseExecutionWaiterLimit(config map[string]any) (int, error) {
	raw, ok := config["execution_limits"]
	if !ok {
		return 0, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("execution_limits must be an object")
	}
	value, ok := values["max_waiters"]
	if !ok {
		return 0, nil
	}
	limit, err := parsePositiveByteLimit(value)
	if err != nil {
		return 0, fmt.Errorf("max_waiters: must be a positive integer: %w", err)
	}
	maxInt := int64(int(^uint(0) >> 1))
	if limit > maxInt {
		return 0, fmt.Errorf("max_waiters exceeds the platform capacity")
	}
	return int(limit), nil
}

// parseExecutionTimeout reads an optional per-instance guest execution
// timeout in milliseconds. Omission preserves the provider's existing timeout.
func parseExecutionTimeout(config map[string]any) (time.Duration, error) {
	raw, ok := config["execution_limits"]
	if !ok {
		return 0, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("execution_limits must be an object")
	}
	value, ok := values["timeout_ms"]
	if !ok {
		return 0, nil
	}
	milliseconds, err := parsePositiveByteLimit(value)
	if err != nil {
		return 0, fmt.Errorf("timeout_ms: must be a positive integer: %w", err)
	}
	maxMilliseconds := int64(^uint64(0)>>1) / int64(time.Millisecond)
	if milliseconds > maxMilliseconds {
		return 0, fmt.Errorf("timeout_ms exceeds the maximum representable duration")
	}
	return time.Duration(milliseconds) * time.Millisecond, nil
}

var errExecutionAdmissionClosed = errors.New("WASI capability runtime instance is closed")

type executionWaiter struct {
	ready   chan struct{}
	granted bool
	err     error
}

type executionAdmission struct {
	limit       int
	maxWaiters  int
	active      int
	waiting     int
	queue       []*executionWaiter
	closing     bool
	closed      bool
	drained     chan struct{}
	drainClosed bool
	mu          sync.Mutex
}

func newExecutionAdmission(limit int, waiterLimits ...int) *executionAdmission {
	var maxWaiters int
	if len(waiterLimits) > 0 {
		maxWaiters = waiterLimits[0]
	}
	return &executionAdmission{limit: limit, maxWaiters: maxWaiters}
}

// dispatchLocked transfers available slots directly to the oldest queued
// callers. A granted waiter already owns an active slot before it is woken.
func (a *executionAdmission) dispatchLocked() {
	if a.closing || a.limit <= 0 {
		return
	}
	for a.active < a.limit && len(a.queue) > 0 {
		waiter := a.queue[0]
		a.queue[0] = nil
		a.queue = a.queue[1:]
		a.waiting--
		a.active++
		waiter.granted = true
		close(waiter.ready)
	}
}

// acquire uses FIFO handoff so newly arriving calls cannot repeatedly bypass
// callers already queued. Cancellation removes an ungranted waiter or returns
// a slot if cancellation races with an already granted handoff.
func (a *executionAdmission) acquire(ctx context.Context) error {
	if a == nil {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	if a.closing || a.closed {
		a.mu.Unlock()
		return errExecutionAdmissionClosed
	}
	if a.limit <= 0 || (a.active < a.limit && len(a.queue) == 0) {
		a.active++
		a.mu.Unlock()
		if err := ctx.Err(); err != nil {
			a.release()
			return err
		}
		return nil
	}
	if a.maxWaiters > 0 && a.waiting >= a.maxWaiters {
		a.mu.Unlock()
		return errors.New("WASI execution admission queue is full")
	}
	waiter := &executionWaiter{ready: make(chan struct{})}
	a.queue = append(a.queue, waiter)
	a.waiting++
	a.mu.Unlock()

	select {
	case <-waiter.ready:
	case <-ctx.Done():
	}
	a.mu.Lock()
	if !waiter.granted {
		for n, queued := range a.queue {
			if queued == waiter {
				copy(a.queue[n:], a.queue[n+1:])
				a.queue[len(a.queue)-1] = nil
				a.queue = a.queue[:len(a.queue)-1]
				a.waiting--
				break
			}
		}
		waiterErr := waiter.err
		a.mu.Unlock()
		if waiterErr != nil {
			return waiterErr
		}
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		a.active--
		a.dispatchLocked()
		a.signalDrainedLocked()
		a.mu.Unlock()
		return err
	}
	a.mu.Unlock()
	return nil
}

func (a *executionAdmission) release() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.active--
	a.dispatchLocked()
	a.signalDrainedLocked()
	a.mu.Unlock()
}

func (a *executionAdmission) signalDrainedLocked() {
	if a.closing && a.active == 0 && !a.drainClosed {
		close(a.drained)
		a.drainClosed = true
	}
}

// close permanently stops admission, rejects queued callers, and waits for
// operations that already own a slot. A canceled wait leaves the instance
// closed to new work; a later Close call can finish draining it.
func (a *executionAdmission) close(ctx context.Context) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	if !a.closing {
		a.closing = true
		a.drained = make(chan struct{})
		for _, waiter := range a.queue {
			waiter.err = errExecutionAdmissionClosed
			close(waiter.ready)
		}
		a.queue = nil
		a.waiting = 0
		a.signalDrainedLocked()
	}
	drained := a.drained
	a.mu.Unlock()

	// Prefer an already-canceled caller context deterministically, even when
	// the drain channel is also ready. Admission remains closed so Close can
	// be retried with a live context.
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-drained:
		a.mu.Lock()
		a.closed = true
		a.mu.Unlock()
		return nil
	}
}

// parseModuleLimit reads the optional host-owned WASI artifact size ceiling.
// It is enforced before reading bytes, including when a compiled artifact is cached.
func parseModuleLimit(config map[string]any) (int64, error) {
	if len(config) == 0 {
		return 0, nil
	}
	raw, ok := config["module_limits"]
	if !ok {
		return 0, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("module_limits must be an object")
	}
	var limit int64
	for key, value := range values {
		if key != "max_bytes" {
			return 0, fmt.Errorf("unknown module limit %q", key)
		}
		parsed, err := parsePositiveByteLimit(value)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", key, err)
		}
		limit = parsed
	}
	return limit, nil
}

func parsePositiveByteLimit(value any) (int64, error) {
	switch n := value.(type) {
	case int:
		if n > 0 {
			return int64(n), nil
		}
	case int64:
		if n > 0 {
			return n, nil
		}
	case uint:
		if n > 0 && uint64(n) <= uint64(^uint64(0)>>1) {
			return int64(n), nil
		}
	case uint64:
		if n > 0 && n <= uint64(^uint64(0)>>1) {
			return int64(n), nil
		}
	case float64:
		if n >= 1 && n < float64(int64(^uint64(0)>>1)) && n == float64(int64(n)) {
			return int64(n), nil
		}
	}
	return 0, fmt.Errorf("must be a positive integral byte count")
}

// outputBudget coordinates a single retained-byte ceiling across stdout and
// stderr. It is separate from each stream's local ceiling because both streams
// can independently remain below their limits while exceeding the aggregate.
type outputBudget struct {
	limit    int64
	used     int64
	overflow bool
	mu       sync.Mutex
}

func (b *outputBudget) reserve(requested int) int {
	if b == nil || b.limit == 0 {
		return requested
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.used
	kept := requested
	if remaining <= 0 {
		kept = 0
	} else if int64(kept) > remaining {
		kept = int(remaining)
	}
	b.used += int64(kept)
	if kept < requested {
		b.overflow = true
	}
	return kept
}

func (b *outputBudget) exceeded() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.overflow
}

// outputCapture retains at most its stream limit and the shared aggregate
// budget while continuing to report writes as successful. Draining prevents
// guest-side short writes from changing execution semantics. Zero limits
// preserve the legacy unbounded behavior.
type outputCapture struct {
	buffer   bytes.Buffer
	limit    int64
	budget   *outputBudget
	overflow bool
	mu       sync.Mutex
}

func newOutputCapture(limit int64, budgets ...*outputBudget) *outputCapture {
	var budget *outputBudget
	if len(budgets) > 0 {
		budget = budgets[0]
	}
	return &outputCapture{limit: limit, budget: budget}
}

func (w *outputCapture) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	keep := len(p)
	if w.limit > 0 {
		remaining := w.limit - int64(w.buffer.Len())
		if remaining <= 0 {
			keep = 0
		} else if int64(keep) > remaining {
			keep = int(remaining)
		}
		if keep < len(p) {
			w.overflow = true
		}
	}
	if w.budget != nil {
		aggregateKeep := w.budget.reserve(keep)
		if aggregateKeep < keep {
			keep = aggregateKeep
		}
	}
	if keep > 0 {
		if _, err := w.buffer.Write(p[:keep]); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *outputCapture) Len() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.Len()
}

func (w *outputCapture) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.String()
}

func (w *outputCapture) Bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buffer.Bytes()...)
}

func (w *outputCapture) Overflow() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.overflow
}

// instance implements provider.Instance for WASM capability runtimes. Each Execute
// instantiates a fresh sandboxed module from the shared compiled module,
// feeds it the JSON request on stdin, and collects the JSON response from
// stdout. Compiled-module ownership stays exclusively in wasmRuntime so
// concurrent Health and Execute calls do not race on an instance-local cache.
type instance struct {
	type_              string
	version            string
	entrypoint         string
	protocol           string
	rootDir            string
	runtime            *Provider
	timeout            time.Duration
	outputLimits       outputLimits
	requestLimit       int64
	moduleLimit        int64
	executionAdmission *executionAdmission
}

// executionProfile contains opt-in measurements for the internal CI workload
// profiler. It is deliberately not part of the provider or Executor protocol API.
type executionProfile struct {
	ModuleBytes                     int64  `json:"module_bytes"`
	RequestBytes                    int64  `json:"request_bytes"`
	StdoutBytes                     int64  `json:"stdout_bytes"`
	StderrBytes                     int64  `json:"stderr_bytes"`
	InitialLinearMemoryBytes        uint64 `json:"initial_linear_memory_bytes"`
	SampledPeakLinearMemoryBytes    uint64 `json:"sampled_peak_linear_memory_bytes"`
	LinearMemorySampleIntervalNanos int64  `json:"linear_memory_sample_interval_ns"`
	CompileDurationNanos            int64  `json:"compile_duration_ns"`
	ExecutionDurationNanos          int64  `json:"execution_duration_ns"`
	CompileCacheHit                 bool   `json:"compile_cache_hit"`
}

// Execute instantiates a fresh module from the shared compiled module, feeds
// it the protocol request, and returns the parsed response output.
func (i *instance) Execute(ctx context.Context, req *capabilityrt.Request) (*capabilityrt.Response, error) {
	return i.execute(ctx, req, nil)
}

// executeWithProfile runs the same execution path as Execute while collecting
// opt-in CI measurements. The sampler is absent from normal Execute calls.
func (i *instance) executeWithProfile(ctx context.Context, req *capabilityrt.Request) (*capabilityrt.Response, executionProfile, error) {
	var profile executionProfile
	resp, err := i.execute(ctx, req, &profile)
	return resp, profile, err
}

func (i *instance) execute(ctx context.Context, req *capabilityrt.Request, profile *executionProfile) (response *capabilityrt.Response, retErr error) {
	if err := i.executionAdmission.acquire(ctx); err != nil {
		return nil, fmt.Errorf("capability runtime %s: waiting for execution admission: %w", i.type_, err)
	}
	defer i.executionAdmission.release()

	if err := i.runtime.shared.beginOperation(); err != nil {
		return nil, fmt.Errorf("capability runtime %s: %w", i.type_, err)
	}
	defer i.runtime.shared.endOperation()

	if req == nil {
		req = &capabilityrt.Request{}
	}
	if profile != nil {
		if info, err := os.Stat(i.entrypoint); err == nil {
			profile.ModuleBytes = info.Size()
		}
		profile.CompileCacheHit = i.runtime.shared.hasCompiled(i.entrypoint)
	}

	// timeout bounds how long the module may run. It is the smaller of the
	// instance's configured budget and whatever the caller left on its own
	// deadline, so a caller can always shorten an execution but never extend it.
	timeout := i.timeout
	hostTimeoutApplies := true
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
			hostTimeoutApplies = false
		}
	}

	stdin, err := encodeRequest(req)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: encode request: %w", i.type_, err)
	}
	if i.requestLimit > 0 && int64(len(stdin)) > i.requestLimit {
		return nil, fmt.Errorf("capability runtime %s: serialized request is %d bytes; configured limit is %d bytes", i.type_, len(stdin), i.requestLimit)
	}
	if profile != nil {
		profile.RequestBytes = int64(len(stdin))
	}

	outputBudget := &outputBudget{limit: i.outputLimits.combinedBytes}
	stdout := newOutputCapture(i.outputLimits.stdoutBytes, outputBudget)
	stderr := newOutputCapture(i.outputLimits.stderrBytes, outputBudget)

	moduleConfig := wazero.NewModuleConfig().
		WithName("").
		WithStdin(bytes.NewReader(stdin)).
		WithStdout(stdout).
		WithStderr(stderr).
		WithArgs("neuron-capability runtime", i.type_).
		WithEnv(capabilityrt.EnvProtocol, i.protocol).
		WithEnv(capabilityrt.EnvType, i.type_).
		WithEnv(capabilityrt.EnvVersion, i.version).
		WithSysWalltime().
		WithSysNanotime().
		WithSysNanosleep()

	// Cold start: compiling and instantiating the module is setup work, shared
	// per module and performed once. It runs under the cold-start budget rather
	// than the execution deadline, because a caller's execution timeout must
	// bound how long the module may run, not how long its first load takes.
	// It remains cancellable by the caller, so abandoning a call does not leave
	// a compile running on the caller's behalf.
	compileStarted := time.Now()
	startCtx, cancelStart := context.WithTimeout(context.WithoutCancel(ctx), compileTimeout)
	defer cancelStart()
	stopOnCallerCancel := context.AfterFunc(ctx, cancelStart)
	defer stopOnCallerCancel()

	compiled, err := i.compileForExecution(startCtx)
	if profile != nil {
		profile.CompileDurationNanos = time.Since(compileStarted).Nanoseconds()
	}
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: compile wasm module %s: %w", i.type_, i.entrypoint, err)
	}

	// Instantiate without invoking start functions so we run _start ourselves
	// against execCtx: a deadline then interrupts the call and auto-closes the
	// module. Instantiation from the shared compiled module is concurrent-safe.
	mod, err := i.runtime.shared.rt.InstantiateModule(startCtx, compiled, moduleConfig.WithStartFunctions())
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: instantiate wasm module: %w", i.type_, err)
	}
	if profile != nil {
		if memory := mod.Memory(); memory != nil {
			size := uint64(memory.Size())
			profile.InitialLinearMemoryBytes = size
			profile.SampledPeakLinearMemoryBytes = size
		}
		profile.LinearMemorySampleIntervalNanos = int64(time.Millisecond)
	}

	// Every successful instantiation must be released, including traps and
	// protocol failures. Context cancellation normally closes the module via
	// WithCloseOnContextDone, but other _start errors do not guarantee that.
	defer func() {
		if closeErr := closeInstantiatedModule(mod, i.type_); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	// From here on the module is running, so the execution deadline applies.
	// wazero's WithCloseOnContextDone interrupts an in-flight _start when this
	// context is done, which is what kills a runaway module.
	runCtx, cancelRun := context.WithTimeout(ctx, timeout)
	defer cancelRun()

	_start := mod.ExportedFunction("_start")
	if _start == nil {
		return nil, fmt.Errorf("capability runtime %s: wasm module has no _start export", i.type_)
	}

	var stopMemorySampling func()
	var sampledPeak atomic.Uint64
	if profile != nil {
		sampledPeak.Store(profile.InitialLinearMemoryBytes)
		stop := make(chan struct{})
		done := make(chan struct{})
		stopMemorySampling = func() {
			close(stop)
			<-done
		}
		go func() {
			defer close(done)
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if memory := mod.Memory(); memory != nil {
						recordPeakMemory(&sampledPeak, uint64(memory.Size()))
					}
				}
			}
		}()
	}

	executionStarted := time.Now()
	_, callErr := _start.Call(runCtx)
	if profile != nil {
		profile.ExecutionDurationNanos = time.Since(executionStarted).Nanoseconds()
		if stopMemorySampling != nil {
			stopMemorySampling()
		}
		if memory := mod.Memory(); memory != nil {
			recordPeakMemory(&sampledPeak, uint64(memory.Size()))
		}
		profile.SampledPeakLinearMemoryBytes = sampledPeak.Load()
		profile.StdoutBytes = int64(stdout.Len())
		profile.StderrBytes = int64(stderr.Len())
	}

	// Preserve the caller's cancellation/deadline as the primary error when
	// it is the event that ended execution. Only report the host-configured
	// timeout when its derived deadline expired while the caller is still live.
	if runErr := runCtx.Err(); runErr != nil {
		if errors.Is(runErr, context.DeadlineExceeded) && hostTimeoutApplies {
			return nil, fmt.Errorf("capability runtime %s: timed out after %s", i.type_, i.timeout)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("capability runtime %s: %w", i.type_, ctxErr)
		}
		return nil, fmt.Errorf("capability runtime %s: %w", i.type_, runErr)
	}

	if stdout.Overflow() {
		return nil, fmt.Errorf("capability runtime %s: stdout exceeded configured capture limit of %d bytes", i.type_, i.outputLimits.stdoutBytes)
	}
	if stderr.Overflow() {
		return nil, fmt.Errorf("capability runtime %s: stderr exceeded configured capture limit of %d bytes", i.type_, i.outputLimits.stderrBytes)
	}
	if outputBudget.exceeded() {
		return nil, fmt.Errorf("capability runtime %s: combined stdout and stderr exceeded configured capture limit of %d bytes", i.type_, i.outputLimits.combinedBytes)
	}

	// A WASI command exits by calling proc_exit: exit code zero means success
	// and closes the module; a non-zero code is a controlled failure.
	var exitErr *sys.ExitError
	if callErr != nil && !errors.As(callErr, &exitErr) {
		return nil, fmt.Errorf("capability runtime %s: run wasm: %w: %s", i.type_, callErr, stderr.String())
	}
	if exitErr != nil && exitErr.ExitCode() != 0 {
		return nil, fmt.Errorf("capability runtime %s: run wasm: %w (stderr: %s)", i.type_, callErr, stderr.String())
	}

	resp, err := decodeResponse(stdout.Bytes())
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: decode response: %w (stderr: %s)", i.type_, err, stderr.String())
	}

	return resp, nil
}

// closeInstantiatedModule releases one execution's module and preserves
// close failures so callers can report cleanup problems alongside execution
// failures. Wazero may already have closed modules after proc_exit or context
// interruption; those cases are intentionally idempotent.
func closeInstantiatedModule(mod api.Module, runtimeType string) error {
	if mod == nil || mod.IsClosed() {
		return nil
	}
	if err := mod.Close(context.Background()); err != nil {
		return fmt.Errorf("capability runtime %s: close wasm module: %w", runtimeType, err)
	}
	return nil
}

// recordPeakMemory stores the largest linear-memory size observed by the
// opt-in profiler. The value is a sampled lower bound, not a hard maximum.
func recordPeakMemory(peak *atomic.Uint64, size uint64) {
	for current := peak.Load(); size > current; current = peak.Load() {
		if peak.CompareAndSwap(current, size) {
			return
		}
	}
}

// Health reports the WASM runtime and module are ready. Compilation status is
// a good proxy: if the module compiles, it will execute.
func (i *instance) Health(ctx context.Context) error {
	if err := i.executionAdmission.acquire(ctx); err != nil {
		return fmt.Errorf("capability runtime %s: waiting for instance admission: %w", i.type_, err)
	}
	defer i.executionAdmission.release()

	if err := i.runtime.shared.beginOperation(); err != nil {
		return fmt.Errorf("capability runtime %s: %w", i.type_, err)
	}
	defer i.runtime.shared.endOperation()

	_, err := i.compiledModule(ctx)
	return err
}

// Close stops admission to this capability-runtime instance and waits for
// its active Health and Execute calls to finish. Compiled modules and the
// Wazero runtime remain process-owned and shared with other instances.
func (i *instance) Close(ctx context.Context) error {
	return i.executionAdmission.close(ctx)
}

// compiledModule resolves the shared compiled module for this instance's
// entrypoint. The process-wide runtime is the single owner of this cache, so
// calls from concurrent Health and Execute operations share its synchronization.
func (i *instance) compiledModule(ctx context.Context) (wazero.CompiledModule, error) {
	return i.runtime.shared.compiledModule(ctx, i.entrypoint, i.moduleLimit)
}

// compileForExecution resolves the compiled module under the cold-start budget
// rather than the caller's execution deadline.
//
// The caller's context still cancels the wait: a caller that gives up does not
// keep the compile running on its behalf. What is deliberately not allowed is
// the execution deadline itself cutting the compile short, because that would
// make the first execution of a module fail for a reason unrelated to the
// module's behaviour.
func (i *instance) compileForExecution(ctx context.Context) (wazero.CompiledModule, error) {
	compileCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), compileTimeout)
	defer cancel()

	// Preserve caller cancellation: the compile stops if the caller goes away,
	// but it is not bound by the caller's remaining execution budget.
	stop := context.AfterFunc(ctx, cancel)
	defer stop()

	return i.compiledModule(compileCtx)
}

// SetTimeout overrides the per-execution timeout (for tests).
func (i *instance) SetTimeout(d time.Duration) {
	i.timeout = d
}
