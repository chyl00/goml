package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/config"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"
	"base/internal/types"
)

// TestP0APIKeyScopesEnforcedOnCatalogAndInference 回归：
//   - models:list 仅可访问模型目录/配置，不能推理；目录结果按 AllowedModels 过滤；
//   - inference:invoke 仅可调用白名单模型，不能枚举模型目录；
//   - 空 Scopes 的 Key fail-closed（历史数据由迁移 043 回填）。
func TestP0APIKeyScopesEnforcedOnCatalogAndInference(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{Content: "scoped-ok", PromptTokens: 2, OutputTokens: 1})
	st := newFakeGatewayStore()
	st.services["allowed-model"] = &model.InferenceService{
		ID: "svc-allowed", ModelName: "allowed-model", ModelVersion: "v1", Engine: "vllm",
		Endpoint: mock.URL, Phase: model.InferencePhaseRunning,
	}
	st.services["other-model"] = &model.InferenceService{
		ID: "svc-other", ModelName: "other-model", ModelVersion: "v1", Engine: "vllm",
		Endpoint: mock.URL, Phase: model.InferencePhaseRunning,
	}
	addKey := func(plain string, scopes []string, allowedModels []string) {
		st.apiKeys[HashAPIKey(plain)] = &model.InferenceAPIKey{
			ID: "key-" + plain, Name: plain, KeyPrefix: "sk-mi-test", KeyHash: HashAPIKey(plain),
			Project: "proj-a", Scopes: scopes, AllowedModels: allowedModels, Enabled: true,
		}
	}
	addKey("sk-models-only", []string{ports.ScopeModelsList}, []string{"allowed-model"})
	addKey("sk-invoke-only", []string{ports.ScopeInferenceInvoke}, []string{"allowed-model"})
	addKey("sk-empty-scopes", nil, nil)

	cfg := config.GatewayConfig{
		APIKeys: "sk-static-admin-key", TimeoutSeconds: 5, QueueTimeoutMs: 200, DefaultMaxConcurrency: 2,
		Providers: []config.ProviderConfig{{Name: "p1", Type: "openai_compatible", BaseURL: mock.URL}},
		Models: []config.ModelConfig{
			{Alias: "allowed-model", Bindings: []config.ModelProviderBinding{{Provider: "p1"}}},
			{Alias: "other-model", Bindings: []config.ModelProviderBinding{{Provider: "p1"}}},
		},
	}
	gw := New(cfg, st)
	openAISrv := httptest.NewServer(gw.ModelsHandler())
	defer openAISrv.Close()
	tritonModelsSrv := httptest.NewServer(gw.TritonModelsHandler())
	defer tritonModelsSrv.Close()
	tritonConfigSrv := httptest.NewServer(gw.TritonModelConfigHandler())
	defer tritonConfigSrv.Close()
	chatSrv := httptest.NewServer(gw.ChatCompletionsHandler())
	defer chatSrv.Close()

	// 1) models:list: /v1/models 200 且只返回 allowed-model（本地 + 目录合并且去重）
	resp := chatRequest(t, http.MethodGet, openAISrv.URL, "sk-models-only", "", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models-only /v1/models want 200, got %d body=%s", resp.StatusCode, body)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	for _, m := range list.Data {
		if m.ID != "allowed-model" {
			t.Fatalf("model catalog leaked disallowed model %q: %s", m.ID, body)
		}
	}
	if len(list.Data) == 0 {
		t.Fatalf("expected allowed-model in filtered catalog, body=%s", body)
	}

	// 2) models:list: Triton /v2/models 过滤 + /v2/models/:model/config 白名单
	req, _ := http.NewRequest(http.MethodGet, tritonModelsSrv.URL, nil)
	req.Header.Set("X-API-Key", "sk-models-only")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	tritonBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(tritonBody), "allowed-model") || strings.Contains(string(tritonBody), "other-model") {
		t.Fatalf("triton catalog not filtered by AllowedModels: status=%d body=%s", resp.StatusCode, tritonBody)
	}
	req = httptest.NewRequest(http.MethodGet, tritonConfigSrv.URL+"/v2/models/other-model/config", nil)
	req.Header.Set("X-API-Key", "sk-models-only")
	req = pathvar.WithVars(req, map[string]string{"model": "other-model"})
	rec := httptest.NewRecorder()
	gw.TritonModelConfigHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "PERMISSION_DENIED") {
		t.Fatalf("config for disallowed model want 403, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3) models:list 不能调用推理（OpenAI / Triton / 批量受控入口）
	resp = chatRequest(t, http.MethodPost, chatSrv.URL, "sk-models-only", `{"model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`, nil)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "insufficient_scope") {
		t.Fatalf("models-only chat want 403 insufficient_scope, got %d body=%s", resp.StatusCode, body)
	}
	inferReq := httptest.NewRequest(http.MethodPost, "http://example/v2/models/allowed-model/infer", strings.NewReader(`{"inputs":[]}`))
	inferReq.Header.Set("X-API-Key", "sk-models-only")
	inferReq = pathvar.WithVars(inferReq, map[string]string{"model": "allowed-model"})
	rec = httptest.NewRecorder()
	gw.TritonInferHandler().ServeHTTP(rec, inferReq)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "PERMISSION_DENIED") {
		t.Fatalf("models-only triton infer want 403, got %d body=%s", rec.Code, rec.Body.String())
	}
	_, err = gw.PlaygroundCallWithIdentity(context.Background(), ports.Identity{
		APIKeyID: "key-models", Project: "proj-a", Scopes: []string{ports.ScopeModelsList},
	}, "127.0.0.1", types.PlaygroundReq{Model: "allowed-model"})
	if !errors.Is(err, ErrScopeNotAllowed) {
		t.Fatalf("PlaygroundCallWithIdentity missing invoke scope want ErrScopeNotAllowed, got %v", err)
	}

	// 4) inference:invoke: 不能列目录，但可调用白名单模型；非白名单模型 403
	resp = chatRequest(t, http.MethodGet, openAISrv.URL, "sk-invoke-only", "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("invoke-only /v1/models want 403, got %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, tritonModelsSrv.URL, nil)
	req.Header.Set("X-API-Key", "sk-invoke-only")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("invoke-only /v2/models want 403, got %d", resp.StatusCode)
	}
	resp = chatRequest(t, http.MethodPost, chatSrv.URL, "sk-invoke-only", `{"model":"other-model","messages":[{"role":"user","content":"hi"}]}`, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("invoke-only disallowed model want 403, got %d", resp.StatusCode)
	}
	resp = chatRequest(t, http.MethodPost, chatSrv.URL, "sk-invoke-only", `{"model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`, nil)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "scoped-ok") {
		t.Fatalf("invoke-only allowed model want 200, got %d body=%s", resp.StatusCode, body)
	}

	// 5) 空 Scopes fail-closed：目录与推理均 403
	for _, tc := range []struct{ key string }{{"sk-empty-scopes"}} {
		resp = chatRequest(t, http.MethodGet, openAISrv.URL, tc.key, "", nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("empty-scope key /v1/models want 403, got %d", resp.StatusCode)
		}
		resp = chatRequest(t, http.MethodPost, chatSrv.URL, tc.key, `{"model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("empty-scope key chat want 403, got %d", resp.StatusCode)
		}
	}
}
