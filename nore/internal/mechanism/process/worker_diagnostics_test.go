package process

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestLateWorkerReapDiagnosticsTrackPendingAndCompletedWait(t *testing.T) {
	releaseWait := make(chan struct{})
	waitResult := make(chan struct{})
	waitErr := errors.New("termination request did not confirm exit")
	reapErr := reapStartedWorker(
		func() (*os.ProcessState, error) {
			<-releaseWait
			close(waitResult)
			return &os.ProcessState{}, nil
		},
		func() error { return waitErr },
		10*time.Millisecond,
		424242, "example", "1.2.3", "sha256:test",
	)
	if !errors.Is(reapErr, waitErr) {
		t.Fatalf("reap error = %v, want termination uncertainty %v", reapErr, waitErr)
	}

	diagnostics := ProcessDiagnostics()
	var record ProcessDiagnostic
	found := false
	for _, got := range diagnostics {
		if got.PID == 424242 {
			record, found = got, true
		}
	}
	if !found {
		t.Fatal("timed-out worker reap was not registered")
	}
	if record.RuntimeType != "example" || record.Version != "1.2.3" ||
		record.Digest != "sha256:test" || record.State != "awaiting_reap" || !record.CompletedAt.IsZero() {
		t.Fatalf("unexpected pending diagnostic: %+v", record)
	}

	close(releaseWait)
	select {
	case <-waitResult:
	case <-time.After(time.Second):
		t.Fatal("late process wait did not complete")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, got := range ProcessDiagnostics() {
			if got.ID == record.ID {
				if got.State != "reaped" || got.CompletedAt.IsZero() {
					t.Fatalf("unexpected completed diagnostic: %+v", got)
				}
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("late wait completion was not reflected in diagnostics")
}

func TestLateWorkerReapDiagnosticsRetainWaitFailure(t *testing.T) {
	done := make(chan workerWaitResult, 1)
	trackLateWorkerReap(424243, "example", "1.2.3", "sha256:test", done)
	done <- workerWaitResult{err: errors.New("wait failed")}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, record := range ProcessDiagnostics() {
			if record.PID == 424243 {
				if record.State != "wait_failed" || record.WaitError == "" {
					t.Fatalf("unexpected failed diagnostic: %+v", record)
				}
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("late wait failure was not reflected in diagnostics")
}

func TestReapStartedWorkerPreservesTerminationErrorForContainmentDecision(t *testing.T) {
	terminationErr := errors.New("termination request raced with exit")
	releaseWait := make(chan struct{})
	err := reapStartedWorker(
		func() (*os.ProcessState, error) {
			<-releaseWait
			return &os.ProcessState{}, nil
		},
		func() error {
			close(releaseWait)
			return terminationErr
		},
		100*time.Millisecond,
		424244, "example", "1.2.3", "sha256:test",
	)
	if !errors.Is(err, terminationErr) {
		t.Fatalf("reap error = %v, want termination error %v for caller containment decision", err, terminationErr)
	}
}

func TestProcessDiagnosticsRegistryHasHardBoundAndReportsEvictions(t *testing.T) {
	lateWorkerReaps.Lock()
	previous := lateWorkerReaps.records
	previousDropped := lateWorkerReaps.dropped
	lateWorkerReaps.records = make(map[uint64]ProcessDiagnostic, maxProcessDiagnostics+8)
	lateWorkerReaps.dropped = 0
	for id := uint64(1); id <= maxProcessDiagnostics+8; id++ {
		state := "awaiting_reap"
		if id%2 == 0 {
			state = "reaped"
		}
		lateWorkerReaps.records[id] = ProcessDiagnostic{ID: id, State: state}
	}
	pruneProcessDiagnosticsLocked()
	stats := ProcessDiagnosticStats{
		Retained: len(lateWorkerReaps.records),
		Dropped:  lateWorkerReaps.dropped,
	}
	for _, record := range lateWorkerReaps.records {
		if record.State == "awaiting_reap" {
			stats.Pending++
		}
	}
	lateWorkerReaps.records = previous
	lateWorkerReaps.dropped = previousDropped
	lateWorkerReaps.Unlock()

	if stats.Retained != maxProcessDiagnostics || stats.Dropped != 8 {
		t.Fatalf("diagnostic retention stats = %+v, want retained=%d dropped=8", stats, maxProcessDiagnostics)
	}
	if stats.Pending != maxProcessDiagnostics/2 {
		t.Fatalf("pending records = %d, want %d", stats.Pending, maxProcessDiagnostics/2)
	}
}

func TestProcessDiagnosticsStatsReportsPendingRecords(t *testing.T) {
	before := ProcessDiagnosticsStats()
	done := make(chan workerWaitResult, 1)
	trackLateWorkerReap(424247, "example", "1.2.3", "sha256:test", done)
	after := ProcessDiagnosticsStats()
	if after.Pending != before.Pending+1 || after.Retained != before.Retained+1 {
		t.Fatalf("diagnostic stats before=%+v after=%+v", before, after)
	}
	done <- workerWaitResult{state: &os.ProcessState{}}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if ProcessDiagnosticsStats().Pending == before.Pending {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("completed wait remained pending in diagnostic stats")
}
