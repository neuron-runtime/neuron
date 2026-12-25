package process

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type nonComparableWorkerCloser struct {
	state    []byte
	attempts *atomic.Int32
}

func (closer nonComparableWorkerCloser) Close() error {
	closer.attempts.Add(1)
	return nil
}

func TestNormalizeWorkerContainmentsRejectsNonComparableCloserIdentity(t *testing.T) {
	attempts := &atomic.Int32{}
	closer := nonComparableWorkerCloser{state: []byte("native-handle"), attempts: attempts}
	item := retainedWorkerContainment{closer: closer, incidentID: 1}
	if _, ok := normalizeWorkerContainments([]retainedWorkerContainment{item}); ok {
		t.Fatal("non-comparable containment closer identity was accepted")
	}
	if claimWorkerContainmentRecovery([]retainedWorkerContainment{item}) {
		t.Fatal("recovery ownership was claimed for a closer without stable identity")
	}
	pending, failures := closeWorkerContainmentRecoveryBatch(context.Background(), []retainedWorkerContainment{item})
	if len(pending) != 1 || failures[1] == nil {
		t.Fatalf("unsafe containment batch result pending=%d failures=%v", len(pending), failures)
	}
	if got := attempts.Load(); got != 0 {
		t.Fatalf("non-comparable native closer was invoked %d times, want zero", got)
	}
}

func TestProcessCleanupIncidentRecoversOnlyAfterContainmentProof(t *testing.T) {
	before := ProcessCleanupIncidentsStats()
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424250, RuntimeType: "example", Version: "1.0.0", Digest: "sha256:incident",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: false,
	})
	updateProcessCleanupContainmentAttempt(id)
	updateProcessCleanupContainmentResult(id, true, nil)

	var got ProcessCleanupIncident
	found := false
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			got, found = incident, true
			break
		}
	}
	if !found {
		t.Fatal("cleanup incident was not retained")
	}
	if got.State != ProcessCleanupIncidentRecovered || !got.ContainmentClosed {
		t.Fatalf("incident after successful containment retry = %+v", got)
	}
	if !got.ProcessReaped || !got.GenerationPinDescriptorClosed || !got.SocketDirectoryRemoved {
		t.Fatalf("incident lost independently verified cleanup phases: %+v", got)
	}
	if got.ContainmentAttempts != 2 {
		t.Fatalf("containment attempts = %d, want initial attempt plus pool retry", got.ContainmentAttempts)
	}
	if got.CompletedAt.IsZero() {
		t.Fatal("recovered incident has no completion timestamp")
	}
	stats := ProcessCleanupIncidentsStats()
	if stats.Recovered != before.Recovered+1 || stats.Awaiting != before.Awaiting {
		t.Fatalf("cleanup incident stats before=%+v after=%+v", before, stats)
	}
}

func TestProcessCleanupIncidentReconcilesRecoveredProofFromFailedState(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424257, RuntimeType: "example:late-containment-proof",
		State:         ProcessCleanupIncidentFailed,
		ProcessReaped: true, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: false, Error: "initial containment close failed",
	})
	updateProcessCleanupContainmentResult(id, true, nil)

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if incident.State != ProcessCleanupIncidentRecovered || !processCleanupIncidentResolved(incident) {
			t.Fatalf("incident with complete cleanup proof was not reconciled: %+v", incident)
		}
		if incident.CompletedAt.IsZero() || incident.ContainmentError != "" {
			t.Fatalf("recovered incident retained incomplete completion metadata: %+v", incident)
		}
		return
	}
	t.Fatal("cleanup incident was not retained")
}

func TestProcessCleanupIncidentDoesNotEraseIndependentCleanupFailure(t *testing.T) {
	before := ProcessCleanupIncidentsStats()
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424251, RuntimeType: "example", Version: "1.0.0", Digest: "sha256:incident-failed",
		State:         ProcessCleanupIncidentFailed,
		ProcessReaped: false, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: false, SocketDirectoryRemoved: true,
		ContainmentClosed: false, Error: "process reap was not confirmed",
	})
	updateProcessCleanupContainmentAttempt(id)
	updateProcessCleanupContainmentResult(id, true, nil)

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if incident.State != ProcessCleanupIncidentFailed || !incident.ContainmentClosed {
			t.Fatalf("successful containment retry erased unrelated failure: %+v", incident)
		}
		if incident.Error != "process reap was not confirmed" {
			t.Fatalf("independent cleanup error changed after containment retry: %q", incident.Error)
		}
		after := ProcessCleanupIncidentsStats()
		if after.Unresolved != before.Unresolved+1 {
			t.Fatalf("unresolved cleanup count before=%+v after=%+v", before, after)
		}
		return
	}
	t.Fatal("failed cleanup incident was not retained")
}

func TestProcessCleanupIncidentFailedRetryRemainsPending(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424252, RuntimeType: "example", State: ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	wantErr := errors.New("containment still has active descendants")
	updateProcessCleanupContainmentAttempt(id)
	updateProcessCleanupContainmentResult(id, false, wantErr)

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			if incident.State != ProcessCleanupIncidentAwaitingContainment || incident.ContainmentError != wantErr.Error() {
				t.Fatalf("failed containment retry = %+v", incident)
			}
			if incident.LastAttemptAt.IsZero() || !incident.CompletedAt.IsZero() {
				t.Fatalf("pending incident timestamps: lastAttempt=%v completed=%v",
					incident.LastAttemptAt, incident.CompletedAt)
			}
			return
		}
	}
	t.Fatal("failed cleanup incident was not retained")
}

func TestProcessCleanupIncidentRegistryIsBounded(t *testing.T) {
	processCleanupIncidents.Lock()
	previousRecords := processCleanupIncidents.records
	previousNextID := processCleanupIncidents.nextID
	previousDropped := processCleanupIncidents.dropped
	processCleanupIncidents.records = make(map[uint64]ProcessCleanupIncident)
	processCleanupIncidents.nextID = 0
	processCleanupIncidents.dropped = 0
	for i := 0; i < maxProcessCleanupIncidents+7; i++ {
		processCleanupIncidents.nextID++
		processCleanupIncidents.records[processCleanupIncidents.nextID] = ProcessCleanupIncident{
			ID: processCleanupIncidents.nextID, State: ProcessCleanupIncidentFailed,
			ProcessReaped: true, DescendantsConfirmed: true,
			GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
			ContainmentClosed: true, StartedAt: time.Now().UTC(),
		}
	}
	pruneProcessCleanupIncidentsLocked()
	gotRetained, gotDropped := len(processCleanupIncidents.records), processCleanupIncidents.dropped
	processCleanupIncidents.records = previousRecords
	processCleanupIncidents.nextID = previousNextID
	processCleanupIncidents.dropped = previousDropped
	processCleanupIncidents.Unlock()

	if gotRetained != maxProcessCleanupIncidents || gotDropped != 7 {
		t.Fatalf("incident registry retained=%d dropped=%d, want retained=%d dropped=7",
			gotRetained, gotDropped, maxProcessCleanupIncidents)
	}
}

func TestProcessCleanupIncidentRegistryNeverEvictsUnresolvedContainment(t *testing.T) {
	processCleanupIncidents.Lock()
	previousRecords := processCleanupIncidents.records
	previousNextID := processCleanupIncidents.nextID
	previousDropped := processCleanupIncidents.dropped
	processCleanupIncidents.records = make(map[uint64]ProcessCleanupIncident)
	processCleanupIncidents.nextID = 0
	processCleanupIncidents.dropped = 0
	for i := 0; i < maxProcessCleanupIncidents+3; i++ {
		processCleanupIncidents.nextID++
		state := ProcessCleanupIncidentAwaitingContainment
		incident := ProcessCleanupIncident{
			ID: processCleanupIncidents.nextID, State: state,
			StartedAt: time.Now().UTC(),
		}
		if i == 0 {
			// Even with containment closed, a failed process-reap proof
			// keeps the incident unresolved and therefore non-evictable.
			incident.State = ProcessCleanupIncidentFailed
			incident.DescendantsConfirmed = true
			incident.GenerationPinDescriptorClosed = true
			incident.SocketDirectoryRemoved = true
			incident.ContainmentClosed = true
		}
		processCleanupIncidents.records[processCleanupIncidents.nextID] = incident
	}
	pruneProcessCleanupIncidentsLocked()
	gotRetained, gotDropped := len(processCleanupIncidents.records), processCleanupIncidents.dropped
	processCleanupIncidents.records = previousRecords
	processCleanupIncidents.nextID = previousNextID
	processCleanupIncidents.dropped = previousDropped
	processCleanupIncidents.Unlock()

	if gotRetained != maxProcessCleanupIncidents+3 || gotDropped != 0 {
		t.Fatalf("active incident retention=%d dropped=%d, want all %d unresolved incidents retained",
			gotRetained, gotDropped, maxProcessCleanupIncidents+3)
	}
}

func TestProcessCleanupIncidentEvictsTerminalBeforeUnresolved(t *testing.T) {
	processCleanupIncidents.Lock()
	previousRecords := processCleanupIncidents.records
	previousNextID := processCleanupIncidents.nextID
	previousDropped := processCleanupIncidents.dropped
	processCleanupIncidents.records = make(map[uint64]ProcessCleanupIncident)
	processCleanupIncidents.nextID = 0
	processCleanupIncidents.dropped = 0
	processCleanupIncidents.records[1] = ProcessCleanupIncident{
		ID: 1, State: ProcessCleanupIncidentRecovered,
		ProcessReaped: true, DescendantsConfirmed: true,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: true,
	}
	for i := 0; i < maxProcessCleanupIncidents; i++ {
		id := uint64(i + 2)
		processCleanupIncidents.records[id] = ProcessCleanupIncident{
			ID: id, State: ProcessCleanupIncidentAwaitingContainment,
		}
	}
	pruneProcessCleanupIncidentsLocked()
	_, terminalRetained := processCleanupIncidents.records[1]
	_, oldestActiveRetained := processCleanupIncidents.records[2]
	gotRetained, gotDropped := len(processCleanupIncidents.records), processCleanupIncidents.dropped
	processCleanupIncidents.records = previousRecords
	processCleanupIncidents.nextID = previousNextID
	processCleanupIncidents.dropped = previousDropped
	processCleanupIncidents.Unlock()

	if terminalRetained || !oldestActiveRetained || gotRetained != maxProcessCleanupIncidents || gotDropped != 1 {
		t.Fatalf("terminal/active eviction: terminalRetained=%v activeRetained=%v retained=%d dropped=%d",
			terminalRetained, oldestActiveRetained, gotRetained, gotDropped)
	}
}

func TestProcessCleanupIncidentPreservesOriginalErrorWhenRetryAlsoFails(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424253, RuntimeType: "example", State: ProcessCleanupIncidentFailed,
		ProcessReaped: false, GenerationPinDescriptorClosed: false,
		SocketDirectoryRemoved: false, ContainmentClosed: false,
		Error: "primary process reap failed",
	})
	retryErr := errors.New("containment close retry failed")
	updateProcessCleanupContainmentResult(id, false, retryErr)

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if incident.Error != "primary process reap failed" {
			t.Fatalf("original independent cleanup error changed: %+v", incident)
		}
		if incident.ContainmentError != retryErr.Error() {
			t.Fatalf("containment error = %q, want %q", incident.ContainmentError, retryErr)
		}
		return
	}
	t.Fatal("cleanup incident was not retained")
}

func TestProcessCleanupIncidentCanRecoverAfterAnEarlierRetryFailure(t *testing.T) {
	before := ProcessCleanupIncidentsStats()
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424254, RuntimeType: "example:retry-after-failure",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	firstErr := errors.New("first containment retry timed out")
	updateProcessCleanupContainmentAttempt(id)
	updateProcessCleanupContainmentResult(id, false, firstErr)

	var afterFailure ProcessCleanupIncident
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			afterFailure = incident
			break
		}
	}
	if afterFailure.ID == 0 || afterFailure.State != ProcessCleanupIncidentAwaitingContainment {
		t.Fatalf("recoverable incident became terminal after a transient retry failure: %+v", afterFailure)
	}
	if afterFailure.LastAttemptAt.IsZero() || !afterFailure.CompletedAt.IsZero() {
		t.Fatalf("pending incident timestamps: lastAttempt=%v completed=%v",
			afterFailure.LastAttemptAt, afterFailure.CompletedAt)
	}

	updateProcessCleanupContainmentAttempt(id)
	updateProcessCleanupContainmentResult(id, true, nil)
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if incident.State != ProcessCleanupIncidentRecovered || !processCleanupIncidentResolved(incident) {
			t.Fatalf("incident did not recover after later authoritative proof: %+v", incident)
		}
		if incident.ContainmentError != "" || incident.ContainmentAttempts != 3 {
			t.Fatalf("recovered incident retained stale retry failure or lost attempt count: %+v", incident)
		}
		after := ProcessCleanupIncidentsStats()
		if after.Resolved != before.Resolved+1 || after.Unresolved != before.Unresolved {
			t.Fatalf("resolved/unresolved cleanup counts before=%+v after=%+v", before, after)
		}
		return
	}
	t.Fatal("recovered incident was not retained")
}

func TestProcessCleanupIncidentRecoveryOwnershipTransferIsAtomic(t *testing.T) {
	eligible := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424255, RuntimeType: "example:atomic-recovery-eligible",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	ineligible := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424256, RuntimeType: "example:atomic-recovery-ineligible",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: false, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	defer func() {
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, eligible)
		delete(processCleanupIncidents.records, ineligible)
		processCleanupIncidents.Unlock()
	}()

	if markProcessCleanupIncidentsRecovering([]uint64{eligible, ineligible}) {
		t.Fatal("recovery ownership transferred with an ineligible incident")
	}
	for _, incident := range ProcessCleanupIncidents() {
		switch incident.ID {
		case eligible:
			if incident.State != ProcessCleanupIncidentAwaitingContainment {
				t.Fatalf("eligible incident was partially transitioned: %+v", incident)
			}
		case ineligible:
			if incident.State != ProcessCleanupIncidentAwaitingContainment {
				t.Fatalf("ineligible incident state changed: %+v", incident)
			}
		}
	}
	if !markProcessCleanupIncidentsRecovering([]uint64{eligible}) {
		t.Fatal("eligible incident could not transfer recovery ownership independently")
	}
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == eligible && incident.State != ProcessCleanupIncidentRecovering {
			t.Fatalf("eligible incident state after atomic transfer = %q", incident.State)
		}
	}
}

func TestProcessCleanupIncidentRecoveryOwnershipHasSingleConcurrentWinner(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424258, RuntimeType: "example:single-recovery-owner",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	defer func() {
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, id)
		processCleanupIncidents.Unlock()
	}()

	const contenders = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if markProcessCleanupIncidentsRecovering([]uint64{id}) {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()

	if winners != 1 {
		t.Fatalf("recovery ownership winners = %d, want exactly one", winners)
	}
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			if incident.State != ProcessCleanupIncidentRecovering {
				t.Fatalf("incident state after ownership race = %q", incident.State)
			}
			return
		}
	}
	t.Fatal("recovery-owned incident disappeared")
}

func TestProcessCleanupIncidentRecoveryAdmissionRejectsDuplicateIDs(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424259, RuntimeType: "example:duplicate-recovery-id",
		State:         ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	defer func() {
		processCleanupIncidents.Lock()
		delete(processCleanupIncidents.records, id)
		processCleanupIncidents.Unlock()
	}()

	if markProcessCleanupIncidentsRecovering([]uint64{id, id}) {
		t.Fatal("recovery admission accepted a duplicate incident ID")
	}
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id && incident.State != ProcessCleanupIncidentAwaitingContainment {
			t.Fatalf("duplicate admission partially changed incident state: %+v", incident)
		}
	}
}

type recoveryOwnershipTestCloser struct {
	closes int
}

func (c *recoveryOwnershipTestCloser) Close() error {
	c.closes++
	return nil
}

func TestWorkerContainmentRecoveryOwnershipIsAtomicPerIncident(t *testing.T) {
	first := retainedWorkerContainment{closer: &recoveryOwnershipTestCloser{}, incidentID: 424262}
	second := retainedWorkerContainment{closer: &recoveryOwnershipTestCloser{}, incidentID: 424262}

	workerContainmentRecoveryOwners.Lock()
	previous := workerContainmentRecoveryOwners.items
	workerContainmentRecoveryOwners.items = nil
	workerContainmentRecoveryOwners.Unlock()
	defer func() {
		workerContainmentRecoveryOwners.Lock()
		workerContainmentRecoveryOwners.items = previous
		workerContainmentRecoveryOwners.Unlock()
	}()

	if !claimWorkerContainmentRecovery([]retainedWorkerContainment{first}) {
		t.Fatal("first handle could not claim its incident recovery transaction")
	}
	if claimWorkerContainmentRecovery([]retainedWorkerContainment{second}) {
		t.Fatal("second handle split an incident already owned by another recovery transaction")
	}
	releaseWorkerContainmentRecovery([]retainedWorkerContainment{first})
	if !claimWorkerContainmentRecovery([]retainedWorkerContainment{second}) {
		t.Fatal("incident remained claimed after its owner released the handle")
	}
	releaseWorkerContainmentRecovery([]retainedWorkerContainment{second})
}

func TestWorkerContainmentRecoveryOwnershipRejectsCrossIncidentAliasing(t *testing.T) {
	closer := &recoveryOwnershipTestCloser{}
	first := retainedWorkerContainment{closer: closer, incidentID: 424260}
	second := retainedWorkerContainment{closer: closer, incidentID: 424261}

	workerContainmentRecoveryOwners.Lock()
	previous := workerContainmentRecoveryOwners.items
	workerContainmentRecoveryOwners.items = nil
	workerContainmentRecoveryOwners.Unlock()
	defer func() {
		workerContainmentRecoveryOwners.Lock()
		workerContainmentRecoveryOwners.items = previous
		workerContainmentRecoveryOwners.Unlock()
	}()

	if !claimWorkerContainmentRecovery([]retainedWorkerContainment{first}) {
		t.Fatal("first recovery owner could not claim an unowned native handle")
	}
	if claimWorkerContainmentRecovery([]retainedWorkerContainment{second}) {
		t.Fatal("second incident acquired a native handle already owned by another recovery")
	}
	if pending, failures := closeWorkerContainmentRecoveryBatch(nil, []retainedWorkerContainment{second}); len(pending) != 1 || len(failures) == 0 {
		t.Fatalf("synchronous close did not defer to the active recovery owner: pending=%v failures=%v", pending, failures)
	}
	if closer.closes != 0 {
		t.Fatalf("conflicting synchronous owner closed native handle %d times", closer.closes)
	}
	releaseWorkerContainmentRecovery([]retainedWorkerContainment{first})
	if !claimWorkerContainmentRecovery([]retainedWorkerContainment{second}) {
		t.Fatal("native handle remained claimed after its owner released it")
	}
	if pending, failures := closeWorkerContainmentRecoveryBatchOwned(nil, []retainedWorkerContainment{second}); len(pending) != 0 || len(failures) != 0 {
		t.Fatalf("close by the explicitly claimed owner failed: pending=%v failures=%v", pending, failures)
	}
	if closer.closes != 1 {
		t.Fatalf("native handle close count = %d, want 1", closer.closes)
	}
	releaseWorkerContainmentRecovery([]retainedWorkerContainment{second})
}

func TestProcessCleanupIncidentContainmentProofCannotBeRevoked(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424259, RuntimeType: "example:monotonic-containment-proof",
		State:         ProcessCleanupIncidentRecovering,
		ProcessReaped: true, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: false,
	})
	updateProcessCleanupContainmentResult(id, true, nil)

	var recovered ProcessCleanupIncident
	found := false
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			recovered, found = incident, true
			break
		}
	}
	if !found || recovered.State != ProcessCleanupIncidentRecovered || !recovered.ContainmentClosed {
		t.Fatalf("incident did not reach recovered state after complete proof: %+v", recovered)
	}

	// A delayed failure from an obsolete cleanup owner must not revoke a
	// successful native close or turn a fully resolved incident back to failed.
	updateProcessCleanupContainmentResult(id, false, errors.New("stale close failure"))

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if incident.State != ProcessCleanupIncidentRecovered || !incident.ContainmentClosed {
			t.Fatalf("stale failure revoked confirmed cleanup proof: %+v", incident)
		}
		if incident.ContainmentError != "" || !incident.CompletedAt.Equal(recovered.CompletedAt) {
			t.Fatalf("stale failure changed terminal diagnostics: before=%+v after=%+v", recovered, incident)
		}
		return
	}
	t.Fatal("cleanup incident was not retained")
}

func TestProcessCleanupIncidentReapProofCannotBeRevoked(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424260, RuntimeType: "example:monotonic-reap-proof",
		State:         ProcessCleanupIncidentRecovered,
		ProcessReaped: true, DescendantsConfirmed: true,
		GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
		ContainmentClosed: true,
	})
	var recovered ProcessCleanupIncident
	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			recovered = incident
			break
		}
	}
	if recovered.ID == 0 || !processCleanupIncidentResolved(recovered) {
		t.Fatalf("incident did not start with complete reap proof: %+v", recovered)
	}

	updateProcessCleanupIncidentReapResult(id, false, false, errors.New("stale wait failure"))

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID != id {
			continue
		}
		if !processCleanupIncidentResolved(incident) || incident.State != ProcessCleanupIncidentRecovered {
			t.Fatalf("stale wait failure revoked confirmed reap proof: %+v", incident)
		}
		if incident.ReapError != "" || !incident.CompletedAt.Equal(recovered.CompletedAt) {
			t.Fatalf("stale wait failure changed terminal diagnostics: before=%+v after=%+v", recovered, incident)
		}
		return
	}
	t.Fatal("cleanup incident was not retained")
}
