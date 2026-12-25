//go:build windows

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	windowsJobParentHelperEnv  = "NEURON_TEST_JOB_PARENT_HELPER"
	windowsJobChildHelperEnv   = "NEURON_TEST_JOB_CHILD_HELPER"
	windowsJobChildPIDPathEnv  = "NEURON_TEST_JOB_CHILD_PID_PATH"
	windowsJobCrashParentEnv   = "NEURON_TEST_JOB_CRASH_PARENT"
	windowsJobCrashInfoPathEnv = "NEURON_TEST_JOB_CRASH_INFO_PATH"
	windowsJobCrashReleaseEnv  = "NEURON_TEST_JOB_CRASH_RELEASE_PATH"
)

// writeTestFileAtomically prevents readers in another process from observing a
// partially written coordination file.
func writeTestFileAtomically(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)

	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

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
	if err := writeTestFileAtomically(pidPath, []byte(strconv.Itoa(cmd.Process.Pid))); err != nil {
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

// TestWindowsJobCrashParentHelper simulates the daemon that owns a worker Job
// Object. It starts a suspended worker, contains it, and exits without closing
// the Job handle after the outer test has opened wait handles for both processes.
func TestWindowsJobCrashParentHelper(t *testing.T) {
	if os.Getenv(windowsJobCrashParentEnv) != "1" {
		return
	}
	infoPath := os.Getenv(windowsJobCrashInfoPathEnv)
	releasePath := os.Getenv(windowsJobCrashReleaseEnv)
	if infoPath == "" || releasePath == "" {
		t.Fatal("crash helper info and release paths are required")
	}

	pidPath := infoPath + ".descendant"
	worker := exec.Command(os.Args[0], "-test.run=^TestWindowsJobParentHelper$")
	worker.Env = append(os.Environ(),
		windowsJobParentHelperEnv+"=1",
		windowsJobChildPIDPathEnv+"="+pidPath,
	)
	if err := prepareWorkerCommand(worker); err != nil {
		t.Fatalf("prepare suspended worker: %v", err)
	}
	if err := worker.Start(); err != nil {
		t.Fatalf("start suspended worker: %v", err)
	}
	containment, err := containWorkerProcess(worker)
	if err != nil {
		_ = worker.Process.Kill()
		_ = worker.Wait()
		t.Fatalf("contain worker process: %v", err)
	}
	// Keep the Job handle live until the outer test has opened process handles.
	// os.Exit below intentionally bypasses normal cleanup to model daemon crash.
	_ = containment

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
	info := strconv.Itoa(worker.Process.Pid) + "\n" + strconv.FormatUint(uint64(childPID), 10) + "\n"
	if err := writeTestFileAtomically(infoPath, []byte(info)); err != nil {
		t.Fatalf("publish contained process IDs: %v", err)
	}
	for {
		if _, err := os.Stat(releasePath); err == nil {
			os.Exit(0)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestWindowsFailedContainmentSetupReapsTheEntireJob verifies the failure
// cleanup primitive does not return while a worker descendant remains active.
func TestWindowsFailedContainmentSetupReapsTheEntireJob(t *testing.T) {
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
	job, ok := containment.(*windowsJobContainment)
	if !ok {
		t.Fatalf("containment type = %T, want *windowsJobContainment", containment)
	}

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(pidPath); err == nil {
			break
		}
		select {
		case <-deadline.C:
			_ = job.Close()
			_ = cmd.Wait()
			t.Fatal("timed out waiting for worker descendant PID")
		case <-ticker.C:
		}
	}

	if err := terminateAndCloseWorkerJob(job.handle); err != nil {
		t.Fatalf("terminate failed-setup Job Object: %v", err)
	}
	job.handle = 0
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("wait for worker after failed-setup cleanup: %v", err)
		}
	}
}

func TestWindowsJobContainmentHonorsCanceledShutdownContext(t *testing.T) {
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

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	job, ok := containment.(*windowsJobContainment)
	if !ok {
		t.Fatalf("containment type = %T, want *windowsJobContainment", containment)
	}
	if err := job.CloseContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("close canceled worker Job Object = %v, want context.Canceled", err)
	}
	if job.handle == 0 {
		t.Fatal("canceled Job Object cleanup discarded the handle before exit was confirmed")
	}
	if err := job.CloseContext(context.Background()); err != nil {
		t.Fatalf("retry worker Job Object cleanup: %v", err)
	}
	if job.handle != 0 {
		t.Fatal("successful Job Object cleanup retained its handle")
	}
	closed = true
	_ = cmd.Wait()

	for name, handle := range map[string]windows.Handle{
		"worker":     workerHandle,
		"descendant": childHandle,
	} {
		result, err := windows.WaitForSingleObject(handle, 5000)
		if err != nil {
			t.Errorf("wait for %s exit after canceled cleanup: %v", name, err)
			continue
		}
		if result != windows.WAIT_OBJECT_0 {
			t.Errorf("%s process survived canceled Job Object cleanup (wait result %#x)", name, result)
		}
	}
}

// TestWindowsJobContainmentKillsDescendantsOnHostCrash proves KILL_ON_JOB_CLOSE
// terminates both the worker and its descendant when the process that owns the
// Job Object exits without running its cleanup path.
func TestWindowsJobContainmentKillsDescendantsOnHostCrash(t *testing.T) {
	dir := t.TempDir()
	infoPath := filepath.Join(dir, "processes.txt")
	releasePath := filepath.Join(dir, "release")
	host := exec.Command(os.Args[0], "-test.run=^TestWindowsJobCrashParentHelper$")
	host.Env = append(os.Environ(),
		windowsJobCrashParentEnv+"=1",
		windowsJobCrashInfoPathEnv+"="+infoPath,
		windowsJobCrashReleaseEnv+"="+releasePath,
	)
	if err := host.Start(); err != nil {
		t.Fatalf("start Job Object owner helper: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- host.Wait() }()
	hostExited := false
	defer func() {
		if !hostExited {
			_ = host.Process.Kill()
			<-hostDone
		}
	}()

	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var data []byte
	for len(data) == 0 {
		var err error
		data, err = os.ReadFile(infoPath)
		if err == nil {
			break
		}
		select {
		case err := <-hostDone:
			hostExited = true
			t.Fatalf("Job Object owner exited before publishing process IDs: %v", err)
		case <-deadline.C:
			t.Fatal("timed out waiting for contained process IDs")
		case <-ticker.C:
		}
	}
	ids := strings.Fields(string(data))
	if len(ids) != 2 {
		t.Fatalf("contained process ID record = %q, want worker and descendant IDs", data)
	}
	workerPID, err := strconv.ParseUint(ids[0], 10, 32)
	if err != nil || workerPID == 0 {
		t.Fatalf("invalid worker PID %q", ids[0])
	}
	childPID, err := strconv.ParseUint(ids[1], 10, 32)
	if err != nil || childPID == 0 {
		t.Fatalf("invalid descendant PID %q", ids[1])
	}

	workerHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(workerPID))
	if err != nil {
		t.Fatalf("open worker process for wait: %v", err)
	}
	defer windows.CloseHandle(workerHandle)
	childHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(childPID))
	if err != nil {
		t.Fatalf("open descendant process for wait: %v", err)
	}
	defer windows.CloseHandle(childHandle)

	if err := os.WriteFile(releasePath, []byte("exit"), 0o600); err != nil {
		t.Fatalf("release Job Object owner helper: %v", err)
	}
	select {
	case err := <-hostDone:
		hostExited = true
		if err != nil {
			t.Fatalf("Job Object owner helper: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Job Object owner helper did not exit")
	}

	for name, handle := range map[string]windows.Handle{
		"worker":     workerHandle,
		"descendant": childHandle,
	} {
		result, err := windows.WaitForSingleObject(handle, 5000)
		if err != nil {
			t.Errorf("wait for %s exit after host crash: %v", name, err)
			continue
		}
		if result != windows.WAIT_OBJECT_0 {
			t.Errorf("%s process survived Job Object owner exit (wait result %#x)", name, result)
		}
	}
}

func TestWindowsWorkerContainmentRejectsCancelledStartupBeforeResume(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "ping -n 30 127.0.0.1 >NUL")
	if err := prepareWorkerCommand(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	containment, err := containWorkerProcessContext(cmd, ctx)
	if err == nil {
		if containment != nil {
			_ = containment.Close()
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("containWorkerProcessContext succeeded with cancelled startup")
	}
	if containment != nil {
		_ = containment.Close()
	}
	if waitErr := cmd.Wait(); waitErr == nil {
		t.Fatal("cancelled suspended worker exited successfully")
	}
}
