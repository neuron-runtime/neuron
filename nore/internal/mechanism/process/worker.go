package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	v1 "github.com/neuron-runtime/neuron/shared/protocol/capabilityruntime/v1"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"github.com/neuron-runtime/neuron/shared/types/provider"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// retainedWorkerGenerationPins is a process-lifetime quarantine. If worker
// teardown cannot be confirmed, dropping the pool's last reference could let
// an os.File finalizer release the generation lock while a worker still runs.
type retainedWorkerGenerationPinEntry struct {
	id             uint64
	closer         io.Closer
	retainedAt     time.Time
	reason         string
	incidentIDs    []uint64
	closeAttempted bool
	closeError     string
	closeDone      chan struct{}
}

var retainedWorkerGenerationPins struct {
	sync.Mutex
	nextID uint64
	pins   []retainedWorkerGenerationPinEntry
	// closed retains comparable closer identities as tombstones so a later
	// recovery owner cannot recreate a quarantine entry and close the same pin.
	closed map[io.Closer]struct{}
}

type retainedWorkerContainmentEntry struct {
	id         uint64
	item       retainedWorkerContainment
	retainedAt time.Time
}

var retainedWorkerContainments struct {
	sync.Mutex
	nextID uint64
	items  []retainedWorkerContainmentEntry
}

// workerContainmentRecoveryOwners serializes ownership of native containment
// handles across independent incident groups. Incident-state leases alone do
// not prevent two malformed groups from referring to the same native handle.
var workerContainmentRecoveryOwners struct {
	sync.Mutex
	items []retainedWorkerContainment
}

// claimWorkerContainmentRecovery atomically claims every handle in a recovery
// batch. A handle can have only one recovery owner process-wide, even if two
// pools associate it with different incident IDs.
func claimWorkerContainmentRecovery(items []retainedWorkerContainment) bool {
	normalized, ok := normalizeWorkerContainments(items)
	if !ok {
		return false
	}
	if len(normalized) == 0 {
		return true
	}
	workerContainmentRecoveryOwners.Lock()
	defer workerContainmentRecoveryOwners.Unlock()
	for _, item := range normalized {
		for _, owned := range workerContainmentRecoveryOwners.items {
			// A cleanup incident is one containment transaction even when it
			// owns multiple native handles. Do not let two recovery goroutines
			// split those handles: the first successful subset could otherwise
			// publish ContainmentClosed while a sibling is still live.
			if sameWorkerCloser(owned.closer, item.closer) ||
				(item.incidentID != 0 && owned.incidentID == item.incidentID) {
				return false
			}
		}
	}
	workerContainmentRecoveryOwners.items = append(workerContainmentRecoveryOwners.items, normalized...)
	return true
}

// releaseWorkerContainmentRecovery relinquishes only handles whose native
// close has succeeded. Failed handles remain claimed by their current owner.
func releaseWorkerContainmentRecovery(items []retainedWorkerContainment) {
	if len(items) == 0 {
		return
	}
	workerContainmentRecoveryOwners.Lock()
	defer workerContainmentRecoveryOwners.Unlock()
	for _, item := range items {
		for i := 0; i < len(workerContainmentRecoveryOwners.items); {
			owned := workerContainmentRecoveryOwners.items[i]
			if owned.incidentID == item.incidentID && sameWorkerCloser(owned.closer, item.closer) {
				copy(workerContainmentRecoveryOwners.items[i:], workerContainmentRecoveryOwners.items[i+1:])
				workerContainmentRecoveryOwners.items = workerContainmentRecoveryOwners.items[:len(workerContainmentRecoveryOwners.items)-1]
				continue
			}
			i++
		}
	}
}

func retainWorkerContainmentQuarantine(items []retainedWorkerContainment) {
	if len(items) == 0 {
		return
	}
	retainedWorkerContainments.Lock()
	defer retainedWorkerContainments.Unlock()
	for _, item := range items {
		duplicate := false
		for _, retained := range retainedWorkerContainments.items {
			if retained.item.incidentID == item.incidentID && sameWorkerCloser(retained.item.closer, item.closer) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			retainedWorkerContainments.nextID++
			retainedWorkerContainments.items = append(retainedWorkerContainments.items, retainedWorkerContainmentEntry{
				id: retainedWorkerContainments.nextID, item: item, retainedAt: time.Now().UTC(),
			})
		}
	}
}

// releaseWorkerContainmentQuarantine relinquishes only the exact native
// handles whose close operation has succeeded. Incident IDs alone are not
// sufficient: one cleanup incident may own multiple independent boundaries.
func releaseWorkerContainmentQuarantine(items []retainedWorkerContainment) {
	if len(items) == 0 {
		return
	}
	retainedWorkerContainments.Lock()
	defer retainedWorkerContainments.Unlock()
	for _, item := range items {
		for i := 0; i < len(retainedWorkerContainments.items); {
			entry := retainedWorkerContainments.items[i]
			if entry.item.incidentID == item.incidentID && sameWorkerCloser(entry.item.closer, item.closer) {
				copy(retainedWorkerContainments.items[i:], retainedWorkerContainments.items[i+1:])
				retainedWorkerContainments.items = retainedWorkerContainments.items[:len(retainedWorkerContainments.items)-1]
				continue
			}
			i++
		}
	}
}

// releaseWorkerGenerationPinQuarantine removes a pin only after its owning
// Close has succeeded. A failed close must remain visible and strongly held.
var errWorkerGenerationPinCloseAlreadyAttempted = errors.New("generation pin close was already attempted by another owner")

// closeWorkerGenerationPinOnce claims the quarantined pin before invoking its
// idempotent-but-terminal Close contract. runtimepin.Lock marks itself closed
// even when OS unlock reports an error, so a failed Close must never be retried.
func closeWorkerGenerationPinOnce(pin io.Closer, incidentIDs []uint64) error {
	if pin == nil {
		return nil
	}
	value := reflect.ValueOf(pin)
	if !value.IsValid() || !value.Comparable() {
		return errors.New("generation pin closer identity is not comparable; refusing an unsafe close")
	}
	retainWorkerGenerationPinForIncidents(pin, incidentIDs)
	retainedWorkerGenerationPins.Lock()
	var entry *retainedWorkerGenerationPinEntry
	for i := range retainedWorkerGenerationPins.pins {
		if sameWorkerCloser(retainedWorkerGenerationPins.pins[i].closer, pin) {
			entry = &retainedWorkerGenerationPins.pins[i]
			break
		}
	}
	if retainedWorkerGenerationPins.closed != nil {
		if _, attempted := retainedWorkerGenerationPins.closed[pin]; attempted {
			var closeDone <-chan struct{}
			if entry != nil {
				closeDone = entry.closeDone
			}
			retainedWorkerGenerationPins.Unlock()
			if closeDone != nil {
				<-closeDone
				retainedWorkerGenerationPins.Lock()
				stillRetained := false
				for i := range retainedWorkerGenerationPins.pins {
					if sameWorkerCloser(retainedWorkerGenerationPins.pins[i].closer, pin) {
						stillRetained = true
						break
					}
				}
				retainedWorkerGenerationPins.Unlock()
				if !stillRetained {
					return nil
				}
				return errWorkerGenerationPinCloseAlreadyAttempted
			}
			if entry == nil {
				// A completed close has no in-flight owner to join. Reject a
				// stale post-completion attempt even when the earlier Close
				// succeeded; only callers that joined closeDone inherit success.
				return errWorkerGenerationPinCloseAlreadyAttempted
			}
			return errWorkerGenerationPinCloseAlreadyAttempted
		}
	}
	if entry == nil || entry.closeAttempted {
		retainedWorkerGenerationPins.Unlock()
		return errWorkerGenerationPinCloseAlreadyAttempted
	}
	entry.closeAttempted = true
	entry.closeDone = make(chan struct{})
	closeDone := entry.closeDone
	if retainedWorkerGenerationPins.closed == nil {
		retainedWorkerGenerationPins.closed = make(map[io.Closer]struct{})
	}
	retainedWorkerGenerationPins.closed[pin] = struct{}{}
	retainedWorkerGenerationPins.Unlock()

	closeErr := pin.Close()
	retainedWorkerGenerationPins.Lock()
	if closeErr != nil {
		for i := range retainedWorkerGenerationPins.pins {
			if sameWorkerCloser(retainedWorkerGenerationPins.pins[i].closer, pin) {
				retainedWorkerGenerationPins.pins[i].closeError = closeErr.Error()
				retainedWorkerGenerationPins.pins[i].reason = "generation pin close failed; ownership outcome requires reconciliation"
				break
			}
		}
	} else {
		// Publish successful removal and completion together under the same
		// lock. Otherwise a racing stale owner can observe the tombstone after
		// quarantine removal but before closeDone is closed and misclassify an
		// in-flight success as a post-completion duplicate.
		for i := 0; i < len(retainedWorkerGenerationPins.pins); {
			if sameWorkerCloser(retainedWorkerGenerationPins.pins[i].closer, pin) {
				copy(retainedWorkerGenerationPins.pins[i:], retainedWorkerGenerationPins.pins[i+1:])
				retainedWorkerGenerationPins.pins = retainedWorkerGenerationPins.pins[:len(retainedWorkerGenerationPins.pins)-1]
				continue
			}
			i++
		}
	}
	close(closeDone)
	retainedWorkerGenerationPins.Unlock()
	if closeErr != nil {
		return closeErr
	}
	return nil
}

func releaseWorkerGenerationPinQuarantine(pin io.Closer) {
	if pin == nil {
		return
	}
	retainedWorkerGenerationPins.Lock()
	defer retainedWorkerGenerationPins.Unlock()
	for i := 0; i < len(retainedWorkerGenerationPins.pins); {
		if sameWorkerCloser(retainedWorkerGenerationPins.pins[i].closer, pin) {
			copy(retainedWorkerGenerationPins.pins[i:], retainedWorkerGenerationPins.pins[i+1:])
			retainedWorkerGenerationPins.pins = retainedWorkerGenerationPins.pins[:len(retainedWorkerGenerationPins.pins)-1]
			continue
		}
		i++
	}
}

func retainWorkerGenerationPin(pin io.Closer, reasons ...string) {
	retainWorkerGenerationPinForIncidents(pin, nil, reasons...)
}

// retainWorkerGenerationPinForIncidents records the cleanup group whose proof gates release.
// The association is diagnostic only and never authorizes diagnostics to close the pin.
func retainWorkerGenerationPinForIncidents(pin io.Closer, incidentIDs []uint64, reasons ...string) {
	if pin == nil {
		return
	}
	reason := "cleanup ownership could not be safely released"
	if len(reasons) > 0 && reasons[0] != "" {
		reason = reasons[0]
	}
	retainedWorkerGenerationPins.Lock()
	defer retainedWorkerGenerationPins.Unlock()
	for i := range retainedWorkerGenerationPins.pins {
		if sameWorkerCloser(retainedWorkerGenerationPins.pins[i].closer, pin) {
			// Preserve terminal close-attempt metadata and its explanation.
			if !retainedWorkerGenerationPins.pins[i].closeAttempted {
				retainedWorkerGenerationPins.pins[i].reason = reason
			}
			retainedWorkerGenerationPins.pins[i].incidentIDs = mergeWorkerIncidentIDs(retainedWorkerGenerationPins.pins[i].incidentIDs, incidentIDs)
			return
		}
	}
	if retainedWorkerGenerationPins.closed != nil {
		if _, alreadyClosed := retainedWorkerGenerationPins.closed[pin]; alreadyClosed {
			return
		}
	}
	retainedWorkerGenerationPins.nextID++
	retainedWorkerGenerationPins.pins = append(retainedWorkerGenerationPins.pins, retainedWorkerGenerationPinEntry{
		id: retainedWorkerGenerationPins.nextID, closer: pin,
		retainedAt: time.Now().UTC(), reason: reason,
		incidentIDs: mergeWorkerIncidentIDs(nil, incidentIDs),
	})
}

// mergeWorkerIncidentIDs returns a sorted, duplicate-free copy for stable diagnostics.
func mergeWorkerIncidentIDs(existing, additional []uint64) []uint64 {
	seen := make(map[uint64]struct{}, len(existing)+len(additional))
	merged := make([]uint64, 0, len(existing)+len(additional))
	for _, id := range append(append([]uint64(nil), existing...), additional...) {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		merged = append(merged, id)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i] < merged[j] })
	return merged
}

func workerContainmentIncidentIDs(items []retainedWorkerContainment) []uint64 {
	ids := make([]uint64, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.incidentID)
	}
	return mergeWorkerIncidentIDs(nil, ids)
}

func workerCleanupIncidentIDs(items []retainedWorkerContainment, recoveries []lateReapRecovery) []uint64 {
	ids := workerContainmentIncidentIDs(items)
	for _, recovery := range recoveries {
		ids = append(ids, recovery.incidentID)
	}
	return mergeWorkerIncidentIDs(nil, ids)
}

// sameWorkerCloser compares closer identity only when the dynamic values are
// safely comparable. Most native generation pins are pointer-backed; opaque
// non-comparable implementations are conservatively retained as distinct.
func sameWorkerCloser(left, right io.Closer) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	leftValue := reflect.ValueOf(left)
	rightValue := reflect.ValueOf(right)
	if leftValue.Type() != rightValue.Type() || !leftValue.Comparable() || !rightValue.Comparable() {
		return false
	}
	return leftValue.Interface() == rightValue.Interface()
}

// ProcessGenerationPinQuarantine describes one generation pin retained beyond
// its worker-pool lifetime. It exposes diagnostic metadata, never the native handle.
type ProcessGenerationPinQuarantine struct {
	ID                    uint64
	RetainedAt            time.Time
	Reason                string
	IncidentIDs           []uint64
	CloseAttempted        bool
	CloseError            string
	Status                string
	UnresolvedIncidentIDs []uint64
	MissingIncidentIDs    []uint64
}

// ProcessContainmentQuarantine describes one retained native containment
// handle. Status is reconciled against its cleanup incident at snapshot time.
type ProcessContainmentQuarantine struct {
	ID               uint64
	IncidentID       uint64
	RetainedAt       time.Time
	LastAttemptAt    time.Time
	Attempts         int
	Status           string
	RecoveryEligible bool
	Reason           string
}

// ProcessCleanupQuarantineStats describes resources retained beyond their
// worker-pool lifetime. GenerationPinQuarantines contains metadata only;
// native handles and release operations remain private to the owner.
type ProcessCleanupQuarantineStats struct {
	ContainmentHandles       int
	GenerationPins           int
	ContainmentQuarantines   []ProcessContainmentQuarantine
	GenerationPinQuarantines []ProcessGenerationPinQuarantine
	IncidentIDs              []uint64
}

// reconcileWorkerContainmentQuarantine drops stale strong references only
// when the incident registry proves every independently required cleanup
// predicate. A successful process wait or one closed handle is insufficient:
// the incident must also prove descendant termination, generation-pin
// descriptor closure, artifact removal, and complete containment closure.
func reconcileWorkerContainmentQuarantine(incidents []ProcessCleanupIncident) {
	resolved := make(map[uint64]struct{}, len(incidents))
	for _, incident := range incidents {
		if processCleanupIncidentResolved(incident) {
			resolved[incident.ID] = struct{}{}
		}
	}
	if len(resolved) == 0 {
		return
	}
	retainedWorkerContainments.Lock()
	filtered := retainedWorkerContainments.items[:0]
	for _, entry := range retainedWorkerContainments.items {
		if _, ok := resolved[entry.item.incidentID]; ok {
			continue
		}
		filtered = append(filtered, entry)
	}
	retainedWorkerContainments.items = filtered
	retainedWorkerContainments.Unlock()
}

// ProcessCleanupQuarantine returns a stable diagnostic snapshot of process-
// lifetime quarantines. A quarantined resource is intentionally not released
// by this API; only its owning recovery path may close it after proving cleanup.
func ProcessCleanupQuarantine() ProcessCleanupQuarantineStats {
	incidents := ProcessCleanupIncidents()
	reconcileWorkerContainmentQuarantine(incidents)

	retainedWorkerContainments.Lock()
	containments := append([]retainedWorkerContainmentEntry(nil), retainedWorkerContainments.items...)
	retainedWorkerContainments.Unlock()

	incidentByID := make(map[uint64]ProcessCleanupIncident)
	for _, incident := range incidents {
		incidentByID[incident.ID] = incident
	}
	containmentMetadata := make([]ProcessContainmentQuarantine, 0, len(containments))
	for _, retained := range containments {
		metadata := ProcessContainmentQuarantine{
			ID: retained.id, IncidentID: retained.item.incidentID,
			RetainedAt: retained.retainedAt, Status: "incident_unavailable",
			Reason: "cleanup incident is no longer available",
		}
		if incident, ok := incidentByID[retained.item.incidentID]; ok {
			metadata.LastAttemptAt = incident.LastAttemptAt
			metadata.Attempts = incident.ContainmentAttempts
			metadata.RecoveryEligible = incident.ProcessReaped &&
				incident.GenerationPinDescriptorClosed &&
				incident.SocketDirectoryRemoved && !incident.ContainmentClosed &&
				(incident.State == ProcessCleanupIncidentAwaitingContainment ||
					incident.State == ProcessCleanupIncidentRecovering)
			switch incident.State {
			case ProcessCleanupIncidentRecovering, ProcessCleanupIncidentRecoveringReap:
				metadata.Status = "recovering"
			case ProcessCleanupIncidentAwaitingContainment, ProcessCleanupIncidentAwaitingReap:
				metadata.Status = "automatic_recovery_pending"
			case ProcessCleanupIncidentFailed:
				metadata.Status = "manual_intervention"
			case ProcessCleanupIncidentRecovered:
				metadata.Status = "ownership_reconciliation_required"
			default:
				metadata.Status = "incident_state_unknown"
			}
			metadata.Reason = incident.ContainmentError
			if metadata.Reason == "" {
				metadata.Reason = incident.ReapError
			}
			if metadata.Reason == "" {
				metadata.Reason = incident.Error
			}
			if metadata.Reason == "" {
				metadata.Reason = "containment handle remains retained pending cleanup proof"
			}
		}
		containmentMetadata = append(containmentMetadata, metadata)
	}

	retainedWorkerGenerationPins.Lock()
	pins := make([]ProcessGenerationPinQuarantine, 0, len(retainedWorkerGenerationPins.pins))
	for _, retained := range retainedWorkerGenerationPins.pins {
		metadata := ProcessGenerationPinQuarantine{
			ID: retained.id, RetainedAt: retained.retainedAt, Reason: retained.reason,
			IncidentIDs:    append([]uint64(nil), retained.incidentIDs...),
			CloseAttempted: retained.closeAttempted,
			CloseError:     retained.closeError,
		}
		if retained.closeAttempted {
			metadata.Status = "close_attempted_ownership_uncertain"
		} else if len(retained.incidentIDs) == 0 {
			metadata.Status = "owner_unattributed"
		} else {
			for _, incidentID := range retained.incidentIDs {
				incident, ok := incidentByID[incidentID]
				if !ok {
					metadata.MissingIncidentIDs = append(metadata.MissingIncidentIDs, incidentID)
					continue
				}
				if !processCleanupIncidentResolved(incident) {
					metadata.UnresolvedIncidentIDs = append(metadata.UnresolvedIncidentIDs, incidentID)
				}
			}
			switch {
			case len(metadata.MissingIncidentIDs) > 0:
				metadata.Status = "incident_unavailable"
			case len(metadata.UnresolvedIncidentIDs) > 0:
				metadata.Status = "cleanup_pending"
			default:
				// All associated proofs are complete, but diagnostics cannot
				// assume ownership of Close or release the generation lock.
				metadata.Status = "ownership_reconciliation_required"
			}
		}
		pins = append(pins, metadata)
	}
	retainedWorkerGenerationPins.Unlock()

	ids := make([]uint64, 0, len(containments))
	seen := make(map[uint64]struct{}, len(containments))
	for _, retained := range containments {
		if retained.item.incidentID == 0 {
			continue
		}
		if _, ok := seen[retained.item.incidentID]; ok {
			continue
		}
		seen[retained.item.incidentID] = struct{}{}
		ids = append(ids, retained.item.incidentID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ProcessCleanupQuarantineStats{
		ContainmentHandles:       len(containments),
		GenerationPins:           len(pins),
		ContainmentQuarantines:   containmentMetadata,
		GenerationPinQuarantines: pins,
		IncidentIDs:              ids,
	}
}

// workerPool manages a pool of long-lived gRPC worker processes for one
// immutable capability runtime generation. Requests are leased to available workers.
//
// The pool owns the lifetime of its worker processes, which is deliberately
// independent of any individual request: a worker is started once, reused
// across requests, and terminated only when the pool closes. Worker processes
// are therefore never bound to a request context, because a caller that
// disconnects must not take down a worker that other requests are queued on.
type workerPool struct {
	type_               string
	version             string
	digest              string
	entrypoint          string
	protocol            string
	maxWorkers          int
	rootDir             string
	generationStoreRoot string
	logger              *slog.Logger

	// available is fixed for the pool lifetime. Fast-path checkout and worker
	// returns coordinate through mu; a capacity waiter receives without mu and
	// rechecks pool state before admitting the worker.
	available chan *worker

	// closedCh wakes requests that are waiting for a worker when shutdown
	// closes admission. It is closed exactly once while mu is held.
	closedCh chan struct{}

	// lifetimeCtx owns child process lifetime independently of an Execute
	// request. Shutdown keeps it active while published workers receive their graceful Shutdown RPC and are reaped, then cancels it during finalization.
	lifetimeCtx    context.Context
	cancelLifetime context.CancelFunc

	// startCtx cancels in-flight worker startup without terminating workers
	// that have already completed their readiness handshake. Process lifetime
	// remains active until graceful worker shutdown has completed.
	startCtx     context.Context
	cancelStarts context.CancelFunc

	// mu guards the worker set, the reserved slot count, and the holder
	// refcount. It is never held across a worker start, a network call, or any
	// other blocking operation.
	mu       sync.Mutex
	workers  []*worker
	reserved int
	closed   bool
	holders  int

	// starts counts reserved worker launches. Shutdown closes admission under mu
	// before waiting on this group, so no Add can race with Wait.
	starts sync.WaitGroup

	// shutdown is executed once in the background. Callers wait on the
	// shared completion signal with their own contexts, so a caller deadline
	// never strands another Close caller behind sync.Once or an unbounded
	// startup join. The generation pin remains owned until finalization ends.
	shutdownMu      sync.Mutex
	shutdownStarted bool
	shutdownDone    chan struct{}
	shutdownErr     error

	// teardownErr records failures from workers discarded before pool shutdown.
	// Such a failure closes admission and prevents generation-pin release: the
	// worker may have descendants whose containment could not be confirmed.
	teardownErr error

	// retainedContainments keeps ownership of partially torn-down process
	// containers until provider shutdown can make a final cleanup attempt.
	// In particular, Linux cgroups remain addressable after a failed kill or
	// emptiness wait and must not be orphaned when startup rollback returns.
	retainedContainments []retainedWorkerContainment
	lateReapRecoveries   []lateReapRecovery
	// containmentRecoveryInterval bounds the delay between pool-independent
	// retries after shutdown has returned an error. Tests may shorten it.
	containmentRecoveryInterval time.Duration

	// generationPin is owned by this shared pool, not by any individual
	// provider.Instance handle. It remains held until every worker has stopped.
	generationPin     io.Closer
	generationPinPath string

	// transferGenerationPin creates an independent descriptor-backed lease for
	// each worker process. Unix launch helpers attach it before the entrypoint
	// executes. Windows LockFileEx locks cannot be inherited, so the Go worker SDK
	// reacquires an independent shared pin from the canonical store identity
	// during startup instead of receiving this descriptor. The host pool retains
	// its own pin until the worker is reaped; crash-safe GC remains disabled.
	transferGenerationPin func(context.Context) (*os.File, error)

	// onShutdown deregisters this pool from its owner when the pool is torn
	// down. Without it a closed pool would stay reachable through the owner's
	// index, and the next Start would hand back a pool whose workers are gone.
	//
	// It is invoked after mu is released, so it may take the owner's lock.
	onShutdown func()
}

// workerPoolInstance is the per-Start ownership handle for a shared workerPool.
// Every Start receives a distinct handle, even when the underlying workers are
// shared. This makes Close idempotent per caller instead of decrementing the
// shared holder count every time the same pointer is closed.
type workerPoolInstance struct {
	pool *workerPool

	mu            sync.Mutex
	closed        bool
	closeStarted  bool
	closeDone     <-chan struct{}
	closeWaitPool bool
}

func newWorkerPoolInstance(pool *workerPool) *workerPoolInstance {
	return &workerPoolInstance{pool: pool}
}

func (i *workerPoolInstance) Execute(ctx context.Context, req *capabilityrt.Request) (*capabilityrt.Response, error) {
	i.mu.Lock()
	closed := i.closed
	i.mu.Unlock()
	if closed {
		return nil, errors.New("capability runtime instance is closed")
	}
	return i.pool.Execute(ctx, req)
}

func (i *workerPoolInstance) Health(ctx context.Context) error {
	i.mu.Lock()
	closed := i.closed
	i.mu.Unlock()
	if closed {
		return errors.New("capability runtime instance is closed")
	}
	return i.pool.Health(ctx)
}

func (i *workerPoolInstance) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	i.mu.Lock()
	if !i.closeStarted {
		i.closeStarted = true
		i.closed = true
		i.closeDone, i.closeWaitPool = i.pool.releaseStart(ctx)
	}
	done := i.closeDone
	waitPool := i.closeWaitPool
	i.mu.Unlock()
	if !waitPool {
		return nil
	}

	select {
	case <-done:
		if waitPool {
			return i.pool.shutdownErr
		}
		return nil
	case <-ctx.Done():
		select {
		case <-done:
			if waitPool {
				return i.pool.shutdownErr
			}
			return nil
		default:
			return ctx.Err()
		}
	}
}

// newWorkerPool constructs a pool with its availability channel sized to the
// worker capacity. The channel is fixed for the pool's lifetime: sizing it
// lazily at first use would require synchronisation on every request.
//
// A pool starts with one holder, the Start call that created it. Each
// additional Start returning the same pool adds a holder, and each release
// removes one.
func newWorkerPool(spec provider.Spec, protocol string, maxWorkers int, logger *slog.Logger, generationPins ...io.Closer) *workerPool {
	lifetimeCtx, cancelLifetime := context.WithCancel(context.Background())
	startCtx, cancelStarts := context.WithCancel(context.Background())
	var generationPin io.Closer
	if len(generationPins) > 0 {
		generationPin = generationPins[0]
	}
	pool := &workerPool{
		type_:               spec.Type,
		version:             spec.Version,
		digest:              spec.Digest,
		entrypoint:          spec.Entrypoint,
		protocol:            protocol,
		maxWorkers:          maxWorkers,
		rootDir:             spec.RootDir,
		generationStoreRoot: spec.GenerationStoreRoot,
		available:           make(chan *worker, maxWorkers),
		closedCh:            make(chan struct{}),
		shutdownDone:        make(chan struct{}),
		lifetimeCtx:         lifetimeCtx,
		cancelLifetime:      cancelLifetime,
		startCtx:            startCtx,
		cancelStarts:        cancelStarts,
		holders:             1,
		logger:              logger,
		generationPin:       generationPin,
	}
	if pathProvider, ok := generationPin.(interface{ PinPath() string }); ok {
		pool.generationPinPath = pathProvider.PinPath()
	}
	if transferable, ok := generationPin.(interface {
		ForkForTransfer(context.Context) (*os.File, error)
	}); ok {
		pool.transferGenerationPin = transferable.ForkForTransfer
	}
	return pool
}

// markClosedLocked closes worker admission and wakes capacity waiters. The
// caller must hold p.mu. Every pool is constructed with a non-nil closedCh.
func (p *workerPool) markClosedLocked() {
	if !p.closed {
		p.closed = true
		close(p.closedCh)
	}
}

// tryAcquire records an additional holder unless the pool has already begun
// shutdown. The caller holds the provider index lock, so a failed acquisition
// can be replaced in the index without handing out a closed pool.
func (p *workerPool) tryAcquire() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.holders == 0 {
		return false
	}
	p.holders++
	return true
}

// release drops one holder and terminates the pool's workers once the last
// holder is gone. This is what lets several instances share warm workers without
// any one instance's shutdown taking down the others.
//
// It is safe to call more times than acquire: the pool is torn down at most once.
func (p *workerPool) releaseStart(ctx context.Context) (<-chan struct{}, bool) {
	p.mu.Lock()
	if p.holders > 0 {
		p.holders--
	}
	last := p.holders == 0
	if last {
		// Close admission and wake queued requests before dropping mu. A
		// concurrent Start must not reacquire a pool whose last holder has
		// already begun releasing it.
		p.markClosedLocked()
	}
	p.mu.Unlock()

	if !last {
		done := make(chan struct{})
		close(done)
		return done, false
	}
	return p.beginShutdown(ctx), true
}

// shutdown terminates every worker in the pool. It is idempotent across
// provider-level forced teardown and per-instance final-holder release.
func (p *workerPool) beginShutdown(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		ctx = context.Background()
	}
	p.shutdownMu.Lock()
	if !p.shutdownStarted {
		p.shutdownStarted = true
		// Teardown is a pool-owned transaction, not work owned by the
		// caller that happened to trigger it. Each caller's context bounds
		// only its wait in shutdown; worker shutdown uses its own bounded
		// grace/termination policy and must finish even if this caller leaves.
		go p.shutdownWorkers(context.Background())
	}
	done := p.shutdownDone
	p.shutdownMu.Unlock()
	return done
}

func (p *workerPool) shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	done := p.beginShutdown(ctx)
	select {
	case <-done:
		return p.shutdownErr
	case <-ctx.Done():
		// Prefer a completed result when completion races the caller deadline.
		select {
		case <-done:
			return p.shutdownErr
		default:
			return ctx.Err()
		}
	}
}

// shutdownWorkers owns the complete teardown transaction. It deliberately
// outlives callers whose contexts expire while startup is still unwinding:
// releasing the generation pin before those starts finish could permit
// generation collection while a child process still references the files.
func (p *workerPool) shutdownWorkers(ctx context.Context) {
	defer close(p.shutdownDone)

	p.mu.Lock()
	p.markClosedLocked()
	p.holders = 0
	workers := make([]*worker, len(p.workers))
	copy(workers, p.workers)
	p.workers = nil
	onShutdown := p.onShutdown
	p.mu.Unlock()

	// Cancel only in-flight startup attempts before joining them. The
	// process lifetime context also drives exec.CommandContext cancellation;
	// cancelling it here would kill already-ready workers before they can
	// receive the graceful Shutdown RPC below.
	p.cancelStarts()

	// Deregister before waiting for in-flight starts or reaping workers.
	if onShutdown != nil {
		onShutdown()
	}

	// closed is set under mu before this wait, so no new reservation can be
	// added. A start that observes closed must tear down its child and release
	// its reservation before shutdown proceeds. This join is intentionally
	// not caller-context-cancellable: the generation pin cannot be released
	// until every launch has relinquished ownership of its child.
	p.starts.Wait()

	p.mu.Lock()
	p.reserved = 0
	teardownErr := p.teardownErr
	p.mu.Unlock()

	var errs []error
	if teardownErr != nil {
		errs = append(errs, teardownErr)
	}
	// Workers are independent processes. Reap them concurrently so one slow
	// worker cannot consume the entire shutdown budget before others receive
	// their graceful Shutdown RPC.
	var workerShutdowns sync.WaitGroup
	workerErrors := make(chan error, len(workers))
	for _, w := range workers {
		workerShutdowns.Add(1)
		go func(w *worker) {
			defer workerShutdowns.Done()
			if err := w.close(ctx); err != nil {
				p.retainWorkerContainmentForError(w.containment, err)
				var recoverable *recoverableContainmentError
				var incidentErr *processCleanupIncidentError
				lateReapOwned := errors.As(err, &incidentErr) && incidentErr.lateReapPending &&
					w.retainLateReapRecovery != nil
				if !errors.As(err, &recoverable) && !lateReapOwned {
					workerErrors <- err
				}
			}
		}(w)
	}
	workerShutdowns.Wait()
	close(workerErrors)
	for err := range workerErrors {
		errs = append(errs, err)
	}

	// Snapshot after published workers have also been closed: their shutdown
	// may have discovered a containment handle that needs a retry. Taking this
	// snapshot earlier would miss those handles and lose ownership at return.
	p.mu.Lock()
	retainedContainments := append([]retainedWorkerContainment(nil), p.retainedContainments...)
	p.retainedContainments = nil
	lateReapRecoveries := append([]lateReapRecovery(nil), p.lateReapRecoveries...)
	p.lateReapRecoveries = nil
	p.mu.Unlock()

	// Retry cleanup for containers whose initial startup rollback could not
	// confirm termination. A transient failure is eligible for asynchronous
	// recovery only when every other cleanup phase is already proven and the
	// native handle supports context-bounded retries.
	var recoveryPending []retainedWorkerContainment
	recoveryEligible := teardownErr == nil
	for _, err := range errs {
		if err != nil {
			recoveryEligible = false
		}
	}
	// Worker-close errors are added above. Only the retry errors appended in
	// this loop may be tolerated by the recovery service.
	var coordinatedContainments []retainedWorkerContainment
	lateReapIDs := make(map[uint64]struct{}, len(lateReapRecoveries))
	for _, recovery := range lateReapRecoveries {
		lateReapIDs[recovery.incidentID] = struct{}{}
	}
	var containmentRound []retainedWorkerContainment
	for _, retained := range retainedContainments {
		if _, coordinated := lateReapIDs[retained.incidentID]; coordinated {
			coordinatedContainments = append(coordinatedContainments, retained)
			continue
		}
		containmentRound = append(containmentRound, retained)
	}
	failedContainments, containmentFailures := closeWorkerContainmentRecoveryBatch(ctx, containmentRound)
	for id, retryErr := range containmentFailures {
		errs = append(errs, fmt.Errorf("retry failed worker containment cleanup for incident %d: %w", id, retryErr))
	}
	for _, retained := range failedContainments {
		_, contextAware := retained.closer.(interface {
			CloseContext(context.Context) error
		})
		if recoveryEligible && contextAware &&
			processCleanupIncidentCanRecoverContainment(retained.incidentID) {
			recoveryPending = append(recoveryPending, retained)
		} else {
			recoveryEligible = false
			p.retainWorkerContainmentIncident(retained.closer, retained.incidentID)
			retainWorkerContainmentQuarantine([]retainedWorkerContainment{retained})
		}
	}

	// A timed-out Wait remains owned by its original goroutine. When every
	// other cleanup phase is proven, transfer the pool pin to a recovery owner
	// that waits for those sole Wait results and reconciles their incidents.
	if recoveryEligible && len(lateReapRecoveries) > 0 {
		// A single recovery owner coordinates late-reap incidents and any
		// independent containment-only incidents. The shared generation pin
		// cannot be released by either class in isolation.
		coordinatedContainments = append(coordinatedContainments, recoveryPending...)
		p.cancelLifetime()
		if len(errs) > 0 {
			p.shutdownErr = fmt.Errorf("close capability runtime %s workers: %w", p.type_, errors.Join(errs...))
		} else {
			p.shutdownErr = fmt.Errorf("close capability runtime %s workers: process reaping remains pending", p.type_)
		}
		if p.startLateReapPinRecovery(lateReapRecoveries, coordinatedContainments) {
			p.generationPin = nil
		} else {
			for _, retained := range coordinatedContainments {
				p.retainWorkerContainmentIncident(retained.closer, retained.incidentID)
			}
			retainWorkerContainmentQuarantine(coordinatedContainments)
			retainWorkerGenerationPinForIncidents(p.generationPin, workerCleanupIncidentIDs(coordinatedContainments, lateReapRecoveries))
			p.generationPin = nil
		}
		return
	}

	// A containment-recovery owner cannot also own unrelated late-reap
	// incidents. Keep the generation pin quarantined rather than transferring
	// it to a recovery goroutine that would not wait for every outstanding
	// process-exit proof.
	if len(lateReapRecoveries) > 0 && len(errs) > 0 {
		recoveryEligible = false
		for _, retained := range coordinatedContainments {
			p.retainWorkerContainmentIncident(retained.closer, retained.incidentID)
		}
		retainWorkerContainmentQuarantine(coordinatedContainments)
	}

	// All published workers have completed their graceful/forced shutdown
	// path. Only now is it safe to release the process context and pool pin.
	p.cancelLifetime()
	if len(errs) > 0 {
		p.shutdownErr = fmt.Errorf("close capability runtime %s workers: %w", p.type_, errors.Join(errs...))
		if recoveryEligible && len(recoveryPending) > 0 &&
			p.startRetainedContainmentRecovery(recoveryPending) {
			p.generationPin = nil // ownership transferred to the recovery goroutine
		} else {
			for _, retained := range recoveryPending {
				p.retainWorkerContainmentIncident(retained.closer, retained.incidentID)
			}
			retainWorkerContainmentQuarantine(recoveryPending)
			retainWorkerGenerationPinForIncidents(p.generationPin, workerCleanupIncidentIDs(recoveryPending, lateReapRecoveries))
			p.generationPin = nil
		}
		return
	}
	if p.generationPin != nil {
		// Normal shutdown and deferred recovery must use the same process-wide
		// close-once gate. A pool-local Close here could race a recovery owner
		// that already transferred this pin after an earlier shutdown attempt.
		if err := closeWorkerGenerationPinOnce(p.generationPin, nil); err != nil {
			p.shutdownErr = fmt.Errorf("release capability runtime %s worker-pool generation pin: %w", p.type_, err)
		}
		p.generationPin = nil
	}
}

// startLateReapPinRecovery transfers the generation pin to the sole owner
// waiting for outstanding OS Wait operations. It never starts another Wait.
// Retained context-aware containment handles may be transferred with the
// incidents; they are retried only after every original Wait proves process
// exit. The pin is released only after the complete cleanup proof is present.
// closeWorkerContainmentRecoveryBatch closes every pending native handle in
// one recovery round, but reconciles incident-level containment only after all
// handles for that incident have succeeded. A single incident may own multiple
// independent containment handles; one successful CloseContext is not proof
// that the entire containment boundary has been dismantled.
func closeWorkerContainmentRecoveryBatch(parent context.Context, pending []retainedWorkerContainment) ([]retainedWorkerContainment, map[uint64]error) {
	return closeWorkerContainmentRecoveryBatchWithOwner(parent, pending, false)
}

// closeWorkerContainmentRecoveryBatchOwned is used only by the process-lifetime
// goroutine that already holds the global native-handle claims.
func closeWorkerContainmentRecoveryBatchOwned(parent context.Context, pending []retainedWorkerContainment) ([]retainedWorkerContainment, map[uint64]error) {
	return closeWorkerContainmentRecoveryBatchWithOwner(parent, pending, true)
}

func closeWorkerContainmentRecoveryBatchWithOwner(parent context.Context, pending []retainedWorkerContainment, ownsClaims bool) ([]retainedWorkerContainment, map[uint64]error) {
	if parent == nil {
		parent = context.Background()
	}
	// Normalize before both claiming and iterating. Claiming already rejected
	// aliases, but iterating the caller's original slice could still Close a
	// same-incident duplicate twice after the normalized claim succeeded.
	normalized, ok := normalizeWorkerContainments(pending)
	if !ok {
		failures := make(map[uint64]error)
		for _, item := range pending {
			// Incident zero is valid for synchronous rollback cleanup even
			// though it cannot be transferred to asynchronous recovery. Keep
			// batch-validation failures observable for those uncorrelated
			// handles too; otherwise shutdown could mistake a rejected batch
			// for a clean close and release the generation pin.
			failures[item.incidentID] = errors.Join(
				failures[item.incidentID],
				errors.New("containment recovery batch contains an invalid or aliased native handle"),
			)
		}
		return append([]retainedWorkerContainment(nil), pending...), failures
	}
	pending = normalized
	if !ownsClaims && !claimWorkerContainmentRecovery(pending) {
		failures := make(map[uint64]error)
		for _, item := range pending {
			failures[item.incidentID] = errors.Join(failures[item.incidentID], errors.New("containment handle is owned by another recovery transaction"))
		}
		return append([]retainedWorkerContainment(nil), pending...), failures
	}
	if !ownsClaims {
		defer releaseWorkerContainmentRecovery(pending)
	}
	next := make([]retainedWorkerContainment, 0, len(pending))
	succeeded := make([]retainedWorkerContainment, 0, len(pending))
	failures := make(map[uint64]error)
	incidentIDs := make(map[uint64]struct{}, len(pending))
	for _, item := range pending {
		incidentIDs[item.incidentID] = struct{}{}
		ctx, cancel := context.WithTimeout(parent, defaultShutdownTimeout)
		attempts, err := closeWorkerContainmentWithRetryCount(ctx, item.closer)
		cancel()
		updateProcessCleanupContainmentAttempts(item.incidentID, attempts)
		if err != nil {
			failures[item.incidentID] = errors.Join(failures[item.incidentID], err)
			next = append(next, item)
		} else {
			succeeded = append(succeeded, item)
		}
	}
	// A successful handle is no longer a process-lifetime quarantine even
	// when another handle in the same incident still needs another retry.
	releaseWorkerContainmentQuarantine(succeeded)
	// Recovery-owner claims are released by the goroutine that owns the batch,
	// never by a synchronous shutdown retry that may share the same handle.
	// Incident-level state is reconciled once, after every handle belonging to
	// the incident in this ownership batch has been attempted. Never let an
	// early successful handle hide a sibling handle that is still failing.
	for id := range incidentIDs {
		if err := failures[id]; err != nil {
			updateProcessCleanupContainmentResult(id, false, err)
		} else {
			updateProcessCleanupContainmentResult(id, true, nil)
		}
	}
	return next, failures
}

// workerContainmentBatchSucceeded returns handles removed from a recovery
// round's pending set. Identity is checked by incident and native closer.
func workerContainmentBatchSucceeded(attempted, pending []retainedWorkerContainment) []retainedWorkerContainment {
	succeeded := make([]retainedWorkerContainment, 0, len(attempted))
	for _, item := range attempted {
		stillPending := false
		for _, remaining := range pending {
			if item.incidentID == remaining.incidentID && sameWorkerCloser(item.closer, remaining.closer) {
				stillPending = true
				break
			}
		}
		if !stillPending {
			succeeded = append(succeeded, item)
		}
	}
	return succeeded
}

// normalizeWorkerContainments removes repeated references to the same
// native handle within one incident. A handle shared across incidents is an
// ownership conflict and must not be closed by either recovery transaction.
func normalizeWorkerContainments(items []retainedWorkerContainment) ([]retainedWorkerContainment, bool) {
	normalized := make([]retainedWorkerContainment, 0, len(items))
	for _, item := range items {
		if item.closer == nil {
			return nil, false
		}
		// Native-handle ownership relies on stable identity across pools and
		// recovery goroutines. Non-comparable dynamic types cannot be safely
		// deduplicated or claimed, so reject them before any Close call.
		closerIdentity := reflect.ValueOf(item.closer)
		if !closerIdentity.IsValid() || !closerIdentity.Comparable() {
			return nil, false
		}
		duplicate := false
		for _, existing := range normalized {
			if !sameWorkerCloser(existing.closer, item.closer) {
				continue
			}
			if existing.incidentID != item.incidentID {
				return nil, false
			}
			duplicate = true
			break
		}
		if !duplicate {
			normalized = append(normalized, item)
		}
	}
	return normalized, true
}

func (p *workerPool) startLateReapPinRecovery(recoveries []lateReapRecovery, containments []retainedWorkerContainment) bool {
	if len(recoveries) == 0 {
		return false
	}
	var ok bool
	containments, ok = normalizeWorkerContainments(containments)
	if !ok {
		return false
	}
	reapIDs := make([]uint64, 0, len(recoveries))
	reapSet := make(map[uint64]struct{}, len(recoveries))
	for _, recovery := range recoveries {
		if recovery.done == nil || !processCleanupIncidentCanRecoverReap(recovery.incidentID) {
			return false
		}
		if _, exists := reapSet[recovery.incidentID]; !exists {
			reapIDs = append(reapIDs, recovery.incidentID)
			reapSet[recovery.incidentID] = struct{}{}
		}
	}
	containmentOnlyIDs := make([]uint64, 0)
	containmentOnlySet := make(map[uint64]struct{})
	handlesByIncident := make(map[uint64]struct{})
	for _, item := range containments {
		if item.closer == nil {
			return false
		}
		if _, ok := item.closer.(interface {
			CloseContext(context.Context) error
		}); !ok {
			return false
		}
		if _, ok := reapSet[item.incidentID]; ok {
			handlesByIncident[item.incidentID] = struct{}{}
			continue
		}
		if _, exists := containmentOnlySet[item.incidentID]; !exists {
			if !processCleanupIncidentCanRecoverContainment(item.incidentID) {
				return false
			}
			containmentOnlyIDs = append(containmentOnlyIDs, item.incidentID)
			containmentOnlySet[item.incidentID] = struct{}{}
		}
		handlesByIncident[item.incidentID] = struct{}{}
	}
	for _, id := range reapIDs {
		if _, found := handlesByIncident[id]; !found && !processCleanupIncidentContainmentClosed(id) {
			return false
		}
	}
	for _, id := range containmentOnlyIDs {
		if _, found := handlesByIncident[id]; !found {
			return false
		}
	}
	if !claimWorkerContainmentRecovery(containments) {
		return false
	}
	if !markProcessCleanupIncidentsRecoveringMixed(reapIDs, containmentOnlyIDs) {
		releaseWorkerContainmentRecovery(containments)
		return false
	}
	// Publish all still-open handles before the recovery goroutine starts.
	retainWorkerContainmentQuarantine(containments)
	interval := p.containmentRecoveryInterval
	if interval <= 0 {
		interval = time.Second
	}
	pin := p.generationPin
	allIncidentIDs := append(append([]uint64(nil), reapIDs...), containmentOnlyIDs...)
	go func() {
		for _, recovery := range recoveries {
			<-recovery.done
		}
		// A completed Wait is not itself proof that the process exited.
		for _, id := range reapIDs {
			if !processCleanupIncidentReapProven(id) {
				retainWorkerContainmentQuarantine(containments)
				retainWorkerGenerationPinForIncidents(pin, allIncidentIDs)
				return
			}
		}
		pending := append([]retainedWorkerContainment(nil), containments...)
		delay := interval
		for len(pending) > 0 {
			timer := time.NewTimer(delay)
			<-timer.C
			round := pending
			pending, _ = closeWorkerContainmentRecoveryBatchOwned(context.Background(), round)
			releaseWorkerContainmentRecovery(workerContainmentBatchSucceeded(round, pending))
			if len(pending) > 0 {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		}
		for _, id := range allIncidentIDs {
			if !processCleanupIncidentIsResolved(id) {
				retainWorkerGenerationPinForIncidents(pin, allIncidentIDs)
				return
			}
		}
		if pin != nil {
			_ = closeWorkerGenerationPinOnce(pin, allIncidentIDs)
		}
	}()
	return true
}

// startRetainedContainmentRecovery transfers ownership of eligible native
// containment handles and the pool generation pin to a process-lifetime retry
// goroutine. It is intentionally limited to incidents whose process reaping,
// generation-pin descriptor closure, and artifact cleanup are already proven.
// A failed retry therefore cannot broaden the authority to release the pin.
func (p *workerPool) startRetainedContainmentRecovery(retained []retainedWorkerContainment) bool {
	if len(retained) == 0 {
		return false
	}
	var ok bool
	retained, ok = normalizeWorkerContainments(retained)
	if !ok {
		return false
	}
	incidentIDs := make([]uint64, 0, len(retained))
	idSet := make(map[uint64]struct{}, len(retained))
	for _, item := range retained {
		if item.closer == nil || !processCleanupIncidentCanRecoverContainment(item.incidentID) {
			return false
		}
		if _, ok := item.closer.(interface {
			CloseContext(context.Context) error
		}); !ok {
			return false
		}
		if _, exists := idSet[item.incidentID]; !exists {
			incidentIDs = append(incidentIDs, item.incidentID)
			idSet[item.incidentID] = struct{}{}
		}
	}
	if !claimWorkerContainmentRecovery(retained) {
		return false
	}
	if !markProcessCleanupIncidentsRecovering(incidentIDs) {
		releaseWorkerContainmentRecovery(retained)
		return false
	}
	// The recovery goroutine becomes the resource owner at this point. Keep
	// every still-open native handle visible until its individual Close wins.
	retainWorkerContainmentQuarantine(retained)
	interval := p.containmentRecoveryInterval
	if interval <= 0 {
		interval = time.Second
	}
	pin := p.generationPin
	go func() {
		pending := append([]retainedWorkerContainment(nil), retained...)
		delay := interval
		for len(pending) > 0 {
			timer := time.NewTimer(delay)
			<-timer.C
			round := pending
			pending, _ = closeWorkerContainmentRecoveryBatchOwned(context.Background(), round)
			releaseWorkerContainmentRecovery(workerContainmentBatchSucceeded(round, pending))
			if len(pending) > 0 {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		}
		for _, id := range incidentIDs {
			if !processCleanupIncidentIsResolved(id) {
				// All native handles closed, but another independent proof
				// remains missing. The generation pin stays quarantined.
				retainWorkerGenerationPinForIncidents(pin, incidentIDs)
				return
			}
		}
		if pin != nil {
			_ = closeWorkerGenerationPinOnce(pin, incidentIDs)
		}
	}()
	return true
}

// Execute leases an available worker, sends the request, and returns the worker
// to the pool. If no worker is available and the pool is not at capacity, a new
// worker is started.
func (p *workerPool) Execute(ctx context.Context, req *capabilityrt.Request) (*capabilityrt.Response, error) {
	if req == nil {
		req = &capabilityrt.Request{}
	}

	// Bound the execution so a wedged capability runtime cannot hold a worker
	// indefinitely. A caller-supplied deadline always wins; this only applies
	// when the caller supplied none.
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultExecutionTimeout())
		defer cancel()
	}

	worker, err := p.leaseWorker(ctx)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: %w", p.type_, err)
	}

	resp, err := worker.execute(ctx, req)
	if ctx.Err() != nil || isAbortedCall(err) {
		// The invocation was aborted rather than answered. Cancelling the gRPC
		// call only tears down the client side; the capability inside the process
		// may well still be running, so this worker is busy with work nobody is
		// waiting for. Handing it to the next request would run two capabilities
		// on one worker and report whichever finished first as the other's
		// result, so the worker is terminated and the pool starts a replacement.
		p.discardWorker(worker)
		return resp, err
	}
	p.returnWorker(worker)
	return resp, err
}

// isAbortedCall reports whether an invocation failed because the call was
// cancelled or ran out of time, rather than because the capability answered.
//
// The caller's context is not a sufficient signal by itself. gRPC tears the
// stream down and returns its status as soon as its own deadline timer fires,
// which can happen a moment before ctx.Err() becomes observable on this
// goroutine, so a worker whose call was aborted can look like one whose call
// merely failed. Reusing that worker is the failure this whole path exists to
// prevent, so the transport's own report of a cancellation is trusted as well.
//
// A capability that returns DeadlineExceeded as its own answer is
// indistinguishable from an aborted call at this layer. Discarding its worker
// costs a replacement and errs in the safe direction: a busy worker is never
// handed to the next request.
func isAbortedCall(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch status.Code(err) {
	case codes.Canceled, codes.DeadlineExceeded:
		return true
	default:
		return false
	}
}

// Health reports whether the pool has at least one healthy worker available.
func (p *workerPool) Health(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return fmt.Errorf("capability runtime %s: pool is closed", p.type_)
	}

	if len(p.workers) == 0 {
		// No workers yet; this is acceptable if no requests have arrived.
		return nil
	}

	for _, w := range p.workers {
		if w.healthy.Load() {
			return nil
		}
	}

	return fmt.Errorf("capability runtime %s: no healthy workers", p.type_)
}

// workerCount reports the number of live workers. It exists so tests can assert
// on pool behaviour without racing the pool's own lock.
func (p *workerPool) workerCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.workers)
}

// reserveSlot reports whether a new worker may be started, and if so claims one
// of the pool's capacity slots on the caller's behalf.
//
// The claim is made under the lock and released later by releaseSlot, so
// concurrent leasers cannot collectively exceed maxWorkers. Without the
// reservation, two goroutines could both observe len(workers) < maxWorkers and
// both start a process, silently oversubscribing the pool.
//
// The invariant every mutation below maintains is
// len(workers)+reserved <= maxWorkers: `workers` counts processes that exist and
// `reserved` counts slots claimed by workers that are still starting. A worker
// moves from the second count to the first exactly once, inside startWorker, so
// nothing else may touch either count for it.
func (p *workerPool) reserveSlot() bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return false
	}
	if len(p.workers)+p.reserved >= p.maxWorkers {
		return false
	}
	p.reserved++
	p.starts.Add(1)
	return true
}

// releaseSlot returns a slot claimed by reserveSlot.
func (p *workerPool) releaseSlot() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reserved > 0 {
		p.reserved--
		p.starts.Done()
	}
}

// recordTeardownFailure permanently closes admission after process cleanup
// becomes uncertain. Shutdown will retain the generation pin rather than
// allowing collection while an uncontained process may still be executing.
func (p *workerPool) retainWorkerContainment(containment io.Closer) {
	p.retainWorkerContainmentIncident(containment, 0)
}

func (p *workerPool) retainWorkerContainmentForError(containment io.Closer, err error) {
	var recoverable *recoverableContainmentError
	if errors.As(err, &recoverable) {
		p.retainWorkerContainmentIncident(containment, recoverable.incidentID)
		return
	}
	var incidentErr *processCleanupIncidentError
	if errors.As(err, &incidentErr) {
		if incidentErr.containmentPending {
			p.retainWorkerContainmentIncident(containment, incidentErr.incidentID)
		}
		return
	}
	p.retainWorkerContainment(containment)
}

func (p *workerPool) retainLateReapRecovery(incidentID uint64, done <-chan struct{}) {
	if incidentID == 0 || done == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, retained := range p.lateReapRecoveries {
		if retained.incidentID == incidentID {
			return
		}
	}
	p.lateReapRecoveries = append(p.lateReapRecoveries, lateReapRecovery{
		incidentID: incidentID, done: done,
	})
}

func (p *workerPool) retainWorkerContainmentIncident(containment io.Closer, incidentID uint64) {
	if containment == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, retained := range p.retainedContainments {
		if retained.incidentID == incidentID && sameWorkerCloser(retained.closer, containment) {
			return
		}
	}
	p.retainedContainments = append(p.retainedContainments, retainedWorkerContainment{
		closer: containment, incidentID: incidentID,
	})
}

// recordRecoverableContainmentFailure closes admission and schedules pool
// retirement without poisoning the pool's permanent teardown error. It is
// used only when startup rollback has independently confirmed primary-process
// reaping, transferred-pin closure, and startup-artifact cleanup. The retained
// authoritative containment handle remains owned by the pool and shutdown
// must successfully close it before the generation pin can be released.
func (p *workerPool) recordRecoverableContainmentFailure(err error) {
	p.recordRecoverableCleanupFailure(err)
}

// recordRecoverableCleanupFailure closes admission and schedules retirement
// for a cleanup transaction whose remaining proof can still arrive from an
// already-owned asynchronous OS operation (late Wait or native containment).
func (p *workerPool) recordRecoverableCleanupFailure(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	p.markClosedLocked()
	p.mu.Unlock()
	p.cancelStarts()
	// Start may otherwise observe a closed pool and wait forever on its
	// retirement barrier: make the recovery transaction self-starting. The
	// shutdown goroutine joins the in-flight startup reservation before it
	// retries the retained handle.
	p.beginShutdown(context.Background())
}

func (p *workerPool) recordTeardownFailure(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	p.teardownErr = errors.Join(p.teardownErr, err)
	p.markClosedLocked()
	p.mu.Unlock()
	// Close admission and stop pending starts, but do not cancel the
	// process-lifetime context here. Other already-published workers still need
	// their graceful Shutdown RPC and bounded reaping path. Pool shutdown owns
	// the eventual process-context cancellation after it has attempted each
	// worker's teardown.
	p.cancelStarts()
}

// closeStartingWorker is used before a worker has been published in p.workers.
// Its cleanup error must be promoted to pool state because shutdown's worker
// snapshot cannot otherwise observe a process that failed during startup.
func (p *workerPool) closeStartingWorker(w *worker, cause error) error {
	if w == nil {
		return cause
	}
	// Startup rollback may run before the worker is published and before its
	// metadata has been copied from the pool. Attribute cleanup incidents to
	// the owning immutable runtime generation even on these early failure paths.
	if w.type_ == "" {
		w.type_ = p.type_
	}
	if w.version == "" {
		w.version = p.version
	}
	if w.digest == "" {
		w.digest = p.digest
	}
	if closeErr := w.close(context.Background()); closeErr != nil {
		p.retainWorkerContainmentForError(w.containment, closeErr)
		var recoverable *recoverableContainmentError
		if errors.As(closeErr, &recoverable) {
			p.recordRecoverableContainmentFailure(closeErr)
		} else {
			p.recordTeardownFailure(fmt.Errorf("teardown capability runtime %s worker after startup failure: %w", p.type_, closeErr))
		}
		return errors.Join(cause, fmt.Errorf("worker teardown failed: %w", closeErr))
	}
	return cause
}

// discardWorker terminates a worker and removes it from the pool.
//
// It deliberately leaves the reserved-slot count alone. A reservation belongs to
// a worker that is still starting; a live worker already converted its own
// reservation into itself when startWorker added it to the pool. Freeing a slot
// here while another goroutine holds a live reservation lets that reservation's
// owner and a further leaser both start a worker, and the pool ends up with more
// processes than maxWorkers.
func (p *workerPool) discardWorker(w *worker) {
	if w == nil {
		return
	}
	closeErr := w.close(context.Background())
	if closeErr != nil {
		p.retainWorkerContainmentForError(w.containment, closeErr)
		var recoverable *recoverableContainmentError
		if errors.As(closeErr, &recoverable) {
			p.recordRecoverableContainmentFailure(closeErr)
		} else {
			p.recordTeardownFailure(fmt.Errorf("discard capability runtime %s worker: %w", p.type_, closeErr))
		}
	}
	p.mu.Lock()
	p.removeWorkerLocked(w)
	p.mu.Unlock()
}

// removeWorkerLocked drops a worker from the pool's set. The caller holds mu.
func (p *workerPool) removeWorkerLocked(w *worker) {
	for i, pw := range p.workers {
		if pw == w {
			p.workers = append(p.workers[:i], p.workers[i+1:]...)
			return
		}
	}
}

// leaseWorker returns a healthy worker, starting a new one when the pool is
// under capacity, or waiting for one to be returned when it is at capacity.
//
// Every wait is bounded by ctx, which Execute has already given a deadline, so
// a capability runtime that never answers cannot block its peers indefinitely.
func (p *workerPool) leaseWorker(ctx context.Context) (*worker, error) {
	// Prefer an idle worker, but drain the channel fully so a crashed worker
	// at the head does not mask healthy workers behind it. Check closed and
	// receive under one lock so shutdown cannot close admission between them.
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, fmt.Errorf("capability runtime %s: pool is closed", p.type_)
		}
		select {
		case w := <-p.available:
			p.mu.Unlock()
			if w.healthy.Load() {
				return w, nil
			}
			p.discardWorker(w)
		default:
			p.mu.Unlock()
			goto drainDone
		}
	}

drainDone:
	if p.reserveSlot() {
		w, err := p.startWorker(ctx)
		if err != nil {
			p.releaseSlot()
			return nil, err
		}
		// startWorker publishes the worker before returning. Shutdown may
		// snapshot and begin closing it in the interval before this caller gets
		// the result. Recheck admission so an already-closing worker is never
		// leased to a request after pool shutdown has begun.
		if err := p.admitStartedWorker(w); err != nil {
			return nil, err
		}
		return w, nil
	}

	select {
	case w := <-p.available:
		// The worker may have been returned just before shutdown closed the
		// pool. Recheck after receiving it; the worker is admitted only if
		// the pool is still open under the same lifecycle mutex.
		p.mu.Lock()
		closed := p.closed
		p.mu.Unlock()
		if closed {
			p.discardWorker(w)
			return nil, fmt.Errorf("capability runtime %s: pool is closed", p.type_)
		}
		if w.healthy.Load() {
			return w, nil
		}
		p.discardWorker(w)
		return p.leaseWorker(ctx)
	case <-p.closedCh:
		return nil, fmt.Errorf("capability runtime %s: pool is closed", p.type_)
	case <-ctx.Done():
		return nil, fmt.Errorf("pool at capacity (%d workers) and no worker became available: %w", p.maxWorkers, ctx.Err())
	}
}

// returnWorker returns a worker to the available pool. A worker that has become
// unhealthy, or a pool that has closed while the request was in flight, is
// terminated instead of being handed to the next request.
func (p *workerPool) returnWorker(w *worker) {
	if w == nil {
		return
	}

	p.mu.Lock()
	if p.closed || !w.healthy.Load() {
		p.mu.Unlock()
		p.discardWorker(w)
		return
	}

	select {
	case p.available <- w:
		p.mu.Unlock()
	default:
		// The channel is sized to the pool capacity, so reaching the default
		// branch means the pool shrank under us. The worker is surplus.
		p.mu.Unlock()
		p.discardWorker(w)
	}
}

// cleanupUnstartedWorker releases resources acquired before cmd.Start succeeds.
// Every error path before process creation uses this helper so descriptor and
// temporary-directory cleanup failures are visible to pool shutdown.
func (p *workerPool) cleanupUnstartedWorker(socketDir string, stopProcess context.CancelFunc, transferredPin *os.File) error {
	var cleanupErr error
	if transferredPin != nil {
		if err := transferredPin.Close(); err != nil {
			retainWorkerGenerationPin(transferredPin)
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("close unstarted worker generation-pin descriptor: %w", err))
		}
	}
	if stopProcess != nil {
		stopProcess()
	}
	if err := os.RemoveAll(socketDir); err != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("remove unstarted worker socket directory: %w", err))
	}
	if cleanupErr != nil {
		p.recordTeardownFailure(fmt.Errorf("roll back unstarted capability runtime worker: %w", cleanupErr))
	}
	return cleanupErr
}

// rollbackStartedWorker reclaims every resource acquired after cmd.Start. The
// process is killed before containment is closed, then waited exactly once.
// ExitError is expected after an intentional kill; inability to reap the
// process, close containment, or remove the socket directory is not.
func (p *workerPool) rollbackStartedWorker(cmd *exec.Cmd, stopProcess context.CancelFunc, transferredPin *os.File, containment io.Closer, socketDir string) error {
	var cleanupErr error
	var containmentErr error
	transferredPinClosed := transferredPin == nil
	if transferredPin != nil {
		if err := transferredPin.Close(); err != nil {
			retainWorkerGenerationPin(transferredPin)
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("close worker generation-pin descriptor: %w", err))
		} else {
			transferredPinClosed = true
		}
	}
	if stopProcess != nil {
		stopProcess()
	}
	var terminationErr error
	processReaped := false
	descendantsConfirmed := false
	pid := 0
	if cmd != nil && cmd.Process != nil {
		pid = cmd.Process.Pid
		if err := killProcessTree(cmd.Process); err != nil && !errors.Is(err, os.ErrProcessDone) {
			terminationErr = fmt.Errorf("terminate failed worker process: %w", err)
		}
	}
	containmentAttempts := 0
	if containment != nil {
		var err error
		containmentAttempts, err = closeWorkerContainmentWithRetryCount(context.Background(), containment)
		if err != nil {
			containmentErr = fmt.Errorf("close failed worker containment: %w", err)
		}
	}
	lateReapIncidentReady := make(chan struct{})
	lateReapCompleted := make(chan struct{})
	var lateReapIncidentID uint64
	if cmd != nil && cmd.Process != nil {
		reapErr := reapStartedWorkerWithLateObserver(
			func() (*os.ProcessState, error) {
				err := cmd.Wait()
				return cmd.ProcessState, err
			},
			func() error { return killProcessTree(cmd.Process) },
			defaultShutdownTimeout,
			cmd.Process.Pid, p.type_, p.version, p.digest,
			func(result workerWaitResult) {
				defer close(lateReapCompleted)
				// The late Wait observer may run immediately. Wait until the
				// rollback transaction has published its incident ID before
				// reconciling its proof state.
				<-lateReapIncidentReady
				if lateReapIncidentID == 0 {
					return
				}
				if result.state == nil {
					waitErr := result.err
					if waitErr == nil {
						waitErr = errors.New("late worker wait completed without an exit status")
					}
					updateProcessCleanupIncidentReapResult(lateReapIncidentID, false, false, waitErr)
					return
				}
				lateDescendantsConfirmed := false
				if containmentErr == nil {
					if _, authoritative := containment.(interface {
						CloseContext(context.Context) error
					}); authoritative {
						lateDescendantsConfirmed = true
					} else if err := waitWorkerDescendantsContext(context.Background(), cmd.Process, defaultShutdownTimeout); err == nil {
						lateDescendantsConfirmed = true
					}
				}
				updateProcessCleanupIncidentReapResult(lateReapIncidentID, true, lateDescendantsConfirmed, result.err)
			},
		)
		processReaped = cmd.ProcessState != nil
		if processReaped {
			if _, authoritative := containment.(interface {
				CloseContext(context.Context) error
			}); authoritative {
				// The native container close above is authoritative only when
				// it succeeded; a failed close leaves descendants unresolved.
				descendantsConfirmed = containmentErr == nil
			} else if err := waitWorkerDescendantsContext(context.Background(), cmd.Process, defaultShutdownTimeout); err != nil {
				cleanupErr = errors.Join(cleanupErr, fmt.Errorf("confirm failed worker descendants exited: %w", err))
			} else {
				descendantsConfirmed = true
			}
		}
		// Signal errors are recoverable only after both the primary process
		// has been reaped and descendant containment has independently
		// confirmed an empty process tree. A leader's exit alone is not enough.
		if !processReaped || !descendantsConfirmed {
			cleanupErr = errors.Join(cleanupErr, terminationErr, reapErr)
		}
	}
	socketDirectoryRemoved := true
	if err := os.RemoveAll(socketDir); err != nil {
		socketDirectoryRemoved = false
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("remove failed worker socket directory: %w", err))
	}

	var incidentID uint64
	if containmentErr != nil || cleanupErr != nil {
		incidentState := ProcessCleanupIncidentFailed
		if containmentErr != nil && cleanupErr == nil && processReaped {
			incidentState = ProcessCleanupIncidentAwaitingContainment
		} else if !processReaped && transferredPinClosed && socketDirectoryRemoved && containmentErr == nil {
			incidentState = ProcessCleanupIncidentAwaitingReap
		}
		incidentID = recordProcessCleanupIncident(ProcessCleanupIncident{
			PID: pid, RuntimeType: p.type_, Version: p.version, Digest: p.digest,
			ProcessReaped: processReaped, DescendantsConfirmed: descendantsConfirmed,
			GenerationPinDescriptorClosed: transferredPinClosed && processReaped,
			SocketDirectoryRemoved:        socketDirectoryRemoved,
			ContainmentClosed:             containmentErr == nil,
			ContainmentAttempts:           containmentAttempts,
			ReapError:                     errors.Join(terminationErr, errors.Join(cleanupErr, containmentErr)).Error(),
			State:                         incidentState, Error: errors.Join(cleanupErr, containmentErr).Error(),
		})
		lateReapIncidentID = incidentID
		if containmentErr != nil {
			p.retainWorkerContainmentIncident(containment, incidentID)
		}
	}
	close(lateReapIncidentReady)

	if incidentID != 0 && !processReaped && transferredPinClosed &&
		socketDirectoryRemoved && containmentErr == nil {
		p.retainLateReapRecovery(incidentID, lateReapCompleted)
		p.recordRecoverableCleanupFailure(cleanupErr)
		return cleanupErr
	}

	if containmentErr != nil && cleanupErr == nil && processReaped {
		// The primary process is positively reaped and every non-containment
		// startup resource is reclaimed. This is recoverable: retain the
		// authoritative handle and let pool shutdown retry it. Do not retain
		// the first close error as a permanent tombstone if that retry proves
		// the cgroup/Job Object empty.
		updateProcessCleanupIncidentState(incidentID, ProcessCleanupIncidentAwaitingContainment, containmentErr.Error())
		p.recordRecoverableContainmentFailure(containmentErr)
		return containmentErr
	}
	cleanupErr = errors.Join(cleanupErr, containmentErr)
	if cleanupErr != nil {
		p.recordTeardownFailure(fmt.Errorf("roll back started capability runtime worker: %w", cleanupErr))
	}
	return cleanupErr
}

// reapStartedWorker bounds rollback reaping just like normal worker shutdown.
// A process stuck in an uninterruptible kernel state must not keep the
// provider's startup reservation and Close operation blocked indefinitely.
// The wait goroutine owns the sole Wait call after this function times out;
// teardown failure keeps the generation pin quarantined while it finishes.
func reapStartedWorker(
	wait func() (*os.ProcessState, error),
	terminate func() error,
	timeout time.Duration,
	pid int,
	runtimeType, version, digest string,
) error {
	return reapStartedWorkerWithLateObserver(wait, terminate, timeout, pid, runtimeType, version, digest, nil)
}

func reapStartedWorkerWithLateObserver(
	wait func() (*os.ProcessState, error),
	terminate func() error,
	timeout time.Duration,
	pid int,
	runtimeType, version, digest string,
	observer func(workerWaitResult),
) error {
	if wait == nil {
		return errors.New("process provider: worker wait operation is required")
	}
	done := make(chan workerWaitResult, 1)
	go func() {
		state, err := wait()
		done <- workerWaitResult{state: state, err: err}
	}()
	result, waitErr := awaitWorkerExit(context.Background(), done, timeout, terminate)
	// A non-nil ProcessState is the authoritative proof that cmd.Wait reaped
	// the primary process. A termination callback can race with natural exit
	// and report an error even though the process is already gone; that signal
	// error must not turn a confirmed reap into a permanent pool quarantine.
	if result.state != nil {
		if waitErr != nil {
			return fmt.Errorf("termination request failed after worker exit: %w", waitErr)
		}
		return nil
	}
	if waitErr != nil {
		trackLateWorkerReapWithObserver(pid, runtimeType, version, digest, waitErr, done, observer)
		return fmt.Errorf("reap failed worker process: %w", waitErr)
	}
	missingStatusErr := errors.New("reap failed worker process: wait completed without an exit status")
	if result.err != nil {
		missingStatusErr = errors.Join(missingStatusErr, fmt.Errorf("wait for failed worker process: %w", result.err))
	}
	if observer != nil {
		// A completed Wait without ProcessState is terminal evidence, not a
		// pending wait. Still deliver it through the same observer so the
		// incident is failed and the recovery owner cannot wait forever.
		completed := make(chan workerWaitResult, 1)
		completed <- result
		trackLateWorkerReapWithObserver(pid, runtimeType, version, digest, missingStatusErr, completed, observer)
	}
	return missingStatusErr
}

// startWorker launches a new worker process and connects to it via gRPC.
//
// The caller must already hold a capacity slot reserved via reserveSlot.
//
// The process is started from a pool-lifetime context rather than the request
// context. The worker outlives the request that caused it to start, so binding
// it to that request would let an unrelated caller's cancellation kill a worker
// that other requests depend on.
func (p *workerPool) startWorker(ctx context.Context) (*worker, error) {
	socketDir, err := os.MkdirTemp("", "neuron-capability-runtime-*")
	if err != nil {
		return nil, fmt.Errorf("create socket directory: %w", err)
	}

	socketPath := filepath.Join(socketDir, "capability-runtime.sock")

	// The process belongs to the pool, not to the request that happened to
	// trigger its creation. The request still bounds readiness and handshake;
	// pool shutdown cancels both the process context and that startup context.
	startCtx, cancelStart := context.WithTimeout(ctx, defaultStartTimeout)
	stopStartOnPoolClose := context.AfterFunc(p.startCtx, cancelStart)
	defer func() {
		stopStartOnPoolClose()
		cancelStart()
	}()

	// On success ownership of stopProcess transfers to the worker, which
	// invokes it from close. It must not be deferred here, or the worker would
	// be killed the moment startWorker returned.
	processCtx, stopProcess := context.WithCancel(p.lifetimeCtx)

	cmd := exec.CommandContext(processCtx, p.entrypoint)
	configureProcessCommand(cmd)
	if err := prepareWorkerCommand(cmd); err != nil {
		cleanupErr := p.cleanupUnstartedWorker(socketDir, stopProcess, nil)
		return nil, errors.Join(fmt.Errorf("prepare capability runtime process: %w", err), cleanupErr)
	}
	cmd.Env = append(p.workerEnv(),
		capabilityrt.EnvProtocol+"="+p.protocol,
		capabilityrt.EnvType+"="+p.type_,
		capabilityrt.EnvVersion+"="+p.version,
		capabilityrt.EnvDigest+"="+p.digest,
		capabilityrt.EnvSocket+"="+socketPath,
	)
	if p.rootDir != "" {
		cmd.Dir = p.rootDir
	}

	// The capability runtime process signals readiness by writing this file when its
	// gRPC server is accepting connections.
	readyFile := filepath.Join(socketDir, "ready")
	cmd.Env = append(cmd.Env, capabilityrt.EnvReady+"="+readyFile)
	if p.generationPin != nil {
		cmd.Env = append(cmd.Env,
			capabilityrt.EnvGenerationPinType+"="+p.type_,
			capabilityrt.EnvGenerationPinVersion+"="+p.version,
			capabilityrt.EnvGenerationPinDigest+"="+p.digest,
		)
		if p.generationStoreRoot != "" {
			cmd.Env = append(cmd.Env, capabilityrt.EnvGenerationPinStoreRoot+"="+p.generationStoreRoot)
		}
	}

	var transferredPin *os.File
	if p.transferGenerationPin != nil && workerPinTransferSupported() {
		transferredPin, err = p.transferGenerationPin(startCtx)
		if err != nil {
			cleanupErr := p.cleanupUnstartedWorker(socketDir, stopProcess, nil)
			return nil, errors.Join(fmt.Errorf("fork worker generation pin: %w", err), cleanupErr)
		}
		if err := attachWorkerGenerationPin(cmd, transferredPin); err != nil {
			cleanupErr := p.cleanupUnstartedWorker(socketDir, stopProcess, transferredPin)
			return nil, errors.Join(fmt.Errorf("attach worker generation pin: %w", err), cleanupErr)
		}
		if p.generationPinPath == "" {
			cleanupErr := p.cleanupUnstartedWorker(socketDir, stopProcess, transferredPin)
			return nil, errors.Join(errors.New("process provider: transferable generation pin has no lock-file path"), cleanupErr)
		}
		cmd.Env = append(cmd.Env,
			capabilityrt.EnvGenerationPinFD+"=3",
			capabilityrt.EnvGenerationPinPath+"="+p.generationPinPath,
		)
	}

	if err := startCtx.Err(); err != nil {
		cleanupErr := p.cleanupUnstartedWorker(socketDir, stopProcess, transferredPin)
		return nil, errors.Join(fmt.Errorf("start capability runtime process: %w", err), cleanupErr)
	}
	// PTRACE_TRACEME associates the child with the OS thread that starts it.
	// Keep that thread locked through the parent's wait/ptrace-detach sequence:
	// Go goroutines may otherwise migrate between Start, Wait4 and PtraceDetach,
	// causing ESRCH and leaving the child permanently stopped at exec.
	traceThreadLocked := workerCommandNeedsThreadLock(cmd)
	if traceThreadLocked {
		runtime.LockOSThread()
	}
	if err := cmd.Start(); err != nil {
		if traceThreadLocked {
			runtime.UnlockOSThread()
			traceThreadLocked = false
		}
		if fallbackWorkerCommandStart(cmd, err) {
			p.logger.Warn("delegated Linux cgroup launch unavailable; falling back to process-group containment", "error", err)
			err = cmd.Start()
		}
		if err != nil {
			cleanupErr := p.cleanupUnstartedWorker(socketDir, stopProcess, transferredPin)
			return nil, errors.Join(fmt.Errorf("start capability runtime process: %w", err), cleanupErr)
		}
	}
	containment, err := containWorkerProcessContext(cmd, startCtx)
	if traceThreadLocked {
		runtime.UnlockOSThread()
	}
	if err != nil {
		cleanupErr := p.rollbackStartedWorker(cmd, stopProcess, transferredPin, containment, socketDir)
		return nil, errors.Join(fmt.Errorf("establish capability runtime process containment: %w", err), cleanupErr)
	}
	// The child now owns its inherited descriptor. Close the parent copy so
	// the worker process is the independent pin holder after launch.
	if transferredPin != nil {
		if err := transferredPin.Close(); err != nil {
			retainWorkerGenerationPin(transferredPin)
			cleanupErr := p.rollbackStartedWorker(cmd, stopProcess, nil, containment, socketDir)
			return nil, errors.Join(fmt.Errorf("close parent worker pin descriptor: %w", err), cleanupErr)
		}
	}

	w := &worker{
		process: cmd.Process,
		wait: func() (*os.ProcessState, error) {
			err := cmd.Wait()
			return cmd.ProcessState, err
		},
		cancelProc:             stopProcess,
		terminateProc:          cmd.Cancel,
		containment:            containment,
		socketPath:             socketPath,
		socketDir:              socketDir,
		readyFile:              readyFile,
		type_:                  p.type_,
		version:                p.version,
		digest:                 p.digest,
		logger:                 p.logger.With("pid", cmd.Process.Pid),
		retainLateReapRecovery: p.retainLateReapRecovery,
	}

	if err := w.waitForReady(startCtx); err != nil {
		return nil, p.closeStartingWorker(w, fmt.Errorf("wait for capability runtime ready: %w", err))
	}

	if err := w.connect(startCtx); err != nil {
		return nil, p.closeStartingWorker(w, fmt.Errorf("connect to capability runtime: %w", err))
	}

	if err := w.initialize(startCtx, p.protocol); err != nil {
		return nil, p.closeStartingWorker(w, fmt.Errorf("initialize capability runtime: %w", err))
	}
	// Publish under the pool lifecycle lock only if startup still owns a
	// live request context. Initialize may finish concurrently with caller
	// cancellation; publishing in that case makes Execute lease and immediately
	// discard a process that no request is waiting for.
	if err := p.publishStartedWorker(startCtx, w); err != nil {
		return nil, p.closeStartingWorker(w, err)
	}

	p.logger.Info("started capability runtime worker",
		"pid", cmd.Process.Pid,
		"socket", socketPath,
	)

	return w, nil
}

// publishStartedWorker converts a reserved startup slot into a published
// worker while holding the same lock used to close pool admission. Checking the
// startup context under that lock prevents a launch cancelled before publication
// from entering the shared pool.
func (p *workerPool) publishStartedWorker(ctx context.Context, w *worker) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("capability runtime startup cancelled before publication: %w", err)
	}
	if p.closed {
		return fmt.Errorf("capability runtime %s: pool closed while starting worker", p.type_)
	}
	p.workers = append(p.workers, w)
	if p.reserved > 0 {
		p.reserved--
		p.starts.Done()
	}
	return nil
}

// admitStartedWorker closes the publication-to-lease race. A worker is
// inserted into the pool before startWorker returns so shutdown can always
// discover it; shutdown may therefore begin between publication and delivery
// to the initiating request. Never lease a worker once admission has closed.
func (p *workerPool) admitStartedWorker(w *worker) error {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return fmt.Errorf("capability runtime %s: pool closed while leasing newly started worker", p.type_)
	}
	if w == nil || !w.healthy.Load() {
		if w != nil {
			p.discardWorker(w)
		}
		return fmt.Errorf("capability runtime %s: newly started worker became unhealthy before lease", p.type_)
	}
	return nil
}

// workerEnv builds the environment for a capability runtime child process.
//
// External capability runtimes are untrusted code, so the child receives an
// explicit allowlist rather than a copy of the daemon's environment. Inheriting
// os.Environ() wholesale would hand every installed artifact whatever the
// daemon happens to hold: data-directory paths, socket locations, and any
// credentials present in CI or the operator's shell.
//
// The allowlist is intentionally small. A capability runtime that needs
// additional environment must declare it in its runtime.json manifest, and
// that declaration is an explicit, reviewable act rather than ambient
// inheritance.
func (p *workerPool) workerEnv() []string {
	return allowlistedEnvironment()
}

// worker represents a single capability runtime process.
type worker struct {
	process                *os.Process
	wait                   func() (*os.ProcessState, error)
	cancelProc             context.CancelFunc
	terminateProc          func() error
	containment            io.Closer
	socketPath             string
	socketDir              string
	readyFile              string
	type_                  string
	version                string
	digest                 string
	conn                   *grpc.ClientConn
	client                 v1.CapabilityRuntimeServiceClient
	features               []string // features negotiated during Initialize; immutable after start
	healthy                atomic.Bool
	closeMu                sync.Mutex
	closeDone              chan struct{}
	closeErr               error
	logger                 *slog.Logger
	retainLateReapRecovery func(uint64, <-chan struct{})
}

// waitForReady blocks until the capability runtime signals readiness or the context
// times out. The capability runtime writes a file to readyFile when its gRPC server
// is accepting connections.
func (w *worker) waitForReady(ctx context.Context) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, err := os.Stat(w.readyFile); err == nil {
				return nil
			}
		}
	}
}

// connect establishes a gRPC connection to the capability runtime process.
func (w *worker) connect(ctx context.Context) error {
	conn, err := grpc.NewClient(
		"unix://"+w.socketPath,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return fmt.Errorf("dial capability runtime: %w", err)
	}
	w.conn = conn
	w.client = v1.NewCapabilityRuntimeServiceClient(conn)
	return nil
}

// initialize performs the gRPC Initialize handshake.
func (w *worker) initialize(ctx context.Context, protocol string) error {
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	resp, err := w.client.Initialize(initCtx, &v1.InitializeRequest{
		ProtocolVersion: protocol,
		Metadata: map[string]string{
			"capability_runtime_type":    w.type_,
			"capability_runtime_version": w.version,
			"capability_runtime_digest":  w.digest,
		},
	})
	if err != nil {
		return fmt.Errorf("initialize handshake: %w", err)
	}

	if resp.ProtocolVersion == "" {
		return fmt.Errorf("capability runtime %s: returned empty protocol version", w.type_)
	}

	// Suspend/resume is opt-in. Keep the negotiated feature set on the worker so
	// Execute can reject a suspend from a runtime that never advertised it. A
	// copy is taken because the response is owned by the gRPC client.
	w.features = append([]string(nil), resp.Features...)

	w.logger.Info("initialized capability runtime",
		"protocol", resp.ProtocolVersion,
		"features", resp.Features,
	)

	w.healthy.Store(true)
	return nil
}

// attemptKey and logicalOperationKey are context keys used to pass the
// per-invocation attempt identifier and logical operation identifier from
// the execution engine to the worker process.
var attemptKey = "neuron:attempt_id"
var logicalOperationKey = "neuron:logical_operation_id"

// execute sends an execution request to the capability runtime process via gRPC.
func (w *worker) execute(ctx context.Context, req *capabilityrt.Request) (*capabilityrt.Response, error) {
	if !w.healthy.Load() {
		return nil, fmt.Errorf("worker is unhealthy")
	}

	// Extract attempt_id and logical_operation_id from the execution context
	// so the capability runtime can participate in idempotency logic.
	attemptID, ok := ctx.Value(attemptKey).(string)
	if !ok {
		attemptID = ""
	}
	logicalOpID, ok := ctx.Value(logicalOperationKey).(string)
	if !ok {
		logicalOpID = ""
	}

	execReq := &v1.ExecuteRequest{
		Params:             make(map[string]*v1.Value, len(req.Params)),
		AttemptId:          attemptID,
		LogicalOperationId: logicalOpID,
	}
	for k, v := range req.Params {
		execReq.Params[k] = makeProtoValue(v)
	}
	resume, err := resumeToProto(req.Resume)
	if err != nil {
		return nil, fmt.Errorf("capability runtime %s: %w", w.type_, err)
	}
	execReq.Resume = resume

	resp, err := w.client.Execute(ctx, execReq)
	if err != nil {
		return nil, fmt.Errorf("execute via gRPC: %w", err)
	}

	out := &capabilityrt.Response{
		Result: make(map[string]any, len(resp.Result)),
		Error:  resp.Error,
	}
	for k, v := range resp.Result {
		out.Result[k] = makeGoValue(v)
	}

	if resp.Suspend != nil {
		// Suspend is opt-in and untrusted. A runtime that did not negotiate the
		// feature during Initialize is an old runtime, and a suspend from it is
		// an explicit error rather than an empty success.
		if !v1.HasFeature(w.features, v1.SuspendFeature) {
			return nil, fmt.Errorf("unsupported_suspend_outcome: capability runtime %s returned a suspend outcome without negotiating the %q feature", w.type_, v1.SuspendFeature)
		}
		if err := rejectSuspendWithOutput(resp); err != nil {
			return nil, fmt.Errorf("capability runtime %s: %w", w.type_, err)
		}
		typed, err := mapSuspendOutcome(resp.Suspend)
		if err != nil {
			return nil, fmt.Errorf("capability runtime %s: %w", w.type_, err)
		}
		out.Suspend = suspendToWire(typed)
	}

	return out, nil
}

// close gracefully shuts down the worker process. It is idempotent: a worker
// may be closed from the pool's shutdown path and from the request path that
// discovered it unhealthy, and both must not race to reap the same process.
func (w *worker) close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	w.closeMu.Lock()
	if w.closeDone == nil {
		// Exactly one caller owns process teardown. Running it independently
		// means a later caller with a shorter deadline can stop waiting without
		// starting a second Wait, Shutdown RPC, or containment close.
		w.closeDone = make(chan struct{})
		done := w.closeDone
		go func() {
			err := w.shutdown(ctx)
			w.closeMu.Lock()
			w.closeErr = err
			close(done)
			w.closeMu.Unlock()
		}()
	}
	done := w.closeDone
	w.closeMu.Unlock()

	select {
	case <-done:
		w.closeMu.Lock()
		err := w.closeErr
		w.closeMu.Unlock()
		return err
	case <-ctx.Done():
		// The shared teardown continues under its original context. This
		// caller's deadline governs only how long it waits for that result.
		select {
		case <-done:
			w.closeMu.Lock()
			err := w.closeErr
			w.closeMu.Unlock()
			return err
		default:
			return ctx.Err()
		}
	}
}

// recoverableContainmentError identifies the narrow case where a worker
// process is positively reaped and every non-containment cleanup succeeded,
// but authoritative descendant cleanup needs another attempt. Pool retirement
// retains the handle and decides whether recovery succeeded before releasing
// the generation pin.
type recoverableContainmentError struct {
	err        error
	incidentID uint64
}

func (e *recoverableContainmentError) Error() string { return e.err.Error() }
func (e *recoverableContainmentError) Unwrap() error { return e.err }

type processCleanupIncidentError struct {
	err                error
	incidentID         uint64
	containmentPending bool
	lateReapPending    bool
}

func (e *processCleanupIncidentError) Error() string { return e.err.Error() }
func (e *processCleanupIncidentError) Unwrap() error { return e.err }

func lateReapErrString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type workerWaitResult struct {
	state *os.ProcessState
	err   error
}

// awaitWorkerExit bounds both graceful waiting and the wait after forced
// termination. A process stuck in an uninterruptible kernel state must not
// hang provider shutdown forever; the returned error causes the pool to retain
// its generation pin until process exit can be established.
func awaitWorkerExit(ctx context.Context, done <-chan workerWaitResult, timeout time.Duration, terminate func() error) (workerWaitResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	// Prefer an already completed Wait over a simultaneous cancellation or
	// timeout. This avoids reporting a forced termination when the process
	// exited naturally at the same time the caller's deadline expired.
	select {
	case result := <-done:
		return result, nil
	default:
	}

	select {
	case result := <-done:
		return result, nil
	case <-ctx.Done():
	case <-timer.C:
	}

	// Recheck before terminating: Wait may have completed while the context
	// cancellation and timer became ready.
	select {
	case result := <-done:
		return result, nil
	default:
	}

	if terminate == nil {
		return workerWaitResult{}, errors.New("process provider: worker shutdown timed out and no termination function is available")
	}
	terminateErr := terminate()
	// Use a fresh timer for the post-termination window. The graceful timer
	// may have fired while terminate blocked (for example, while the OS was
	// processing a process-tree kill). Reusing and resetting that timer can
	// leave a stale tick observable on older Go timer implementations and
	// incorrectly report that the worker failed to exit immediately.
	terminationTimer := time.NewTimer(timeout)
	defer terminationTimer.Stop()
	select {
	case result := <-done:
		return result, terminateErr
	case <-terminationTimer.C:
		return workerWaitResult{}, errors.Join(
			fmt.Errorf("process provider: worker did not exit within %s after forced termination", timeout),
			terminateErr,
		)
	}
}

// closeWorkerContainment lets platform containment implementations honor the
// caller's shutdown deadline without widening the common io.Closer contract.
// Legacy containment implementations remain supported.
// closeWorkerContainmentWithRetry retries an authoritative, context-aware
// containment close once when the caller's shutdown budget remains available.
// Linux cgroup and Windows Job Object CloseContext implementations are
// idempotent and retain their handle/state after an incomplete close, so a
// successful retry is positive confirmation that descendant cleanup finished.
// Do not preserve a transient first error after that proof: doing so would
// quarantine an otherwise clean generation forever. Legacy io.Closer
// implementations have no retry contract and are closed exactly once.
func closeWorkerContainmentWithRetry(ctx context.Context, containment io.Closer) error {
	_, err := closeWorkerContainmentWithRetryCount(ctx, containment)
	return err
}

func closeWorkerContainmentWithRetryCount(ctx context.Context, containment io.Closer) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if containment == nil {
		return 0, nil
	}
	if _, retryable := containment.(interface {
		CloseContext(context.Context) error
	}); !retryable {
		return 1, closeWorkerContainment(ctx, containment)
	}
	firstErr := closeWorkerContainment(ctx, containment)
	if firstErr == nil || ctx.Err() != nil {
		return 1, firstErr
	}
	if retryErr := closeWorkerContainment(ctx, containment); retryErr != nil {
		return 2, errors.Join(firstErr, retryErr)
	}
	return 2, nil
}

func closeWorkerContainment(ctx context.Context, containment io.Closer) error {
	if containment == nil {
		return nil
	}
	if closer, ok := containment.(interface {
		CloseContext(context.Context) error
	}); ok {
		return closer.CloseContext(ctx)
	}
	return containment.Close()
}

func (w *worker) shutdown(ctx context.Context) error {
	w.healthy.Store(false)
	var shutdownErr error
	var containmentErr error
	lateReapIncidentReady := make(chan struct{})
	defer close(lateReapIncidentReady)
	lateReapCompleted := make(chan struct{})
	var lateReapIncidentID uint64
	var lateReapErr error
	lateReapPending := false
	processReaped := w.process == nil
	descendantsConfirmed := w.process == nil && w.containment == nil

	if w.client != nil {
		shutdownCtx, cancel := context.WithTimeout(ctx, defaultShutdownTimeout)
		_, err := w.client.Shutdown(shutdownCtx, &v1.ShutdownRequest{
			TimeoutMs: int64(defaultShutdownTimeout.Milliseconds()),
		})
		cancel()
		if err != nil {
			// A failed RPC is not itself proof that the worker survived. The
			// process wait below is authoritative; forced termination follows
			// only if the worker does not exit within the grace period.
			w.logger.Debug("capability runtime graceful shutdown request failed", "error", err)
		}
	}

	if w.conn != nil {
		if err := w.conn.Close(); err != nil {
			w.logger.Debug("close capability runtime worker connection", "error", err)
		}
	}

	if w.process != nil {
		terminate := func() error {
			if w.terminateProc != nil {
				err := w.terminateProc()
				if errors.Is(err, os.ErrProcessDone) {
					return nil
				}
				return err
			}
			return killProcessTree(w.process)
		}
		// A worker without a connected protocol client cannot receive a
		// graceful Shutdown request (for example, readiness/connect failures).
		// Terminate it immediately rather than spending the grace interval.
		terminationAttempted := w.client == nil
		var terminationErr error
		if terminationAttempted {
			if err := terminate(); err != nil {
				terminationErr = fmt.Errorf("terminate capability runtime worker without shutdown client: %w", err)
			}
		}

		waitResult := make(chan workerWaitResult, 1)
		go func() {
			var state *os.ProcessState
			var waitErr error
			if w.wait != nil {
				state, waitErr = w.wait()
			} else {
				state, waitErr = w.process.Wait()
			}
			waitResult <- workerWaitResult{state: state, err: waitErr}
		}()

		result, waitErr := awaitWorkerExit(ctx, waitResult, defaultShutdownTimeout, func() error {
			if terminationAttempted {
				return nil
			}
			terminationAttempted = true
			return terminate()
		})
		if waitErr != nil && result.state == nil {
			lateReapPending = true
			lateReapErr = waitErr
			trackLateWorkerReapWithObserver(w.process.Pid, w.type_, w.version, w.digest, waitErr, waitResult, func(lateResult workerWaitResult) {
				defer close(lateReapCompleted)
				<-lateReapIncidentReady
				if lateReapIncidentID == 0 {
					return
				}
				if lateResult.state == nil {
					waitErr := lateResult.err
					if waitErr == nil {
						waitErr = errors.New("late worker wait completed without an exit status")
					}
					updateProcessCleanupIncidentReapResult(lateReapIncidentID, false, false, waitErr)
					return
				}
				lateDescendantsConfirmed := false
				if containmentErr == nil {
					if _, authoritative := w.containment.(interface {
						CloseContext(context.Context) error
					}); authoritative {
						lateDescendantsConfirmed = true
					} else if err := waitWorkerDescendantsContext(context.Background(), w.process, defaultShutdownTimeout); err == nil {
						lateDescendantsConfirmed = true
					}
				}
				updateProcessCleanupIncidentReapResult(lateReapIncidentID, true, lateDescendantsConfirmed, lateResult.err)
			})
		}
		if w.cancelProc != nil {
			// Cancel only after Wait has completed (or timed out). Cancelling the
			// CommandContext before this point invokes Cmd.Cancel and turns a
			// graceful worker shutdown into an immediate process kill.
			w.cancelProc()
		}
		if waitErr != nil {
			shutdownErr = errors.Join(shutdownErr, waitErr)
		}
		if result.err != nil {
			var exitErr *exec.ExitError
			if result.state == nil && !errors.As(result.err, &exitErr) {
				shutdownErr = errors.Join(shutdownErr, fmt.Errorf("wait for capability runtime worker: %w", result.err))
			}
			w.logger.Debug("capability runtime worker wait completed with error", "error", result.err)
		}
		if result.state != nil {
			processReaped = true
			// The wait status is authoritative. A failed earlier signal
			// request does not make shutdown unsafe once the process has
			// independently exited and been reaped.
			terminationErr = nil
			w.logger.Debug("capability runtime worker exited", "exit_code", result.state.ExitCode())
			// Linux cgroups and Windows Job Objects perform the authoritative
			// descendant termination and join in CloseContext below. Calling
			// WaitForWorkerDescendants here would run that same destructive
			// operation twice; worse, a transient first failure would remain in
			// shutdownErr even when the subsequent CloseContext retry succeeded.
			// For process-group-only containment, retain the separate descendant
			// confirmation because its Close method does not provide that proof.
			if _, authoritative := w.containment.(interface {
				CloseContext(context.Context) error
			}); !authoritative {
				if err := waitWorkerDescendantsContext(ctx, w.process, defaultShutdownTimeout); err != nil {
					shutdownErr = errors.Join(shutdownErr, fmt.Errorf("wait for capability runtime worker descendants: %w", err))
				} else {
					descendantsConfirmed = true
				}
			}
		} else {
			shutdownErr = errors.Join(shutdownErr, errors.New("wait for capability runtime worker: process exit was not confirmed"))
		}
		shutdownErr = errors.Join(shutdownErr, terminationErr)
	} else if w.cancelProc != nil {
		w.cancelProc()
	}

	// Close process containment after reaping the primary worker. Windows
	// Job Object cleanup terminates and joins descendants still in the job.
	containmentAttempts := 0
	if w.containment != nil {
		var err error
		containmentAttempts, err = closeWorkerContainmentWithRetryCount(ctx, w.containment)
		if err != nil {
			containmentErr = fmt.Errorf("close worker process containment: %w", err)
		} else if _, authoritative := w.containment.(interface {
			CloseContext(context.Context) error
		}); authoritative {
			descendantsConfirmed = processReaped
		}
	} else if processReaped {
		descendantsConfirmed = true
	}

	var socketErr error
	if err := os.RemoveAll(w.socketDir); err != nil {
		socketErr = fmt.Errorf("remove capability runtime worker socket directory: %w", err)
	}

	if containmentErr != nil && shutdownErr == nil && socketErr == nil && processReaped {
		// Preserve the distinction between an unconfirmed process exit and a
		// retryable native-container cleanup failure.
		pid := 0
		if w.process != nil {
			pid = w.process.Pid
		}
		incidentID := recordProcessCleanupIncident(ProcessCleanupIncident{
			PID: pid, RuntimeType: w.type_, Version: w.version, Digest: w.digest,
			ProcessReaped: true, DescendantsConfirmed: false,
			GenerationPinDescriptorClosed: true, SocketDirectoryRemoved: true,
			ContainmentClosed: false, ContainmentAttempts: containmentAttempts,
			State: ProcessCleanupIncidentAwaitingContainment, Error: containmentErr.Error(),
		})
		recoverable := &recoverableContainmentError{err: containmentErr, incidentID: incidentID}
		w.logger.Warn("capability runtime worker containment cleanup needs recovery", "error", recoverable)
		return recoverable
	}

	otherCleanupErr := errors.Join(shutdownErr, socketErr)
	shutdownErr = errors.Join(otherCleanupErr, containmentErr)
	if shutdownErr != nil {
		containmentClosed := w.containment == nil || containmentErr == nil
		state := ProcessCleanupIncidentFailed
		pid := 0
		if w.process != nil {
			pid = w.process.Pid
		}
		if lateReapPending && socketErr == nil {
			state = ProcessCleanupIncidentAwaitingReap
		}
		incidentID := recordProcessCleanupIncident(ProcessCleanupIncident{
			PID: pid, RuntimeType: w.type_, Version: w.version, Digest: w.digest,
			ProcessReaped:                 processReaped,
			DescendantsConfirmed:          descendantsConfirmed,
			GenerationPinDescriptorClosed: processReaped,
			SocketDirectoryRemoved:        socketErr == nil,
			ContainmentClosed:             containmentClosed,
			ContainmentAttempts:           containmentAttempts,
			ReapError:                     lateReapErrString(lateReapErr),
			State:                         state,
			Error:                         shutdownErr.Error(),
		})
		lateReapIncidentID = incidentID
		if lateReapPending && socketErr == nil &&
			w.retainLateReapRecovery != nil {
			w.retainLateReapRecovery(incidentID, lateReapCompleted)
		}
		w.logger.Warn("capability runtime worker shutdown was not fully confirmed", "error", shutdownErr)
		return &processCleanupIncidentError{
			err: shutdownErr, incidentID: incidentID, containmentPending: !containmentClosed,
			lateReapPending: lateReapPending && socketErr == nil,
		}
	}
	w.logger.Info("stopped capability runtime worker")
	return nil
}
