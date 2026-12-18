package wasm

import (
	"context"
	"errors"
	"strings"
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

func TestReadModuleBytesEnforcesLimitDuringRead(t *testing.T) {
	const limit = int64(4)
	reader := strings.NewReader(strings.Repeat("x", 1<<20))
	data, err := readModuleBytes(reader, "module.wasm", limit)
	if err == nil || !errors.Is(err, errModuleSizeLimit) {
		t.Fatalf("readModuleBytes error = %v, want module size limit", err)
	}
	if len(data) != 0 {
		t.Fatalf("oversized module returned %d retained bytes, want no module bytes", len(data))
	}
	if consumed := reader.Size() - int64(reader.Len()); consumed != limit+1 {
		t.Fatalf("reader consumed %d bytes, want bounded read of %d", consumed, limit+1)
	}
}

func TestReadModuleBytesAcceptsExactLimit(t *testing.T) {
	data, err := readModuleBytes(strings.NewReader("12345"), "module.wasm", 5)
	if err != nil {
		t.Fatalf("readModuleBytes at exact limit: %v", err)
	}
	if string(data) != "12345" {
		t.Fatalf("module bytes = %q, want %q", data, "12345")
	}
}

func TestReadModuleBytesPreservesUnlimitedCompatibility(t *testing.T) {
	data, err := readModuleBytes(strings.NewReader("unbounded"), "module.wasm", 0)
	if err != nil {
		t.Fatalf("readModuleBytes without limit: %v", err)
	}
	if string(data) != "unbounded" {
		t.Fatalf("module bytes = %q, want %q", data, "unbounded")
	}
}
