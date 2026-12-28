package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest"

	"base/internal/config"
	"base/internal/routing"
	"base/web"
)

// bffServiceURLs 是 BFF 代理到的领域服务地址，全部可通过环境变量覆盖（容器编排中指向各服务名）。
func bffServiceURLs() map[string]string {
	return map[string]string{
		routing.RoleIdentity:   envOr("IDENTITY_URL", "http://identity:8080"),
		routing.RoleTask:       envOr("TASK_URL", "http://task:8080"),
		routing.RoleTraining:   envOr("TRAINING_URL", "http://training:8080"),
		routing.RoleModelAsset: envOr("MODELASSET_URL", "http://modelasset:8080"),
		routing.RoleInference:  envOr("INFERENCE_URL", "http://inference:8080"),
		routing.RoleIDE:        envOr("IDE_URL", "http://ide:8080"),
		routing.RoleGovernance: envOr("GOVERNANCE_URL", "http://governance:8080"),
		routing.RoleGateway:    envOr("GATEWAY_URL", "http://gateway:8080"),
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// runBFF 是系统唯一公网/平台入口（API Gateway / Backend-for-Frontend）：
//   - 内嵌 Web 控制台静态资源；
//   - /api/v1/** 与 /v1,/v2 依据 routing.ClassifyPath 反向代理到领域微服务或推理网关；
//   - 不直接访问数据库，不启动后台 worker。
func runBFF(ctx context.Context, cfg config.Config) error {
	proxy, err := newServiceProxy()
	if err != nil {
		return err
	}

	server := rest.MustNewServer(cfg.RestConf,
		rest.WithFileServer("/web", http.FS(spaFS{web.DistFS()})),
		rest.WithNotFoundHandler(proxy),
	)
	defer server.Stop()

	// Web 入口与健康检查（BFF 自身不依赖数据库）
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/web",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.RedirectHandler("/web/", http.StatusFound).ServeHTTP(w, r)
		}),
	})
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.RedirectHandler("/web/", http.StatusFound).ServeHTTP(w, r)
		}),
	})
	health := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeBFFJSON(w, http.StatusOK, map[string]any{"status": "ok", "role": routing.RoleBFF})
	})
	ready := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failed := map[string]string{}
		for role, addr := range bffGRPCTargets() {
			if err := checkGRPCHealth(r.Context(), role, addr); err != nil {
				failed[role] = err.Error()
			}
		}
		if len(failed) > 0 {
			writeBFFJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "not_ready", "role": routing.RoleBFF, "failed": failed,
			})
			return
		}
		writeBFFJSON(w, http.StatusOK, map[string]any{"status": "ok", "role": routing.RoleBFF, "grpc": "ok"})
	})
	server.AddRoute(rest.Route{Method: http.MethodGet, Path: "/healthz", Handler: health})
	server.AddRoute(rest.Route{Method: http.MethodGet, Path: "/readyz", Handler: ready})
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/metrics",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			_, _ = w.Write([]byte("# HELP ml_platform_service_info Static service role info.\n# TYPE ml_platform_service_info gauge\nml_platform_service_info{role=\"bff\"} 1\n"))
		}),
	})

	log.Printf("service role=%s listening on %s", routing.RoleBFF, cfg.Addr)
	go func() {
		<-ctx.Done()
		log.Printf("shutting down role=%s: draining in-flight requests ...", routing.RoleBFF)
		server.Stop()
	}()
	server.Start()
	time.Sleep(2 * time.Second)
	log.Printf("bye role=%s", routing.RoleBFF)
	return nil
}

type serviceProxy struct {
	targets map[string]string
	proxies map[string]*httputil.ReverseProxy
}

func newServiceProxy() (*serviceProxy, error) {
	targets := bffServiceURLs()
	sp := &serviceProxy{targets: targets, proxies: make(map[string]*httputil.ReverseProxy, len(targets))}
	for role, raw := range targets {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("invalid upstream URL for role %s: %q (%v)", role, raw, err)
		}
		target := u
		roleCopy := role
		p := httputil.NewSingleHostReverseProxy(target)
		// SSE / 流式推理必须立即 flush，不能等缓冲区满。
		p.FlushInterval = -1
		p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("bff proxy error role=%s path=%s err=%v", roleCopy, r.URL.Path, err)
			writeBFFJSON(w, http.StatusServiceUnavailable, map[string]any{
				"code": 503, "msg": "upstream service unavailable", "data": nil,
			})
		}
		sp.proxies[role] = p
	}
	return sp, nil
}

// ServeHTTP 按 routing.ClassifyPath 将请求转发到对应服务；未知路径返回统一 404 JSON。
func (sp *serviceProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	role := routing.ClassifyPath(r.URL.Path)
	if role == "" {
		writeBFFJSON(w, http.StatusNotFound, map[string]any{
			"code": 404, "msg": "route not found", "data": nil,
		})
		return
	}
	p, ok := sp.proxies[role]
	if !ok {
		writeBFFJSON(w, http.StatusBadGateway, map[string]any{
			"code": 502, "msg": "no upstream configured for route", "data": nil,
		})
		return
	}
	// 保留跨服务追踪线索，便于在领域服务日志中定位来源入口。
	if r.Header.Get("X-Forwarded-Prefix") == "" {
		r.Header.Set("X-Forwarded-Prefix", "/api/v1")
	}
	p.ServeHTTP(w, r)
}

func writeBFFJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
