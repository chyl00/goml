package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// TestPipelineSubmitGet 验证流水线提交幂等、详情与默认值
func TestPipelineSubmitGet(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	id := fmt.Sprintf("pipe-%d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"id":%q,"name":"smoke-pipeline","modelName":"test-model","minAccuracy":0.8,"config":"epochs: 1\n","submitter":"tester"}`, id)

	resp, err := http.Post(srv.URL+"/api/v1/pipelines", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("submit pipeline: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("first submit: want 201, got %d", resp.StatusCode)
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			ID          string  `json:"id"`
			Phase       string  `json:"phase"`
			ModelName   string  `json:"modelName"`
			MinAccuracy float64 `json:"minAccuracy"`
			Workers     int     `json:"workers"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode submit: %v", err)
	}
	if env.Data.Phase != "Pending" || env.Data.ModelName != "test-model" || env.Data.MinAccuracy != 0.8 || env.Data.Workers != 1 {
		t.Errorf("unexpected pipeline resp: %+v", env.Data)
	}

	// 幂等：重复提交返回 200
	resp2, err := http.Post(srv.URL+"/api/v1/pipelines", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("second submit: want 200, got %d", resp2.StatusCode)
	}

	// 详情
	resp3, err := http.Get(srv.URL + "/api/v1/pipelines/" + id)
	if err != nil {
		t.Fatalf("get pipeline: %v", err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Errorf("get pipeline: want 200, got %d", resp3.StatusCode)
	}
}

// TestPipelineValidation 验证参数校验与非法重试冲突
func TestPipelineValidation(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	// 缺少 modelName → 422
	resp, err := http.Post(srv.URL+"/api/v1/pipelines", "application/json", bytes.NewReader([]byte(`{"id":"bad-pipe-1"}`)))
	if err != nil {
		t.Fatalf("post invalid pipeline: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("missing modelName: want 422, got %d", resp.StatusCode)
	}

	// minAccuracy 越界 → 422
	resp2, err := http.Post(srv.URL+"/api/v1/pipelines", "application/json", bytes.NewReader([]byte(`{"id":"bad-pipe-2","modelName":"m","minAccuracy":1.5}`)))
	if err != nil {
		t.Fatalf("post invalid minAccuracy: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("invalid minAccuracy: want 422, got %d", resp2.StatusCode)
	}

	// 对 Pending 流水线重试 → 409
	id := fmt.Sprintf("pipe-retry-%d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"id":%q,"modelName":"m","config":"epochs: 1\n"}`, id)
	r3, err := http.Post(srv.URL+"/api/v1/pipelines", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("submit pipeline: %v", err)
	}
	r3.Body.Close()
	resp4, err := http.Post(srv.URL+"/api/v1/pipelines/"+id+"/retry", "application/json", nil)
	if err != nil {
		t.Fatalf("retry pending pipeline: %v", err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusConflict {
		t.Errorf("retry pending: want 409, got %d", resp4.StatusCode)
	}
}
