package health

import (
	"net/http"

	"github.com/xiron-runtime/xiron/runtime/internal/api/utils"
	"github.com/xiron-runtime/xiron/shared/types/protocol"
)

func Health(w http.ResponseWriter, r *http.Request) {
	utils.WriteJSON(w, http.StatusOK, protocol.Response{
		Message: "Xiron Engine is healthy",
		Status:  http.StatusOK,
		Data:    map[string]string{"capability": "xiron-engine"},
	})
}
