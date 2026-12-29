package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/rest"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"

	"base/internal/config"
	"base/internal/grpcx"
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
	defer proxy.Close()
	readiness, err := newBFFReadinessChecker(cfg)
	if err != nil {
		return err
	}
	defer readiness.Close()

	server := rest.MustNewServer(cfg.RestConf,
		rest.WithFileServer("/web", http.FS(spaFS{web.DistFS()})),
		rest.WithNotFoundHandler(otelhttp.NewHandler(proxy, "bff-proxy")),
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
	ready := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		failed := readiness.Failed()
		coreFailed := map[string]string{}
		degraded := map[string]string{}
		for role, msg := range failed {
			if isBFFCoreRole(role) {
				coreFailed[role] = msg
			} else {
				degraded[role] = msg
			}
		}
		if len(coreFailed) > 0 {
			writeBFFJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "not_ready", "role": routing.RoleBFF, "failed": coreFailed, "degraded": degraded,
			})
			return
		}
		if len(degraded) > 0 {
			// 非核心依赖降级不摘除平台入口，仅上报 degraded 供监控告警。
			writeBFFJSON(w, http.StatusOK, map[string]any{
				"status": "degraded", "role": routing.RoleBFF, "grpc": "degraded", "degraded": degraded,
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

func isBFFCoreRole(role string) bool {
	return role == routing.RoleIdentity || role == routing.RoleGateway
}

// bffReadinessChecker 复用每个下游角色的长连接并并发探活，结果缓存 5s，
// 避免每次 /readyz 串行现建/销毁 8 个 ClientConn 造成探活风暴。
type bffReadinessChecker struct {
	conns     map[string]*grpc.ClientConn
	initErrs  map[string]string
	refreshMu sync.Mutex
	mu        sync.Mutex
	expires   time.Time
	failed    map[string]string
	ttl       time.Duration
}

func newBFFReadinessChecker(cfg config.Config) (*bffReadinessChecker, error) {
	clientTLS, err := grpcClientTLSConfig(&cfg)
	if err != nil {
		return nil, fmt.Errorf("bff readiness grpc client tls: %w", err)
	}
	targets := bffGRPCTargets()
	c := &bffReadinessChecker{
		conns:    make(map[string]*grpc.ClientConn, len(targets)),
		initErrs: map[string]string{},
		ttl:      5 * time.Second,
	}
	for role, addr := range targets {
		conn, err := grpcx.NewClient(grpcx.ClientConfig{
			ServiceName: role + "-service",
			Endpoints:   []string{addr},
			Insecure:    clientTLS == nil,
			TLS:         clientTLS,
			Timeout:     2 * time.Second,
			Retry:       grpcx.RetryConfig{MaxAttempts: 1},
		})
		if err != nil {
			c.initErrs[role] = err.Error()
			continue
		}
		c.conns[role] = conn
	}
	return c, nil
}

func (c *bffReadinessChecker) Close() {
	for _, conn := range c.conns {
		_ = conn.Close()
	}
}

func (c *bffReadinessChecker) Failed() map[string]string {
	c.mu.Lock()
	if time.Now().Before(c.expires) {
		out := cloneStringMap(c.failed)
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()

	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.mu.Lock()
	if time.Now().Before(c.expires) {
		out := cloneStringMap(c.failed)
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()

	failed := cloneStringMap(c.initErrs)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for role, conn := range c.conns {
		role, conn := role, conn
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := checkGRPCHealthConn(context.Background(), conn); err != nil {
				mu.Lock()
				failed[role] = err.Error()
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	c.mu.Lock()
	c.failed = failed
	c.expires = time.Now().Add(c.ttl)
	out := cloneStringMap(failed)
	c.mu.Unlock()
	return out
}

func cloneStringMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// serviceProxy 复用一套连接池化的 Transport，负责透传 request-id / traceparent 与标头。
type serviceProxy struct {
	targets   map[string]string
	proxies   map[string]*httputil.ReverseProxy
	transport *http.Transport
}

func newBFFTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: time.Second,
		// 只限制等待响应头的时间，兼容 SSE/长流式响应（头到达后由 FlushInterval=-1 持续 flush）。
		ResponseHeaderTimeout: 120 * time.Second,
	}
}

func newServiceProxy() (*serviceProxy, error) {
	targets := bffServiceURLs()
	transport := newBFFTransport()
	sp := &serviceProxy{targets: targets, proxies: make(map[string]*httputil.ReverseProxy, len(targets)), transport: transport}
	for role, raw := range targets {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("invalid upstream URL for role %s: %q (%v)", role, raw, err)
		}
		target := u
		roleCopy := role
		p := httputil.NewSingleHostReverseProxy(target)
		p.Transport = transport
		// SSE / 流式推理必须立即 flush，不能等缓冲区满。
		p.FlushInterval = -1
		p.ModifyResponse = func(resp *http.Response) error {
			if resp != nil && resp.Request != nil {
				if id := resp.Request.Header.Get("X-Request-ID"); id != "" {
					resp.Header.Set("X-Request-ID", id)
				}
				if tp := resp.Request.Header.Get("Traceparent"); tp != "" {
					resp.Header.Set("Traceparent", tp)
				}
			}
			return nil
		}
		p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("bff proxy error role=%s path=%s request_id=%s trace_id=%s err=%v",
				roleCopy, r.URL.Path, r.Header.Get("X-Request-ID"), traceparentID(r.Header.Get("Traceparent")), err)
			writeBFFJSON(w, http.StatusServiceUnavailable, map[string]any{
				"code": 503, "msg": "upstream service unavailable", "data": nil,
			})
		}
		sp.proxies[role] = p
	}
	return sp, nil
}

func (sp *serviceProxy) Close() {
	if sp != nil && sp.transport != nil {
		sp.transport.CloseIdleConnections()
	}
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
	if r.Header.Get("X-Request-ID") == "" {
		r.Header.Set("X-Request-ID", grpcx.NewRequestID())
	}
	r.Header.Set("Traceparent", grpcx.TraceparentForContext(r.Context(), r.Header.Get("Traceparent")))
	if r.Header.Get("X-Forwarded-Prefix") == "" {
		r.Header.Set("X-Forwarded-Prefix", "/api/v1")
	}
	p.ServeHTTP(w, r)
}

func traceparentID(tp string) string {
	parts := strings.Split(strings.TrimSpace(tp), "-")
	if len(parts) >= 2 {
		return parts[1]
	}
	return ""
}

func writeBFFJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
