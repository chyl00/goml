package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// DashboardCreateHandler POST /api/v1/dashboards —— 创建自定义仪表盘
func DashboardCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DashboardReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewDashboardLogic(r.Context(), svcCtx)
		d, err := l.Create(req)
		if err != nil {
			WriteLogicError(w, err, "create dashboard failed", "dashboard logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, d)
	}
}

// DashboardListHandler GET /api/v1/dashboards —— 仪表盘列表
func DashboardListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewDashboardLogic(r.Context(), svcCtx)
		items, err := l.List(limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list dashboards failed", "dashboard logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}
