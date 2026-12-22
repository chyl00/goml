package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// TestTrainingSubmitIdempotent 验证训练任务提交幂等（201 → 200）与字段默认值
func TestTrainingSubmitIdempotent(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	id := fmt.Sprintf("train-%d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"id":%q,"workers":2,"config":"epochs: 2\nlr: 0.01\n","experimentName":"test-exp","submitter":"tester"}`, id)

	resp, err := http.Post(srv.URL+"/api/v1/training-jobs", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("submit training: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("first submit: want 201, got %d", resp.StatusCode)
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			ID      string `json:"id"`
			Phase   string `json:"phase"`
			Workers int    `json:"workers"`
			Image   string `json:"image"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode submit: %v", err)
	}
	if env.Data.Phase != "Pending" || env.Data.Workers != 2 || env.Data.Image == "" {
		t.Errorf("unexpected submit resp: %+v", env.Data)
	}

	resp2, err := http.Post(srv.URL+"/api/v1/training-jobs", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("second submit: want 200, got %d", resp2.StatusCode)
	}

	// 查询详情
	resp3, err := http.Get(srv.URL + "/api/v1/training-jobs/" + id)
	if err != nil {
		t.Fatalf("get training: %v", err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Errorf("get training: want 200, got %d", resp3.StatusCode)
	}
}

// TestTrainingCancelWithoutK8s 无集群模式下取消训练任务应能直接置 Cancelled
func TestTrainingCancelWithoutK8s(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	id := fmt.Sprintf("train-cancel-%d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"id":%q}`, id)
	resp, err := http.Post(srv.URL+"/api/v1/training-jobs", "application/json", bytes.NewReader([]byte(body)))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("submit training: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	resp2, err := http.Post(srv.URL+"/api/v1/training-jobs/"+id+"/cancel", "application/json", nil)
	if err != nil {
		t.Fatalf("cancel training: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("cancel training: want 200, got %d", resp2.StatusCode)
	}
	var env struct {
		Data struct {
			Phase string `json:"phase"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&env); err != nil {
		t.Fatalf("decode cancel: %v", err)
	}
	if env.Data.Phase != "Cancelled" {
		t.Errorf("phase after cancel: want Cancelled, got %s", env.Data.Phase)
	}
}

// TestMLflowUnavailable 未配置 MLflow 时实验 API 应返回 503 降级
func TestMLflowUnavailable(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/v1/experiments")
	if err != nil {
		t.Fatalf("list experiments: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("experiments without mlflow: want 503, got %d", resp.StatusCode)
	}
}
