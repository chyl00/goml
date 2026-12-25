package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// CostEstimateHandler GET /api/v1/training/cost-estimate —— 训练成本预估器
func CostEstimateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CostEstimateReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid query params")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.EstimateCost(req)
		if err != nil {
			WriteLogicError(w, err, "estimate cost failed", "cost estimate logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
