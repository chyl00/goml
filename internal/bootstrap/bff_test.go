package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/routing"
)

func TestServiceProxyRoutesAllRoles(t *testing.T) {
	cases := []struct {
		role   string
		envKey string
		path   string
	}{
		{routing.RoleIdentity, "IDENTITY_URL", "/api/v1/users"},
		{routing.RoleTask, "TASK_URL", "/api/v1/tasks/t1"},
		{routing.RoleTraining, "TRAINING_URL", "/api/v1/training-jobs"},
		{routing.RoleModelAsset, "MODELASSET_URL", "/api/v1/model-versions/mv1"},
		{routing.RoleInference, "INFERENCE_URL", "/api/v1/inference-services/s1"},
		{routing.RoleIDE, "IDE_URL", "/api/v1/workspaces/w1"},
		{routing.RoleGovernance, "GOVERNANCE_URL", "/api/v1/projects/p1"},
		{routing.RoleGateway, "GATEWAY_URL", "/v1/chat/completions"},
	}
	for _, tc := range cases {
		role := tc.role
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Forwarded-Prefix") != "/api/v1" {
				t.Errorf("role %s: missing X-Forwarded-Prefix header", role)
			}
			w.Header().Set("X-Upstream-Role", role)
			_, _ = w.Write([]byte(role))
		}))
		t.Cleanup(upstream.Close)
		t.Setenv(tc.envKey, upstream.URL)
	}

	sp, err := newServiceProxy()
	if err != nil {
		t.Fatalf("newServiceProxy: %v", err)
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		sp.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != tc.role || rec.Header().Get("X-Upstream-Role") != tc.role {
			t.Fatalf("path %s routed to %q (status=%d), want role %q", tc.path, rec.Body.String(), rec.Code, tc.role)
		}
	}

	rec := httptest.NewRecorder()
	sp.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/unknown-route", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown route status=%d, want 404", rec.Code)
	}
}

func TestServiceProxyUnavailableUpstreamReturnsJSON(t *testing.T) {
	t.Setenv("IDENTITY_URL", "http://127.0.0.1:1")
	sp, err := newServiceProxy()
	if err != nil {
		t.Fatalf("newServiceProxy: %v", err)
	}
	rec := httptest.NewRecorder()
	sp.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/users", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":503`) {
		t.Fatalf("unavailable upstream response = %d %q, want 503 JSON", rec.Code, rec.Body.String())
	}
}

func TestServiceProxyInjectsTraceHeaders(t *testing.T) {
	t.Setenv("IDENTITY_URL", "")
	var gotReqID, gotTraceparent string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReqID = r.Header.Get("X-Request-ID")
		gotTraceparent = r.Header.Get("Traceparent")
		w.Header().Set("X-Upstream", "ok")
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("IDENTITY_URL", upstream.URL)
	sp, err := newServiceProxy()
	if err != nil {
		t.Fatalf("newServiceProxy: %v", err)
	}
	defer sp.Close()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	req.Header.Set("X-Request-ID", "client-req-1")
	req.Header.Set("Traceparent", "invalid")
	rec := httptest.NewRecorder()
	sp.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotReqID != "client-req-1" {
		t.Fatalf("X-Request-ID not forwarded: %q", gotReqID)
	}
	if !strings.HasPrefix(gotTraceparent, "00-") || len(gotTraceparent) != 55 {
		t.Fatalf("invalid traceparent not regenerated: %q", gotTraceparent)
	}
	if rec.Header().Get("X-Request-ID") != "client-req-1" || rec.Header().Get("Traceparent") != gotTraceparent {
		t.Fatalf("trace headers not echoed: id=%q tp=%q", rec.Header().Get("X-Request-ID"), rec.Header().Get("Traceparent"))
	}
}
