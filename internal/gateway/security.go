package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"base/internal/config"
	"base/internal/model"
	"base/internal/store"
)

// Identity 一次推理请求的调用方身份（静态 env Key 或 API Key 表）
type Identity struct {
	APIKeyID        string
	Project         string
	Scopes          []string
	AllowedModels   []string
	AllowedProjects []string // F10：允许使用的项目列表（空 = 不限制）
	RPMLimit        int
	TPMLimit        int
	TokenBudget     int64
	Static          bool
}

// HashAPIKey 计算 API Key 哈希（库中只存哈希，不存明文）
func HashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// GenerateAPIKey 生成平台推理 API Key：sk-mi-<48位hex>，返回明文/前缀/哈希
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

func extractAPIKey(r *http.Request) string {
	key := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if key == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			key = strings.TrimSpace(auth[7:])
		}
	}
	return key
}

type keyCacheEntry struct {
	key     *model.InferenceAPIKey
	expires time.Time
}

// authenticate 校验 API Key：静态 env Key（兼容 dev/引导）→ API Key 表（哈希）→ 无配置 dev 模式放行
func (g *Gateway) authenticate(r *http.Request) (Identity, int, string) {
	key := extractAPIKey(r)
	if key != "" {
		// 常数时间比较：累积所有比较结果后统一判断，不提前退出（防时序攻击泄露 key 数量/位置）。
		// 注意判断必须 != 0：配置含重复 key 时 matched 累积为 2，== 1 会误拒合法 key。
		matched := 0
		for _, k := range g.keys {
			matched |= subtle.ConstantTimeCompare([]byte(key), []byte(k))
		}
		if matched != 0 {
			return Identity{APIKeyID: "env-static", Project: "default", Static: true}, 0, ""
		}
		if g.st != nil {
			if k, ok := g.lookupAPIKeyByCache(r.Context(), key); ok {
				if !k.Enabled {
					return Identity{}, http.StatusUnauthorized, "api key disabled"
				}
				if k.ExpiresAt != nil && time.Now().After(*k.ExpiresAt) {
					return Identity{}, http.StatusUnauthorized, "api key expired"
				}
				return Identity{
					APIKeyID:        k.ID,
					Project:         k.Project,
					Scopes:          k.Scopes,
					AllowedModels:   k.AllowedModels,
					AllowedProjects: k.AllowedProjects,
					RPMLimit:        k.RPMLimit,
					TPMLimit:        k.TPMLimit,
					TokenBudget:     k.TokenBudget,
				}, 0, ""
			}
		}
	}
	if len(g.keys) == 0 {
		return Identity{APIKeyID: "dev", Project: "default", Static: true}, 0, ""
	}
	return Identity{}, http.StatusUnauthorized, "invalid api key"
}

func (g *Gateway) lookupAPIKeyByCache(ctx context.Context, plaintext string) (*model.InferenceAPIKey, bool) {
	hash := HashAPIKey(plaintext)
	now := time.Now()
	g.keyCacheMu.RLock()
	entry, ok := g.keyCache[hash]
	g.keyCacheMu.RUnlock()
	if ok && now.Before(entry.expires) {
		if entry.key == nil {
			return nil, false
		}
		return entry.key, true
	}
	key, err := g.st.GetInferenceAPIKeyByHash(ctx, hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// 负缓存避免无效 key 打库；TTL 取较短值
			g.keyCacheMu.Lock()
			g.keyCache[hash] = keyCacheEntry{key: nil, expires: now.Add(g.keyTTL)}
			g.keyCacheMu.Unlock()
		}
		return nil, false
	}
	g.keyCacheMu.Lock()
	g.keyCache[hash] = keyCacheEntry{key: key, expires: now.Add(g.keyTTL)}
	g.keyCacheMu.Unlock()
	return key, true
}

// InvalidateAPIKeyCache 清理 API Key 缓存（吊销/创建后调用，保证立即生效）
func (g *Gateway) InvalidateAPIKeyCache() {
	g.keyCacheMu.Lock()
	g.keyCache = map[string]keyCacheEntry{}
	g.keyCacheMu.Unlock()
}

// ---- 进程内配额/限流（单实例 / 无 Redis 降级；Redis 分布式限流可在此接口后扩展）----

type tokenEvent struct {
	at     time.Time
	tokens int
}

type quotaState struct {
	rpmEvents  []time.Time
	tpmEvents  []tokenEvent
	tokensUsed int64
	costUsed   float64
	lastSeen   time.Time
	project    string // 项目级配额聚合用
}

// projectQuotaState 项目级配额状态（日 token 预算按天重置 + TPM 窗口）
type projectQuotaState struct {
	day       string
	tokens    int64
	tpmEvents []tokenEvent
}

type quotaManager struct {
	mu       sync.Mutex
	states   map[string]*quotaState
	projects map[string]*projectQuotaState
	limits   map[string]config.ProjectQuotaConfig
}

func newQuotaManager(limits map[string]config.ProjectQuotaConfig) *quotaManager {
	return &quotaManager{states: map[string]*quotaState{}, projects: map[string]*projectQuotaState{}, limits: limits}
}

func (q *quotaManager) state(id string) *quotaState {
	st := q.states[id]
	if st == nil {
		st = &quotaState{}
		q.states[id] = st
	}
	return st
}

// Check 请求前检查 RPM / TPM / Token 预算；返回状态码（0=通过，429=限流）与错误信息
// 项目级日预算：Check 时预扣 1 token 预留（防并发突破），Record 时结算实际值
func (q *quotaManager) Check(id string, ident Identity, now time.Time) (int, string) {
	if ident.Static || id == "" {
		return 0, ""
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	// lazy cleanup：仅删除零用量状态（有累计用量的不删，防止日预算被重置绕过）
	for k, st := range q.states {
		if st.tokensUsed == 0 && st.costUsed == 0 && len(st.tpmEvents) == 0 && now.Sub(st.lastSeen) > 5*time.Minute {
			delete(q.states, k)
		}
	}
	st := q.state(id)
	st.lastSeen = now
	st.project = ident.Project
	if status, msg := q.checkProjectQuota(ident, now); status != 0 {
		return status, msg
	}
	cutoff := now.Add(-time.Minute)
	// 清理过期窗口
	rpm := st.rpmEvents[:0]
	for _, t := range st.rpmEvents {
		if t.After(cutoff) {
			rpm = append(rpm, t)
		}
	}
	st.rpmEvents = rpm
	tpm := st.tpmEvents[:0]
	for _, e := range st.tpmEvents {
		if e.at.After(cutoff) {
			tpm = append(tpm, e)
		}
	}
	st.tpmEvents = tpm
	if ident.RPMLimit > 0 && len(st.rpmEvents) >= ident.RPMLimit {
		return http.StatusTooManyRequests, "api key rpm limit exceeded"
	}
	if ident.TokenBudget > 0 && st.tokensUsed >= ident.TokenBudget {
		return http.StatusTooManyRequests, "api key token budget exhausted"
	}
	if ident.TPMLimit > 0 {
		used := 0
		for _, e := range st.tpmEvents {
			used += e.tokens
		}
		if used >= ident.TPMLimit {
			return http.StatusTooManyRequests, "api key tpm limit exceeded"
		}
	}
	return 0, ""
}

// checkProjectQuota 项目级配额检查（日 token 预算按天重置 + TPM 窗口）
// Check 通过后预扣 1 token 预留（防并发突破），Record 时结算实际值
func (q *quotaManager) checkProjectQuota(ident Identity, now time.Time) (int, string) {
	limit, ok := q.limits[ident.Project]
	if !ok || (limit.TokenBudgetDaily <= 0 && limit.TPMLimit <= 0) {
		return 0, ""
	}
	day := now.Format("2006-01-02")
	ps := q.projects[ident.Project]
	if ps == nil || ps.day != day {
		ps = &projectQuotaState{day: day}
		q.projects[ident.Project] = ps
	}
	if limit.TokenBudgetDaily > 0 && ps.tokens+1 >= limit.TokenBudgetDaily {
		return http.StatusTooManyRequests, "project " + ident.Project + " daily token budget exhausted"
	}
	if limit.TPMLimit > 0 {
		cutoff := now.Add(-time.Minute)
		tpm := ps.tpmEvents[:0]
		for _, e := range ps.tpmEvents {
			if e.at.After(cutoff) {
				tpm = append(tpm, e)
			}
		}
		ps.tpmEvents = tpm
		used := 0
		for _, e := range ps.tpmEvents {
			used += e.tokens
		}
		if used >= limit.TPMLimit {
			return http.StatusTooManyRequests, "project " + ident.Project + " tpm limit exceeded"
		}
	}
	// 预扣 1 token 预留（防并发突破日预算）
	if limit.TokenBudgetDaily > 0 {
		ps.tokens++
	}
	return 0, ""
}

// Record 记录一次请求的 token/成本占用，并记入 RPM/TPM 窗口与项目级日预算
// 结算 Check 时预扣的 1 token 预留，改为实际值
func (q *quotaManager) Record(id string, promptTokens, completionTokens int, cost float64, now time.Time) {
	if id == "" || id == "env-static" || id == "dev" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.state(id)
	total := promptTokens + completionTokens
	st.tokensUsed += int64(total)
	st.costUsed += cost
	if total > 0 {
		st.tpmEvents = append(st.tpmEvents, tokenEvent{at: now, tokens: total})
	}
	st.lastSeen = now
	// 项目级日预算：Check 时预扣 1，Record 时结算（减去预留，加上实际）
	if st.project != "" {
		if ps := q.projects[st.project]; ps != nil {
			ps.tokens-- // 结算预留
			ps.tokens += int64(total)
			if total > 0 {
				ps.tpmEvents = append(ps.tpmEvents, tokenEvent{at: now, tokens: total})
			}
		}
	}
}

// AllowRequest 预留请求配额（先记录 RPM 时间戳，token 完成后再记账）
func (q *quotaManager) AllowRequest(id string, ident Identity, now time.Time) (int, string) {
	status, msg := q.Check(id, ident, now)
	if status != 0 {
		return status, msg
	}
	if !ident.Static && id != "" {
		q.mu.Lock()
		st := q.state(id)
		st.rpmEvents = append(st.rpmEvents, now)
		st.lastSeen = now
		q.mu.Unlock()
	}
	return 0, ""
}

// UsageSnapshot 配额状态观测（测试/内部使用）
func (q *quotaManager) UsageSnapshot(id string) (tokens int64, cost float64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.states[id]
	if st == nil {
		return 0, 0
	}
	return st.tokensUsed, st.costUsed
}
