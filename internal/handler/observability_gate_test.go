package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"base/internal/config"
)

func boolPtr(v bool) *bool { return &v }

func TestMetricsAccessHandlerDevAndToken(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("metrics-ok"))
	})

	// 开发环境未配置 token：免鉴权放行
	rec := httptest.NewRecorder()
	MetricsAccessHandler(config.ObservabilityConfig{}, false, next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "metrics-ok" {
		t.Fatalf("dev no token: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 配置 token 后：缺失/错误/非 Bearer 均 401，正确 Bearer 放行
	h := MetricsAccessHandler(config.ObservabilityConfig{MetricsToken: "s3cret-metrics-token"}, false, next)
	for _, header := range []string{"", "Bearer wrong", "Basic abc", "s3cret-metrics-token"} {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("auth=%q: want 401, got %d", header, rec.Code)
		}
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("auth=%q: missing WWW-Authenticate header", header)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "bearer s3cret-metrics-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "metrics-ok" {
		t.Fatalf("valid bearer token: code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestMetricsAccessHandlerProductionFailClosed(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
	rec := httptest.NewRecorder()
	MetricsAccessHandler(config.ObservabilityConfig{}, true, next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("prod without token: want 403, got %d", rec.Code)
	}
	if called {
		t.Fatal("next handler must not be called when metrics access is denied")
	}

	// 配置 token 后生产环境正常工作
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer prod-token")
	rec = httptest.NewRecorder()
	MetricsAccessHandler(config.ObservabilityConfig{MetricsToken: "prod-token"}, true, next).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("prod with token: code=%d called=%v", rec.Code, called)
	}
}

func TestDocsEnabledDefaultsAndOverride(t *testing.T) {
	if !docsEnabled(config.ObservabilityConfig{}, false) {
		t.Error("development should enable docs by default")
	}
	if docsEnabled(config.ObservabilityConfig{}, true) {
		t.Error("production should disable docs by default")
	}
	if !docsEnabled(config.ObservabilityConfig{DocsEnabled: boolPtr(true)}, true) {
		t.Error("explicit docsEnabled=true must override production default")
	}
	if docsEnabled(config.ObservabilityConfig{DocsEnabled: boolPtr(false)}, false) {
		t.Error("explicit docsEnabled=false must override development default")
	}
}
