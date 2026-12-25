//go:build linux

package process

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeFakeWorkerCgroup(t *testing.T, populated string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cgroup.events"), []byte("populated "+populated+"\nfrozen 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.kill"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWorkerExecTraceStopsBeforeEntrypointRuns(t *testing.T) {
	// Ptrace relationships are tied to the tracer OS thread. Match production's
	// Start -> Wait4 -> PtraceDetach critical section so this test cannot pass
	// or hang depending on goroutine scheduling.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	marker := filepath.Join(t.TempDir(), "entrypoint-ran")
	// Bound the integration test itself: a regression that leaves the tracee
	// stopped must fail promptly instead of consuming the package-wide timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "touch "+marker)
	configureProcessCommand(cmd)
	cmd.SysProcAttr.Ptrace = true
	if err := cmd.Start(); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("host policy does not permit tracing an owned child: %v", err)
		}
		t.Fatalf("start traced worker: %v", err)
	}
	detached := false
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			if !detached {
				_ = syscall.PtraceDetach(cmd.Process.Pid)
			}
			_ = cmd.Wait()
		}
	})

	if err := waitForWorkerExecStop(cmd.Process.Pid); err != nil {
		t.Fatalf("wait for exec stop: %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("entrypoint marker exists before cgroup assignment: stat error = %v", err)
	}
	if err := detachContainedWorker(cmd.Process.Pid); err != nil {
		t.Fatalf("detach traced worker: %v", err)
	}
	detached = true
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait for resumed worker: %v", err)
	}
	waited = true
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("entrypoint did not run after exec trace detach: %v", err)
	}
}

func TestKillAndDetachUnassignedWorkerDoesNotReleaseAfterKillFailure(t *testing.T) {
	wantKillErr := errors.New("simulated kill failure")
	detached := false
	err := killAndDetachUnassignedWorker(123, func() error {
		return wantKillErr
	}, func(int) error {
		detached = true
		return nil
	})
	if !errors.Is(err, wantKillErr) {
		t.Fatalf("cleanup error = %v, want kill failure", err)
	}
	if detached {
		t.Fatal("unassigned tracee was detached after SIGKILL failed")
	}
}

func TestKillAndDetachUnassignedWorkerDetachesAfterSuccessfulKill(t *testing.T) {
	detached := false
	err := killAndDetachUnassignedWorker(123, func() error {
		return nil
	}, func(pid int) error {
		if pid != 123 {
			t.Fatalf("detach PID = %d, want 123", pid)
		}
		detached = true
		return nil
	})
	if err != nil {
		t.Fatalf("kill and detach: %v", err)
	}
	if !detached {
		t.Fatal("successfully killed tracee was not detached")
	}
}

func TestFallbackWorkerCommandStartOnlyDisablesPtraceForPermissionErrors(t *testing.T) {
	cmd := exec.Command("/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	if !fallbackWorkerCommandStart(cmd, syscall.EPERM) {
		t.Fatal("fallbackWorkerCommandStart rejected ptrace permission error")
	}
	if cmd.SysProcAttr.Ptrace {
		t.Fatal("ptrace remained enabled after fallback")
	}

	cmd.SysProcAttr.Ptrace = true
	if fallbackWorkerCommandStart(cmd, errors.New("unrelated start failure")) {
		t.Fatal("fallbackWorkerCommandStart accepted unrelated start failure")
	}
	if !cmd.SysProcAttr.Ptrace {
		t.Fatal("ptrace was disabled for unrelated start failure")
	}
}

func TestProbeWorkerCgroupRootChecksRequiredControlFiles(t *testing.T) {
	for _, tc := range []struct {
		name            string
		missing         string
		malformedEvents bool
		removeFail      bool
		killWriteFail   bool
		want            bool
	}{
		{name: "all controls accessible", want: true},
		{name: "missing process membership", missing: "cgroup.procs"},
		{name: "missing kill control", missing: "cgroup.kill"},
		{name: "missing event state", missing: "cgroup.events"},
		{name: "malformed event state", malformedEvents: true},
		{name: "kill write failure", killWriteFail: true},
		{name: "probe cleanup failure", removeFail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			mkdirTemp := func(parent, pattern string) (string, error) {
				dir, err := os.MkdirTemp(parent, pattern)
				if err != nil {
					return "", err
				}
				for _, name := range []string{"cgroup.procs", "cgroup.kill", "cgroup.events"} {
					if name == tc.missing {
						continue
					}
					contents := []byte(nil)
					if name == "cgroup.events" && !tc.malformedEvents {
						contents = []byte("populated 0\nfrozen 0\n")
					}
					if name == "cgroup.events" && tc.malformedEvents {
						contents = []byte("frozen 0\n")
					}
					if err := os.WriteFile(filepath.Join(dir, name), contents, 0o600); err != nil {
						return "", err
					}
				}
				return dir, nil
			}
			openFile := func(path string, flags int) (io.Closer, error) {
				return os.OpenFile(path, flags, 0)
			}
			writeKill := func(path string) error {
				if tc.killWriteFail {
					return errors.New("simulated cgroup.kill write failure")
				}
				return writeCgroupKill(path)
			}
			remove := func(path string) error {
				if tc.removeFail {
					return errors.New("simulated cgroup probe cleanup failure")
				}
				// Real cgroupfs control files are virtual entries removed with
				// the cgroup directory. The regular-file fixture must remove
				// its backing files to model that rmdir behavior.
				return os.RemoveAll(path)
			}
			got := probeWorkerCgroupRootWith(root, mkdirTemp, openFile, writeKill, remove)
			if got != tc.want {
				t.Fatalf("probeWorkerCgroupRootWith = %v, want %v", got, tc.want)
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.removeFail && len(entries) != 0 {
				t.Fatalf("probe left %d entries behind", len(entries))
			}
		})
	}
}

func TestWorkerCgroupPopulatedState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   string
		want    bool
		wantErr bool
	}{
		{name: "empty", state: "0", want: false},
		{name: "populated", state: "1", want: true},
		{name: "invalid", state: "unknown", wantErr: true},
		{name: "missing", state: "", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFakeWorkerCgroup(t, tc.state)
			got, err := workerCgroupPopulated(dir)
			if (err != nil) != tc.wantErr {
				t.Fatalf("workerCgroupPopulated error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("workerCgroupPopulated = %v, want %v", got, tc.want)
			}
		})
	}
}

type cgroupControlWriteFunc func([]byte) (int, error)

func (write cgroupControlWriteFunc) Write(value []byte) (int, error) {
	return write(value)
}

func TestWriteCgroupControlRejectsShortWrites(t *testing.T) {
	if err := writeCgroupControl(io.Discard, "1"); err != nil {
		t.Fatalf("complete control write: %v", err)
	}

	if err := writeCgroupControl(cgroupControlWriteFunc(func(value []byte) (int, error) {
		return len(value) - 1, nil
	}), "123"); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short control write error = %v, want io.ErrShortWrite", err)
	}

	wantErr := errors.New("simulated control write failure")
	if err := writeCgroupControl(cgroupControlWriteFunc(func([]byte) (int, error) {
		return 0, wantErr
	}), "1"); !errors.Is(err, wantErr) {
		t.Fatalf("control write error = %v, want %v", err, wantErr)
	}
}

func TestLinuxWorkerCgroupTerminateUsesExistingControlFile(t *testing.T) {
	dir := t.TempDir()
	cgroup := &linuxWorkerCgroup{path: dir}
	if err := cgroup.terminate(); err == nil {
		t.Fatal("terminate succeeded without an existing cgroup.kill control file")
	}
	if _, err := os.Stat(filepath.Join(dir, "cgroup.kill")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("terminate created a missing cgroup.kill file: stat error = %v", err)
	}

	control := filepath.Join(dir, "cgroup.kill")
	if err := os.WriteFile(control, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cgroup.terminate(); err != nil {
		t.Fatalf("terminate existing cgroup.kill control: %v", err)
	}
	data, err := os.ReadFile(control)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "1" {
		t.Fatalf("cgroup.kill contents = %q, want %q", data, "1")
	}
}

func TestLinuxWorkerCgroupCloseRemovesEmptyCgroup(t *testing.T) {
	dir := writeFakeWorkerCgroup(t, "0")
	cgroup := &linuxWorkerCgroup{
		path: dir,
		// cgroupfs exposes virtual control files which disappear on rmdir;
		// regular temporary files need explicit removal to model that behavior.
		remove: func() error {
			if err := os.Remove(filepath.Join(dir, "cgroup.events")); err != nil {
				return err
			}
			if err := os.Remove(filepath.Join(dir, "cgroup.kill")); err != nil {
				return err
			}
			return os.Remove(dir)
		},
	}
	if err := cgroup.CloseContext(context.Background()); err != nil {
		t.Fatalf("CloseContext: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cgroup directory stat error = %v, want not-exist", err)
	}
	if err := cgroup.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestResolveCgroup2MountPrefersMostSpecificMountRoot(t *testing.T) {
	mountInfo := strings.Join([]string{
		"29 23 0:26 / /sys/fs/cgroup rw - cgroup2 cgroup rw",
		"30 23 0:26 /user.slice /run/cgroup-user rw - cgroup2 cgroup rw",
	}, "\n")
	got, ok := resolveCgroup2Mount(mountInfo, "/user.slice/neuron")
	if !ok || got != "/run/cgroup-user/neuron" {
		t.Fatalf("resolveCgroup2Mount = (%q, %v), want (%q, true)", got, ok, "/run/cgroup-user/neuron")
	}
}

func TestWorkerCgroupContainsPID(t *testing.T) {
	t.Run("member present", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte("101\n202\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		contains, err := workerCgroupContainsPID(dir, 202)
		if err != nil || !contains {
			t.Fatalf("workerCgroupContainsPID = (%v, %v), want (true, nil)", contains, err)
		}
	})

	t.Run("member absent", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte("101\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		contains, err := workerCgroupContainsPID(dir, 202)
		if err != nil || contains {
			t.Fatalf("workerCgroupContainsPID = (%v, %v), want (false, nil)", contains, err)
		}
	})

	t.Run("malformed membership", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte("101\nnot-a-pid\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := workerCgroupContainsPID(dir, 202); err == nil {
			t.Fatal("workerCgroupContainsPID accepted malformed membership")
		}
	})

	t.Run("malformed trailing entry after member", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte("202\nnot-a-pid\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := workerCgroupContainsPID(dir, 202); err == nil {
			t.Fatal("workerCgroupContainsPID accepted malformed trailing membership")
		}
	})

	t.Run("invalid requested PID", func(t *testing.T) {
		if _, err := workerCgroupContainsPID(t.TempDir(), 0); err == nil {
			t.Fatal("workerCgroupContainsPID accepted PID zero")
		}
	})
}

func TestWorkerCgroupPopulatedRejectsDuplicateState(t *testing.T) {
	dir := writeFakeWorkerCgroup(t, "1")
	if err := os.WriteFile(filepath.Join(dir, "cgroup.events"), []byte("populated 1\npopulated 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := workerCgroupPopulated(dir); err == nil {
		t.Fatal("workerCgroupPopulated accepted duplicate populated state")
	}
}

func TestResolveCgroup2MountUsesMountRootAndEscapedMountpoint(t *testing.T) {
	mountInfo := "29 23 0:26 /user.slice /run/cgroup\\040delegated rw,nosuid,nodev,noexec,relatime - cgroup2 cgroup rw"
	got, ok := resolveCgroup2Mount(mountInfo, "/user.slice/neuron")
	if !ok || got != "/run/cgroup delegated/neuron" {
		t.Fatalf("resolveCgroup2Mount = (%q, %v), want (%q, true)", got, ok, "/run/cgroup delegated/neuron")
	}
}

func TestResolveCgroup2MountRejectsPathOutsideMountRoot(t *testing.T) {
	mountInfo := "29 23 0:26 /user.slice /sys/fs/cgroup rw - cgroup2 cgroup rw"
	if got, ok := resolveCgroup2Mount(mountInfo, "/system.slice/neuron"); ok {
		t.Fatalf("resolveCgroup2Mount = %q, true; want no matching mount", got)
	}
}

func TestResolveCgroup2MountSupportsNamespaceRoot(t *testing.T) {
	mountInfo := "29 23 0:26 / /custom/cgroup rw - cgroup2 cgroup rw"
	got, ok := resolveCgroup2Mount(mountInfo, "/")
	if !ok || got != "/custom/cgroup" {
		t.Fatalf("resolveCgroup2Mount = (%q, %v), want (%q, true)", got, ok, "/custom/cgroup")
	}
}

func TestLinuxWorkerCgroupCancellationStillIssuesKill(t *testing.T) {
	dir := writeFakeWorkerCgroup(t, "1")
	cgroup := &linuxWorkerCgroup{path: dir}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := cgroup.CloseContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CloseContext error = %v, want context.Canceled", err)
	}
	kill, readErr := os.ReadFile(filepath.Join(dir, "cgroup.kill"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.TrimSpace(string(kill)) != "1" {
		t.Fatalf("cgroup.kill = %q, want 1", kill)
	}
	if _, statErr := os.Stat(dir); statErr != nil {
		t.Fatalf("cgroup removed before emptiness was confirmed: %v", statErr)
	}
}

func TestLinuxWorkerCgroupMalformedEventsDoNotReleaseContainment(t *testing.T) {
	dir := writeFakeWorkerCgroup(t, "invalid")
	cgroup := &linuxWorkerCgroup{path: dir}
	if err := cgroup.Close(); err == nil {
		t.Fatal("Close succeeded with malformed cgroup.events")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("cgroup directory removed despite uncertain population: %v", err)
	}
}

func TestLinuxCgroupContainmentKillsEscapedSessionDescendant(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if delegatedWorkerCgroupRoot() == "" {
		t.Skip("no writable delegated cgroup v2 with cgroup.kill")
	}
	cmd := exec.Command("/bin/sh", "-c", "setsid /bin/sh -c 'sleep 60 & echo $!; wait' & wait")
	configureProcessCommand(cmd)
	if err := prepareWorkerCommand(cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Ptrace {
		t.Skip("delegated cgroup disappeared before process preparation")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	containment, err := containWorkerProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("establish cgroup containment: %v", err)
	}
	line := make([]byte, 64)
	n, readErr := stdout.Read(line)
	if readErr != nil {
		_ = containment.Close()
		_ = cmd.Wait()
		t.Fatalf("read escaped descendant PID: %v", readErr)
	}
	fields := strings.Fields(string(line[:n]))
	if len(fields) == 0 {
		_ = containment.Close()
		_ = cmd.Wait()
		t.Fatalf("missing escaped descendant PID in %q", line[:n])
	}
	if _, err := os.Stat(filepath.Join("/proc", fields[0])); err != nil {
		_ = containment.Close()
		_ = cmd.Wait()
		t.Fatalf("escaped descendant %s did not start: %v", fields[0], err)
	}
	if err := containment.Close(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("close cgroup containment: %v", err)
	}
	_ = cmd.Wait()
	if pid, err := strconv.Atoi(fields[0]); err == nil {
		assertProcessStopped(t, pid)
	}
}

func TestResolveCgroup2MountAcceptsMountpointEndingInEscapedCharacter(t *testing.T) {
	mountInfo := "29 23 0:26 / /run/cgroup\\040 rw - cgroup2 cgroup rw"
	got, ok := resolveCgroup2Mount(mountInfo, "/worker")
	if !ok || got != "/run/cgroup /worker" {
		t.Fatalf("resolveCgroup2Mount = (%q, %v), want (%q, true)", got, ok, "/run/cgroup /worker")
	}
}

func TestUnescapeMountInfoPathRejectsTruncatedEscape(t *testing.T) {
	for _, value := range []string{"/run/cgroup\\", "/run/cgroup\\04", "/run/cgroup\\0x0"} {
		if got, ok := unescapeMountInfoPath(value); ok {
			t.Errorf("unescapeMountInfoPath(%q) = (%q, true), want rejection", value, got)
		}
	}
}

// TestWaitForWorkerExecStopContextHonorsCancellation verifies ptrace wait
// cannot pin startup indefinitely when the request or provider closes.
func TestWaitForWorkerExecStopContextHonorsCancellation(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exec sleep 30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := waitForWorkerExecStopContext(ctx, cmd.Process.Pid)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waitForWorkerExecStopContext = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("ptrace stop wait ignored cancellation for %s", elapsed)
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("kill child after cancelled wait: %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("sleep child unexpectedly exited successfully")
	}
}

func TestResumeContainedWorkerContextRejectsCancellationBeforeExecRelease(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	resumed := false
	err := resumeContainedWorkerContext(ctx, 123, func(int) error {
		resumed = true
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("resumeContainedWorkerContext = %v, want context.Canceled", err)
	}
	if resumed {
		t.Fatal("cancelled worker was released from its cgroup exec stop")
	}
}

func TestWaitForWorkerExecStopContextRejectsPreCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	err := waitForWorkerExecStopContext(ctx, 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitForWorkerExecStopContext = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("pre-cancelled ptrace wait took %s", elapsed)
	}
}
