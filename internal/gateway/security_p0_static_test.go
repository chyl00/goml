package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"base/internal/config"
	"base/internal/ports"
)

// TestP0StaticAndAnonymousIdentitiesGetScoped 回归：静态 env Key / 匿名 dev 身份必须显式带默认 Scope。
func TestP0StaticAndAnonymousIdentitiesGetScoped(t *testing.T) {
	g := New(config.GatewayConfig{APIKeys: "sk-unit-static-key"}, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Header.Set("X-API-Key", "sk-unit-static-key")
	ident, code, msg := g.authenticate(req)
	if code != 0 {
		t.Fatalf("static key auth failed: %d %q", code, msg)
	}
	if ident.APIKeyID != "env-static" || !ident.Static {
		t.Fatalf("unexpected static identity: %+v", ident)
	}
	for _, scope := range ports.DefaultScopes() {
		if !ident.AllowsScope(scope) {
			t.Errorf("static identity missing default scope %q: %+v", scope, ident.Scopes)
		}
	}

	anon := New(config.GatewayConfig{AllowAnonymous: true}, nil)
	ident, code, msg = anon.authenticate(httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if code != 0 {
		t.Fatalf("anonymous dev auth failed: %d %q", code, msg)
	}
	if ident.APIKeyID != "dev" || !ident.AllowsScope(ports.ScopeInferenceInvoke) || !ident.AllowsScope(ports.ScopeModelsList) {
		t.Fatalf("unexpected anonymous identity/scopes: %+v", ident)
	}
}
