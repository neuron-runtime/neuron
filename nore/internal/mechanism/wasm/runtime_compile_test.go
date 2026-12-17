package wasm

import (
	"context"
	"os"
	"path/filepath"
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

	start := make(chan struct{})
	observed := make(chan struct{}, callers)
	results := make(chan wazero.CompiledModule, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup

	for n := 0; n < callers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := &observedCompileContext{Context: context.Background(), observed: observed}
			<-start
			mod, err := shared.compiledModule(ctx, entrypoint)
			if err != nil {
				errs <- err
				return
			}
			results <- mod
		}()
	}

	close(start)
	select {
	case <-runtime.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no compilation started")
	}

	// Wait until every caller has entered compiledModule while the first
	// compilation is deliberately blocked. The duplicate-compile implementation
	// would enter CompileModule once per caller here.
	for n := 0; n < callers; n++ {
		select {
		case <-observed:
		case <-time.After(5 * time.Second):
			close(runtime.release)
			wg.Wait()
			t.Fatalf("only %d callers reached the compile cache", n)
		}
	}
	time.Sleep(25 * time.Millisecond)
	if got := runtime.calls.Load(); got != 1 {
		close(runtime.release)
		wg.Wait()
		t.Fatalf("CompileModule called %d times for one entrypoint, want 1", got)
	}
	close(runtime.release)

	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Errorf("compiledModule: %v", err)
	}
	for mod := range results {
		if mod != compiled {
			t.Error("concurrent caller received a different compiled module")
		}
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Errorf("CompileModule called %d times, want exactly 1", got)
	}
}
