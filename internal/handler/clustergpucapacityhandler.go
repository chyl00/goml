package handler

import (
	"net/http"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
)

// ClusterGPUCapacityHandler GET /api/v1/cluster/gpu-capacity —— 实时 GPU 总算力/可用/配额
func ClusterGPUCapacityHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := logic.GetClusterGPUCapacity(r.Context(), svcCtx)
		if err != nil {
			WriteLogicError(w, err, "query cluster gpu capacity failed", "cluster capacity")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
