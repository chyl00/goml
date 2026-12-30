package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// QuickStartHandler GET /api/v1/quickstart —— Quick Start 向导（5 步北极星主路径）
func QuickStartHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.QuickStartReq
		_ = httpx.Parse(r, &req)
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.QuickStart(req.Action)
		if err != nil {
			WriteLogicError(w, err, "quick start failed", "quick start logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
