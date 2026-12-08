//go:build linux

package process

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCommandCancellationKillsProcessGroupDescendants(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 60 & echo $!; wait")
	configureProcessCommand(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		_ = killProcessTree(cmd.Process)
		_ = cmd.Wait()
		t.Fatalf("read descendant pid: %v", err)
	}
	descendantPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		_ = killProcessTree(cmd.Process)
		_ = cmd.Wait()
		t.Fatalf("parse descendant pid %q: %v", line, err)
	}

	cancel()
	if err := cmd.Wait(); err == nil {
		t.Fatal("CommandContext.Wait() error = nil after cancellation")
	}

	assertProcessStopped(t, descendantPID)
}

func TestKillProcessTreeIsIdempotentAfterExit(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "/bin/sh", "-c", "exit 0")
	configureProcessCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := killProcessTree(cmd.Process); err != nil {
		t.Fatalf("killProcessTree after exit: %v", err)
	}
}

func TestLegacyTimeoutKillsProcessGroupDescendants(t *testing.T) {
	pidFile := t.TempDir() + "/descendant.pid"
	script := t.TempDir() + "/runtime.sh"
	body := "#!/bin/sh\nsleep 60 &\necho $! > '" + pidFile + "'\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}

	legacy := &legacyInstance{
		type_:      "example:legacy",
		version:    "1.0.0",
		entrypoint: script,
		protocol:   "test-json",
		timeout:    100 * time.Millisecond,
	}
	if _, err := legacy.Execute(context.Background(), nil); err == nil {
		t.Fatal("legacy Execute succeeded; want timeout")
	}

	pidBytes, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read descendant pid file: %v", err)
	}
	descendantPID, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatalf("parse descendant pid: %v", err)
	}
	assertProcessStopped(t, descendantPID)
}

func assertProcessStopped(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		// A killed orphan can briefly remain as a zombie until init reaps it.
		if state, readErr := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); readErr == nil {
			fields := strings.Fields(string(state))
			if len(fields) > 2 && fields[2] == "Z" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("descendant process %d survived process-group cancellation", pid)
}

// TestAbruptParentExitDoesNotTerminateWorkerProcessGroup records the current
// containment boundary: a worker process group survives when the N.O.R.E.-like
// parent is killed abruptly. The test is intentionally a passing negative
// conformance test; it prevents ordinary process-group cancellation from being
// mistaken for crash-safe containment. The worker group is always cleaned up.
func TestAbruptParentExitDoesNotTerminateWorkerProcessGroup(t *testing.T) {
	const helperEnv = "NEURON_TEST_PROCESS_TREE_PARENT"
	if os.Getenv(helperEnv) == "1" {
		pidFile := os.Getenv("NEURON_TEST_PROCESS_TREE_PID_FILE")
		cmd := exec.Command("/bin/sh", "-c", "sleep 60 & child=$!; printf '%s %s\\n' \"$$\" \"$child\" > \"$PID_FILE\"; wait")
		cmd.Env = append(os.Environ(), "PID_FILE="+pidFile)
		configureProcessCommand(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start worker process group: %v", err)
		}
		select {}
	}

	pidFile := t.TempDir() + "/worker-pids"
	parent := exec.Command(os.Args[0], "-test.run=^TestAbruptParentExitDoesNotTerminateWorkerProcessGroup$")
	parent.Env = append(os.Environ(), helperEnv+"=1", "NEURON_TEST_PROCESS_TREE_PID_FILE="+pidFile)
	if err := parent.Start(); err != nil {
		t.Fatalf("start parent helper: %v", err)
	}

	var workerPID, descendantPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		contents, err := os.ReadFile(pidFile)
		if err == nil {
			if _, scanErr := fmt.Sscanf(string(contents), "%d %d", &workerPID, &descendantPID); scanErr != nil {
				t.Fatalf("parse worker pids %q: %v", contents, scanErr)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if workerPID == 0 || descendantPID == 0 {
		_ = parent.Process.Kill()
		_ = parent.Wait()
		t.Fatal("worker process group did not publish its pids")
	}

	t.Cleanup(func() {
		_ = syscall.Kill(-workerPID, syscall.SIGKILL)
		_ = parent.Process.Kill()
		_ = parent.Wait()
	})

	if err := parent.Process.Kill(); err != nil {
		t.Fatalf("kill parent helper: %v", err)
	}
	_ = parent.Wait()

	// Give the kernel a moment to deliver the parent's abrupt exit before
	// checking the independent worker process group.
	time.Sleep(50 * time.Millisecond)
	if !processIsRunning(workerPID) {
		t.Fatalf("worker process %d unexpectedly exited with its parent", workerPID)
	}
	if !processIsRunning(descendantPID) {
		t.Fatalf("worker descendant %d unexpectedly exited with its parent", descendantPID)
	}
}

func processIsRunning(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	state, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	fields := strings.Fields(string(state))
	return len(fields) < 3 || fields[2] != "Z"
}
