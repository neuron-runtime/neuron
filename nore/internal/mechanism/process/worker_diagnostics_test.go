package process

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func TestLateWorkerReapDiagnosticsTrackPendingAndCompletedWait(t *testing.T) {
	beforeStats := ProcessDiagnosticsStats()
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
		record.Digest != "sha256:test" || record.State != ProcessDiagnosticAwaitingReap ||
		record.ExitCode != -1 || record.ReapError == "" || !record.CompletedAt.IsZero() {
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
			if got.ID != record.ID {
				continue
			}
			if got.State == ProcessDiagnosticAwaitingReap {
				// Closing waitResult inside the fake Wait callback happens
				// before the sole Wait owner can publish its result to the
				// diagnostic updater. Keep waiting for that state transition.
				break
			}
			if got.State != ProcessDiagnosticReaped || got.CompletedAt.IsZero() {
				t.Fatalf("unexpected completed diagnostic: %+v", got)
			}
			stats := ProcessDiagnosticsStats()
			if stats.Reaped != beforeStats.Reaped+1 || stats.Pending != beforeStats.Pending {
				t.Fatalf("terminal reap stats = %+v, want reaped=%d pending=%d", stats, beforeStats.Reaped+1, beforeStats.Pending)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("late wait completion was not reflected in diagnostics")
}

func TestLateWorkerReapDiagnosticsRetainWaitFailure(t *testing.T) {
	beforeStats := ProcessDiagnosticsStats()
	done := make(chan workerWaitResult, 1)
	trackLateWorkerReap(424243, "example", "1.2.3", "sha256:test", errors.New("wait timed out"), done)
	done <- workerWaitResult{err: errors.New("wait failed")}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, record := range ProcessDiagnostics() {
			if record.PID != 424243 {
				continue
			}
			if record.State == ProcessDiagnosticAwaitingReap {
				break
			}
			if record.State != ProcessDiagnosticWaitFailed || record.WaitError == "" {
				t.Fatalf("unexpected failed diagnostic: %+v", record)
			}
			stats := ProcessDiagnosticsStats()
			if stats.WaitFailed != beforeStats.WaitFailed+1 || stats.Pending != beforeStats.Pending {
				t.Fatalf("terminal wait-failure stats = %+v, want failed=%d pending=%d", stats, beforeStats.WaitFailed+1, beforeStats.Pending)
			}
			return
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
	// Keep exactly half the retained set pending. The remainder are
	// completed observations, which pruning should evict before unresolved
	// records when the hard bound is exceeded.
	for id := uint64(1); id <= maxProcessDiagnostics+8; id++ {
		state := "reaped"
		if id <= maxProcessDiagnostics/2 {
			state = "awaiting_reap"
		}
		lateWorkerReaps.records[id] = ProcessDiagnostic{ID: id, State: state}
	}
	pruneProcessDiagnosticsLocked()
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
	trackLateWorkerReap(424247, "example", "1.2.3", "sha256:test", errors.New("wait timed out"), done)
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

func TestLateWorkerReapReconcilesCleanupIncidentProof(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424260, RuntimeType: "example:late-reap-reconciliation",
		State:         ProcessCleanupIncidentAwaitingReap,
		ProcessReaped: false, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: true, ReapError: "process wait timed out",
	})
	releaseWait := make(chan struct{})
	waitFinished := make(chan struct{})
	terminationErr := errors.New("termination did not confirm exit")
	reapErr := reapStartedWorkerWithLateObserver(
		func() (*os.ProcessState, error) {
			<-releaseWait
			close(waitFinished)
			return &os.ProcessState{}, nil
		},
		func() error { return terminationErr },
		10*time.Millisecond,
		424260, "example:late-reap-reconciliation", "1.0.0", "sha256:late-reap",
		func(result workerWaitResult) {
			updateProcessCleanupIncidentReapResult(id, result.state != nil, result.state != nil, result.err)
		},
	)
	if !errors.Is(reapErr, terminationErr) {
		t.Fatalf("reap error = %v, want %v", reapErr, terminationErr)
	}
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id && incident.State != ProcessCleanupIncidentAwaitingReap {
			t.Fatalf("incident before late Wait = %+v", incident)
		}
	}
	close(releaseWait)
	select {
	case <-waitFinished:
	case <-time.After(time.Second):
		t.Fatal("late Wait callback did not finish")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, incident := range ProcessCleanupIncidents() {
			if incident.ID != id {
				continue
			}
			if incident.State == ProcessCleanupIncidentAwaitingReap {
				break
			}
			if incident.State != ProcessCleanupIncidentRecovered ||
				!processCleanupIncidentResolved(incident) ||
				incident.ReapError != "" || incident.CompletedAt.IsZero() {
				t.Fatalf("late-reconciled incident = %+v", incident)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("late Wait did not reconcile the cleanup incident")
}

func TestLateWorkerReapFailurePreservesUnresolvedCleanupIncident(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424261, RuntimeType: "example:late-reap-failure",
		State:                         ProcessCleanupIncidentAwaitingReap,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: true, ReapError: "initial wait timeout",
	})
	waitErr := errors.New("late wait returned no process state")
	updateProcessCleanupIncidentReapResult(id, false, false, waitErr)
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if incident.State != ProcessCleanupIncidentFailed ||
			incident.ProcessReaped || incident.ReapError != waitErr.Error() ||
			incident.CompletedAt.IsZero() {
			t.Fatalf("late wait failure changed cleanup proof incorrectly: %+v", incident)
		}
		return
	}
	t.Fatal("late-reap failure incident was not retained")
}

func TestProcessCleanupQuarantineReconcilesOnlyFullyResolvedIncidents(t *testing.T) {
	resolvedID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424294, RuntimeType: "example:quarantine-reconcile-resolved",
		State:         ProcessCleanupIncidentRecovered,
		ProcessReaped: true, DescendantsConfirmed: true,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: true,
	})
	incompleteID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424295, RuntimeType: "example:quarantine-reconcile-incomplete",
		State:         ProcessCleanupIncidentFailed,
		ProcessReaped: true, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: true,
	})
	resolvedHandle := &countingGenerationPin{}
	incompleteHandle := &countingGenerationPin{}
	retained := []retainedWorkerContainment{
		{incidentID: resolvedID, closer: resolvedHandle},
		{incidentID: incompleteID, closer: incompleteHandle},
	}
	retainWorkerContainmentQuarantine(retained)
	defer func() {
		releaseWorkerContainmentQuarantine(retained)
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, resolvedID)
		delete(processCleanupIncidents.records, incompleteID)
		processCleanupIncidents.Unlock()
	}()

	snapshot := ProcessCleanupQuarantine()
	var resolvedRetained, incompleteRetained []ProcessContainmentQuarantine
	for _, entry := range snapshot.ContainmentQuarantines {
		switch entry.IncidentID {
		case resolvedID:
			resolvedRetained = append(resolvedRetained, entry)
		case incompleteID:
			incompleteRetained = append(incompleteRetained, entry)
		}
	}
	if len(resolvedRetained) != 0 || len(incompleteRetained) != 1 {
		t.Fatalf("quarantine reconciliation for test incidents: resolved=%+v incomplete=%+v (global snapshot has %d entries)", resolvedRetained, incompleteRetained, len(snapshot.ContainmentQuarantines))
	}
	entry := incompleteRetained[0]
	if entry.Status != "manual_intervention" {
		t.Fatalf("incomplete incident was incorrectly reconciled: %+v", entry)
	}
	if resolvedHandle.closeCount() != 0 || incompleteHandle.closeCount() != 0 {
		t.Fatal("diagnostic reconciliation performed a native close instead of releasing a proven-closed reference")
	}

	// The missing descendant proof is independently required even when the
	// primary process and containment handle are already confirmed closed.
	processCleanupIncidents.Lock()
	incident := processCleanupIncidents.records[incompleteID]
	incident.DescendantsConfirmed = true
	incident.State = ProcessCleanupIncidentRecovered
	processCleanupIncidents.records[incompleteID] = incident
	processCleanupIncidents.Unlock()

	snapshot = ProcessCleanupQuarantine()
	for _, entry := range snapshot.ContainmentQuarantines {
		if entry.IncidentID == resolvedID || entry.IncidentID == incompleteID {
			t.Fatalf("fully resolved test incident remained quarantined: %+v (global snapshot: %+v)", entry, snapshot)
		}
	}
	// The quarantine is process-wide. Other tests or independent pools may
	// legitimately retain unresolved handles; reconciliation must remove only
	// the two incidents whose complete proof sets were established above.
	if resolvedHandle.closeCount() != 0 || incompleteHandle.closeCount() != 0 {
		t.Fatal("reconciliation unexpectedly called Close on a handle already proven closed")
	}
}

func TestProcessCleanupQuarantineReportsGenerationPinOwnership(t *testing.T) {
	pin := &countingGenerationPin{}
	retainWorkerGenerationPin(pin, "worker descendants are not yet confirmed")
	first := ProcessCleanupQuarantine()
	if first.GenerationPins == 0 || len(first.GenerationPinQuarantines) == 0 {
		t.Fatalf("generation pin quarantine metadata missing: %+v", first)
	}
	var retained ProcessGenerationPinQuarantine
	found := false
	for _, item := range first.GenerationPinQuarantines {
		if item.Reason == "worker descendants are not yet confirmed" {
			retained, found = item, true
			break
		}
	}
	if !found || retained.ID == 0 || retained.RetainedAt.IsZero() {
		t.Fatalf("generation pin quarantine entry is incomplete: %+v", first.GenerationPinQuarantines)
	}

	// Re-registering the same pointer-backed pin must not create another
	// ownership record, but it must refresh the reason with newer evidence.
	retainWorkerGenerationPin(pin, "late process wait still lacks exit proof")
	second := ProcessCleanupQuarantine()
	matches := 0
	for _, item := range second.GenerationPinQuarantines {
		if item.ID == retained.ID {
			matches++
			if item.Reason != "late process wait still lacks exit proof" {
				t.Fatalf("quarantine reason was not refreshed: %+v", item)
			}
			if !item.RetainedAt.Equal(retained.RetainedAt) {
				t.Fatalf("quarantine timestamp changed during deduplication: before=%v after=%v", retained.RetainedAt, item.RetainedAt)
			}
		}
	}
	if matches != 1 {
		t.Fatalf("deduplicated quarantine identity matches = %d, want 1", matches)
	}
}

func TestProcessCleanupQuarantineReleasesOnlySuccessfullyClosedHandles(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424290, RuntimeType: "example:quarantine-release",
		State: ProcessCleanupIncidentFailed,
	})
	otherID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424291, RuntimeType: "example:quarantine-release-other",
		State: ProcessCleanupIncidentFailed,
	})
	closed := &countingGenerationPin{}
	stillOpen := &countingGenerationPin{}
	otherIncident := &countingGenerationPin{}
	retained := []retainedWorkerContainment{
		{incidentID: id, closer: closed},
		{incidentID: id, closer: stillOpen},
		{incidentID: otherID, closer: otherIncident},
	}
	retainWorkerContainmentQuarantine(retained)
	defer func() {
		releaseWorkerContainmentQuarantine(retained)
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, id)
		delete(processCleanupIncidents.records, otherID)
		processCleanupIncidents.Unlock()
	}()

	releaseWorkerContainmentQuarantine([]retainedWorkerContainment{{incidentID: id, closer: closed}})
	remaining := make(map[uint64]int)
	for _, item := range ProcessCleanupQuarantine().ContainmentQuarantines {
		if item.IncidentID == id || item.IncidentID == otherID {
			remaining[item.IncidentID]++
		}
	}
	if remaining[id] != 1 || remaining[otherID] != 1 {
		t.Fatalf("identity-safe release counts = %+v, want one live sibling and one unrelated handle", remaining)
	}
}

func TestProcessCleanupQuarantineCorrelatesContainmentRecoveryState(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424280, RuntimeType: "example:containment-quarantine",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
		ContainmentAttempts: 3,
		LastAttemptAt:       time.Now().UTC().Add(-time.Second),
		ContainmentError:    "native job still reports active processes",
	})
	closer := &countingGenerationPin{}
	retainWorkerContainmentQuarantine([]retainedWorkerContainment{{incidentID: id, closer: closer}})
	defer func() {
		retainedWorkerContainments.Lock()
		filtered := retainedWorkerContainments.items[:0]
		for _, item := range retainedWorkerContainments.items {
			if item.item.incidentID != id {
				filtered = append(filtered, item)
			}
		}
		retainedWorkerContainments.items = filtered
		retainedWorkerContainments.Unlock()
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, id)
		processCleanupIncidents.Unlock()
	}()

	find := func() (ProcessContainmentQuarantine, bool) {
		for _, item := range ProcessCleanupQuarantine().ContainmentQuarantines {
			if item.IncidentID == id {
				return item, true
			}
		}
		return ProcessContainmentQuarantine{}, false
	}
	pending, ok := find()
	if !ok || pending.ID == 0 || pending.RetainedAt.IsZero() ||
		pending.Status != "automatic_recovery_pending" || !pending.RecoveryEligible ||
		pending.Attempts != 3 || pending.LastAttemptAt.IsZero() ||
		pending.Reason != "native job still reports active processes" {
		t.Fatalf("pending containment quarantine metadata = %+v, found=%v", pending, ok)
	}

	if !markProcessCleanupIncidentsRecovering([]uint64{id}) {
		t.Fatal("eligible containment incident did not enter recovery")
	}
	recovering, ok := find()
	if !ok || recovering.ID != pending.ID || recovering.Status != "recovering" ||
		!recovering.RecoveryEligible || recovering.Attempts != pending.Attempts {
		t.Fatalf("recovery ownership was not reflected in stable quarantine entry: %+v", recovering)
	}

	updateProcessCleanupContainmentResult(id, false, errors.New("recovery attempt failed"))
	stillRecoverable, ok := find()
	if !ok || stillRecoverable.ID != pending.ID || stillRecoverable.Status != "recovering" ||
		!stillRecoverable.RecoveryEligible || stillRecoverable.Attempts != pending.Attempts ||
		stillRecoverable.LastAttemptAt.Before(pending.LastAttemptAt) ||
		stillRecoverable.Reason != "recovery attempt failed" {
		t.Fatalf("transient retry did not remain owned by recovery: %+v, found=%v", stillRecoverable, ok)
	}

	// A separate incident with missing process-exit proof cannot enter the
	// automatic containment recovery path and must be surfaced distinctly.
	failedID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424281, RuntimeType: "example:manual-containment",
		State:         ProcessCleanupIncidentFailed,
		ProcessReaped: false, GenerationPinDescriptorClosed: false,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
		Error: "primary process exit was not confirmed",
	})
	failedCloser := &countingGenerationPin{}
	retainWorkerContainmentQuarantine([]retainedWorkerContainment{{incidentID: failedID, closer: failedCloser}})
	defer func() {
		retainedWorkerContainments.Lock()
		filtered := retainedWorkerContainments.items[:0]
		for _, item := range retainedWorkerContainments.items {
			if item.item.incidentID != failedID {
				filtered = append(filtered, item)
			}
		}
		retainedWorkerContainments.items = filtered
		retainedWorkerContainments.Unlock()
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, failedID)
		processCleanupIncidents.Unlock()
	}()
	var manual ProcessContainmentQuarantine
	for _, item := range ProcessCleanupQuarantine().ContainmentQuarantines {
		if item.IncidentID == failedID {
			manual = item
			break
		}
	}
	if manual.ID == 0 || manual.Status != "manual_intervention" ||
		manual.Reason != "primary process exit was not confirmed" {
		t.Fatalf("non-recoverable containment classification = %+v", manual)
	}
}

func TestGenerationPinQuarantineCorrelatesCompleteRecoveryIncidentGroup(t *testing.T) {
	pin := &countingGenerationPin{}
	firstID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424310, RuntimeType: "pin-group-a", State: ProcessCleanupIncidentFailed,
	})
	secondID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424311, RuntimeType: "pin-group-b", State: ProcessCleanupIncidentFailed,
	})
	defer func() {
		releaseWorkerGenerationPinQuarantine(pin)
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, firstID)
		delete(processCleanupIncidents.records, secondID)
		processCleanupIncidents.Unlock()
	}()

	retainWorkerGenerationPinForIncidents(
		pin, []uint64{secondID, firstID, secondID},
		"shared pin awaits all worker cleanup proofs",
	)
	var got *ProcessGenerationPinQuarantine
	for _, item := range ProcessCleanupQuarantine().GenerationPinQuarantines {
		if item.Reason == "shared pin awaits all worker cleanup proofs" {
			copy := item
			got = &copy
			break
		}
	}
	if got == nil {
		t.Fatal("shared generation pin was not present in quarantine")
	}
	if len(got.IncidentIDs) != 2 || got.IncidentIDs[0] != firstID || got.IncidentIDs[1] != secondID {
		t.Fatalf("generation pin incident group = %v, want sorted unique [%d %d]", got.IncidentIDs, firstID, secondID)
	}

	// A later owner may add another member to the same pin's cleanup group.
	retainWorkerGenerationPinForIncidents(pin, []uint64{secondID}, "latest recovery proof still pending")
	for _, item := range ProcessCleanupQuarantine().GenerationPinQuarantines {
		if item.ID != got.ID {
			continue
		}
		if item.Reason != "latest recovery proof still pending" || len(item.IncidentIDs) != 2 ||
			item.IncidentIDs[0] != firstID || item.IncidentIDs[1] != secondID {
			t.Fatalf("updated pin ownership metadata = %+v", item)
		}
		return
	}
	t.Fatal("generation pin quarantine identity changed during ownership update")
}

func TestGenerationPinQuarantineClassifiesIncidentProofWithoutClosing(t *testing.T) {
	resolvedID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424320, RuntimeType: "pin-proof-resolved", State: ProcessCleanupIncidentRecovered,
		ProcessReaped: true, DescendantsConfirmed: true,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true, ContainmentClosed: true,
	})
	pendingID := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424321, RuntimeType: "pin-proof-pending", State: ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	resolvedPin := &countingGenerationPin{}
	pendingPin := &countingGenerationPin{}
	sharedPin := &countingGenerationPin{}
	missingPin := &countingGenerationPin{}
	defer func() {
		releaseWorkerGenerationPinQuarantine(resolvedPin)
		releaseWorkerGenerationPinQuarantine(pendingPin)
		releaseWorkerGenerationPinQuarantine(sharedPin)
		releaseWorkerGenerationPinQuarantine(missingPin)
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, resolvedID)
		delete(processCleanupIncidents.records, pendingID)
		processCleanupIncidents.Unlock()
	}()
	retainWorkerGenerationPinForIncidents(resolvedPin, []uint64{resolvedID}, "resolved group still retained")
	retainWorkerGenerationPinForIncidents(pendingPin, []uint64{pendingID}, "descendant proof pending")
	retainWorkerGenerationPinForIncidents(sharedPin, []uint64{resolvedID, pendingID}, "shared pin awaits complete group")
	retainWorkerGenerationPinForIncidents(missingPin, []uint64{^uint64(0)}, "incident record unavailable")

	snapshot := ProcessCleanupQuarantine()
	entries := make(map[string]ProcessGenerationPinQuarantine)
	for _, item := range snapshot.GenerationPinQuarantines {
		entries[item.Reason] = item
	}
	if got := entries["resolved group still retained"]; got.Status != "ownership_reconciliation_required" ||
		len(got.UnresolvedIncidentIDs) != 0 || len(got.MissingIncidentIDs) != 0 {
		t.Fatalf("resolved pin status = %+v", got)
	}
	if got := entries["descendant proof pending"]; got.Status != "cleanup_pending" ||
		len(got.UnresolvedIncidentIDs) != 1 || got.UnresolvedIncidentIDs[0] != pendingID {
		t.Fatalf("pending pin status = %+v", got)
	}
	if got := entries["shared pin awaits complete group"]; got.Status != "cleanup_pending" ||
		len(got.UnresolvedIncidentIDs) != 1 || got.UnresolvedIncidentIDs[0] != pendingID {
		t.Fatalf("shared pin did not wait for every incident proof: %+v", got)
	}
	if got := entries["incident record unavailable"]; got.Status != "incident_unavailable" ||
		len(got.MissingIncidentIDs) != 1 || got.MissingIncidentIDs[0] != ^uint64(0) {
		t.Fatalf("missing-incident pin status = %+v", got)
	}

	// Resolve the remaining incident and ensure the shared pin becomes a
	// reconciliation candidate only after the entire associated group resolves.
	processCleanupIncidents.Lock()
	incident := processCleanupIncidents.records[pendingID]
	incident.State = ProcessCleanupIncidentRecovered
	incident.ProcessReaped = true
	incident.DescendantsConfirmed = true
	incident.GenerationPinDescriptorClosed = true
	incident.SocketDirectoryRemoved = true
	incident.ContainmentClosed = true
	processCleanupIncidents.records[pendingID] = incident
	processCleanupIncidents.Unlock()
	sharedFound := false
	for _, item := range ProcessCleanupQuarantine().GenerationPinQuarantines {
		if item.Reason != "shared pin awaits complete group" {
			continue
		}
		sharedFound = true
		if item.Status != "ownership_reconciliation_required" || len(item.UnresolvedIncidentIDs) != 0 {
			t.Fatalf("shared pin did not reconcile after all proofs completed: %+v", item)
		}
	}
	if !sharedFound {
		t.Fatal("shared pin disappeared from quarantine during diagnostic reconciliation")
	}
	if resolvedPin.closeCount() != 0 || pendingPin.closeCount() != 0 ||
		sharedPin.closeCount() != 0 || missingPin.closeCount() != 0 {
		t.Fatal("diagnostic classification closed a quarantined generation pin")
	}
}

type generationPinCloseFailure struct {
	mu           sync.Mutex
	calls        int
	err          error
	closeStarted chan struct{}
	closeRelease chan struct{}
	startedOnce  sync.Once
}

func (p *generationPinCloseFailure) Close() error {
	p.mu.Lock()
	p.calls++
	started, release, err := p.closeStarted, p.closeRelease, p.err
	p.mu.Unlock()
	if started != nil {
		p.startedOnce.Do(func() { close(started) })
		<-release
	}
	return err
}

func (p *generationPinCloseFailure) closeCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func TestWorkerPoolShutdownUsesProcessWideGenerationPinCloseGate(t *testing.T) {
	pin := &generationPinCloseFailure{}
	p := &workerPool{
		type_:          "shutdown-close-gate",
		closedCh:       make(chan struct{}),
		cancelStarts:   func() {},
		cancelLifetime: func() {},
		shutdownDone:   make(chan struct{}),
		generationPin:  pin,
	}

	p.shutdownWorkers(context.Background())
	if p.generationPin != nil {
		t.Fatal("worker pool retained generation pin after successful shutdown close")
	}
	if p.shutdownErr != nil {
		t.Fatalf("worker pool shutdown error = %v", p.shutdownErr)
	}
	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("worker pool shutdown Close calls = %d, want exactly one", got)
	}
	if err := closeWorkerGenerationPinOnce(pin, nil); !errors.Is(err, errWorkerGenerationPinCloseAlreadyAttempted) {
		t.Fatalf("stale recovery owner close result = %v, want terminal ownership error", err)
	}
	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("stale recovery owner increased Close calls to %d", got)
	}
}

func TestGenerationPinCloseFailureIsTerminalAndNeverRetried(t *testing.T) {
	closeErr := errors.New("OS unlock failed")
	pin := &generationPinCloseFailure{err: closeErr}
	defer releaseWorkerGenerationPinQuarantine(pin)

	if err := closeWorkerGenerationPinOnce(pin, nil); !errors.Is(err, closeErr) {
		t.Fatalf("first close error = %v, want %v", err, closeErr)
	}
	if err := closeWorkerGenerationPinOnce(pin, nil); !errors.Is(err, errWorkerGenerationPinCloseAlreadyAttempted) {
		t.Fatalf("second close result = %v, want terminal ownership error", err)
	}
	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("Close calls = %d, want exactly one", got)
	}
	snapshot := ProcessCleanupQuarantine()
	found := false
	for _, item := range snapshot.GenerationPinQuarantines {
		if item.CloseAttempted && item.CloseError == closeErr.Error() && item.Status == "close_attempted_ownership_uncertain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("failed close terminal state missing from quarantine diagnostics: %+v", snapshot.GenerationPinQuarantines)
	}
}

func TestConcurrentGenerationPinCloseWaiterObservesTerminalFailure(t *testing.T) {
	closeErr := errors.New("generation pin unlock failed")
	pin := &generationPinCloseFailure{
		err:          closeErr,
		closeStarted: make(chan struct{}),
		closeRelease: make(chan struct{}),
	}
	firstResult := make(chan error, 1)
	go func() { firstResult <- closeWorkerGenerationPinOnce(pin, nil) }()
	<-pin.closeStarted

	secondResult := make(chan error, 1)
	go func() { secondResult <- closeWorkerGenerationPinOnce(pin, nil) }()
	select {
	case err := <-secondResult:
		t.Fatalf("concurrent close waiter returned before the owning Close completed: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	close(pin.closeRelease)

	if err := <-firstResult; !errors.Is(err, closeErr) {
		t.Fatalf("owning close result = %v, want %v", err, closeErr)
	}
	if err := <-secondResult; !errors.Is(err, errWorkerGenerationPinCloseAlreadyAttempted) {
		t.Fatalf("concurrent waiter result = %v, want terminal ownership error", err)
	}
	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("concurrent failed Close calls = %d, want exactly one", got)
	}
	var found bool
	for _, item := range ProcessCleanupQuarantine().GenerationPinQuarantines {
		if item.CloseAttempted && item.CloseError == closeErr.Error() {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("failed close was not retained with its terminal error in generation-pin quarantine")
	}
}

func TestGenerationPinCloseHasOneConcurrentOwner(t *testing.T) {
	pin := &generationPinCloseFailure{}
	const contenders = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = closeWorkerGenerationPinOnce(pin, nil)
		}()
	}
	close(start)
	wg.Wait()
	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("concurrent Close calls = %d, want exactly one", got)
	}
	if err := closeWorkerGenerationPinOnce(pin, nil); !errors.Is(err, errWorkerGenerationPinCloseAlreadyAttempted) {
		t.Fatalf("post-success duplicate close result = %v, want terminal ownership error", err)
	}
	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("post-success Close calls = %d, want exactly one", got)
	}
	releaseWorkerGenerationPinQuarantine(pin)
	retainedWorkerGenerationPins.Lock()
	stillRetained := false
	for _, item := range retainedWorkerGenerationPins.pins {
		if sameWorkerCloser(item.closer, pin) {
			stillRetained = true
			break
		}
	}
	retainedWorkerGenerationPins.Unlock()
	if stillRetained {
		t.Fatal("successfully closed pin was re-added to quarantine by a stale owner")
	}
}

func TestConcurrentWorkerPoolShutdownsShareGenerationPinCloseOwnership(t *testing.T) {
	pin := &generationPinCloseFailure{
		closeStarted: make(chan struct{}),
		closeRelease: make(chan struct{}),
	}
	newPool := func(runtimeType string) *workerPool {
		return &workerPool{
			type_:          runtimeType,
			closedCh:       make(chan struct{}),
			cancelStarts:   func() {},
			cancelLifetime: func() {},
			shutdownDone:   make(chan struct{}),
			generationPin:  pin,
		}
	}
	pools := []*workerPool{
		newPool("shutdown-owner-a"),
		newPool("shutdown-owner-b"),
	}

	start := make(chan struct{})
	var shutdowns sync.WaitGroup
	for _, pool := range pools {
		shutdowns.Add(1)
		go func(pool *workerPool) {
			defer shutdowns.Done()
			<-start
			pool.shutdownWorkers(context.Background())
		}(pool)
	}
	close(start)
	closeFinished := make(chan struct{})
	go func() {
		shutdowns.Wait()
		close(closeFinished)
	}()
	<-pin.closeStarted
	select {
	case <-closeFinished:
		t.Fatal("pool shutdowns completed before the in-flight generation pin close returned")
	case <-time.After(10 * time.Millisecond):
	}
	close(pin.closeRelease)
	<-closeFinished

	if got := pin.closeCalls(); got != 1 {
		t.Fatalf("concurrent pool shutdowns called generation pin Close %d times, want exactly once", got)
	}
	var succeeded int
	for _, pool := range pools {
		if pool.generationPin != nil {
			t.Errorf("pool %q retained generation pin after shutdown", pool.type_)
		}
		if pool.shutdownErr == nil {
			succeeded++
			continue
		}
		if pool.shutdownErr != nil {
			t.Errorf("pool %q shutdown error = %v, want already-closed success", pool.type_, pool.shutdownErr)
			continue
		}
		succeeded++
	}
	if succeeded != len(pools) {
		t.Fatalf("shutdown outcomes = %d successful, want all %d pools to observe the shared close", succeeded, len(pools))
	}
}
