package config

import "testing"

// TestApplyRestDefaults 回归：viper.Unmarshal 不会填充 rest.RestConf 的 json default 值，
// 必须由 applyRestDefaults 显式补齐超时/中间件/连接数，否则服务无请求超时与 panic 恢复。
func TestApplyRestDefaults(t *testing.T) {
	var c Config
	applyRestDefaults(&c)
	if c.RestConf.Timeout != 300000 {
		t.Fatalf("expected rest timeout 300000ms, got %d", c.RestConf.Timeout)
	}
	if !c.RestConf.Middlewares.Timeout || !c.RestConf.Middlewares.Recover || !c.RestConf.Middlewares.MaxConns {
		t.Fatalf("expected timeout/recover/maxConns middlewares enabled: %#v", c.RestConf.Middlewares)
	}
	if c.RestConf.MaxConns != 10000 || c.RestConf.MaxBytes != 8<<20 || c.RestConf.CpuThreshold != 900 {
		t.Fatalf("unexpected rest defaults: %#v", c.RestConf)
	}

	var explicit Config
	explicit.RestConf.Timeout = 60000
	explicit.RestConf.MaxConns = 42
	applyRestDefaults(&explicit)
	if explicit.RestConf.Timeout != 60000 || explicit.RestConf.MaxConns != 42 {
		t.Fatalf("explicit rest values should be preserved, got timeout=%d maxConns=%d", explicit.RestConf.Timeout, explicit.RestConf.MaxConns)
	}
}
