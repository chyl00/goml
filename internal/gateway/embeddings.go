package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"base/internal/metrics"
	"base/internal/model"
	"base/internal/provider"
	"base/internal/util"
)

// upstreamEmbeddingsURL 在 provider.BaseURL 基础上拼接 OpenAI 兼容 /embeddings 路径。
func upstreamEmbeddingsURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/v1") || strings.HasSuffix(base, "/v2") ||
		strings.HasSuffix(base, "/v3") || strings.HasSuffix(base, "/v4") ||
		strings.Contains(base, "/api/v3") {
		return base + "/embeddings"
	}
	return base + "/v1/embeddings"
}

func (g *Gateway) sendUpstreamEmbeddings(ctx context.Context, route provider.Route, basePayload map[string]any, modelName string) (*http.Response, error) {
	payload := cloneMap(basePayload)
	if route.UpstreamModel != "" {
		payload["model"] = route.UpstreamModel
	} else {
		payload["model"] = modelName
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal upstream embeddings payload: %w", err)
	}
	url := upstreamEmbeddingsURL(route.BaseURL)
	if url == "" {
		return nil, fmt.Errorf("upstream base url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if route.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+route.APIKey)
	}
	for k, v := range route.Headers {
		req.Header.Set(k, v)
	}
	return g.client.Do(req)
}

func validEmbeddingInput(v any) bool {
	switch input := v.(type) {
	case string:
		return strings.TrimSpace(input) != ""
	case []any:
		if len(input) == 0 {
			return false
		}
		for _, item := range input {
			switch x := item.(type) {
			case string:
				if strings.TrimSpace(x) == "" {
					return false
				}
			case []any:
				if len(x) == 0 {
					return false
				}
			default:
				return false
			}
		}
		return true
	default:
		return false
	}
}

// EmbeddingsHandler POST /v1/embeddings
// 复用网关 API Key 鉴权/Scope/模型白名单/模型 RPM/配额/并发/熔断/重试/成本统计，
// 对齐 OpenAI、百炼与 vLLM 的 Embeddings API 契约（text-embedding / pooling 模型）。
func (g *Gateway) EmbeddingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prelude, ok := g.readOpenAIRequest(w, r)
		if !ok {
			return
		}
		ident, payload, modelName := prelude.ident, prelude.payload, prelude.modelName
		if !validEmbeddingInput(payload["input"]) {
			writeOpenAIError(w, http.StatusBadRequest, "input is required and must be a non-empty string or string array", "invalid_request_error", "invalid_input")
			return
		}

		reqID := util.NewRequestID("req")
		rec := &model.InferenceRequestLog{
			RequestID: reqID,
			Model:     modelName,
			ClientIP:  clientIP(r),
			APIKeyID:  ident.APIKeyID,
			Project:   ident.Project,
		}
		rec.PromptLength = len(fmt.Sprint(payload["input"]))
		start := time.Now()
		began := false
		startedReq := false
		var finishOnce sync.Once
		finish := func() {
			finishOnce.Do(func() {
				latency := time.Since(start)
				rec.LatencyMs = float64(latency.Microseconds()) / 1000
				latencySec := latency.Seconds()
				metrics.ObserveInferenceRequest(rec.Model, rec.Status, latencySec, 0, 0, rec.PromptTokens, 0, false)
				if rec.Provider != "" {
					metrics.ObserveInferenceProvider(rec.Provider, rec.Model, rec.ModelVersion, strconv.Itoa(rec.Status), false,
						latencySec, rec.PromptTokens, 0, 0, rec.TotalCost)
				}
				if began {
					inflight := g.stats.Finish(rec.Model, rec.LatencyMs, 0, 0, rec.Status, rec.PromptTokens, 0)
					metrics.SetInferenceInflight(rec.Model, inflight)
				}
				g.recordCanaryOutcome(rec)
				if startedReq {
					g.quota.Record(rec.APIKeyID, rec.PromptTokens, 0, rec.TotalCost, time.Now())
				}
				if g.st != nil {
					logCopy := *rec
					usage := &model.InferenceUsage{
						RequestID: rec.RequestID, Provider: rec.Provider, Model: rec.Model,
						ModelVersion: rec.ModelVersion, ServiceID: rec.ServiceID, APIKeyID: rec.APIKeyID,
						Project: rec.Project, PromptTokens: rec.PromptTokens, TotalCost: rec.TotalCost,
						LatencyMs: rec.LatencyMs, Status: rec.Status, IsCanary: rec.IsCanary, Error: rec.Error,
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						defer cancel()
						if err := g.st.LogInferenceRequest(ctx, &logCopy); err != nil {
							log.Printf("gateway: log embeddings request failed: %v", err)
						}
						if rec.Provider != "" || rec.Status == http.StatusOK {
							if err := g.st.SaveInferenceUsage(ctx, usage); err != nil {
								log.Printf("gateway: save embeddings usage failed: %v", err)
							}
						}
					}()
				}
			})
		}
		defer finish()

		routes, localSvc, notReady, resolveErr := g.resolveRoutes(r.Context(), modelName)
		if resolveErr != nil {
			rec.Status = http.StatusInternalServerError
			rec.Error = "route resolution failed"
			writeOpenAIError(w, rec.Status, rec.Error, "server_error", "internal_error")
			return
		}
		if len(routes) == 0 {
			status := http.StatusNotFound
			if notReady {
				status = http.StatusServiceUnavailable
			}
			rec.Status = status
			if notReady {
				rec.Error = "inference service not ready"
				writeOpenAIError(w, status, rec.Error, "server_error", "service_not_ready")
			} else {
				rec.Error = "model not found"
				writeOpenAIError(w, status, fmt.Sprintf("model %q not found", modelName), "invalid_request_error", "model_not_found")
			}
			return
		}
		if status, msg := g.quota.AllowRequest(ident.APIKeyID, ident, time.Now()); status != 0 {
			rec.Status = status
			rec.Error = msg
			w.Header().Set("Retry-After", "1")
			writeOpenAIError(w, status, msg, "rate_limit_error", quotaExceededCode(msg))
			return
		}
		startedReq = true

		limit := g.cfg.DefaultMaxConcurrency
		if localSvc != nil && localSvc.MaxConcurrency > 0 {
			limit = localSvc.MaxConcurrency
		}
		release, ok := g.acquire(r.Context(), modelName, limit)
		if !ok {
			rec.Status = http.StatusTooManyRequests
			rec.Error = "too many concurrent requests"
			w.Header().Set("Retry-After", "1")
			writeOpenAIError(w, rec.Status, rec.Error, "rate_limit_error", "concurrency_limit")
			return
		}
		defer release()
		began = true
		metrics.SetInferenceInflight(modelName, g.stats.Begin(modelName))
		w.Header().Set("X-Request-Id", reqID)

		ordered := g.orderRoutes(routes, r, modelName)
		if len(ordered) == 0 {
			rec.Status = http.StatusServiceUnavailable
			rec.Error = "all canary routes rolled back and no stable route"
			writeOpenAIError(w, rec.Status, rec.Error, "server_error", "providers_unavailable")
			return
		}

		var lastStatus int
		var lastErrMsg string
		attemptedAny := false
		for _, route := range ordered {
			allowed, state := g.breaker.Allow(route.Provider, modelName)
			g.updateCircuitMetric(route.Provider, modelName, state)
			if !allowed {
				lastErrMsg = "provider circuit open: " + route.Provider
				continue
			}
			attemptedAny = true
			tries := 1 + g.cfg.MaxRetries
			if tries < 1 {
				tries = 1
			}
			for try := 0; try < tries; try++ {
				if try > 0 {
					backoff := time.Duration(g.cfg.RetryBackoffMs) * time.Millisecond
					if backoff <= 0 {
						backoff = 50 * time.Millisecond
					}
					select {
					case <-time.After(backoff * time.Duration(try)):
					case <-r.Context().Done():
						g.breaker.RecordAbort(route.Provider, modelName)
						rec.Status = 499
						rec.Error = "client canceled"
						return
					}
				}
				routeCtx, cancel := context.WithTimeout(r.Context(), g.routeTimeout(route))
				resp, sendErr := g.sendUpstreamEmbeddings(routeCtx, route, payload, modelName)
				if sendErr != nil {
					cancel()
					if r.Context().Err() != nil {
						g.breaker.RecordAbort(route.Provider, modelName)
						rec.Status = 499
						rec.Error = "client canceled"
						return
					}
					st := g.breaker.RecordFailure(route.Provider, modelName)
					g.updateCircuitMetric(route.Provider, modelName, st)
					if route.Canary {
						g.recordCanaryAttempt(modelName, route.Provider, false, float64(time.Since(start).Microseconds())/1000)
					}
					lastErrMsg = "upstream request failed: " + sendErr.Error()
					if routeCtx.Err() == context.DeadlineExceeded {
						lastStatus = http.StatusGatewayTimeout
					} else {
						lastStatus = http.StatusBadGateway
					}
					continue
				}
				if resp.StatusCode >= 400 {
					detail := readUpstreamErrorSnippet(resp.Body)
					_ = resp.Body.Close()
					cancel()
					if route.Canary {
						g.recordCanaryAttempt(modelName, route.Provider, false, float64(time.Since(start).Microseconds())/1000)
					}
					if isRetryableStatus(resp.StatusCode) {
						st := g.breaker.RecordFailure(route.Provider, modelName)
						g.updateCircuitMetric(route.Provider, modelName, st)
						lastStatus = resp.StatusCode
						lastErrMsg = fmt.Sprintf("upstream status %d: %s", resp.StatusCode, detail)
						continue
					}
					rec.Status = resp.StatusCode
					rec.Error = fmt.Sprintf("upstream status %d: %s", resp.StatusCode, detail)
					log.Printf("gateway: embeddings upstream rejected model=%s provider=%s status=%d detail=%s", modelName, route.Provider, resp.StatusCode, detail)
					errType, code := openAIUpstreamError(resp.StatusCode)
					writeOpenAIError(w, resp.StatusCode, "upstream rejected the request", errType, code)
					return
				}

				respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
				_ = resp.Body.Close()
				cancel()
				if readErr != nil {
					st := g.breaker.RecordFailure(route.Provider, modelName)
					g.updateCircuitMetric(route.Provider, modelName, st)
					rec.Status = http.StatusBadGateway
					rec.Error = "read upstream response failed"
					writeOpenAIError(w, rec.Status, "read upstream response failed", "server_error", "upstream_read_error")
					return
				}
				g.breaker.RecordSuccess(route.Provider, modelName)
				g.updateCircuitMetric(route.Provider, modelName, g.breaker.State(route.Provider, modelName))
				rec.Provider = route.Provider
				rec.ModelVersion = route.ModelVersion
				rec.ServiceID = route.ServiceID
				rec.IsCanary = route.Canary
				rec.Status = http.StatusOK
				var parsed struct {
					Usage *struct {
						PromptTokens int `json:"prompt_tokens"`
						TotalTokens  int `json:"total_tokens"`
					} `json:"usage"`
				}
				if json.Unmarshal(respBody, &parsed) == nil && parsed.Usage != nil && parsed.Usage.PromptTokens > 0 {
					rec.PromptTokens = parsed.Usage.PromptTokens
				} else {
					rec.PromptTokens = estimatePromptTokens(prelude.body)
				}
				_, _, rec.TotalCost = computeCost(route, rec.PromptTokens, 0, 0)
				writeUpstreamResponseHeaders(w, rec.Provider, rec.ModelVersion, rec.IsCanary, route.ProviderType, resp.Header.Get("Content-Type"), false)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(respBody)
				return
			}
		}

		status := lastStatus
		if status == 0 {
			if !attemptedAny {
				status = http.StatusServiceUnavailable
			} else {
				status = http.StatusBadGateway
			}
		}
		rec.Status = status
		rec.Error = lastErrMsg
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "1")
		}
		errType, code := openAIUpstreamError(status)
		writeOpenAIError(w, status, "all upstream routes failed", errType, code)
	}
}
