package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// ModelCompareHandler GET /api/v1/models/:name/versions/compare?v1=&v2= —— 模型版本对比
func ModelCompareHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := pathvar.Vars(r)["name"]
		var req types.ModelVersionCompareReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid query params")
			return
		}
		l := logic.NewModelLogic(r.Context(), svcCtx)
		resp, err := l.CompareVersions(name, req.V1, req.V2)
		if err != nil {
			WriteLogicError(w, err, "compare model versions failed", "model logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
