package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/config"
	"base/internal/model"
)

func TestCompletionsHandlerForwardsToUpstream(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"cmpl-1","object":"text_completion","model":"local-mlp","choices":[{"text":"3","index":0,"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`)
	}))
	defer upstream.Close()

	st := newFakeGatewayStore()
	st.services["local-mlp"] = &model.InferenceService{
		ID: "svc-mlp", ModelName: "local-mlp", ModelVersion: "v1", Engine: "pytorch_mlp",
		Backend: "external", Endpoint: upstream.URL, Phase: model.InferencePhaseRunning, MaxConcurrency: 2,
	}
	cfg := config.GatewayConfig{
		APIKeys: "sk-test", TimeoutSeconds: 5, QueueTimeoutMs: 200, DefaultMaxConcurrency: 2,
		Models: []config.ModelConfig{{Alias: "local-mlp", Bindings: []config.ModelProviderBinding{{Provider: "local", Weight: 100}}}},
	}
	gw := New(cfg, st)
	ts := httptest.NewServer(gw.CompletionsHandler())
	defer ts.Close()

	// 未鉴权必须拒绝
	resp, err := http.Post(ts.URL, "application/json", strings.NewReader(`{"model":"local-mlp","prompt":"1 2 3"}`))
	if err != nil {
		t.Fatalf("post failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without api key, got %d", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"model":"local-mlp","prompt":"1 2 3","max_tokens":4}`))
	req.Header.Set("Authorization", "Bearer sk-test")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Provider") != "local" || resp.Header.Get("X-Model-Version") != "v1" {
		t.Fatalf("unexpected routing headers: provider=%q version=%q", resp.Header.Get("X-Provider"), resp.Header.Get("X-Model-Version"))
	}
	if gotPath != "/v1/completions" {
		t.Fatalf("expected upstream path /v1/completions, got %q", gotPath)
	}
	if gotBody["model"] != "local-mlp" || gotBody["prompt"] != "1 2 3" {
		t.Fatalf("unexpected upstream payload: %#v", gotBody)
	}
	if !strings.Contains(string(body), `"text":"3"`) {
		t.Fatalf("unexpected completion response: %s", body)
	}
	waitFor(t, func() bool {
		logs, usages := st.saved()
		return len(logs) >= 1 && len(usages) >= 1
	})
	logs, usages := st.saved()
	if logs[0].Status != http.StatusOK || logs[0].Provider != "local" || logs[0].CompletionTokens != 1 {
		t.Fatalf("unexpected request log: %+v", logs[0])
	}
	if usages[0].TotalCost != 0 {
		t.Fatalf("unexpected usage cost: %+v", usages[0])
	}
}

func TestTritonEndpointsForwardAndAuthenticate(t *testing.T) {
	var gotInferPath string
	var gotInferBody map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/models/mlp-local/config":
			_, _ = io.WriteString(w, `{"name":"mlp-local","platform":"pytorch_mlp","max_batch_size":16}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v2/models/mlp-local/versions/v1/infer":
			gotInferPath = r.URL.Path
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotInferBody)
			_, _ = io.WriteString(w, `{"model_name":"mlp-local","model_version":"v1","outputs":[{"name":"output__0","shape":[1,2],"datatype":"FP32","data":[0.25,0.75]}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"NOT_FOUND","message":"missing"}}`)
		}
	}))
	defer upstream.Close()

	st := newFakeGatewayStore()
	st.services["mlp-local"] = &model.InferenceService{
		ID: "svc-triton", ModelName: "mlp-local", ModelVersion: "v1", Engine: "pytorch_mlp",
		Backend: "external", Endpoint: upstream.URL + "/v1", Phase: model.InferencePhaseRunning, MaxConcurrency: 2,
	}
	cfg := config.GatewayConfig{
		APIKeys: "sk-test", TimeoutSeconds: 5, QueueTimeoutMs: 200, DefaultMaxConcurrency: 2,
		Models: []config.ModelConfig{{Alias: "mlp-local", Bindings: []config.ModelProviderBinding{{Provider: "local", Weight: 100}}}},
	}
	gw := New(cfg, st)

	// health 免鉴权
	healthSrv := httptest.NewServer(gw.TritonHealthHandler())
	defer healthSrv.Close()
	for _, path := range []string{"/v2/health/live", "/v2/health/ready"} {
		resp, err := http.Get(healthSrv.URL + path)
		if err != nil {
			t.Fatalf("health request failed: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected %s 200, got %d", path, resp.StatusCode)
		}
	}

	modelsSrv := httptest.NewServer(gw.TritonModelsHandler())
	defer modelsSrv.Close()
	resp, err := http.Get(modelsSrv.URL)
	if err != nil {
		t.Fatalf("models request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected /v2/models 401 without key, got %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, modelsSrv.URL, nil)
	req.Header.Set("X-API-Key", "sk-test")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("models request failed: %v", err)
	}
	modelsBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(modelsBody), `"mlp-local"`) {
		t.Fatalf("unexpected models response: status=%d body=%s", resp.StatusCode, modelsBody)
	}

	configSrv := httptest.NewServer(gw.TritonModelConfigHandler())
	defer configSrv.Close()
	req = httptest.NewRequest(http.MethodGet, "http://example/v2/models/mlp-local/config", nil)
	req.Header.Set("X-API-Key", "sk-test")
	req = pathvar.WithVars(req, map[string]string{"model": "mlp-local"})
	rec := httptest.NewRecorder()
	gw.TritonModelConfigHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"max_batch_size":16`) {
		t.Fatalf("unexpected config proxy: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// infer 版本不匹配 -> 404 Triton 错误结构
	inferReq := httptest.NewRequest(http.MethodPost, "http://example/v2/models/mlp-local/versions/v9/infer", strings.NewReader(`{"inputs":[]}`))
	inferReq.Header.Set("X-API-Key", "sk-test")
	inferReq = pathvar.WithVars(inferReq, map[string]string{"model": "mlp-local", "version": "v9"})
	rec = httptest.NewRecorder()
	gw.TritonInferHandler().ServeHTTP(rec, inferReq)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"NOT_FOUND"`) {
		t.Fatalf("unexpected version mismatch response: status=%d body=%s", rec.Code, rec.Body.String())
	}

	inferPayload := `{"inputs":[{"name":"input__0","shape":[1,2],"datatype":"FP32","data":[1.0,2.0]}]}`
	inferReq = httptest.NewRequest(http.MethodPost, "http://example/v2/models/mlp-local/versions/v1/infer", strings.NewReader(inferPayload))
	inferReq.Header.Set("Authorization", "Bearer sk-test")
	inferReq = pathvar.WithVars(inferReq, map[string]string{"model": "mlp-local", "version": "v1"})
	rec = httptest.NewRecorder()
	gw.TritonInferHandler().ServeHTTP(rec, inferReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected infer 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotInferPath != "/v2/models/mlp-local/versions/v1/infer" {
		t.Fatalf("unexpected upstream infer path: %q", gotInferPath)
	}
	if !strings.Contains(rec.Body.String(), `"data":[0.25,0.75]`) {
		t.Fatalf("unexpected infer response: %s", rec.Body.String())
	}
	if inputs, ok := gotInferBody["inputs"].([]any); !ok || len(inputs) != 1 {
		t.Fatalf("upstream did not receive inputs: %#v", gotInferBody)
	}
	waitFor(t, func() bool {
		logs, _ := st.saved()
		return len(logs) >= 1
	})
}
