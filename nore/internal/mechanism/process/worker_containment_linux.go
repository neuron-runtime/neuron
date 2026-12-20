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
	if cmd == nil || cmd.Process == nil {
		return nil, errors.New("process provider: started worker process is required")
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
		if assigned {
			_ = cgroup.terminate()
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = cgroup.waitEmpty(cleanupCtx)
			cancel()
		} else {
			_ = syscall.PtraceDetach(cmd.Process.Pid)
		}
		_ = os.Remove(dir)
		return nil, cause
	}

	if err := waitForWorkerExecStop(cmd.Process.Pid); err != nil {
		return fail(fmt.Errorf("wait for worker exec stop: %w", err), false)
	}
	if err := writeCgroupPID(filepath.Join(dir, "cgroup.procs"), cmd.Process.Pid); err != nil {
		return fail(fmt.Errorf("assign worker to cgroup: %w", err), false)
	}
	if err := syscall.PtraceDetach(cmd.Process.Pid); err != nil {
		return fail(fmt.Errorf("resume worker after cgroup assignment: %w", err), true)
	}
	return cgroup, nil
}

func waitForWorkerExecStop(pid int) error {
	for {
		var status syscall.WaitStatus
		waited, err := syscall.Wait4(pid, &status, syscall.WUNTRACED, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if waited != pid {
			return fmt.Errorf("waited for PID %d while expecting %d", waited, pid)
		}
		if !status.Stopped() || status.StopSignal() != syscall.SIGTRAP {
			return fmt.Errorf("worker PID %d stopped unexpectedly: %v", pid, status)
		}
		return nil
	}
}

func writeCgroupPID(path string, pid int) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(file, strconv.Itoa(pid))
	return errors.Join(writeErr, file.Close())
}

func delegatedWorkerCgroupRoot() string {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	var relative string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "0::") {
			relative = strings.TrimPrefix(line, "0::")
			break
		}
	}
	if relative == "" || !filepath.IsAbs(relative) {
		return ""
	}
	mount := "/sys/fs/cgroup"
	root := filepath.Clean(filepath.Join(mount, relative))
	rel, err := filepath.Rel(mount, root)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return ""
	}
	if _, err := os.Stat(filepath.Join(root, "cgroup.kill")); err != nil {
		return ""
	}

	// A writable mode bit is not sufficient on cgroupfs (the mount may be
	// read-only or the cgroup may not be delegated). Probe with a disposable
	// child cgroup and remove it before enabling ptrace at process launch.
	probe, err := os.MkdirTemp(root, ".neuron-probe-")
	if err != nil {
		return ""
	}
	_ = os.Remove(probe)
	return root
}

type linuxWorkerCgroup struct {
	path string
	mu sync.Mutex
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
	if err := os.Remove(c.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove worker cgroup %s: %w", c.path, err)
	}
	c.closed = true
	return nil
}

func (c *linuxWorkerCgroup) terminate() error {
	return os.WriteFile(filepath.Join(c.path, "cgroup.kill"), []byte("1"), 0)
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

func workerCgroupPopulated(path string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(path, "cgroup.events"))
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "populated" {
			continue
		}
		if len(fields) != 2 {
			return false, fmt.Errorf("invalid populated state line %q", line)
		}
		switch fields[1] {
		case "0":
			return false, nil
		case "1":
			return true, nil
		default:
			return false, fmt.Errorf("invalid populated value %q", fields[1])
		}
	}
	return false, errors.New("cgroup.events does not contain populated state")
}
