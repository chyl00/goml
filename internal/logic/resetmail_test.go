package logic

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/store"
	"base/internal/svc"
)

// fakeForgotUserStore 仅实现找回密码链路用到的用户仓储方法（嵌入接口兜底其余方法）。
type fakeForgotUserStore struct {
	store.UserStore
	user         *store.UserRow
	createdToken string
	tokenCalls   int
}

func (f *fakeForgotUserStore) GetUserByUsername(_ context.Context, username string) (*store.UserRow, error) {
	if f.user == nil || f.user.Username != username {
		return nil, store.ErrUserNotFound
	}
	return f.user, nil
}

func (f *fakeForgotUserStore) CreateResetToken(_ context.Context, _ string, token string, _ time.Time) error {
	f.createdToken = token
	f.tokenCalls++
	return nil
}

func newForgotLogic(us *fakeForgotUserStore, authCfg config.AuthConfig) *UserLogic {
	return NewUserLogic(context.Background(), &svc.ServiceContext{
		Config:    config.Config{Auth: authCfg},
		UserStore: us,
	})
}

func smtpResetAuthConfig() config.AuthConfig {
	return config.AuthConfig{
		ResetPasswordURL: "https://ml.example.com/web/reset-password?from=login",
		SMTP: config.SMTPConfig{
			Host: "smtp.example.com", Port: 587,
			Username: "noreply@example.com", Password: "secret",
			From: "ML 平台 <noreply@example.com>",
		},
	}
}

// TestForgotPasswordUnavailableWithoutSMTP 生产/非 dev 模式未配置 SMTP 时必须明确返回服务不可用，不再生成永远不会送达的令牌。
func TestForgotPasswordUnavailableWithoutSMTP(t *testing.T) {
	us := &fakeForgotUserStore{user: &store.UserRow{Username: "alice", Email: "alice@example.com"}}
	l := newForgotLogic(us, config.AuthConfig{DevResetToken: false})
	called := false
	old := sendResetPasswordMail
	sendResetPasswordMail = func(config.AuthConfig, string, string, string) error {
		called = true
		return nil
	}
	defer func() { sendResetPasswordMail = old }()

	token, err := l.ForgotPassword("alice")
	if !errors.Is(err, ErrPasswordResetUnavailable) {
		t.Fatalf("err = %v, want ErrPasswordResetUnavailable", err)
	}
	if token != "" || us.tokenCalls != 0 || called {
		t.Fatalf("must not issue token or send mail when SMTP unconfigured: token=%q calls=%d mail=%v", token, us.tokenCalls, called)
	}
}

// TestForgotPasswordEmailMissing 已配置邮件但账号未绑定邮箱时，返回可操作的明确错误且不落库无效令牌。
func TestForgotPasswordEmailMissing(t *testing.T) {
	us := &fakeForgotUserStore{user: &store.UserRow{Username: "alice", Email: ""}}
	l := newForgotLogic(us, smtpResetAuthConfig())
	token, err := l.ForgotPassword("alice")
	if !errors.Is(err, ErrPasswordResetEmailMissing) {
		t.Fatalf("err = %v, want ErrPasswordResetEmailMissing", err)
	}
	if token != "" || us.tokenCalls != 0 {
		t.Fatalf("must not create token without email: token=%q calls=%d", token, us.tokenCalls)
	}
}

// TestForgotPasswordSendsEmail 配置 SMTP 后：生成令牌并调用邮件发送，响应不回传 token。
func TestForgotPasswordSendsEmail(t *testing.T) {
	us := &fakeForgotUserStore{user: &store.UserRow{Username: "alice", Email: "alice@example.com"}}
	cfg := smtpResetAuthConfig()
	l := newForgotLogic(us, cfg)
	var gotTo, gotUser, gotToken string
	var gotCfg config.AuthConfig
	old := sendResetPasswordMail
	sendResetPasswordMail = func(c config.AuthConfig, to, username, token string) error {
		gotCfg, gotTo, gotUser, gotToken = c, to, username, token
		return nil
	}
	defer func() { sendResetPasswordMail = old }()

	token, err := l.ForgotPassword("alice")
	if err != nil {
		t.Fatalf("forgot password failed: %v", err)
	}
	if token != "" {
		t.Fatalf("email mode must not return token, got %q", token)
	}
	if us.tokenCalls != 1 || us.createdToken == "" {
		t.Fatalf("reset token should be stored once, calls=%d token=%q", us.tokenCalls, us.createdToken)
	}
	if gotTo != "alice@example.com" || gotUser != "alice" || gotToken != us.createdToken {
		t.Fatalf("mail args wrong: to=%q user=%q token=%q", gotTo, gotUser, gotToken)
	}
	if gotCfg.SMTP.Host != cfg.SMTP.Host || gotCfg.ResetPasswordURL != cfg.ResetPasswordURL {
		t.Fatalf("mail config mismatch: %+v", gotCfg)
	}
}

// TestForgotPasswordSendFailure 邮件发送失败时返回错误（不伪装成功）。
func TestForgotPasswordSendFailure(t *testing.T) {
	us := &fakeForgotUserStore{user: &store.UserRow{Username: "alice", Email: "alice@example.com"}}
	l := newForgotLogic(us, smtpResetAuthConfig())
	old := sendResetPasswordMail
	sendResetPasswordMail = func(config.AuthConfig, string, string, string) error {
		return errors.New("smtp down")
	}
	defer func() { sendResetPasswordMail = old }()

	if _, err := l.ForgotPassword("alice"); err == nil || !strings.Contains(err.Error(), "send password reset email") {
		t.Fatalf("err = %v, want wrapped send password reset email error", err)
	}
}

// TestForgotPasswordDevToken dev 模式（devResetToken=true）保持回传令牌、不走邮件。
func TestForgotPasswordDevToken(t *testing.T) {
	us := &fakeForgotUserStore{user: &store.UserRow{Username: "alice", Email: ""}}
	l := newForgotLogic(us, config.AuthConfig{DevResetToken: true})
	called := false
	old := sendResetPasswordMail
	sendResetPasswordMail = func(config.AuthConfig, string, string, string) error {
		called = true
		return nil
	}
	defer func() { sendResetPasswordMail = old }()

	token, err := l.ForgotPassword("alice")
	if err != nil {
		t.Fatalf("dev forgot failed: %v", err)
	}
	if token == "" || token != us.createdToken {
		t.Fatalf("dev mode should return stored token: %q vs %q", token, us.createdToken)
	}
	if called {
		t.Fatal("dev mode should not attempt SMTP delivery")
	}
}

// TestForgotPasswordUnknownUserStaysSilent 邮件模式下未注册用户名仍返回成功，不泄露账号是否存在。
func TestForgotPasswordUnknownUserStaysSilent(t *testing.T) {
	us := &fakeForgotUserStore{}
	l := newForgotLogic(us, smtpResetAuthConfig())
	token, err := l.ForgotPassword("nobody")
	if err != nil || token != "" || us.tokenCalls != 0 {
		t.Fatalf("unknown user should return empty success: token=%q err=%v calls=%d", token, err, us.tokenCalls)
	}
}

// TestBuildResetPasswordLink 重置链接保留原 query 并正确编码 token。
func TestBuildResetPasswordLink(t *testing.T) {
	link, err := buildResetPasswordLink("https://ml.example.com/web/reset-password?from=login", "abc+123")
	if err != nil {
		t.Fatalf("build link failed: %v", err)
	}
	if link != "https://ml.example.com/web/reset-password?from=login&token=abc%2B123" {
		t.Fatalf("unexpected link: %s", link)
	}
	if _, err := buildResetPasswordLink("/web/reset-password", "tok"); err == nil {
		t.Fatal("relative reset url should be rejected")
	}
}

// TestComposeResetPasswordEmail 邮件报文包含编码后的主题与可解码的链接正文。
func TestComposeResetPasswordEmail(t *testing.T) {
	msg, err := composeResetPasswordEmail(smtpResetAuthConfig(), "alice@example.com", "alice", "tok-123")
	if err != nil {
		t.Fatalf("compose failed: %v", err)
	}
	if msg.fromAddr != "noreply@example.com" || msg.toAddr != "alice@example.com" {
		t.Fatalf("envelope wrong: %+v", msg)
	}
	parts := strings.SplitN(msg.data, "\r\n\r\n", 2)
	if len(parts) != 2 || !strings.Contains(parts[0], "Subject: =?") || !strings.Contains(parts[0], "Content-Type: text/plain; charset=UTF-8") {
		t.Fatalf("headers wrong: %q", parts[0])
	}
	body, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(parts[1], "\r\n", ""))
	if err != nil {
		t.Fatalf("decode body failed: %v", err)
	}
	text := string(body)
	if !strings.Contains(text, "alice") || !strings.Contains(text, "token=tok-123") || !strings.Contains(text, "30 分钟") {
		t.Fatalf("unexpected body: %s", text)
	}
}
