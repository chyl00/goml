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
	"flag"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zeromicro/go-zero/rest" // go-zero rest server

	_ "github.com/jackc/pgx/v5/stdlib" // pgx 通过 stdlib 注册 database/sql 驱动

	"base/internal/auth"
	"base/internal/cache"
	"base/internal/config"
	"base/internal/eventbus" // 事件发布器（对标 EventBridge）
	"base/internal/gateway"  // 阶段 C：推理网关
	"base/internal/handler"  // go-zero 约定：路由注册在 handler 包内
	"base/internal/k8s"
	"base/internal/limiter"
	"base/internal/metrics"
	"base/internal/migration"
	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/queue"
	"base/internal/ratelimit" // API 限流中间件（对标 AWS Batch TPS）
	"base/internal/redisx"
	"base/internal/scheduler"
	"base/internal/store"
	"base/internal/svc" // 依赖容器（go-zero 约定）
	"base/internal/tracing"
	"base/internal/util" // 退避时长统一计算
	"base/web"           // Web UI 静态资源（go:embed 内嵌）
)

// concurrencyLimit 单个并发分组允许同时运行的任务数上限
const concurrencyLimit = 100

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

func main() {
	// ---- CLI 参数：-migrate 执行迁移后退出（Helm release hook Job 调用）----
	migrateTo := flag.String("migrate", "", "apply embedded migrations then exit (empty = run server)")
	flag.Parse()

	// ---- 配置 ----
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	// 关键开关生效值回显：让"env 绑定名不匹配"这类静默失效在启动日志即暴露，
	// 运维核对部署意图（simulate/cron/并发限流等）无需进容器翻 env。
	for _, line := range cfg.EffectiveLines() {
		log.Printf("effective config: %s", line)
	}

	// ---- 分布式追踪（noop 零开销；OTLP 端点由 OTEL_EXPORTER_OTLP_ENDPOINT 注入）----
	tracing.Init(cfg.Tracing.Enabled, cfg.Tracing.Exporter, cfg.Tracing.SampleRatio)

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

	// ---- CLI：-migrate 执行内嵌迁移后退出（Helm release hook Job 调用）----
	if *migrateTo != "" || *migrateTo == "true" {
		if err := migration.Apply(db); err != nil {
			log.Fatalf("apply migrations: %v", err)
		}
		log.Println("migrations applied, exit")
		return
	}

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
	if cfg.Auth.Secret == "" {
		log.Println("========================================")
		log.Println("  WARNING: auth.secret is EMPTY")
		log.Println("  Running in DEV MODE — ALL endpoints")
		log.Println("  are accessible without authentication!")
		log.Println("  Set AUTH_SECRET before production deployment.")
		log.Println("========================================")
	}
	authSvc := auth.New(cfg.Auth.Secret, time.Duration(cfg.Auth.TTLHours)*time.Hour)

	// ---- 依赖容器（go-zero 约定：Config 首字段）----
	st := store.New(db)
	st.SetPublisher(evPublisher) // 注入事件发布器到 store（状态变更时发布事件）

	// ---- 用户仓储（登录查凭据；dev 模式可为 nil）----
	userStore := store.NewUserStore(db)

	// ---- 阶段 B：MLflow 客户端（Tracking URI 为空则 nil，实验/模型 API 返回 503 降级）----
	mlflowClient := mlflow.New(cfg.MLflow.TrackingURI)
	if mlflowClient != nil {
		log.Printf("mlflow tracking: %s", mlflowClient.BaseURL())
	}

	svcCtx := svc.NewServiceContext(*cfg, st, userStore, k8sClient, taskQueue, doneCache, evPublisher, mlflowClient)

	// ---- 阶段 C：推理网关（OpenAI 兼容入口：鉴权/路由/并发限制/流式转发/TTFT 采集）----
	gw := gateway.New(cfg.Gateway, st)
	svcCtx.Gateway = gw

	// 语义缓存：Redis 可用时多实例共享（相同语义请求直接命中缓存，降本降延迟）
	if rdb != nil {
		gw.SetSemanticCache(gateway.NewSemanticCache(rdb, 10*time.Minute))
		log.Println("semantic cache enabled (redis backend)")
	}

	// ---- go-zero REST Server（Config 内嵌 RestConf，直接用）----
	// Web UI：Vite 构建产物（dist/）通过 go:embed 内嵌，WithFileServer 以 /web 前缀挂载
	// http.FileServer 自动处理 index.html、Content-Type 与资源路径
	// SPA fallback：前端 history 模式路由（/web/login、/web/tasks 等）无对应文件，
	// 回退到 index.html 由前端路由接管，否则直接访问深链路由会 404。
	server := rest.MustNewServer(cfg.RestConf, rest.WithFileServer("/web", http.FS(spaFS{web.DistFS()})))
	defer server.Stop()

	// 注册路由（ratelimit → auth → metrics 中间件在 handler.RegisterRoutes 内部包裹）
	handler.RegisterRoutes(server, svcCtx, authSvc, apiLimiter)

	// /web（无尾斜杠）重定向到 /web/，与 Vite base 保持一致
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/web",
		Handler: func(w http.ResponseWriter, r *http.Request) {
			http.RedirectHandler("/web/", http.StatusFound).ServeHTTP(w, r)
		},
	})

	// 根路径直接重定向到 Web 控制台（/web/），避免访问 http://host:port 看到 404
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/",
		Handler: func(w http.ResponseWriter, r *http.Request) {
			http.RedirectHandler("/web/", http.StatusFound).ServeHTTP(w, r)
		},
	})

	// ---- 调度器：ticker 驱动，轮询 Queued/Blocked + Simulator ----
	go scheduler.Run(ctx, cfg, st)

	// ---- CRD Controller：调和 Task CRD → 底层 Job → 回写 CRD status ----
	if k8sClient != nil {
		go k8s.RunController(ctx, k8sClient, cfg.K8s.Namespace)
		// ---- 阶段 B：Training Controller（单卡/DDP Gang worker Jobs）+ 训练调度/对账循环 ----
		trainNS := trainingNamespace(cfg)
		go k8s.RunTrainingController(ctx, k8sClient, trainNS)
		go runTrainingDispatchLoop(ctx, st, k8sClient, cfg, trainNS)
		go runTrainingReconcileLoop(ctx, st, k8sClient, mlflowClient, trainNS)
		// 阶段 B4：训练流水线编排循环（数据准备 → 训练 → 评估 → 注册）
		go runPipelineLoop(ctx, st, cfg, mlflowClient, taskQueue)
		// ---- 阶段 C：Inference Controller + 自定义弹性伸缩 + 推理服务调度/对账循环 ----
		statsAdapter := func(modelName string) (k8s.ModelTrafficStats, bool) {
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
		go k8s.RunInferenceController(ctx, k8sClient, cfg.K8s.Namespace, statsAdapter)
		go runInferenceDispatchLoop(ctx, st, k8sClient, cfg)
		go runInferenceReconcileLoop(ctx, st, k8sClient, cfg)
	} else {
		// 无集群模式（如纯 docker compose 部署）：外部推理服务（backend=external）由进程内健康探测对账
		go runInferenceExternalLoop(ctx, st)
	}

	// ---- 三个后台循环（与旧 main.go 完全一致，HTTP 框架切换不影响业务循环）----
	if k8sClient != nil && rdb != nil {
		go runDispatchWorker(ctx, taskQueue, st, limiter, k8sClient, cfg.K8s.Namespace)
	}
	if k8sClient != nil {
		go runReconcileLoop(ctx, k8sClient, st, limiter, doneCache, cfg.K8s.Namespace)
	}
	go runMetricsLoop(ctx, st, taskQueue, limiter)
	go runDriftSensor(ctx, st)

	// ---- 启动监听（go-zero server.Start() 阻塞直到 Stop()）----
	log.Printf("listening on %s", cfg.Addr)
	// 优雅关闭：信号 ctx 取消时调用 server.Stop() 解除 Start() 阻塞，
	// 否则 NotifyContext 吞掉 SIGTERM 默认终止行为，进程既不退出也不打日志，
	// K8s 滚动发布期间旧进程不摘流量。
	go func() {
		<-ctx.Done()
		log.Println("shutting down: draining in-flight requests (10s timeout) ...")
		server.Stop()
	}()
	server.Start()

	// Stop() 已解除阻塞：给在途流式请求最多 10s 完成，避免长流被截断
	time.Sleep(10 * time.Second)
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
			// 阶段 B：训练任务按 phase 计数
			if rows, err := st.CountTrainingJobsByPhase(ctx); err == nil {
				for _, phase := range []string{"Pending", "Running", "Succeeded", "Failed", "Cancelled", "TimedOut"} {
					metrics.SetTrainingJobsByPhase(phase, rows[phase])
				}
			}
		}
	}
}

// runDriftSensor 数据漂移监控：每 5 分钟采样线上 prompt_length 分布，
// 与训练基线对比，超阈值告警（输入分布漂移 → 可能需要重训）
func runDriftSensor(ctx context.Context, st store.Store) {
	log.Println("drift sensor started")
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	// 训练基线（从 config 读取或首次采样建立）
	baselines := map[string]store.PromptLengthDistribution{}
	for {
		select {
		case <-ctx.Done():
			log.Println("drift sensor stopped")
			return
		case <-ticker.C:
			dists, err := st.PromptLengthDistribution(ctx, 60) // 最近 60 分钟
			if err != nil {
				log.Printf("drift sensor: %v", err)
				continue
			}
			for _, d := range dists {
				base, ok := baselines[d.Model]
				if !ok {
					// 首次采样：建立基线
					if d.SampleCount >= 100 {
						baselines[d.Model] = d
						log.Printf("drift sensor: baseline established for %s: avg=%.0f p50=%.0f p95=%.0f",
							d.Model, d.AvgLength, d.P50, d.P95)
					}
					continue
				}
				// 漂移检测：avg_length 偏离基线 > 30% 或 p95 偏离 > 50%
				deviation := math.Abs(d.AvgLength-base.AvgLength) / math.Max(base.AvgLength, 1)
				p95Deviation := math.Abs(d.P95-base.P95) / math.Max(base.P95, 1)
				if deviation > 0.30 || p95Deviation > 0.50 {
					log.Printf("WARNING: drift detected for model %s: avg %.0f→%.0f (%.0f%%), p95 %.0f→%.0f (%.0f%%) — consider retraining",
						d.Model, base.AvgLength, d.AvgLength, deviation*100,
						base.P95, d.P95, p95Deviation*100)
				}
				// 更新基线（滑动窗口，避免基线固化）
				if d.SampleCount >= 100 {
					baselines[d.Model] = d
				}
				metrics.ObserveDriftPromptLength(d.Model, d.AvgLength, base.AvgLength)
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
			// 队列空闲时兜底处理 K8s 托管失败任务的退避重试
			retryFailedTasks(ctx, q, st, kc, namespace)
			continue
		}
		dispatchOne(ctx, q, st, lim, kc, namespace, taskID)
	}
}

// retryFailedTasks K8s 托管 Failed 任务的重试退避：删除旧 CRD/Job → 重置 Pending → 重新入队。
// 条件：attempt <= backoffLimit 且退避时间 2^attempt 秒已到。
func retryFailedTasks(ctx context.Context, q *queue.Queue, st store.Store, kc *k8s.Client, namespace string) {
	tasks, err := st.ListFailed(ctx, 100)
	if err != nil {
		log.Printf("retry: list failed: %v", err)
		return
	}
	for _, t := range tasks {
		if int(t.Attempt) > int(t.BackoffLimit) {
			continue // 达到重试上限
		}
		backoff := util.Backoff(int(t.Attempt))
		if time.Since(t.UpdatedAt) < backoff {
			continue
		}
		// K8s 托管任务：先删除旧 CRD/Job 再重置；simulator 任务直接重置
		if t.JobName != "" {
			if err := kc.DeleteTask(ctx, namespace, t.ID); err != nil {
				log.Printf("retry %s: delete k8s resource: %v", t.ID, err)
				continue
			}
		}
		if err := st.RetryFailed(ctx, t.ID); err != nil {
			log.Printf("retry %s: reset failed: %v", t.ID, err)
			continue
		}
		if err := q.Push(ctx, t.ID); err != nil {
			log.Printf("retry %s: requeue: %v", t.ID, err)
		}
		log.Printf("retry %s: attempt=%d/%d, requeued", t.ID, t.Attempt, t.BackoffLimit)
	}
}

// ---- 阶段 B：训练任务后台循环 ----

// trainingNamespace 训练 CRD 目标命名空间：training.namespace 优先，空则复用 k8s.namespace
func trainingNamespace(cfg *config.Config) string {
	if cfg.Training.Namespace != "" {
		return cfg.Training.Namespace
	}
	if cfg.K8s.Namespace != "" {
		return cfg.K8s.Namespace
	}
	return "default"
}

// trainingPodEnv 构造注入训练 Pod 的平台环境变量（MLflow / MinIO / 续训 / 模型注册）
func trainingPodEnv(cfg *config.Config, t *model.TrainingJob) map[string]string {
	return map[string]string{
		"MLFLOW_TRACKING_URI":    cfg.MLflow.PodTrackingURI,
		"MLFLOW_EXPERIMENT_NAME": t.ExperimentName,
		"MLFLOW_EXPERIMENT_ID":   t.MLflowExperimentID,
		"MLFLOW_RUN_ID":          t.MLflowRunID,
		"MINIO_ENDPOINT":         cfg.Minio.PodEndpoint,
		"MINIO_ACCESS_KEY":       cfg.Minio.AccessKey,
		"MINIO_SECRET_KEY":       cfg.Minio.SecretKey,
		"RESUME":                 strconv.FormatBool(t.Resume),
		"CHECKPOINT_S3_URI":      t.CheckpointS3URI,
		"CHECKPOINT_INTERVAL":    strconv.Itoa(cfg.Training.CheckpointInterval), // Spot 续训：每隔 N 步写 checkpoint
		"SPOT":                   strconv.FormatBool(t.Spot),                    // Spot 模式：训练脚本感知中断信号
		"MODEL_NAME":             t.ModelName,
		"REGISTER_MODEL":         strconv.FormatBool(t.ModelName != ""),
	}
}

// runTrainingDispatchLoop 扫描 Pending 训练任务 → 下发 TrainingJob CRD（2s 轮询）
func runTrainingDispatchLoop(ctx context.Context, st store.Store, kc *k8s.Client, cfg *config.Config, namespace string) {
	log.Println("training dispatch loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("training dispatch loop stopped")
			return
		case <-ticker.C:
			jobs, err := st.ListPendingTrainingJobs(ctx, 20)
			if err != nil {
				log.Printf("training dispatch: list pending: %v", err)
				continue
			}
			for _, t := range jobs {
				spec := &k8s.TrainingJobSpec{
					Image:              t.Image,
					Command:            t.Command,
					Config:             t.Config,
					Workers:            t.Workers,
					GPUPerWorker:       t.GPUPerWorker,
					Resources:          t.Resources,
					TimeoutSeconds:     t.TimeoutSeconds,
					BackoffLimit:       t.BackoffLimit,
					Resume:             t.Resume,
					Spot:               t.Spot,
					CheckpointS3URI:    t.CheckpointS3URI,
					ExperimentName:     t.ExperimentName,
					MLflowRunID:        t.MLflowRunID,
					MLflowExperimentID: t.MLflowExperimentID,
					ModelName:          t.ModelName,
					Env:                trainingPodEnv(cfg, t),
				}
				crdName, err := kc.SubmitTrainingJobCRD(ctx, namespace, t.ID, spec)
				if err != nil {
					log.Printf("training dispatch %s: submit crd: %v", t.ID, err)
					continue
				}
				if err := st.SetTrainingJobCRD(ctx, t.ID, crdName); err != nil {
					log.Printf("training dispatch %s: set crd name: %v", t.ID, err)
				}
			}
		}
	}
}

// runTrainingReconcileLoop 对账循环：TrainingJob CRD status → PG 状态机，
// 成功时从 MLflow 回填 checkpoint / 模型版本，失败时按 2^attempt 退避自动重试。
func runTrainingReconcileLoop(ctx context.Context, st store.Store, kc *k8s.Client, ml *mlflow.Client, namespace string) {
	log.Println("training reconcile loop started")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("training reconcile loop stopped")
			return
		case <-ticker.C:
			crds, err := kc.ListTrainingJobCRDs(ctx, namespace)
			if err != nil {
				log.Printf("training reconcile: list crds: %v", err)
				continue
			}
			for i := range crds {
				tj := &crds[i]
				id := k8s.TrainingIDOf(tj)
				if id == "" {
					continue
				}
				t, err := st.GetTrainingJob(ctx, id)
				if err != nil {
					continue
				}
				// PG 已终态：Failed 且仍有重试预算时按退避自动重试（清理旧资源 → 重置 Pending）
				if t.Phase.IsTerminal() {
					if t.Phase == model.PhaseFailed && t.Attempt <= t.BackoffLimit {
						backoff := util.Backoff(int(t.Attempt))
						if time.Since(t.UpdatedAt) >= backoff {
							if err := kc.DeleteTrainingJobResources(ctx, namespace, id); err != nil {
								log.Printf("training auto-retry %s: cleanup: %v", id, err)
								continue
							}
							if err := st.ResetTrainingJobForAutoRetry(ctx, id); err != nil {
								log.Printf("training auto-retry %s: reset: %v", id, err)
							} else {
								log.Printf("training auto-retry %s: attempt=%d/%d, requeued", id, t.Attempt, t.BackoffLimit)
							}
						}
					}
					continue
				}
				crdPhase := model.Phase(tj.Status.Phase)
				switch crdPhase {
				case model.PhaseRunning:
					if _, err := st.UpdateTrainingJobStatus(ctx, id, model.PhaseRunning, tj.Status.Message); err != nil {
						log.Printf("training reconcile %s: update running: %v", id, err)
					}
				case model.PhaseSucceeded:
					changed, err := st.UpdateTrainingJobStatus(ctx, id, model.PhaseSucceeded, tj.Status.Message)
					if err != nil {
						log.Printf("training reconcile %s: update succeeded: %v", id, err)
						continue
					}
					if changed {
						fillTrainingArtifacts(ctx, st, ml, t)
					}
				case model.PhaseFailed, model.PhaseTimedOut:
					if _, err := st.UpdateTrainingJobStatus(ctx, id, crdPhase, tj.Status.Message); err != nil {
						log.Printf("training reconcile %s: update %s: %v", id, crdPhase, err)
					}
				}
			}
		}
	}
}

// fillTrainingArtifacts 训练成功后从 MLflow 回填 checkpoint URI 与注册模型版本
func fillTrainingArtifacts(ctx context.Context, st store.Store, ml *mlflow.Client, t *model.TrainingJob) {
	if ml == nil || t.MLflowRunID == "" {
		return
	}
	checkpointURI := ""
	if run, err := ml.GetRun(ctx, t.MLflowRunID); err == nil {
		checkpointURI = run.Params["checkpoint_uri"]
	} else {
		log.Printf("training artifacts %s: get mlflow run: %v", t.ID, err)
	}
	modelName, modelVersion := t.ModelName, ""
	versions, err := ml.SearchModelVersions(ctx, fmt.Sprintf("run_id='%s'", t.MLflowRunID), 10)
	if err == nil && len(versions) > 0 {
		modelName = versions[0].Name
		modelVersion = versions[0].Version
	} else if err != nil {
		log.Printf("training artifacts %s: search model versions: %v", t.ID, err)
	}
	if checkpointURI != "" || modelVersion != "" {
		if err := st.UpdateTrainingJobArtifacts(ctx, t.ID, checkpointURI, modelName, modelVersion); err != nil {
			log.Printf("training artifacts %s: update pg: %v", t.ID, err)
		}
	}
}

// ---- 阶段 B4：训练流水线编排循环 ----

// runPipelineLoop 每 2s 驱动非终态流水线推进四个步骤（data_prepare → train → evaluate → register）。
// 组件级重试由 Task/TrainingJob 自身 backoff 负责；流水线级失败后可通过 retry API 整体重跑。
func runPipelineLoop(ctx context.Context, st store.Store, cfg *config.Config, ml *mlflow.Client, q *queue.Queue) {
	log.Println("pipeline loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("pipeline loop stopped")
			return
		case <-ticker.C:
			pipelines, err := st.ListActivePipelines(ctx, 20)
			if err != nil {
				log.Printf("pipeline loop: list active: %v", err)
				continue
			}
			for _, p := range pipelines {
				drivePipeline(ctx, st, cfg, ml, q, p)
			}
		}
	}
}

func drivePipeline(ctx context.Context, st store.Store, cfg *config.Config, ml *mlflow.Client, q *queue.Queue, p *model.Pipeline) {
	switch p.Phase {
	case model.PhasePending:
		p.Phase = model.PhaseRunning
		p.CurrentStep = model.PipelineStepDataPrepare
		p.Message = ""
		if err := st.UpdatePipeline(ctx, p); err != nil {
			log.Printf("pipeline %s: start: %v", p.ID, err)
		}
		return
	case model.PhaseRunning:
	default:
		return
	}

	switch p.CurrentStep {
	case model.PipelineStepDataPrepare:
		if p.DataTaskID == "" {
			taskID := fmt.Sprintf("%s-prep-%d", p.ID, p.Attempt)
			task := &model.Task{
				ID:    taskID,
				Image: p.Image,
				// prepare_dataset.py 通过训练镜像入口分发（train.py 识别首参）
				Command:        []string{"prepare_dataset.py", "--endpoint", cfg.Minio.PodEndpoint, "--require-upload"},
				TimeoutSeconds: 600,
				BackoffLimit:   1,
				Submitter:      p.Submitter,
				Labels:         map[string]string{"pipeline": p.ID, "step": "data_prepare"},
				Phase:          model.PhasePending,
			}
			if err := st.Submit(ctx, task); err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "submit data prepare task: "+err.Error())
				return
			}
			if q != nil {
				if err := q.Push(ctx, taskID); err != nil {
					log.Printf("pipeline %s: enqueue data task %s: %v", p.ID, taskID, err)
				}
			}
			p.DataTaskID = taskID
			if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Running", "submitted data prepare task "+taskID); err != nil {
				log.Printf("pipeline %s: save data task id: %v", p.ID, err)
			}
			return
		}
		t, err := st.Get(ctx, p.DataTaskID)
		if err != nil {
			log.Printf("pipeline %s: get data task %s: %v", p.ID, p.DataTaskID, err)
			return
		}
		switch t.Phase {
		case model.PhaseSucceeded:
			step := p.CurrentStep
			p.CurrentStep = model.PipelineStepTrain
			if err := st.AdvancePipelineStep(ctx, p, step, "Succeeded", "dataset prepared by task "+p.DataTaskID); err != nil {
				log.Printf("pipeline %s: advance to train: %v", p.ID, err)
			}
		case model.PhaseFailed, model.PhaseTimedOut, model.PhaseCancelled:
			failPipeline(ctx, st, p, p.CurrentStep,
				fmt.Sprintf("data prepare task %s %s: %s", p.DataTaskID, t.Phase, t.Message))
		}

	case model.PipelineStepTrain:
		if p.TrainJobID == "" {
			if ml == nil {
				failPipeline(ctx, st, p, p.CurrentStep, "mlflow unavailable")
				return
			}
			exp, err := ml.GetOrCreateExperiment(ctx, p.ExperimentName)
			if err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "mlflow experiment: "+err.Error())
				return
			}
			runName := p.Name
			if runName == "" {
				runName = p.ID
			}
			runID, err := ml.CreateRun(ctx, exp.ExperimentID, runName+"-train", map[string]string{
				"pipeline_id": p.ID,
				"submitter":   p.Submitter,
				"workers":     strconv.Itoa(p.Workers),
			})
			if err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "mlflow create run: "+err.Error())
				return
			}
			trainID := fmt.Sprintf("%s-train-%d", p.ID, p.Attempt)
			tj := &model.TrainingJob{
				ID: trainID, Name: runName + "-train", Image: p.Image, Config: p.Config,
				Workers: p.Workers, TimeoutSeconds: p.TimeoutSeconds, BackoffLimit: p.BackoffLimit,
				ExperimentName: p.ExperimentName, MLflowExperimentID: exp.ExperimentID,
				MLflowRunID: runID, Phase: model.PhasePending, Submitter: p.Submitter,
			}
			if err := st.CreateTrainingJob(ctx, tj); err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "create training job: "+err.Error())
				return
			}
			p.TrainJobID = trainID
			p.MLflowRunID = runID
			if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Running",
				fmt.Sprintf("submitted training job %s (run %s)", trainID, runID)); err != nil {
				log.Printf("pipeline %s: save train job id: %v", p.ID, err)
			}
			return
		}
		tj, err := st.GetTrainingJob(ctx, p.TrainJobID)
		if err != nil {
			log.Printf("pipeline %s: get train job %s: %v", p.ID, p.TrainJobID, err)
			return
		}
		switch tj.Phase {
		case model.PhaseSucceeded:
			step := p.CurrentStep
			p.CurrentStep = model.PipelineStepEvaluate
			if err := st.AdvancePipelineStep(ctx, p, step, "Succeeded",
				"training succeeded, model artifact logged to run "+p.MLflowRunID); err != nil {
				log.Printf("pipeline %s: advance to evaluate: %v", p.ID, err)
			}
		case model.PhaseFailed, model.PhaseTimedOut, model.PhaseCancelled:
			failPipeline(ctx, st, p, p.CurrentStep,
				fmt.Sprintf("training job %s %s: %s", p.TrainJobID, tj.Phase, tj.Message))
		}

	case model.PipelineStepEvaluate:
		if ml == nil {
			failPipeline(ctx, st, p, p.CurrentStep, "mlflow unavailable")
			return
		}
		run, err := ml.GetRun(ctx, p.MLflowRunID)
		if err != nil {
			failPipeline(ctx, st, p, p.CurrentStep, "get mlflow run: "+err.Error())
			return
		}
		score := run.Metrics["val_accuracy"]
		p.EvalScore = score
		if score < p.MinAccuracy {
			failPipeline(ctx, st, p, p.CurrentStep,
				fmt.Sprintf("eval gate failed: val_accuracy=%.4f < threshold=%.2f", score, p.MinAccuracy))
			return
		}
		step := p.CurrentStep
		p.CurrentStep = model.PipelineStepRegister
		if err := st.AdvancePipelineStep(ctx, p, step, "Succeeded",
			fmt.Sprintf("eval gate passed: val_accuracy=%.4f >= %.2f", score, p.MinAccuracy)); err != nil {
			log.Printf("pipeline %s: advance to register: %v", p.ID, err)
		}

	case model.PipelineStepRegister:
		if ml == nil {
			failPipeline(ctx, st, p, p.CurrentStep, "mlflow unavailable")
			return
		}
		// 幂等检查：若该 Run 已注册过模型版本（并发对账重跑），直接复用
		if existing, searchErr := ml.SearchModelVersions(ctx,
			fmt.Sprintf("run_id='%s'", p.MLflowRunID), 10); searchErr == nil {
			for _, v := range existing {
				if v.Name == p.ModelName {
					p.ModelVersion = v.Version
					p.Phase = model.PhaseSucceeded
					p.Message = fmt.Sprintf("model %s version %s already registered (reused, val_accuracy=%.4f)",
						p.ModelName, v.Version, p.EvalScore)
					if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Succeeded", p.Message); err != nil {
						log.Printf("pipeline %s: finish (reuse): %v", p.ID, err)
					}
					log.Printf("pipeline %s succeeded (reused existing version): %s", p.ID, p.Message)
					return
				}
			}
		}
		mv, err := ml.CreateModelVersion(ctx, p.ModelName, p.MLflowRunID, "",
			fmt.Sprintf("pipeline %s eval val_accuracy=%.4f", p.ID, p.EvalScore))
		if err != nil {
			failPipeline(ctx, st, p, p.CurrentStep, "register model: "+err.Error())
			return
		}
		// 固化训练镜像到 MLflow Run 标签（部署时校验一致性）
		if p.Image != "" {
			if err := ml.SetRunTag(ctx, p.MLflowRunID, "training_image", p.Image); err != nil {
				log.Printf("pipeline %s: set training_image tag: %v", p.ID, err)
			}
		}
		p.ModelVersion = mv.Version
		p.Phase = model.PhaseSucceeded
		p.Message = fmt.Sprintf("model %s version %s registered (val_accuracy=%.4f)",
			p.ModelName, mv.Version, p.EvalScore)
		if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Succeeded", p.Message); err != nil {
			log.Printf("pipeline %s: finish: %v", p.ID, err)
		}
		log.Printf("pipeline %s succeeded: %s", p.ID, p.Message)
	}
}

func failPipeline(ctx context.Context, st store.Store, p *model.Pipeline, step, msg string) {
	p.Phase = model.PhaseFailed
	p.Message = msg
	if step != "" {
		if err := st.AdvancePipelineStep(ctx, p, step, "Failed", msg); err != nil {
			log.Printf("pipeline %s: mark failed: %v", p.ID, err)
		}
	} else if err := st.UpdatePipeline(ctx, p); err != nil {
		log.Printf("pipeline %s: mark failed: %v", p.ID, err)
	}
	log.Printf("pipeline %s failed at %s: %s", p.ID, step, msg)
}

func dispatchOne(ctx context.Context, q *queue.Queue, st store.Store,
	lim *limiter.Limiter, kc *k8s.Client, namespace string, taskID string) {
	t, err := st.Get(ctx, taskID)
	if err != nil {
		log.Printf("dispatch %s: %v", taskID, err)
		return
	}
	if t.JobName != "" {
		return // 已下发过
	}
	switch t.Phase {
	case model.PhaseQueued, model.PhaseBlocked:
		// 调度器尚未准入（并发名额/依赖未满足）：稍后重新入队
		time.Sleep(500 * time.Millisecond)
		if err := q.Push(ctx, taskID); err != nil {
			log.Printf("dispatch %s: requeue: %v", taskID, err)
		}
		return
	case model.PhasePending, model.PhaseRunning:
		// 已准入：Pending（无并发分组/无依赖）或 Running（调度器 AcquireSlot 成功）
	default:
		return // 终态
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
			// 先处理取消请求（置标记的任务 → 终态 + 清理 K8s 资源 + 释放名额）
			processCancelRequests(ctx, kc, st, lim, done, namespace)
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

// processCancelRequests 对已置 cancel_requested 的非终态任务收尾：
// Transition → Cancelled，释放并发名额，删除对应 CRD/Job。
func processCancelRequests(ctx context.Context, kc *k8s.Client, st store.Store,
	lim *limiter.Limiter, done *cache.Cache, namespace string) {
	reqs, err := st.ListCancelRequested(ctx, 100)
	if err != nil {
		log.Printf("cancel: list: %v", err)
		return
	}
	for _, t := range reqs {
		if !model.IsValidTransition(t.Phase, model.PhaseCancelled) {
			continue
		}
		if err := st.Transition(ctx, t.ID, t.Phase, model.PhaseCancelled, "cancel requested"); err != nil {
			log.Printf("cancel %s: transition: %v", t.ID, err)
			continue
		}
		// 仅 Running 态任务真正占用过名额（Queued/Pending/Blocked 取消时从未 Acquire），
		// 只有它才需要释放，否则释放从未占用的名额导致计数漂移、并发超发（M1）。
		if t.Phase == model.PhaseRunning && t.ConcurrencyGroup != "" {
			release := 1
			if t.GangSize > 1 {
				release = t.GangSize // gang 任务按 GangSize 释放
			}
			if err := lim.Release(ctx, t.ConcurrencyGroup); err != nil {
				log.Printf("cancel %s: release limiter: %v", t.ID, err)
			}
			if err := st.ReleaseSlot(ctx, t.ConcurrencyGroup, release); err != nil {
				log.Printf("cancel %s: release slot: %v", t.ID, err)
			}
		}
		if err := kc.DeleteTask(ctx, namespace, t.ID); err != nil {
			log.Printf("cancel %s: delete k8s resource: %v", t.ID, err)
		}
		_ = done.MarkDone(ctx, "task", t.ID)
		log.Printf("cancel %s: %s → Cancelled", t.ID, t.Phase)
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
	if t.Phase.IsTerminal() {
		return // 已终态（取消/已完成）：忽略残留 Job
	}
	to, msg := mapJobPhase(j)
	if to == "" || to == t.Phase {
		// GPU 碎片化检测：task 处于 Pending 且 Job 已创建 > 60s 仍未调度（Active=0）
		// → 大概率 GPU 碎片化（Pod Pending 无法调度），告警提示用户检查 GPU 资源
		if t.Phase == model.PhasePending && j.Active == 0 &&
			j.Succeeded == 0 && j.Failed == 0 && !j.TimedOut {
			if time.Since(j.CreatedAt) > 60*time.Second {
				log.Printf("WARNING: task %s job %s pending > 60s — likely GPU fragmentation (Pod unschedulable). Check node GPU availability or reduce gang_size",
					j.TaskID, j.JobName)
			}
		}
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

	// 仅从 Running 终态化的任务占用过名额（Queued→Failed 等路径从未 Acquire，不释放）
	if t.Phase == model.PhaseRunning && t.ConcurrencyGroup != "" {
		release := 1
		if t.GangSize > 1 {
			release = t.GangSize
		}
		if err := lim.Release(ctx, t.ConcurrencyGroup); err != nil {
			log.Printf("reconcile %s: release limiter: %v", j.JobName, err)
		}
		if err := st.ReleaseSlot(ctx, t.ConcurrencyGroup, release); err != nil {
			log.Printf("reconcile %s: release slot: %v", j.JobName, err)
		}
	}
	_ = done.MarkDone(ctx, "task", j.TaskID)
	log.Printf("reconcile %s: %s → %s", j.JobName, t.Phase, to)
}

func mapJobPhase(j k8s.JobStatus) (model.Phase, string) {
	switch {
	case j.Succeeded > 0:
		return model.PhaseSucceeded, "job succeeded"
	case j.TimedOut:
		return model.PhaseTimedOut, "job timed out (deadline exceeded)"
	case j.Failed > 0:
		return model.PhaseFailed, "job failed (backoff exhausted)"
	case j.Active > 0:
		return model.PhaseRunning, "job active"
	}
	return "", ""
}

// ---- 阶段 C：InferenceService 调度/对账循环 ----

// runInferenceDispatchLoop 每 2s 扫描未下发 CRD 的推理服务 → 创建 InferenceService CRD
func runInferenceDispatchLoop(ctx context.Context, st store.Store, kc *k8s.Client, cfg *config.Config) {
	log.Println("inference dispatch loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("inference dispatch loop stopped")
			return
		case <-ticker.C:
			svcs, err := st.ListPendingInferenceServices(ctx, 20)
			if err != nil {
				log.Printf("inference dispatch: list pending: %v", err)
				continue
			}
			for _, svc := range svcs {
				crdName, err := kc.SubmitInferenceServiceCRD(ctx, cfg.K8s.Namespace, svc.ID, inferenceCRDSpec(svc))
				if err != nil {
					log.Printf("inference dispatch %s: submit crd: %v", svc.ID, err)
					continue
				}
				if err := st.SetInferenceServiceCRD(ctx, svc.ID, crdName); err != nil {
					log.Printf("inference dispatch %s: set crd name: %v", svc.ID, err)
					continue
				}
				log.Printf("inference dispatch %s: crd %s created", svc.ID, crdName)
			}
		}
	}
}

func inferenceCRDSpec(s *model.InferenceService) *k8s.InferenceServiceSpec {
	return &k8s.InferenceServiceSpec{
		ModelName: s.ModelName, ModelVersion: s.ModelVersion, Engine: s.Engine, Backend: s.Backend,
		Image: s.Image, Command: s.Command, Args: s.Args, Port: s.Port,
		Replicas: s.Replicas, MinReplicas: s.MinReplicas, MaxReplicas: s.MaxReplicas,
		GPUPerReplica: s.GPUPerReplica, Resources: s.Resources, Env: s.Env,
		Endpoint: s.Endpoint, ServiceType: s.ServiceType, NodePort: s.NodePort,
		HealthPath: s.HealthPath, MaxConcurrency: int32(s.MaxConcurrency),
		Autoscaling: k8s.InferenceAutoscalingSpec{
			Enabled:                s.Autoscaling.Enabled,
			TargetLatencyMs:        int32(s.Autoscaling.TargetLatencyMs),
			TargetConcurrency:      int32(s.Autoscaling.TargetConcurrency),
			TargetGPUCacheUsage:    s.Autoscaling.TargetGPUCacheUsage,
			ScaleUpCooldownSeconds: int32(s.Autoscaling.ScaleUpCooldownSeconds),
			ScaleDownAfterSeconds:  int32(s.Autoscaling.ScaleDownAfterSeconds),
		},
	}
}

// runInferenceExternalLoop 无 K8s 集群模式：探测 external 推理服务健康状态并同步 PG。
// 用于纯 Docker Compose 场景（真实 vLLM 跑在宿主机 GPU 容器，平台无需 kind 集群即可纳管路由）。
func runInferenceExternalLoop(ctx context.Context, st store.Store) {
	log.Println("inference external reconcile loop started (no k8s mode)")
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		select {
		case <-ctx.Done():
			log.Println("inference external reconcile loop stopped")
			return
		case <-ticker.C:
			svcs, err := st.ListInferenceServices(ctx, "", 200, 0)
			if err != nil {
				log.Printf("inference external reconcile: list: %v", err)
				continue
			}
			for _, svc := range svcs {
				if svc.Backend != "external" {
					continue
				}
				endpoint := strings.TrimRight(svc.Endpoint, "/")
				phase, msg := model.InferencePhaseDegraded, "endpoint is empty"
				ready, current := int32(0), int32(0)
				if endpoint != "" {
					path := svc.HealthPath
					if path == "" {
						path = "/health"
					}
					req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+path, nil)
					if reqErr == nil {
						resp, doErr := client.Do(req)
						if doErr == nil {
							resp.Body.Close()
							if resp.StatusCode < 400 {
								phase = model.InferencePhaseRunning
								msg = fmt.Sprintf("external endpoint healthy (version=%s, engine=%s)", svc.ModelVersion, svc.Engine)
								ready, current = 1, 1
							} else {
								msg = fmt.Sprintf("health check status %d", resp.StatusCode)
							}
						} else {
							msg = "health check failed: " + doErr.Error()
						}
					}
				}
				if phase != svc.Phase || ready != svc.ReadyReplicas || current != svc.CurrentReplicas || msg != svc.Message {
					if err := st.UpdateInferenceServiceStatus(ctx, svc.ID, phase, endpoint, ready, current, msg); err != nil {
						log.Printf("inference external reconcile %s: %v", svc.ID, err)
					}
				}
			}
		}
	}
}

// runInferenceReconcileLoop 每 2s 把 InferenceService CRD status 同步回 PG，并刷新副本指标
func runInferenceReconcileLoop(ctx context.Context, st store.Store, kc *k8s.Client, cfg *config.Config) {
	log.Println("inference reconcile loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("inference reconcile loop stopped")
			return
		case <-ticker.C:
			crds, err := kc.ListInferenceServiceCRDs(ctx, cfg.K8s.Namespace)
			if err != nil {
				log.Printf("inference reconcile: list crds: %v", err)
				continue
			}
			for i := range crds {
				isvc := &crds[i]
				id := k8s.InferenceIDOf(isvc)
				if id == "" {
					continue
				}
				phase := isvc.Status.Phase
				if phase == "" {
					phase = model.InferencePhasePending
				}
				if err := st.UpdateInferenceServiceStatus(ctx, id, phase, isvc.Status.Endpoint,
					isvc.Status.ReadyReplicas, isvc.Status.CurrentReplicas, isvc.Status.Message); err != nil {
					log.Printf("inference reconcile %s: %v", id, err)
					continue
				}
				metrics.SetInferenceServiceReplicas(id, "ready", int(isvc.Status.ReadyReplicas))
				metrics.SetInferenceServiceReplicas(id, "current", int(isvc.Status.CurrentReplicas))
			}
		}
	}
}
