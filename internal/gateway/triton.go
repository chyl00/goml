package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/metrics"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/util"
)

// Triton / KServe v2 协议入口：复用平台 API Key 鉴权、配额与 InferenceService 路由。
// 上游对接 training/model_server.py 或 Triton Inference Server 的 /v2/models/<model>/infer。

func writeTritonError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

type tritonModelMetadata struct {
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
	Platform string   `json:"platform"`
	Inputs   []any    `json:"inputs"`
	Outputs  []any    `json:"outputs"`
}

// TritonHealthHandler 处理 GET /v2/health/live 与 /v2/health/ready。
// 健康探针不要求 API Key（与 K8s/网关探针语义一致）；ready 在存储不可达时返回 503。
func (g *Gateway) TritonHealthHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeTritonError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
			return
		}
		if strings.HasSuffix(r.URL.Path, "/ready") && g.st != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if _, err := g.st.ListActiveInferenceServices(ctx); err != nil {
				writeTritonError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "metadata store unavailable")
				return
			}
		}
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "OK")
	}
}

// TritonModelsHandler 处理 GET /v2/models：合并本地在线推理服务与网关模型目录。
func (g *Gateway) TritonModelsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ident, status, msg := g.authenticate(r)
		if status != 0 {
			writeTritonError(w, status, "UNAUTHENTICATED", msg)
			return
		}
		if r.Method != http.MethodGet {
			writeTritonError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
			return
		}
		if !ident.AllowsScope(ports.ScopeModelsList) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "api key missing required scope "+ports.ScopeModelsList)
			return
		}
		if !ident.AllowsProject(ident.Project) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "project not allowed for this api key")
			return
		}
		seen := map[string]bool{}
		models := make([]tritonModelMetadata, 0)
		if g.st != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			svcs, err := g.st.ListActiveInferenceServices(ctx)
			cancel()
			if err != nil {
				writeTritonError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "metadata store unavailable")
				return
			}
			for _, svc := range svcs {
				if svc == nil || svc.ModelName == "" || seen[svc.ModelName] || !ident.AllowsModel(svc.ModelName) {
					continue
				}
				seen[svc.ModelName] = true
				version := svc.ModelVersion
				versions := []string{}
				if version != "" {
					versions = []string{version}
				}
				platform := svc.Engine
				if platform == "" {
					platform = "openai-compatible"
				}
				models = append(models, tritonModelMetadata{
					Name: svc.ModelName, Versions: versions, Platform: platform,
					Inputs: []any{}, Outputs: []any{},
				})
			}
		}
		for _, item := range g.registry.ModelInfos() {
			if item.Alias == "" || seen[item.Alias] || !ident.AllowsModel(item.Alias) {
				continue
			}
			seen[item.Alias] = true
			models = append(models, tritonModelMetadata{
				Name: item.Alias, Versions: []string{"latest"}, Platform: "openai-compatible",
				Inputs: []any{}, Outputs: []any{},
			})
		}
		sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
		writeJSON(w, http.StatusOK, map[string]any{"models": models})
	}
}

func tritonUpstreamBase(endpoint string) string {
	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	for _, suffix := range []string{"/v1", "/v2"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	return strings.TrimRight(base, "/")
}

func tritonSyntheticConfig(name, version, engine string) map[string]any {
	if engine == "" {
		engine = "openai-compatible"
	}
	return map[string]any{
		"name":           name,
		"platform":       engine,
		"backend":        engine,
		"max_batch_size": 0,
		"input":          []any{},
		"output":         []any{},
		"version_policy": map[string]any{
			"specific": map[string]any{"versions": []string{version}},
		},
	}
}

// TritonModelConfigHandler 处理 GET /v2/models/:model/config：
// 优先代理到本地推理服务读取真实张量配置，失败时回退到由 InferenceService 生成的协议配置。
func (g *Gateway) TritonModelConfigHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ident, status, msg := g.authenticate(r)
		if status != 0 {
			writeTritonError(w, status, "UNAUTHENTICATED", msg)
			return
		}
		if r.Method != http.MethodGet {
			writeTritonError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
			return
		}
		if !ident.AllowsScope(ports.ScopeModelsList) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "api key missing required scope "+ports.ScopeModelsList)
			return
		}
		if !ident.AllowsProject(ident.Project) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "project not allowed for this api key")
			return
		}
		modelName := strings.TrimSpace(pathvar.Vars(r)["model"])
		if modelName == "" {
			writeTritonError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "model path parameter is required")
			return
		}
		if !ident.AllowsModel(modelName) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "model not allowed for this api key")
			return
		}
		svc, found, err := g.lookupLocalService(r.Context(), modelName)
		if err != nil {
			writeTritonError(w, http.StatusInternalServerError, "INTERNAL", "lookup inference service failed")
			return
		}
		if found && svc != nil && strings.TrimSpace(svc.Endpoint) != "" {
			base := tritonUpstreamBase(svc.Endpoint)
			upstreamURL := base + "/v2/models/" + url.PathEscape(modelName) + "/config"
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL, nil)
			if reqErr == nil {
				resp, doErr := g.client.Do(req)
				if doErr == nil {
					body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
					_ = resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 && len(body) > 0 {
						ct := resp.Header.Get("Content-Type")
						if ct == "" {
							ct = "application/json"
						}
						w.Header().Set("Content-Type", ct)
						w.WriteHeader(resp.StatusCode)
						_, _ = w.Write(body)
						return
					}
				}
			}
		}
		if found && svc != nil {
			writeJSON(w, http.StatusOK, tritonSyntheticConfig(svc.ModelName, svc.ModelVersion, svc.Engine))
			return
		}
		known := false
		for _, item := range g.registry.ModelInfos() {
			if item.Alias == modelName {
				known = true
				break
			}
		}
		if !known {
			writeTritonError(w, http.StatusNotFound, "NOT_FOUND", fmt.Sprintf("model %q not found", modelName))
			return
		}
		writeJSON(w, http.StatusOK, tritonSyntheticConfig(modelName, "latest", "openai-compatible"))
	}
}

// TritonInferHandler 处理 POST /v2/models/:model/infer 与
// POST /v2/models/:model/versions/:version/infer，将 KServe v2 请求转发给本地推理服务。
func (g *Gateway) TritonInferHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ident, authStatus, authMsg := g.authenticate(r)
		if authStatus != 0 {
			writeTritonError(w, authStatus, "UNAUTHENTICATED", authMsg)
			return
		}
		if r.Method != http.MethodPost {
			writeTritonError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
			return
		}
		vars := pathvar.Vars(r)
		modelName := strings.TrimSpace(vars["model"])
		version := strings.TrimSpace(vars["version"])
		if modelName == "" {
			writeTritonError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "model path parameter is required")
			return
		}
		if !ident.AllowsScope(ports.ScopeInferenceInvoke) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "api key missing required scope "+ports.ScopeInferenceInvoke)
			return
		}
		if !ident.AllowsProject(ident.Project) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "project not allowed for this api key")
			return
		}
		if !ident.AllowsModel(modelName) {
			writeTritonError(w, http.StatusForbidden, "PERMISSION_DENIED", "model not allowed for this api key")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			writeTritonError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "read request body failed")
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			writeTritonError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "invalid JSON body")
			return
		}
		if _, ok := payload["inputs"]; !ok {
			writeTritonError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "inputs is required")
			return
		}

		reqID := util.NewRequestID("triton")
		rec := &model.InferenceRequestLog{
			RequestID: reqID, Model: modelName, ClientIP: clientIP(r),
			APIKeyID: ident.APIKeyID, Project: ident.Project,
		}
		start := time.Now()
		startedReq := false
		var finishOnce bool
		finish := func() {
			if finishOnce {
				return
			}
			finishOnce = true
			latency := time.Since(start)
			rec.LatencyMs = float64(latency.Microseconds()) / 1000
			metrics.ObserveInferenceRequest(rec.Model, rec.Status, latency.Seconds(), 0, 0, 0, 0, false)
			if startedReq {
				g.quota.Record(rec.APIKeyID, 0, 0, 0, time.Now())
			}
			if g.st != nil {
				logCopy := *rec
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					if err := g.st.LogInferenceRequest(ctx, &logCopy); err != nil {
						fmt.Printf("gateway: log triton request failed: %v\n", err)
					}
				}()
			}
		}
		defer finish()

		svc, found, lookupErr := g.lookupLocalService(r.Context(), modelName)
		if lookupErr != nil {
			rec.Status = http.StatusInternalServerError
			rec.Error = "lookup inference service failed"
			writeTritonError(w, rec.Status, "INTERNAL", rec.Error)
			return
		}
		if !found || svc == nil {
			known := false
			for _, item := range g.registry.ModelInfos() {
				if item.Alias == modelName {
					known = true
					break
				}
			}
			if known {
				rec.Status = http.StatusNotImplemented
				rec.Error = "model is not backed by a Triton-compatible InferenceService"
				writeTritonError(w, rec.Status, "UNSUPPORTED", rec.Error)
				return
			}
			rec.Status = http.StatusNotFound
			rec.Error = "model not found"
			writeTritonError(w, rec.Status, "NOT_FOUND", fmt.Sprintf("model %q not found", modelName))
			return
		}
		if svc.Phase != model.InferencePhaseRunning || strings.TrimSpace(svc.Endpoint) == "" {
			rec.Status = http.StatusServiceUnavailable
			rec.Error = "inference service not ready"
			writeTritonError(w, rec.Status, "SERVICE_UNAVAILABLE", rec.Error)
			return
		}
		if status, msg := g.quota.AllowRequest(ident.APIKeyID, ident, time.Now()); status != 0 {
			rec.Status = status
			rec.Error = msg
			w.Header().Set("Retry-After", "1")
			writeTritonError(w, status, "RESOURCE_EXHAUSTED", msg)
			return
		}
		startedReq = true
		limit := g.cfg.DefaultMaxConcurrency
		if svc.MaxConcurrency > 0 {
			limit = svc.MaxConcurrency
		}
		release, ok := g.acquire(r.Context(), modelName, limit)
		if !ok {
			rec.Status = http.StatusTooManyRequests
			rec.Error = "too many concurrent requests"
			w.Header().Set("Retry-After", "1")
			writeTritonError(w, rec.Status, "RESOURCE_EXHAUSTED", rec.Error)
			return
		}
		defer release()

		rec.Provider = "local"
		rec.ModelVersion = svc.ModelVersion
		rec.ServiceID = svc.ID
		if version != "" && svc.ModelVersion != "" && version != svc.ModelVersion {
			rec.Status = http.StatusNotFound
			rec.Error = "model version not found"
			writeTritonError(w, rec.Status, "NOT_FOUND", fmt.Sprintf("model %q version %q not found", modelName, version))
			return
		}
		base := tritonUpstreamBase(svc.Endpoint)
		upstreamURL := base + "/v2/models/" + url.PathEscape(modelName)
		if version != "" {
			upstreamURL += "/versions/" + url.PathEscape(version)
		}
		upstreamURL += "/infer"

		timeout := time.Duration(g.cfg.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = 60 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, strings.NewReader(string(body)))
		if reqErr != nil {
			rec.Status = http.StatusBadGateway
			rec.Error = "invalid upstream endpoint"
			writeTritonError(w, rec.Status, "UPSTREAM_ERROR", rec.Error)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := g.client.Do(req)
		if doErr != nil {
			rec.Status = http.StatusBadGateway
			if ctx.Err() == context.DeadlineExceeded {
				rec.Status = http.StatusGatewayTimeout
			}
			rec.Error = "upstream inference request failed"
			writeTritonError(w, rec.Status, "UPSTREAM_ERROR", rec.Error)
			return
		}
		defer resp.Body.Close()
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if readErr != nil {
			rec.Status = http.StatusBadGateway
			rec.Error = "read upstream response failed"
			writeTritonError(w, rec.Status, "UPSTREAM_ERROR", rec.Error)
			return
		}
		rec.Status = resp.StatusCode
		if resp.StatusCode >= 400 {
			rec.Error = fmt.Sprintf("upstream status %d", resp.StatusCode)
			writeTritonError(w, resp.StatusCode, "UPSTREAM_ERROR", rec.Error)
			return
		}
		contentType := resp.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/json"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("X-Model-Version", svc.ModelVersion)
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(respBody)
	}
}
