// Package webhook 实现终态回调：任务到达终态时异步 POST 到用户 callbackUrl。
// 对标 Airflow Callbacks / Prefect state handlers：替代客户端轮询查询。
//
// 安全约束（审计 P1-8）：callbackUrl 完全由用户输入，必须在提交时校验，
// 拒绝非 http(s) 协议以及回环/私网/链路本地/多播等地址，防止 SSRF。
package webhook

import (
	"bytes"         // HTTP 请求体
	"context"       // DNS 解析超时控制
	"encoding/json" // JSON 序列化
	"errors"        // 错误构造
	"fmt"           // 错误包装
	"net"           // DNS 解析
	"net/http"      // HTTP 客户端
	"net/netip"     // IP 地址分类判断
	"net/url"       // URL 解析
	"strings"       // 协议判断
	"syscall"       // 建连地址二次校验
	"time"          // 超时控制
)

// ValidateURL 校验回调 URL：仅允许 http/https，且解析后所有地址都必须是公网可达地址。
// 拒绝：带 userinfo 的 URL、无主机名、回环/私网/链路本地/未指定/多播地址。
func ValidateURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("empty callback url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid callback url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported callback url scheme %q (only http/https allowed)", u.Scheme)
	}
	if u.Hostname() == "" {
		return errors.New("callback url must include host")
	}
	if u.User != nil {
		return errors.New("callback url must not include userinfo")
	}
	host := u.Hostname()
	// 字面量 IP 直接判断
	if addr, err := netip.ParseAddr(host); err == nil {
		if err := checkPublicAddr(addr); err != nil {
			return fmt.Errorf("callback url %s: %w", host, err)
		}
		return nil
	}
	// 域名：解析后的所有地址都必须是公网地址（任一被拒即拒绝）
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("resolve callback host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("callback host %q resolved to no address", host)
	}
	for _, ip := range addrs {
		addr, ok := netip.AddrFromSlice(ip.IP)
		if !ok {
			continue
		}
		if err := checkPublicAddr(addr.Unmap()); err != nil {
			return fmt.Errorf("callback host %q: %w", host, err)
		}
	}
	return nil
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// checkPublicAddr 判断地址是否为公网可路由地址（非回环/私网/链路本地/未指定/多播/CGNAT）。
func checkPublicAddr(addr netip.Addr) error {
	if !addr.IsValid() {
		return errors.New("invalid ip address")
	}
	addr = addr.Unmap()
	switch {
	case addr.IsUnspecified():
		return errors.New("unspecified address is not allowed")
	case addr.IsLoopback():
		return errors.New("loopback address is not allowed")
	case addr.IsPrivate():
		return errors.New("private address is not allowed")
	case addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast():
		return errors.New("link-local address is not allowed")
	case addr.IsMulticast():
		return errors.New("multicast address is not allowed")
	case addr.IsInterfaceLocalMulticast():
		return errors.New("interface-local multicast address is not allowed")
	case cgnatPrefix.Contains(addr):
		return errors.New("shared address space (CGNAT) is not allowed")
	}
	return nil
}

// newSafeWebhookClient 构造防 SSRF 的 HTTP 客户端：建连阶段对实际解析 IP 再次校验
// （防 DNS rebinding），禁用环境代理与重定向。webhook 为架构叶子包，不依赖 internal/util。
func newSafeWebhookClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("invalid dial address: %w", err)
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("dial address %q is not an ip", host)
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				return fmt.Errorf("invalid dial ip %q", host)
			}
			return checkPublicAddr(addr.Unmap())
		},
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          10,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Send 异步发送终态回调：POST JSON 到 callbackUrl，best-effort（不阻塞主流程）
func Send(callbackURL string, taskID string, toPhase string, msg string) {
	// 发送前再次校验（防止历史数据或绕过 Submit 写入的非法 URL）
	if err := ValidateURL(callbackURL); err != nil {
		return
	}
	go func() {
		defer func() {
			// goroutine panic 防护：单个回调异常不能影响进程
			_ = recover()
		}()
		payload := map[string]any{
			"taskId":    taskID,
			"phase":     toPhase,
			"message":   msg,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
		body, _ := json.Marshal(payload)
		// 安全客户端在建连阶段再次校验实际解析 IP（防 DNS rebinding），并禁用代理与重定向。
		client := newSafeWebhookClient(10 * time.Second)
		req, err := http.NewRequest(http.MethodPost, callbackURL, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return // best-effort：失败不重试（客户端应配合轮询兜底）
		}
		resp.Body.Close()
	}()
}
