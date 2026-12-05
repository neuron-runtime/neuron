package storage

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestAcquireOwnerLeaseRejectsConcurrentSameRoleOwner(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	first, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, err := store.AcquireOwnerLease(ctx, "project-b", OwnerRoleProject); !errors.Is(err, ErrOwnerConflict) {
		t.Fatalf("second live owner error = %v, want conflict", err)
	}
	same, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatalf("same owner acquire: %v", err)
	}
	if same.Revision != first.Revision {
		t.Fatalf("same owner revision = %d, want %d", same.Revision, first.Revision)
	}
}

func TestAcquireOwnerLeaseReclaimsLeaseFromReusedPID(t *testing.T) {
	identity := currentOwnerProcessIdentity()
	if identity.MachineID == "" || identity.BootID == "" ||
		identity.PIDNamespace == "" || identity.StartTicks == 0 {
		t.Skip("Linux process identity is unavailable")
	}
	ctx := context.Background()
	store := NewMemoryStore()
	first, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	// Simulate PID reuse: the numeric PID still exists, but its kernel start
	// time no longer matches the process that originally acquired the lease.
	first.ProcessStartTicks++
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal lease: %v", err)
	}
	if err := store.Put(ctx, OwnerLeaseKey, data); err != nil {
		t.Fatalf("replace lease: %v", err)
	}
	next, err := store.AcquireOwnerLease(ctx, "project-b", OwnerRoleProject)
	if err != nil {
		t.Fatalf("take over dead process lease before TTL: %v", err)
	}
	if next.Revision != first.Revision+1 {
		t.Fatalf("takeover revision = %d, want %d", next.Revision, first.Revision+1)
	}
}

func TestAcquireOwnerLeaseKeepsUnknownProcessIdentityUntilTTL(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	first, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	first.ProcessPID = 0
	first.ProcessMachineID = ""
	first.ProcessBootID = ""
	first.ProcessPIDNamespace = ""
	first.ProcessStartTicks = 0
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal lease: %v", err)
	}
	if err := store.Put(ctx, OwnerLeaseKey, data); err != nil {
		t.Fatalf("replace lease: %v", err)
	}
	if _, err := store.AcquireOwnerLease(ctx, "project-b", OwnerRoleProject); !errors.Is(err, ErrOwnerConflict) {
		t.Fatalf("unknown process identity takeover = %v, want owner conflict", err)
	}
}

func TestOwnerLeaseRenewalPreservesFencingEpoch(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	lease, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := store.RenewOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if renewed == nil {
		t.Fatal("renew returned nil lease")
	}
	if renewed.Revision != lease.Revision {
		t.Fatalf("renew revision = %d, want %d", renewed.Revision, lease.Revision)
	}
	if err := store.ClaimFencing(ctx, "project-a", lease.Revision); err != nil {
		t.Fatalf("fencing after renewal: %v", err)
	}
	if _, err := store.RenewOwnerLease(ctx, "project-a", OwnerRoleDaemon); !errors.Is(err, ErrOwnerConflict) {
		t.Fatalf("wrong-role renewal = %v, want conflict", err)
	}
}

func TestProjectOwnerPreemptsDaemonAndFencesOldOwner(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	daemon, err := store.AcquireOwnerLease(ctx, "daemon-a", OwnerRoleDaemon)
	if err != nil {
		t.Fatal(err)
	}
	project, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatalf("project preemption: %v", err)
	}
	if project.Revision <= daemon.Revision {
		t.Fatalf("preemption did not advance epoch: %d <= %d", project.Revision, daemon.Revision)
	}
	if err := store.ClaimFencing(ctx, "daemon-a", daemon.Revision); !errors.Is(err, ErrOwnerConflict) {
		t.Fatalf("stale daemon fencing = %v, want conflict", err)
	}
}

func TestExpiredOwnerCannotFenceAndTakeoverAdvancesEpoch(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	lease, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatal(err)
	}
	lease.LeaseExpiresAt = time.Now().UTC().Add(-time.Second)
	data, err := json.Marshal(lease)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, OwnerLeaseKey, data); err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimFencing(ctx, "project-a", lease.Revision); !errors.Is(err, ErrOwnerConflict) {
		t.Fatalf("expired owner fencing = %v, want conflict", err)
	}
	next, err := store.AcquireOwnerLease(ctx, "project-b", OwnerRoleProject)
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if next.Revision != lease.Revision+1 {
		t.Fatalf("takeover epoch = %d, want %d", next.Revision, lease.Revision+1)
	}
}

func TestReleasedOwnerLeaseKeepsMonotonicRevision(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	first, err := store.AcquireOwnerLease(ctx, "project-a", OwnerRoleProject)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReleaseOwnerLease(ctx, "project-a", first.Revision); err != nil {
		t.Fatal(err)
	}
	second, err := store.AcquireOwnerLease(ctx, "project-b", OwnerRoleProject)
	if err != nil {
		t.Fatal(err)
	}
	if second.Revision != first.Revision+1 {
		t.Fatalf("reacquire epoch = %d, want %d", second.Revision, first.Revision+1)
	}
}

func TestAcquireOwnerLeaseRejectsInvalidInput(t *testing.T) {
	store := NewMemoryStore()
	if _, err := store.AcquireOwnerLease(context.Background(), "", OwnerRoleProject); err == nil {
		t.Fatal("empty owner ID accepted")
	}
	if _, err := store.AcquireOwnerLease(context.Background(), "owner", OwnerRole("unknown")); err == nil {
		t.Fatal("unknown role accepted")
	}
}
