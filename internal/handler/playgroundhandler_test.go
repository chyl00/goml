package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/svc"
)

func TestPlaygroundStreamHandlerRejectsInvalidJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inference/playground/stream", strings.NewReader("{bad json"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	PlaygroundStreamHandler(&svc.ServiceContext{})(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid JSON, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":422`) {
		t.Fatalf("expected envelope code 422, got %s", rec.Body.String())
	}
}

func TestPlaygroundStreamHandlerReturns503WhenGatewayMissing(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inference/playground/stream", strings.NewReader(`{"model":"qwen-plus","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	PlaygroundStreamHandler(&svc.ServiceContext{})(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when gateway is nil, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "模型推理服务暂时不可用") {
		t.Fatalf("expected friendly error message, got %s", rec.Body.String())
	}
}

func TestWritePlaygroundStreamErrorMapping(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantBody   string
	}{
		{errors.New("model is required"), http.StatusUnprocessableEntity, "请求参数不完整"},
		{errors.New(`model "x" not found`), http.StatusNotFound, "所选模型不存在或已下线"},
		{errors.New("upstream rate limited or quota exceeded (429): rpm limit"), http.StatusTooManyRequests, "请求过于频繁或模型服务额度不足"},
		{errors.New("inference service not ready"), http.StatusServiceUnavailable, "模型推理服务暂时不可用"},
		{errors.New("unexpected upstream boom"), http.StatusServiceUnavailable, "模型推理服务暂时不可用"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		writePlaygroundStreamError(rec, c.err)
		if rec.Code != c.wantStatus {
			t.Errorf("err=%q: expected status %d, got %d", c.err, c.wantStatus, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), c.wantBody) {
			t.Errorf("err=%q: expected body contain %q, got %s", c.err, c.wantBody, rec.Body.String())
		}
	}
}
