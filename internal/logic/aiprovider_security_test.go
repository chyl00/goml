package logic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"base/internal/config"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

func TestValidateAIProviderReqEndpointPolicy(t *testing.T) {
	baseReq := types.AIProviderReq{Name: "my-model", Model: "qwen", APIKey: "sk-test"}

	cases := []struct {
		name         string
		baseURL      string
		allowPrivate bool
		wantErr      bool
		wantURL      string
	}{
		{name: "public allowed", baseURL: "https://8.8.8.8/v1", allowPrivate: false, wantURL: "https://8.8.8.8/v1"},
		{name: "strip chat completions suffix", baseURL: "https://8.8.8.8/v1/chat/completions/", allowPrivate: false, wantURL: "https://8.8.8.8/v1"},
		{name: "metadata ip rejected", baseURL: "http://169.254.169.254/latest", allowPrivate: false, wantErr: true},
		{name: "metadata ip rejected even allow private", baseURL: "http://169.254.169.254/latest", allowPrivate: true, wantErr: true},
		{name: "loopback rejected by default", baseURL: "http://127.0.0.1:8000/v1", allowPrivate: false, wantErr: true},
		{name: "loopback allowed explicitly", baseURL: "http://127.0.0.1:8000/v1", allowPrivate: true, wantURL: "http://127.0.0.1:8000/v1"},
		{name: "private ip rejected by default", baseURL: "http://10.0.0.8:8000/v1", allowPrivate: false, wantErr: true},
		{name: "ipv6 loopback rejected by default", baseURL: "http://[::1]:8000/v1", allowPrivate: false, wantErr: true},
		{name: "query rejected", baseURL: "https://api.openai.com/v1?x=1", allowPrivate: false, wantErr: true},
		{name: "userinfo rejected", baseURL: "https://user:pass@api.openai.com/v1", allowPrivate: false, wantErr: true},
		{name: "non-http scheme rejected", baseURL: "file:///etc/passwd", allowPrivate: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := baseReq
			req.BaseURL = tc.baseURL
			_, gotURL, _, err := validateAIProviderReq(req, true, tc.allowPrivate)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidArgument) {
					t.Fatalf("want ErrInvalidArgument, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotURL != tc.wantURL {
				t.Fatalf("baseURL = %q, want %q", gotURL, tc.wantURL)
			}
		})
	}
}

func TestCallCustomProviderBlocksPrivateEndpointByDefault(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	defer srv.Close()

	enc, err := encryptAIProviderKey("sk-secret", "test-auth-secret")
	if err != nil {
		t.Fatalf("encrypt key: %v", err)
	}
	provider := &store.AIProviderRow{
		Enabled: true, Model: "m", BaseURL: srv.URL + "/v1", APIKeyEnc: enc,
	}
	msgs := []types.ChatMessage{{Role: "user", Content: "hi"}}

	// 默认禁止私网：应在发起 HTTP 请求前拒绝。
	blockedSvc := &svc.ServiceContext{Config: config.Config{Auth: config.AuthConfig{Secret: "test-auth-secret"}}}
	blocked := NewAIAssistLogic(context.Background(), blockedSvc)
	if _, err := blocked.callCustomProvider(context.Background(), provider, msgs, nil, 16); err == nil || !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("private endpoint must be rejected, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("blocked endpoint must not receive request, hits=%d", hits.Load())
	}

	// 显式允许私网（本地模型场景）时可正常调用，并正确拼接 /chat/completions。
	allowedSvc := &svc.ServiceContext{Config: config.Config{
		Auth:    config.AuthConfig{Secret: "test-auth-secret"},
		Gateway: config.GatewayConfig{AllowPrivateEndpoints: true},
	}}
	allowed := NewAIAssistLogic(context.Background(), allowedSvc)
	resp, err := allowed.callCustomProvider(context.Background(), provider, msgs, nil, 16)
	if err != nil {
		t.Fatalf("allowed private endpoint failed: %v", err)
	}
	if resp.Content != "ok" || hits.Load() != 1 {
		t.Fatalf("unexpected response=%+v hits=%d", resp, hits.Load())
	}
}

func TestCallCustomProviderBlocksRedirect(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "should not follow", http.StatusInternalServerError)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/chat/completions", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	enc, err := encryptAIProviderKey("sk-secret", "test-auth-secret")
	if err != nil {
		t.Fatalf("encrypt key: %v", err)
	}
	provider := &store.AIProviderRow{Enabled: true, Model: "m", BaseURL: redirector.URL, APIKeyEnc: enc}
	svcCtx := &svc.ServiceContext{Config: config.Config{
		Auth:    config.AuthConfig{Secret: "test-auth-secret"},
		Gateway: config.GatewayConfig{AllowPrivateEndpoints: true},
	}}
	l := NewAIAssistLogic(context.Background(), svcCtx)
	_, err = l.callCustomProvider(context.Background(), provider, []types.ChatMessage{{Role: "user", Content: "hi"}}, nil, 16)
	if err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect should be rejected by safe client, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("redirect target must not be called, hits=%d", hits.Load())
	}
}
