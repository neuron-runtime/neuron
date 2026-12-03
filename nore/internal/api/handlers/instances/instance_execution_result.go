package instances

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/neuron-runtime/neuron/nore/internal/api/utils"
	"github.com/neuron-runtime/neuron/nore/internal/instance"
	"github.com/neuron-runtime/neuron/nore/internal/storage"
	"github.com/neuron-runtime/neuron/shared/types/core"\n\t"github.com/neuron-runtime/neuron/shared/types/protocol"
)

// GetExecutionResult handles GET /v1/instances/{id}/executions/{execID}/result.
// It returns the resolved Assembly result for terminal executions.
// Non-terminal executions return 409 Conflict. Unknown or cross-instance
// execution IDs return 404. The endpoint is authenticated and instance-scoped.
func (h *Handler) GetExecutionResult(w http.ResponseWriter, r *http.Request) {
	instID := utils.PathID(r.PathValue("id"))
	execID := utils.PathID(r.PathValue("execID"))

	if _, ok := h.instances.GetByID(instID); !ok {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("instance %s not found", instID))
		return
	}

	result, err := h.instances.ResolveExecutionResult(r.Context(), execID)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, storage.ErrNotFound):
			status = http.StatusNotFound
		case errors.Is(err, instance.ErrExecutionNotFound):
			status = http.StatusNotFound
		case errors.Is(err, core.ErrNotTerminal):
			status = http.StatusConflict
		}
		utils.ErrorJSON(w, status, err)
		return
	}

	// Execution IDs are not authorization tokens. Verify the durable record
	// belongs to the instance named in the route before returning its result.
	if result.InstanceID != instID {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("execution %s not found", execID))
		return
	}

	utils.WriteJSON(w, http.StatusOK, protocol.Response{
		Message: "execution result",
		Status:  http.StatusOK,
		Data:    result,
	})
}
