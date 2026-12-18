package wasm

import (
	"context"
	"errors"
	"testing"

	"github.com/tetratelabs/wazero/api"
)

type trackedModule struct {
	api.Module
	closed bool
	err    error
	calls  int
}

func (m *trackedModule) IsClosed() bool { return m.closed }

func (m *trackedModule) Close(context.Context) error {
	m.calls++
	m.closed = true
	return m.err
}

func TestCloseInstantiatedModule(t *testing.T) {
	t.Run("closes open module", func(t *testing.T) {
		module := &trackedModule{}
		if err := closeInstantiatedModule(module, "wasm"); err != nil {
			t.Fatalf("closeInstantiatedModule: %v", err)
		}
		if !module.closed || module.calls != 1 {
			t.Fatalf("closed=%v close calls=%d, want true and 1", module.closed, module.calls)
		}
	})

	t.Run("does not close an already closed module", func(t *testing.T) {
		module := &trackedModule{closed: true}
		if err := closeInstantiatedModule(module, "wasm"); err != nil {
			t.Fatalf("closeInstantiatedModule: %v", err)
		}
		if module.calls != 0 {
			t.Fatalf("close calls=%d, want 0", module.calls)
		}
	})

	t.Run("preserves close failure", func(t *testing.T) {
		want := errors.New("close failed")
		module := &trackedModule{err: want}
		err := closeInstantiatedModule(module, "wasm")
		if !errors.Is(err, want) {
			t.Fatalf("error=%v, want wrapped close failure", err)
		}
		if module.calls != 1 {
			t.Fatalf("close calls=%d, want 1", module.calls)
		}
	})
}
