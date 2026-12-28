package gateway

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	gwauth "base/internal/gateway/auth"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/store"
)

// Identity 推理调用方身份（类型别名：实现位于子包 gateway/auth）。
type Identity = gwauth.Identity

// HashAPIKey 计算 API Key 哈希（兼容旧入口，实现位于 gateway/auth）。
func HashAPIKey(key string) string { return gwauth.HashAPIKey(key) }

// GenerateAPIKey 生成平台推理 API Key（兼容旧入口，实现位于 gateway/auth）。
func GenerateAPIKey() (plaintext, prefix, hash string, err error) {
	return gwauth.GenerateAPIKey()
}

type keyCacheEntry struct {
	key     *model.InferenceAPIKey
	expires time.Time
}

// authenticate 校验 API Key：静态 env Key（兼容 dev/引导）→ API Key 表（哈希）→ 无配置 dev 模式放行
func (g *Gateway) authenticate(r *http.Request) (Identity, int, string) {
	key := gwauth.ExtractAPIKey(r)
	if key != "" {
		// 常数时间比较：累积所有比较结果后统一判断，不提前退出（防时序攻击泄露 key 数量/位置）。
		// 注意判断必须 != 0：配置含重复 key 时 matched 累积为 2，== 1 会误拒合法 key。
		matched := 0
		for _, k := range g.keys {
			matched |= subtle.ConstantTimeCompare([]byte(key), []byte(k))
		}
		if matched != 0 {
			// 静态 env Key 不再拥有任何豁免：显式授予默认安全 Scope，并照常走配额/项目预算/审计。
			return Identity{APIKeyID: "env-static", Project: "default", Scopes: ports.DefaultScopes(), Static: true}, 0, ""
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
	// 无任何静态 Key 时：仅显式开启 gateway.allowAnonymous 才放行 dev 身份（默认 fail-closed，审计 P1-6）
	if len(g.keys) == 0 {
		if g.cfg.AllowAnonymous {
			return Identity{APIKeyID: "dev", Project: "default", Scopes: ports.DefaultScopes(), Static: true}, 0, ""
		}
		return Identity{}, http.StatusUnauthorized, "api key not configured"
	}
	return Identity{}, http.StatusUnauthorized, "invalid api key"
}

// AuthenticateRequest 校验推理 API Key 并返回调用方身份。
// 导出给网关外围的 OpenAI 兼容端点（如批量推理 /v1/chat/completions/batch）复用同一套鉴权（审计 P0-1）。
func (g *Gateway) AuthenticateRequest(r *http.Request) (Identity, int, string) {
	return g.authenticate(r)
}

func (g *Gateway) lookupAPIKeyByCache(ctx context.Context, plaintext string) (*model.InferenceAPIKey, bool) {
	hash := gwauth.HashAPIKey(plaintext)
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
