package gateway

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"
	"base/internal/store"
)

type fakeGatewayStore struct {
	mu       sync.Mutex
	services map[string]*model.InferenceService
	apiKeys  map[string]*model.InferenceAPIKey
	logs     []*model.InferenceRequestLog
	usages   []*model.InferenceUsage
}

func newFakeGatewayStore() *fakeGatewayStore {
	return &fakeGatewayStore{
		services: map[string]*model.InferenceService{},
		apiKeys:  map[string]*model.InferenceAPIKey{},
	}
}

func (f *fakeGatewayStore) GetInferenceServiceByModel(_ context.Context, modelName string) (*model.InferenceService, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	svc, ok := f.services[modelName]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *svc
	return &cp, nil
}

func (f *fakeGatewayStore) ListActiveInferenceServices(_ context.Context) ([]*model.InferenceService, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.InferenceService, 0, len(f.services))
	for _, svc := range f.services {
		cp := *svc
		out = append(out, &cp)
	}
	return out, nil
}

func (f *fakeGatewayStore) LogInferenceRequest(_ context.Context, l *model.InferenceRequestLog) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *l
	f.logs = append(f.logs, &cp)
	return nil
}

func (f *fakeGatewayStore) SaveInferenceUsage(_ context.Context, u *model.InferenceUsage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *u
	f.usages = append(f.usages, &cp)
	return nil
}

func (f *fakeGatewayStore) GetInferenceAPIKeyByHash(_ context.Context, hash string) (*model.InferenceAPIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.apiKeys[hash]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *k
	return &cp, nil
}

func (f *fakeGatewayStore) saved() ([]*model.InferenceRequestLog, []*model.InferenceUsage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	logs := append([]*model.InferenceRequestLog(nil), f.logs...)
	usages := append([]*model.InferenceUsage(nil), f.usages...)
	return logs, usages
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not satisfied before timeout")
}

func newMockProviderServer(t *testing.T, opt provider.MockOptions) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(provider.NewMockUpstreamHandler(opt))
	t.Cleanup(ts.Close)
	return ts
}

func chatRequest(t *testing.T, method, url, apiKey, payload string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestFallbackAndCircuitBreakerAndForceProvider(t *testing.T) {
	var p1Hits atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p1Hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"p1 down"}}`))
	}))
	defer failSrv.Close()
	okSrv := newMockProviderServer(t, provider.MockOptions{Content: "from-p2", PromptTokens: 5, OutputTokens: 2})

	cfg := config.GatewayConfig{
		APIKeys:                        "sk-test",
		TimeoutSeconds:                 5,
		QueueTimeoutMs:                 200,
		DefaultMaxConcurrency:          4,
		CircuitBreakerFailureThreshold: 1,
		CircuitBreakerOpenSeconds:      30,
		MaxRetries:                     0,
		Providers: []config.ProviderConfig{
			{Name: "p1", Type: "openai_compatible", BaseURL: failSrv.URL},
			{Name: "p2", Type: "openai_compatible", BaseURL: okSrv.URL},
		},
		Models: []config.ModelConfig{{
			Alias: "chat-a",
			Bindings: []config.ModelProviderBinding{
				{Provider: "p1", UpstreamModel: "m1"},
				{Provider: "p2", UpstreamModel: "m2"},
			},
		}},
	}
	gw := New(cfg, newFakeGatewayStore())
	ts := httptest.NewServer(gw.ChatCompletionsHandler())
	defer ts.Close()
	resp := chatRequest(t, http.MethodPost, ts.URL, "sk-test", `{"model":"chat-a","messages":[{"role":"user","content":"hi"}]}`, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected fallback success 200, got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Provider") != "p2" {
		t.Fatalf("expected X-Provider p2, got %q", resp.Header.Get("X-Provider"))
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "from-p2") {
		t.Fatalf("unexpected body: %s", body)
	}
	if p1Hits.Load() != 1 {
		t.Fatalf("expected p1 called once (opened breaker), got %d", p1Hits.Load())
	}
	if st := gw.breaker.State("p1", "chat-a"); st != provider.BreakerOpen {
		t.Fatalf("expected p1 breaker open, got %v", st)
	}
	// 第二次：p1 熔断打开应被跳过，不再请求 p1
	req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"model":"chat-a","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer sk-test")
	// 指定首选已熔断的 p1：应跳过 p1 直接降级到 p2，不再打 p1
	req.Header.Set("X-Provider", "p1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected skip open circuit and fallback to p2 (200), got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Provider") != "p2" {
		t.Fatalf("expected fallback header p2, got %q", resp.Header.Get("X-Provider"))
	}
	if p1Hits.Load() != 1 {
		t.Fatalf("p1 should not be hit while circuit open, hits=%d", p1Hits.Load())
	}
	// 强制指定 p2 正常命中
	req2, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"model":"chat-a","messages":[]}`))
	req2.Header.Set("Authorization", "Bearer sk-test")
	req2.Header.Set("X-Provider", "p2")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || resp2.Header.Get("X-Provider") != "p2" {
		t.Fatalf("expected forced p2 success, got %d provider=%q", resp2.StatusCode, resp2.Header.Get("X-Provider"))
	}
	// 未知模型返回 404
	r404 := chatRequest(t, http.MethodPost, ts.URL, "sk-test", `{"model":"no-such-model","messages":[]}`, nil)
	defer r404.Body.Close()
	if r404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown model, got %d", r404.StatusCode)
	}
}

func TestStreamingLocalUsageCostLogging(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{
		Version: "v2", PromptTokens: 1000, OutputTokens: 500,
		StreamChunks: []string{"mock ", "reply", "!"},
	})
	st := newFakeGatewayStore()
	st.services["qwen-local"] = &model.InferenceService{
		ID: "svc-1", ModelName: "qwen-local", ModelVersion: "v2", Engine: "vllm",
		Backend: "external", Endpoint: mock.URL, Phase: model.InferencePhaseRunning,
		MaxConcurrency: 4,
	}
	cfg := config.GatewayConfig{
		APIKeys:               "sk-test",
		TimeoutSeconds:        5,
		QueueTimeoutMs:        500,
		DefaultMaxConcurrency: 4,
		Models: []config.ModelConfig{{
			Alias:         "qwen-local",
			Capabilities:  []string{"chat"},
			ContextWindow: 32768,
			Bindings: []config.ModelProviderBinding{{
				Provider: "local", Weight: 100,
				InputPricePerMillion: 1.0, OutputPricePerMillion: 2.0,
			}},
		}},
	}
	gw := New(cfg, st)
	ts := httptest.NewServer(gw.ChatCompletionsHandler())
	defer ts.Close()

	resp := chatRequest(t, http.MethodPost, ts.URL, "sk-test",
		`{"model":"qwen-local","stream":true,"messages":[{"role":"user","content":"hello gateway"}]}`, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Provider") != "local" || resp.Header.Get("X-Model-Version") != "v2" {
		t.Fatalf("unexpected routing headers: provider=%q version=%q", resp.Header.Get("X-Provider"), resp.Header.Get("X-Model-Version"))
	}
	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	if !strings.Contains(text, "data: [DONE]") || !strings.Contains(text, "mock ") {
		t.Fatalf("unexpected SSE body: %s", text)
	}
	waitFor(t, func() bool {
		logs, usages := st.saved()
		return len(logs) >= 1 && len(usages) >= 1
	})
	logs, usages := st.saved()
	l := logs[0]
	if l.Provider != "local" || l.ServiceID != "svc-1" || l.ModelVersion != "v2" || l.Status != 200 || !l.Stream {
		t.Fatalf("unexpected request log: %+v", l)
	}
	if l.PromptTokens != 1000 || l.CompletionTokens != 500 {
		t.Fatalf("expected upstream usage tokens 1000/500, got %d/%d", l.PromptTokens, l.CompletionTokens)
	}
	if l.TTFTMs <= 0 {
		t.Fatalf("expected TTFT > 0, got %v", l.TTFTMs)
	}
	wantCost := 1000.0/1e6*1.0 + 500.0/1e6*2.0
	if math.Abs(l.TotalCost-wantCost) > 1e-9 {
		t.Fatalf("expected cost %.6f, got %.6f", wantCost, l.TotalCost)
	}
	if len(usages) != 1 || usages[0].Provider != "local" || math.Abs(usages[0].TotalCost-wantCost) > 1e-9 {
		t.Fatalf("unexpected usage record: %+v", usages)
	}
	snap, ok := gw.Traffic("qwen-local")
	if !ok || snap.Requests != 1 || snap.Tokens != 1500 || snap.Inflight != 0 {
		t.Fatalf("unexpected traffic snapshot: ok=%v snap=%+v", ok, snap)
	}
}

func TestAPIKeyAuthWhitelistAndRPMQuota(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{Content: "ok", PromptTokens: 3, OutputTokens: 2})
	st := newFakeGatewayStore()
	plain := "sk-mi-test-key"
	st.apiKeys[HashAPIKey(plain)] = &model.InferenceAPIKey{
		ID: "key-1", Name: "proj-a key", KeyPrefix: "sk-mi-test", KeyHash: HashAPIKey(plain),
		Project: "proj-a", Scopes: ports.DefaultScopes(), AllowedModels: []string{"allowed-model"}, RPMLimit: 1,
		TokenBudget: 1000, Enabled: true,
	}
	cfg := config.GatewayConfig{
		APIKeys: "sk-static",
		Providers: []config.ProviderConfig{
			{Name: "p1", Type: "openai_compatible", BaseURL: mock.URL},
		},
		Models: []config.ModelConfig{
			{Alias: "allowed-model", Bindings: []config.ModelProviderBinding{{Provider: "p1"}}},
			{Alias: "other-model", Bindings: []config.ModelProviderBinding{{Provider: "p1"}}},
		},
	}
	gw := New(cfg, st)
	ts := httptest.NewServer(gw.ChatCompletionsHandler())
	defer ts.Close()

	// 缺少 Key -> 401
	r := chatRequest(t, http.MethodPost, ts.URL, "", `{"model":"allowed-model","messages":[]}`, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without key, got %d", r.StatusCode)
	}
	// 无效 Key -> 401
	r = chatRequest(t, http.MethodPost, ts.URL, "sk-invalid", `{"model":"allowed-model","messages":[]}`, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with invalid key, got %d", r.StatusCode)
	}
	// 模型白名单拒绝 -> 403
	r = chatRequest(t, http.MethodPost, ts.URL, plain, `{"model":"other-model","messages":[]}`, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 model not allowed, got %d", r.StatusCode)
	}
	// 首次允许 -> 200
	r = chatRequest(t, http.MethodPost, ts.URL, plain, `{"model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`, nil)
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !strings.Contains(string(body), "ok") {
		t.Fatalf("expected 200 allowed request, got %d body=%s", r.StatusCode, body)
	}
	waitFor(t, func() bool {
		logs, _ := st.saved()
		return len(logs) >= 1
	})
	logs, _ := st.saved()
	if logs[0].APIKeyID != "key-1" || logs[0].Project != "proj-a" {
		t.Fatalf("expected api key/project recorded in log, got %+v", logs[0])
	}
	// 第二次同 Key 触发 RPM=1 限流 -> 429
	r = chatRequest(t, http.MethodPost, ts.URL, plain, `{"model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rpm exceeded, got %d", r.StatusCode)
	}
	// 吊销后立即 401（缓存失效）
	st.apiKeys[HashAPIKey(plain)].Enabled = false
	gw.InvalidateAPIKeyCache()
	r = chatRequest(t, http.MethodPost, ts.URL, plain, `{"model":"allowed-model","messages":[]}`, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after key disabled, got %d", r.StatusCode)
	}
}

func TestModelsAndProviderCatalogAndEvaluate(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{Content: "Paris is the capital", PromptTokens: 10, OutputTokens: 4})
	st := newFakeGatewayStore()
	st.services["local-model"] = &model.InferenceService{
		ID: "svc-local", ModelName: "local-model", ModelVersion: "v1", Engine: "vllm",
		Endpoint: mock.URL, Phase: model.InferencePhaseRunning,
	}
	cfg := config.GatewayConfig{
		APIKeys: "sk-test",
		Providers: []config.ProviderConfig{
			{Name: "p1", Type: "openai_compatible", BaseURL: mock.URL},
		},
		Models: []config.ModelConfig{
			{Alias: "cloud-model", Capabilities: []string{"chat"}, ContextWindow: 4096,
				Bindings: []config.ModelProviderBinding{{Provider: "p1", UpstreamModel: "upstream-1", InputPricePerMillion: 1, OutputPricePerMillion: 2}}},
			{Alias: "local-model", Bindings: []config.ModelProviderBinding{{Provider: "local"}}},
		},
	}
	gw := New(cfg, st)
	ts := httptest.NewServer(gw.ModelsHandler())
	defer ts.Close()
	resp := chatRequest(t, http.MethodGet, ts.URL+"/v1/models", "sk-test", "", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var modelsResp struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&modelsResp); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, d := range modelsResp.Data {
		ids[d.ID] = true
	}
	if !ids["local-model"] || !ids["cloud-model"] {
		t.Fatalf("expected merged models local + cloud, got %+v", ids)
	}
	catalog := gw.ProviderCatalog()
	if len(catalog) != 1 || catalog[0].Name != "p1" {
		t.Fatalf("unexpected provider catalog: %+v", catalog)
	}
	mcat := gw.ModelCatalog()
	if len(mcat) != 2 {
		t.Fatalf("unexpected model catalog: %+v", mcat)
	}
	// 评测：走真实路由，expected 命中 + 成本计算
	summary, err := gw.Evaluate(context.Background(), "cloud-model", []providerEvalSample{
		{Input: "capital of France?", Expected: "paris"},
		{Input: "say hello", Expected: "zzz"},
	}, 64, 0)
	if err != nil {
		t.Fatal(err)
	}
	if summary.TotalSamples != 2 || summary.PassedSamples != 1 || math.Abs(summary.PassRate-0.5) > 1e-9 {
		t.Fatalf("unexpected eval summary: %+v", summary)
	}
	wantCostPerSample := 10.0/1e6*1.0 + 4.0/1e6*2.0
	if math.Abs(summary.TotalCost-wantCostPerSample*2) > 1e-9 {
		t.Fatalf("unexpected eval cost: %v", summary.TotalCost)
	}
	if summary.Items[0].Provider != "p1" || summary.Items[0].Version != "v1" && summary.Items[0].Version != "" {
		t.Fatalf("unexpected eval item: %+v", summary.Items[0])
	}
}

// 避免在 gateway 包内直接依赖 gateway.EvalSample（同包），用别名提高可读性
type providerEvalSample = EvalSample

func TestCanaryAutoRollbackOnErrors(t *testing.T) {
	var canaryHits, stableHits atomic.Int32
	canarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		canaryHits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"canary bad"}`))
	}))
	defer canarySrv.Close()
	stableSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stableHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"stable-ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`))
	}))
	defer stableSrv.Close()

	cfg := config.GatewayConfig{
		APIKeys:                        "sk-test",
		TimeoutSeconds:                 5,
		QueueTimeoutMs:                 200,
		DefaultMaxConcurrency:          4,
		CanaryAutoRollback:             true,
		CanaryMinRequests:              2,
		CanaryMaxErrorRate:             0.5,
		CanaryCooldownSeconds:          60,
		CanaryMaxAvgLatencyMs:          0,
		CircuitBreakerFailureThreshold: 100, // 避免熔断干扰 Canary 自动回滚验证
		Providers: []config.ProviderConfig{
			{Name: "p_canary", Type: "openai_compatible", BaseURL: canarySrv.URL},
			{Name: "p_stable", Type: "openai_compatible", BaseURL: stableSrv.URL},
		},
		Models: []config.ModelConfig{{
			Alias: "chat-canary",
			Bindings: []config.ModelProviderBinding{
				{Provider: "p_stable", Weight: 100},
				{Provider: "p_canary", Weight: 100, Canary: true},
			},
		}},
	}
	gw := New(cfg, newFakeGatewayStore())
	ts := httptest.NewServer(gw.ChatCompletionsHandler())
	defer ts.Close()

	// 两次强制 Canary：Canary 失败 → 自动降级 stable 返回 200；第二次后触发自动回滚
	for i := 0; i < 2; i++ {
		resp := chatRequest(t, http.MethodPost, ts.URL, "sk-test",
			`{"model":"chat-canary","messages":[{"role":"user","content":"hi"}]}`, map[string]string{"X-Canary": "true"})
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Provider") != "p_stable" || !strings.Contains(string(body), "stable-ok") {
			t.Fatalf("expected fallback to stable 200, got %d provider=%q body=%s", resp.StatusCode, resp.Header.Get("X-Provider"), body)
		}
	}
	if canaryHits.Load() != 2 || stableHits.Load() != 2 {
		t.Fatalf("expected 2 canary failures + 2 stable fallbacks, got canary=%d stable=%d", canaryHits.Load(), stableHits.Load())
	}
	if !gw.canary.IsDisabled("chat-canary", "p_canary") {
		t.Fatalf("expected canary route to be rolled back after threshold")
	}
	// 回滚后即使带 X-Canary 也不再打 Canary，直接 stable
	resp := chatRequest(t, http.MethodPost, ts.URL, "sk-test",
		`{"model":"chat-canary","messages":[]}`, map[string]string{"X-Canary": "true"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Provider") != "p_stable" {
		t.Fatalf("expected stable 200 after rollback, got %d provider=%q", resp.StatusCode, resp.Header.Get("X-Provider"))
	}
	if canaryHits.Load() != 2 {
		t.Fatalf("canary should not receive traffic during rollback cooldown, hits=%d", canaryHits.Load())
	}
	gw.canary.Reset("chat-canary", "p_canary")
	if gw.canary.IsDisabled("chat-canary", "p_canary") {
		t.Fatalf("expected manual reset to clear rollback")
	}
}

func TestUpstreamChatURL(t *testing.T) {
	cases := map[string]string{
		"https://dashscope.aliyuncs.com/compatible-mode": "https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
		"https://ark.cn-beijing.volces.com/api/v3":       "https://ark.cn-beijing.volces.com/api/v3/chat/completions",
		"https://api.openai.com/v1":                      "https://api.openai.com/v1/chat/completions",
		"http://127.0.0.1:8000/":                         "http://127.0.0.1:8000/v1/chat/completions",
	}
	for base, want := range cases {
		if got := upstreamChatURL(base); got != want {
			t.Errorf("upstreamChatURL(%q)=%q want %q", base, got, want)
		}
	}
}
