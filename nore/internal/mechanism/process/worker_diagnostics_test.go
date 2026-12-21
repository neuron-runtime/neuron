package process

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestLateWorkerReapDiagnosticsTrackPendingAndCompletedWait(t *testing.T) {
	done := make(chan workerWaitResult, 1)
	before := ProcessDiagnostics()
	trackLateWorkerReap(424242, "example", "1.2.3", "sha256:test", done)

	pending := ProcessDiagnostics()
	if len(pending) != len(before)+1 {
		t.Fatalf("diagnostic count = %d, want %d", len(pending), len(before)+1)
	}
	record := pending[len(pending)-1]
	if record.PID != 424242 || record.RuntimeType != "example" || record.Version != "1.2.3" ||
		record.Digest != "sha256:test" || record.State != "awaiting_reap" || !record.CompletedAt.IsZero() {
		t.Fatalf("unexpected pending diagnostic: %+v", record)
	}

	done <- workerWaitResult{state: &os.ProcessState{}}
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

func TestReapStartedWorkerIgnoresTerminationErrorAfterConfirmedExit(t *testing.T) {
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
		time.Millisecond,
		424244, "example", "1.2.3", "sha256:test",
	)
	if err != nil {
		t.Fatalf("confirmed process exit must take precedence over termination error: %v", err)
	}
}
