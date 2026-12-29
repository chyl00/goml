package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// FavoriteAddHandler POST /api/v1/favorites —— 添加收藏
func FavoriteAddHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.FavoriteReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewFavoriteLogic(r.Context(), svcCtx)
		resp, err := l.Add(req)
		if err != nil {
			WriteLogicError(w, err, "add favorite failed", "favorite logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// FavoriteListHandler GET /api/v1/favorites —— 收藏列表
func FavoriteListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewFavoriteLogic(r.Context(), svcCtx)
		items, err := l.List(limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list favorites failed", "favorite logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// FavoriteDeleteHandler DELETE /api/v1/favorites/:id —— 删除收藏
func FavoriteDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewFavoriteLogic(r.Context(), svcCtx)
		if err := l.Delete(id); err != nil {
			WriteLogicError(w, err, "delete favorite failed", "favorite logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}
