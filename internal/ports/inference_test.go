package ports

import (
	"net/http"
	"strings"
	"testing"
)

func TestGenerateAndHashAPIKey(t *testing.T) {
	plaintext, prefix, hash, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey() error = %v", err)
	}
	if !strings.HasPrefix(plaintext, "sk-mi-") || len(plaintext) != len("sk-mi-")+48 {
		t.Fatalf("unexpected plaintext format: %q", plaintext)
	}
	if !strings.HasPrefix(plaintext, prefix) || len(prefix) != len("sk-mi-")+6 {
		t.Fatalf("unexpected prefix %q for plaintext %q", prefix, plaintext)
	}
	if hash != HashAPIKey(plaintext) || len(hash) != 64 {
		t.Fatalf("hash mismatch or wrong length: %q", hash)
	}
	plaintext2, _, hash2, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("second GenerateAPIKey() error = %v", err)
	}
	if plaintext2 == plaintext || hash2 == hash {
		t.Fatal("generated keys must be unique")
	}
}

func TestExtractAPIKeyPrecedence(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "/v1/completions", nil)
	req.Header.Set("X-API-Key", "header-key")
	req.Header.Set("Authorization", "Bearer bearer-key")
	if got := ExtractAPIKey(req); got != "header-key" {
		t.Fatalf("X-API-Key should take precedence, got %q", got)
	}

	req2, _ := http.NewRequest(http.MethodPost, "/v1/completions", nil)
	req2.Header.Set("Authorization", "bearer   token-123")
	if got := ExtractAPIKey(req2); got != "token-123" {
		t.Fatalf("Bearer token extraction failed, got %q", got)
	}

	req3, _ := http.NewRequest(http.MethodPost, "/v1/completions", nil)
	req3.Header.Set("Authorization", "Basic abc")
	if got := ExtractAPIKey(req3); got != "" {
		t.Fatalf("non-bearer Authorization must be ignored, got %q", got)
	}
}

func TestIdentityAllowsModel(t *testing.T) {
	open := Identity{}
	if !open.AllowsModel("any-model") {
		t.Fatal("empty AllowedModels must allow all models")
	}
	restricted := Identity{AllowedModels: []string{"a", "b"}}
	if !restricted.AllowsModel("b") {
		t.Fatal("whitelisted model should be allowed")
	}
	if restricted.AllowsModel("c") {
		t.Fatal("non-whitelisted model must be rejected")
	}
}

func TestContractErrorsAreDistinct(t *testing.T) {
	if ErrModelNotAllowed == nil || ErrQuotaExceeded == nil {
		t.Fatal("contract sentinel errors must be initialized")
	}
	if ErrModelNotAllowed == ErrQuotaExceeded {
		t.Fatal("contract sentinel errors must be distinct")
	}
}
