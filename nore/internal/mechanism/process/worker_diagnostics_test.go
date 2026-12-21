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
