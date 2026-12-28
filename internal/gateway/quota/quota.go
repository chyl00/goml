// Package quota 进程内单实例配额管理：RPM/TPM/Token 预算与项目日预算。
// 说明：状态保存在进程内存，多副本部署时各副本独立计数（设计边界，已在文档说明）。
package quota

import (
	"net/http"
	"sync"
	"time"

	"base/internal/config"
	"base/internal/gateway/auth"
)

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

// Manager 进程内配额管理器。
type Manager struct {
	mu       sync.Mutex
	states   map[string]*quotaState
	projects map[string]*projectQuotaState
	limits   map[string]config.ProjectQuotaConfig
}

// New 创建配额管理器（limits 为 project → 配额配置）。
func New(limits map[string]config.ProjectQuotaConfig) *Manager {
	return &Manager{
		states:   map[string]*quotaState{},
		projects: map[string]*projectQuotaState{},
		limits:   limits,
	}
}

func (q *Manager) state(id string) *quotaState {
	st := q.states[id]
	if st == nil {
		st = &quotaState{}
		q.states[id] = st
	}
	return st
}

// Check 请求前检查 RPM / TPM / Token 预算；返回状态码（0=通过，429=限流）与错误信息
// 项目级日预算：Check 时预扣 1 token 预留（防并发突破），Record 时结算实际值
func (q *Manager) Check(id string, ident auth.Identity, now time.Time) (int, string) {
	if id == "" {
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
func (q *Manager) checkProjectQuota(ident auth.Identity, now time.Time) (int, string) {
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
func (q *Manager) Record(id string, promptTokens, completionTokens int, cost float64, now time.Time) {
	if id == "" {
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
func (q *Manager) AllowRequest(id string, ident auth.Identity, now time.Time) (int, string) {
	status, msg := q.Check(id, ident, now)
	if status != 0 {
		return status, msg
	}
	if id != "" {
		q.mu.Lock()
		st := q.state(id)
		st.rpmEvents = append(st.rpmEvents, now)
		st.lastSeen = now
		q.mu.Unlock()
	}
	return 0, ""
}

// UsageSnapshot 配额状态观测（测试/内部使用）
func (q *Manager) UsageSnapshot(id string) (tokens int64, cost float64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.states[id]
	if st == nil {
		return 0, 0
	}
	return st.tokensUsed, st.costUsed
}
