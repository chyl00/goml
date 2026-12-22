// Command server 是 Mini Compute Platform 的入口。
//
// 阶段演进路线（三阶段落地点）：
//
//	阶段 1：REST API + PG 状态机 —— 对外契约已通
//	阶段 2：client-go —— Submit 后向 K8s 下发 Job，Controller 回写同步回 PG
//	阶段 3：Redis —— 队列消费、并发限流、幂等缓存
//
// HTTP 框架：go-zero（types/svc/handler/logic/routes 五层分层）。
// 启动：go run ./cmd/server   （需先执行 migrations/001_init.sql + 002_extensions.sql）
package main

import (
	"context"
	"database/sql"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/zeromicro/go-zero/rest" // go-zero rest server

	_ "github.com/jackc/pgx/v5/stdlib" // pgx 通过 stdlib 注册 database/sql 驱动

	"base/internal/auth"
	"base/internal/cache"
	"base/internal/config"
	"base/internal/eventbus" // 事件发布器（对标 EventBridge）
	"base/internal/handler"  // go-zero 约定：路由注册在 handler 包内
	"base/internal/k8s"
	"base/internal/limiter"
	"base/internal/metrics"
	"base/internal/model"
	"base/internal/queue"
	"base/internal/ratelimit" // API 限流中间件（对标 AWS Batch TPS）
	"base/internal/redisx"
	"base/internal/scheduler"
	"base/internal/store"
	"base/internal/svc" // 依赖容器（go-zero 约定）
)

// concurrencyLimit 单个并发分组允许同时运行的任务数上限
const concurrencyLimit = 100

func main() {
	// ---- 配置 ----
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	// ---- 信号监听 ----
	// signal.NotifyContext：收到 SIGINT/SIGTERM 时 ctx.Done() 关闭，
	// 所有后台循环（scheduler/controller/worker/metrics）据此优雅退出。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// ---- PG 连接池 ----
	db, err := sql.Open("pgx", cfg.Database.DSN())
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.Ping(); err != nil {
		log.Fatalf("ping db: %v（先执行 migrations/001_init.sql + 002_extensions.sql）", err)
	}
	log.Println("connected to postgres")

	// ---- K8s Client：连不上不阻塞启动 ----
	k8sClient, err := k8s.New(cfg.K8s.Namespace)
	if err != nil {
		log.Printf("k8s client unavailable (run without cluster): %v", err)
	} else {
		log.Println("connected to kubernetes")
	}

	// ---- Redis：连不上降级 ----
	rdb, err := redisx.New(cfg.Redis)
	if err != nil {
		log.Printf("redis unavailable (queue disabled, submit degrades to direct k8s): %v", err)
	}

	// ---- 阶段 3 组件 ----
	taskQueue := queue.New(rdb)
	limiter := limiter.New(rdb)      // 并发分组限流（Redis 信号量）
	doneCache := cache.New(rdb)      // 终态幂等缓存
	apiLimiter := ratelimit.New(rdb) // API 限流（令牌桶，对标 AWS Batch TPS）
	evPublisher := eventbus.New(rdb) // 事件发布器（对标 EventBridge）

	// ---- 鉴权：secret 为空 = dev 模式免鉴权 ----
	authSvc := auth.New(cfg.Auth.Secret, time.Duration(cfg.Auth.TTLHours)*time.Hour)

	// ---- 依赖容器（go-zero 约定：Config 首字段）----
	st := store.New(db)
	st.SetPublisher(evPublisher) // 注入事件发布器到 store（状态变更时发布事件）

	// ---- 用户仓储（登录查凭据；dev 模式可为 nil）----
	userStore := store.NewUserStore(db)

	svcCtx := svc.NewServiceContext(*cfg, st, userStore, k8sClient, taskQueue, doneCache, evPublisher)

	// ---- go-zero REST Server（Config 内嵌 RestConf，直接用）----
	server := rest.MustNewServer(cfg.RestConf)
	defer server.Stop()

	// 注册路由（ratelimit → auth → metrics 中间件在 handler.RegisterRoutes 内部包裹）
	handler.RegisterRoutes(server, svcCtx, authSvc, apiLimiter)

	// ---- 调度器：ticker 驱动，轮询 Queued/Blocked + Simulator ----
	go scheduler.Run(ctx, cfg, st)

	// ---- CRD Controller：调和 Task CRD → 底层 Job → 回写 CRD status ----
	if k8sClient != nil {
		go k8s.RunController(ctx, k8sClient, cfg.K8s.Namespace)
	}

	// ---- 三个后台循环（与旧 main.go 完全一致，HTTP 框架切换不影响业务循环）----
	if k8sClient != nil && rdb != nil {
		go runDispatchWorker(ctx, taskQueue, st, limiter, k8sClient, cfg.K8s.Namespace)
	}
	if k8sClient != nil {
		go runReconcileLoop(ctx, k8sClient, st, limiter, doneCache, cfg.K8s.Namespace)
	}
	go runMetricsLoop(ctx, st, taskQueue, limiter)

	// ---- 启动监听（go-zero server.Start() 阻塞直到 Stop()）----
	log.Printf("listening on %s", cfg.Addr)
	server.Start()

	// ---- 收到信号时 server.Stop() 触发 Start() 返回，主 goroutine 继续向下 ----
	log.Println("shutting down ...")
	log.Println("bye")
}

// ---- 以下后台循环与旧 main.go 完全一致，不动 ----

func runMetricsLoop(ctx context.Context, st store.Store, q *queue.Queue, lim *limiter.Limiter) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("metrics loop stopped")
			return
		case <-ticker.C:
			if rows, err := st.CountByPhase(ctx); err == nil {
				metrics.SetTasksByPhase("Pending", rows["Pending"])
				metrics.SetTasksByPhase("Running", rows["Running"])
				metrics.SetTasksByPhase("Succeeded", rows["Succeeded"])
				metrics.SetTasksByPhase("Failed", rows["Failed"])
				metrics.SetTasksByPhase("Cancelled", rows["Cancelled"])
			}
			if q != nil {
				if n, err := q.Len(ctx); err == nil {
					metrics.SetQueueDepth(int(n))
				}
			}
		}
	}
}

func runDispatchWorker(ctx context.Context, q *queue.Queue, st store.Store,
	lim *limiter.Limiter, kc *k8s.Client, namespace string) {
	log.Println("dispatch worker started")
	for {
		select {
		case <-ctx.Done():
			log.Println("dispatch worker stopped")
			return
		default:
		}
		taskID, err := q.Pop(ctx, 5*time.Second)
		if err != nil {
			log.Printf("dispatch: pop: %v", err)
			continue
		}
		if taskID == "" {
			continue
		}
		dispatchOne(ctx, q, st, lim, kc, namespace, taskID)
	}
}

func dispatchOne(ctx context.Context, q *queue.Queue, st store.Store,
	lim *limiter.Limiter, kc *k8s.Client, namespace string, taskID string) {
	t, err := st.Get(ctx, taskID)
	if err != nil {
		log.Printf("dispatch %s: %v", taskID, err)
		return
	}
	if t.Phase != model.PhasePending || t.JobName != "" {
		return
	}
	if ok, err := lim.Acquire(ctx, t.ConcurrencyGroup, concurrencyLimit); err != nil {
		log.Printf("dispatch %s: limiter: %v", taskID, err)
	} else if !ok {
		_ = q.Push(ctx, taskID)
		return
	}
	if t.ConcurrencyGroup != "" {
		if n, err := lim.Running(ctx, t.ConcurrencyGroup); err == nil {
			metrics.SetConcurrencyInUse(t.ConcurrencyGroup, n)
		}
	}

	// 下发 Task CRD（Controller 感知后创建底层 Job）
	spec := &k8s.TaskSpec{
		Image:            t.Image,
		Command:          t.Command,
		TimeoutSeconds:   t.TimeoutSeconds,
		BackoffLimit:     t.BackoffLimit,
		ConcurrencyGroup: t.ConcurrencyGroup,
		Priority:         t.Priority,
		DependsOn:        t.DependsOn,
		Spot:             t.Spot,
		WebhookURL:       t.CallbackURL,
		Labels:           t.Labels,
		GangSize:         t.GangSize,
		Resources:        t.Resources,
		QueueID:          t.QueueID,
	}
	crdName, err := kc.SubmitCRD(ctx, namespace, taskID, spec)
	if err != nil {
		_ = lim.Release(ctx, t.ConcurrencyGroup)
		log.Printf("dispatch %s: submit crd: %v", taskID, err)
		return
	}
	if err := st.SetJobName(ctx, taskID, crdName); err != nil {
		log.Printf("dispatch %s: set crd name: %v", taskID, err)
	}
}

func runReconcileLoop(ctx context.Context, kc *k8s.Client, st store.Store,
	lim *limiter.Limiter, done *cache.Cache, namespace string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("reconcile loop stopped")
			return
		case <-ticker.C:
			jobs, err := kc.ListJobs(ctx, namespace)
			if err != nil {
				log.Printf("reconcile: list jobs: %v", err)
				continue
			}
			for _, j := range jobs {
				reconcileOne(ctx, st, lim, done, j)
			}
		}
	}
}

func reconcileOne(ctx context.Context, st store.Store, lim *limiter.Limiter,
	done *cache.Cache, j k8s.JobStatus) {
	t, err := st.Get(ctx, j.TaskID)
	if err != nil {
		metrics.IncReconcileError()
		log.Printf("reconcile %s: %v", j.JobName, err)
		return
	}
	to, msg := mapJobPhase(j)
	if to == "" || to == t.Phase {
		return
	}
	if !model.IsValidTransition(t.Phase, to) {
		log.Printf("reconcile %s: illegal transition %s → %s, skip", j.JobName, t.Phase, to)
		return
	}
	if err := st.Transition(ctx, j.TaskID, t.Phase, to, msg); err != nil {
		metrics.IncReconcileError()
		log.Printf("reconcile %s: transition: %v", j.JobName, err)
		return
	}
	metrics.IncReconcile()

	if t.ConcurrencyGroup != "" {
		if err := lim.Release(ctx, t.ConcurrencyGroup); err != nil {
			log.Printf("reconcile %s: release limiter: %v", j.JobName, err)
		}
	}
	_ = done.MarkDone(ctx, j.TaskID)
	log.Printf("reconcile %s: %s → %s", j.JobName, t.Phase, to)
}

func mapJobPhase(j k8s.JobStatus) (model.Phase, string) {
	switch {
	case j.Succeeded > 0:
		return model.PhaseSucceeded, "job succeeded"
	case j.Failed > 0:
		return model.PhaseFailed, "job failed (backoff exhausted)"
	case j.Active > 0:
		return model.PhaseRunning, "job active"
	}
	return "", ""
}
