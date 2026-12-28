package logic

import (
	"sync"
	"time"
)

// aiAssistGuard 免费 AI 辅助的进程内限流/配额护栏（单实例 60 服务器足够；多副本需迁移到 Redis）。
// 约束维度：
//   - 每用户每分钟请求数（防止脚本刷免费本地 GPU）
//   - 每用户并发在途请求数（防止单用户占满网关并发槽与 vLLM 队列）
//   - 每用户每日 token 预算（prompt+completion，按成功响应记账）
type aiAssistGuard struct {
	mu    sync.Mutex
	users map[string]*aiAssistUserState
}

type aiAssistUserState struct {
	inflight    int
	windowStart time.Time
	windowCount int
	day         string
	dailyTokens int
	lastSeen    time.Time
}

func newAIAssistGuard() *aiAssistGuard {
	return &aiAssistGuard{users: map[string]*aiAssistUserState{}}
}

// acquire 原子检查并占用一次调用配额；返回空字符串表示放行，否则返回拒绝原因。
func (g *aiAssistGuard) acquire(user string, rpm, maxConcurrency, dailyTokenBudget int, now time.Time) string {
	if user == "" {
		user = "anonymous"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.users) > 1024 {
		g.pruneLocked(now)
	}
	st := g.users[user]
	if st == nil {
		st = &aiAssistUserState{}
		g.users[user] = st
	}
	st.lastSeen = now
	day := now.Format("2006-01-02")
	if st.day != day {
		st.day = day
		st.dailyTokens = 0
	}
	if dailyTokenBudget > 0 && st.dailyTokens >= dailyTokenBudget {
		return "daily_token_budget"
	}
	if maxConcurrency > 0 && st.inflight >= maxConcurrency {
		return "concurrency_limit"
	}
	if rpm > 0 {
		if st.windowStart.IsZero() || now.Sub(st.windowStart) >= time.Minute {
			st.windowStart = now
			st.windowCount = 0
		}
		if st.windowCount >= rpm {
			return "rate_limit"
		}
	}
	st.inflight++
	if rpm > 0 {
		st.windowCount++
	}
	return ""
}

// release 释放并发占用。
func (g *aiAssistGuard) release(user string) {
	if user == "" {
		user = "anonymous"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.users[user]; st != nil {
		if st.inflight > 0 {
			st.inflight--
		}
		st.lastSeen = time.Now()
	}
}

// addTokens 成功调用后记账；达到预算后下一次调用在 acquire 阶段被拒绝。
func (g *aiAssistGuard) addTokens(user string, tokens int, now time.Time) {
	if tokens <= 0 {
		return
	}
	if user == "" {
		user = "anonymous"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.users[user]
	if st == nil {
		st = &aiAssistUserState{day: now.Format("2006-01-02")}
		g.users[user] = st
	}
	day := now.Format("2006-01-02")
	if st.day != day {
		st.day = day
		st.dailyTokens = 0
	}
	st.dailyTokens += tokens
	st.lastSeen = now
}

func (g *aiAssistGuard) pruneLocked(now time.Time) {
	for user, st := range g.users {
		if st.inflight == 0 && now.Sub(st.lastSeen) > 24*time.Hour {
			delete(g.users, user)
		}
	}
}

func (g *aiAssistGuard) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.users = map[string]*aiAssistUserState{}
}

// aiAssistGuardDefault 包级默认护栏（ServiceContext 不新增字段，保持构造兼容）。
var aiAssistGuardDefault = newAIAssistGuard()

func aiAssistLimitMessage(reason string) string {
	switch reason {
	case "daily_token_budget":
		return "daily token budget exceeded for free AI assist"
	case "concurrency_limit":
		return "too many concurrent AI assist requests for this user"
	case "rate_limit":
		return "per-user rate limit exceeded for free AI assist"
	default:
		return "free AI assist quota exceeded"
	}
}
