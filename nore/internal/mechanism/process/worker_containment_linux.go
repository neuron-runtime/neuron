//go:build linux

package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Linux worker containment uses delegated cgroup v2 when available. Ptrace
// stops the child at the exec boundary, allowing the provider to move it into
// the cgroup before any capability-runtime code can create descendants.
// Without a writable delegated cgroup that exposes cgroup.kill, Linux retains
// the existing process-group fallback.
func fallbackWorkerCommandStart(cmd *exec.Cmd, startErr error) bool {
	if cmd == nil || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Ptrace {
		return false
	}
	if !errors.Is(startErr, syscall.EPERM) && !errors.Is(startErr, syscall.EACCES) {
		return false
	}
	cmd.SysProcAttr.Ptrace = false
	return true
}

func prepareWorkerCommand(cmd *exec.Cmd) error {
	if cmd == nil {
		return errors.New("process provider: worker command is nil")
	}
	if delegatedWorkerCgroupRoot() == "" {
		return nil
	}
	attr := cmd.SysProcAttr
	if attr == nil {
		attr = &syscall.SysProcAttr{}
	}
	attr.Ptrace = true
	cmd.SysProcAttr = attr
	return nil
}

func containWorkerProcess(cmd *exec.Cmd) (io.Closer, error) {
	return containWorkerProcessContext(cmd, context.Background())
}

// containWorkerProcessContext makes the ptrace exec-stop wait part of the
// startup transaction. The caller must keep the same OS thread locked from
// cmd.Start through this function: PTRACE_TRACEME binds the child to that
// tracer thread, and Wait4/PtraceDetach from a different thread can return
// ESRCH while leaving the child stopped. If startup is cancelled while the
// tracee is stopped, the failure path kills/detaches it and the caller remains
// responsible for reaping it before releasing the generation pin.
func containWorkerProcessContext(cmd *exec.Cmd, ctx context.Context) (io.Closer, error) {
	if cmd == nil || cmd.Process == nil {
		return nil, errors.New("process provider: started worker process is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Ptrace {
		return nil, nil
	}

	root := delegatedWorkerCgroupRoot()
	if root == "" {
		return nil, errors.New("process provider: delegated cgroup v2 disappeared after worker was started with exec tracing")
	}
	dir, err := os.MkdirTemp(root, "neuron-worker-")
	if err != nil {
		return nil, fmt.Errorf("create worker cgroup: %w", err)
	}
	cgroup := &linuxWorkerCgroup{path: dir}

	fail := func(cause error, assigned bool) (io.Closer, error) {
		var cleanupErr error
		if assigned {
			if err := cgroup.terminate(); err != nil {
				cleanupErr = errors.Join(cleanupErr, fmt.Errorf("kill partially assigned worker cgroup: %w", err))
			}
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := cgroup.waitEmpty(cleanupCtx); err != nil {
				cleanupErr = errors.Join(cleanupErr, fmt.Errorf("wait for partially assigned worker cgroup: %w", err))
			}
			cancel()
		} else {
			// The tracee has not been released to execute uncontained code.
			// Never detach it unless SIGKILL was successfully queued (or the
			// process is already gone). If Kill fails for a reason other than
			// ProcessDone, keep the tracee stopped so startup rollback can retry
			// termination; detaching here would let uncontained code run.
			if err := killAndDetachUnassignedWorker(cmd.Process.Pid, cmd.Process.Kill, syscall.PtraceDetach); err != nil {
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
		removeErr := os.Remove(dir)
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("remove failed worker cgroup: %w", removeErr))
		}
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			// The cgroup still exists, so preserve its cleanup handle. The
			// caller will retry cgroup.kill, emptiness confirmation and removal
			// as part of its process-start rollback transaction.
			return cgroup, errors.Join(cause, cleanupErr)
		}
		// The cgroup directory is gone. Remaining process cleanup is owned by
		// the caller's process wait/termination transaction, not this handle.
		return nil, errors.Join(cause, cleanupErr)
	}

	if err := waitForWorkerExecStopContext(ctx, cmd.Process.Pid); err != nil {
		return fail(fmt.Errorf("wait for worker exec stop: %w", err), false)
	}
	// Cancellation may race with delivery of the ptrace exec-stop. Keep the
	// tracee stopped and roll it back instead of assigning and releasing a
	// worker whose startup transaction has already been cancelled.
	if err := ctx.Err(); err != nil {
		return fail(fmt.Errorf("worker startup cancelled before cgroup assignment: %w", err), false)
	}
	if err := writeCgroupPID(filepath.Join(dir, "cgroup.procs"), cmd.Process.Pid); err != nil {
		return fail(fmt.Errorf("assign worker to cgroup: %w", err), false)
	}
	assigned, err := workerCgroupContainsPID(dir, cmd.Process.Pid)
	if err != nil {
		return fail(fmt.Errorf("verify worker cgroup assignment: %w", err), true)
	}
	if !assigned {
		return fail(fmt.Errorf("verify worker cgroup assignment: PID %d is absent from cgroup.procs", cmd.Process.Pid), true)
	}
	if err := resumeContainedWorkerContext(ctx, cmd.Process.Pid, detachContainedWorker); err != nil {
		return fail(fmt.Errorf("resume worker after cgroup assignment: %w", err), true)
	}
	return cgroup, nil
}

// killAndDetachUnassignedWorker keeps a tracee stopped if termination cannot
// be queued. Detaching after a failed kill would release an uncontained worker
// to execute arbitrary entrypoint code outside the intended cgroup.
func killAndDetachUnassignedWorker(pid int, kill func() error, detach func(int) error) error {
	if kill == nil || detach == nil {
		return errors.New("process provider: kill and detach operations are required")
	}
	killErr := kill()
	if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
		return fmt.Errorf("kill uncontained traced worker: %w", killErr)
	}
	if err := detach(pid); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("detach killed worker: %w", err)
	}
	return nil
}

// detachContainedWorker releases the exec trace after the worker has been
// moved into its dedicated cgroup. ESRCH means the tracee is no longer in a
// ptrace-stop (most commonly because it exited while the parent was handling
// the stop); it is safe to continue because cgroup assignment is already
// complete and the cgroup remains the authoritative containment boundary.
func detachContainedWorker(pid int) error {
	err := syscall.PtraceDetach(pid)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// resumeContainedWorkerContext makes the final cancellation check after cgroup
// assignment and immediately before releasing the ptrace stop. The caller must
// keep the tracee stopped and roll back its cgroup if this check fails.
func resumeContainedWorkerContext(ctx context.Context, pid int, resume func(int) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if resume == nil {
		return errors.New("process provider: worker resume operation is required")
	}
	return resume(pid)
}

func waitForWorkerExecStop(pid int) error {
	return waitForWorkerExecStopContext(context.Background(), pid)
}

// waitForWorkerExecStopContext uses non-blocking waitpid polling because a
// blocking Wait4 cannot be interrupted by Go context cancellation. The child
// remains ptrace-stopped until the caller assigns it to its cgroup and detaches.
func waitForWorkerExecStopContext(ctx context.Context, pid int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var status syscall.WaitStatus
		waited, err := syscall.Wait4(pid, &status, syscall.WUNTRACED|syscall.WNOHANG, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if waited == pid {
			if !status.Stopped() || status.StopSignal() != syscall.SIGTRAP {
				return fmt.Errorf("worker PID %d stopped unexpectedly: %v", pid, status)
			}
			return nil
		}
		if waited != 0 {
			return fmt.Errorf("waited for PID %d while expecting %d", waited, pid)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func writeCgroupPID(path string, pid int) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	writeErr := writeCgroupControl(file, strconv.Itoa(pid))
	return errors.Join(writeErr, file.Close())
}

// writeCgroupControl rejects short writes even when a writer incorrectly
// returns a nil error. cgroupfs control files are command interfaces: silently
// accepting a partial PID or kill command would make containment state
// ambiguous.
func writeCgroupControl(writer io.Writer, value string) error {
	written, err := io.WriteString(writer, value)
	if err != nil {
		return err
	}
	if written != len(value) {
		return io.ErrShortWrite
	}
	return nil
}

func delegatedWorkerCgroupRoot() string {
	cgroupData, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	var current string
	for _, line := range strings.Split(string(cgroupData), "\n") {
		if strings.HasPrefix(line, "0::") {
			current = strings.TrimPrefix(line, "0::")
			break
		}
	}
	if !filepath.IsAbs(current) {
		return ""
	}
	mountInfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	root, ok := resolveCgroup2Mount(string(mountInfo), current)
	if !ok {
		return ""
	}
	// A writable mode bit is not sufficient on cgroupfs (the mount may be
	// read-only or the cgroup may not be delegated). Probe the exact control
	// files used by worker containment in a disposable child cgroup before
	// enabling ptrace at process launch.
	if !probeWorkerCgroupRoot(root) {
		return ""
	}
	return root
}

// probeWorkerCgroupRoot verifies that a child cgroup can be created, that its
// membership and event files are accessible, that cgroup.kill can be opened
// for writing, and that the probe can be removed. It does not move or signal
// any process, so probing cannot alter the provider's own cgroup membership.
func probeWorkerCgroupRoot(root string) bool {
	return probeWorkerCgroupRootWith(
		root,
		os.MkdirTemp,
		func(path string, flags int) (io.Closer, error) {
			return os.OpenFile(path, flags, 0)
		},
		writeCgroupKill,
		os.Remove,
	)
}

func probeWorkerCgroupRootWith(
	root string,
	mkdirTemp func(string, string) (string, error),
	openFile func(string, int) (io.Closer, error),
	writeKill func(string) error,
	remove func(string) error,
) bool {
	if mkdirTemp == nil || openFile == nil || writeKill == nil || remove == nil {
		return false
	}
	probe, err := mkdirTemp(root, ".neuron-probe-")
	if err != nil {
		return false
	}
	var probeErr error
	for _, file := range []struct {
		name  string
		flags int
	}{
		{name: "cgroup.procs", flags: os.O_WRONLY},
		{name: "cgroup.kill", flags: os.O_WRONLY},
		{name: "cgroup.events", flags: os.O_RDONLY},
	} {
		handle, openErr := openFile(filepath.Join(probe, file.name), file.flags)
		if openErr != nil {
			probeErr = errors.Join(probeErr, fmt.Errorf("open %s: %w", file.name, openErr))
			continue
		}
		if handle == nil {
			probeErr = errors.Join(probeErr, fmt.Errorf("open %s: returned a nil handle", file.name))
			continue
		}
		if closeErr := handle.Close(); closeErr != nil {
			probeErr = errors.Join(probeErr, fmt.Errorf("close %s: %w", file.name, closeErr))
		}
	}
	if populated, eventsErr := workerCgroupPopulated(probe); eventsErr != nil {
		probeErr = errors.Join(probeErr, fmt.Errorf("read cgroup.events state: %w", eventsErr))
	} else if populated {
		probeErr = errors.Join(probeErr, errors.New("new cgroup unexpectedly reports populated processes"))
	}
	// Startup verifies membership by reading cgroup.procs before releasing
	// the ptrace stop. Exercise that read path during capability discovery too.
	if _, membershipErr := workerCgroupContainsPID(probe, 1); membershipErr != nil {
		probeErr = errors.Join(probeErr, fmt.Errorf("read cgroup.procs state: %w", membershipErr))
	}
	// The disposable cgroup is empty, so writing "1" to cgroup.kill is
	// harmless and verifies the operation used during real teardown rather
	// than treating a successful O_WRONLY open as sufficient evidence.
	if killErr := writeKill(filepath.Join(probe, "cgroup.kill")); killErr != nil {
		probeErr = errors.Join(probeErr, fmt.Errorf("exercise cgroup.kill: %w", killErr))
	}
	if removeErr := remove(probe); removeErr != nil {
		// Do not enable traced launches when the capability probe leaves
		// state behind. A leaked probe directory is evidence that cleanup
		// permissions are not sufficient for safe lifecycle management.
		return false
	}
	return probeErr == nil
}

// resolveCgroup2Mount maps the process's unified-hierarchy path through the
// cgroup2 mount root. Hard-coding /sys/fs/cgroup is incorrect in containers,
// bind-mounted cgroup namespaces, and hosts with a non-default mountpoint.
func resolveCgroup2Mount(mountInfo, current string) (string, bool) {
	if !filepath.IsAbs(current) {
		return "", false
	}
	bestRoot := ""
	bestMountPoint := ""
	for _, line := range strings.Split(mountInfo, "\n") {
		fields := strings.Fields(line)
		separator := -1
		for i, field := range fields {
			if field == "-" {
				separator = i
				break
			}
		}
		if separator < 6 || separator+1 >= len(fields) || fields[separator+1] != "cgroup2" {
			continue
		}
		mountRoot, okRoot := unescapeMountInfoPath(fields[3])
		mountPoint, okPoint := unescapeMountInfoPath(fields[4])
		if !okRoot || !okPoint || !filepath.IsAbs(mountRoot) || !filepath.IsAbs(mountPoint) {
			continue
		}
		mountRoot = filepath.Clean(mountRoot)
		mountPoint = filepath.Clean(mountPoint)
		relative := current
		if mountRoot != "/" {
			if current != mountRoot && !strings.HasPrefix(current, strings.TrimSuffix(mountRoot, "/")+"/") {
				continue
			}
			relative = strings.TrimPrefix(current, mountRoot)
		}
		relative = strings.TrimPrefix(relative, string(os.PathSeparator))
		resolved := filepath.Clean(filepath.Join(mountPoint, relative))
		within, err := filepath.Rel(mountPoint, resolved)
		if err != nil || within == ".." || strings.HasPrefix(within, ".."+string(os.PathSeparator)) {
			continue
		}
		if len(mountRoot) > len(bestRoot) {
			bestRoot = mountRoot
			bestMountPoint = resolved
		}
	}
	if bestMountPoint == "" {
		return "", false
	}
	return bestMountPoint, true
}

func unescapeMountInfoPath(value string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(value); {
		if value[i] != 92 {
			b.WriteByte(value[i])
			i++
			continue
		}
		if i+4 > len(value) {
			return "", false
		}
		encoded := value[i+1 : i+4]
		var decoded byte
		switch encoded {
		case "040":
			decoded = ' '
		case "011":
			decoded = 9
		case "012":
			decoded = 10
		case "134":
			decoded = 92
		default:
			return "", false
		}
		b.WriteByte(decoded)
		i += 4
	}
	return b.String(), true
}

type linuxWorkerCgroup struct {
	path   string
	remove func() error
	mu     sync.Mutex
	closed bool
}

func (c *linuxWorkerCgroup) WaitForWorkerDescendants(ctx context.Context) error {
	return c.CloseContext(ctx)
}

func (c *linuxWorkerCgroup) Close() error {
	return c.CloseContext(context.Background())
}

func (c *linuxWorkerCgroup) CloseContext(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.terminate(); err != nil {
		return fmt.Errorf("kill worker cgroup: %w", err)
	}
	if err := c.waitEmpty(ctx); err != nil {
		return err
	}
	remove := c.remove
	if remove == nil {
		remove = func() error { return os.Remove(c.path) }
	}
	if err := remove(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove worker cgroup %s: %w", c.path, err)
	}
	c.closed = true
	return nil
}

func writeCgroupKill(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	writeErr := writeCgroupControl(file, "1")
	closeErr := file.Close()
	if writeErr != nil {
		writeErr = fmt.Errorf("write %s: %w", path, writeErr)
	}
	if closeErr != nil {
		closeErr = fmt.Errorf("close %s: %w", path, closeErr)
	}
	return errors.Join(writeErr, closeErr)
}

func (c *linuxWorkerCgroup) terminate() error {
	return writeCgroupKill(filepath.Join(c.path, "cgroup.kill"))
}

func (c *linuxWorkerCgroup) waitEmpty(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		populated, err := workerCgroupPopulated(c.path)
		if err != nil {
			return fmt.Errorf("inspect worker cgroup %s: %w", c.path, err)
		}
		if !populated {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("wait for worker cgroup %s to empty: %w", c.path, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for worker cgroup %s to empty: %w", c.path, ctx.Err())
		case <-ticker.C:
		}
	}
}

// workerCgroupContainsPID confirms that the stopped worker is actually a
// member of its dedicated cgroup before ptrace is detached and its entrypoint
// can execute. A successful cgroup.procs write is expected to be sufficient,
// but read-back makes unexpected kernel/filesystem behavior fail closed.
func workerCgroupContainsPID(path string, pid int) (bool, error) {
	if pid <= 0 {
		return false, fmt.Errorf("invalid worker PID %d", pid)
	}
	data, err := os.ReadFile(filepath.Join(path, "cgroup.procs"))
	if err != nil {
		return false, err
	}
	contains := false
	for _, field := range strings.Fields(string(data)) {
		memberPID, parseErr := strconv.Atoi(field)
		if parseErr != nil || memberPID <= 0 {
			return false, fmt.Errorf("invalid PID %q in cgroup.procs", field)
		}
		if memberPID == pid {
			contains = true
		}
	}
	return contains, nil
}

func workerCgroupPopulated(path string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(path, "cgroup.events"))
	if err != nil {
		return false, err
	}
	found := false
	populated := false
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "populated" {
			continue
		}
		if found {
			return false, errors.New("cgroup.events contains duplicate populated state")
		}
		found = true
		if len(fields) != 2 {
			return false, fmt.Errorf("invalid populated state line %q", line)
		}
		switch fields[1] {
		case "0":
			populated = false
		case "1":
			populated = true
		default:
			return false, fmt.Errorf("invalid populated value %q", fields[1])
		}
	}
	if !found {
		return false, errors.New("cgroup.events does not contain populated state")
	}
	return populated, nil
}

func workerCommandNeedsThreadLock(cmd *exec.Cmd) bool {
	return cmd != nil && cmd.SysProcAttr != nil && cmd.SysProcAttr.Ptrace
}
