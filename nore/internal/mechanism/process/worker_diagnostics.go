package process

import (
	"errors"
	"os"
	"sort"
	"sync"
	"time"
)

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
	WaitError   string
}

var lateWorkerReaps struct {
	sync.Mutex
	nextID  uint64
	records map[uint64]ProcessDiagnostic
}

const maxProcessDiagnostics = 256

func trackLateWorkerReap(pid int, runtimeType, version, digest string, done <-chan workerWaitResult) {
	if done == nil {
		return
	}
	lateWorkerReaps.Lock()
	if lateWorkerReaps.records == nil {
		lateWorkerReaps.records = make(map[uint64]ProcessDiagnostic)
	}
	lateWorkerReaps.nextID++
	id := lateWorkerReaps.nextID
	lateWorkerReaps.records[id] = ProcessDiagnostic{
		ID: id, PID: pid, RuntimeType: runtimeType, Version: version,
		Digest: digest, State: "awaiting_reap", StartedAt: time.Now().UTC(),
	}
	pruneProcessDiagnosticsLocked()
	lateWorkerReaps.Unlock()

	go func() {
		result := <-done
		completed := time.Now().UTC()
		recordState := "reaped"
		waitError := ""
		exitCode := -1
		if result.state != nil {
			exitCode = result.state.ExitCode()
		} else {
			recordState = "wait_failed"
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
	ids := make([]uint64, 0, len(lateWorkerReaps.records))
	for id, record := range lateWorkerReaps.records {
		if record.State != "awaiting_reap" {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for len(lateWorkerReaps.records) > maxProcessDiagnostics && len(ids) > 0 {
		delete(lateWorkerReaps.records, ids[0])
		ids = ids[1:]
	}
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
