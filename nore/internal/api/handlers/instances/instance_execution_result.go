package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/neuron-runtime/neuron/nore/internal/api/utils"
	"github.com/neuron-runtime/neuron/nore/internal/instance"
	"github.com/neuron-runtime/neuron/nore/internal/storage"
	"github.com/neuron-runtime/neuron/shared/types/core"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

// GetExecutionResult handles GET /v1/instances/{id}/executions/{execID}/result.
// It returns the resolved Assembly result for terminal executions.
// Non-terminal executions return 409 Conflict. Unknown execution IDs return 404.
// The endpoint is authenticated and instance-scoped.
func (h *Handler) GetExecutionResult(w http.ResponseWriter, r *http.Request) {
	instID := utils.PathID(r.PathValue("id"))
	execID := utils.PathID(r.PathValue("execID"))

	i, ok := h.instances.GetByID(instID)
	if !ok {
		utils.ErrorJSON(w, http.StatusNotFound, fmt.Errorf("instance %s not found", instID))
		return
	}

	result, err := i.ResolveExecutionResult(r.Context(), core.ID(execID))
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, storage.ErrNotFound):
			status = http.StatusNotFound
		case errors.Is(err, core.ErrNotTerminal):
			status = http.StatusConflict
		case errors.Is(err, instance.ErrExecutionNotFound):
			status = http.StatusNotFound
		default:
			status = http.StatusInternalServerError
		}
		utils.ErrorJSON(w, status, err)
		return
	}

	utils.WriteJSON(w, http.StatusOK, protocol.Response{
		Message: "execution result",
		Status:  http.StatusOK,
		Data:    result,
	})
}