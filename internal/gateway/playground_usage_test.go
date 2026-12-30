package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"base/internal/config"
	"base/internal/provider"
	"base/internal/types"
)

func newPlaygroundUsageGateway(t *testing.T, upstreamURL string, store *fakeGatewayStore) *Gateway {
	t.Helper()
	return New(config.GatewayConfig{
		TimeoutSeconds: 5,
		Providers:      []config.ProviderConfig{{Name: "vllm", Type: "openai_compatible", BaseURL: upstreamURL}},
		Models: []config.ModelConfig{{
			Alias:    "qwen-7b",
			Bindings: []config.ModelProviderBinding{{Provider: "vllm", UpstreamModel: "qwen-7b"}},
		}},
	}, store)
}

func TestPlaygroundCallUpdatesTrafficSnapshot(t *testing.T) {
	upstream := newMockProviderServer(t, provider.MockOptions{
		Content:      "hello",
		PromptTokens: 10,
		OutputTokens: 5,
	})
	fs := newFakeGatewayStore()
	gw := newPlaygroundUsageGateway(t, upstream.URL, fs)

	resp, err := gw.PlaygroundCall(context.Background(), types.PlaygroundReq{
		Model:    "qwen-7b",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("PlaygroundCall error: %v", err)
	}
	if resp.Content != "hello" || resp.PromptTokens != 10 || resp.CompletionTokens != 5 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	snap, ok := gw.Traffic("qwen-7b")
	if !ok {
		t.Fatal("expected traffic snapshot for model after PlaygroundCall")
	}
	if snap.Requests != 1 || snap.Errors != 0 || snap.Tokens != 15 || snap.Inflight != 0 {
		t.Fatalf("unexpected traffic snapshot: %+v", snap)
	}
}

func TestPlaygroundCallFailureCountsErrorInTrafficSnapshot(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
	}))
	defer upstream.Close()
	fs := newFakeGatewayStore()
	gw := newPlaygroundUsageGateway(t, upstream.URL, fs)

	if _, err := gw.PlaygroundCall(context.Background(), types.PlaygroundReq{
		Model:    "qwen-7b",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	}); err == nil {
		t.Fatal("expected PlaygroundCall error")
	}
	snap, ok := gw.Traffic("qwen-7b")
	if !ok {
		t.Fatal("expected traffic snapshot for model after failed PlaygroundCall")
	}
	if snap.Requests != 1 || snap.Errors != 1 || snap.Tokens != 0 || snap.Inflight != 0 {
		t.Fatalf("unexpected traffic snapshot: %+v", snap)
	}
}

func TestPlaygroundStreamSavesUsageRecord(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{
		Content:      "你好",
		StreamChunks: []string{"你", "好"},
		PromptTokens: 6,
		OutputTokens: 2,
		Model:        "qwen-7b",
	})
	fs := newFakeGatewayStore()
	gw := New(config.GatewayConfig{
		TimeoutSeconds: 5,
		Providers:      []config.ProviderConfig{{Name: "vllm", Type: "openai_compatible", BaseURL: mock.URL}},
		Models: []config.ModelConfig{{
			Alias:    "qwen-7b",
			Bindings: []config.ModelProviderBinding{{Provider: "vllm", UpstreamModel: "qwen-7b"}},
		}},
	}, fs)
	rec := httptest.NewRecorder()
	if err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{
		Model:    "qwen-7b",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	}, rec); err != nil {
		t.Fatalf("PlaygroundStream error: %v", err)
	}
	_, usages := fs.saved()
	if len(usages) != 1 {
		t.Fatalf("expected 1 saved usage, got %d", len(usages))
	}
	u := usages[0]
	if u.Source != "playground" || !u.Stream || u.Status != http.StatusOK || u.RequestID == "" {
		t.Fatalf("unexpected usage record: %+v", u)
	}
	if u.Provider != "vllm" || u.Model != "qwen-7b" || u.PromptTokens != 6 || u.CompletionTokens != 2 {
		t.Fatalf("unexpected usage metrics: %+v", u)
	}
}

func TestEvaluateSavesUsageRecordAndTrafficSnapshot(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{
		Content:      "hello world",
		PromptTokens: 7,
		OutputTokens: 3,
	})
	fs := newFakeGatewayStore()
	gw := New(config.GatewayConfig{
		TimeoutSeconds: 5,
		Providers:      []config.ProviderConfig{{Name: "vllm", Type: "openai_compatible", BaseURL: mock.URL}},
		Models: []config.ModelConfig{{
			Alias:    "eval-model",
			Bindings: []config.ModelProviderBinding{{Provider: "vllm", UpstreamModel: "eval-model"}},
		}},
	}, fs)
	summary, err := gw.Evaluate(context.Background(), "eval-model", []EvalSample{
		{Input: "say hi", Expected: "hello"},
	}, 16, 0)
	if err != nil {
		t.Fatalf("Evaluate error: %v", err)
	}
	if summary.TotalSamples != 1 || summary.PassedSamples != 1 || summary.TotalCost < 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	_, usages := fs.saved()
	if len(usages) != 1 {
		t.Fatalf("expected 1 evaluation usage record, got %d", len(usages))
	}
	u := usages[0]
	if u.Source != "evaluation" || u.Status != http.StatusOK || u.Provider != "vllm" || u.Model != "eval-model" ||
		u.PromptTokens != 7 || u.CompletionTokens != 3 {
		t.Fatalf("unexpected evaluation usage: %+v", u)
	}
	snap, ok := gw.Traffic("eval-model")
	if !ok || snap.Requests != 1 || snap.Errors != 0 || snap.Tokens != 10 {
		t.Fatalf("unexpected traffic snapshot: ok=%v snap=%+v", ok, snap)
	}
}
