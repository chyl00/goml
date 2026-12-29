package bootstrap

import (
	"crypto/tls"
	"fmt"

	"base/internal/config"
	"base/internal/grpcx"
)

// grpcClientTLSConfig 返回客户端 mTLS 配置；未启用时返回 nil（调用方使用 Insecure=true，仅限开发/测试）。
func grpcClientTLSConfig(cfg *config.Config) (*tls.Config, error) {
	if cfg == nil || !cfg.GRPCTLS.Enabled {
		return nil, nil
	}
	return grpcx.LoadClientTLSConfig(
		cfg.GRPCTLS.CertFile, cfg.GRPCTLS.KeyFile,
		cfg.GRPCTLS.ClientCertFile, cfg.GRPCTLS.ClientKeyFile,
		cfg.GRPCTLS.CAFile, cfg.GRPCTLS.ServerName,
	)
}

// grpcServerTLSConfig 返回服务端 mTLS 配置；未启用时返回 nil（仅限开发/测试）。
func grpcServerTLSConfig(cfg *config.Config) (*tls.Config, error) {
	if cfg == nil || !cfg.GRPCTLS.Enabled {
		return nil, nil
	}
	return grpcx.LoadServerTLSConfig(cfg.GRPCTLS.CertFile, cfg.GRPCTLS.KeyFile, cfg.GRPCTLS.CAFile)
}

// validateGRPCTLSFiles 在进程启动时提前校验证书/私钥/CA 可读且格式有效，fail-fast 避免带病启动。
func validateGRPCTLSFiles(cfg *config.Config) error {
	if cfg == nil || !cfg.GRPCTLS.Enabled {
		return nil
	}
	if _, err := grpcServerTLSConfig(cfg); err != nil {
		return fmt.Errorf("load grpc server tls: %w", err)
	}
	if _, err := grpcClientTLSConfig(cfg); err != nil {
		return fmt.Errorf("load grpc client tls: %w", err)
	}
	return nil
}
