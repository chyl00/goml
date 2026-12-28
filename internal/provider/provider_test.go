package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"base/internal/config"
)

func TestRegistryLookupLocalAndCloudFallbackWithEnvKey(t *testing.T) {
	t.Setenv("TEST_DASHSCOPE_KEY", "sk-env-test")
	cfg := config.GatewayConfig{
		Providers: []config.ProviderConfig{
			{Name: "bailian", Type: "bailian", BaseURL: "https://dashscope.example/compatible-mode", APIKeyEnv: "TEST_DASHSCOPE_KEY", TimeoutSeconds: 30},
			{Name: "ark", Type: "volcengine_ark", BaseURL: "https://ark.example/api/v3", APIKeyEnv: "TEST_MISSING_ARK_KEY"},
			{Name: "local-vllm", Type: "local_vllm", BaseURL: "http://127.0.0.1:8000"},
			{Name: "off", Type: "openai_compatible", BaseURL: "http://off", Disabled: true},
		},
		Models: []config.ModelConfig{{
			Alias: "chat-model", Description: "chat model for tests", Capabilities: []string{"chat"}, ContextWindow: 8192,
			Bindings: []config.ModelProviderBinding{
				{Provider: "local", Weight: 90},
				{Provider: "bailian", UpstreamModel: "qwen-turbo", Weight: 10, Canary: true, InputPricePerMillion: 0.3, OutputPricePerMillion: 0.6},
				{Provider: "ark", UpstreamModel: "doubao", Weight: 100},
				{Provider: "off"},
			},
		}},
	}
	reg := NewRegistry(cfg)
	plan := reg.Lookup("chat-model")
	if plan.Local == nil || plan.Local.Weight != 90 {
		t.Fatalf("expected local binding weight 90, got %+v", plan.Local)
	}
	if !plan.Model.HasLocal {
		t.Fatalf("expected HasLocal true")
	}
	// ark 缺密钥、off 被禁用，均不应产生云路由
	if len(plan.Cloud) != 1 {
		t.Fatalf("expected 1 cloud route (bailian only), got %d: %+v", len(plan.Cloud), plan.Cloud)
	}
	rt := plan.Cloud[0]
	if rt.Provider != "bailian" || rt.UpstreamModel != "qwen-turbo" || rt.APIKey != "sk-env-test" {
		t.Fatalf("unexpected route: %+v", rt)
	}
	if !rt.Canary || rt.Weight != 10 || rt.Price.InputPerMillion != 0.3 || rt.Price.OutputPerMillion != 0.6 {
		t.Fatalf("unexpected canary/price: %+v", rt)
	}
	// 脱敏：ProviderInfos 不暴露 APIKey 字段，只暴露 HasKey/Healthy
	infos := reg.ProviderInfos()
	if len(infos) != 4 {
		t.Fatalf("expected 4 provider infos, got %d", len(infos))
	}
	for _, info := range infos {
		switch info.Name {
		case "bailian":
			if !info.HasKey || !info.Healthy {
				t.Fatalf("bailian should be configured with key: %+v", info)
			}
		case "ark":
			if info.HasKey || info.Healthy {
				t.Fatalf("ark should be skipped without env key: %+v", info)
			}
		case "local-vllm":
			if !info.Healthy {
				t.Fatalf("local_vllm without key should be healthy: %+v", info)
			}
		case "off":
			if !info.Disabled || info.Healthy {
				t.Fatalf("disabled provider should not be healthy: %+v", info)
			}
		}
	}
	models := reg.ModelInfos()
	if len(models) != 1 || models[0].Alias != "chat-model" || models[0].Description != "chat model for tests" || len(models[0].Providers) != 2 {
		t.Fatalf("unexpected model catalog: %+v", models)
	}
	if len(models[0].Routes) != 2 {
		t.Fatalf("expected 2 usable routes (local + bailian), got %+v", models[0].Routes)
	}
	var sawLocal, sawBailian bool
	for _, rt := range models[0].Routes {
		switch rt.Provider {
		case "local":
			sawLocal = rt.Local && rt.Weight == 90 && rt.ProviderType == "local_vllm"
		case "bailian":
			sawBailian = !rt.Local && rt.UpstreamModel == "qwen-turbo" && rt.ProviderType == "bailian" && rt.Weight == 10 && rt.Canary && rt.Price.InputPerMillion == 0.3 && rt.Price.OutputPerMillion == 0.6
		}
	}
	if !sawLocal || !sawBailian {
		t.Fatalf("expected local and bailian route metadata, got %+v", models[0].Routes)
	}
	if !reg.HasModel("chat-model") || reg.HasModel("unknown") {
		t.Fatalf("HasModel mismatch")
	}
}

func TestOpenAICompatibleWithoutKeyAllowed(t *testing.T) {
	reg := NewRegistry(config.GatewayConfig{
		Providers: []config.ProviderConfig{{Name: "inhouse", Type: "openai_compatible", BaseURL: "http://inhouse:8000"}},
		Models:    []config.ModelConfig{{Alias: "m", Bindings: []config.ModelProviderBinding{{Provider: "inhouse"}}}},
	})
	plan := reg.Lookup("m")
	if len(plan.Cloud) != 1 {
		t.Fatalf("expected openai_compatible route without key, got %+v", plan.Cloud)
	}
	if plan.Cloud[0].Weight != 100 || plan.Cloud[0].UpstreamModel != "m" {
		t.Fatalf("expected default weight/upstream model, got %+v", plan.Cloud[0])
	}
}

func TestBreakerStateTransitions(t *testing.T) {
	b := NewBreaker(2, 30)
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }

	if ok, st := b.Allow("p", "m"); !ok || st != BreakerClosed {
		t.Fatalf("initial allow expected closed, got ok=%v st=%v", ok, st)
	}
	if st := b.RecordFailure("p", "m"); st != BreakerClosed {
		t.Fatalf("1 failure should stay closed, got %v", st)
	}
	if st := b.RecordFailure("p", "m"); st != BreakerOpen {
		t.Fatalf("2 failures should open, got %v", st)
	}
	if ok, st := b.Allow("p", "m"); ok || st != BreakerOpen {
		t.Fatalf("open breaker should reject, got ok=%v st=%v", ok, st)
	}
	now = now.Add(31 * time.Second)
	if ok, st := b.Allow("p", "m"); !ok || st != BreakerHalfOpen {
		t.Fatalf("expired breaker should allow one half-open probe, got ok=%v st=%v", ok, st)
	}
	// 半开状态只放行一个探测请求
	if ok, _ := b.Allow("p", "m"); ok {
		t.Fatalf("half-open should only allow a single probe")
	}
	// 探测失败立即重新打开
	if st := b.RecordFailure("p", "m"); st != BreakerOpen {
		t.Fatalf("half-open probe failure should reopen, got %v", st)
	}
	now = now.Add(31 * time.Second)
	if ok, _ := b.Allow("p", "m"); !ok {
		t.Fatalf("expected half-open probe after cooldown")
	}
	b.RecordSuccess("p", "m")
	if ok, st := b.Allow("p", "m"); !ok || st != BreakerClosed {
		t.Fatalf("success should close breaker, got ok=%v st=%v", ok, st)
	}
	if st := b.State("p", "m"); st != BreakerClosed {
		t.Fatalf("expected closed state, got %v", st)
	}
}

func TestMockUpstreamNonStreamAndStream(t *testing.T) {
	handler := NewMockUpstreamHandler(MockOptions{
		Model: "mock-a", Version: "v2", Content: "hello world", PromptTokens: 7, OutputTokens: 4,
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	// 非流式
	resp, err := httpPostJSON(t, ts.URL+"/v1/chat/completions", `{"model":"alias","stream":false}`)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["model"] != "alias" {
		t.Fatalf("expected forwarded model alias, got %v", out["model"])
	}
	usage := out["usage"].(map[string]any)
	if usage["prompt_tokens"].(float64) != 7 || usage["completion_tokens"].(float64) != 4 {
		t.Fatalf("unexpected usage: %+v", usage)
	}

	// 流式
	stream := NewMockUpstreamHandler(MockOptions{Model: "mock-a", StreamChunks: []string{"a", "b", "c"}})
	sts := httptest.NewServer(stream)
	defer sts.Close()
	sresp, err := httpPostJSON(t, sts.URL+"/v1/chat/completions", `{"model":"alias","stream":true}`)
	if err != nil {
		t.Fatal(err)
	}
	defer sresp.Body.Close()
	raw, _ := io.ReadAll(sresp.Body)
	text := string(raw)
	if !strings.Contains(text, "data: [DONE]") || !strings.Contains(text, `"content":"a"`) || !strings.Contains(text, `"prompt_tokens":6`) {
		t.Fatalf("unexpected stream output: %s", text)
	}

	// 失败注入
	fail := httptest.NewServer(NewMockUpstreamHandler(MockOptions{FailStatus: 503, FailBody: `{"error":"down"}`}))
	defer fail.Close()
	fresp, err := httpPostJSON(t, fail.URL+"/v1/chat/completions", `{"stream":false}`)
	if err != nil {
		t.Fatal(err)
	}
	defer fresp.Body.Close()
	if fresp.StatusCode != 503 {
		t.Fatalf("expected 503, got %d", fresp.StatusCode)
	}
}

func httpPostJSON(t *testing.T, url, body string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return http.DefaultClient.Do(req)
}
