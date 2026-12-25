package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// PlaygroundHandler POST /api/v1/inference/playground —— 在线试模型（不部署推理服务）
func PlaygroundHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PlaygroundReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Playground(req)
		if err != nil {
			WriteLogicError(w, err, "playground call failed", "playground logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
