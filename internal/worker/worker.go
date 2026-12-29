// Package worker 承载平台侧全部后台循环与 K8s 控制器（从 services/server 入口拆出）。
// 设计目标：main 只负责装配与进程生命周期；后台任务可按需单独启停、按名字记录 panic 并参与优雅退出。
package worker

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"base/internal/cache"
	"base/internal/config"
	"base/internal/k8s"
	"base/internal/limiter"
	"base/internal/mapping"
	"base/internal/metrics"
	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/queue"
	"base/internal/scheduler"
	"base/internal/store"
	"base/internal/util"
)

// concurrencyLimit 单个并发分组允许同时运行的任务数上限。
const concurrencyLimit = 100

// Deps 是后台工作循环运行所需的全部只读依赖（由 bootstrap/main 装配后注入）。
// ModelRegistrar 注册训练产出的模型版本；生产环境由 bootstrap 通过 gRPC 调用 modelasset-service。
// 返回 MLflow 模型版本号；nil 时流水线回退为直连 MLflow 注册（本地单进程/测试）。
type ModelRegistrar func(ctx context.Context, name, runID, source, description string) (string, error)

type Deps struct {
	Config         *config.Config
	Store          store.Store
	Queue          *queue.Queue
	Limiter        *limiter.Limiter
	DoneCache      *cache.Cache
	K8s            *k8s.Client
	MLflow         *mlflow.Client
	ModelRegistrar ModelRegistrar
	RedisAvailable bool
	TrafficStats   func(modelName string) (k8s.ModelTrafficStats, bool)
}

// Group 跟踪全部后台 goroutine 的退出，供优雅关闭时等待。
type Group struct {
	wg sync.WaitGroup
}

// WaitTimeout 最多等待 d；返回 true 表示所有后台循环已正常退出。
func (g *Group) WaitTimeout(d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// Start 启动全部后台循环与控制器，并返回用于优雅退出等待的 Group。
// 每个 goroutine 独立 recover：单个后台循环 panic 只记录堆栈并退出该循环，不会拖垮整个进程。
func Start(ctx context.Context, d Deps) *Group {
	g := &Group{}
	run := func(name string, fn func()) {
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			defer func() {
				if r := recover(); r != nil {
					log.Printf("worker %s panic: %v\n%s", name, r, debug.Stack())
				}
			}()
			fn()
		}()
	}

	// 调度器：ticker 驱动，轮询 Queued/Blocked + Simulator。
	run("scheduler", func() { scheduler.Run(ctx, d.Config, d.Store, d.Queue) })

	if d.K8s != nil {
		kc := d.K8s
		cfg := d.Config
		trainNS := trainingNamespace(cfg)

		// CRD Controller：调和 Task CRD → 底层 Job → 回写 CRD status。
		run("task-controller", func() { k8s.RunController(ctx, kc, cfg.K8s.Namespace) })
		// 阶段 B：Training Controller（单卡/DDP Gang worker Jobs）+ 训练调度/对账循环。
		run("training-controller", func() { k8s.RunTrainingController(ctx, kc, trainNS) })
		run("training-dispatch", func() { runTrainingDispatchLoop(ctx, d.Store, kc, cfg, trainNS) })
		run("training-reconcile", func() { runTrainingReconcileLoop(ctx, d.Store, kc, d.MLflow, trainNS) })
		// 阶段 B4：训练流水线编排循环（数据准备 → 训练 → 评估 → 注册）。
		run("pipeline", func() { runPipelineLoop(ctx, d.Store, cfg, d.MLflow, d.Queue, d.ModelRegistrar) })
		// 阶段 C：Inference Controller + 自定义弹性伸缩 + 推理服务调度/对账循环。
		run("inference-controller", func() {
			k8s.RunInferenceController(ctx, kc, cfg.K8s.Namespace, d.TrafficStats)
		})
		run("inference-dispatch", func() { runInferenceDispatchLoop(ctx, d.Store, kc, cfg) })
		run("inference-reconcile", func() { runInferenceReconcileLoop(ctx, d.Store, kc, cfg) })
	}
	// backend=external 的外部推理服务不依赖 K8s，任何部署模式都需要独立健康探测对账
	// （此前放在 K8s==nil 的 else 分支中，有集群时 external 服务完全无人刷新状态）。
	run("inference-external", func() {
		runInferenceExternalLoop(ctx, d.Store, d.Config.Gateway.AllowPrivateEndpoints)
	})

	if d.K8s != nil && d.RedisAvailable && d.Queue != nil {
		kc := d.K8s
		run("dispatch", func() {
			runDispatchWorker(ctx, d.Queue, d.Store, d.Limiter, kc, d.Config.K8s.Namespace, d.Config.Scheduler.ConcurrencyLimits)
		})
	} else if d.K8s != nil {
		// Redis 不可用（P1-08）：退回 DB 轮询派发，保证 K8s 托管任务仍能推进
		kc := d.K8s
		run("dispatch-db", func() {
			runDBDispatchLoop(ctx, d.Store, d.Limiter, kc, d.Config.K8s.Namespace, d.Config.Scheduler.ConcurrencyLimits)
		})
	}
	if d.K8s != nil {
		kc := d.K8s
		run("reconcile", func() {
			runReconcileLoop(ctx, kc, d.Store, d.Limiter, d.DoneCache, d.Config.K8s.Namespace)
		})
	} else {
		// 无 K8s 模式：仍消费 cancel_requested（P1-03），避免取消请求无人处理
		run("cancel-reconcile", func() {
			runCancelLoop(ctx, d.Store, d.Limiter, d.DoneCache)
		})
	}
	run("metrics", func() { runMetricsLoop(ctx, d.Store, d.Queue, d.Limiter) })
	run("drift-sensor", func() { runDriftSensor(ctx, d.Store) })
	return g
}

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

// runDBDispatchLoop Redis 不可用时的 DB 轮询派发：每 2s 扫描 Pending/Queued/Running 且
// job_name 为空的任务并尝试下发（P1-08）。
func runDBDispatchLoop(ctx context.Context, st store.Store, lim *limiter.Limiter,
	kc *k8s.Client, namespace string, limits map[string]int) {
	log.Println("dispatch worker started (db fallback mode: redis unavailable)")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("dispatch db fallback stopped")
			return
		case <-ticker.C:
			for _, phase := range []string{string(model.PhasePending), string(model.PhaseQueued), string(model.PhaseRunning)} {
				tasks, err := st.List(ctx, phase, 100, 0)
				if err != nil {
					log.Printf("dispatch db fallback: list %s: %v", phase, err)
					continue
				}
				for _, t := range tasks {
					if t.JobName != "" {
						continue
					}
					dispatchOne(ctx, nil, st, lim, kc, namespace, limits, t.ID)
				}
			}
		}
	}
}

// runCancelLoop 无 K8s 模式下的取消收尾循环：消费 cancel_requested 并完成状态机/名额释放。
func runCancelLoop(ctx context.Context, st store.Store, lim *limiter.Limiter, done *cache.Cache) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("cancel reconcile loop stopped")
			return
		case <-ticker.C:
			processCancelRequests(ctx, nil, st, lim, done, "")
		}
	}
}

func runDispatchWorker(ctx context.Context, q *queue.Queue, st store.Store,
	lim *limiter.Limiter, kc *k8s.Client, namespace string, limits map[string]int) {
	log.Println("dispatch worker started")
	// DB 兜底扫描：周期性把未入队/入队失败/调度器推进后滞留的 Pending/Queued 任务补入队列（审计 P1-3）
	fallbackTicker := time.NewTicker(10 * time.Second)
	defer fallbackTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("dispatch worker stopped")
			return
		case <-fallbackTicker.C:
			requeueStalledTasks(ctx, q, st)
		default:
		}
		taskID, err := q.Pop(ctx, 5*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				log.Println("dispatch worker stopped")
				return
			}
			log.Printf("dispatch: pop: %v", err)
			// 退避避免 Redis 故障时热循环刷日志
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		if taskID == "" {
			// 队列空闲时兜底处理 K8s 托管失败任务的退避重试
			retryFailedTasks(ctx, q, st, kc, namespace)
			continue
		}
		dispatchOne(ctx, q, st, lim, kc, namespace, limits, taskID)
	}
}

// requeueStalledTasks 扫描 DB 中尚未下发（JobName 为空）的 Pending/Queued 任务并重新入队。
// 幂等安全：dispatchOne 遇到已下发（JobName != ""）会直接跳过；重复入队最多浪费一次 Pop。
func requeueStalledTasks(ctx context.Context, q *queue.Queue, st store.Store) {
	for _, phase := range []string{string(model.PhasePending), string(model.PhaseQueued), string(model.PhaseRunning)} {
		tasks, err := st.List(ctx, phase, 50, 0)
		if err != nil {
			log.Printf("dispatch fallback: list %s: %v", phase, err)
			continue
		}
		for _, t := range tasks {
			if t.JobName != "" {
				continue
			}
			if err := q.Push(ctx, t.ID); err != nil {
				log.Printf("dispatch fallback: push %s: %v", t.ID, err)
			}
		}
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

// trainingPodEnv 构造注入训练 Pod 的平台环境变量（MLflow / MinIO / 续训 / 模型注册 / SageMaker / Vertex AI 兼容）。
// 路径全部来自 config（Viper YAML + env 覆盖），禁止在业务代码中硬编码绝对路径或凭证默认值。
func trainingPodEnv(cfg *config.Config, t *model.TrainingJob) map[string]string {
	env := map[string]string{
		"MLFLOW_TRACKING_URI":    cfg.MLflow.PodTrackingURI,
		"MLFLOW_EXPERIMENT_NAME": t.ExperimentName,
		"MLFLOW_EXPERIMENT_ID":   t.MLflowExperimentID,
		"MLFLOW_RUN_ID":          t.MLflowRunID,
		"MINIO_ENDPOINT":         cfg.Minio.PodEndpoint,
		"MINIO_ACCESS_KEY":       cfg.Minio.AccessKey,
		"MINIO_SECRET_KEY":       cfg.Minio.SecretKey,
		"RESUME":                 strconv.FormatBool(t.Resume),
		"CHECKPOINT_S3_URI":      t.CheckpointS3URI,
		"CHECKPOINT_INTERVAL":    strconv.Itoa(cfg.Training.CheckpointInterval),
		"SPOT":                   strconv.FormatBool(t.Spot),
		"MODEL_NAME":             t.ModelName,
		"REGISTER_MODEL":         strconv.FormatBool(t.ModelName != ""),
		"MODEL_BUCKET":           cfg.Training.ModelBucket,
		// SageMaker 规范环境变量
		"SM_MODEL_DIR":          cfg.Training.ModelDir,
		"SM_CHANNEL_TRAIN":      cfg.Training.DatasetDir,
		"SM_CHANNEL_VALIDATION": cfg.Training.ValidationDir,
		"SM_OUTPUT_DATA_DIR":    cfg.Training.OutputDir,
		"SM_HYPERPARAMETERS":    k8s.TrainingHyperparametersPath,
		// Vertex AI 规范环境变量（与 SageMaker 路径同源；AIP_STORAGE_URI 可选）
		"AIP_MODEL_DIR":          cfg.Training.ModelDir,
		"AIP_DATASET_TRAIN":      cfg.Training.DatasetDir,
		"AIP_DATASET_VALIDATION": cfg.Training.ValidationDir,
		"AIP_CHECKPOINT_DIR":     cfg.Training.CheckpointDir,
		"AIP_OUTPUT_DIR":         cfg.Training.OutputDir,
	}
	if cfg.Training.StorageURI != "" {
		env["AIP_STORAGE_URI"] = cfg.Training.StorageURI
	}
	return env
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
				// P1-07：拉取后到提交前可能已被取消/下发，提交 CRD 前再次校验，避免产生孤儿 CRD
				fresh, err := st.GetTrainingJob(ctx, t.ID)
				if err != nil {
					log.Printf("training dispatch %s: recheck: %v", t.ID, err)
					continue
				}
				if fresh.CancelRequested || fresh.Phase != model.PhasePending || fresh.JobName != "" {
					continue
				}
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
			// P1-07：先收尾已请求取消但未终态的任务（清理 K8s 资源成功后才置 Cancelled）
			cancelling, err := st.ListCancellingTrainingJobs(ctx, 50)
			if err != nil {
				log.Printf("training reconcile: list cancelling: %v", err)
			}
			for _, t := range cancelling {
				if err := kc.DeleteTrainingJobResources(ctx, namespace, t.ID); err != nil {
					log.Printf("training cancel reconcile %s: cleanup: %v", t.ID, err)
					continue
				}
				if _, err := st.UpdateTrainingJobStatus(ctx, t.ID, model.PhaseCancelled, "cancelled by user"); err != nil {
					log.Printf("training cancel reconcile %s: mark cancelled: %v", t.ID, err)
				}
			}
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
				if t.CancelRequested && !t.Phase.IsTerminal() {
					continue // 取消收尾由上方 ListCancellingTrainingJobs 负责，禁止继续推进正常状态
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
func runPipelineLoop(ctx context.Context, st store.Store, cfg *config.Config, ml *mlflow.Client, q *queue.Queue, registrar ModelRegistrar) {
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
				drivePipeline(ctx, st, cfg, ml, q, p, registrar)
			}
		}
	}
}

func drivePipeline(ctx context.Context, st store.Store, cfg *config.Config, ml *mlflow.Client, q *queue.Queue, p *model.Pipeline, registrar ModelRegistrar) {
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
			if _, err := st.Submit(ctx, task); err != nil {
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
		score, ok := run.Metrics["val_accuracy"]
		if !ok {
			// 缺指标不能默认为 0 后按阈值失败/通过：明确判定评测门禁失败（审计 P1-5）
			failPipeline(ctx, st, p, p.CurrentStep, "eval gate failed: metric val_accuracy missing from mlflow run")
			return
		}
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
		desc := fmt.Sprintf("pipeline %s eval val_accuracy=%.4f", p.ID, p.EvalScore)
		var (
			mvVersion string
			err       error
		)
		if registrar != nil {
			// 优先走 modelasset-service gRPC 注册（服务间调用，统一模型资产领域入口）
			mvVersion, err = registrar(ctx, p.ModelName, p.MLflowRunID, "", desc)
			if err != nil {
				log.Printf("pipeline %s: modelasset grpc register failed, fallback to direct MLflow: %v", p.ID, err)
				var mv *mlflow.ModelVersion
				mv, err = ml.CreateModelVersion(ctx, p.ModelName, p.MLflowRunID, "", desc)
				if err == nil && mv != nil {
					mvVersion = mv.Version
				}
			}
		} else {
			var mv *mlflow.ModelVersion
			mv, err = ml.CreateModelVersion(ctx, p.ModelName, p.MLflowRunID, "", desc)
			if err == nil && mv != nil {
				mvVersion = mv.Version
			}
		}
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
		p.ModelVersion = mvVersion
		p.Phase = model.PhaseSucceeded
		p.Message = fmt.Sprintf("model %s version %s registered (val_accuracy=%.4f)",
			p.ModelName, mvVersion, p.EvalScore)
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

// requeueLater 异步延迟重新入队（替代 worker 内 time.Sleep，避免阻塞队头，审计 P1-4）。
func requeueLater(parent context.Context, q *queue.Queue, taskID string, delay time.Duration) {
	if q == nil {
		return
	}
	time.AfterFunc(delay, func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
		defer cancel()
		if err := q.Push(ctx, taskID); err != nil {
			log.Printf("dispatch %s: requeue: %v", taskID, err)
		}
	})
}

func dispatchOne(ctx context.Context, q *queue.Queue, st store.Store,
	lim *limiter.Limiter, kc *k8s.Client, namespace string, limits map[string]int, taskID string) {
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
		// 调度器尚未准入（并发名额/依赖未满足）：不再 500ms 忙轮询重入队；
		// 由 scheduler 准入时 pushWake，以及 requeueStalledTasks 10s 兜底扫描补发（P1-12）。
		return
	case model.PhasePending, model.PhaseRunning:
		// 已准入：Pending（无并发分组/无依赖）或 Running（调度器 AcquireSlot 成功）
	default:
		return // 终态
	}

	// 分组并发上限取配置值（此前硬编码 100，与实际 scheduler 配置不一致，审计 P1-10）
	groupLimit := concurrencyLimit
	if l, ok := limits[t.ConcurrencyGroup]; ok && l > 0 {
		groupLimit = l
	}
	releaseCount := 1
	if t.GangSize > 1 {
		releaseCount = t.GangSize // Gang 任务在 Redis 与 PG 两侧均按 GangSize 占位/释放
	}
	ok, err := lim.AcquireCount(ctx, t.ConcurrencyGroup, groupLimit, releaseCount)
	if err != nil {
		// 限流器不可用时拒绝下发（fail-closed），稍后重试；不再绕过限流直接提交 CRD
		log.Printf("dispatch %s: limiter: %v (defer dispatch)", taskID, err)
		requeueLater(ctx, q, taskID, time.Second)
		return
	}
	if !ok {
		requeueLater(ctx, q, taskID, time.Second)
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
		// P1-04：失败必须形成闭环——释放 Redis 名额，并把任务原子置 Failed
		// （Running 同事务释放 PG 并发槽、attempt+1），由 retryFailedTasks 按退避重新入队；
		// 不再让任务停留在 Running 且 job_name 为空、永久泄漏并发槽。
		_ = lim.ReleaseCount(ctx, t.ConcurrencyGroup, releaseCount)
		msg := "submit crd: " + err.Error()
		if failErr := st.FailDispatch(ctx, taskID, msg); failErr != nil {
			log.Printf("dispatch %s: submit crd: %v; mark dispatch failed: %v", taskID, err, failErr)
			requeueLater(ctx, q, taskID, time.Second)
			return
		}
		log.Printf("dispatch %s: submit crd failed, marked Failed for backoff retry: %v", taskID, err)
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
		// 先清理 K8s 资源再置终态：删除失败保留可取消状态，下个对账周期重试，避免孤儿资源。
		if kc != nil && t.JobName != "" {
			if err := kc.DeleteTask(ctx, namespace, t.ID); err != nil {
				log.Printf("cancel %s: delete k8s resource: %v", t.ID, err)
				continue
			}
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
				release = t.GangSize // gang 任务按 GangSize 释放（与 AcquireCount 配对）
			}
			if err := lim.ReleaseCount(ctx, t.ConcurrencyGroup, release); err != nil {
				log.Printf("cancel %s: release limiter: %v", t.ID, err)
			}
			if err := st.ReleaseSlot(ctx, t.ConcurrencyGroup, release); err != nil {
				log.Printf("cancel %s: release slot: %v", t.ID, err)
			}
		}
		if done != nil {
			_ = done.MarkDone(ctx, "task", t.ID)
		}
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
		if err := lim.ReleaseCount(ctx, t.ConcurrencyGroup, release); err != nil {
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

// runInferenceDispatchLoop 每 2s 做双向需求收敛：PG 是期望状态真相源，
// 扫描全部推理服务，确保 CRD 存在且 spec 与 PG 一致（创建/漂移修正/无变化 no-op）。
// 这样 Update/Scale/Rollback 中 DB 已写而 CRD 下发失败的裂脑会被自动收敛，不依赖用户重试。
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
			svcs, err := st.ListInferenceServices(ctx, "", 200, 0)
			if err != nil {
				log.Printf("inference dispatch: list services: %v", err)
				continue
			}
			for _, svc := range svcs {
				crdName, action, err := kc.EnsureInferenceServiceCRD(ctx, cfg.K8s.Namespace, svc.ID, mapping.InferenceCRDSpec(svc))
				if err != nil {
					log.Printf("inference dispatch %s: ensure crd: %v", svc.ID, err)
					continue
				}
				if svc.CRDName != crdName {
					if err := st.SetInferenceServiceCRD(ctx, svc.ID, crdName); err != nil {
						log.Printf("inference dispatch %s: set crd name: %v", svc.ID, err)
						continue
					}
				}
				if action != "unchanged" {
					log.Printf("inference dispatch %s: crd %s %s", svc.ID, crdName, action)
				}
			}
		}
	}
}

// runInferenceExternalLoop 无 K8s 集群模式：探测 external 推理服务健康状态并同步 PG。
// 用于纯 Docker Compose 场景（真实 vLLM 跑在宿主机 GPU 容器，平台无需 kind 集群即可纳管路由）。
func runInferenceExternalLoop(ctx context.Context, st store.Store, allowPrivateEndpoints bool) {
	log.Println("inference external reconcile loop started")
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	// 防 SSRF 探测客户端：建连时校验目标 IP（拒绝链路本地/元数据，按配置决定是否允许私网），禁重定向
	client := util.NewSafeHTTPClient(2*time.Second, allowPrivateEndpoints)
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
