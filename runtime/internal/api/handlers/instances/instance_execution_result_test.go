package instances

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xiron-runtime/xiron/runtime/internal/assembly"
	executionmodel "github.com/xiron-runtime/xiron/runtime/internal/execution"
	"github.com/xiron-runtime/xiron/runtime/internal/instance"
	"github.com/xiron-runtime/xiron/runtime/internal/planner"
	"github.com/xiron-runtime/xiron/runtime/internal/resolver"
	"github.com/xiron-runtime/xiron/runtime/internal/storage"
	"github.com/xiron-runtime/xiron/runtime/internal/storage/sqlite"
	"github.com/xiron-runtime/xiron/runtime/internal/types"
	"github.com/xiron-runtime/xiron/shared/types/core"
	"github.com/xiron-runtime/xiron/shared/types/protocol"
)

func TestGetExecutionResultReturnsCompletedResult(t *testing.T) {
	h := newTestHandler(t)
	key := protocol.InstanceKey{AssemblyID: "result_lookup", Version: "1.0.0", Hash: "result-hash", Env: "test"}
	_, _, err := h.assemblies.Register(context.Background(), assembly.RegisteredAssembly{
		Key: key,
		Assembly: core.Assembly{
			Metadata: core.Metadata{Name: key.AssemblyID, Version: key.Version},
			Result: &core.AssemblyResult{
				Schema: []core.Port{{Name: "status", Type: core.ValueString, Required: true}},
				Fields: []core.AssemblyResultField{
					{
						Name: "status",
						Source: &core.ValueRef{
							Kind:  core.ValueRefLiteral,
							Value: "ok",
						},
					},
				},
			},
			Specification: core.AssemblySpec{
				Capabilities: []core.Capability{
					{
						Metadata: core.Metadata{ID: core.NewID("svc_"), Name: "sys.say", Version: "1.0.0"},
						Type:     core.CoreName("set"),
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("register result assembly: %v", err)
	}

	run := runRequest(t, h, "?assembly="+key.ColonString(), `{"params":{}}`)
	if run.Code != http.StatusOK {
		t.Fatalf("run status = %d, want 200 (body %s)", run.Code, run.Body.String())
	}
	var runEnvelope struct {
		Data protocol.ExecutionResult `json:"data"`
	}
	if err := json.Unmarshal(run.Body.Bytes(), &runEnvelope); err != nil {
		t.Fatalf("decode run response: %v", err)
	}
	if runEnvelope.Data.ExecutionID == "" {
		t.Fatal("run response omitted execution ID")
	}
	// Stop the live instance before the test store is closed. The manager's
	// background reconciler otherwise continues polling the closed test store.
	t.Cleanup(func() {
		if err := h.instances.Stop(context.Background(), string(runEnvelope.Data.InstanceID)); err != nil {
			t.Errorf("stop test instance: %v", err)
		}
		if err := h.instances.Close(context.Background()); err != nil {
			t.Errorf("close test manager: %v", err)
		}
	})

	req := httptest.NewRequest(http.MethodGet, protocol.ExecutionResultURL(string(runEnvelope.Data.InstanceID), string(runEnvelope.Data.ExecutionID)), nil)
	req.SetPathValue("id", string(runEnvelope.Data.InstanceID))
	req.SetPathValue("execID", string(runEnvelope.Data.ExecutionID))
	// Dispatch is asynchronous: the run handler can return before the
	// scheduler commits the terminal execution result. Poll the result endpoint
	// until it becomes readable instead of depending on scheduler timing.
	var rec *httptest.ResponseRecorder
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec = httptest.NewRecorder()
		h.GetExecutionResult(rec, req)
		if rec.Code == http.StatusOK {
			break
		}
		if rec.Code != http.StatusConflict {
			t.Fatalf("result status = %d, want 200 or pending 409 (body %s)", rec.Code, rec.Body.String())
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution result did not become terminal within 5s (last response %s)", rec.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	var envelope struct {
		Data protocol.ExecutionResultResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode result response: %v", err)
	}
	if envelope.Data.ExecutionID != string(runEnvelope.Data.ExecutionID) {
		t.Errorf("execution ID = %q, want %q", envelope.Data.ExecutionID, runEnvelope.Data.ExecutionID)
	}
	if envelope.Data.Status != "completed" {
		t.Errorf("status = %q, want completed", envelope.Data.Status)
	}
	if envelope.Data.Error != nil {
		t.Errorf("error = %#v, want nil", envelope.Data.Error)
	}
	result, ok := envelope.Data.Result.(map[string]any)
	if !ok {
		t.Fatalf("result type = %T, want map[string]any", envelope.Data.Result)
	}
	if got := result["status"]; got != "ok" {
		t.Errorf("result status = %#v, want %q", got, "ok")
	}
	if envelope.Data.InstanceID == "" {
		t.Error("instance ID is empty, want owning instance")
	}

	// Knowing a valid execution ID must not grant access through another
	// instance's route. The response remains 404 to avoid confirming that the
	// execution exists outside the requested instance.
	crossInstanceReq := httptest.NewRequest(http.MethodGet,
		protocol.ExecutionResultURL("inst_other", string(runEnvelope.Data.ExecutionID)), nil)
	crossInstanceReq.SetPathValue("id", "inst_other")
	crossInstanceReq.SetPathValue("execID", string(runEnvelope.Data.ExecutionID))
	crossInstanceRec := httptest.NewRecorder()
	h.GetExecutionResult(crossInstanceRec, crossInstanceReq)
	if crossInstanceRec.Code != http.StatusNotFound {
		t.Fatalf("cross-instance result status = %d, want 404 (body %s)", crossInstanceRec.Code, crossInstanceRec.Body.String())
	}
}

func TestGetExecutionResultUnknownExecutionReturnsNotFound(t *testing.T) {
	h := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, protocol.ExecutionResultURL("inst_missing", "exec_missing"), nil)
	req.SetPathValue("id", "inst_missing")
	req.SetPathValue("execID", "exec_missing")
	rec := httptest.NewRecorder()

	h.GetExecutionResult(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("result status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestGetExecutionResultNonTerminalExecutionReturnsConflict(t *testing.T) {
	store, err := sqlite.New(context.Background(), storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	assemblies := assembly.NewRepository(store)
	manager, err := instance.NewManager(context.Background(), 2, 0, store, assemblies)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	t.Cleanup(func() {
		if err := manager.Close(context.Background()); err != nil {
			t.Errorf("close nonterminal result manager: %v", err)
		}
	})
	cel, err := resolver.NewCELCompiler(resolver.DefaultCELConfig())
	if err != nil {
		t.Fatalf("new CEL compiler: %v", err)
	}
	compiler, err := planner.NewCompiler(cel)
	if err != nil {
		t.Fatalf("new planner compiler: %v", err)
	}
	h := New(manager, assemblies, compiler)

	key := protocol.InstanceKey{AssemblyID: "nonterminal_result", Version: "1.0.0", Hash: "nonterminal-hash", Env: "test"}
	if _, _, err := assemblies.Register(context.Background(), assembly.RegisteredAssembly{
		Key: key,
		Assembly: core.Assembly{
			Metadata: core.Metadata{Name: key.AssemblyID, Version: key.Version},
			Specification: core.AssemblySpec{
				Capabilities: []core.Capability{
					{
						Metadata: core.Metadata{ID: core.NewID("svc_"), Name: "nonterminal.wait", Version: "1.0.0"},
						Type:     core.CoreName("set"),
					},
				},
			},
		},
	}); err != nil {
		t.Fatalf("register nonterminal assembly: %v", err)
	}
	inst, _, err := manager.GetOrCreate(context.Background(), key)
	if err != nil {
		t.Fatalf("create visible instance: %v", err)
	}

	exec, err := executionmodel.NewExecution(
		&types.ExecutionBlueprint{},
		"",
		core.ID(inst.ID),
		key.AssemblyID,
		key.Version,
		key.Hash,
		key.Env,
	)
	if err != nil {
		t.Fatalf("new pending execution: %v", err)
	}
	if err := executionmodel.NewExecutionStore(store).Add(context.Background(), exec); err != nil {
		t.Fatalf("persist pending execution: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, protocol.ExecutionResultURL(inst.ID, string(exec.ID)), nil)
	req.SetPathValue("id", inst.ID)
	req.SetPathValue("execID", string(exec.ID))
	rec := httptest.NewRecorder()
	h.GetExecutionResult(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("result status = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestWriteExecutionResultResponseRejectsOversizedPayload(t *testing.T) {
	rec := httptest.NewRecorder()
	writeExecutionResultResponse(rec, protocol.ExecutionResultResponse{
		ExecutionID: "exec_large",
		InstanceID:  "inst_large",
		Status:      "completed",
		Result:      map[string]any{"payload": strings.Repeat("x", maxExecutionResultResponseBytes)},
	})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	var envelope protocol.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode oversized response: %v", err)
	}
	if envelope.Code != "execution_result_too_large" {
		t.Fatalf("error code = %q, want execution_result_too_large", envelope.Code)
	}
	if rec.Body.Len() > 1024 {
		t.Fatalf("oversized response error body = %d bytes, want bounded error body", rec.Body.Len())
	}
}
