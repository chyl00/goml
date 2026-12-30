package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/gpuinventory"
	"base/internal/svc"
)

func newGPUReportTestContext(t *testing.T) (*svc.ServiceContext, string) {
	t.Helper()
	cfg := config.Config{InternalRPCToken: "0123456789abcdef0123456789abcdef"}
	return &svc.ServiceContext{
		Config:       cfg,
		GPUInventory: gpuinventory.NewStore(time.Minute),
	}, cfg.InternalRPCSecret()
}

func validGPUReportBody() string {
	return `{
		"nodeId":"t640",
		"nodeName":"T640",
		"address":"10.105.2.60",
		"driverVersion":"580.178.04",
		"cudaVersion":"13.0",
		"gpus":[
			{"index":0,"uuid":"gpu-0","model":"NVIDIA GeForce RTX 3090","memoryTotalMb":24576,"memoryUsedMb":17749,"memoryFreeMb":6376,"gpuUtilPercent":0,"memoryUtilPercent":0,"temperatureC":36,"powerDrawW":23.67,"powerLimitW":300,"processes":[{"pid":1187719,"name":"VLLM::EngineCore","memoryMb":17726}]},
			{"index":1,"uuid":"gpu-1","model":"NVIDIA GeForce RTX 3090","memoryTotalMb":24576,"memoryUsedMb":18,"memoryFreeMb":24107,"gpuUtilPercent":0,"memoryUtilPercent":0,"temperatureC":34,"powerDrawW":32.51,"powerLimitW":300}
		]
	}`
}

func TestInternalGPUReportHandlerAuthAndSave(t *testing.T) {
	svcCtx, token := newGPUReportTestContext(t)
	h := InternalGPUReportHandler(svcCtx)

	// 缺少令牌 -> 401
	req := httptest.NewRequest(http.MethodPost, "/internal/gpu-report", strings.NewReader(validGPUReportBody()))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token status = %d, want 401", rec.Code)
	}

	// 错误令牌 -> 401
	req = httptest.NewRequest(http.MethodPost, "/internal/gpu-report", strings.NewReader(validGPUReportBody()))
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}

	// 正确令牌 -> 200 并写入快照
	req = httptest.NewRequest(http.MethodPost, "/internal/gpu-report", strings.NewReader(validGPUReportBody()))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid report status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["ok"] != true || resp["nodeId"] != "t640" {
		t.Fatalf("unexpected response: %#v", resp)
	}
	nodes, err := svcCtx.GPUInventory.Nodes(req.Context(), time.Now().UTC())
	if err != nil || len(nodes) != 1 || len(nodes[0].Report.GPUs) != 2 {
		t.Fatalf("stored nodes=%#v err=%v", nodes, err)
	}
	if !nodes[0].Report.GPUs[0].Occupied || nodes[0].Report.GPUs[1].Occupied {
		t.Fatalf("occupancy not computed correctly: %#v", nodes[0].Report.GPUs)
	}
}

func TestInternalGPUReportHandlerRejectsBadPayload(t *testing.T) {
	svcCtx, token := newGPUReportTestContext(t)
	h := InternalGPUReportHandler(svcCtx)

	req := httptest.NewRequest(http.MethodPost, "/internal/gpu-report", bytes.NewBufferString(`{"nodeId":"t640","gpus":[{"index":0,"memoryTotalMb":0}]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid report status = %d, want 422 body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/internal/gpu-report", strings.NewReader(`not-json`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json status = %d, want 400", rec.Code)
	}
}
