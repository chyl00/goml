package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/config"
)

func TestEmbeddingsHandlerProxyAndUsage(t *testing.T) {
	var gotPath, gotModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotModel, _ = req["model"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"model":"embed-upstream","usage":{"prompt_tokens":3,"total_tokens":3}}`)
	}))
	defer upstream.Close()

	st := newFakeGatewayStore()
	cfg := config.GatewayConfig{
		APIKeys: "sk-static-embed", TimeoutSeconds: 5, QueueTimeoutMs: 200, DefaultMaxConcurrency: 2,
		Providers: []config.ProviderConfig{{Name: "local-embed", Type: "openai_compatible", BaseURL: upstream.URL}},
		Models: []config.ModelConfig{{
			Alias: "embed-small", ModelType: "embedding", Capabilities: []string{"embedding"}, ContextWindow: 8192,
			Bindings: []config.ModelProviderBinding{{Provider: "local-embed", UpstreamModel: "embed-upstream", InputPricePerMillion: 1}},
		}},
	}
	gw := New(cfg, st)
	srv := httptest.NewServer(gw.EmbeddingsHandler())
	defer srv.Close()

	resp := chatRequest(t, http.MethodPost, srv.URL, "sk-static-embed", `{"model":"embed-small","input":["hello","world"]}`, nil)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d body=%s", resp.StatusCode, raw)
	}
	if gotPath != "/v1/embeddings" || gotModel != "embed-upstream" {
		t.Fatalf("upstream request mismatch path=%q model=%q", gotPath, gotModel)
	}
	if resp.Header.Get("X-Provider") != "local-embed" {
		t.Fatalf("missing X-Provider header, got %q", resp.Header.Get("X-Provider"))
	}
	if !strings.Contains(string(raw), `"embedding":[0.1,0.2]`) {
		t.Fatalf("response body not proxied: %s", raw)
	}
	tokens, cost := gw.quota.UsageSnapshot("env-static")
	if tokens != 3 || cost <= 0 {
		t.Fatalf("usage not recorded: tokens=%d cost=%v", tokens, cost)
	}
}

func TestEmbeddingsHandlerValidatesInput(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be called for invalid input")
	}))
	defer upstream.Close()
	st := newFakeGatewayStore()
	cfg := config.GatewayConfig{
		APIKeys: "sk-static-embed2", TimeoutSeconds: 5, DefaultMaxConcurrency: 2,
		Providers: []config.ProviderConfig{{Name: "p", Type: "openai_compatible", BaseURL: upstream.URL}},
		Models:    []config.ModelConfig{{Alias: "embed-small", ModelType: "embedding", Bindings: []config.ModelProviderBinding{{Provider: "p"}}}},
	}
	gw := New(cfg, st)
	srv := httptest.NewServer(gw.EmbeddingsHandler())
	defer srv.Close()

	for _, body := range []string{
		`{"model":"embed-small"}`,
		`{"model":"embed-small","input":""}`,
		`{"model":"embed-small","input":[]}`,
		`{"model":"embed-small","input":["ok",""]}`,
	} {
		resp := chatRequest(t, http.MethodPost, srv.URL, "sk-static-embed2", body, nil)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "invalid_input") {
			t.Fatalf("body=%s want 400 invalid_input, got %d %s", body, resp.StatusCode, raw)
		}
	}
}

func TestUpstreamEmbeddingsURL(t *testing.T) {
	cases := map[string]string{
		"http://vllm:8000": "http://vllm:8000/v1/embeddings",
		"https://dashscope.aliyuncs.com/compatible-mode": "https://dashscope.aliyuncs.com/compatible-mode/v1/embeddings",
		"https://ark.cn-beijing.volces.com/api/v3":       "https://ark.cn-beijing.volces.com/api/v3/embeddings",
		"https://example.com/openai/v1/":                 "https://example.com/openai/v1/embeddings",
	}
	for in, want := range cases {
		if got := upstreamEmbeddingsURL(in); got != want {
			t.Errorf("upstreamEmbeddingsURL(%q)=%q, want %q", in, got, want)
		}
	}
}
