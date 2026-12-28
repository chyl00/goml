package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServiceProxyRoutesByIdentityAndGateway(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("X-Upstream", "test")
		_, _ = w.Write([]byte("proxied"))
	}))
	defer upstream.Close()
	t.Setenv("IDENTITY_URL", upstream.URL)
	t.Setenv("GATEWAY_URL", upstream.URL)

	sp, err := newServiceProxy()
	if err != nil {
		t.Fatalf("newServiceProxy: %v", err)
	}
	rec := httptest.NewRecorder()
	sp.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/users", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "proxied" {
		t.Fatalf("identity proxy got status=%d body=%q", rec.Code, rec.Body.String())
	}
	if gotPath != "/api/v1/users" {
		t.Fatalf("proxy changed path: %q", gotPath)
	}

	rec = httptest.NewRecorder()
	sp.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/unknown-route", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown route status=%d, want 404", rec.Code)
	}
}
