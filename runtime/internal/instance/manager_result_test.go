package instance

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/xiron-runtime/xiron/runtime/internal/assembly"
	"github.com/xiron-runtime/xiron/runtime/internal/execution"
	"github.com/xiron-runtime/xiron/runtime/internal/planner"
	"github.com/xiron-runtime/xiron/runtime/internal/resolver"
	"github.com/xiron-runtime/xiron/runtime/internal/storage"
	"github.com/xiron-runtime/xiron/runtime/internal/storage/sqlite"
	"github.com/xiron-runtime/xiron/runtime/internal/types"
	shared "github.com/xiron-runtime/xiron/shared/types/core"
	"github.com/xiron-runtime/xiron/shared/types/protocol"
)

// resultTestAssembly is the frozen artifact a durable result read must use.
// The literal label distinguishes artifacts so a test can prove the execution's
// recorded hash, not the current version index, decides the result contract.
func resultTestAssembly(key protocol.InstanceKey, label string, withResult bool) shared.Assembly {
	asm := shared.Assembly{
		Metadata: shared.Metadata{ID: shared.ID(key.AssemblyID), Name: key.AssemblyID, Version: key.Version},
		Specification: shared.AssemblySpec{
			Capabilities: []shared.Capability{{
				Metadata: shared.Metadata{ID: "cap_result", Name: "cap_result", Version: "1.0.0"},
				Type:     shared.CoreName("set"),
			}},
		},
	}
	if withResult {
		asm.Result = &shared.AssemblyResult{
			Fields: []shared.AssemblyResultField{
				{
					Name: "value",
					Source: &shared.ValueRef{
						Kind:       shared.ValueRefCapabilityResult,
						Capability: "cap_result",
						Path:       []string{"value"},
					},
				},
				{
					Name:   "label",
					Source: &shared.ValueRef{Kind: shared.ValueRefLiteral, Value: label},
				},
			},
		}
	}
	return asm
}

func resultTestBlueprint(t *testing.T, asm shared.Assembly) *types.ExecutionBlueprint {
	t.Helper()
	cel, err := resolver.NewCELCompiler(resolver.DefaultCELConfig())
	if err != nil {
		t.Fatalf("create cel compiler: %v", err)
	}
	compiler, err := planner.NewCompiler(cel)
	if err != nil {
		t.Fatalf("create planner compiler: %v", err)
	}
	blueprint, err := compiler.Compile(asm)
	if err != nil {
		t.Fatalf("compile test assembly: %v", err)
	}
	return blueprint
}

func registerResultTestAssembly(t *testing.T, store storage.Store, key protocol.InstanceKey, asm shared.Assembly) {
	t.Helper()
	if _, _, err := assembly.NewRepository(store).Register(context.Background(), assembly.RegisteredAssembly{
		Key:      key,
		Assembly: asm,
	}); err != nil {
		t.Fatalf("register result test assembly: %v", err)
	}
}

// persistResultTestExecution writes the durable snapshot only. The blueprint
// is intentionally absent from the stored record: result reads must rebuild it.
func persistResultTestExecution(t *testing.T, store storage.Store, key protocol.InstanceKey, instanceID string, asm shared.Assembly, status execution.Status, reason error) *execution.Execution {
	t.Helper()
	exec, err := execution.NewExecution(
		resultTestBlueprint(t, asm),
		shared.NewID("corr_"),
		shared.ID(instanceID),
		key.AssemblyID, key.Version, key.Hash, key.Env,
	)
	if err != nil {
		t.Fatalf("new execution: %v", err)
	}
	if err := exec.Start(map[string]any{}, 1); err != nil {
		t.Fatalf("start execution: %v", err)
	}
	if err := exec.MarkCapabilityReady("cap_result", map[string]any{}); err != nil {
		t.Fatalf("mark capability ready: %v", err)
	}
	if err := exec.MarkCapabilityRunning("cap_result"); err != nil {
		t.Fatalf("mark capability running: %v", err)
	}
	if err := exec.MarkCapabilityCompleted("cap_result", map[string]any{"value": "resolved"}); err != nil {
		t.Fatalf("mark capability completed: %v", err)
	}

	switch status {
	case execution.StatusCompleted:
		if !exec.MarkCompleted() {
			t.Fatal("execution did not reach completed status")
		}
	case execution.StatusFailed:
		if !exec.MarkFailed(reason) {
			t.Fatal("execution did not reach failed status")
		}
	case execution.StatusCancelled:
		if !exec.MarkCancelled(reason) {
			t.Fatal("execution did not reach cancelled status")
		}
	}
	if err := execution.NewExecutionStore(store).Add(context.Background(), exec); err != nil {
		t.Fatalf("add execution: %v", err)
	}
	return exec
}

func resultTestManager(t *testing.T, store storage.Store) *Manager {
	t.Helper()
	manager := newTestManager(t, store, DurabilityNone)
	t.Cleanup(func() {
		if err := manager.Close(context.Background()); err != nil {
			t.Errorf("close result test manager: %v", err)
		}
	})
	return manager
}

// TestManagerResolveExecutionResultUsesFrozenBlueprint proves a terminal result
// is resolved from the exact artifact recorded on the execution. A newer
// artifact for the same version must not change the contract used for the read,
// and no dispatch work may be created by the read.
func TestManagerResolveExecutionResultUsesFrozenBlueprint(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	key := protocol.InstanceKey{AssemblyID: "sys_result", Version: "1.0.0", Hash: "hash_v1"}
	asm := resultTestAssembly(key, "v1", true)
	registerResultTestAssembly(t, store, key, asm)
	exec := persistResultTestExecution(t, store, key, "inst_result", asm, execution.StatusCompleted, nil)

	// A later registration moves the version index, but the execution is
	// pinned to hash_v1 and must keep resolving that artifact's contract.
	newKey := key
	newKey.Hash = "hash_v2"
	registerResultTestAssembly(t, store, newKey, resultTestAssembly(newKey, "v2", true))

	manager := resultTestManager(t, store)
	got, err := manager.ResolveExecutionResult(ctx, string(exec.ID))
	if err != nil {
		t.Fatalf("ResolveExecutionResult: %v", err)
	}
	if got.ExecutionID != string(exec.ID) || got.InstanceID != string(exec.InstanceID) {
		t.Fatalf("identity = %s/%s, want %s/%s", got.ExecutionID, got.InstanceID, exec.ID, exec.InstanceID)
	}
	if got.Status != string(execution.StatusCompleted) {
		t.Fatalf("status = %q, want %q", got.Status, execution.StatusCompleted)
	}
	if got.Error != nil {
		t.Fatalf("error = %+v, want nil", got.Error)
	}
	result, ok := got.Result.(map[string]any)
	if !ok {
		t.Fatalf("result type = %T, want map[string]any", got.Result)
	}
	if result["value"] != "resolved" || result["label"] != "v1" {
		t.Fatalf("result = %+v, want frozen v1 contract values", result)
	}
	attemptID, _ := exec.AttemptIdentity()
	if got.AttemptID != string(attemptID) {
		t.Fatalf("attempt ID = %q, want %q", got.AttemptID, attemptID)
	}
	if got.CompletedAt == nil || !got.CompletedAt.Equal(exec.CompletedAt()) {
		t.Fatalf("completed_at = %v, want %v", got.CompletedAt, exec.CompletedAt())
	}

	if intents := listPrefix(t, store, "dispatch_intents"); len(intents) != 0 {
		t.Fatalf("result read created dispatch intents: %v", intents)
	}
	stored, err := execution.NewExecutionStore(store).Get(ctx, exec.ID)
	if err != nil {
		t.Fatalf("reload execution: %v", err)
	}
	if stored.Status() != execution.StatusCompleted {
		t.Fatalf("stored status changed to %s", stored.Status())
	}
}

func TestManagerResolveExecutionResultTerminalFailureIsAResult(t *testing.T) {
	for _, status := range []execution.Status{execution.StatusFailed, execution.StatusCancelled} {
		t.Run(string(status), func(t *testing.T) {
			store := newTestStore(t)
			key := protocol.InstanceKey{AssemblyID: "sys_failure", Version: "1.0.0", Hash: "hash_failure"}
			// No assembly is registered: a terminal failure has no result to
			// resolve and must not depend on a result contract.
			asm := resultTestAssembly(key, "unused", false)
			reason := errors.New("capability refused the request")
			exec := persistResultTestExecution(t, store, key, "inst_failure", asm, status, reason)

			got, err := resultTestManager(t, store).ResolveExecutionResult(context.Background(), string(exec.ID))
			if err != nil {
				t.Fatalf("ResolveExecutionResult: %v", err)
			}
			if got.Status != string(status) {
				t.Fatalf("status = %q, want %q", got.Status, status)
			}
			if got.Error == nil {
				t.Fatal("terminal failure returned no error detail")
			}
			if got.Error.Code != string(status) || got.Error.Message != reason.Error() {
				t.Fatalf("error = %+v, want code %q and message %q", got.Error, status, reason)
			}
			if got.Result != nil {
				t.Fatalf("result = %+v, want nil for a terminal failure", got.Result)
			}
		})
	}
}

func TestManagerResolveExecutionResultNonTerminal(t *testing.T) {
	store := newTestStore(t)
	key := protocol.InstanceKey{AssemblyID: "sys_running", Version: "1.0.0", Hash: "hash_running"}
	asm := resultTestAssembly(key, "v1", true)
	registerResultTestAssembly(t, store, key, asm)
	exec := persistResultTestExecution(t, store, key, "inst_running", asm, execution.StatusRunning, nil)

	got, err := resultTestManager(t, store).ResolveExecutionResult(context.Background(), string(exec.ID))
	if !errors.Is(err, shared.ErrNotTerminal) {
		t.Fatalf("error = %v, want ErrNotTerminal", err)
	}
	if got.Status != "" || got.Result != nil {
		t.Fatalf("non-terminal response = %+v, want zero value", got)
	}
}

func TestManagerResolveExecutionResultUnknown(t *testing.T) {
	manager := resultTestManager(t, newTestStore(t))
	for _, id := range []string{"exec_missing", ""} {
		_, err := manager.ResolveExecutionResult(context.Background(), id)
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("ResolveExecutionResult(%q) error = %v, want ErrNotFound", id, err)
		}
	}
}

func TestManagerResolveExecutionResultMissingContract(t *testing.T) {
	for _, tc := range []struct {
		name       string
		withResult bool
		noIdentity bool
	}{
		{name: "artifact without result contract"},
		{name: "execution without assembly identity", withResult: true, noIdentity: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			key := protocol.InstanceKey{AssemblyID: "sys_no_result", Version: "1.0.0", Hash: "hash_no_result"}
			asm := resultTestAssembly(key, "v1", tc.withResult)
			registerResultTestAssembly(t, store, key, asm)
			if tc.noIdentity {
				key = protocol.InstanceKey{}
			}
			exec := persistResultTestExecution(t, store, key, "inst_no_result", asm, execution.StatusCompleted, nil)

			_, err := resultTestManager(t, store).ResolveExecutionResult(context.Background(), string(exec.ID))
			if !errors.Is(err, ErrMissingResultContract) {
				t.Fatalf("error = %v, want ErrMissingResultContract", err)
			}
		})
	}
}

func TestManagerResolveExecutionResultAfterStoreRestart(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	store, err := sqlite.New(ctx, storage.Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("open initial sqlite store: %v", err)
	}
	key := protocol.InstanceKey{AssemblyID: "sys_restart_result", Version: "1.0.0", Hash: "hash_restart"}
	asm := resultTestAssembly(key, "persisted", true)
	registerResultTestAssembly(t, store, key, asm)
	exec := persistResultTestExecution(t, store, key, "inst_restart_result", asm, execution.StatusCompleted, nil)

	firstManager, err := NewManager(ctx, 2, 0, store, assembly.NewRepository(store))
	if err != nil {
		t.Fatalf("create initial manager: %v", err)
	}
	if err := firstManager.Close(ctx); err != nil {
		t.Fatalf("close initial manager: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close initial store: %v", err)
	}

	reopened, err := sqlite.New(ctx, storage.Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("reopen sqlite store: %v", err)
	}
	secondManager, err := NewManager(ctx, 2, 0, reopened, assembly.NewRepository(reopened))
	if err != nil {
		_ = reopened.Close()
		t.Fatalf("create manager after restart: %v", err)
	}
	t.Cleanup(func() {
		if err := secondManager.Close(context.Background()); err != nil {
			t.Errorf("close restarted manager: %v", err)
		}
		if err := reopened.Close(); err != nil {
			t.Errorf("close reopened store: %v", err)
		}
	})

	got, err := secondManager.ResolveExecutionResult(ctx, string(exec.ID))
	if err != nil {
		t.Fatalf("resolve result after store restart: %v", err)
	}
	if got.Status != string(execution.StatusCompleted) {
		t.Fatalf("status = %q, want completed", got.Status)
	}
	result, ok := got.Result.(map[string]any)
	if !ok {
		t.Fatalf("result type = %T, want map[string]any", got.Result)
	}
	if result["value"] != "resolved" || result["label"] != "persisted" {
		t.Fatalf("result after restart = %+v", result)
	}
}

func TestManagerResolveExecutionResultForInstanceRejectsMismatchBeforeContractLookup(t *testing.T) {
	store := newTestStore(t)
	key := protocol.InstanceKey{AssemblyID: "sys_scoped_result", Version: "1.0.0", Hash: "hash_scoped"}
	asm := resultTestAssembly(key, "scoped", true)
	exec := persistResultTestExecution(t, store, key, "inst_result_owner", asm, execution.StatusCompleted, nil)

	manager := resultTestManager(t, store)
	_, err := manager.ResolveExecutionResultForInstance(context.Background(), "inst_other", string(exec.ID))
	want := fmt.Sprintf("%s: %s", storage.ErrNotFound, exec.ID)
	if err == nil || err.Error() != want {
		t.Fatalf("cross-instance result error = %v, want %q", err, want)
	}
}
