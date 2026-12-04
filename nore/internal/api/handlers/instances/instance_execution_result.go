package instances

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/neuron-runtime/neuron/nore/internal/api/utils"
	"github.com/neuron-runtime/neuron/nore/internal/storage"
	"github.com/neuron-runtime/neuron/shared/types/core"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

const maxExecutionResultResponseBytes = 1 << 20

// GetExecutionResult handles GET /v1/instances/{id}/executions/{execID}/result.
// Both identifiers are required: an execution ID is not an authorization
// capability. A mismatch is deliberately indistinguishable from an unknown
// execution so callers cannot probe results across instance boundaries.
func (h *Handler) GetExecutionResult(w http.ResponseWriter, r *http.Request) {
	instanceID := utils.PathID(r.PathValue("id"))
	execID := utils.PathID(r.PathValue("execID"))
	if instanceID == "" || execID == "" {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("execution not found"))
		return
	}

	if _, ok := h.instances.GetByID(instanceID); !ok {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("execution %s not found", execID))
		return
	}

	result, err := h.instances.ResolveExecutionResult(r.Context(), execID)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, storage.ErrNotFound):
			status = http.StatusNotFound
		case errors.Is(err, core.ErrNotTerminal):
			status = http.StatusConflict
		}
		utils.ErrorJSON(w, status, err)
		return
	}

	// Bind the durable execution to the requested instance before checking
	// visibility. Returning the same 404 for a mismatch prevents cross-instance
	// execution-ID probing. The manager lookup also preserves the existing
	// instance read-visibility contract for restored and live metadata.
	if result.InstanceID != instanceID {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("execution %s not found", execID))
		return
	}
	writeExecutionResultResponse(w, result)
}


// writeExecutionResultResponse enforces the public response budget before
// writing any result bytes to the client.
func writeExecutionResultResponse(w http.ResponseWriter, result protocol.ExecutionResultResponse) {
	response := protocol.Response{
		Message: "execution result",
		Status:  http.StatusOK,
		Data:    result,
	}
	payload, err := json.Marshal(response)
	if err != nil {
		utils.ErrorJSON(w, http.StatusInternalServerError, fmt.Errorf("encode execution result: %w", err))
		return
	}
	if len(payload)+1 > maxExecutionResultResponseBytes {
		utils.WriteJSON(w, http.StatusRequestEntityTooLarge, protocol.Response{
			Message: "execution result exceeds the maximum response size",
			Status:  http.StatusRequestEntityTooLarge,
			Code:    "execution_result_too_large",
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", fmt.Sprint(len(payload)+1))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(payload, byte(10)))
}
