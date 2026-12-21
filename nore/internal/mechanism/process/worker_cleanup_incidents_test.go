package process

import (
	"errors"
	"testing"
	"time"
)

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

func TestProcessCleanupIncidentDoesNotEraseIndependentCleanupFailure(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424251, RuntimeType: "example", Version: "1.0.0", Digest: "sha256:incident-failed",
		State:         ProcessCleanupIncidentFailed,
		ProcessReaped: false, DescendantsConfirmed: false,
		GenerationPinDescriptorClosed: false, SocketDirectoryRemoved: true,
		ContainmentClosed: false, Error: "process reap was not confirmed",
	})
	updateProcessCleanupContainmentAttempt(id, "")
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
		return
	}
	t.Fatal("failed cleanup incident was not retained")
}

func TestProcessCleanupIncidentFailedRetryRemainsFailed(t *testing.T) {
	id := recordProcessCleanupIncident(ProcessCleanupIncident{
		PID: 424252, RuntimeType: "example", State: ProcessCleanupIncidentAwaitingContainment,
		ProcessReaped: true, GenerationPinDescriptorClosed: true,
		SocketDirectoryRemoved: true, ContainmentClosed: false,
	})
	wantErr := errors.New("containment still has active descendants")
	updateProcessCleanupContainmentAttempt(id, "")
	updateProcessCleanupContainmentResult(id, false, wantErr)

	for _, incident := range ProcessCleanupIncidents() {
		if incident.ID == id {
			if incident.State != ProcessCleanupIncidentFailed || incident.ContainmentError != wantErr.Error() {
				t.Fatalf("failed containment retry = %+v", incident)
			}
			if incident.CompletedAt.IsZero() {
				t.Fatal("failed incident has no completion timestamp")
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
			StartedAt: time.Now().UTC(),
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
