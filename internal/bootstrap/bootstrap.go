// Package bootstrap 负责服务端启动装配（配置、数据库、Redis、K8s、鉴权、网关、路由、后台 worker 与优雅退出）。
// services/*/main.go 仅保留 CLI 参数解析与错误退出的最小入口。
package bootstrap

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/rest" // go-zero rest server

	_ "github.com/jackc/pgx/v5/stdlib" // pgx 通过 stdlib 注册 database/sql 驱动

	"base/internal/auth"
	"base/internal/cache"
	"base/internal/config"
	"base/internal/eventbus" // 事件发布器（对标 EventBridge）
	"base/internal/gateway"  // 阶段 C：推理网关
	"base/internal/gpuinventory"
	"base/internal/handler" // go-zero 约定：路由注册在 handler 包内
	"base/internal/k8s"
	"base/internal/limiter"
	"base/internal/metrics"
	"base/internal/migration"
	"base/internal/mlflow"
	"base/internal/objectstore"
	"base/internal/queue"
	"base/internal/ratelimit" // API 限流中间件（对标 AWS Batch TPS）
	"base/internal/redisx"
	"base/internal/routing" // 微服务角色与路径归属
	"base/internal/store"
	"base/internal/svc" // 依赖容器（go-zero 约定）
	"base/internal/tracing"
	"base/internal/webhook"
	"base/internal/worker" // 后台循环与 K8s 控制器
	"base/web"             // Web UI 静态资源（go:embed 内嵌）
)

// spaFS 包装内嵌 dist/：文件存在则返回原文件；路由请求（无扩展名，如
// /web/login、/web/tasks）回退 index.html 由前端路由接管；带扩展名的静态资源
// 缺失时返回真实 404（避免把 HTML 当 JS/CSS 返回给浏览器导致 MIME 解析错误）。
type spaFS struct{ inner fs.FS }

func (s spaFS) Open(name string) (fs.File, error) {
	if f, err := s.inner.Open(name); err == nil {
		return f, nil
	}
	if filepath.Ext(name) == "" {
		return s.inner.Open("index.html")
	}
	return nil, fs.ErrNotExist
}

// Run 兼容旧入口：默认以 all-in-one 模式运行全部路由与后台 worker。
func Run(migrateTo, bootstrapAdmin string) error {
	return RunRole(routing.RoleAll, migrateTo, bootstrapAdmin)
}

// RunRole 装配并运行指定角色（all/bff/identity/task/training/modelasset/inference/ide/governance/gateway/worker）。
// migrateTo 非空时仅执行内嵌迁移后返回；bootstrapAdmin 非空时执行迁移并一次性创建管理员账号后返回。
func RunRole(role, migrateTo, bootstrapAdmin string) error {
	if role == "" {
		role = routing.RoleAll
	}
	if !routing.IsValidRole(role) {
		return fmt.Errorf("unknown service role %q", role)
	}
	// ---- 配置 ----
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	// 关键开关生效值回显：让"env 绑定名不匹配"这类静默失效在启动日志即暴露，
	// 运维核对部署意图（simulate/cron/并发限流等）无需进容器翻 env。
	for _, line := range cfg.EffectiveLines() {
		log.Printf("effective config: %s", line)
	}

	// ---- gRPC mTLS 证书启动校验（启用时 fail-fast）----
	if err := validateGRPCTLSFiles(cfg); err != nil {
		return err
	}

	// ---- 分布式追踪（noop 零开销；OTLP 端点由 OTEL_EXPORTER_OTLP_ENDPOINT 注入）----
	tracing.Init(cfg.Tracing.Enabled, cfg.Tracing.Exporter, cfg.Tracing.SampleRatio)

	// ---- 信号监听 ----
	// signal.NotifyContext：收到 SIGINT/SIGTERM 时 ctx.Done() 关闭，
	// 所有后台循环（scheduler/controller/worker/metrics）据此优雅退出。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// ---- BFF / API Gateway 角色：无状态反向代理 + 内嵌前端，不访问数据库、不启动 worker ----
	// 仅当显式请求 -migrate / -bootstrap-admin 时才走下方数据库分支。
	if role == routing.RoleBFF && migrateTo == "" && bootstrapAdmin == "" {
		return runBFF(ctx, *cfg)
	}

	// ---- 按角色装配依赖模块 ----
	mods := roleModulesFor(role)
	if migrateTo != "" || bootstrapAdmin != "" {
		mods.Database = true // CLI 迁移/引导管理员需要数据库，即使当前角色是 bff
	}

	// ---- PG 连接池 ----
	var db *sql.DB
	if mods.Database {
		db, err = sql.Open("pgx", cfg.Database.DSN())
		if err != nil {
			return fmt.Errorf("open db: %w", err)
		}
		defer db.Close()
		maxOpenConns := cfg.Database.MaxOpenConns
		if maxOpenConns <= 0 {
			maxOpenConns = 20
		}
		db.SetMaxOpenConns(maxOpenConns)
		db.SetMaxIdleConns(5)
		db.SetConnMaxLifetime(30 * time.Minute)
		if err := db.Ping(); err != nil {
			return fmt.Errorf("ping db: %w（先执行 migrations/001_init.sql + 002_extensions.sql）", err)
		}
		log.Println("connected to postgres")
	}

	if mods.Database {
		// ---- CLI：-migrate 执行内嵌迁移后退出（Helm release hook Job 调用）----
		if migrateTo != "" {
			if err := migration.EnsureSchema(db, cfg.Database.Schema); err != nil {
				return fmt.Errorf("ensure database schema: %w", err)
			}
			if err := migration.Apply(db); err != nil {
				return fmt.Errorf("apply migrations: %w", err)
			}
			log.Println("migrations applied, exit")
			return nil
		}

		// ---- CLI：-bootstrap-admin 一次性创建管理员账号（替代公开默认种子账号，S-01）----
		if bootstrapAdmin != "" {
			if err := migration.EnsureSchema(db, cfg.Database.Schema); err != nil {
				return fmt.Errorf("ensure database schema: %w", err)
			}
			if err := migration.Apply(db); err != nil {
				return fmt.Errorf("apply migrations before bootstrap admin: %w", err)
			}
			generatedPassword := os.Getenv("BOOTSTRAP_ADMIN_PASSWORD")
			password, generated, err := BootstrapAdminUser(db, bootstrapAdmin, generatedPassword)
			if err != nil {
				return fmt.Errorf("bootstrap admin %q: %w", bootstrapAdmin, err)
			}
			if generated {
				// 一次性打印：不落日志文件、不写入数据库明文，提示运维立即保存后登录并修改。
				fmt.Printf("bootstrap admin %q created. Generated one-time password (shown once): %s\n", bootstrapAdmin, password)
			} else {
				log.Printf("bootstrap admin %q created using BOOTSTRAP_ADMIN_PASSWORD", bootstrapAdmin)
			}
			return nil
		}
	}

	// ---- K8s Client：仅需要集群的角色创建，连不上不阻塞启动 ----
	var k8sClient *k8s.Client
	if mods.K8s {
		k8sClient, err = k8s.New(cfg.K8s.Namespace)
		if err != nil {
			log.Printf("k8s client unavailable (run without cluster): %v", err)
		} else {
			log.Println("connected to kubernetes")
		}
	} else {
		log.Printf("role=%s: kubernetes client not required, skipped", role)
	}

	// ---- Redis：仅需要队列/限流/网关/认证限流的角色创建，连不上降级 ----
	var rdb *redis.Client
	if mods.Redis {
		rdb, err = redisx.New(cfg.Redis)
		if err != nil {
			log.Printf("redis unavailable (queue, semantic cache and redis rate-limit disabled; dispatch falls back to DB/direct scan): %v", err)
		}
		if rdb != nil {
			defer func() { _ = rdb.Close() }()
		}
	} else {
		log.Printf("role=%s: redis not required, skipped", role)
	}

	// ---- 阶段 3 组件（按需构造）----
	var taskQueue *queue.Queue
	if mods.Queue && rdb != nil {
		taskQueue = queue.New(rdb)
	}
	var limiterClient *limiter.Limiter
	var doneCache *cache.Cache
	if mods.WorkerRuntime {
		limiterClient = limiter.New(rdb) // 并发分组限流（Redis 信号量）
		doneCache = cache.New(rdb)       // 终态幂等缓存
	}
	apiLimiter := ratelimit.New(rdb) // API 限流（令牌桶，对标 AWS Batch TPS；nil 客户端 fail-open）
	var evPublisher *eventbus.Publisher
	if mods.Events {
		evPublisher = eventbus.New(rdb) // 事件发布器（对标 EventBridge）
	}
	if rdb != nil {
		handler.SetAuthRedisClient(rdb)
	}

	// 鉴权：config.Load 已强制校验 auth.secret 非空且非公开默认值，不再存在免鉴权 dev 模式。
	authSvc := auth.New(cfg.Auth.Secret, time.Duration(cfg.Auth.TTLHours)*time.Hour)

	// ---- 依赖容器（go-zero 约定：Config 首字段）----
	var st store.Store
	if db != nil {
		st = store.New(db)
		if evPublisher != nil {
			st.SetPublisher(evPublisher) // 注入事件发布器到 store（状态变更时发布事件）
		}
	}

	var userStore store.UserStore
	if mods.UserStore && db != nil {
		userStore = store.NewUserStore(db)
	}
	// ---- JWT token_version：改角色/改密后旧 token 立即失效（查询失败 fail-closed 返回 401）----
	if authSvc != nil && userStore != nil {
		authSvc.SetTokenVersionChecker(func(ctx context.Context, username string) (int, error) {
			return userStore.GetTokenVersion(ctx, username)
		})
		// ---- 动态 RBAC：按 JWT 中的角色实时解析角色权限码（角色权限调整后无需重新登录即生效）----
		authSvc.SetPermissionResolver(func(ctx context.Context, roles []string) ([]string, error) {
			return userStore.GetRolePermissions(ctx, roles)
		})
	}

	// ---- 阶段 B：MLflow 客户端（仅相关角色创建；Tracking URI 为空则 nil，API 降级 503）----
	var mlflowClient *mlflow.Client
	if mods.MLflow {
		mlflowClient = mlflow.New(cfg.MLflow.TrackingURI)
		if mlflowClient != nil {
			log.Printf("mlflow tracking: %s", mlflowClient.BaseURL())
		}
	}

	svcCtx := svc.NewServiceContext(*cfg, st, userStore, k8sClient, taskQueue, doneCache, evPublisher, mlflowClient)
	if rdb != nil {
		// GPU 节点快照跨服务共享：采集器只上报 task 服务，ide/training 的提交校验读取同一份 Redis 数据。
		svcCtx.GPUInventory = gpuinventory.NewRedisStore(rdb, gpuinventory.DefaultTTL)
	}
	if mods.AIProviders && db != nil {
		svcCtx.AIProviders = store.NewAIProviderStore(db)
		svcCtx.AIConversations = store.NewAIConversationStore(db)
	}

	// ---- 数据集内容对象存储（仅 modelasset/all 角色需要；未配置时上传/预览降级 503）----
	if mods.ObjectStore {
		if objStore := objectstore.New(cfg.Minio); objStore != nil {
			svcCtx.ObjectStore = objStore
			log.Println("object storage enabled (minio datasets bucket)")
		}
	}

	// ---- 阶段 C：推理网关（仅网关/推理/治理/IDE/all 角色创建）----
	var gw *gateway.Gateway
	if mods.Gateway {
		gw = gateway.New(cfg.Gateway, st)
		svcCtx.Gateway = gw
		// 项目预算软限告警：日志 + Prometheus 指标；配置了 Webhook 时同时异步回调（按项目/类型/周期去重）
		gw.SetQuotaSoftLimitHook(func(project, kind string, used, limit, ratio float64) {
			log.Printf("gateway: budget soft limit project=%s kind=%s used=%.2f limit=%.2f ratio=%.2f", project, kind, used, limit, ratio)
			metrics.IncInferenceBudgetSoftLimit(project, kind)
			if cfg.Gateway.BudgetAlertWebhookURL != "" {
				webhook.Send(cfg.Gateway.BudgetAlertWebhookURL, "budget:"+project, kind,
					fmt.Sprintf("project %s %s budget soft limit reached: %.2f/%.2f (%.1f%%)", project, kind, used, limit, ratio*100))
			}
		})
		// 语义缓存：Redis 可用时多实例共享（相同语义请求直接命中缓存，降本降延迟）
		gw.SetLifecycleContext(ctx)
		if rdb != nil {
			gw.SetSemanticCache(gateway.NewSemanticCache(rdb, 10*time.Minute))
			gw.SetQuotaRedis(rdb) // 配额 Redis 原子后端（多副本一致计数）
			log.Println("semantic cache enabled (redis backend)")
		}
	}

	// ---- 服务间 gRPC 客户端：worker 训练流水线注册模型版本走 modelasset-service ----
	var modelRegistrar worker.ModelRegistrar
	closeModelAssetConn := func() {}
	if mods.ModelRegistrar {
		modelRegistrar, closeModelAssetConn = newModelAssetRegistrar(role, cfg)
	}
	defer closeModelAssetConn()

	// ---- 后台循环与控制器依赖（仅 all/worker 构造）----
	var workerDeps worker.Deps
	if mods.WorkerRuntime {
		// 单进程 all 角色直接读本地 gateway；拆分部署的 worker 优先读取 Redis 多副本聚合快照并回退 gRPC。
		var trafficStats func(context.Context, string) (k8s.ModelTrafficStats, bool)
		switch {
		case role == routing.RoleAll && gw != nil:
			trafficStats = func(_ context.Context, modelName string) (k8s.ModelTrafficStats, bool) {
				snap, ok := gw.Traffic(modelName)
				if !ok {
					return k8s.ModelTrafficStats{}, false
				}
				return k8s.ModelTrafficStats{
					Inflight:      snap.Inflight,
					P95LatencyMs:  snap.P95LatencyMs,
					LastRequestAt: snap.LastRequestAt,
					Requests:      snap.Requests,
				}, true
			}
		case mods.GatewayStats:
			var closeGatewayStats func()
			trafficStats, closeGatewayStats = newGatewayStatsProvider(role, cfg, rdb)
			defer closeGatewayStats()
		default:
			trafficStats = func(context.Context, string) (k8s.ModelTrafficStats, bool) { return k8s.ModelTrafficStats{}, false }
		}
		workerDeps = worker.Deps{
			Config:         cfg,
			Store:          st,
			Queue:          taskQueue,
			Limiter:        limiterClient,
			DoneCache:      doneCache,
			K8s:            k8sClient,
			MLflow:         mlflowClient,
			ModelRegistrar: modelRegistrar,
			RedisAvailable: rdb != nil,
			TrafficStats:   trafficStats,
		}
	}

	// ---- worker 角色：只跑后台循环与 K8s 控制器，暴露健康检查端口，不注册业务 API ----
	if role == routing.RoleWorker {
		bg := worker.Start(ctx, workerDeps)
		serveErr := serveHealthOnly(ctx, cfg.Addr, role)
		if !bg.WaitTimeout(5 * time.Second) {
			log.Println("warning: some background workers did not exit within 5s")
		}
		return serveErr
	}

	// ---- go-zero REST Server ----
	// Web UI 仅由 all（单进程）角色内嵌；bff 角色在 runBFF 中单独挂载。
	serverOpts := make([]rest.RunOption, 0, 1)
	if role == routing.RoleAll {
		serverOpts = append(serverOpts, rest.WithFileServer("/web", http.FS(spaFS{web.DistFS()})))
	}
	server := rest.MustNewServer(cfg.RestConf, serverOpts...)
	defer server.Stop()

	// 注册当前角色负责的路由（ratelimit → auth → metrics 在 handler 内包裹）
	handler.RegisterRoutesForRole(server, svcCtx, authSvc, apiLimiter, role)

	if role == routing.RoleAll {
		// /web（无尾斜杠）重定向到 /web/，与 Vite base 保持一致
		server.AddRoute(rest.Route{
			Method: http.MethodGet,
			Path:   "/web",
			Handler: func(w http.ResponseWriter, r *http.Request) {
				http.RedirectHandler("/web/", http.StatusFound).ServeHTTP(w, r)
			},
		})
		// 根路径直接重定向到 Web 控制台（/web/）
		server.AddRoute(rest.Route{
			Method: http.MethodGet,
			Path:   "/",
			Handler: func(w http.ResponseWriter, r *http.Request) {
				http.RedirectHandler("/web/", http.StatusFound).ServeHTTP(w, r)
			},
		})
	}

	// ---- gRPC Server（领域服务 + gateway；all 角色注册全部服务）----
	if err := startGRPCServer(ctx, role, cfg, svcCtx, authSvc); err != nil {
		return err
	}

	// ---- 后台循环仅在 all 单进程模式启动；生产拆分为独立 worker 角色 ----
	var bg *worker.Group
	if role == routing.RoleAll {
		bg = worker.Start(ctx, workerDeps)
	}

	// ---- 启动监听（go-zero 内置信号监听：SIGTERM 时 Shutdown 等待在途请求排空，Start 返回即排空完成）----
	log.Printf("service role=%s listening on %s", role, cfg.Addr)
	go func() {
		<-ctx.Done()
		log.Printf("shutting down role=%s: waiting for go-zero graceful shutdown ...", role)
	}()
	server.Start()

	if bg != nil && !bg.WaitTimeout(5*time.Second) {
		log.Println("warning: some background workers did not exit within 5s")
	}
	log.Printf("bye role=%s", role)
	return nil
}

// serveHealthOnly 为 worker 等无 HTTP 业务路由的角色提供最小健康检查服务。
func serveHealthOnly(ctx context.Context, addr, role string) error {
	mux := http.NewServeMux()
	health := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"ok","role":%q}`, role)))
	}
	mux.HandleFunc("/healthz", health)
	mux.HandleFunc("/readyz", health)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Printf("service role=%s health-only listener on %s", role, addr)
	err := srv.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
