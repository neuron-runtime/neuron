package process

import (
	"io"
	"sort"
	"sync"
	"time"
)

const (
	ProcessCleanupIncidentAwaitingContainment = "awaiting_containment"
	ProcessCleanupIncidentAwaitingReap        = "awaiting_reap"
	ProcessCleanupIncidentRecoveringReap      = "recovering_reap"
	ProcessCleanupIncidentRecovering          = "recovering_containment"
	ProcessCleanupIncidentRecovered           = "recovered"
	ProcessCleanupIncidentFailed              = "failed"
)

// ProcessCleanupIncident records the independently verified phases of a
// worker cleanup transaction. It is diagnostic evidence, not permission to
// release a generation pin: pool teardown still owns that decision.
type ProcessCleanupIncident struct {
	ID                            uint64
	PID                           int
	RuntimeType                   string
	Version                       string
	Digest                        string
	State                         string
	StartedAt                     time.Time
	LastAttemptAt                 time.Time
	CompletedAt                   time.Time
	ProcessReaped                 bool
	DescendantsConfirmed          bool
	GenerationPinDescriptorClosed bool
	SocketDirectoryRemoved        bool
	ContainmentClosed             bool
	// ContainmentAttempts counts actual Close/CloseContext calls, including
	// the bounded retry performed within a cleanup round.
	ContainmentAttempts int
	ContainmentError    string
	ReapError           string
	Error               string
}

type retainedWorkerContainment struct {
	closer     io.Closer
	incidentID uint64
}

type lateReapRecovery struct {
	incidentID uint64
	done       <-chan struct{}
}

var processCleanupIncidents struct {
	sync.Mutex
	nextID  uint64
	dropped uint64
	records map[uint64]ProcessCleanupIncident
}

const maxProcessCleanupIncidents = 256

// recordProcessCleanupIncident stores a snapshot of the cleanup facts known at
// the point the pool takes ownership of an unresolved worker cleanup.
func recordProcessCleanupIncident(incident ProcessCleanupIncident) uint64 {
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	if processCleanupIncidents.records == nil {
		processCleanupIncidents.records = make(map[uint64]ProcessCleanupIncident)
	}
	processCleanupIncidents.nextID++
	incident.ID = processCleanupIncidents.nextID
	incident.StartedAt = time.Now().UTC()
	if !incident.ContainmentClosed {
		if incident.ContainmentAttempts == 0 {
			incident.ContainmentAttempts = 1
		}
		incident.LastAttemptAt = incident.StartedAt
	}
	processCleanupIncidents.records[incident.ID] = incident
	pruneProcessCleanupIncidentsLocked()
	return incident.ID
}

// updateProcessCleanupIncidentReapResult reconciles an incident after the
// sole OS Wait owner eventually returns. A late ProcessState is authoritative
// for the primary process only; descendants remain unconfirmed unless the
// caller independently completed the relevant containment/descendant proof.
func updateProcessCleanupIncidentReapResult(id uint64, processReaped, descendantsConfirmed bool, waitErr error) {
	if id == 0 {
		return
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	if !ok {
		return
	}
	// Wait has a single owner. Once that owner has published an authoritative
	// reap result, a delayed/stale failure notification cannot alter its proof
	// or terminal diagnostics.
	if incident.ProcessReaped && !processReaped {
		return
	}
	if processReaped {
		incident.ProcessReaped = true
		incident.GenerationPinDescriptorClosed = true
		incident.ReapError = ""
		if descendantsConfirmed {
			incident.DescendantsConfirmed = true
		}
	} else if !incident.ProcessReaped && waitErr != nil {
		incident.ReapError = waitErr.Error()
		if incident.State == ProcessCleanupIncidentAwaitingReap ||
			incident.State == ProcessCleanupIncidentRecoveringReap {
			incident.State = ProcessCleanupIncidentFailed
			incident.CompletedAt = time.Now().UTC()
		}
	}
	if processCleanupIncidentResolved(incident) {
		incident.State = ProcessCleanupIncidentRecovered
		incident.CompletedAt = time.Now().UTC()
	} else if processReaped && (incident.State == ProcessCleanupIncidentAwaitingReap ||
		incident.State == ProcessCleanupIncidentRecoveringReap) {
		// The late wait resolved the primary-process uncertainty. Keep any
		// remaining proof gap explicit rather than reporting recovery.
		incident.State = ProcessCleanupIncidentFailed
		incident.CompletedAt = time.Now().UTC()
	}
	processCleanupIncidents.records[id] = incident
}

func updateProcessCleanupIncidentState(id uint64, state, message string) {
	if id == 0 {
		return
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	if !ok {
		return
	}
	incident.State = state
	if message != "" {
		incident.Error = message
	}
	if state != ProcessCleanupIncidentAwaitingContainment {
		incident.CompletedAt = time.Now().UTC()
	}
	processCleanupIncidents.records[id] = incident
}

func updateProcessCleanupContainmentAttempt(id uint64) {
	updateProcessCleanupContainmentAttempts(id, 1)
}

func updateProcessCleanupContainmentAttempts(id uint64, attempts int) {
	if id == 0 || attempts <= 0 {
		return
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	if !ok {
		return
	}
	incident.ContainmentAttempts += attempts
	incident.LastAttemptAt = time.Now().UTC()
	processCleanupIncidents.records[id] = incident
}

func updateProcessCleanupContainmentResult(id uint64, closed bool, err error) {
	if id == 0 {
		return
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	if !ok {
		return
	}
	if closed {
		// Cleanup proofs are monotonic. A delayed failure notification from a
		// stale owner must never revoke a containment close already confirmed
		// by the current owner.
		incident.ContainmentClosed = true
		incident.ContainmentError = ""
		incident.DescendantsConfirmed = true
		// Reconcile the complete proof set, not just the incident's previous
		// state. Once every independently required predicate is true, the
		// incident is recovered even if an earlier attempt recorded a failure.
		if processCleanupIncidentResolved(incident) {
			incident.State = ProcessCleanupIncidentRecovered
			incident.CompletedAt = time.Now().UTC()
		}
	} else if !incident.ContainmentClosed && err != nil {
		incident.ContainmentError = err.Error()
		// A failed retry does not turn a recoverable incident into an
		// independent cleanup failure. Keep it awaiting containment so a
		// later authoritative retry can still resolve the transaction.
		if incident.State != ProcessCleanupIncidentAwaitingContainment &&
			incident.State != ProcessCleanupIncidentRecovering {
			incident.State = ProcessCleanupIncidentFailed
			incident.CompletedAt = time.Now().UTC()
		}
	}
	processCleanupIncidents.records[id] = incident
}

func processCleanupIncidentCanRecoverContainment(id uint64) bool {
	if id == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	return ok &&
		incident.State == ProcessCleanupIncidentAwaitingContainment &&
		incident.ProcessReaped &&
		incident.GenerationPinDescriptorClosed &&
		incident.SocketDirectoryRemoved &&
		!incident.ContainmentClosed
}

func processCleanupIncidentCanRecoverReap(id uint64) bool {
	if id == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	return ok && incident.State == ProcessCleanupIncidentAwaitingReap &&
		!incident.ProcessReaped && !incident.GenerationPinDescriptorClosed &&
		incident.SocketDirectoryRemoved
}

func processCleanupIncidentReapProven(id uint64) bool {
	if id == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	return ok && incident.ProcessReaped && incident.GenerationPinDescriptorClosed
}

func processCleanupIncidentContainmentClosed(id uint64) bool {
	if id == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	return ok && incident.ContainmentClosed
}

func markProcessCleanupIncidentsRecoveringReap(ids []uint64) bool {
	if len(ids) == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
		incident, ok := processCleanupIncidents.records[id]
		if id == 0 || !ok || incident.State != ProcessCleanupIncidentAwaitingReap ||
			incident.ProcessReaped || incident.GenerationPinDescriptorClosed ||
			!incident.SocketDirectoryRemoved {
			return false
		}
	}
	for _, id := range ids {
		incident := processCleanupIncidents.records[id]
		incident.State = ProcessCleanupIncidentRecoveringReap
		processCleanupIncidents.records[id] = incident
	}
	return true
}

// markProcessCleanupIncidentsRecoveringMixed atomically transfers a group of
// late-reap and containment-only incidents to one recovery owner. Validating
// both classes under the registry lock prevents a partial ownership transfer.
func markProcessCleanupIncidentsRecoveringMixed(reapIDs, containmentIDs []uint64) bool {
	if len(reapIDs)+len(containmentIDs) == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	seen := make(map[uint64]struct{}, len(reapIDs)+len(containmentIDs))
	for _, id := range reapIDs {
		incident, ok := processCleanupIncidents.records[id]
		if id == 0 || !ok || incident.State != ProcessCleanupIncidentAwaitingReap ||
			incident.ProcessReaped || incident.GenerationPinDescriptorClosed ||
			!incident.SocketDirectoryRemoved {
			return false
		}
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
	}
	for _, id := range containmentIDs {
		incident, ok := processCleanupIncidents.records[id]
		if id == 0 || !ok || incident.State != ProcessCleanupIncidentAwaitingContainment ||
			!incident.ProcessReaped || !incident.GenerationPinDescriptorClosed ||
			!incident.SocketDirectoryRemoved || incident.ContainmentClosed {
			return false
		}
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
	}
	for _, id := range reapIDs {
		incident := processCleanupIncidents.records[id]
		incident.State = ProcessCleanupIncidentRecoveringReap
		processCleanupIncidents.records[id] = incident
	}
	for _, id := range containmentIDs {
		incident := processCleanupIncidents.records[id]
		incident.State = ProcessCleanupIncidentRecovering
		processCleanupIncidents.records[id] = incident
	}
	return true
}

func markProcessCleanupIncidentsRecovering(ids []uint64) bool {
	if len(ids) == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
		incident, ok := processCleanupIncidents.records[id]
		if id == 0 || !ok || incident.State != ProcessCleanupIncidentAwaitingContainment ||
			!incident.ProcessReaped || !incident.GenerationPinDescriptorClosed ||
			!incident.SocketDirectoryRemoved || incident.ContainmentClosed {
			return false
		}
	}
	for _, id := range ids {
		incident := processCleanupIncidents.records[id]
		incident.State = ProcessCleanupIncidentRecovering
		processCleanupIncidents.records[id] = incident
	}
	return true
}

func processCleanupIncidentIsResolved(id uint64) bool {
	if id == 0 {
		return false
	}
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	incident, ok := processCleanupIncidents.records[id]
	return ok && processCleanupIncidentResolved(incident)
}

func processCleanupIncidentResolved(incident ProcessCleanupIncident) bool {
	return incident.ProcessReaped &&
		incident.DescendantsConfirmed &&
		incident.GenerationPinDescriptorClosed &&
		incident.SocketDirectoryRemoved &&
		incident.ContainmentClosed
}

func pruneProcessCleanupIncidentsLocked() {
	for len(processCleanupIncidents.records) > maxProcessCleanupIncidents {
		var oldestTerminal uint64
		for id, incident := range processCleanupIncidents.records {
			if !processCleanupIncidentResolved(incident) {
				continue
			}
			if oldestTerminal == 0 || id < oldestTerminal {
				oldestTerminal = id
			}
		}
		// Unresolved incidents represent resources still owned by the pool.
		// Never evict them merely to satisfy the historical-record limit.
		if oldestTerminal == 0 {
			return
		}
		delete(processCleanupIncidents.records, oldestTerminal)
		processCleanupIncidents.dropped++
	}
}

// ProcessCleanupIncidents returns a stable snapshot of recent worker cleanup
// transactions. Fully resolved history is bounded and process-local;
// incidents with any unverified cleanup phase are retained even when that
// temporarily exceeds the history limit. The registry does not own resources
// and must never be used as a substitute for pool teardown checks.
func ProcessCleanupIncidents() []ProcessCleanupIncident {
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	out := make([]ProcessCleanupIncident, 0, len(processCleanupIncidents.records))
	for _, incident := range processCleanupIncidents.records {
		out = append(out, incident)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ProcessCleanupIncidentStats summarizes retained incidents and evictions.
type ProcessCleanupIncidentStats struct {
	Retained       int
	Unresolved     int
	Resolved       int
	Awaiting       int
	AwaitingReap   int
	RecoveringReap int
	Recovering     int
	Recovered      int
	Failed         int
	Dropped        uint64
}

func ProcessCleanupIncidentsStats() ProcessCleanupIncidentStats {
	processCleanupIncidents.Lock()
	defer processCleanupIncidents.Unlock()
	stats := ProcessCleanupIncidentStats{
		Retained: len(processCleanupIncidents.records),
		Dropped:  processCleanupIncidents.dropped,
	}
	for _, incident := range processCleanupIncidents.records {
		if processCleanupIncidentResolved(incident) {
			stats.Resolved++
		} else {
			stats.Unresolved++
		}
		switch incident.State {
		case ProcessCleanupIncidentAwaitingContainment:
			stats.Awaiting++
		case ProcessCleanupIncidentAwaitingReap:
			stats.AwaitingReap++
		case ProcessCleanupIncidentRecoveringReap:
			stats.RecoveringReap++
		case ProcessCleanupIncidentRecovering:
			stats.Recovering++
		case ProcessCleanupIncidentRecovered:
			stats.Recovered++
		case ProcessCleanupIncidentFailed:
			stats.Failed++
		}
	}
	return stats
}
