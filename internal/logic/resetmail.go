package logic

import (
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"base/internal/config"
)

// resetMailTimeout SMTP 建连后的总读写超时，避免下游邮件服务器无响应时拖住请求。
const resetMailTimeout = 20 * time.Second

// sendResetPasswordMail 可在测试中替换，避免单元测试依赖真实 SMTP 服务器。
var sendResetPasswordMail = sendResetPasswordEmail

// buildResetPasswordLink 将一次性令牌拼到重置页面地址的 query 上（保留原地址已有参数）。
func buildResetPasswordLink(baseURL, token string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", fmt.Errorf("invalid reset password url: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("reset password url must be an absolute http(s) url")
	}
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// resetPasswordEmail 已渲染的密码重置邮件（信封地址与 RFC 5322 报文分离）。
type resetPasswordEmail struct {
	fromAddr string
	toAddr   string
	data     string
}

// composeResetPasswordEmail 组装中文密码重置邮件：主题/正文 UTF-8 编码，正文 base64 换行。
func composeResetPasswordEmail(cfg config.AuthConfig, to, username, token string) (*resetPasswordEmail, error) {
	link, err := buildResetPasswordLink(cfg.ResetPasswordURL, token)
	if err != nil {
		return nil, err
	}
	from, err := mail.ParseAddress(strings.TrimSpace(cfg.SMTP.From))
	if err != nil {
		return nil, fmt.Errorf("invalid smtp from address: %w", err)
	}
	toAddr, err := mail.ParseAddress(strings.TrimSpace(to))
	if err != nil {
		return nil, fmt.Errorf("invalid recipient address: %w", err)
	}
	subject := "重置您的 ML 平台账号密码"
	body := fmt.Sprintf("您好 %s：\r\n\r\n"+
		"我们收到了重置您账号密码的请求，请在 30 分钟内打开以下链接设置新密码：\r\n%s\r\n\r\n"+
		"如果这不是您本人的操作，请忽略本邮件，您的账号密码不会被修改。\r\n", username, link)

	var b strings.Builder
	b.WriteString("From: ")
	b.WriteString((&mail.Address{Name: "ML 平台", Address: from.Address}).String())
	b.WriteString("\r\nTo: ")
	b.WriteString((&mail.Address{Address: toAddr.Address}).String())
	b.WriteString("\r\nSubject: ")
	b.WriteString(mime.BEncoding.Encode("UTF-8", subject))
	b.WriteString("\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		b.WriteString(encoded[:76])
		b.WriteString("\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded)
	b.WriteString("\r\n")
	return &resetPasswordEmail{fromAddr: from.Address, toAddr: toAddr.Address, data: b.String()}, nil
}

// sendResetPasswordEmail 通过 SMTP（STARTTLS）发送密码重置邮件。
func sendResetPasswordEmail(cfg config.AuthConfig, to, username, token string) error {
	if !cfg.PasswordResetEmailConfigured() {
		return fmt.Errorf("password reset email is not configured")
	}
	msg, err := composeResetPasswordEmail(cfg, to, username, token)
	if err != nil {
		return err
	}
	host := strings.TrimSpace(cfg.SMTP.Host)
	port := cfg.SMTP.Port
	if port <= 0 {
		port = 587
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 10*time.Second)
	if err != nil {
		return fmt.Errorf("dial smtp server: %w", err)
	}
	if err := conn.SetDeadline(time.Now().Add(resetMailTimeout)); err != nil {
		_ = conn.Close()
		return fmt.Errorf("set smtp deadline: %w", err)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer client.Close()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	} else if strings.TrimSpace(cfg.SMTP.Username) != "" {
		return fmt.Errorf("smtp server does not support STARTTLS")
	}
	if smtpUser := strings.TrimSpace(cfg.SMTP.Username); smtpUser != "" {
		if err := client.Auth(smtp.PlainAuth("", smtpUser, cfg.SMTP.Password, host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(msg.fromAddr); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(msg.toAddr); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write([]byte(msg.data)); err != nil {
		_ = w.Close()
		return fmt.Errorf("write smtp message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("close smtp message: %w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}
	return nil
}
