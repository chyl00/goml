package handler

import "net/http"

// securityHeadersMiddleware 为全部 HTTP 响应补充安全基线响应头（对齐 OWASP Secure Headers / Helmet）：
//   - X-Content-Type-Options: nosniff 防 MIME 嗅探
//   - X-Frame-Options + CSP frame-ancestors: none 防点击劫持
//   - Referrer-Policy 防止 URL 中 token/ID 泄露给第三方
//   - Permissions-Policy 关闭不需要的浏览器能力
//   - HTTPS 请求追加 HSTS；HTTP 下不发送，避免本地开发/反代场景误缓存
//
// 通过 rest.Server.Use 全局挂载，覆盖业务 API、OpenAI 兼容网关、/healthz、/metrics 与 Swagger。
func securityHeadersMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if h.Get("X-Content-Type-Options") == "" {
			h.Set("X-Content-Type-Options", "nosniff")
		}
		if h.Get("X-Frame-Options") == "" {
			h.Set("X-Frame-Options", "DENY")
		}
		if h.Get("Content-Security-Policy") == "" {
			h.Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'self'")
		}
		if h.Get("Referrer-Policy") == "" {
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		}
		if h.Get("Permissions-Policy") == "" {
			h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		}
		isHTTPS := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
		if isHTTPS && h.Get("Strict-Transport-Security") == "" {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next(w, r)
	}
}
