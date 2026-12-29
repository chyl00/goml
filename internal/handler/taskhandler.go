// Package handler 是 go-zero 的 handler 层：薄壳，只做参数绑定 + 调 logic + 统一错误处理。
// 签名遵循 go-zero 标准：func(svcCtx *svc.ServiceContext) http.HandlerFunc
// 设计：handler 不碰 store/k8s/queue——全部通过 logic 层（logic 层拿 svcCtx）。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"errors"   // errors.Is：区分 ErrNotFound 与其他错误
	"log"      // 服务端日志（出错时记上下文）
	"net/http" // HTTP 常量与 ResponseWriter
	"strconv"  // strconv.Atoi：query 参数 limit 转 int
	"strings"  // SSE 按行拆帧
	"time"     // 审计日志时间范围参数解析

	"github.com/zeromicro/go-zero/rest/httpx" // go-zero HTTP 工具（httpx.Parse）

	"base/internal/domainerr" // 领域哨兵错误：ErrNotFound
	"base/internal/errcode"   // 统一错误码枚举与响应
	"base/internal/logic"     // 业务逻辑层
	"base/internal/svc"       // 依赖容器
	"base/internal/types"     // HTTP 契约
)

// TaskSubmitHandler POST /api/v1/tasks —— 幂等提交
// 签名：func(svcCtx) http.HandlerFunc（go-zero 约定）
func TaskSubmitHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SubmitReq
		// httpx.ParseJsonBody 自动解析 JSON body 到 req（go-zero 工具函数）
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}

		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, status, err := l.Submit(&req)
		if err != nil {
			errcode.WriteError(w, mapHTTPStatusToErrCode(status), err.Error())
			return
		}
		errcode.WriteOK(w, status, resp)
	}
}

// mapHTTPStatusToErrCode 把 logic 返回的 HTTP status 映射到错误码枚举
// 用于 Submit 等返回动态 status 的场景（422 校验失败 / 500 内部错误）
func mapHTTPStatusToErrCode(status int) errcode.ErrCode {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return errcode.ErrInvalidRequest
	case http.StatusNotFound:
		return errcode.ErrNotFound
	case http.StatusConflict:
		return errcode.ErrConflict
	case http.StatusTooManyRequests:
		return errcode.ErrRateLimited
	case http.StatusServiceUnavailable:
		return errcode.ErrServiceUnavailable
	default:
		return errcode.ErrInternal
	}
}

// TaskGetHandler GET /api/v1/tasks/:id —— 查详情
func TaskGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		// httpx.Parse 自动解析路径参数（path tag）
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}

		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.GetTask(req.ID)
		if err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "task not found")
				return
			}
			log.Printf("get task %s: %v", req.ID, err)
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TaskListHandler GET /api/v1/tasks —— 列表
func TaskListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// go-zero 对 query 参数的处理：直接从 r.URL.Query() 取，手动传入
		q := r.URL.Query()
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.ListTasks(q.Get("phase"), q.Get("limit"), q.Get("offset"), q.Get("labels"))
		if err != nil {
			log.Printf("list tasks: %v", err)
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TaskCancelHandler POST /api/v1/tasks/:id/cancel —— 幂等取消
func TaskCancelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CancelReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}

		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.CancelTask(req.ID)
		if err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "task not found")
				return
			}
			log.Printf("cancel task %s: %v", req.ID, err)
			errcode.WriteError(w, errcode.ErrInternal, "cancel failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// StatsHandler GET /api/v1/stats —— 平台统计
func StatsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.Stats()
		if err != nil {
			log.Printf("stats: %v", err)
			errcode.WriteError(w, errcode.ErrInternal, "stats failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ---- Cron 定时任务（第一梯队-1）----

// CronCreateHandler POST /api/v1/cron —— 创建定时任务
func CronCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CronJobReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.CreateCron(&req)
		if err != nil {
			WriteLogicError(w, err, "create cron failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// CronListHandler GET /api/v1/cron —— 列出定时任务
func CronListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.ListCron()
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// CronGetHandler GET /api/v1/cron/:id —— 查定时任务详情
func CronGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.GetCron(req.ID)
		if err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "cron job not found")
				return
			}
			WriteLogicError(w, err, "get cron failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// CronDeleteHandler DELETE /api/v1/cron/:id —— 删除定时任务
func CronDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		if err := l.DeleteCron(req.ID); err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "cron job not found")
				return
			}
			WriteLogicError(w, err, "delete cron failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// ---- 任务模板（第一梯队-2）----

// TemplateCreateHandler POST /api/v1/templates —— 创建模板
func TemplateCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.TemplateReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.CreateTemplate(&req)
		if err != nil {
			WriteLogicError(w, err, "create template failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// TemplateListHandler GET /api/v1/templates —— 列出模板
func TemplateListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.ListTemplate()
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TemplateGetHandler GET /api/v1/templates/:id —— 查模板详情
func TemplateGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.GetTemplate(req.ID)
		if err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "template not found")
				return
			}
			WriteLogicError(w, err, "get template failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TemplateDeleteHandler DELETE /api/v1/templates/:id —— 删除模板
func TemplateDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		if err := l.DeleteTemplate(req.ID); err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "template not found")
				return
			}
			WriteLogicError(w, err, "delete template failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// ---- 任务日志流（第一梯队-5）----

// TaskLogsHandler GET /api/v1/tasks/:id/logs —— 流式查看任务日志
func TaskLogsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		// 预检任务存在/已下发/K8s 可用，返回 K8s Job 名（不直接访问 Store/K8s）
		jobName, err := l.ResolveLogJob(req.ID)
		if err != nil {
			switch {
			case errors.Is(err, domainerr.ErrNotFound):
				errcode.WriteError(w, errcode.ErrNotFound, "task not found")
			case errors.Is(err, logic.ErrTaskNotDispatched):
				errcode.WriteError(w, errcode.ErrInvalidRequest, "task has no k8s job (not dispatched)")
			case errors.Is(err, logic.ErrK8sUnavailable):
				errcode.WriteError(w, errcode.ErrServiceUnavailable, "k8s not connected")
			case errors.Is(err, logic.ErrForbidden):
				errcode.WriteError(w, errcode.ErrForbidden, err.Error())
			default:
				errcode.WriteError(w, errcode.ErrInternal, "internal error")
			}
			return
		}
		// 设置 SSE 头
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		// 日志按标准 SSE 帧封装（data: <单行 JSON>\n\n），前端按事件帧解析
		fw := &sseFrameWriter{ResponseWriter: w}
		// 调 K8s API 流式获取日志
		if err := l.StreamLogs(jobName, fw); err != nil {
			log.Printf("stream logs %s: %v", req.ID, err)
			// 头已发出，不能再写 JSON envelope —— 以 SSE 错误事件通知客户端
			// 注意：fw.Write 会自动加 "data: " 前缀，这里只传 JSON 本体，避免双重前缀
			_, _ = fw.Write([]byte(`{"error":"logs unavailable"}`))
			fw.Flush()
			return
		}
	}
}

// sseFrameWriter 将原始字节流封装为标准 SSE 事件帧（data: <line>\n\n），并透传 Flush。
// 修复审计 P1-1：
//   - 实现 http.Flusher（底层被 metrics.statusRecorder 包裹时仍可实时刷出）；
//   - 实现 Unwrap 支持 http.ResponseController；
//   - 按行拆帧，避免 k8s StreamLogs 的 4KB 块内含裸换行破坏 SSE 协议；
//   - Write 返回原始 p 的长度（io.Writer 契约），即使为了拆帧多写了字节。
type sseFrameWriter struct {
	http.ResponseWriter
}

func (s *sseFrameWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 供 http.ResponseController 访问底层 ResponseWriter。
func (s *sseFrameWriter) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

func (s *sseFrameWriter) Write(p []byte) (int, error) {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		defer f.Flush()
	}
	text := strings.TrimRight(string(p), "\r\n")
	if text == "" {
		return len(p), nil
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if _, err := s.ResponseWriter.Write([]byte("data: ")); err != nil {
			return 0, err
		}
		if _, err := s.ResponseWriter.Write([]byte(line)); err != nil {
			return 0, err
		}
		if _, err := s.ResponseWriter.Write([]byte("\n\n")); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// ---- 审计日志（第三梯队-15，对标 CloudTrail）----

// AuditListHandler GET /api/v1/audit —— 查询审计日志
func AuditListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		parseTime := func(v string) (*time.Time, bool) {
			if v == "" {
				return nil, true
			}
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return nil, false
			}
			return &t, true
		}
		from, ok := parseTime(q.Get("from"))
		if !ok {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid from time, expect RFC3339")
			return
		}
		to, ok := parseTime(q.Get("to"))
		if !ok {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid to time, expect RFC3339")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.ListAuditLogs(q.Get("resource"), q.Get("resourceId"), q.Get("actor"), q.Get("action"), from, to, limit)
		if err != nil {
			log.Printf("list audit logs: %v", err)
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ---- DAG 可视化（第三梯队-14，对标 Argo Workflows DAG）----

// DAGHandler GET /api/v1/tasks/:id/dag —— 获取任务依赖 DAG 图
func DAGHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.GetDAG(req.ID)
		if err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "task not found")
				return
			}
			log.Printf("get dag %s: %v", req.ID, err)
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ---- 多集群（第三梯队-11，对标 K8s Federation）----

// ClusterCreateHandler POST /api/v1/clusters —— 注册集群
func ClusterCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ClusterReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.CreateCluster(&req)
		if err != nil {
			WriteLogicError(w, err, "create cluster failed", "task logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// ClusterListHandler GET /api/v1/clusters —— 列出集群
func ClusterListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		resp, err := l.ListClusters()
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "internal error")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ClusterDeleteHandler DELETE /api/v1/clusters/:id —— 删除集群
func ClusterDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTaskLogic(r.Context(), svcCtx)
		if err := l.DeleteCluster(req.ID); err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "delete failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}
