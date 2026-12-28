package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"base/internal/config"
	"base/internal/provider"
)

func TestModelRateLimitRPMEnforced(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{Content: "ok", PromptTokens: 1, OutputTokens: 1})
	st := newFakeGatewayStore()
	cfg := config.GatewayConfig{
		APIKeys: "sk-static-rpm", TimeoutSeconds: 5, QueueTimeoutMs: 200, DefaultMaxConcurrency: 2,
		Providers: []config.ProviderConfig{{Name: "p1", Type: "openai_compatible", BaseURL: mock.URL}},
		Models: []config.ModelConfig{{
			Alias: "limited-model", ModelType: "chat", RateLimitRPM: 1,
			Bindings: []config.ModelProviderBinding{{Provider: "p1"}},
		}},
	}
	gw := New(cfg, st)
	srv := httptest.NewServer(gw.ChatCompletionsHandler())
	defer srv.Close()

	body := `{"model":"limited-model","messages":[{"role":"user","content":"hi"}]}`
	first := chatRequest(t, http.MethodPost, srv.URL, "sk-static-rpm", body, nil)
	first.Body.Close()
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first request want 200, got %d", first.StatusCode)
	}
	second := chatRequest(t, http.MethodPost, srv.URL, "sk-static-rpm", body, nil)
	raw, _ := io.ReadAll(second.Body)
	second.Body.Close()
	if second.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second request want 429, got %d body=%s", second.StatusCode, raw)
	}
	if second.Header.Get("Retry-After") == "" {
		t.Fatal("model RPM 429 should include Retry-After")
	}
	var parsed struct {
		Error struct {
			Code string `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Error.Type != "rate_limit_error" || parsed.Error.Code != "model_rpm_limit_exceeded" {
		t.Fatalf("want rate_limit_error/model_rpm_limit_exceeded, got %+v body=%s", parsed.Error, raw)
	}
}
