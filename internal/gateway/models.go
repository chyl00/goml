package gateway

import (
	"context"
	"errors"
	"net/http"
	"time"

	"base/internal/model"
	"base/internal/ports"
	"base/internal/store"
)

// invalidateLocalServiceCache 清理当前进程路由缓存（供本机调用与 Pub/Sub 回调复用）。
func (g *Gateway) invalidateLocalServiceCache(modelName string) {
	g.svcCacheMu.Lock()
	defer g.svcCacheMu.Unlock()
	if modelName == "" {
		g.svcCache = map[string]svcCacheEntry{}
		return
	}
	delete(g.svcCache, modelName)
}

// InvalidateServiceCache 服务状态/端点变化后主动失效路由缓存，
// 并通过 Redis Pub/Sub 广播到所有 gateway 副本（控制面与数据面分进程部署时数据面立即可见）。
func (g *Gateway) InvalidateServiceCache(modelName string) {
	g.invalidateLocalServiceCache(modelName)
	g.keySubMu.Lock()
	cli := g.keyRedis
	g.keySubMu.Unlock()
	if cli != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = cli.Publish(ctx, serviceCacheInvalidateChannel, modelName).Err()
	}
}

func (g *Gateway) lookupLocalService(ctx context.Context, modelName string) (*model.InferenceService, bool, error) {
	if g.st == nil {
		return nil, false, nil
	}
	now := time.Now()
	g.svcCacheMu.RLock()
	entry, ok := g.svcCache[modelName]
	g.svcCacheMu.RUnlock()
	if ok && now.Before(entry.expires) && entry.svc != nil {
		return entry.svc, true, nil
	}
	svc, err := g.st.GetInferenceServiceByModel(ctx, modelName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if svc == nil {
		return nil, false, nil
	}
	g.svcCacheMu.Lock()
	g.svcCache[modelName] = svcCacheEntry{svc: svc, expires: now.Add(g.routeTTL)}
	g.svcCacheMu.Unlock()
	return svc, true, nil
}

// ModelsHandler GET /v1/models：合并本地推理服务与云厂商模型目录
func (g *Gateway) ModelsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ident, status, msg := g.authenticate(r)
		if status != 0 {
			writeOpenAIError(w, status, msg, "authentication_error", "invalid_api_key")
			return
		}
		if r.Method != http.MethodGet {
			writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
			return
		}
		if !ident.AllowsScope(ports.ScopeModelsList) {
			writeOpenAIError(w, http.StatusForbidden, "api key missing required scope "+ports.ScopeModelsList, "permission_error", "insufficient_scope")
			return
		}
		if !ident.AllowsProject(ident.Project) {
			writeOpenAIError(w, http.StatusForbidden, "project not allowed for this api key", "permission_error", "project_not_allowed")
			return
		}
		now := time.Now().Unix()
		seen := map[string]bool{}
		data := make([]map[string]any, 0)

		if g.st != nil {
			svcs, err := g.st.ListActiveInferenceServices(r.Context())
			if err != nil && len(g.registry.ModelInfos()) == 0 {
				writeOpenAIError(w, http.StatusInternalServerError, "list inference services failed", "server_error", "internal_error")
				return
			}
			for _, svc := range svcs {
				name := svc.ModelName
				if name == "" || seen[name] || !ident.AllowsModel(name) {
					continue
				}
				seen[name] = true
				data = append(data, map[string]any{
					"id":            name,
					"object":        "model",
					"created":       now,
					"owned_by":      "local-" + svc.Engine,
					"version":       svc.ModelVersion,
					"engine":        svc.Engine,
					"phase":         svc.Phase,
					"source":        "local",
					"contextWindow": 0,
				})
			}
		}
		for _, mi := range g.registry.ModelInfos() {
			if seen[mi.Alias] || !ident.AllowsModel(mi.Alias) {
				continue
			}
			seen[mi.Alias] = true
			owned := "cloud-provider"
			if len(mi.Providers) > 0 {
				owned = mi.Providers[0]
			}
			providers := mi.Providers
			if providers == nil {
				providers = []string{}
			}
			caps := mi.Capabilities
			if caps == nil {
				caps = []string{}
			}
			data = append(data, map[string]any{
				"id":            mi.Alias,
				"object":        "model",
				"created":       now,
				"owned_by":      owned,
				"source":        "catalog",
				"modelType":     mi.ModelType,
				"capabilities":  caps,
				"contextWindow": mi.ContextWindow,
				"maxOutput":     mi.MaxOutput,
				"rateLimitRpm":  mi.RateLimitRPM,
				"version":       mi.Version,
				"docsUrl":       mi.DocsURL,
				"providers":     providers,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	}
}
