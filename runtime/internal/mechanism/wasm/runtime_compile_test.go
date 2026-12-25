package wasm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
)

type compileTestModule struct {
	wazero.CompiledModule
}

func (compileTestModule) Close(context.Context) error { return nil }

type compileGateRuntime struct {
	wazero.Runtime

	started  chan struct{}
	release  chan struct{}
	startOne sync.Once
	calls    atomic.Int32
	module   wazero.CompiledModule
}

func (r *compileGateRuntime) CompileModule(ctx context.Context, _ []byte) (wazero.CompiledModule, error) {
	r.calls.Add(1)
	r.startOne.Do(func() { close(r.started) })
	select {
	case <-r.release:
		return r.module, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type observedCompileContext struct {
	context.Context
	observed chan<- struct{}
	once     sync.Once
}

func (c *observedCompileContext) Err() error {
	c.once.Do(func() { c.observed <- struct{}{} })
	return c.Context.Err()
}

type observedWaiterContext struct {
	context.Context
	observed chan<- struct{}
	once     sync.Once
}

func (c *observedWaiterContext) Done() <-chan struct{} {
	c.once.Do(func() { c.observed <- struct{}{} })
	return c.Context.Done()
}

type compileCloseRetryModule struct {
	wazero.CompiledModule
	calls atomic.Int32
}

func (m *compileCloseRetryModule) Close(context.Context) error {
	if m.calls.Add(1) == 1 {
		return errors.New("transient compiled module close failure")
	}
	return nil
}

func TestRejectedCompilationRetainsModuleWhenCleanupFails(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("first module"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	base := wazero.NewRuntime(context.Background())
	defer base.Close(context.Background())
	compiled := &compileCloseRetryModule{}
	runtime := &compileGateRuntime{
		Runtime: base,
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}
	result := make(chan error, 1)
	go func() {
		_, err := shared.compiledModule(context.Background(), entrypoint)
		result <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("compilation did not start")
	}

	replacement := filepath.Join(filepath.Dir(entrypoint), "replacement.wasm")
	if err := os.WriteFile(replacement, []byte("replacement module"), 0o600); err != nil {
		close(runtime.release)
		t.Fatalf("write replacement fixture: %v", err)
	}
	if err := os.Remove(entrypoint); err != nil {
		close(runtime.release)
		t.Fatalf("remove original fixture: %v", err)
	}
	if err := os.Rename(replacement, entrypoint); err != nil {
		close(runtime.release)
		t.Fatalf("replace module fixture: %v", err)
	}
	close(runtime.release)

	if err := <-result; err == nil {
		t.Fatal("compilation succeeded after artifact replacement")
	}
	if got := compiled.calls.Load(); got != 1 {
		t.Fatalf("initial cleanup calls = %d, want 1", got)
	}
	if got := len(shared.retired); got != 1 {
		t.Fatalf("retained failed-cleanup modules = %d, want 1", got)
	}

	if err := shared.close(context.Background()); err != nil {
		t.Fatalf("shutdown retry: %v", err)
	}
	if got := compiled.calls.Load(); got != 2 {
		t.Errorf("compiled module close calls = %d, want initial attempt plus shutdown retry", got)
	}
	if got := len(shared.retired); got != 0 {
		t.Errorf("retired handles after successful shutdown = %d, want 0", got)
	}
}

func TestConcurrentCompilationIsCoalesced(t *testing.T) {
	const callers = 24
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("test wasm bytes"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := compileTestModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{
		rt:        runtime,
		compiled:  make(map[string]wazero.CompiledModule),
		compiling: make(map[string]*moduleCompile),
	}

	leaderResult := make(chan error, 1)
	go func() {
		mod, err := shared.compiledModule(context.Background(), entrypoint)
		if err == nil && mod != compiled {
			err = errors.New("leader received a different compiled module")
		}
		leaderResult <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("leader compilation did not start")
	}

	// Start waiters only after the leader is inside CompileModule. Done is
	// observed when each waiter has found the in-flight entry and entered its
	// cancellation/result select, making the coalescing assertion deterministic.
	observed := make(chan struct{}, callers-1)
	results := make(chan error, callers-1)
	var wg sync.WaitGroup
	for n := 0; n < callers-1; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := &observedWaiterContext{Context: context.Background(), observed: observed}
			mod, err := shared.compiledModule(ctx, entrypoint)
			if err == nil && mod != compiled {
				err = errors.New("waiter received a different compiled module")
			}
			results <- err
		}()
	}
	for n := 0; n < callers-1; n++ {
		select {
		case <-observed:
		case <-time.After(5 * time.Second):
			close(runtime.release)
			wg.Wait()
			t.Fatalf("only %d waiters joined the in-flight compilation", n)
		}
	}

	if got := runtime.calls.Load(); got != 1 {
		close(runtime.release)
		wg.Wait()
		t.Fatalf("CompileModule called %d times before release, want 1", got)
	}
	close(runtime.release)

	select {
	case err := <-leaderResult:
		if err != nil {
			t.Fatalf("leader compilation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("leader did not finish after release")
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Errorf("waiter compilation: %v", err)
		}
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule called %d times, want exactly 1", got)
	}
}

type cancelFirstCompileRuntime struct {
	wazero.Runtime

	started chan struct{}
	calls   atomic.Int32
	module  wazero.CompiledModule
}

func (r *cancelFirstCompileRuntime) CompileModule(ctx context.Context, _ []byte) (wazero.CompiledModule, error) {
	if r.calls.Add(1) == 1 {
		close(r.started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return r.module, nil
}

func TestCompileWaiterAppliesItsOwnModuleLimit(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("module bytes"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := compileTestModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}
	leaderResult := make(chan error, 1)
	go func() {
		mod, err := shared.compiledModule(context.Background(), entrypoint)
		if err == nil && mod != compiled {
			err = errors.New("leader received a different compiled module")
		}
		leaderResult <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("leader compilation did not start")
	}

	waiterObserved := make(chan struct{}, 1)
	waiterResult := make(chan error, 1)
	go func() {
		ctx := &observedWaiterContext{Context: context.Background(), observed: waiterObserved}
		_, err := shared.compiledModule(ctx, entrypoint, 1)
		waiterResult <- err
	}()
	select {
	case <-waiterObserved:
	case <-time.After(5 * time.Second):
		close(runtime.release)
		t.Fatal("limited waiter did not join the in-flight compilation")
	}
	close(runtime.release)

	if err := <-leaderResult; err != nil {
		t.Fatalf("unlimited leader compilation: %v", err)
	}
	if err := <-waiterResult; err == nil || !errors.Is(err, errModuleSizeLimit) {
		t.Fatalf("limited waiter error = %v, want its own module size rejection", err)
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule calls = %d, want one shared compilation", got)
	}
}

func TestCompileWaiterRetriesLeaderModuleLimitRejection(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("module bytes"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := compileTestModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	leaderCall := &moduleCompile{done: make(chan struct{})}
	shared := &wasmRuntime{
		rt:        runtime,
		compiled:  make(map[string]wazero.CompiledModule),
		compiling: map[string]*moduleCompile{entrypoint: leaderCall},
	}
	waiterObserved := make(chan struct{}, 1)
	waiterResult := make(chan error, 1)
	go func() {
		ctx := &observedWaiterContext{Context: context.Background(), observed: waiterObserved}
		mod, err := shared.compiledModule(ctx, entrypoint)
		if err == nil && mod != compiled {
			err = errors.New("waiter received a different compiled module")
		}
		waiterResult <- err
	}()
	select {
	case <-waiterObserved:
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not join the leader's in-flight slot")
	}

	shared.mu.Lock()
	leaderCall.err = fmt.Errorf("%w: leader's stricter instance limit", errModuleSizeLimit)
	delete(shared.compiling, entrypoint)
	close(leaderCall.done)
	shared.mu.Unlock()

	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not retry compilation under its own policy")
	}
	close(runtime.release)
	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("permissive waiter inherited leader's limit rejection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not finish its independent compilation")
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule calls = %d, want one waiter retry", got)
	}
}

func TestCompileWaiterCancellationDoesNotCancelLeader(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("test wasm bytes"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := compileTestModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}

	leaderResult := make(chan error, 1)
	go func() {
		mod, err := shared.compiledModule(context.Background(), entrypoint)
		if err == nil && mod != compiled {
			err = errors.New("leader received a different compiled module")
		}
		leaderResult <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("leader compilation did not start")
	}

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	waiterResult := make(chan error, 1)
	observed := make(chan struct{}, 1)
	go func() {
		ctx := &observedCompileContext{Context: waiterCtx, observed: observed}
		_, err := shared.compiledModule(ctx, entrypoint)
		waiterResult <- err
	}()
	select {
	case <-observed:
	case <-time.After(5 * time.Second):
		cancelWaiter()
		close(runtime.release)
		t.Fatal("waiter did not enter the compile cache")
	}
	cancelWaiter()

	select {
	case err := <-waiterResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled waiter did not return promptly")
	}

	close(runtime.release)
	select {
	case err := <-leaderResult:
		if err != nil {
			t.Fatalf("leader compilation failed after waiter canceled: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("leader did not finish after release")
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule called %d times, want 1", got)
	}
}

func TestCanceledCompileLeaderDoesNotPoisonWaiter(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("test wasm bytes"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := compileTestModule{}
	runtime := &cancelFirstCompileRuntime{
		started: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderResult := make(chan error, 1)
	go func() {
		_, err := shared.compiledModule(leaderCtx, entrypoint)
		leaderResult <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		cancelLeader()
		t.Fatal("leader compilation did not start")
	}

	waiterResult := make(chan error, 1)
	observed := make(chan struct{}, 1)
	go func() {
		ctx := &observedCompileContext{Context: context.Background(), observed: observed}
		mod, err := shared.compiledModule(ctx, entrypoint)
		if err == nil && mod != compiled {
			err = errors.New("waiter received a different compiled module")
		}
		waiterResult <- err
	}()
	select {
	case <-observed:
	case <-time.After(5 * time.Second):
		cancelLeader()
		t.Fatal("waiter did not enter the compile cache")
	}

	cancelLeader()
	select {
	case err := <-leaderResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("leader error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled leader did not return promptly")
	}

	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("live waiter did not retry compilation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("live waiter did not finish after leader cancellation")
	}
	if got := runtime.calls.Load(); got != 2 {
		t.Errorf("CompileModule called %d times, want failed leader plus one retry", got)
	}
}

type parallelCompileRuntime struct {
	wazero.Runtime

	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
	module  wazero.CompiledModule
}

func (r *parallelCompileRuntime) CompileModule(ctx context.Context, _ []byte) (wazero.CompiledModule, error) {
	r.calls.Add(1)
	r.started <- struct{}{}
	select {
	case <-r.release:
		return r.module, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestDifferentEntrypointsCompileInParallel(t *testing.T) {
	firstPath := filepath.Join(t.TempDir(), "first.wasm")
	secondPath := filepath.Join(t.TempDir(), "second.wasm")
	for _, path := range []string{firstPath, secondPath} {
		if err := os.WriteFile(path, []byte(path), 0o600); err != nil {
			t.Fatalf("write module fixture %s: %v", path, err)
		}
	}

	compiled := compileTestModule{}
	runtime := &parallelCompileRuntime{
		started: make(chan struct{}, 2),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}

	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, path := range []string{firstPath, secondPath} {
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			mod, err := shared.compiledModule(context.Background(), path)
			if err == nil && mod != compiled {
				err = errors.New("received a different compiled module")
			}
			results <- err
		}(path)
	}

	// Both distinct entrypoints must reach CompileModule before either is
	// released. A global compilation lock would serialize these operations.
	for n := 0; n < 2; n++ {
		select {
		case <-runtime.started:
		case <-time.After(5 * time.Second):
			close(runtime.release)
			wg.Wait()
			t.Fatalf("only %d distinct compilations started concurrently", n)
		}
	}
	close(runtime.release)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Errorf("compiledModule: %v", err)
		}
	}
	if got := runtime.calls.Load(); got != 2 {
		t.Errorf("CompileModule called %d times for two entrypoints, want 2", got)
	}
	if got := len(shared.compiled); got != 2 {
		t.Errorf("compiled cache has %d entries, want 2", got)
	}
}

type closeCountingCompileModule struct {
	compileTestModule
	closed atomic.Int32
}

func (m *closeCountingCompileModule) Close(context.Context) error {
	m.closed.Add(1)
	return nil
}

func TestCompiledCacheRejectsArtifactChangedAfterCompilation(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("first module"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := &closeCountingCompileModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	close(runtime.release)
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}

	if _, err := shared.compiledModule(context.Background(), entrypoint); err != nil {
		t.Fatalf("initial compilation: %v", err)
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Fatalf("initial CompileModule calls = %d, want 1", got)
	}

	// Keep the size unchanged so the check also relies on modification metadata,
	// not merely the file length.
	if err := os.WriteFile(entrypoint, []byte("other module"), 0o600); err != nil {
		t.Fatalf("rewrite module fixture: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(entrypoint, future, future); err != nil {
		t.Fatalf("advance module modification time: %v", err)
	}

	if _, err := shared.compiledModule(context.Background(), entrypoint); err == nil {
		t.Fatal("compiled cache returned stale bytecode after its entrypoint changed")
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule calls after artifact mutation = %d, want no recompilation of a mutated frozen artifact", got)
	}
	if got := len(shared.compiled); got != 0 {
		t.Errorf("stale compiled module remains in cache: entries = %d, want 0", got)
	}
	if got := compiled.closed.Load(); got != 0 {
		t.Errorf("stale module closed before active operations drained: close calls = %d", got)
	}
	if got := len(shared.retired); got != 1 {
		t.Fatalf("retired module count = %d, want 1", got)
	}
	if err := shared.beginOperation(); err != nil {
		t.Fatalf("begin first operation holding retired module: %v", err)
	}
	if err := shared.beginOperation(); err != nil {
		t.Fatalf("begin second operation holding retired module: %v", err)
	}
	shared.endOperation()
	if got := compiled.closed.Load(); got != 0 {
		t.Fatalf("retired module closed with another operation active: close calls = %d", got)
	}
	shared.endOperation()
	if got := compiled.closed.Load(); got != 1 {
		t.Errorf("retired module close calls after final drain = %d, want 1", got)
	}
	if got := len(shared.retired); got != 0 {
		t.Errorf("retired module handles after successful cleanup = %d, want 0", got)
	}
}

func TestCompiledCacheRejectsInPlaceRewriteWithRestoredMetadata(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	original := []byte("first module")
	if err := os.WriteFile(entrypoint, original, 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}
	originalInfo, err := os.Stat(entrypoint)
	if err != nil {
		t.Fatalf("stat original module: %v", err)
	}

	compiled := &closeCountingCompileModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	close(runtime.release)
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}
	if _, err := shared.compiledModule(context.Background(), entrypoint); err != nil {
		t.Fatalf("initial compilation: %v", err)
	}

	// Preserve the original path identity, size, and modification time. Only
	// a content digest can detect this in-place rewrite on a warm-cache hit.
	replacement := []byte("other module")
	if len(replacement) != len(original) {
		t.Fatal("replacement must preserve the original byte length")
	}
	if err := os.WriteFile(entrypoint, replacement, 0o600); err != nil {
		t.Fatalf("rewrite module in place: %v", err)
	}
	if err := os.Chtimes(entrypoint, originalInfo.ModTime(), originalInfo.ModTime()); err != nil {
		t.Fatalf("restore original modification time: %v", err)
	}
	rewrittenInfo, err := os.Stat(entrypoint)
	if err != nil {
		t.Fatalf("stat rewritten module: %v", err)
	}
	if !sameModuleFile(originalInfo, rewrittenInfo) {
		t.Skip("filesystem does not preserve identity, size, and timestamp for in-place rewrite")
	}

	if _, err := shared.compiledModule(context.Background(), entrypoint); !errors.Is(err, errModuleArtifactChanged) {
		t.Fatalf("warm-cache lookup error = %v, want artifact-changed error", err)
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule calls = %d, want no recompilation of changed frozen artifact", got)
	}
	if got := len(shared.compiled); got != 0 {
		t.Errorf("stale compiled cache entries = %d, want 0", got)
	}
	if got := len(shared.retired); got != 1 {
		t.Errorf("retired module handles = %d, want 1", got)
	}
	if got := compiled.closed.Load(); got != 0 {
		t.Errorf("module closed before operation drain: close calls = %d, want 0", got)
	}
}

func TestCompileWaiterRetriesOnceAfterLeaderArtifactReplacement(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("first module"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := compileTestModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}
	leaderResult := make(chan error, 1)
	go func() {
		_, err := shared.compiledModule(context.Background(), entrypoint)
		leaderResult <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("leader compilation did not start")
	}

	waiterObserved := make(chan struct{}, 1)
	waiterResult := make(chan error, 1)
	go func() {
		ctx := &observedWaiterContext{Context: context.Background(), observed: waiterObserved}
		mod, err := shared.compiledModule(ctx, entrypoint)
		if err == nil && mod != compiled {
			err = errors.New("waiter received a different compiled module")
		}
		waiterResult <- err
	}()
	select {
	case <-waiterObserved:
	case <-time.After(5 * time.Second):
		close(runtime.release)
		t.Fatal("waiter did not join the leader's compilation")
	}

	replacement := filepath.Join(filepath.Dir(entrypoint), "replacement.wasm")
	if err := os.WriteFile(replacement, []byte("replacement module"), 0o600); err != nil {
		close(runtime.release)
		t.Fatalf("write replacement fixture: %v", err)
	}
	if err := os.Remove(entrypoint); err != nil {
		close(runtime.release)
		t.Fatalf("remove original fixture: %v", err)
	}
	if err := os.Rename(replacement, entrypoint); err != nil {
		close(runtime.release)
		t.Fatalf("install replacement fixture: %v", err)
	}
	close(runtime.release)

	if err := <-leaderResult; !errors.Is(err, errModuleArtifactChanged) {
		t.Fatalf("leader error = %v, want artifact-changed error", err)
	}
	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("waiter retry against replacement artifact: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not finish its replacement-artifact retry")
	}
	if got := runtime.calls.Load(); got != 2 {
		t.Errorf("CompileModule calls = %d, want leader attempt plus waiter retry", got)
	}
	if got := len(shared.compiled); got != 1 {
		t.Errorf("compiled cache entries = %d, want replacement artifact cached", got)
	}
}

func TestCompilationRejectsInPlaceArtifactRewriteWithRestoredMetadata(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	original := []byte("first module")
	if err := os.WriteFile(entrypoint, original, 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}
	originalInfo, err := os.Stat(entrypoint)
	if err != nil {
		t.Fatalf("stat original module: %v", err)
	}

	compiled := &closeCountingCompileModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}
	result := make(chan error, 1)
	go func() {
		_, compileErr := shared.compiledModule(context.Background(), entrypoint)
		result <- compileErr
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("compilation did not start")
	}

	// Preserve the file identity, byte length, and modification time. A
	// metadata-only check would incorrectly accept this in-place rewrite.
	replacement := []byte("other module")
	if len(replacement) != len(original) {
		close(runtime.release)
		t.Fatal("test replacement must preserve the original byte length")
	}
	if err := os.WriteFile(entrypoint, replacement, 0o600); err != nil {
		close(runtime.release)
		t.Fatalf("rewrite module in place: %v", err)
	}
	if err := os.Chtimes(entrypoint, originalInfo.ModTime(), originalInfo.ModTime()); err != nil {
		close(runtime.release)
		t.Fatalf("restore original modification time: %v", err)
	}
	rewrittenInfo, err := os.Stat(entrypoint)
	if err != nil {
		close(runtime.release)
		t.Fatalf("stat rewritten module: %v", err)
	}
	if !sameModuleFile(originalInfo, rewrittenInfo) {
		close(runtime.release)
		t.Skip("filesystem does not preserve identity, size, and timestamp for in-place rewrite")
	}
	close(runtime.release)

	select {
	case err := <-result:
		if !errors.Is(err, errModuleArtifactChanged) {
			t.Fatalf("compile error = %v, want artifact-changed error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("compilation did not finish after release")
	}
	if got := compiled.closed.Load(); got != 1 {
		t.Errorf("rejected compiled module close calls = %d, want 1", got)
	}
	if got := len(shared.compiled); got != 0 {
		t.Errorf("compiled cache entries = %d, want no cached artifact", got)
	}
}

func TestCompilationRejectsArtifactReplacedDuringCompile(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.WriteFile(entrypoint, []byte("first module"), 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}

	compiled := &closeCountingCompileModule{}
	runtime := &compileGateRuntime{
		started: make(chan struct{}),
		release: make(chan struct{}),
		module:  compiled,
	}
	shared := &wasmRuntime{rt: runtime, compiled: make(map[string]wazero.CompiledModule)}

	result := make(chan error, 1)
	go func() {
		_, err := shared.compiledModule(context.Background(), entrypoint)
		result <- err
	}()
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("compilation did not start")
	}

	replacement := filepath.Join(filepath.Dir(entrypoint), "replacement.wasm")
	if err := os.WriteFile(replacement, []byte("other module"), 0o600); err != nil {
		close(runtime.release)
		t.Fatalf("write replacement module fixture: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(replacement, future, future); err != nil {
		close(runtime.release)
		t.Fatalf("advance replacement modification time: %v", err)
	}
	// Remove then rename so the test is portable to Windows, where Rename
	// cannot replace an existing destination. The final path names a new file.
	if err := os.Remove(entrypoint); err != nil {
		close(runtime.release)
		t.Fatalf("remove original module fixture: %v", err)
	}
	if err := os.Rename(replacement, entrypoint); err != nil {
		close(runtime.release)
		t.Fatalf("install replacement module fixture: %v", err)
	}
	close(runtime.release)

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("compilation succeeded after the entrypoint changed during compilation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("compilation did not finish after release")
	}
	if got := compiled.closed.Load(); got != 1 {
		t.Errorf("rejected compiled module close calls = %d, want 1", got)
	}
	if got := len(shared.compiled); got != 0 {
		t.Errorf("compiled cache contains %d entries after artifact replacement, want 0", got)
	}
}

func TestReadFrozenModuleRequiresRegularFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "module.wasm")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("create directory fixture: %v", err)
	}
	if _, _, err := readFrozenModule(path); err == nil {
		t.Fatal("readFrozenModule accepted a directory as a WASI module")
	}
}

func TestReadFrozenModuleReturnsOpenedArtifactBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "module.wasm")
	want := []byte("frozen module bytes")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatalf("write module fixture: %v", err)
	}
	got, info, err := readFrozenModule(path)
	if err != nil {
		t.Fatalf("readFrozenModule: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("module bytes = %q, want %q", got, want)
	}
	if info == nil || info.Size() != int64(len(want)) {
		t.Fatalf("file identity = %#v, want size %d", info, len(want))
	}
}

func TestParseExecutionLimit(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		want    int
		wantErr bool
	}{
		{name: "omitted"},
		{name: "positive", config: map[string]any{"execution_limits": map[string]any{"max_concurrent": 3}}, want: 3},
		{name: "integral float", config: map[string]any{"execution_limits": map[string]any{"max_concurrent": float64(2)}}, want: 2},
		{name: "zero", config: map[string]any{"execution_limits": map[string]any{"max_concurrent": 0}}, wantErr: true},
		{name: "fractional", config: map[string]any{"execution_limits": map[string]any{"max_concurrent": 1.5}}, wantErr: true},
		{name: "unknown key", config: map[string]any{"execution_limits": map[string]any{"max": 2}}, wantErr: true},
		{name: "wrong object type", config: map[string]any{"execution_limits": 2}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseExecutionLimit(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseExecutionLimit error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("limit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestExecutionAdmissionBoundsConcurrentCallers(t *testing.T) {
	const (
		limit   = 2
		callers = 12
	)
	admission := newExecutionAdmission(limit)
	release := make(chan struct{})
	started := make(chan struct{}, callers)
	var active atomic.Int32
	var peak atomic.Int32
	var wg sync.WaitGroup

	for n := 0; n < callers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := admission.acquire(context.Background()); err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			current := active.Add(1)
			for observed := peak.Load(); current > observed; observed = peak.Load() {
				if peak.CompareAndSwap(observed, current) {
					break
				}
			}
			started <- struct{}{}
			<-release
			active.Add(-1)
			admission.release()
		}()
	}

	for n := 0; n < limit; n++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(release)
			wg.Wait()
			t.Fatalf("only %d callers acquired admission", n)
		}
	}
	select {
	case <-started:
		close(release)
		wg.Wait()
		t.Fatal("a third caller entered while both admission slots were occupied")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	if got := peak.Load(); got != limit {
		t.Errorf("peak concurrent admissions = %d, want %d", got, limit)
	}
	if got := active.Load(); got != 0 {
		t.Errorf("active admissions after drain = %d, want 0", got)
	}
}

func TestExecutionAdmissionWaiterCanCancel(t *testing.T) {
	admission := newExecutionAdmission(1)
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("acquire initial slot: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	observed := make(chan struct{}, 1)
	result := make(chan error, 1)
	go func() {
		waiterCtx := &observedWaiterContext{Context: ctx, observed: observed}
		result <- admission.acquire(waiterCtx)
	}()
	select {
	case <-observed:
	case <-time.After(5 * time.Second):
		cancel()
		admission.release()
		t.Fatal("waiter did not begin waiting for an execution slot")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled waiter did not return promptly")
	}
	admission.release()
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("slot was not released after cancellation: %v", err)
	}
	admission.release()
}

func TestExecutionAdmissionHandsOffSlotsInFIFOOrder(t *testing.T) {
	admission := newExecutionAdmission(1, 3)
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("acquire initial slot: %v", err)
	}

	type result struct {
		id  int
		err error
	}
	results := make(chan result, 2)
	startWaiter := func(id int) {
		go func() {
			err := admission.acquire(context.Background())
			results <- result{id: id, err: err}
		}()
	}
	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			admission.mu.Lock()
			waiting := admission.waiting
			admission.mu.Unlock()
			if waiting == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters = %d, want %d", waiting, want)
			}
			time.Sleep(time.Millisecond)
		}
	}

	startWaiter(1)
	waitForQueue(1)
	startWaiter(2)
	waitForQueue(2)

	admission.release()
	first := <-results
	if first.err != nil || first.id != 1 {
		t.Fatalf("first handoff = (%d, %v), want waiter 1", first.id, first.err)
	}
	select {
	case second := <-results:
		t.Fatalf("second waiter bypassed first slot owner: (%d, %v)", second.id, second.err)
	default:
	}

	admission.release()
	second := <-results
	if second.err != nil || second.id != 2 {
		t.Fatalf("second handoff = (%d, %v), want waiter 2", second.id, second.err)
	}
	admission.release()
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("slot unavailable after FIFO drain: %v", err)
	}
	admission.release()
}

type gatedErrContext struct {
	context.Context
	calls   atomic.Int32
	checked chan struct{}
	proceed chan struct{}
}

func (c *gatedErrContext) Err() error {
	if c.calls.Add(1) == 2 {
		close(c.checked)
		<-c.proceed
	}
	return c.Context.Err()
}

func TestExecutionAdmissionCancellationAfterGrantReturnsSlot(t *testing.T) {
	admission := newExecutionAdmission(1)
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("acquire initial slot: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gated := &gatedErrContext{
		Context: ctx,
		checked: make(chan struct{}),
		proceed: make(chan struct{}),
	}
	result := make(chan error, 1)
	go func() {
		result <- admission.acquire(gated)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		admission.mu.Lock()
		waiting := admission.waiting
		admission.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			admission.release()
			t.Fatal("waiter did not queue")
		}
		time.Sleep(time.Millisecond)
	}

	// Grant the queued slot. The context wrapper pauses the waiter's
	// post-grant cancellation check so cancellation is guaranteed to happen
	// after ownership transfers but before acquire returns.
	admission.release()
	select {
	case <-gated.checked:
	case <-time.After(5 * time.Second):
		t.Fatal("granted waiter did not reach its cancellation check")
	}
	cancel()
	close(gated.proceed)
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("granted waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled granted waiter did not return")
	}

	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("canceled grant leaked its slot: %v", err)
	}
	admission.release()
}

func TestUnlimitedExecutionAdmissionIsBackwardCompatible(t *testing.T) {
	var admission *executionAdmission
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("unlimited admission: %v", err)
	}
	admission.release()
}

func TestParseExecutionWaiterLimit(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		want    int
		wantErr bool
	}{
		{name: "omitted"},
		{name: "positive", config: map[string]any{"execution_limits": map[string]any{"max_concurrent": 2, "max_waiters": 5}}, want: 5},
		{name: "fractional", config: map[string]any{"execution_limits": map[string]any{"max_waiters": 1.5}}, wantErr: true},
		{name: "zero", config: map[string]any{"execution_limits": map[string]any{"max_waiters": 0}}, wantErr: true},
		{name: "wrong object", config: map[string]any{"execution_limits": "invalid"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseExecutionWaiterLimit(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseExecutionWaiterLimit error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("waiter limit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestExecutionAdmissionRejectsExcessWaiters(t *testing.T) {
	admission := newExecutionAdmission(1, 1)
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("acquire active slot: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiterResult := make(chan error, 1)
	go func() {
		waiterResult <- admission.acquire(ctx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		admission.mu.Lock()
		waiting := admission.waiting
		admission.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			admission.release()
			t.Fatal("first waiter did not enter the bounded queue")
		}
		time.Sleep(time.Millisecond)
	}

	if err := admission.acquire(context.Background()); err == nil || !strings.Contains(err.Error(), "queue is full") {
		t.Fatalf("excess waiter error = %v, want queue-full rejection", err)
	}
	cancel()
	select {
	case err := <-waiterResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("queued waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled queued waiter did not return")
	}

	admission.release()
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("admission slot unavailable after queue cancellation: %v", err)
	}
	admission.release()
}

func TestParseExecutionTimeout(t *testing.T) {
	maxMilliseconds := int64(^uint64(0)>>1) / int64(time.Millisecond)
	tests := []struct {
		name    string
		config  map[string]any
		want    time.Duration
		wantErr bool
	}{
		{name: "omitted"},
		{name: "positive", config: map[string]any{"execution_limits": map[string]any{"timeout_ms": 250}}, want: 250 * time.Millisecond},
		{name: "integral float", config: map[string]any{"execution_limits": map[string]any{"timeout_ms": float64(125)}}, want: 125 * time.Millisecond},
		{name: "zero", config: map[string]any{"execution_limits": map[string]any{"timeout_ms": 0}}, wantErr: true},
		{name: "fractional", config: map[string]any{"execution_limits": map[string]any{"timeout_ms": 1.5}}, wantErr: true},
		{name: "overflow", config: map[string]any{"execution_limits": map[string]any{"timeout_ms": maxMilliseconds + 1}}, wantErr: true},
		{name: "wrong object type", config: map[string]any{"execution_limits": 2}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseExecutionTimeout(tt.config)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseExecutionTimeout error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("timeout = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestExecutionAdmissionCloseRejectsWaitersAndDrainsActiveCalls(t *testing.T) {
	admission := newExecutionAdmission(1, 2)
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("acquire active slot: %v", err)
	}

	waiterResult := make(chan error, 1)
	go func() {
		waiterResult <- admission.acquire(context.Background())
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		admission.mu.Lock()
		waiting := admission.waiting
		admission.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiter did not enter the admission queue")
		}
		time.Sleep(time.Millisecond)
	}

	closeResult := make(chan error, 1)
	go func() {
		closeResult <- admission.close(context.Background())
	}()
	select {
	case err := <-waiterResult:
		if !errors.Is(err, errExecutionAdmissionClosed) {
			t.Fatalf("queued waiter error = %v, want closed-instance error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("instance close did not reject queued waiter")
	}
	select {
	case err := <-closeResult:
		t.Fatalf("Close returned before active call drained: %v", err)
	default:
	}

	admission.release()
	select {
	case err := <-closeResult:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish after active call drained")
	}
	if err := admission.acquire(context.Background()); !errors.Is(err, errExecutionAdmissionClosed) {
		t.Fatalf("acquire after Close = %v, want closed-instance error", err)
	}
}

func TestExecutionAdmissionCloseCanBeRetriedAfterContextCancellation(t *testing.T) {
	admission := newExecutionAdmission(0)
	if err := admission.acquire(context.Background()); err != nil {
		t.Fatalf("acquire unlimited slot: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	closeResult := make(chan error, 1)
	go func() {
		closeResult <- admission.close(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		admission.mu.Lock()
		closing := admission.closing
		admission.mu.Unlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Close did not stop admission")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-closeResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("Close with canceled context = %v, want context.Canceled", err)
	}
	admission.release()
	if err := admission.close(context.Background()); err != nil {
		t.Fatalf("retry Close after drain: %v", err)
	}
}

func TestExecutionAdmissionCloseHonorsAlreadyCanceledContext(t *testing.T) {
	admission := newExecutionAdmission(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := admission.close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close with already-canceled context = %v, want context.Canceled", err)
	}
	if err := admission.acquire(context.Background()); !errors.Is(err, errExecutionAdmissionClosed) {
		t.Fatalf("acquire after canceled Close = %v, want closed-instance error", err)
	}
	if err := admission.close(context.Background()); err != nil {
		t.Fatalf("retry Close with live context: %v", err)
	}
}
