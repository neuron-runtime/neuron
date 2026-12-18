package wasm

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
)

type closeTrackingCompiledModule struct {
	wazero.CompiledModule
	err    error
	closed bool
}

func (m *closeTrackingCompiledModule) Close(context.Context) error {
	m.closed = true
	return m.err
}

type closeTrackingRuntime struct {
	wazero.Runtime
	err    error
	closed bool
}

func (r *closeTrackingRuntime) Close(context.Context) error {
	r.closed = true
	return r.err
}

func TestCloseAttemptsEveryResourceAfterFailure(t *testing.T) {
	moduleErr := errors.New("compiled module close failed")
	runtimeErr := errors.New("runtime close failed")

	first := &closeTrackingCompiledModule{err: moduleErr}
	second := &closeTrackingCompiledModule{}
	runtime := &closeTrackingRuntime{err: runtimeErr}
	shared := &wasmRuntime{
		rt: runtime,
		compiled: map[string]wazero.CompiledModule{
			"first.wasm":  first,
			"second.wasm": second,
		},
	}

	err := shared.close(context.Background())
	if !errors.Is(err, moduleErr) {
		t.Errorf("close error = %v, want compiled-module failure included", err)
	}
	if !errors.Is(err, runtimeErr) {
		t.Errorf("close error = %v, want runtime failure included", err)
	}
	if !first.closed {
		t.Error("first compiled module was not closed")
	}
	if !second.closed {
		t.Error("second compiled module was not attempted after first failure")
	}
	if !runtime.closed {
		t.Error("Wazero runtime was not closed after compiled-module failure")
	}
	if got := len(shared.compiled); got != 1 {
		t.Fatalf("compiled cache retained %d entries after failed shutdown, want only the failed module", got)
	}
	if shared.compiled["first.wasm"] != first {
		t.Error("failed compiled module handle was not retained for a later shutdown attempt")
	}
}

func TestCloseSuccessfulRuntimeReleasesFailedModuleClose(t *testing.T) {
	moduleErr := errors.New("compiled module close failed")
	module := &closeTrackingCompiledModule{err: moduleErr}
	runtime := &closeTrackingRuntime{}
	shared := &wasmRuntime{
		rt: runtime,
		compiled: map[string]wazero.CompiledModule{
			"module.wasm": module,
		},
	}

	err := shared.close(context.Background())
	if !errors.Is(err, moduleErr) {
		t.Fatalf("close error = %v, want compiled-module failure included", err)
	}
	if !module.closed {
		t.Error("compiled module close was not attempted")
	}
	if !runtime.closed {
		t.Error("Wazero runtime close was not attempted")
	}
	if got := len(shared.compiled); got != 0 {
		t.Errorf("compiled cache retained %d entries after successful runtime close, want 0", got)
	}
}

func TestCloseDrainsActiveOperationsBeforeClosingRuntime(t *testing.T) {
	shared := &wasmRuntime{
		rt:       wazero.NewRuntime(context.Background()),
		compiled: map[string]wazero.CompiledModule{},
	}
	if err := shared.beginOperation(); err != nil {
		t.Fatalf("begin operation: %v", err)
	}

	closed := make(chan error, 1)
	go func() { closed <- shared.close(context.Background()) }()

	// Wait until shutdown has closed admission. Every probe that wins the race
	// is immediately released; the first rejected probe synchronizes with the
	// lifecycle mutex and proves shutdown is now waiting for our held operation.
	for {
		if err := shared.beginOperation(); err != nil {
			break
		}
		shared.endOperation()
		runtime.Gosched()
	}

	select {
	case err := <-closed:
		t.Fatalf("runtime closed while an operation was still active: %v", err)
	default:
	}

	shared.endOperation()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("close after drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish after the final operation drained")
	}

	if err := shared.beginOperation(); err == nil {
		shared.endOperation()
		t.Fatal("runtime admitted a new operation after shutdown")
	}
}

func TestCanceledCloseCanBeRetriedAfterOperationsDrain(t *testing.T) {
	shared := &wasmRuntime{
		rt:       wazero.NewRuntime(context.Background()),
		compiled: map[string]wazero.CompiledModule{},
	}
	if err := shared.beginOperation(); err != nil {
		t.Fatalf("begin operation: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := shared.close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("close error = %v, want context cancellation", err)
	}

	if err := shared.beginOperation(); err == nil {
		shared.endOperation()
		t.Fatal("runtime reopened admission after canceled shutdown")
	}
	shared.endOperation()

	if err := shared.close(context.Background()); err != nil {
		t.Fatalf("retry close after drain: %v", err)
	}
}


func TestRetiredCompiledModuleCloseFailureIsRetainedForShutdownRetry(t *testing.T) {
	moduleErr := errors.New("retired module close failed")
	module := &closeTrackingCompiledModule{err: moduleErr}
	runtime := &closeTrackingRuntime{}
	shared := &wasmRuntime{
		rt:      runtime,
		retired: []wazero.CompiledModule{module},
	}
	if err := shared.beginOperation(); err != nil {
		t.Fatalf("begin operation: %v", err)
	}
	shared.endOperation()
	if !module.closed {
		t.Fatal("retired module cleanup was not attempted when operations drained")
	}
	if len(shared.retired) != 1 {
		t.Fatalf("retired handles after failed cleanup = %d, want 1", len(shared.retired))
	}
	if err := shared.close(context.Background()); !errors.Is(err, moduleErr) {
		t.Fatalf("shutdown error = %v, want retained module close failure", err)
	}
	if !runtime.closed {
		t.Fatal("runtime shutdown was not attempted after retired module failure")
	}
	if len(shared.retired) != 0 {
		t.Fatalf("retired handles after successful runtime shutdown = %d, want 0", len(shared.retired))
	}
}
