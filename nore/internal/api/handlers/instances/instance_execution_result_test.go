package instances

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

func TestGetExecutionResultReturnsCompletedResult(t *testing.T) {
	h := newTestHandler(t)
	key := protocol.InstanceKey{AssemblyID: "result_lookup", Version: "1.0.0", Hash: "result-hash", Env: "test"}
	registerRunnableAssembly(t, h, key)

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

	req := httptest.NewRequest(http.MethodGet, protocol.ExecutionResultURL(string(runEnvelope.Data.ExecutionID)), nil)
	req.SetPathValue("execution_id", string(runEnvelope.Data.ExecutionID))
	rec := httptest.NewRecorder()
	h.GetExecutionResult(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("result status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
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
	if envelope.Data.Result == nil {
		t.Error("result is nil, want resolved Assembly result")
	}
	if envelope.Data.InstanceID == "" {
		t.Error("instance ID is empty, want owning instance")
	}
}

func TestGetExecutionResultUnknownExecutionReturnsNotFound(t *testing.T) {
	h := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, protocol.ExecutionResultURL("exec_missing"), nil)
	req.SetPathValue("execution_id", "exec_missing")
	rec := httptest.NewRecorder()

	h.GetExecutionResult(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("result status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}
}
