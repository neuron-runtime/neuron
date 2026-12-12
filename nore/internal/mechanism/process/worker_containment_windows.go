//go:build windows

package process

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// prepareWorkerCommand prevents capability-runtime code from running before
// the process has been assigned to its kill-on-close Job Object.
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
	handle windows.Handle
}

// windowsJobAccounting matches JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
// It is kept local because x/sys exposes the extended limit structure but
// not this smaller accounting structure on every supported architecture.
type windowsJobAccounting struct {
	TotalUserTime              int64
	TotalKernelTime            int64
	ThisPeriodTotalUserTime    int64
	ThisPeriodTotalKernelTime  int64
	TotalPageFaultCount        uint32
	TotalProcesses             uint32
	ActiveProcesses            uint32
	TotalTerminatedProcesses   uint32
}

// containWorkerProcess assigns the suspended process to a Job Object with
// KILL_ON_JOB_CLOSE before resuming its primary thread. Any setup failure
// terminates the suspended process and closes the Job Object.
func containWorkerProcess(cmd *exec.Cmd) (io.Closer, error) {
	if cmd == nil || cmd.Process == nil {
		return nil, errors.New("process provider: started worker process is required")
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("create worker Job Object: %w", err)
	}

	assigned := false
	fail := func(cause error) (io.Closer, error) {
		if assigned {
			_ = windows.TerminateJobObject(job, 1)
		} else {
			_ = cmd.Process.Kill()
		}
		_ = windows.CloseHandle(job)
		return nil, cause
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

// Close terminates any descendants still in the Job Object, waits until the
// active-process count reaches zero, then closes the final Job handle. A
// timeout is returned to the pool, which retains the generation pin fail-closed.
func (j *windowsJobContainment) Close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	job := j.handle
	j.handle = 0

	deadline := time.Now().Add(defaultShutdownTimeout)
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
			closeErr := windows.CloseHandle(job)
			return errors.Join(fmt.Errorf("query worker Job Object: %w", err), closeErr)
		}
		if accounting.ActiveProcesses == 0 {
			return windows.CloseHandle(job)
		}
		if !terminated {
			if err := windows.TerminateJobObject(job, 1); err != nil {
				closeErr := windows.CloseHandle(job)
				return errors.Join(fmt.Errorf("terminate remaining worker Job Object processes: %w", err), closeErr)
			}
			terminated = true
		}
		if time.Now().After(deadline) {
			closeErr := windows.CloseHandle(job)
			return errors.Join(errors.New("process provider: timed out waiting for worker Job Object processes to exit"), closeErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
