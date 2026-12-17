package wasm

import (
	"context"
	"errors"
	"testing"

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
