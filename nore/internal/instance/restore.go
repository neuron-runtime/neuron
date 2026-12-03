package instance

import (
	"context"
	"time"

	"github.com/neuron-runtime/neuron/nore/internal/contracts"
	"github.com/neuron-runtime/neuron/nore/internal/event"
	"github.com/neuron-runtime/neuron/nore/internal/types"
	shared "github.com/neuron-runtime/neuron/shared/types/core"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

// recordFor builds the durable metadata for a live instance at status.
func recordFor(i *Instance, status Status) metadata {
	return metadata{
		ID:                i.ID,
		AssemblyID:        i.Key.AssemblyID,
		Version:           i.Key.Version,
		Hash:              i.Key.Hash,
		Env:               i.Key.Env,
		Status:            status,
		BlueprintMetadata: i.Blueprint.Metadata,
		CreatedAt:         i.createdAt,
		UpdatedAt:         time.Now().UTC(),
	}
}

// restoreInstance reconstructs a metadata-only Instance after a restart.
// Runtime machinery (bus, scheduler, engine) is not recreated; persisted
// executions and events remain queryable through the shared storage.Store.
//
// Owner recovery and read-only restoration are deliberately different. A
// non-owner frontend preserves the persisted status and execution snapshots;
// only the owner may terminalize work that cannot resume in a non-durable mode.
//
// preserveUnfinished leaves execution snapshots untouched. It is true for
// durable owners (which recover them) and all non-owners (which are read-only).
func restoreInstance(
	parent context.Context,
	rec metadata,
	store contracts.ExecutionRepository,
	eventStore *event.Store,
	preserveUnfinished bool,
	preserveStatus bool,
	ownerID string,
	ownerRevision uint64,
) (*Instance, error) {
	status := rec.Status
	if !preserveStatus && (status == StatusStarting || status == StatusRunning) {
		status = StatusFailed
	}

	if !preserveUnfinished {
		var err error
		if ownerRevision != 0 {
			err = sweepUnresumableExecutionsFenced(parent, store, shared.ID(rec.ID), restoredWithoutRuntime(rec.ID), ownerID, ownerRevision)
		} else {
			err = sweepUnresumableExecutions(parent, store, shared.ID(rec.ID), restoredWithoutRuntime(rec.ID))
		}
		if err != nil {
			return nil, err
		}
	}

	ctx, cancel := context.WithCancel(parent)
	return &Instance{
		ID:           rec.ID,
		Key:          protocol.InstanceKey{
			AssemblyID: rec.AssemblyID,
			Version:    rec.Version,
			Hash:       rec.Hash,
			Env:        rec.Env,
		},
		Blueprint:    &types.ExecutionBlueprint{Metadata: rec.BlueprintMetadata},
		status:       status,
		ctx:          ctx,
		cancel:       cancel,
		createdAt:    rec.CreatedAt,
		store:        store,
		eventStore:   eventStore,
		ownerID:      ownerID,
		leaseRevision: ownerRevision,
		readOnly:     preserveStatus,
	}, nil
}
