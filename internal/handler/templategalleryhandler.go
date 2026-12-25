package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// TemplateGalleryHandler GET /api/v1/templates/gallery —— 模板画廊
func TemplateGalleryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.TemplateGalleryReq
		_ = httpx.Parse(r, &req)
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.TemplateGallery(req.Category)
		if err != nil {
			WriteLogicError(w, err, "list template gallery failed", "template gallery logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
