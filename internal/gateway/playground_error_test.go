package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/config"
	"base/internal/types"
)

func TestPlaygroundCallPreservesUpstreamErrorBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"This model's maximum context length is 8192 tokens. However, you requested 12000 tokens."}}`)
	}))
	defer upstream.Close()
	gw := New(config.GatewayConfig{
		Providers: []config.ProviderConfig{{Name: "vllm", Type: "openai_compatible", BaseURL: upstream.URL}},
		Models: []config.ModelConfig{{
			Alias:    "qwen-7b",
			Bindings: []config.ModelProviderBinding{{Provider: "vllm", UpstreamModel: "qwen-7b"}},
		}},
	}, newFakeGatewayStore())
	_, err := gw.PlaygroundCall(context.Background(), types.PlaygroundReq{
		Model:    "qwen-7b",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("expected upstream error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "upstream status 500") {
		t.Fatalf("missing status in error: %s", msg)
	}
	if !strings.Contains(msg, "maximum context length is 8192 tokens") {
		t.Fatalf("upstream body message lost: %s", msg)
	}
}
