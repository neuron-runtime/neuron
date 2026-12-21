//go:build windows

package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// prepareWorkerCommand prevents capability-runtime code from running before
// the process has been assigned to its kill-on-close Job Object.
func fallbackWorkerCommandStart(cmd *exec.Cmd, startErr error) bool { return false }

func prepareWorkerCommand(cmd *exec.Cmd) error {
	if cmd == nil {
		return errors.New("process provider: worker command is nil")
	}
	attr := cmd.SysProcAttr
	if attr == nil {
		attr = &syscall.SysProcAttr{}
	}
	attr.CreationFlags |= windows.CREATE_SUSPENDED
	cmd.SysProcAttr = attr
	return nil
}

type windowsJobContainment struct {
	mu     sync.Mutex
	handle windows.Handle
}

// windowsJobAccounting matches JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
// It is kept local because x/sys exposes the extended limit structure but
// not this smaller accounting structure on every supported architecture.
type windowsJobAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// containWorkerProcess assigns the suspended process to a Job Object with
// KILL_ON_JOB_CLOSE before resuming its primary thread. Any setup failure
// terminates the suspended process and closes the Job Object.
func containWorkerProcess(cmd *exec.Cmd) (io.Closer, error) {
	return containWorkerProcessContext(cmd, context.Background())
}

// Windows process creation is suspended until Job Object assignment; context
// cancellation is handled by the launch rollback path after this bounded setup.
func containWorkerProcessContext(cmd *exec.Cmd, ctx context.Context) (io.Closer, error) {
	if cmd == nil || cmd.Process == nil {
		return nil, errors.New("process provider: started worker process is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		killErr := cmd.Process.Kill()
		return nil, errors.Join(fmt.Errorf("contain suspended worker: %w", err), killErr)
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		killErr := cmd.Process.Kill()
		return nil, errors.Join(fmt.Errorf("create worker Job Object: %w", err), killErr)
	}

	assigned := false
	fail := func(cause error) (io.Closer, error) {
		var cleanupErr error
		if assigned {
			cleanupErr = terminateAndCloseWorkerJob(job)
			if cleanupErr != nil {
				// Keep the Job handle reachable. The caller's launch rollback
				// transaction will retry termination and close before it can
				// release the generation pin.
				return &windowsJobContainment{handle: job}, errors.Join(cause, cleanupErr)
			}
		} else {
			killErr := cmd.Process.Kill()
			closeErr := windows.CloseHandle(job)
			cleanupErr = errors.Join(killErr, closeErr)
			if closeErr != nil {
				// The process was never assigned, so the Job is empty, but a
				// failed CloseHandle still leaves a native resource whose
				// ownership must remain explicit. Return it to startup rollback
				// rather than losing the only retry handle.
				return &windowsJobContainment{handle: job}, errors.Join(cause, cleanupErr)
			}
		}
		return nil, errors.Join(cause, cleanupErr)
	}

	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	); err != nil {
		return fail(fmt.Errorf("configure worker Job Object: %w", err))
	}

	process, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err != nil {
		return fail(fmt.Errorf("open suspended worker process: %w", err))
	}
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		_ = windows.CloseHandle(process)
		return fail(fmt.Errorf("assign suspended worker to Job Object: %w", err))
	}
	assigned = true
	if err := windows.CloseHandle(process); err != nil {
		return fail(fmt.Errorf("close worker process handle: %w", err))
	}

	threadID, err := suspendedPrimaryThreadID(uint32(cmd.Process.Pid))
	if err != nil {
		return fail(err)
	}
	thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, threadID)
	if err != nil {
		return fail(fmt.Errorf("open suspended worker primary thread: %w", err))
	}
	if err := ctx.Err(); err != nil {
		_ = windows.CloseHandle(thread)
		return fail(fmt.Errorf("contain suspended worker: %w", err))
	}
	previousSuspendCount, resumeErr := windows.ResumeThread(thread)
	closeThreadErr := windows.CloseHandle(thread)
	if resumeErr != nil {
		return fail(fmt.Errorf("resume worker primary thread: %w", resumeErr))
	}
	if closeThreadErr != nil {
		return fail(fmt.Errorf("close worker primary thread handle: %w", closeThreadErr))
	}
	if previousSuspendCount != 1 {
		return fail(fmt.Errorf("worker primary thread suspend count was %d, want exactly 1", previousSuspendCount))
	}

	return &windowsJobContainment{handle: job}, nil
}

// terminateAndCloseWorkerJob is used when containment setup fails after
// assignment. Closing KILL_ON_JOB_CLOSE is a final safety net, but it is not
// sufficient evidence that descendants have exited before the caller releases
// generation resources. Confirm the Job Object's active-process count reaches
// zero before returning success.
func terminateAndCloseWorkerJob(job windows.Handle) error {
	if job == 0 {
		return nil
	}
	queryActive := func() (uint32, error) {
		var accounting windowsJobAccounting
		if err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&accounting)),
			uint32(unsafe.Sizeof(accounting)),
			nil,
		); err != nil {
			return 0, fmt.Errorf("query worker Job Object during failed setup: %w", err)
		}
		return accounting.ActiveProcesses, nil
	}

	active, err := queryActive()
	if err != nil {
		return err
	}
	if active > 0 {
		if err := windows.TerminateJobObject(job, 1); err != nil {
			return fmt.Errorf("terminate worker Job Object after setup failure: %w", err)
		}
		deadline := time.Now().Add(defaultShutdownTimeout)
		for active > 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
			active, err = queryActive()
			if err != nil {
				return err
			}
		}
		if active > 0 {
			return fmt.Errorf("worker Job Object still has %d active processes after %s", active, defaultShutdownTimeout)
		}
	}
	// Do not close the final handle after an uncertain query/termination.
	// KILL_ON_JOB_CLOSE is a safety net, not proof that descendants were
	// observed exiting; retain the handle so the rollback owner can retry.
	if err := windows.CloseHandle(job); err != nil {
		return fmt.Errorf("close failed worker Job Object: %w", err)
	}
	return nil
}

func suspendedPrimaryThreadID(processID uint32) (uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return 0, fmt.Errorf("snapshot worker threads: %w", err)
	}
	defer windows.CloseHandle(snapshot)

	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	if err := windows.Thread32First(snapshot, &entry); err != nil {
		return 0, fmt.Errorf("enumerate worker primary thread: %w", err)
	}
	for {
		if entry.OwnerProcessID == processID {
			return entry.ThreadID, nil
		}
		if err := windows.Thread32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return 0, fmt.Errorf("continue worker thread enumeration: %w", err)
		}
	}
	return 0, errors.New("process provider: suspended worker primary thread was not found")
}

// Close terminates any descendants still in the Job Object and waits until
// the active-process count reaches zero. CloseContext additionally observes
// the provider shutdown deadline. If confirmation is interrupted, the
// containment object retains its Job handle so shutdown can retry the join.
func (j *windowsJobContainment) Close() error {
	return j.CloseContext(context.Background())
}

// WaitForWorkerDescendants uses the Job Object as the authoritative process
// tree. Closing the final handle terminates and joins descendants, including
// processes that have changed their process group or session.
func (j *windowsJobContainment) WaitForWorkerDescendants(ctx context.Context) error {
	return j.CloseContext(ctx)
}

func (j *windowsJobContainment) CloseContext(ctx context.Context) error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultShutdownTimeout)
		defer cancel()
	}
	job := j.handle
	j.handle = 0

	closeJob := func(cause error) error {
		// A failed query, termination, or caller wait is not proof that the
		// Job Object is empty. Keep the handle attached to this containment
		// object so the pool's retained-containment path can retry. Closing it
		// here would trigger KILL_ON_JOB_CLOSE but discard the only handle that
		// can confirm every descendant has exited.
		j.handle = job
		return cause
	}
	terminated := false
	for {
		var accounting windowsJobAccounting
		if err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&accounting)),
			uint32(unsafe.Sizeof(accounting)),
			nil,
		); err != nil {
			return closeJob(fmt.Errorf("query worker Job Object: %w", err))
		}
		if accounting.ActiveProcesses == 0 {
			if err := windows.CloseHandle(job); err != nil {
				j.handle = job
				return fmt.Errorf("close worker Job Object: %w", err)
			}
			return nil
		}
		if !terminated {
			if err := windows.TerminateJobObject(job, 1); err != nil {
				return closeJob(fmt.Errorf("terminate remaining worker Job Object processes: %w", err))
			}
			terminated = true
		}
		if err := ctx.Err(); err != nil {
			return closeJob(fmt.Errorf("wait for worker Job Object processes: %w", err))
		}
		select {
		case <-ctx.Done():
			return closeJob(fmt.Errorf("wait for worker Job Object processes: %w", ctx.Err()))
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func workerCommandNeedsThreadLock(*exec.Cmd) bool { return false }

