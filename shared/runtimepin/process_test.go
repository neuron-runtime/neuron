package runtimepin

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const helperEnv = "NEURON_RUNTIMEPIN_HELPER"

func TestLockSubprocessHelper(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	path := os.Getenv("NEURON_RUNTIMEPIN_PATH")
	ready := os.Getenv("NEURON_RUNTIMEPIN_READY")
	release := os.Getenv("NEURON_RUNTIMEPIN_RELEASE")
	mode := Shared
	if os.Getenv("NEURON_RUNTIMEPIN_MODE") == "exclusive" {
		mode = Exclusive
	}
	lock, err := Acquire(context.Background(), path, mode)
	if err != nil {
		_ = publishLockHelperState(ready, "ERROR: "+err.Error())
		t.Fatal(err)
	}
	defer lock.Close()
	if err := publishLockHelperState(ready, "READY"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(release); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("parent did not release helper process")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// publishLockHelperState writes a complete state file before making it visible
// to the parent. A direct WriteFile exposes a zero-length/truncated file while
// the child is still writing, which can make the parent misclassify readiness.
func publishLockHelperState(path, state string) error {
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(state); err != nil {
		_ = file.Close()
		_ = os.Remove(temporary)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(temporary)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func startLockHelper(t *testing.T, path, mode string) (release func()) {
	t.Helper()
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	releasePath := filepath.Join(dir, "release")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockSubprocessHelper$")
	cmd.Env = append(os.Environ(),
		helperEnv+"=1",
		"NEURON_RUNTIMEPIN_PATH="+path,
		"NEURON_RUNTIMEPIN_MODE="+mode,
		"NEURON_RUNTIMEPIN_READY="+ready,
		"NEURON_RUNTIMEPIN_RELEASE="+releasePath,
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lock helper: %v", err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(releasePath, []byte("release"), 0o600)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(ready); err == nil {
			if string(data) != "READY" {
				t.Fatalf("lock helper failed: %s", data)
			}
			return func() {
				_ = os.WriteFile(releasePath, []byte("release"), 0o600)
				if err := cmd.Wait(); err != nil {
					t.Errorf("wait for lock helper: %v", err)
				}
			}
		}
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			t.Fatalf("lock helper exited before becoming ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	t.Fatal("timed out waiting for lock helper")
	return nil
}

type cancelOnThirdErrContext struct {
	done      chan struct{}
	checks    int
	cancelled bool
}

func (c *cancelOnThirdErrContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelOnThirdErrContext) Done() <-chan struct{}       { return c.done }
func (c *cancelOnThirdErrContext) Value(any) any               { return nil }
func (c *cancelOnThirdErrContext) Err() error {
	c.checks++
	if c.checks >= 3 {
		if !c.cancelled {
			close(c.done)
			c.cancelled = true
		}
		return context.Canceled
	}
	return nil
}

func TestAcquireReleasesLockWhenContextCancelsAfterOSAcquisition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	ctx := &cancelOnThirdErrContext{done: make(chan struct{})}
	if _, err := Acquire(ctx, path, Shared); !errors.Is(err, context.Canceled) {
		t.Fatalf("Acquire with cancellation racing successful lock = %v, want context.Canceled", err)
	}

	collectorCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	collector, err := Acquire(collectorCtx, path, Exclusive)
	if err != nil {
		t.Fatalf("exclusive lock after canceled acquisition = %v; canceled acquisition may have leaked its OS lock", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close exclusive lock: %v", err)
	}
}

func TestCrossProcessSharedPinBlocksCollector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	release := startLockHelper(t, path, "shared")
	local, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("local shared pin should coexist with subprocess pin: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err = Acquire(ctx, path, Exclusive)
	cancel()
	if err == nil {
		t.Fatal("collector acquired exclusive pin while another process held a shared pin")
	}
	if !isContextDeadline(err) {
		t.Fatalf("collector error = %v, want context deadline exceeded", err)
	}

	release()
	if err := local.Close(); err != nil {
		t.Fatalf("close local pin: %v", err)
	}
	collector, err := Acquire(context.Background(), path, Exclusive)
	if err != nil {
		t.Fatalf("collector should acquire after all subprocess pins are released: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}

func isContextDeadline(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}

func TestCrossProcessExclusivePinBlocksReaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	release := startLockHelper(t, path, "exclusive")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := Acquire(ctx, path, Shared)
	if err == nil {
		t.Fatal("reader acquired shared pin while another process held an exclusive pin")
	}
	if !isContextDeadline(err) {
		t.Fatalf("reader error = %v, want context deadline exceeded", err)
	}
	release()
	reader, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("reader should acquire after exclusive pin is released: %v", err)
	}
	_ = reader.Close()
}
