package grpcx

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"strings"
)

// LoadServerTLSConfig 构造 mTLS 服务端配置：强制校验客户端证书（RequireAndVerifyClientCert）。
func LoadServerTLSConfig(certFile, keyFile, caFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(strings.TrimSpace(certFile), strings.TrimSpace(keyFile))
	if err != nil {
		return nil, fmt.Errorf("grpcx: load server tls keypair: %w", err)
	}
	pool, err := loadCertPool(caFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}, nil
}

// LoadClientTLSConfig 构造 mTLS 客户端配置：校验服务端证书并出示客户端证书。
// clientCertFile/clientKeyFile 为空时回退使用 certFile/keyFile（仅兼容同时具备 serverAuth+clientAuth
// EKU 的开发/单证书部署；生产环境由配置校验要求独立客户端证书）。
func LoadClientTLSConfig(certFile, keyFile, clientCertFile, clientKeyFile, caFile, serverName string) (*tls.Config, error) {
	cc := strings.TrimSpace(clientCertFile)
	ck := strings.TrimSpace(clientKeyFile)
	if cc == "" {
		cc = strings.TrimSpace(certFile)
	}
	if ck == "" {
		ck = strings.TrimSpace(keyFile)
	}
	cert, err := tls.LoadX509KeyPair(cc, ck)
	if err != nil {
		return nil, fmt.Errorf("grpcx: load client tls keypair: %w", err)
	}
	pool, err := loadCertPool(caFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		RootCAs:      pool,
		Certificates: []tls.Certificate{cert},
		ServerName:   strings.TrimSpace(serverName),
	}, nil
}

func loadCertPool(caFile string) (*x509.CertPool, error) {
	caFile = strings.TrimSpace(caFile)
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("grpcx: read ca file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("grpcx: ca file %q contains no valid certificates", caFile)
	}
	return pool, nil
}

// ensureClientServerName 若未显式指定 ServerName，则按静态端点/目标地址推导，
// 避免 static resolver 的虚拟 authority（configured）导致证书主机名校验失败。
func ensureClientServerName(cfg ClientConfig) *tls.Config {
	if cfg.TLS == nil {
		return nil
	}
	t := cfg.TLS.Clone()
	if t.ServerName == "" {
		if host := clientTargetHost(cfg); host != "" {
			t.ServerName = host
		}
	}
	return t
}

func clientTargetHost(cfg ClientConfig) string {
	if len(cfg.Endpoints) > 0 {
		return hostFromAddr(cfg.Endpoints[0])
	}
	target := strings.TrimSpace(cfg.Target)
	for _, prefix := range []string{"dns:///", "passthrough:///"} {
		target = strings.TrimPrefix(target, prefix)
	}
	if i := strings.IndexByte(target, '/'); i >= 0 {
		target = target[i+1:]
	}
	return hostFromAddr(target)
}

func hostFromAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return strings.Trim(host, "[]")
	}
	if strings.Contains(addr, ":") && !strings.Contains(addr, "]") {
		// host:port 缺少合法拆分时仍尝试取冒号前部分
		if host := strings.SplitN(addr, ":", 2)[0]; host != "" {
			return host
		}
	}
	return strings.Trim(addr, "[]")
}
