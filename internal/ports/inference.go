// Package ports 定义跨层共享的推理契约（身份、错误、评测与统计 DTO 及其无状态辅助函数）。
// 该包是叶子包，仅依赖标准库：gateway 实现、logic/svc/handler 消费，避免业务层反向依赖网关实现。
package ports

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
)

// API Key Scope 目录（最小权限集合；未列出的 scope 一律视为非法）。
const (
	// ScopeInferenceInvoke 调用推理接口（/v1/chat/completions、/v1/completions、Triton infer、批量推理）。
	ScopeInferenceInvoke = "inference:invoke"
	// ScopeModelsList 查询模型目录/模型配置（/v1/models、/v2/models、/v2/models/:model/config）。
	ScopeModelsList = "models:list"
)

// validScopes 平台支持的 API Key Scope 集合。
var validScopes = map[string]bool{
	ScopeInferenceInvoke: true,
	ScopeModelsList:      true,
}

// DefaultScopes 返回迁移/新建 Key 的默认最小权限集合（基础推理 + 模型目录读取）。
// 返回新切片，避免调用方修改共享底层数组。
func DefaultScopes() []string {
	return []string{ScopeInferenceInvoke, ScopeModelsList}
}

// IsValidScope 判断 scope 是否在平台目录内。
func IsValidScope(scope string) bool {
	return validScopes[strings.TrimSpace(scope)]
}

// Identity 一次推理请求的调用方身份（静态 env Key 或 API Key 表）。
type Identity struct {
	APIKeyID        string
	Project         string
	Scopes          []string
	AllowedModels   []string
	AllowedProjects []string // 允许使用的项目列表（空 = 不限制）
	RPMLimit        int
	TPMLimit        int
	TokenBudget     int64
	Static          bool
}

// AllowsScope 判断该身份是否拥有指定 Scope。
// 空 Scopes 默认拒绝（fail-closed）：历史空 Scope Key 由迁移 043 显式回填默认集合，不在运行时兜底为全权限。
func (id Identity) AllowsScope(scope string) bool {
	if len(id.Scopes) == 0 {
		return false
	}
	for _, s := range id.Scopes {
		if strings.TrimSpace(s) == scope {
			return true
		}
	}
	return false
}

// AllowsProject 判断该身份当前绑定的项目是否在 AllowedProjects 白名单内（空 = 不限制）。
func (id Identity) AllowsProject(project string) bool {
	if len(id.AllowedProjects) == 0 {
		return true
	}
	project = strings.TrimSpace(project)
	if project == "" {
		return false
	}
	for _, p := range id.AllowedProjects {
		if strings.TrimSpace(p) == project {
			return true
		}
	}
	return false
}

// AllowsModel 判断该身份是否被允许调用指定模型（AllowedModels 为空 = 不限制）。
func (id Identity) AllowsModel(modelName string) bool {
	if len(id.AllowedModels) == 0 {
		return true
	}
	for _, m := range id.AllowedModels {
		if m == modelName {
			return true
		}
	}
	return false
}

// HashAPIKey 计算 API Key 的 SHA-256 哈希（库中只存哈希，不存明文）。
func HashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// GenerateAPIKey 生成平台推理 API Key：sk-mi-<48位hex>，返回明文/前缀/哈希。
func GenerateAPIKey() (plaintext, prefix, hash string, err error) {
	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	plaintext = "sk-mi-" + hex.EncodeToString(buf)
	prefix = plaintext[:len("sk-mi-")+6]
	hash = HashAPIKey(plaintext)
	return plaintext, prefix, hash, nil
}

// ExtractAPIKey 从请求头提取 API Key（X-API-Key 优先，其次 Authorization: Bearer）。
func ExtractAPIKey(r *http.Request) string {
	key := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if key == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			key = strings.TrimSpace(auth[7:])
		}
	}
	return key
}

var (
	// ErrModelNotAllowed 推理 API Key 的 AllowedModels 白名单未包含目标模型。
	ErrModelNotAllowed = errors.New("model not allowed for this api key")
	// ErrQuotaExceeded 推理 API Key / 项目配额不足（RPM/TPM/Token 预算）。
	ErrQuotaExceeded = errors.New("quota exceeded")
	// ErrScopeNotAllowed 推理 API Key 缺少目标操作所需的 Scope（最小权限，fail-closed）。
	ErrScopeNotAllowed = errors.New("api key scope not allowed")
)

// EvalSample 一条评测样本。
type EvalSample struct {
	Input    string `json:"input"`
	Expected string `json:"expected,omitempty"`
}

// EvalItem 单条评测结果。
type EvalItem struct {
	Input     string  `json:"input"`
	Expected  string  `json:"expected,omitempty"`
	Output    string  `json:"output,omitempty"`
	Passed    bool    `json:"passed"`
	Score     float64 `json:"score"`
	Provider  string  `json:"provider,omitempty"`
	Version   string  `json:"version,omitempty"`
	LatencyMs float64 `json:"latencyMs"`
	Cost      float64 `json:"cost"`
	Tokens    int     `json:"tokens"`
	Error     string  `json:"error,omitempty"`
}

// EvalSummary 评测汇总（用于质量门禁/跨厂商对比）。
type EvalSummary struct {
	Model         string     `json:"model"`
	TotalSamples  int        `json:"totalSamples"`
	PassedSamples int        `json:"passedSamples"`
	PassRate      float64    `json:"passRate"`
	AvgScore      float64    `json:"avgScore"`
	AvgLatencyMs  float64    `json:"avgLatencyMs"`
	TotalCost     float64    `json:"totalCost"`
	Items         []EvalItem `json:"items"`
}

// StatsSnapshot 单个模型的网关流量快照。
type StatsSnapshot struct {
	Model         string    `json:"model"`
	Inflight      int       `json:"inflight"`
	QueueDepth    int       `json:"queueDepth"`
	P50LatencyMs  float64   `json:"p50LatencyMs"`
	P95LatencyMs  float64   `json:"p95LatencyMs"`
	P99LatencyMs  float64   `json:"p99LatencyMs"`
	AvgTTFTMs     float64   `json:"avgTtftMs"`
	P95TTFTMs     float64   `json:"p95TtftMs"`
	AvgTPOTMs     float64   `json:"avgTpotMs"`
	P95TPOTMs     float64   `json:"p95TpotMs"`
	ErrorRate     float64   `json:"errorRate"`
	QPS           float64   `json:"qps"`
	Requests      int64     `json:"requests"`
	Errors        int64     `json:"errors"`
	Tokens        int64     `json:"tokens"`
	LastRequestAt time.Time `json:"lastRequestAt,omitempty"`
}

// GatewayStats 暴露给业务层的只读流量统计端口。
type GatewayStats interface {
	SnapshotAll() map[string]StatsSnapshot
}
