package instances

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/neuron-runtime/neuron/nore/internal/api/utils"
	"github.com/neuron-runtime/neuron/nore/internal/storage"
	"github.com/neuron-runtime/neuron/shared/types/core"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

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
	if _, ok := h.instances.GetByID(instanceID); !ok {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("execution %s not found", execID))
		return
	}

	utils.WriteJSON(w, http.StatusOK, protocol.Response{
		Message: "execution result",
		Status:  http.StatusOK,
		Data:    result,
	})
}
