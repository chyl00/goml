package handler

import (
	"net/http"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
)

// ClusterNodesHandler GET /api/v1/cluster/nodes —— 管理员节点与算力卡实时状态
func ClusterNodesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := logic.GetClusterNodes(r.Context(), svcCtx)
		if err != nil {
			WriteLogicError(w, err, "query cluster gpu nodes failed", "cluster nodes")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
