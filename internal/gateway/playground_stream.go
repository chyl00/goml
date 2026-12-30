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
	"time"

	"base/internal/metrics"
	"base/internal/model"
	"base/internal/provider"
	"base/internal/types"
	"base/internal/util"
)

// PlaygroundStream 是 Playground 的 SSE 流式版本（对齐阿里云百炼 / 火山方舟 Chat API 的流式协议语义）：
//   - 上游请求使用 OpenAI 兼容的 stream=true + stream_options.include_usage=true；
//   - 响应统一封装为平台 SSE 事件：event: delta / event: done / event: error；
//   - 首选路由在写出响应头前失败时按顺序 fallback，保证在流真正开始前仍能返回标准 JSON 错误；
//   - 流开始后若上游中断/客户端断开，只写 error 事件并回收连接，不向已经写出 200 的响应写 JSON；
//   - 全程记录 TTFT / TPOT / token / 成本到统计与 Prometheus 指标，并在流结束时刷新模型在途数。
func (g *Gateway) PlaygroundStream(ctx context.Context, req types.PlaygroundReq, w http.ResponseWriter) error {
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		return errors.New("model is required")
	}
	if len(req.Messages) == 0 {
		return errors.New("messages is required")
	}
	payload := map[string]any{
		"model":    modelName,
		"messages": req.Messages,
		"stream":   true,
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.MaxTokens != nil {
		payload["max_tokens"] = *req.MaxTokens
	}

	routes, _, notReady, err := g.resolveRoutes(ctx, modelName)
	if err != nil {
		return err
	}
	if len(routes) == 0 {
		if notReady {
			return errors.New("inference service not ready")
		}
		return fmt.Errorf("model %q not found", modelName)
	}

	start := time.Now()
	var (
		finalResp   *http.Response
		finalRoute  provider.Route
		finalCancel context.CancelFunc
		lastErr     string
	)
	defer func() {
		if finalCancel != nil {
			finalCancel()
		}
	}()

	for _, route := range routes {
		allowed, _ := g.breaker.Allow(route.Provider, modelName)
		if !allowed {
			lastErr = "provider circuit open: " + route.Provider
			continue
		}
		routeCtx, cancel := context.WithTimeout(ctx, g.routeTimeout(route))
		resp, sendErr := g.sendUpstream(routeCtx, route, payload, modelName, true)
		if sendErr != nil {
			cancel()
			if errors.Is(routeCtx.Err(), context.DeadlineExceeded) {
				lastErr = "upstream timeout"
			} else {
				lastErr = "upstream unreachable: " + sendErr.Error()
			}
			if st := g.breaker.RecordFailure(route.Provider, modelName); st == provider.BreakerOpen {
				g.updateCircuitMetric(route.Provider, modelName, st)
			}
			continue
		}
		if resp.StatusCode >= 400 {
			body := readUpstreamErrorSnippet(resp.Body)
			_ = resp.Body.Close()
			cancel()
			lastErr = formatUpstreamStatus(resp.StatusCode, body)
			if !isRetryableStatus(resp.StatusCode) {
				return errors.New(lastErr)
			}
			if st := g.breaker.RecordFailure(route.Provider, modelName); st == provider.BreakerOpen {
				g.updateCircuitMetric(route.Provider, modelName, st)
			}
			continue
		}
		g.breaker.RecordSuccess(route.Provider, modelName)
		g.updateCircuitMetric(route.Provider, modelName, g.breaker.State(route.Provider, modelName))
		finalResp = resp
		finalRoute = route
		finalCancel = cancel
		break
	}
	if finalResp == nil {
		if lastErr == "" {
			lastErr = "all inference providers failed"
		}
		return errors.New(lastErr)
	}
	defer func() { _ = finalResp.Body.Close() }()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Model", modelName)
	h.Set("X-Provider", finalRoute.Provider)
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	writeEvent := func(event string, payload any) bool {
		raw, marshalErr := json.Marshal(payload)
		if marshalErr != nil {
			return false
		}
		if _, writeErr := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw); writeErr != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}

	began := false
	if g.stats != nil {
		g.stats.Begin(modelName)
		began = true
	}

	var (
		content          strings.Builder
		reasoning        strings.Builder
		usage            *responseUsage
		firstTokenAt     time.Time
		clientGone       bool
		status           = http.StatusOK
		streamDone       bool
		readFailure      error
		errorMessage     string
		requestPayloadJS []byte
	)
	requestPayloadJS, _ = json.Marshal(payload)

	reader := bufio.NewReaderSize(finalResp.Body, 64*1024)
	for !streamDone {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if data, ok := strings.CutPrefix(trimmed, "data:"); ok {
				data = strings.TrimSpace(data)
				if data == "[DONE]" {
					streamDone = true
				} else if data != "" {
					var chunk struct {
						Choices []struct {
							Delta struct {
								Content          string `json:"content"`
								ReasoningContent string `json:"reasoning_content"`
							} `json:"delta"`
						} `json:"choices"`
						Usage *chatUsageJSON `json:"usage"`
						Error *struct {
							Message string `json:"message"`
						} `json:"error"`
					}
					if json.Unmarshal([]byte(data), &chunk) == nil {
						if chunk.Error != nil && chunk.Error.Message != "" {
							status = http.StatusBadGateway
							errorMessage = "上游模型返回错误：" + chunk.Error.Message
							if !writeEvent("error", map[string]string{
								"message":  errorMessage,
								"model":    modelName,
								"provider": finalRoute.Provider,
							}) {
								status = 499
								clientGone = true
								errorMessage = "client disconnected"
							}
							streamDone = true
						} else {
							if chunk.Usage != nil {
								u := chunk.Usage.toUsage()
								usage = &u
							}
							if len(chunk.Choices) > 0 {
								delta := chunk.Choices[0].Delta
								if delta.Content != "" || delta.ReasoningContent != "" {
									if firstTokenAt.IsZero() {
										firstTokenAt = time.Now()
									}
									content.WriteString(delta.Content)
									reasoning.WriteString(delta.ReasoningContent)
									if !writeEvent("delta", map[string]string{
										"content":   delta.Content,
										"reasoning": delta.ReasoningContent,
										"model":     modelName,
										"provider":  finalRoute.Provider,
									}) {
										status = 499
										clientGone = true
										errorMessage = "client disconnected"
										streamDone = true
									}
								}
							}
						}
					}
				}
			}
		}
		if streamDone {
			break
		}
		if readErr != nil {
			if readErr != io.EOF {
				readFailure = readErr
			}
			break
		}
	}

	// 上游未发送 [DONE] 且提前断开：若已收到内容按正常结束处理，否则补发 error 事件。
	if !streamDone && !clientGone && readFailure != nil {
		status = http.StatusBadGateway
		errorMessage = "上游流读取中断：" + readFailure.Error()
		if ctx.Err() == nil {
			if !writeEvent("error", map[string]string{
				"message":  errorMessage,
				"model":    modelName,
				"provider": finalRoute.Provider,
			}) {
				status = 499
				clientGone = true
				errorMessage = "client disconnected"
			}
		}
	}
	if status == http.StatusOK && content.Len() == 0 && reasoning.Len() == 0 && usage == nil {
		status = http.StatusBadGateway
		errorMessage = "上游未返回有效内容"
		if !clientGone && ctx.Err() == nil {
			if !writeEvent("error", map[string]string{
				"message":  errorMessage,
				"model":    modelName,
				"provider": finalRoute.Provider,
			}) {
				status = 499
				clientGone = true
				errorMessage = "client disconnected"
			}
		}
	}

	latency := time.Since(start)
	latencyMs := float64(latency.Microseconds()) / 1000
	var ttftMs float64
	if !firstTokenAt.IsZero() {
		ttftMs = float64(firstTokenAt.Sub(start).Microseconds()) / 1000
	}
	promptTokens := estimatePromptTokens(requestPayloadJS)
	completionTokens := estimateTextTokens(content.String())
	cachedTokens := 0
	if usage != nil && (usage.PromptTokens > 0 || usage.CompletionTokens > 0) {
		promptTokens = usage.PromptTokens
		completionTokens = usage.CompletionTokens
		cachedTokens = usage.CachedTokens
	}
	if completionTokens == 0 && content.Len() > 0 {
		completionTokens = estimateTextTokens(content.String())
	}
	var tpotMs float64
	if !firstTokenAt.IsZero() && completionTokens > 1 {
		afterFirst := time.Since(firstTokenAt)
		if afterFirst > 0 {
			tpotMs = float64(afterFirst.Microseconds()) / 1000 / float64(completionTokens-1)
		}
	}
	_, _, totalCost := computeCost(finalRoute, promptTokens, completionTokens, cachedTokens)

	if status == http.StatusOK && !clientGone {
		if !writeEvent("done", types.PlaygroundResp{
			Content:          content.String(),
			Model:            modelName,
			Provider:         finalRoute.Provider,
			LatencyMs:        latencyMs,
			TTFTMs:           ttftMs,
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			TotalCost:        totalCost,
		}) {
			status = 499
			errorMessage = "client disconnected"
		}
	}

	statusLabel := strconv.Itoa(status)
	metrics.ObserveInferenceRequest(modelName, status, latency.Seconds(), ttftMs/1000, tpotMs/1000,
		promptTokens, completionTokens, true)
	metrics.ObserveInferenceProvider(finalRoute.Provider, modelName, finalRoute.ModelVersion, statusLabel, true,
		latency.Seconds(), promptTokens, completionTokens, cachedTokens, totalCost)
	if began {
		inflight := g.stats.Finish(modelName, latencyMs, ttftMs, tpotMs, status, promptTokens, completionTokens)
		metrics.SetInferenceInflight(modelName, inflight)
	}
	if errorMessage == "" && ctx.Err() != nil {
		errorMessage = "client disconnected"
	}
	g.saveUsageRecord(ctx, &model.InferenceRequestLog{
		RequestID: util.NewRequestID("playground"), Model: modelName, ModelVersion: finalRoute.ModelVersion,
		Provider: finalRoute.Provider, PromptTokens: promptTokens, CompletionTokens: completionTokens,
		CachedTokens: cachedTokens, TotalCost: totalCost, LatencyMs: latencyMs, TTFTMs: ttftMs, TPOTMs: tpotMs,
		Status: status, Stream: true, Error: errorMessage,
	}, "playground")
	return nil
}

func readUpstreamErrorSnippet(r io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(r, 8<<10))
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	// 优先提取 OpenAI 兼容错误结构的 error.message 字段，避免把整段 HTML 返回给前端。
	var parsed struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		if parsed.Error != nil && parsed.Error.Message != "" {
			text = parsed.Error.Message
		} else if parsed.Message != "" {
			text = parsed.Message
		}
	}
	runes := []rune(text)
	if len(runes) > 240 {
		text = string(runes[:240]) + "…"
	}
	return text
}

func formatUpstreamStatus(statusCode int, detail string) string {
	base := fmt.Sprintf("upstream status %d", statusCode)
	switch statusCode {
	case http.StatusTooManyRequests:
		base = "upstream rate limited or quota exceeded (429)"
	case http.StatusUnauthorized, http.StatusForbidden:
		base = fmt.Sprintf("upstream authentication failed (%d)", statusCode)
	case http.StatusBadRequest:
		base = "upstream rejected the request (400)"
	}
	if detail == "" {
		return base
	}
	return base + ": " + detail
}
