// Package gateway 实现阶段 C 推理网关（OpenAI 兼容入口）：
// 统一鉴权、按 model 路由、并发限制与排队、流式 SSE 透传、TTFT/TPOT/吞吐采集。
package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"base/internal/config"
	"base/internal/metrics"
	"base/internal/model"
	"base/internal/store"
)

type semaphore struct {
	ch chan struct{}
}

// Gateway 推理网关
type Gateway struct {
	cfg     config.GatewayConfig
	st      store.Store
	stats   *Stats
	keys    []string
	limMu   sync.Mutex
	limiter map[string]*semaphore
	client  *http.Client
}

// New 创建网关（cfg 零值自动套用默认值）
func New(cfg config.GatewayConfig, st store.Store) *Gateway {
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = 120
	}
	if cfg.QueueTimeoutMs <= 0 {
		cfg.QueueTimeoutMs = 2000
	}
	if cfg.DefaultMaxConcurrency <= 0 {
		cfg.DefaultMaxConcurrency = 8
	}
	var keys []string
	for _, k := range strings.Split(cfg.APIKeys, ",") {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, k)
		}
	}
	return &Gateway{
		cfg:     cfg,
		st:      st,
		stats:   NewStats(),
		keys:    keys,
		limiter: map[string]*semaphore{},
		client:  &http.Client{},
	}
}

// Stats 返回统计器（供 /api/v1/inference/stats 与自定义 HPA 使用）
func (g *Gateway) Stats() *Stats { return g.stats }

// Traffic 返回单模型流量快照（适配 k8s.TrafficStatsProvider）
func (g *Gateway) Traffic(model string) (Snapshot, bool) {
	return g.stats.Snapshot(model)
}

func (g *Gateway) authorized(r *http.Request) bool {
	if len(g.keys) == 0 {
		return true // dev 模式不鉴权
	}
	key := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if key == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			key = strings.TrimSpace(auth[7:])
		}
	}
	if key == "" {
		return false
	}
	for _, k := range g.keys {
		if subtle.ConstantTimeCompare([]byte(key), []byte(k)) == 1 {
			return true
		}
	}
	return false
}

func writeOpenAIError(w http.ResponseWriter, status int, message, typ, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    typ,
			"code":    code,
		},
	})
}

// ModelsHandler GET /v1/models —— 聚合全部 Running 推理服务（OpenAI 兼容模型列表）
func (g *Gateway) ModelsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.authorized(r) {
			writeOpenAIError(w, http.StatusUnauthorized, "invalid api key", "authentication_error", "invalid_api_key")
			return
		}
		if g.st == nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "store unavailable", "server_error", "store_unavailable")
			return
		}
		svcs, err := g.st.ListActiveInferenceServices(r.Context())
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "list models failed: "+err.Error(), "server_error", "internal_error")
			return
		}
		data := make([]map[string]any, 0, len(svcs))
		for _, s := range svcs {
			created := s.CreatedAt.Unix()
			if created <= 0 {
				created = time.Now().Unix()
			}
			data = append(data, map[string]any{
				"id":       s.ModelName,
				"object":   "model",
				"created":  created,
				"owned_by": "mini-inference",
				"version":  s.ModelVersion,
				"engine":   s.Engine,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}
}

func (g *Gateway) acquire(modelName string, limit int) (func(), bool) {
	if limit <= 0 {
		limit = g.cfg.DefaultMaxConcurrency
	}
	g.limMu.Lock()
	sem := g.limiter[modelName]
	if sem == nil || cap(sem.ch) != limit {
		sem = &semaphore{ch: make(chan struct{}, limit)}
		g.limiter[modelName] = sem
	}
	g.limMu.Unlock()

	select {
	case sem.ch <- struct{}{}:
		return func() { <-sem.ch }, true
	default:
	}
	// 并发已满：进入有界排队，超时返回 429
	q := g.stats.QueueInc(modelName)
	metrics.SetInferenceQueueDepth(modelName, q)
	timer := time.NewTimer(time.Duration(g.cfg.QueueTimeoutMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case sem.ch <- struct{}{}:
		q = g.stats.QueueDec(modelName)
		metrics.SetInferenceQueueDepth(modelName, q)
		return func() { <-sem.ch }, true
	case <-timer.C:
		q = g.stats.QueueDec(modelName)
		metrics.SetInferenceQueueDepth(modelName, q)
		return nil, false
	}
}

func estimatePromptTokens(payload map[string]any) int {
	b, err := json.Marshal(payload["messages"])
	if err != nil {
		return 0
	}
	n := len(b) / 4
	if n < 1 {
		n = 1
	}
	return n
}

// ChatCompletionsHandler POST /v1/chat/completions —— 路由到目标模型并透传（含 SSE 流式）
func (g *Gateway) ChatCompletionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.authorized(r) {
			writeOpenAIError(w, http.StatusUnauthorized, "invalid api key", "authentication_error", "invalid_api_key")
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "read body failed", "invalid_request_error", "invalid_body")
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid json body", "invalid_request_error", "invalid_json")
			return
		}
		modelName, _ := payload["model"].(string)
		stream, _ := payload["stream"].(bool)
		if modelName == "" {
			writeOpenAIError(w, http.StatusBadRequest, "model is required", "invalid_request_error", "missing_model")
			return
		}

		start := time.Now()
		rec := &model.InferenceRequestLog{
			RequestID: fmt.Sprintf("req-%d", time.Now().UnixNano()),
			Model:     modelName,
			Stream:    stream,
			ClientIP:  clientIP(r),
		}
		began := false
		finish := func() {
			rec.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
			metrics.ObserveInferenceRequest(rec.Model, rec.Status, rec.LatencyMs/1000,
				rec.TTFTMs/1000, rec.TPOTMs/1000, rec.PromptTokens, rec.CompletionTokens, rec.Stream)
			if began {
				inflight := g.stats.Finish(rec.Model, rec.LatencyMs, rec.TTFTMs, rec.TPOTMs, rec.Status, rec.PromptTokens, rec.CompletionTokens)
				metrics.SetInferenceInflight(rec.Model, inflight)
			}
			if g.st != nil {
				cp := *rec
				go func(l model.InferenceRequestLog) {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					if err := g.st.LogInferenceRequest(ctx, &l); err != nil {
						log.Printf("gateway: log request %s: %v", l.RequestID, err)
					}
				}(cp)
			}
		}

		if g.st == nil {
			rec.Status = http.StatusServiceUnavailable
			writeOpenAIError(w, rec.Status, "store unavailable", "server_error", "store_unavailable")
			finish()
			return
		}
		svc, err := g.st.GetInferenceServiceByModel(r.Context(), modelName)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				rec.Status = http.StatusNotFound
				rec.Error = "model not found"
				writeOpenAIError(w, rec.Status, fmt.Sprintf("model %q not found", modelName), "invalid_request_error", "model_not_found")
			} else {
				rec.Status = http.StatusInternalServerError
				rec.Error = err.Error()
				writeOpenAIError(w, rec.Status, "lookup model failed", "server_error", "internal_error")
			}
			finish()
			return
		}
		rec.ServiceID = svc.ID
		if svc.Phase != model.InferencePhaseRunning || svc.Endpoint == "" {
			rec.Status = http.StatusServiceUnavailable
			rec.Error = fmt.Sprintf("service phase=%s", svc.Phase)
			writeOpenAIError(w, rec.Status,
				fmt.Sprintf("model %q is not ready (phase=%s)", modelName, svc.Phase),
				"server_error", "model_not_ready")
			finish()
			return
		}

		limit := svc.MaxConcurrency
		if limit <= 0 {
			limit = g.cfg.DefaultMaxConcurrency
		}
		release, ok := g.acquire(modelName, limit)
		if !ok {
			rec.Status = http.StatusTooManyRequests
			rec.Error = "concurrency limit exceeded"
			w.Header().Set("Retry-After", "1")
			writeOpenAIError(w, rec.Status, fmt.Sprintf("concurrency limit (%d) exceeded for model %q", limit, modelName),
				"rate_limit_error", "concurrency_limit_exceeded")
			finish()
			return
		}
		defer release()

		inflight := g.stats.Begin(modelName)
		began = true
		metrics.SetInferenceInflight(modelName, inflight)
		w.Header().Set("X-Request-Id", rec.RequestID)

		// 流式请求注入 stream_options.include_usage，便于采集精确 token 用量
		if stream {
			opts, _ := payload["stream_options"].(map[string]any)
			if opts == nil {
				opts = map[string]any{}
			}
			if _, exists := opts["include_usage"]; !exists {
				opts["include_usage"] = true
				payload["stream_options"] = opts
			}
		}
		forwardBody, err := json.Marshal(payload)
		if err != nil {
			rec.Status = http.StatusBadRequest
			writeOpenAIError(w, rec.Status, "marshal request failed", "invalid_request_error", "invalid_body")
			finish()
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(g.cfg.TimeoutSeconds)*time.Second)
		defer cancel()
		upstreamURL := strings.TrimRight(svc.Endpoint, "/") + "/v1/chat/completions"
		upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(forwardBody))
		if err != nil {
			rec.Status = http.StatusInternalServerError
			writeOpenAIError(w, rec.Status, "build upstream request failed", "server_error", "internal_error")
			finish()
			return
		}
		upReq.Header.Set("Content-Type", "application/json")
		if stream {
			upReq.Header.Set("Accept", "text/event-stream")
		}
		resp, err := g.client.Do(upReq)
		if err != nil {
			if errors.Is(r.Context().Err(), context.Canceled) {
				rec.Status = 499
				rec.Error = "client canceled"
			} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				rec.Status = http.StatusGatewayTimeout
				rec.Error = "upstream timeout"
				writeOpenAIError(w, rec.Status, "inference timeout", "server_error", "timeout")
			} else {
				rec.Status = http.StatusBadGateway
				rec.Error = err.Error()
				writeOpenAIError(w, rec.Status, "upstream unreachable: "+err.Error(), "server_error", "upstream_error")
			}
			finish()
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 400 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			rec.Status = resp.StatusCode
			rec.Error = strings.TrimSpace(string(body))
			if len(rec.Error) > 300 {
				rec.Error = rec.Error[:300]
			}
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			} else {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(body)
			finish()
			return
		}

		// ---- 流式 SSE 透传 + TTFT/TPOT 采集 ----
		if stream {
			ct := resp.Header.Get("Content-Type")
			if ct == "" {
				ct = "text/event-stream"
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			if flusher != nil {
				flusher.Flush()
			}
			rec.Status = http.StatusOK
			reader := bufio.NewReader(resp.Body)
			var firstToken, lastToken time.Time
			chunkTokens := 0
			var usagePrompt, usageCompletion int
			var streamErr error
			for {
				line, readErr := reader.ReadString('\n')
				if len(line) > 0 {
					if _, werr := io.WriteString(w, line); werr != nil {
						streamErr = werr
						if errors.Is(r.Context().Err(), context.Canceled) {
							rec.Status = 499
							rec.Error = "client disconnected"
						}
						break
					}
					if flusher != nil {
						flusher.Flush()
					}
					trimmed := strings.TrimSpace(line)
					if strings.HasPrefix(trimmed, "data:") {
						data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
						if data == "[DONE]" {
							break
						}
						var chunk struct {
							Choices []struct {
								Delta struct {
									Content          string `json:"content"`
									ReasoningContent string `json:"reasoning_content"`
								} `json:"delta"`
							} `json:"choices"`
							Usage *struct {
								PromptTokens     int `json:"prompt_tokens"`
								CompletionTokens int `json:"completion_tokens"`
							} `json:"usage"`
						}
						if json.Unmarshal([]byte(data), &chunk) == nil {
							hasContent := false
							for _, c := range chunk.Choices {
								if c.Delta.Content != "" || c.Delta.ReasoningContent != "" {
									hasContent = true
									break
								}
							}
							if hasContent {
								now := time.Now()
								if firstToken.IsZero() {
									firstToken = now
								}
								lastToken = now
								chunkTokens++
							}
							if chunk.Usage != nil {
								usagePrompt = chunk.Usage.PromptTokens
								usageCompletion = chunk.Usage.CompletionTokens
							}
						}
					}
				}
				if readErr != nil {
					if !errors.Is(readErr, io.EOF) && streamErr == nil {
						streamErr = readErr
						rec.Error = readErr.Error()
					}
					break
				}
			}
			rec.PromptTokens = usagePrompt
			if rec.PromptTokens == 0 {
				rec.PromptTokens = estimatePromptTokens(payload)
			}
			rec.CompletionTokens = usageCompletion
			if rec.CompletionTokens == 0 {
				rec.CompletionTokens = chunkTokens
			}
			if !firstToken.IsZero() {
				rec.TTFTMs = float64(firstToken.Sub(start).Microseconds()) / 1000.0
				if rec.CompletionTokens > 1 && lastToken.After(firstToken) {
					rec.TPOTMs = float64(lastToken.Sub(firstToken).Microseconds()) / 1000.0 / float64(rec.CompletionTokens-1)
				}
			}
			_ = streamErr
			finish()
			return
		}

		// ---- 非流式响应 ----
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			rec.Status = http.StatusBadGateway
			rec.Error = err.Error()
			writeOpenAIError(w, rec.Status, "read upstream response failed", "server_error", "upstream_error")
			finish()
			return
		}
		rec.Status = resp.StatusCode
		rec.PromptTokens = estimatePromptTokens(payload)
		var parsed struct {
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.Usage != nil {
			rec.PromptTokens = parsed.Usage.PromptTokens
			rec.CompletionTokens = parsed.Usage.CompletionTokens
		}
		ct := resp.Header.Get("Content-Type")
		if ct == "" {
			ct = "application/json"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
		finish()
	}
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := splitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func splitHostPort(addr string) (string, string, error) {
	idx := strings.LastIndexByte(addr, ':')
	if idx < 0 {
		return addr, "", fmt.Errorf("no port")
	}
	return addr[:idx], addr[idx+1:], nil
}
