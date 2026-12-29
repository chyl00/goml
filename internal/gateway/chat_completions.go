package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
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

// ChatCompletionsHandler POST /v1/chat/completions
func (g *Gateway) ChatCompletionsHandler() http.HandlerFunc {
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
		// 漂移监控采样：从请求体计算输入文本字符数
		if msgs, ok := payload["messages"].([]any); ok {
			totalChars := 0
			for _, m := range msgs {
				if mm, ok := m.(map[string]any); ok {
					if content, ok := mm["content"].(string); ok {
						totalChars += len(content)
					}
				}
			}
			rec.PromptLength = totalChars
		}
		start := time.Now()
		var (
			ttftMs         float64
			tpotMs         float64
			inputCost      float64
			outputCost     float64
			began          bool
			fallbackFrom   string
			startedReq     = false
			promptEstimate = estimatePromptTokens(body)
		)
		var finishOnce sync.Once
		finish := func() {
			finishOnce.Do(func() {
				latency := time.Since(start)
				rec.LatencyMs = float64(latency.Microseconds()) / 1000
				if rec.TTFTMs == 0 && ttftMs > 0 {
					rec.TTFTMs = ttftMs
				}
				if rec.TPOTMs == 0 && tpotMs > 0 {
					rec.TPOTMs = tpotMs
				}
				latencySec := latency.Seconds()
				metrics.ObserveInferenceRequest(rec.Model, rec.Status, latencySec, rec.TTFTMs/1000, rec.TPOTMs/1000,
					rec.PromptTokens, rec.CompletionTokens, rec.Stream)
				if rec.Provider != "" {
					statusLabel := strconv.Itoa(rec.Status)
					metrics.ObserveInferenceProvider(rec.Provider, rec.Model, rec.ModelVersion, statusLabel, rec.Stream,
						latencySec, rec.PromptTokens, rec.CompletionTokens,
						rec.CachedTokens, rec.TotalCost)
				}
				if began {
					inflight := g.stats.Finish(rec.Model, rec.LatencyMs, rec.TTFTMs, rec.TPOTMs, rec.Status, rec.PromptTokens, rec.CompletionTokens)
					metrics.SetInferenceInflight(rec.Model, inflight)
				}
				if rec.Provider != "" && rec.Provider != "cache" {
					g.stats.ObserveProvider(rec.Model, rec.Provider, rec.LatencyMs, rec.Status >= 200 && rec.Status < 400)
				}
				g.recordCanaryOutcome(rec)
				if startedReq {
					g.quota.Record(rec.APIKeyID, rec.PromptTokens, rec.CompletionTokens, rec.TotalCost, time.Now())
				}
				if g.st != nil {
					logCopy := *rec
					usage := &model.InferenceUsage{
						RequestID: rec.RequestID, Provider: rec.Provider, Model: rec.Model,
						ModelVersion: rec.ModelVersion, ServiceID: rec.ServiceID, APIKeyID: rec.APIKeyID,
						Project: rec.Project, PromptTokens: rec.PromptTokens, CompletionTokens: rec.CompletionTokens,
						CachedTokens: rec.CachedTokens, InputCost: inputCost, OutputCost: outputCost,
						TotalCost: rec.TotalCost, LatencyMs: rec.LatencyMs, TTFTMs: rec.TTFTMs,
						TPOTMs: rec.TPOTMs, Status: rec.Status, Stream: rec.Stream, IsCanary: rec.IsCanary,
						FallbackFrom: fallbackFrom, Error: rec.Error,
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						defer cancel()
						if err := g.st.LogInferenceRequest(ctx, &logCopy); err != nil {
							metrics.IncInferenceUsageWriteError("request_log")
							log.Printf("gateway: log inference request failed: %v", err)
						}
						if rec.Provider != "" || rec.Status == http.StatusOK {
							if err := g.st.SaveInferenceUsage(ctx, usage); err != nil {
								metrics.IncInferenceUsageWriteError("usage")
								log.Printf("gateway: save inference usage failed: %v", err)
							}
						}
					}()
				}
			})
		}
		defer finish()

		// 响应缓存（精确哈希、租户分区隔离）：仅非流式且 temperature==0，命中直接返回（X-Cache: HIT）
		cacheScope := cachePartition(ident)
		if !stream && g.semCache != nil && cacheScope != "" {
			if body, ok := g.semCache.Get(r.Context(), cacheScope, modelName, payload); ok {
				rec.Status = http.StatusOK
				rec.Provider = "cache"
				// 命中不计费、不扣配额；解析原 usage 仅用于缓存 ROI 指标（saved tokens）。
				var cached struct {
					Usage *chatUsageJSON `json:"usage"`
				}
				if json.Unmarshal(body, &cached) == nil && cached.Usage != nil {
					u := cached.Usage.toUsage()
					metrics.AddInferenceCacheSavedTokens(modelName, u.PromptTokens+u.CompletionTokens)
				}
				metrics.IncInferenceCacheHit(modelName, "exact")
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Cache", "HIT")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body)
				finish()
				return
			}
		}

		routes, localSvc, notReady, resolveErr := g.resolveRoutes(r.Context(), modelName)
		if resolveErr != nil {
			rec.Status = http.StatusInternalServerError
			rec.Error = "route resolution failed"
			writeOpenAIError(w, http.StatusInternalServerError, "route resolution failed", "server_error", "internal_error")
			finish()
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
				writeOpenAIError(w, status, "inference service not ready", "server_error", "service_not_ready")
			} else {
				rec.Error = "model not found"
				writeOpenAIError(w, status, fmt.Sprintf("model %q not found", modelName), "invalid_request_error", "model_not_found")
			}
			finish()
			return
		}

		now := time.Now()
		if status, msg := g.quota.AllowRequest(ident.APIKeyID, ident, now); status != 0 {
			rec.Status = status
			rec.Error = msg
			w.Header().Set("Retry-After", "1")
			writeOpenAIError(w, status, msg, "rate_limit_error", quotaExceededCode(msg))
			finish()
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
			writeOpenAIError(w, http.StatusTooManyRequests, "too many concurrent requests", "rate_limit_error", "concurrency_limit")
			finish()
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
			finish()
			return
		}
		var (
			finalResp    *http.Response
			finalRoute   provider.Route
			finalCancel  context.CancelFunc
			finalStatus  int
			finalCT      string
			lastProvider string
			lastErrMsg   string
			attemptedAny bool
		)

	attemptLoop:
		for idx, route := range ordered {
			allowed, state := g.breaker.Allow(route.Provider, modelName)
			g.updateCircuitMetric(route.Provider, modelName, state)
			if !allowed {
				if idx+1 < len(ordered) && ordered[idx+1].Provider != route.Provider {
					metrics.IncInferenceFallback(modelName, route.Provider, ordered[idx+1].Provider)
				}
				lastErrMsg = "provider circuit open: " + route.Provider
				continue
			}
			if idx > 0 && lastProvider != "" && lastProvider != route.Provider {
				metrics.IncInferenceFallback(modelName, lastProvider, route.Provider)
				if fallbackFrom == "" {
					fallbackFrom = lastProvider
				}
			}
			attemptedAny = true
			tries, backoff := g.attemptPolicy()
			for try := 0; try < tries; try++ {
				if try > 0 {
					select {
					case <-time.After(backoff(try)):
					case <-r.Context().Done():
						// 客户端断开不算上游失败，不记熔断；但必须复位半开探测标记，
						// 否则 probeInFlight 永真，该 provider+model 被永久熔断
						g.breaker.RecordAbort(route.Provider, modelName)
						finalStatus = 499
						lastProvider = route.Provider
						lastErrMsg = "client canceled"
						break attemptLoop
					}
				}
				routeCtx, cancel := context.WithTimeout(r.Context(), g.routeTimeout(route))
				resp, sendErr := g.sendUpstream(routeCtx, route, payload, modelName, stream)
				if sendErr != nil {
					cancel()
					if r.Context().Err() != nil {
						// 客户端断开不算上游失败，不记熔断；复位半开探测标记防永久熔断
						g.breaker.RecordAbort(route.Provider, modelName)
						finalStatus = 499
						lastProvider = route.Provider
						lastErrMsg = "client canceled"
						break attemptLoop
					}
					st := g.breaker.RecordFailure(route.Provider, modelName)
					g.updateCircuitMetric(route.Provider, modelName, st)
					if route.Canary {
						g.recordCanaryAttempt(modelName, route.Provider, false, float64(time.Since(start).Microseconds())/1000)
					}
					lastProvider = route.Provider
					if fallbackFrom == "" {
						fallbackFrom = route.Provider
					}
					if errors.Is(routeCtx.Err(), context.DeadlineExceeded) {
						lastErrMsg = "upstream timeout"
						finalStatus = http.StatusGatewayTimeout
					} else {
						lastErrMsg = "upstream unreachable: " + sendErr.Error()
						finalStatus = http.StatusBadGateway
					}
					continue
				}
				if resp.StatusCode >= 400 {
					_, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // drain body
					_ = resp.Body.Close()
					cancel()
					lastProvider = route.Provider
					if route.Canary {
						g.recordCanaryAttempt(modelName, route.Provider, false, float64(time.Since(start).Microseconds())/1000)
					}
					if isRetryableStatus(resp.StatusCode) {
						st := g.breaker.RecordFailureStatus(route.Provider, modelName, resp.StatusCode)
						g.updateCircuitMetric(route.Provider, modelName, st)
						if fallbackFrom == "" {
							fallbackFrom = route.Provider
						}
						finalStatus = resp.StatusCode
						lastErrMsg = fmt.Sprintf("upstream status %d", resp.StatusCode)
						continue
					}
					// 4xx 参数类错误不重试/不降级，直接返回脱敏错误
					finalStatus = resp.StatusCode
					finalCT = resp.Header.Get("Content-Type")
					finalRoute = route
					break attemptLoop
				}
				// 成功响应：关闭熔断
				g.breaker.RecordSuccess(route.Provider, modelName)
				g.updateCircuitMetric(route.Provider, modelName, g.breaker.State(route.Provider, modelName))
				finalResp = resp
				finalRoute = route
				finalCancel = cancel
				break attemptLoop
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
			writeUpstreamResponseHeaders(w, rec.Provider, rec.ModelVersion, rec.IsCanary, finalRoute.ProviderType, contentType, stream)
			if stream {
				flusher, _ := w.(http.Flusher)
				rec.Status = http.StatusOK
				reader := bufio.NewReader(finalResp.Body)
				firstChunkAt := time.Time{}
				completionText := strings.Builder{}
				usageFound := false
				usage := responseUsage{}
				for {
					line, readErr := reader.ReadString('\n')
					if len(line) > 0 {
						if strings.HasPrefix(line, "data:") {
							data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
							if data != "" && data != "[DONE]" {
								var chunk struct {
									Usage   *chatUsageJSON `json:"usage"`
									Choices []struct {
										Delta struct {
											Content string `json:"content"`
										} `json:"delta"`
									} `json:"choices"`
								}
								if json.Unmarshal([]byte(data), &chunk) == nil {
									if chunk.Usage != nil && (chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0) {
										usage = chunk.Usage.toUsage()
										usageFound = true
									}
									for _, c := range chunk.Choices {
										if c.Delta.Content != "" {
											if firstChunkAt.IsZero() {
												firstChunkAt = time.Now()
												ttftMs = float64(firstChunkAt.Sub(start).Microseconds()) / 1000
												rec.TTFTMs = ttftMs
											}
											completionText.WriteString(c.Delta.Content)
										}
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
						} else {
							if _, writeErr := io.WriteString(w, line); writeErr != nil {
								rec.Error = "client write failed"
								rec.Status = http.StatusBadGateway
								break
							}
							if flusher != nil {
								flusher.Flush()
							}
						}
					}
					if readErr != nil {
						if readErr != io.EOF {
							rec.Error = "stream read failed: " + readErr.Error()
							if rec.Status == 0 {
								rec.Status = http.StatusBadGateway
							}
						}
						break
					}
				}
				if usageFound {
					rec.PromptTokens = usage.PromptTokens
					rec.CompletionTokens = usage.CompletionTokens
					rec.CachedTokens = usage.CachedTokens
				} else {
					rec.PromptTokens = promptEstimate
					rec.CompletionTokens = estimateTextTokens(completionText.String())
				}
				if rec.PromptTokens == 0 {
					rec.PromptTokens = promptEstimate
				}
				if rec.TTFTMs > 0 && rec.CompletionTokens > 0 {
					rec.TPOTMs = float64(time.Since(start).Microseconds())/1000 - rec.TTFTMs
					if rec.TPOTMs < 0 {
						rec.TPOTMs = 0
					}
					rec.TPOTMs = rec.TPOTMs / float64(rec.CompletionTokens)
					tpotMs = rec.TPOTMs
				}
				if rec.Status == 0 {
					rec.Status = http.StatusOK
				}
			} else {
				respBody, readErr := io.ReadAll(io.LimitReader(finalResp.Body, 16<<20))
				if readErr != nil {
					rec.Status = http.StatusBadGateway
					rec.Error = "read upstream response failed"
					writeOpenAIError(w, rec.Status, "read upstream response failed", "server_error", "upstream_read_error")
					finish()
					return
				}
				if g.semCache != nil {
					w.Header().Set("X-Cache", "MISS")
				}
				w.WriteHeader(finalResp.StatusCode)
				_, _ = w.Write(respBody)
				// 响应缓存：成功后写入（仅非流式、temperature==0，按租户分区隔离）
				if g.semCache != nil {
					g.semCache.Set(r.Context(), cacheScope, modelName, payload, respBody)
				}
				rec.Status = finalResp.StatusCode
				var parsed struct {
					Usage   *chatUsageJSON `json:"usage"`
					Choices []struct {
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
					} `json:"choices"`
				}
				if json.Unmarshal(respBody, &parsed) == nil {
					if parsed.Usage != nil {
						u := parsed.Usage.toUsage()
						rec.PromptTokens = u.PromptTokens
						rec.CompletionTokens = u.CompletionTokens
						rec.CachedTokens = u.CachedTokens
					}
					if rec.CompletionTokens == 0 && len(parsed.Choices) > 0 {
						rec.CompletionTokens = estimateTextTokens(parsed.Choices[0].Message.Content)
					}
				}
				if rec.PromptTokens == 0 {
					rec.PromptTokens = promptEstimate
				}
			}
			inCost, outCost, totalCost := computeCost(finalRoute, rec.PromptTokens, rec.CompletionTokens, rec.CachedTokens)
			inputCost, outputCost = inCost, outCost
			rec.TotalCost = totalCost
			finish()
			return
		}

		// 所有路由失败/被熔断跳过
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
		// 错误响应统一脱敏：不透传上游原始 body（可能泄露请求 ID/主机名/内部消息）
		if finalStatus >= 400 {
			errType, errCode := openAIUpstreamError(finalStatus)
			msg := lastErrMsg
			if msg == "" {
				msg = "all inference providers failed"
			}
			writeOpenAIError(w, finalStatus, msg, errType, errCode)
		} else {
			// 成功响应：透传上游 body + headers（finalResp != nil 已在上方 return，此分支仅成功路径）
			if finalCT != "" {
				w.Header().Set("Content-Type", finalCT)
			}
			if finalRoute.Provider != "" {
				w.Header().Set("X-Provider", finalRoute.Provider)
			}
			w.WriteHeader(finalStatus)
			_, _ = io.Copy(w, finalResp.Body)
			_ = finalResp.Body.Close()
		}
		finish()
	}
}
