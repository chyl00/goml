package util

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// IsAllowedEndpointIP 判断目标 IP 是否允许作为服务端请求目标。
// allowPrivate=false 时仅允许公网单播地址；allowPrivate=true 时允许回环/私网地址
// （用于本地 vLLM 等显式开启的场景），但永远拒绝链路本地（云元数据 169.254.169.254）、
// 未指定、多播与 CGNAT 地址。
func IsAllowedEndpointIP(addr netip.Addr, allowPrivate bool) error {
	if !addr.IsValid() {
		return errors.New("invalid ip address")
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() {
		return errors.New("unspecified address is not allowed")
	}
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return errors.New("link-local address is not allowed")
	}
	if addr.IsMulticast() || addr.IsInterfaceLocalMulticast() {
		return errors.New("multicast address is not allowed")
	}
	if cgnatPrefix.Contains(addr) {
		return errors.New("shared address space (CGNAT) is not allowed")
	}
	if addr.IsLoopback() || addr.IsPrivate() {
		if allowPrivate {
			return nil
		}
		return errors.New("loopback/private address is not allowed")
	}
	if !addr.IsGlobalUnicast() {
		return errors.New("non-global address is not allowed")
	}
	return nil
}

// ValidateEndpointURL 校验外部端点 URL：仅 http/https、无 userinfo/query/fragment，
// 并校验解析后的全部地址符合 allowPrivate 策略（防止 SSRF 访问内网/元数据服务）。
func ValidateEndpointURL(raw string, allowPrivate bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("endpoint url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid endpoint url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported endpoint url scheme %q (only http/https allowed)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("endpoint url must include host")
	}
	if u.User != nil {
		return errors.New("endpoint url must not include userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return errors.New("endpoint url must not include query or fragment")
	}
	if port := u.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return fmt.Errorf("invalid endpoint port %q", port)
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if err := IsAllowedEndpointIP(addr, allowPrivate); err != nil {
			return fmt.Errorf("endpoint host %s: %w", host, err)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("resolve endpoint host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("endpoint host %q resolved to no address", host)
	}
	for _, ip := range addrs {
		addr, ok := netip.AddrFromSlice(ip.IP)
		if !ok {
			return fmt.Errorf("endpoint host %q resolved to invalid address", host)
		}
		if err := IsAllowedEndpointIP(addr.Unmap(), allowPrivate); err != nil {
			return fmt.Errorf("endpoint host %q: %w", host, err)
		}
	}
	return nil
}

// NewSafeHTTPClient 构造防 SSRF 的 HTTP 客户端：
//   - 建连阶段对实际解析出的 IP 再次执行策略校验（防 DNS rebinding）；
//   - 禁用环境代理，避免经代理绕过地址校验；
//   - 禁止跟随重定向；
//   - 强制连接/握手超时与整体超时。
func NewSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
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
			return IsAllowedEndpointIP(addr.Unmap(), allowPrivate)
		},
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          20,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are not allowed for endpoint probes")
		},
	}
}
