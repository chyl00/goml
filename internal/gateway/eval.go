package gateway // 推理评测与发布门禁：通过真实路由执行非流式推理并评分

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"base/internal/provider"
)

// EvalSample 一条评测样本
type EvalSample struct {
	Input    string `json:"input"`
	Expected string `json:"expected,omitempty"`
}

// EvalItem 单条评测结果
type EvalItem struct {
	Input     string  `json:"input"`
	Expected  string  `json:"expected,omitempty"`
	Output    string  `json:"output,omitempty"`
	Passed    bool    `json:"passed"`
	Score     float64 `json:"score"`
	Provider  string  `json:"provider,omitempty"`
	Version   string  `json:"version,omitempty"`
	LatencyMs float64 `json:"latencyMs"`
	Cost      float64 `json:"cost"`
	Tokens    int     `json:"tokens"`
	Error     string  `json:"error,omitempty"`
}

// EvalSummary 评测汇总（用于质量门禁/跨厂商对比）
type EvalSummary struct {
	Model         string     `json:"model"`
	TotalSamples  int        `json:"totalSamples"`
	PassedSamples int        `json:"passedSamples"`
	PassRate      float64    `json:"passRate"`
	AvgScore      float64    `json:"avgScore"`
	AvgLatencyMs  float64    `json:"avgLatencyMs"`
	TotalCost     float64    `json:"totalCost"`
	Items         []EvalItem `json:"items"`
}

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
		item := EvalItem{Input: sample.Input, Expected: sample.Expected}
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

		var route *provider.Route
		var respBody []byte
		var lastErr string
		for i := range ordered {
			rt := ordered[i]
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
		item.LatencyMs = float64(time.Since(start).Microseconds()) / 1000
		latencySum += item.LatencyMs
		if route == nil {
			item.Error = lastErr
			if item.Error == "" {
				item.Error = "all providers failed"
			}
			summary.Items = append(summary.Items, item)
			continue
		}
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
			summary.Items = append(summary.Items, item)
			continue
		}
		if len(parsed.Choices) > 0 {
			item.Output = parsed.Choices[0].Message.Content
		}
		var promptTokens, completionTokens, cachedTokens int
		if parsed.Usage != nil {
			u := parsed.Usage.toUsage()
			promptTokens, completionTokens, cachedTokens = u.PromptTokens, u.CompletionTokens, u.CachedTokens
		}
		if completionTokens == 0 {
			completionTokens = estimateTextTokens(item.Output)
		}
		item.Tokens = promptTokens + completionTokens
		_, _, cost := computeCost(*route, promptTokens, completionTokens, cachedTokens)
		item.Cost = cost
		summary.TotalCost += cost

		output := strings.TrimSpace(item.Output)
		if sample.Expected != "" {
			item.Passed = strings.Contains(strings.ToLower(output), strings.ToLower(sample.Expected))
		} else {
			item.Passed = output != ""
		}
		if item.Passed {
			item.Score = 1
			summary.PassedSamples++
		}
		scoreSum += item.Score
		summary.Items = append(summary.Items, item)
	}
	if summary.TotalSamples > 0 {
		summary.PassRate = float64(summary.PassedSamples) / float64(summary.TotalSamples)
		summary.AvgScore = scoreSum / float64(summary.TotalSamples)
		summary.AvgLatencyMs = latencySum / float64(summary.TotalSamples)
	}
	return summary, nil
}
