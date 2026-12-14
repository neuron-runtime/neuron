//go:build windows

package runtimepin

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestPinTransferFailsClosedOnWindows(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	lock, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire pin: %v", err)
	}
	if _, err := lock.DetachForTransfer(); !errors.Is(err, ErrTransferUnsupported) {
		t.Fatalf("DetachForTransfer error = %v, want ErrTransferUnsupported", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	_, err = Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector after rejected transfer = %v, want deadline exceeded", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("close original pin: %v", err)
	}
	collectCtx, collectCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer collectCancel()
	collector, err := Acquire(collectCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after original pin closes: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}
