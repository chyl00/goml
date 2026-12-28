package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// upstreamCompletionsURL 在 provider.BaseURL 基础上拼接 OpenAI 兼容 /completions 路径，
// 兼容 base 已带 /v1、/v2 或直接是根地址的本地 InferenceService endpoint。
func upstreamCompletionsURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/v1") || strings.HasSuffix(base, "/v2") ||
		strings.HasSuffix(base, "/v3") || strings.HasSuffix(base, "/v4") ||
		strings.Contains(base, "/api/v3") {
		return base + "/completions"
	}
	return base + "/v1/completions"
}

func (g *Gateway) sendUpstreamCompletions(ctx context.Context, route provider.Route, basePayload map[string]any, modelName string, stream bool) (*http.Response, error) {
	payload := cloneMap(basePayload)
	if route.UpstreamModel != "" {
		payload["model"] = route.UpstreamModel
	} else {
		payload["model"] = modelName
	}
	if stream {
		if _, ok := payload["stream_options"]; !ok {
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal upstream completions payload: %w", err)
	}
	url := upstreamCompletionsURL(route.BaseURL)
	if url == "" {
		return nil, errors.New("upstream base url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if route.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+route.APIKey)
	}
	for k, v := range route.Headers {
		req.Header.Set(k, v)
	}
	return g.client.Do(req)
}

// CompletionsHandler POST /v1/completions：vLLM / OpenAI 兼容文本补全入口。
// 复用网关的 API Key 鉴权、模型白名单、配额、熔断、重试、并发限制、日志与成本统计。
func (g *Gateway) CompletionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prelude, ok := g.readOpenAIRequest(w, r)
		if !ok {
			return
		}
		ident, payload, modelName, body, stream := prelude.ident, prelude.payload, prelude.modelName, prelude.body, prelude.stream
		reqID := util.NewRequestID("req")
		rec := &model.InferenceRequestLog{
			RequestID: reqID,
			Model:     modelName,
			Stream:    stream,
			ClientIP:  clientIP(r),
			APIKeyID:  ident.APIKeyID,
			Project:   ident.Project,
		}
		if prompt, ok := payload["prompt"]; ok {
			rec.PromptLength = len(fmt.Sprint(prompt))
		}
		start := time.Now()
		promptEstimate := estimatePromptTokens(body)
		began := false
		startedReq := false
		var finishOnce sync.Once
		finish := func() {
			finishOnce.Do(func() {
				latency := time.Since(start)
				rec.LatencyMs = float64(latency.Microseconds()) / 1000
				latencySec := latency.Seconds()
				metrics.ObserveInferenceRequest(rec.Model, rec.Status, latencySec, 0, 0, rec.PromptTokens, rec.CompletionTokens, rec.Stream)
				if rec.Provider != "" {
					metrics.ObserveInferenceProvider(rec.Provider, rec.Model, rec.ModelVersion, strconv.Itoa(rec.Status), rec.Stream,
						latencySec, rec.PromptTokens, rec.CompletionTokens, 0, rec.TotalCost)
				}
				if began {
					inflight := g.stats.Finish(rec.Model, rec.LatencyMs, 0, 0, rec.Status, rec.PromptTokens, rec.CompletionTokens)
					metrics.SetInferenceInflight(rec.Model, inflight)
				}
				if startedReq {
					g.quota.Record(rec.APIKeyID, rec.PromptTokens, rec.CompletionTokens, rec.TotalCost, time.Now())
				}
				if g.st != nil {
					logCopy := *rec
					usage := &model.InferenceUsage{
						RequestID: rec.RequestID, Provider: rec.Provider, Model: rec.Model,
						ModelVersion: rec.ModelVersion, ServiceID: rec.ServiceID, APIKeyID: rec.APIKeyID,
						Project: rec.Project, PromptTokens: rec.PromptTokens, CompletionTokens: rec.CompletionTokens,
						TotalCost: rec.TotalCost, LatencyMs: rec.LatencyMs, Status: rec.Status,
						Stream: rec.Stream, IsCanary: rec.IsCanary, Error: rec.Error,
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						defer cancel()
						if err := g.st.LogInferenceRequest(ctx, &logCopy); err != nil {
							fmt.Printf("gateway: log completions request failed: %v\n", err)
						}
						if rec.Provider != "" || rec.Status == http.StatusOK {
							if err := g.st.SaveInferenceUsage(ctx, usage); err != nil {
								fmt.Printf("gateway: save completions usage failed: %v\n", err)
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
		inflight := g.stats.Begin(modelName)
		began = true
		metrics.SetInferenceInflight(modelName, inflight)
		w.Header().Set("X-Request-Id", reqID)

		ordered := g.orderRoutes(routes, r, modelName)
		if len(ordered) == 0 {
			rec.Status = http.StatusServiceUnavailable
			rec.Error = "all canary routes rolled back and no stable route"
			writeOpenAIError(w, rec.Status, rec.Error, "server_error", "providers_unavailable")
			return
		}

		var (
			finalResp    *http.Response
			finalRoute   provider.Route
			finalCancel  context.CancelFunc
			finalStatus  int
			lastProvider string
			lastErrMsg   string
			attemptedAny bool
		)
	attemptLoop:
		for idx, route := range ordered {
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
						finalStatus = 499
						lastProvider = route.Provider
						lastErrMsg = "client canceled"
						break attemptLoop
					}
				}
				routeCtx, cancel := context.WithTimeout(r.Context(), g.routeTimeout(route))
				resp, sendErr := g.sendUpstreamCompletions(routeCtx, route, payload, modelName, stream)
				if sendErr != nil {
					cancel()
					if r.Context().Err() != nil {
						g.breaker.RecordAbort(route.Provider, modelName)
						finalStatus = 499
						lastProvider = route.Provider
						lastErrMsg = "client canceled"
						break attemptLoop
					}
					st := g.breaker.RecordFailure(route.Provider, modelName)
					g.updateCircuitMetric(route.Provider, modelName, st)
					lastProvider = route.Provider
					if errors.Is(routeCtx.Err(), context.DeadlineExceeded) {
						lastErrMsg = "upstream timeout"
						finalStatus = http.StatusGatewayTimeout
					} else {
						lastErrMsg = "upstream unreachable"
						finalStatus = http.StatusBadGateway
					}
					continue
				}
				if resp.StatusCode >= 400 {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
					_ = resp.Body.Close()
					cancel()
					lastProvider = route.Provider
					if isRetryableStatus(resp.StatusCode) {
						st := g.breaker.RecordFailure(route.Provider, modelName)
						g.updateCircuitMetric(route.Provider, modelName, st)
						finalStatus = resp.StatusCode
						lastErrMsg = fmt.Sprintf("upstream status %d", resp.StatusCode)
						continue
					}
					finalStatus = resp.StatusCode
					lastErrMsg = fmt.Sprintf("upstream rejected request with status %d", resp.StatusCode)
					break attemptLoop
				}
				g.breaker.RecordSuccess(route.Provider, modelName)
				g.updateCircuitMetric(route.Provider, modelName, g.breaker.State(route.Provider, modelName))
				finalResp = resp
				finalRoute = route
				finalCancel = cancel
				break attemptLoop
			}
			if idx+1 < len(ordered) && ordered[idx+1].Provider != route.Provider {
				metrics.IncInferenceFallback(modelName, route.Provider, ordered[idx+1].Provider)
			}
		}

		if finalResp != nil {
			if finalCancel != nil {
				defer finalCancel()
			}
			defer finalResp.Body.Close()
			rec.Provider = finalRoute.Provider
			rec.ModelVersion = finalRoute.ModelVersion
			rec.ServiceID = finalRoute.ServiceID
			rec.IsCanary = finalRoute.Canary
			contentType := finalResp.Header.Get("Content-Type")
			writeUpstreamResponseHeaders(w, rec.Provider, rec.ModelVersion, rec.IsCanary, "", contentType, stream)
			rec.PromptTokens = promptEstimate
			if stream {
				flusher, _ := w.(http.Flusher)
				rec.Status = http.StatusOK
				reader := bufio.NewReader(finalResp.Body)
				var completionText strings.Builder
				for {
					line, readErr := reader.ReadString('\n')
					if len(line) > 0 {
						if strings.HasPrefix(line, "data:") {
							data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
							if data != "" && data != "[DONE]" {
								var chunk struct {
									Usage   *chatUsageJSON `json:"usage"`
									Choices []struct {
										Text string `json:"text"`
									} `json:"choices"`
								}
								if json.Unmarshal([]byte(data), &chunk) == nil {
									if chunk.Usage != nil {
										u := chunk.Usage.toUsage()
										if u.PromptTokens > 0 {
											rec.PromptTokens = u.PromptTokens
										}
										if u.CompletionTokens > 0 {
											rec.CompletionTokens = u.CompletionTokens
										}
									}
									for _, c := range chunk.Choices {
										completionText.WriteString(c.Text)
									}
								}
							}
							if _, writeErr := io.WriteString(w, line); writeErr != nil {
								rec.Error = "client write failed"
								rec.Status = http.StatusBadGateway
								break
							}
							if !strings.HasSuffix(line, "\n") {
								_, _ = io.WriteString(w, "\n")
							}
							_, _ = io.WriteString(w, "\n")
							if flusher != nil {
								flusher.Flush()
							}
						} else if _, writeErr := io.WriteString(w, line); writeErr != nil {
							rec.Error = "client write failed"
							rec.Status = http.StatusBadGateway
							break
						} else if flusher != nil {
							flusher.Flush()
						}
					}
					if readErr != nil {
						if readErr != io.EOF {
							rec.Error = "stream read failed"
							if rec.Status == 0 {
								rec.Status = http.StatusBadGateway
							}
						}
						break
					}
				}
				if rec.CompletionTokens == 0 {
					rec.CompletionTokens = estimateTextTokens(completionText.String())
				}
				if rec.Status == 0 {
					rec.Status = http.StatusOK
				}
			} else {
				respBody, readErr := io.ReadAll(io.LimitReader(finalResp.Body, 16<<20))
				if readErr != nil {
					rec.Status = http.StatusBadGateway
					rec.Error = "read upstream response failed"
					writeOpenAIError(w, rec.Status, rec.Error, "server_error", "upstream_read_error")
					return
				}
				w.WriteHeader(finalResp.StatusCode)
				_, _ = w.Write(respBody)
				rec.Status = finalResp.StatusCode
				var parsed struct {
					Usage   *chatUsageJSON `json:"usage"`
					Choices []struct {
						Text string `json:"text"`
					} `json:"choices"`
				}
				if json.Unmarshal(respBody, &parsed) == nil {
					if parsed.Usage != nil {
						u := parsed.Usage.toUsage()
						if u.PromptTokens > 0 {
							rec.PromptTokens = u.PromptTokens
						}
						if u.CompletionTokens > 0 {
							rec.CompletionTokens = u.CompletionTokens
						}
					}
					if rec.CompletionTokens == 0 && len(parsed.Choices) > 0 {
						rec.CompletionTokens = estimateTextTokens(parsed.Choices[0].Text)
					}
				}
			}
			_, _, totalCost := computeCost(finalRoute, rec.PromptTokens, rec.CompletionTokens, 0)
			rec.TotalCost = totalCost
			return
		}

		if finalStatus == 0 {
			if !attemptedAny {
				finalStatus = http.StatusServiceUnavailable
				lastErrMsg = "all providers circuit open"
			} else {
				finalStatus = http.StatusBadGateway
			}
		}
		rec.Status = finalStatus
		rec.Provider = lastProvider
		rec.Error = lastErrMsg
		errType, errCode := openAIUpstreamError(finalStatus)
		msg := lastErrMsg
		if msg == "" {
			msg = "all inference providers failed"
		}
		writeOpenAIError(w, finalStatus, msg, errType, errCode)
	}
}
