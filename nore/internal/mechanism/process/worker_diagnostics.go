package process

import (
	"sort"
	"sync"
	"time"
)

// ProcessDiagnosticAwaitingReap identifies a worker whose operating-system wait
// has not yet returned.
const ProcessDiagnosticAwaitingReap = "awaiting_reap"

// ProcessDiagnosticReaped identifies a worker with a confirmed process exit.
const ProcessDiagnosticReaped = "reaped"

// ProcessDiagnosticWaitFailed identifies a wait that returned without a usable
// process exit status.
const ProcessDiagnosticWaitFailed = "wait_failed"

// ProcessDiagnostic is a durable, read-only record for a worker whose startup
// rollback timed out while waiting for the operating system to reap it.
// A pending record is updated when the sole cmd.Wait owner eventually returns.
// Records are process-local diagnostics; they are not proof that descendants
// have exited or that a generation pin may be released.
type ProcessDiagnostic struct {
	ID          uint64
	PID         int
	RuntimeType string
	Version     string
	Digest      string
	State       string
	StartedAt   time.Time
	CompletedAt time.Time
	ExitCode    int
	// ReapError explains why the synchronous reap attempt handed ownership to
	// the background Wait goroutine. WaitError records the eventual Wait result.
	ReapError string
	WaitError string
}

var lateWorkerReaps struct {
	sync.Mutex
	nextID  uint64
	dropped uint64
	records map[uint64]ProcessDiagnostic
}

const maxProcessDiagnostics = 256

func trackLateWorkerReap(pid int, runtimeType, version, digest string, reapErr error, done <-chan workerWaitResult) {
	trackLateWorkerReapWithObserver(pid, runtimeType, version, digest, reapErr, done, nil)
}

func trackLateWorkerReapWithObserver(
	pid int, runtimeType, version, digest string, reapErr error,
	done <-chan workerWaitResult, observer func(workerWaitResult),
) {
	if done == nil {
		return
	}
	lateWorkerReaps.Lock()
	if lateWorkerReaps.records == nil {
		lateWorkerReaps.records = make(map[uint64]ProcessDiagnostic)
	}
	lateWorkerReaps.nextID++
	id := lateWorkerReaps.nextID
	reapError := ""
	if reapErr != nil {
		reapError = reapErr.Error()
	}
	lateWorkerReaps.records[id] = ProcessDiagnostic{
		ID: id, PID: pid, RuntimeType: runtimeType, Version: version,
		Digest: digest, State: ProcessDiagnosticAwaitingReap, StartedAt: time.Now().UTC(),
		ExitCode: -1, ReapError: reapError,
	}
	pruneProcessDiagnosticsLocked()
	lateWorkerReaps.Unlock()

	go func() {
		result := <-done
		if observer != nil {
			observer(result)
		}
		completed := time.Now().UTC()
		recordState := ProcessDiagnosticReaped
		waitError := ""
		exitCode := -1
		if result.state != nil {
			exitCode = result.state.ExitCode()
		} else {
			recordState = ProcessDiagnosticWaitFailed
			waitError = "wait completed without an exit status"
		}
		if result.err != nil {
			waitError = result.err.Error()
		}
		lateWorkerReaps.Lock()
		record, ok := lateWorkerReaps.records[id]
		if ok {
			record.State = recordState
			record.CompletedAt = completed
			record.ExitCode = exitCode
			record.WaitError = waitError
			lateWorkerReaps.records[id] = record
		}
		pruneProcessDiagnosticsLocked()
		lateWorkerReaps.Unlock()
	}()
}

func pruneProcessDiagnosticsLocked() {
	if len(lateWorkerReaps.records) <= maxProcessDiagnostics {
		return
	}
	// Retain the newest records, preferring to evict completed observations
	// before unresolved waits. The registry is diagnostic, not the owner of
	// process or containment resources, so even unresolved records must have
	// a hard memory bound under repeated stuck-process incidents.
	ids := make([]uint64, 0, len(lateWorkerReaps.records))
	for id, record := range lateWorkerReaps.records {
		if record.State != ProcessDiagnosticAwaitingReap {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for len(lateWorkerReaps.records) > maxProcessDiagnostics {
		if len(ids) == 0 {
			ids = make([]uint64, 0, len(lateWorkerReaps.records))
			for id := range lateWorkerReaps.records {
				ids = append(ids, id)
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		}
		delete(lateWorkerReaps.records, ids[0])
		ids = ids[1:]
		lateWorkerReaps.dropped++
	}
}

// ProcessDiagnosticStats summarizes registry retention and truncation. A
// non-zero Dropped count means older diagnostic records were evicted to keep
// process-local observability memory bounded; it says nothing about whether
// the corresponding OS processes or containment resources still exist.
type ProcessDiagnosticStats struct {
	Retained   int
	Pending    int
	Reaped     int
	WaitFailed int
	Dropped    uint64
}

func ProcessDiagnosticsStats() ProcessDiagnosticStats {
	lateWorkerReaps.Lock()
	defer lateWorkerReaps.Unlock()
	stats := ProcessDiagnosticStats{
		Retained: len(lateWorkerReaps.records),
		Dropped:  lateWorkerReaps.dropped,
	}
	for _, record := range lateWorkerReaps.records {
		switch record.State {
		case ProcessDiagnosticAwaitingReap:
			stats.Pending++
		case ProcessDiagnosticReaped:
			stats.Reaped++
		case ProcessDiagnosticWaitFailed:
			stats.WaitFailed++
		}
	}
	return stats
}

// ProcessDiagnostics returns a stable snapshot of late worker-reap records.
// It never performs cleanup and must not be used as authorization to release
// a generation pin: containment and descendant cleanup remain separate proofs.
func ProcessDiagnostics() []ProcessDiagnostic {
	lateWorkerReaps.Lock()
	defer lateWorkerReaps.Unlock()
	out := make([]ProcessDiagnostic, 0, len(lateWorkerReaps.records))
	for _, record := range lateWorkerReaps.records {
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
