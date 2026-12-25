package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestInferenceServiceLifecycle 验证推理服务提交幂等、默认值、更新版本、扩缩容与删除
func TestInferenceServiceLifecycle(t *testing.T) {
	srv, db := setupServer(t)
	defer srv.Close()

	id := fmt.Sprintf("isvc-test-%d", time.Now().UnixNano())
	model := fmt.Sprintf("mock-model-%d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"id":%q,"modelName":%q,"backend":"k8s","image":"mini-mock-llm:latest","replicas":1,"minReplicas":1,"maxReplicas":3,"maxConcurrency":2,"submitter":"tester"}`, id, model)

	resp, err := http.Post(srv.URL+"/api/v1/inference-services", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("submit: want 201, got %d", resp.StatusCode)
	}
	var env struct {
		Data struct {
			ID             string `json:"id"`
			Phase          string `json:"phase"`
			Engine         string `json:"engine"`
			ModelVersion   string `json:"modelVersion"`
			Port           int32  `json:"port"`
			ServiceType    string `json:"serviceType"`
			MaxConcurrency int    `json:"maxConcurrency"`
			HealthPath     string `json:"healthPath"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Data.Phase != "Pending" || env.Data.Engine != "vllm" || env.Data.ModelVersion != "v1" ||
		env.Data.Port != 8000 || env.Data.ServiceType != "NodePort" || env.Data.MaxConcurrency != 2 || env.Data.HealthPath != "/health" {
		t.Errorf("unexpected defaults: %+v", env.Data)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM inference_service WHERE id=$1`, id)
	})

	// 幂等重复提交 → 200
	resp2, _ := http.Post(srv.URL+"/api/v1/inference-services", "application/json", bytes.NewReader([]byte(body)))
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("repeat submit: want 200, got %d", resp2.StatusCode)
	}
	resp2.Body.Close()

	// 同 modelName 不同 id → 409
	dup := fmt.Sprintf(`{"id":%q,"modelName":%q,"backend":"k8s","image":"mini-mock-llm:latest"}`, id+"-2", model)
	respDup, _ := http.Post(srv.URL+"/api/v1/inference-services", "application/json", bytes.NewReader([]byte(dup)))
	if respDup.StatusCode != http.StatusConflict {
		t.Errorf("duplicate modelName: want 409, got %d", respDup.StatusCode)
	}
	respDup.Body.Close()

	// PUT 更新版本（模拟滚动更新）→ modelVersion=v2
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/inference-services/"+id,
		bytes.NewReader([]byte(`{"modelVersion":"v2","env":{"MODEL_VERSION":"v2"}}`)))
	req.Header.Set("Content-Type", "application/json")
	respUpd, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if respUpd.StatusCode != http.StatusOK {
		t.Errorf("update: want 200, got %d", respUpd.StatusCode)
	}
	var upd struct {
		Data struct {
			ModelVersion string `json:"modelVersion"`
		} `json:"data"`
	}
	_ = json.NewDecoder(respUpd.Body).Decode(&upd)
	respUpd.Body.Close()
	if upd.Data.ModelVersion != "v2" {
		t.Errorf("update: want modelVersion v2, got %q", upd.Data.ModelVersion)
	}

	// 手动扩缩容 → replicas=3
	respScale, err := http.Post(srv.URL+"/api/v1/inference-services/"+id+"/scale", "application/json",
		bytes.NewReader([]byte(`{"replicas":3}`)))
	if err != nil {
		t.Fatalf("scale: %v", err)
	}
	var scaled struct {
		Data struct {
			Replicas int32 `json:"replicas"`
		} `json:"data"`
	}
	_ = json.NewDecoder(respScale.Body).Decode(&scaled)
	respScale.Body.Close()
	if respScale.StatusCode != http.StatusOK || scaled.Data.Replicas != 3 {
		t.Errorf("scale: status=%d replicas=%d", respScale.StatusCode, scaled.Data.Replicas)
	}

	// 删除 → 200，再查 404
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/inference-services/"+id, nil)
	respDel, _ := http.DefaultClient.Do(delReq)
	if respDel.StatusCode != http.StatusOK {
		t.Errorf("delete: want 200, got %d", respDel.StatusCode)
	}
	respDel.Body.Close()
	respGet, _ := http.Get(srv.URL + "/api/v1/inference-services/" + id)
	if respGet.StatusCode != http.StatusNotFound {
		t.Errorf("get after delete: want 404, got %d", respGet.StatusCode)
	}
	respGet.Body.Close()
}

// TestInferenceValidation 验证参数校验
func TestInferenceValidation(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	cases := []struct {
		name string
		body string
	}{
		{"missing modelName", `{"id":"bad-1","backend":"k8s","image":"mini-mock-llm:latest"}`},
		{"external missing endpoint", `{"id":"bad-2","modelName":"m2","backend":"external"}`},
		{"k8s missing image", `{"id":"bad-3","modelName":"m3","backend":"k8s"}`},
		{"invalid backend", `{"id":"bad-4","modelName":"m4","backend":"vm"}`},
	}
	for _, tc := range cases {
		resp, err := http.Post(srv.URL+"/api/v1/inference-services", "application/json", bytes.NewReader([]byte(tc.body)))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: want 422, got %d", tc.name, resp.StatusCode)
		}
	}
}

// TestGatewayRoutingAndStreaming 验证网关 API Key 鉴权、模型路由、SSE 流式透传与 TTFT/TPOT/token 采集
func TestGatewayRoutingAndStreaming(t *testing.T) {
	srv, db := setupServer(t)
	defer srv.Close()

	// 模拟上游 OpenAI 兼容流式推理服务
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cmpl-1","choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for i, tok := range []string{"hel", "lo", " world"} {
			chunk := fmt.Sprintf(`{"id":"cmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":%q}}]}`, tok)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
			if i == 0 {
				time.Sleep(15 * time.Millisecond)
			}
		}
		_, _ = w.Write([]byte(`data: {"id":"cmpl-1","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer upstream.Close()

	id := fmt.Sprintf("isvc-gw-%d", time.Now().UnixNano())
	model := fmt.Sprintf("gw-model-%d", time.Now().UnixNano())
	// 直接插入 external 推理服务并置 Running（避免走 CRD）
	if _, err := db.ExecContext(context.Background(), `INSERT INTO inference_service
		(id, name, model_name, model_version, engine, backend, endpoint, health_path, max_concurrency, phase)
		VALUES ($1,$1,$2,'v1','mock','external',$3,'/health',1,'Running')
		ON CONFLICT (id) DO UPDATE SET phase='Running', endpoint=$3`, id, model, upstream.URL); err != nil {
		t.Fatalf("insert running service: %v", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM inference_service WHERE id=$1`, id) })

	// 1) 无 API Key → 401
	respNoAuth, _ := http.Post(srv.URL+"/v1/chat/completions", "application/json",
		bytes.NewReader([]byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, model))))
	if respNoAuth.StatusCode != http.StatusUnauthorized {
		t.Errorf("no api key: want 401, got %d", respNoAuth.StatusCode)
	}
	respNoAuth.Body.Close()

	// 2) /v1/models 聚合 Running 服务
	reqModels, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/models", nil)
	reqModels.Header.Set("Authorization", "Bearer sk-test")
	respModels, _ := http.DefaultClient.Do(reqModels)
	var modelsResp struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(respModels.Body).Decode(&modelsResp)
	respModels.Body.Close()
	if respModels.StatusCode != http.StatusOK || modelsResp.Object != "list" {
		t.Errorf("/v1/models: status=%d object=%s", respModels.StatusCode, modelsResp.Object)
	}
	found := false
	for _, m := range modelsResp.Data {
		if m.ID == model {
			found = true
		}
	}
	if !found {
		t.Errorf("/v1/models: model %s not listed", model)
	}

	// 3) 流式转发 + TTFT/TPOT + 请求日志
	body := fmt.Sprintf(`{"model":%q,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, model)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: want 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("stream content-type: %q", resp.Header.Get("Content-Type"))
	}
	scanner := bufio.NewScanner(resp.Body)
	lines := 0
	done := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			lines++
			if strings.TrimSpace(strings.TrimPrefix(line, "data:")) == "[DONE]" {
				done = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Errorf("stream scan error: %v", err)
	}
	resp.Body.Close()
	if !done || lines < 3 {
		t.Errorf("stream incomplete: done=%v lines=%d", done, lines)
	}

	// 等待异步日志落库
	time.Sleep(150 * time.Millisecond)
	var count int
	var ttft, tpot float64
	var completion int
	if err := db.QueryRow(`SELECT count(*), coalesce(max(ttft_ms),0), coalesce(max(tpot_ms),0), coalesce(max(completion_tokens),0)
		FROM inference_request_log WHERE model=$1 AND status=200 AND stream=true`, model).Scan(&count, &ttft, &tpot, &completion); err != nil {
		t.Fatalf("query log: %v", err)
	}
	if count == 0 {
		t.Errorf("expected inference_request_log entry")
	}
	if ttft <= 0 || tpot <= 0 || completion != 3 {
		t.Errorf("metrics capture: ttft=%v tpot=%v completion=%d", ttft, tpot, completion)
	}

	// 4) 非流式转发
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
		bytes.NewReader([]byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, model))))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-API-Key", "sk-test")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("non-stream: %v", err)
	}
	var out map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&out); err != nil || resp2.StatusCode != 200 {
		t.Errorf("non-stream: status=%d err=%v", resp2.StatusCode, err)
	}
	resp2.Body.Close()

	// 5) 未知模型 → 404
	req3, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
		bytes.NewReader([]byte(`{"model":"no-such-model","messages":[]}`)))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("Authorization", "Bearer sk-test")
	resp3, _ := http.DefaultClient.Do(req3)
	if resp3.StatusCode != http.StatusNotFound {
		t.Errorf("unknown model: want 404, got %d", resp3.StatusCode)
	}
	resp3.Body.Close()

	// 6) 网关统计 API
	reqStats, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/inference/stats", nil)
	respStats, _ := http.DefaultClient.Do(reqStats)
	if respStats.StatusCode != http.StatusOK {
		t.Errorf("stats API: got %d", respStats.StatusCode)
	}
	respStats.Body.Close()
}
