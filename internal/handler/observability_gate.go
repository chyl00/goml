package handler

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"base/internal/config"
)

// docsEnabled 返回 Swagger/OpenAPI 文档是否开放：显式配置优先；未配置时生产关闭、开发开放。
func docsEnabled(cfg config.ObservabilityConfig, production bool) bool {
	if cfg.DocsEnabled != nil {
		return *cfg.DocsEnabled
	}
	return !production
}

// MetricsAccessHandler 保护 Prometheus /metrics：
//   - 配置 observability.metricsToken 后要求 Authorization: Bearer <token>（常量时间比较）；
//   - production 未配置 token 时 fail-closed 返回 403，避免指标（含模型/路径/错误码标签）裸奔；
//   - development 未配置 token 时保持免鉴权以便本地调试。
func MetricsAccessHandler(cfg config.ObservabilityConfig, production bool, next http.Handler) http.Handler {
	token := strings.TrimSpace(cfg.MetricsToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			if production {
				writePlainError(w, http.StatusForbidden, "metrics endpoint requires observability.metricsToken in production")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			writePlainError(w, http.StatusUnauthorized, "metrics bearer token required")
			return
		}
		got := strings.TrimSpace(auth[len(prefix):])
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			writePlainError(w, http.StatusUnauthorized, "invalid metrics bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writePlainError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}
