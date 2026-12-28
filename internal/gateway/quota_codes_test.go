package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/config"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"
)

func TestQuotaExceededCode(t *testing.T) {
	cases := map[string]string{
		"api key rpm limit exceeded":                          "rpm_limit_exceeded",
		"api key tpm limit exceeded":                          "tpm_limit_exceeded",
		"api key token budget exhausted":                      "budget_exhausted",
		"project proj-a tpm limit exceeded":                   "project_tpm_limit_exceeded",
		"project proj-a daily token budget exhausted":         "project_budget_exhausted",
		"some future quota denial without known token reason": "quota_exceeded",
	}
	for msg, want := range cases {
		if got := quotaExceededCode(msg); got != want {
			t.Errorf("quotaExceededCode(%q)=%q, want %q", msg, got, want)
		}
	}
}

func TestChatCompletions429ReturnsSubtypeCode(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{Content: "ok", PromptTokens: 2, OutputTokens: 1})
	st := newFakeGatewayStore()
	st.services["m1"] = &model.InferenceService{
		ID: "svc-m1", ModelName: "m1", ModelVersion: "v1", Engine: "vllm",
		Endpoint: mock.URL, Phase: model.InferencePhaseRunning,
	}
	plain := "sk-rpm-one"
	st.apiKeys[HashAPIKey(plain)] = &model.InferenceAPIKey{
		ID: "key-rpm-one", Name: "rpm-one", KeyPrefix: "sk-mi-test", KeyHash: HashAPIKey(plain),
		Project: "proj-a", Scopes: ports.DefaultScopes(), RPMLimit: 1, Enabled: true,
	}
	cfg := config.GatewayConfig{
		APIKeys: "sk-static", TimeoutSeconds: 5, QueueTimeoutMs: 200, DefaultMaxConcurrency: 2,
		Providers: []config.ProviderConfig{{Name: "p1", Type: "openai_compatible", BaseURL: mock.URL}},
		Models:    []config.ModelConfig{{Alias: "m1", Bindings: []config.ModelProviderBinding{{Provider: "p1"}}}},
	}
	gw := New(cfg, st)
	srv := httptest.NewServer(gw.ChatCompletionsHandler())
	defer srv.Close()

	body := `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`
	first := chatRequest(t, http.MethodPost, srv.URL, plain, body, nil)
	first.Body.Close()
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first request want 200, got %d", first.StatusCode)
	}
	second := chatRequest(t, http.MethodPost, srv.URL, plain, body, nil)
	raw, _ := io.ReadAll(second.Body)
	second.Body.Close()
	if second.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second request want 429, got %d body=%s", second.StatusCode, raw)
	}
	if second.Header.Get("Retry-After") == "" {
		t.Fatal("429 response should include Retry-After header")
	}
	var parsed struct {
		Error struct {
			Code string `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("decode 429 body: %v raw=%s", err, raw)
	}
	if parsed.Error.Type != "rate_limit_error" || parsed.Error.Code != "rpm_limit_exceeded" {
		t.Fatalf("want rate_limit_error/rpm_limit_exceeded, got %+v body=%s", parsed.Error, raw)
	}
	if strings.Contains(string(raw), "sk-rpm-one") {
		t.Fatal("response must not echo api key")
	}
}
