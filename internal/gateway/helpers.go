package gateway

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"
)

func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	// 粗略估算：CJK 等非 ASCII 字符约 1 token/字，ASCII 约 4 字符/token（审计 P2）
	cjk := 0
	total := 0
	for _, r := range s {
		total++
		if r >= 0x2E80 {
			cjk++
		}
	}
	ascii := total - cjk
	return cjk + (ascii+3)/4
}

func estimatePromptTokens(body []byte) int {
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		log.Printf("estimatePromptTokens: unmarshal error: %v", err)
		return 0
	}
	total := 0
	for _, m := range req.Messages {
		var text string
		if err := json.Unmarshal(m.Content, &text); err == nil {
			total += estimateTextTokens(text)
			continue
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(m.Content, &parts); err == nil {
			for _, p := range parts {
				total += estimateTextTokens(p.Text)
			}
		}
	}
	return total
}

// ClientIP 导出的客户端 IP 提取（供 handler 层批量推理等入口复用同一规范化逻辑）
func ClientIP(r *http.Request) string { return clientIP(r) }

func clientIP(r *http.Request) string {
	// 仅在反向代理场景可信：XFF 取第一段且必须是合法 IP，否则回落 RemoteAddr；
	// 不校验的任意字符串会污染审计日志（日志注入）并伪造来源 IP（审计 P2）。
	if ip := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); ip != "" {
		parts := strings.Split(ip, ",")
		if first := strings.TrimSpace(parts[0]); first != "" {
			if parsed := net.ParseIP(first); parsed != nil {
				return parsed.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if parsed := net.ParseIP(host); parsed != nil {
			return parsed.String()
		}
		return host
	}
	return r.RemoteAddr
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// upstreamChatURL 兼容不同厂商 OpenAI 兼容路径：
//   - 百炼 DashScope: https://dashscope.aliyuncs.com/compatible-mode → /v1/chat/completions
//   - 本地 vLLM/OpenAI: http://host:8000 或 https://api.openai.com/v1 → /v1/chat/completions 或 /chat/completions
//   - 火山方舟 Ark: https://ark.cn-beijing.volces.com/api/v3 → /chat/completions
func upstreamChatURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/v1") || strings.HasSuffix(base, "/v2") ||
		strings.HasSuffix(base, "/v3") || strings.HasSuffix(base, "/v4") ||
		strings.Contains(base, "/api/v3") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// resolveTargetProject 解析 X-Project-Id 跨项目调用目标：
//   - 未指定或与 Key 默认项目一致：沿用默认项目（仍需通过 AllowsProject 校验）；
//   - 指定其他项目：仅当 Key 的 AllowedProjects 显式包含目标项目时允许（空白名单不放行跨项目，
//     避免默认 Key 伪造 X-Project-Id 读取/写入其他项目配额、审计与缓存分区）。
func resolveTargetProject(ident Identity, requested string) (string, bool) {
	requested = strings.TrimSpace(requested)
	if requested == "" || requested == ident.Project {
		return ident.Project, ident.AllowsProject(ident.Project)
	}
	if len(ident.AllowedProjects) == 0 {
		return "", false
	}
	if !ident.AllowsProject(requested) {
		return "", false
	}
	return requested, true
}

// cachePartition 生成网关响应缓存的租户隔离分区（project + apiKey）。
// 对齐 LiteLLM 精确缓存按 caller 分区：默认不跨项目/跨 Key 共享响应，避免租户数据回显；
// 身份字段都为空时返回空串，调用方跳过缓存（fail-closed）。
func cachePartition(ident Identity) string {
	project := strings.TrimSpace(ident.Project)
	key := strings.TrimSpace(ident.APIKeyID)
	if project == "" && key == "" {
		return ""
	}
	return project + "|" + key
}

// quotaExceededCode 将配额拒绝原因映射为可机读的 429 细分错误码。
// 对齐主流 MaaS 网关（百炼/LiteLLM/OpenAI）做法：HTTP 状态统一 429，code 区分 RPM/TPM/预算/项目预算，
// 客户端可据此决定退避、切换 Key 或停止重试。
func quotaExceededCode(message string) string {
	m := strings.ToLower(message)
	switch {
	case strings.Contains(m, "project") && strings.Contains(m, "daily token budget"):
		return "project_budget_exhausted"
	case strings.Contains(m, "project") && strings.Contains(m, "tpm"):
		return "project_tpm_limit_exceeded"
	case strings.Contains(m, "rpm"):
		return "rpm_limit_exceeded"
	case strings.Contains(m, "tpm"):
		return "tpm_limit_exceeded"
	case strings.Contains(m, "token budget"):
		return "budget_exhausted"
	default:
		return "quota_exceeded"
	}
}

func writeOpenAIError(w http.ResponseWriter, status int, message, errType, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errType,
			"code":    code,
		},
	})
}
