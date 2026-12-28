package handler

import (
	"net/http"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
)

// FormOptionsHandler GET /api/v1/form-options —— 表单全局选项目录（枚举/默认镜像/可见资源候选维度）
func FormOptionsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewFormOptionsLogic(r.Context(), svcCtx)
		resp, err := l.Get()
		if err != nil {
			WriteLogicError(w, err, "load form options failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
