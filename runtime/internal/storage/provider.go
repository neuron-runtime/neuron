package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// OwnerRole is the role of the execution owner.
type OwnerRole string

const (
	// OwnerRoleProject is the project runtime role. It has execution-role
	// preference over the daemon.
	OwnerRoleProject OwnerRole = "project"
	// OwnerRoleDaemon is the daemon role. It acts as a frontend when the
	// project runtime owns the lease.
	OwnerRoleDaemon OwnerRole = "daemon"
)

// OwnerLeaseKey is the KV key for the execution owner lease record.
const (
	OwnerLeaseKey = "xiron-engine/execution_owner_lease/v1"
	// OwnerLeaseTTL bounds failover when the previous owner's process cannot be
	// verified locally (for example, a remote PostgreSQL owner).
	OwnerLeaseTTL = 15 * time.Second
)

// OwnerLease is the authoritative execution ownership record stored in the
// store KV. Only one live owner may mutate execution state for a store. The
// project runtime has execution-role preference over the daemon.
type OwnerLease struct {
	SchemaVersion       int       `json:"schema_version"`
	OwnerID             string    `json:"owner_id"`
	Role                OwnerRole `json:"role"`
	StoreID             string    `json:"store_id"`
	Revision            uint64    `json:"revision"`
	AcquiredAt          time.Time `json:"acquired_at"`
	LeaseExpiresAt      time.Time `json:"lease_expires_at"`
	ProcessPID          int       `json:"process_pid,omitempty"`
	ProcessMachineID    string    `json:"process_machine_id,omitempty"`
	ProcessBootID       string    `json:"process_boot_id,omitempty"`
	ProcessPIDNamespace string    `json:"process_pid_namespace,omitempty"`
	ProcessStartTicks   uint64    `json:"process_start_ticks,omitempty"`
}

// ErrOwnerConflict reports that a write was rejected because the caller is not
// the current lease owner (stale owner/revision). The caller must reload the
// lease and retry.
var ErrOwnerConflict = errors.New("storage: owner conflict - not the current lease holder")

// OwnerLeaseModel is the model used for lease operations.
type OwnerLeaseModel struct {
	SchemaVersion       int       `json:"schema_version"`
	OwnerID             string    `json:"owner_id"`
	Role                OwnerRole `json:"role"`
	StoreID             string    `json:"store_id"`
	Revision            uint64    `json:"revision"`
	AcquiredAt          time.Time `json:"acquired_at"`
	LeaseExpiresAt      time.Time `json:"lease_expires_at"`
	ProcessPID          int       `json:"process_pid,omitempty"`
	ProcessMachineID    string    `json:"process_machine_id,omitempty"`
	ProcessBootID       string    `json:"process_boot_id,omitempty"`
	ProcessPIDNamespace string    `json:"process_pid_namespace,omitempty"`
	ProcessStartTicks   uint64    `json:"process_start_ticks,omitempty"`
}

// marshalOwnerLease serializes an OwnerLeaseModel to JSON bytes for KV storage.
func marshalOwnerLease(ol *OwnerLeaseModel) []byte {
	data, err := json.Marshal(ol)
	if err != nil {
		// Should never happen; return a sentinel to avoid crashing.
		return []byte(`{"schema_version":1}`)
	}
	return data
}

// newOwnerLease creates a fresh fencing epoch and records enough local process
// identity to detect a crashed owner without waiting for the TTL. Process
// identity is advisory: ownerProcessExited only returns true when the current
// runtime can prove it is inspecting the same Linux machine boot and PID
// namespace. All other cases retain TTL-based failover.
func newOwnerLease(ownerID string, role OwnerRole, revision uint64, now time.Time) *OwnerLeaseModel {
	process := currentOwnerProcessIdentity()
	return &OwnerLeaseModel{
		SchemaVersion:       1,
		OwnerID:             ownerID,
		Role:                role,
		Revision:            revision,
		AcquiredAt:          now,
		LeaseExpiresAt:      now.Add(OwnerLeaseTTL),
		ProcessPID:          process.PID,
		ProcessMachineID:    process.MachineID,
		ProcessBootID:       process.BootID,
		ProcessPIDNamespace: process.PIDNamespace,
		ProcessStartTicks:   process.StartTicks,
	}
}

// OwnerLease acquires the execution owner lease. It uses CAS so that only one
// process wins. A project runtime can preempt a daemon, but a daemon cannot
// preempt a project runtime. A dead local process may be replaced immediately;
// otherwise the lease TTL governs failover.
func AcquireOwnerLease(s Store, ctx context.Context, ownerID string, role OwnerRole) (*OwnerLeaseModel, error) {
	if ownerID == "" {
		return nil, fmt.Errorf("owner ID is required")
	}
	if role != OwnerRoleProject && role != OwnerRoleDaemon {
		return nil, fmt.Errorf("unsupported execution owner role %q", role)
	}
	key := OwnerLeaseKey
	var newLease *OwnerLeaseModel
	var accepted bool

	err := s.WithTx(ctx, func(tx Tx) error {
		// Read current lease.
		data, err := tx.Get(ctx, key)
		if errors.Is(err, ErrNotFound) {
			// Empty lease: acquire with Revision = 1.
			now := time.Now().UTC()
			newLease = newOwnerLease(ownerID, role, 1, now)
			if err := tx.Put(ctx, key, marshalOwnerLease(newLease)); err != nil {
				return fmt.Errorf("write owner lease: %w", err)
			}
			accepted = true
			return nil
		}
		if err != nil {
			return fmt.Errorf("read owner lease: %w", err)
		}

		var current OwnerLeaseModel
		if err := json.Unmarshal(data, &current); err != nil {
			return fmt.Errorf("decode owner lease: %w", err)
		}

		if current.SchemaVersion != 1 || current.Revision == 0 {
			return fmt.Errorf("invalid execution owner lease metadata")
		}
		now := time.Now().UTC()
		if current.OwnerID == "" {
			newLease = newOwnerLease(ownerID, role, current.Revision+1, now)
			if err := tx.Put(ctx, key, marshalOwnerLease(newLease)); err != nil {
				return fmt.Errorf("write owner lease: %w", err)
			}
			accepted = true
			return nil
		}
		ownerExited := ownerProcessExited(current)
		leaseExpired := now.After(current.LeaseExpiresAt) || ownerExited
		if current.OwnerID == ownerID && !leaseExpired {
			if current.Role != role {
				return ErrOwnerConflict
			}
			newLease = &current
			accepted = true
			return nil
		}
		// Check if lease is expired.
		if leaseExpired {
			// Expired lease or proven-dead local process: any allowed role may
			// acquire with the next fencing revision.
			newRevision := current.Revision + 1
			newLease = newOwnerLease(ownerID, role, newRevision, now)
			if err := tx.Put(ctx, key, marshalOwnerLease(newLease)); err != nil {
				return fmt.Errorf("write owner lease: %w", err)
			}
			accepted = true
			return nil
		}

		// Live lease: enforce role preference.
		// Project can preempt daemon.
		if current.Role == OwnerRoleDaemon && role == OwnerRoleProject {
			newRevision := current.Revision + 1
			newLease = newOwnerLease(ownerID, OwnerRoleProject, newRevision, now)
			if err := tx.Put(ctx, key, marshalOwnerLease(newLease)); err != nil {
				return fmt.Errorf("write owner lease: %w", err)
			}
			accepted = true
			return nil
		}

		// Daemon cannot preempt project - conflict.
		if current.Role == OwnerRoleProject && role == OwnerRoleDaemon {
			return ErrOwnerConflict
		}

		// A second live manager with the same role cannot replace the owner.
		return ErrOwnerConflict
	})
	if err != nil {
		return nil, err
	}
	if !accepted {
		return nil, ErrOwnerConflict
	}
	if newLease == nil {
		return nil, ErrOwnerConflict
	}
	return newLease, nil
}

// RenewOwnerLease extends the lease for the current owner. It succeeds only
// when the lease exists, is owned by owner, and the lease is still live (not
// expired). It returns (false, nil) when the lease is missing, expired, or held
// by a different owner.
func RenewOwnerLease(s Store, ctx context.Context, ownerID string, role OwnerRole) (*OwnerLeaseModel, error) {
	if ownerID == "" {
		return nil, fmt.Errorf("owner ID is required")
	}
	if role != OwnerRoleProject && role != OwnerRoleDaemon {
		return nil, fmt.Errorf("unsupported execution owner role %q", role)
	}
	key := OwnerLeaseKey

	var updated *OwnerLeaseModel
	err := s.WithTx(ctx, func(tx Tx) error {
		data, err := tx.Get(ctx, key)
		if errors.Is(err, ErrNotFound) {
			return nil // no lease to renew
		}
		if err != nil {
			return fmt.Errorf("read owner lease: %w", err)
		}
		var current OwnerLeaseModel
		if err := json.Unmarshal(data, &current); err != nil {
			return fmt.Errorf("decode owner lease: %w", err)
		}
		now := time.Now().UTC()
		if current.OwnerID != ownerID || current.Role != role {
			return ErrOwnerConflict
		}
		if now.After(current.LeaseExpiresAt) {
			// Lease expired; cannot renew, must acquire anew.
			return nil
		}
		// Renewal extends expiry without changing the fencing epoch.
		current.LeaseExpiresAt = now.Add(OwnerLeaseTTL)
		updated = &current
		return tx.Put(ctx, key, marshalOwnerLease(updated))
	})
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, nil
	}
	return updated, nil
}

// ReleaseOwnerLease clears the lease. Only the current owner/revision may
// release. It is a CAS write (Put always succeeds in the transaction), not an
// unconditional delete. Returns ErrOwnerConflict if the caller is not the
// current owner.
func ReleaseOwnerLease(s Store, ctx context.Context, ownerID string, expectedRevision uint64) error {
	key := OwnerLeaseKey

	err := s.WithTx(ctx, func(tx Tx) error {
		data, err := tx.Get(ctx, key)
		if errors.Is(err, ErrNotFound) {
			return nil // already released
		}
		if err != nil {
			return fmt.Errorf("read owner lease: %w", err)
		}
		var current OwnerLeaseModel
		if err := json.Unmarshal(data, &current); err != nil {
			return fmt.Errorf("decode owner lease: %w", err)
		}
		if current.OwnerID != ownerID || current.OwnerID == "" {
			return ErrOwnerConflict
		}
		if time.Now().UTC().After(current.LeaseExpiresAt) {
			return ErrOwnerConflict
		}
		if current.Revision != expectedRevision {
			return ErrOwnerConflict
		}
		// Clear the lease by writing an empty/zero record.
		empty := &OwnerLeaseModel{
			SchemaVersion: 1,
			Revision:      current.Revision,
		}
		return tx.Put(ctx, key, marshalOwnerLease(empty))
	})
	if err != nil {
		return err
	}
	return nil
}

// ClaimFencing checks that the caller is the current lease owner with the
// expected revision. If not, it returns ErrOwnerConflict. This is a
// defense-in-depth gate that can be used by callers (manager, engine,
// reconciler) before any durable mutation. The revision check ensures that
// a stale owner cannot proceed even if its owner ID still matches (e.g. after
// a preemption).
// ClaimFencingTx verifies the current owner inside an existing transaction.
// Callers that commit state must use this form so lease takeover cannot race
// between an ownership check and the state write.
func ClaimFencingTx(ctx context.Context, tx Tx, ownerID string, expectedRevision uint64) error {
	if tx == nil || ownerID == "" || expectedRevision == 0 {
		return ErrOwnerConflict
	}
	data, err := tx.Get(ctx, OwnerLeaseKey)
	if errors.Is(err, ErrNotFound) {
		return ErrOwnerConflict
	}
	if err != nil {
		return fmt.Errorf("read owner lease: %w", err)
	}
	var current OwnerLeaseModel
	if err := json.Unmarshal(data, &current); err != nil {
		return fmt.Errorf("decode owner lease: %w", err)
	}
	if current.OwnerID != ownerID || current.OwnerID == "" || current.Revision != expectedRevision {
		return ErrOwnerConflict
	}
	if time.Now().UTC().After(current.LeaseExpiresAt) {
		return ErrOwnerConflict
	}
	return nil
}

// ClaimFencing checks ownership in its own transaction. State-changing callers
// should prefer ClaimFencingTx so the check and write share one transaction.
func ClaimFencing(s Store, ctx context.Context, ownerID string, expectedRevision uint64) error {
	return s.WithTx(ctx, func(tx Tx) error {
		return ClaimFencingTx(ctx, tx, ownerID, expectedRevision)
	})
}

// ClaimFencingByOwner checks that the caller is the current lease owner,
// without checking the revision. This is useful for cases where the caller
// only needs to verify ownership identity, not a specific revision guard.
func ClaimFencingByOwner(s Store, ctx context.Context, ownerID string) error {
	key := OwnerLeaseKey

	err := s.WithTx(ctx, func(tx Tx) error {
		data, err := tx.Get(ctx, key)
		if errors.Is(err, ErrNotFound) {
			return ErrOwnerConflict // no owner, nothing to claim
		}
		if err != nil {
			return fmt.Errorf("read owner lease: %w", err)
		}
		var current OwnerLeaseModel
		if err := json.Unmarshal(data, &current); err != nil {
			return fmt.Errorf("decode owner lease: %w", err)
		}
		if current.OwnerID != ownerID || current.OwnerID == "" {
			return ErrOwnerConflict
		}
		if time.Now().UTC().After(current.LeaseExpiresAt) {
			return ErrOwnerConflict
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

// LeaseExpired reports whether the current lease has expired based on the
// stored LeaseExpiresAt time. This is a pure check; the caller must still
// acquire a new lease if work is needed.
func LeaseExpired(lease *OwnerLeaseModel) bool {
	return lease == nil || lease.LeaseExpiresAt.IsZero() || lease.LeaseExpiresAt.Before(time.Now().UTC())
}
