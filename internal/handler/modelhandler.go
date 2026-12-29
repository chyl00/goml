package handler

import (
	"encoding/json"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// ---- MLflow Model Registry ----

// ModelRegisterHandler POST /api/v1/models/register —— 注册模型版本
func ModelRegisterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RegisterModelReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewModelRegistryLogic(r.Context(), svcCtx)
		resp, err := l.RegisterModel(&req)
		if err != nil {
			WriteLogicError(w, err, "register model failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// ModelListHandler GET /api/v1/models?name= —— 列出注册模型
func ModelListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewModelRegistryLogic(r.Context(), svcCtx)
		resp, err := l.ListModels(r.URL.Query().Get("name"))
		if err != nil {
			WriteLogicError(w, err, "list models failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ModelVersionsHandler GET /api/v1/models/:name/versions?stage= —— 查询模型版本
func ModelVersionsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ModelNamePath
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewModelRegistryLogic(r.Context(), svcCtx)
		resp, err := l.ListModelVersions(req.Name, r.URL.Query().Get("stage"))
		if err != nil {
			WriteLogicError(w, err, "list model versions failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ModelTransitionStageHandler POST /api/v1/models/:name/versions/:version/stage —— 模型版本生命周期流转
func ModelTransitionStageHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 路径参数直接从 go-zero pathvar 取：httpx.Parse 会同时尝试解析 body，与手动读 JSON 冲突
		vars := pathvar.Vars(r)
		name, version := vars["name"], vars["version"]
		var body types.TransitionStageBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewModelRegistryLogic(r.Context(), svcCtx)
		resp, err := l.TransitionStage(name, version, &body)
		if err != nil {
			WriteLogicError(w, err, "transition model stage failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
