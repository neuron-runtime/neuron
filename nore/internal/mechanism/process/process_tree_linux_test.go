//go:build linux

package process

import (
	"bufio"
	"context"
	"errors"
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
