package gateway // 推理评测与发布门禁：通过真实路由执行非流式推理并评分

import (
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
	"base/internal/ports"
	"base/internal/provider"
	"base/internal/util"
)

// EvalSample / EvalItem / EvalSummary 为共享契约类型别名（定义位于 internal/ports）。
type EvalSample = ports.EvalSample
type EvalItem = ports.EvalItem
type EvalSummary = ports.EvalSummary

// Evaluate 对指定模型执行一批非流式评测样本（复用多厂商路由/熔断/fallback）
func (g *Gateway) Evaluate(ctx context.Context, modelName string, samples []EvalSample, maxTokens int, temperature float64) (*EvalSummary, error) {
	if strings.TrimSpace(modelName) == "" {
		return nil, errors.New("model is required")
	}
	if len(samples) == 0 {
		return nil, errors.New("samples is required")
	}
	if maxTokens <= 0 {
		maxTokens = 128
	}
	routes, _, _, err := g.resolveRoutes(ctx, modelName)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("no route available for model %q", modelName)
	}
	ordered := g.orderRoutes(routes, &http.Request{Header: http.Header{}}, modelName)
	summary := &EvalSummary{Model: modelName, TotalSamples: len(samples), Items: make([]EvalItem, 0, len(samples))}
	var latencySum float64
	var scoreSum float64

	for _, sample := range samples {
		item := g.evaluateSample(ctx, modelName, ordered, sample, maxTokens, temperature)
		latencySum += item.LatencyMs
		if item.Error == "" {
			scoreSum += item.Score
		}
		if item.Passed {
			summary.PassedSamples++
		}
		summary.TotalCost += item.Cost
		summary.Items = append(summary.Items, item)
	}
	if summary.TotalSamples > 0 {
		summary.PassRate = float64(summary.PassedSamples) / float64(summary.TotalSamples)
		summary.AvgScore = scoreSum / float64(summary.TotalSamples)
		summary.AvgLatencyMs = latencySum / float64(summary.TotalSamples)
	}
	return summary, nil
}

// evaluateSample 执行单个评测样本：路由/熔断/fallback、Token 与成本计算、网关快照与用量流水（source=evaluation）。
func (g *Gateway) evaluateSample(ctx context.Context, modelName string, ordered []provider.Route, sample EvalSample, maxTokens int, temperature float64) (item EvalItem) {
	item = EvalItem{Input: sample.Input, Expected: sample.Expected}
	payload := map[string]any{
		"model": modelName,
		"messages": []map[string]any{
			{"role": "user", "content": sample.Input},
		},
		"stream":      false,
		"max_tokens":  maxTokens,
		"temperature": temperature,
	}
	body, _ := json.Marshal(payload)
	start := time.Now()

	status := http.StatusBadGateway
	providerName := ""
	modelVersion := ""
	promptTokens, completionTokens, cachedTokens := 0, 0, 0
	cost := 0.0
	began := false
	if g.stats != nil {
		inflight := g.stats.Begin(modelName)
		began = true
		metrics.SetInferenceInflight(modelName, inflight)
	}
	defer func() {
		latencyMs := float64(time.Since(start).Microseconds()) / 1000
		item.LatencyMs = latencyMs
		if status != http.StatusOK {
			promptTokens, completionTokens, cachedTokens, cost = 0, 0, 0, 0
		}
		latencySec := latencyMs / 1000
		metrics.ObserveInferenceRequest(modelName, status, latencySec, 0, 0, promptTokens, completionTokens, false)
		if providerName != "" {
			metrics.ObserveInferenceProvider(providerName, modelName, modelVersion, strconv.Itoa(status), false,
				latencySec, promptTokens, completionTokens, cachedTokens, cost)
			if g.stats != nil {
				g.stats.ObserveProvider(modelName, providerName, latencyMs, status >= 200 && status < 400)
			}
		}
		if began {
			inflight := g.stats.Finish(modelName, latencyMs, 0, 0, status, promptTokens, completionTokens)
			metrics.SetInferenceInflight(modelName, inflight)
		}
		g.saveUsageRecord(ctx, &model.InferenceRequestLog{
			RequestID: util.NewRequestID("eval"), Model: modelName, ModelVersion: modelVersion,
			Provider: providerName, PromptTokens: promptTokens, CompletionTokens: completionTokens,
			CachedTokens: cachedTokens, TotalCost: cost, LatencyMs: latencyMs,
			Status: status, Error: item.Error,
		}, "evaluation")
	}()

	var route *provider.Route
	var respBody []byte
	lastErr := ""
	lastProvider := ""
	for i := range ordered {
		rt := ordered[i]
		lastProvider = rt.Provider
		if allowed, _ := g.breaker.Allow(rt.Provider, modelName); !allowed {
			lastErr = "provider circuit open: " + rt.Provider
			continue
		}
		routeCtx, cancel := context.WithTimeout(ctx, g.routeTimeout(rt))
		resp, sendErr := g.sendUpstreamRaw(routeCtx, rt, body)
		if sendErr != nil {
			cancel()
			g.breaker.RecordFailure(rt.Provider, modelName)
			g.updateCircuitMetric(rt.Provider, modelName, g.breaker.State(rt.Provider, modelName))
			lastErr = sendErr.Error()
			continue
		}
		rb, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil || resp.StatusCode >= 400 {
			g.breaker.RecordFailure(rt.Provider, modelName)
			g.updateCircuitMetric(rt.Provider, modelName, g.breaker.State(rt.Provider, modelName))
			if readErr != nil {
				lastErr = readErr.Error()
			} else {
				lastErr = fmt.Sprintf("upstream status %d", resp.StatusCode)
			}
			continue
		}
		g.breaker.RecordSuccess(rt.Provider, modelName)
		g.updateCircuitMetric(rt.Provider, modelName, g.breaker.State(rt.Provider, modelName))
		chosen := rt
		route = &chosen
		respBody = rb
		break
	}
	if route == nil {
		providerName = lastProvider
		item.Error = lastErr
		if item.Error == "" {
			item.Error = "all providers failed"
		}
		return item
	}
	providerName = route.Provider
	modelVersion = route.ModelVersion
	item.Provider = route.Provider
	item.Version = route.ModelVersion
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *chatUsageJSON `json:"usage"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		item.Error = "invalid upstream response: " + err.Error()
		return item
	}
	if len(parsed.Choices) > 0 {
		item.Output = parsed.Choices[0].Message.Content
	}
	if parsed.Usage != nil {
		u := parsed.Usage.toUsage()
		promptTokens, completionTokens, cachedTokens = u.PromptTokens, u.CompletionTokens, u.CachedTokens
	}
	if completionTokens == 0 {
		completionTokens = estimateTextTokens(item.Output)
	}
	if promptTokens == 0 {
		promptTokens = estimatePromptTokens(body)
	}
	item.Tokens = promptTokens + completionTokens
	_, _, cost = computeCost(*route, promptTokens, completionTokens, cachedTokens)
	item.Cost = cost
	status = http.StatusOK

	output := strings.TrimSpace(item.Output)
	if sample.Expected != "" {
		item.Passed = strings.Contains(strings.ToLower(output), strings.ToLower(sample.Expected))
	} else {
		item.Passed = output != ""
	}
	if item.Passed {
		item.Score = 1
	}
	return item
}
