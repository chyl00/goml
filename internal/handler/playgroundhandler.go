package handler

import (
	"log"
	"net/http"
	"strings"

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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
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

// PlaygroundStreamHandler POST /api/v1/inference/playground/stream —— SSE 流式在线试模型
// 建立上游连接前的参数/路由错误仍返回标准 JSON envelope；流开始后以 SSE error 事件通知客户端。
func PlaygroundStreamHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PlaygroundReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		if err := l.PlaygroundStream(req, w); err != nil {
			writePlaygroundStreamError(w, err)
		}
	}
}

// writePlaygroundStreamError 在 SSE 响应头写出之前把网关错误映射为统一 envelope：
// 400/422 参数错误、404 模型不存在、429 上游限流/配额不足、503 上游不可用，均返回明确中文提示。
func writePlaygroundStreamError(w http.ResponseWriter, err error) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "is required"):
		errcode.WriteError(w, errcode.ErrInvalidRequest, "请求参数不完整，请填写模型与对话内容后重试")
	case strings.Contains(msg, "not found"):
		errcode.WriteError(w, errcode.ErrNotFound, "所选模型不存在或已下线，请重新选择模型")
	case strings.Contains(msg, "(429)"):
		errcode.WriteError(w, errcode.ErrRateLimited, "请求过于频繁或模型服务额度不足，请稍后重试")
	case strings.Contains(msg, "inference service not ready"), strings.Contains(msg, "all inference providers failed"):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "模型推理服务暂时不可用，请稍后重试")
	default:
		log.Printf("playground stream failed: %v", err)
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "模型推理服务暂时不可用，请稍后重试")
	}
}
