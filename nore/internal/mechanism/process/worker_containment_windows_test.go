//go:build windows

package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	windowsJobParentHelperEnv = "NEURON_TEST_JOB_PARENT_HELPER"
	windowsJobChildHelperEnv  = "NEURON_TEST_JOB_CHILD_HELPER"
	windowsJobChildPIDPathEnv = "NEURON_TEST_JOB_CHILD_PID_PATH"
)

func TestWindowsJobParentHelper(t *testing.T) {
	if os.Getenv(windowsJobParentHelperEnv) != "1" {
		return
	}
	pidPath := os.Getenv(windowsJobChildPIDPathEnv)
	if pidPath == "" {
		t.Fatal("grandchild PID path is required")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsJobChildHelper$")
	cmd.Env = append(os.Environ(), windowsJobChildHelperEnv+"=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start job descendant: %v", err)
	}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("publish descendant PID: %v", err)
	}
	for {
		time.Sleep(time.Hour)
	}
}

func TestWindowsJobChildHelper(t *testing.T) {
	if os.Getenv(windowsJobChildHelperEnv) != "1" {
		return
	}
	for {
		time.Sleep(time.Hour)
	}
}

// TestWindowsJobContainmentKillsDescendantsOnJobClose proves the worker and a
// worker-created descendant are terminated before Job Object cleanup returns.
// The worker is created suspended and cannot execute before assignment.
func TestWindowsJobContainmentKillsDescendantsOnJobClose(t *testing.T) {
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "descendant.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsJobParentHelper$")
	cmd.Env = append(os.Environ(),
		windowsJobParentHelperEnv+"=1",
		windowsJobChildPIDPathEnv+"="+pidPath,
	)
	if err := prepareWorkerCommand(cmd); err != nil {
		t.Fatalf("prepare suspended worker: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start suspended worker: %v", err)
	}

	containment, err := containWorkerProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("contain worker process: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = containment.Close()
			_ = cmd.Wait()
		}
	}()

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var childPID uint32
	for childPID == 0 {
		data, readErr := os.ReadFile(pidPath)
		if readErr == nil {
			value, parseErr := strconv.ParseUint(string(data), 10, 32)
			if parseErr != nil || value == 0 {
				t.Fatalf("invalid descendant PID %q", data)
			}
			childPID = uint32(value)
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for worker descendant PID")
		case <-ticker.C:
		}
	}

	workerHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatalf("open worker process for wait: %v", err)
	}
	defer windows.CloseHandle(workerHandle)
	childHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, childPID)
	if err != nil {
		t.Fatalf("open descendant process for wait: %v", err)
	}
	defer windows.CloseHandle(childHandle)

	if err := containment.Close(); err != nil {
		t.Fatalf("close worker Job Object: %v", err)
	}
	closed = true
	_ = cmd.Wait()

	for name, handle := range map[string]windows.Handle{
		"worker":     workerHandle,
		"descendant": childHandle,
	} {
		result, err := windows.WaitForSingleObject(handle, 5000)
		if err != nil {
			t.Errorf("wait for %s exit: %v", name, err)
			continue
		}
		if result != windows.WAIT_OBJECT_0 {
			t.Errorf("%s process did not exit after Job Object close (wait result %#x)", name, result)
		}
	}
}
