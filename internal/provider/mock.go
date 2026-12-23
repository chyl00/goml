package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// MockOptions 进程内 Mock 上游配置（无需额外容器即可离线验证网关/路由/fallback）
type MockOptions struct {
	Model        string
	Version      string
	Content      string
	PromptTokens int
	OutputTokens int
	DelayMs      int
	FailStatus   int // 非 0 时直接返回该错误状态
	FailBody     string
	StreamChunks []string
	// RequireAuth 开启后校验 Authorization: Bearer <APIKey>，防止 mock 上线后鉴权链路假阳性
	RequireAuth bool
	APIKey      string
}

// NewMockUpstreamHandler 返回 OpenAI 兼容 Mock 上游 http.Handler（支持 /v1/chat/completions 流式/非流式）
func NewMockUpstreamHandler(opt MockOptions) http.Handler {
	if opt.Model == "" {
		opt.Model = "mock-model"
	}
	if opt.Version == "" {
		opt.Version = "v1"
	}
	if opt.Content == "" {
		opt.Content = "mock reply"
	}
	if opt.PromptTokens <= 0 {
		opt.PromptTokens = 6
	}
	if len(opt.StreamChunks) == 0 {
		opt.StreamChunks = []string{"mock ", "reply", "!"}
	}
	if opt.OutputTokens <= 0 {
		opt.OutputTokens = len(opt.StreamChunks)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if opt.RequireAuth {
			key := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			if key == "" || key != opt.APIKey {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"mock unauthorized","type":"auth_error"}}`))
				return
			}
		}
		if opt.DelayMs > 0 {
			select {
			case <-time.After(time.Duration(opt.DelayMs) * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		if opt.FailStatus != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(opt.FailStatus)
			body := opt.FailBody
			if body == "" {
				body = fmt.Sprintf(`{"error":{"message":"mock failure %d","type":"server_error"}}`, opt.FailStatus)
			}
			_, _ = w.Write([]byte(body))
			return
		}
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		model := req.Model
		if model == "" {
			model = opt.Model
		}
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      fmt.Sprintf("chatcmpl-%s-%d", opt.Version, time.Now().UnixNano()),
				"object":  "chat.completion",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]any{{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": opt.Content},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{
					"prompt_tokens":     opt.PromptTokens,
					"completion_tokens": opt.OutputTokens,
					"total_tokens":      opt.PromptTokens + opt.OutputTokens,
				},
				"mock_version": opt.Version,
			})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flusher, _ := w.(http.Flusher)
		for i, chunk := range opt.StreamChunks {
			delta := map[string]any{"content": chunk}
			if i == 0 {
				delta["role"] = "assistant"
			}
			line := map[string]any{
				"id":      fmt.Sprintf("chatcmpl-%s", opt.Version),
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
			}
			b, _ := json.Marshal(line)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(time.Millisecond)
		}
		final := map[string]any{
			"id":      fmt.Sprintf("chatcmpl-%s", opt.Version),
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
			"usage": map[string]any{
				"prompt_tokens":     opt.PromptTokens,
				"completion_tokens": opt.OutputTokens,
				"total_tokens":      opt.PromptTokens + opt.OutputTokens,
			},
		}
		b, _ := json.Marshal(final)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	})
}

// NormalizeProviderType 统一厂商/适配器类型命名
func NormalizeProviderType(t string) string {
	return strings.ToLower(strings.TrimSpace(t))
}
