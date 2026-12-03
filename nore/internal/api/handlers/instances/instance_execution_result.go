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

// GetExecutionResult handles GET /v1/executions/{execution_id}/result.
// It returns the resolved Assembly result for terminal executions. Non-terminal
// executions return 409 Conflict and unknown executions return 404.
func (h *Handler) GetExecutionResult(w http.ResponseWriter, r *http.Request) {
	execID := utils.PathID(r.PathValue("execution_id"))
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

	// The route is execution-scoped, but results are visible only while the
	// owning instance is present in this manager's restored/live metadata.
	if _, ok := h.instances.GetByID(result.InstanceID); !ok {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("execution %s not found", execID))
		return
	}

	utils.WriteJSON(w, http.StatusOK, protocol.Response{
		Message: "execution result",
		Status:  http.StatusOK,
		Data:    result,
	})
}
