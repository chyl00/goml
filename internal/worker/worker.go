package worker

import (
	"context"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"base/internal/cache"
	"base/internal/config"
	"base/internal/k8s"
	"base/internal/limiter"
	"base/internal/mlflow"
	"base/internal/queue"
	"base/internal/scheduler"
	"base/internal/store"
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
	TrafficStats   func(ctx context.Context, modelName string) (k8s.ModelTrafficStats, bool)
}

// Group 跟踪全部后台 goroutine（含延迟重入队定时任务）的退出，供优雅关闭时等待。
// 所有任务共享同一个可取消子 ctx；WaitTimeout 超时会主动取消，避免延迟任务泄漏。
type Group struct {
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func newGroup(parent context.Context) *Group {
	ctx, cancel := context.WithCancel(parent)
	return &Group{ctx: ctx, cancel: cancel}
}

// run 启动一个受 Group 管理的 goroutine；单个循环 panic 只记录堆栈并退出该循环。
func (g *Group) run(name string, fn func()) {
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

// After 在 Group 生命周期内延迟执行 fn（如 requeueLater）；context 取消时立即放弃等待并退出，
// 避免游离 time.AfterFunc 在进程退出后继续访问已关闭的 Redis/Store。
func (g *Group) After(delay time.Duration, name string, fn func()) {
	if g == nil || g.ctx.Err() != nil {
		return
	}
	g.run(name, func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-g.ctx.Done():
			return
		case <-timer.C:
			fn()
		}
	})
}

// WaitTimeout 最多等待 d；返回 true 表示所有后台任务已正常退出。
func (g *Group) WaitTimeout(d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		g.cancel()
		return true
	case <-time.After(d):
		g.cancel()
		return false
	}
}

// leaderLockKey 是 worker 多副本选主的 PostgreSQL advisory lock 键。
const leaderLockKey = "mini-ml-platform:worker:leader"

// 持锁期间轻量探测专用连接是否存活，连接被服务端断开后尽快停止本副本循环并重新选主，缩短脑裂窗口。
// 声明为变量便于单测覆盖短间隔。
var (
	leaderLeasePingInterval = 2 * time.Second
	leaderLeasePingTimeout  = 1500 * time.Millisecond
	leaderReacquireDelay    = time.Second
)

// Start 启动全部后台循环与控制器，并返回用于优雅退出等待的 Group。
// 多副本部署时通过 store.LeaderElector（PG 会话级 advisory lock）选主：仅 leader 运行后台循环，
// 其余副本保持 standby 并定期重试；leader 退出/断连后锁自动释放，standby 接管。
func Start(ctx context.Context, d Deps) *Group {
	g := newGroup(ctx)
	le, ok := d.Store.(store.LeaderElector)
	if !ok || d.Store == nil {
		g.startLoops(g.ctx, d)
		return g
	}
	g.run("leader-election", func() {
		backoff := 2 * time.Second
		for {
			if g.ctx.Err() != nil {
				return
			}
			lease, acquired, err := le.AcquireLeader(g.ctx, leaderLockKey)
			if err != nil {
				log.Printf("worker leader election error: %v (retry in %s)", err, backoff)
				select {
				case <-g.ctx.Done():
					return
				case <-time.After(backoff):
				}
				if backoff < 15*time.Second {
					backoff *= 2
				}
				continue
			}
			if !acquired || lease == nil {
				log.Printf("worker standby: leader lock held by another replica (retry in %s)", backoff)
				if lease != nil && lease.Release != nil {
					lease.Release()
				}
				select {
				case <-g.ctx.Done():
					return
				case <-time.After(backoff):
				}
				if backoff < 5*time.Second {
					backoff += time.Second
				}
				continue
			}
			backoff = 2 * time.Second
			log.Println("worker leader acquired; starting background loops")
			term := newGroup(g.ctx)
			term.startLoops(term.ctx, d)
			stopMonitor := make(chan struct{})
			leaseLost := make(chan error, 1)
			var monitorWG sync.WaitGroup
			monitorWG.Add(1)
			go func() {
				defer monitorWG.Done()
				ticker := time.NewTicker(leaderLeasePingInterval)
				defer ticker.Stop()
				for {
					select {
					case <-stopMonitor:
						return
					case <-g.ctx.Done():
						return
					case <-ticker.C:
						pingCtx, cancel := context.WithTimeout(g.ctx, leaderLeasePingTimeout)
						pingErr := error(nil)
						if lease.Ping != nil {
							pingErr = lease.Ping(pingCtx)
						}
						cancel()
						if pingErr == nil {
							continue
						}
						if g.ctx.Err() != nil {
							return
						}
						log.Printf("worker leader lease ping failed: %v; stopping loops for re-election", pingErr)
						term.cancel()
						select {
						case leaseLost <- pingErr:
						default:
						}
						return
					}
				}
			}()
			select {
			case <-g.ctx.Done():
				log.Println("worker leader releasing lock")
			case pingErr := <-leaseLost:
				log.Printf("worker leader lease lost (%v); re-electing", pingErr)
			}
			close(stopMonitor)
			monitorWG.Wait()
			term.cancel()
			if !term.WaitTimeout(5 * time.Second) {
				log.Println("worker leader loops did not stop within 5s")
			}
			if lease != nil && lease.Release != nil {
				lease.Release()
			}
			if g.ctx.Err() != nil {
				return
			}
			select {
			case <-g.ctx.Done():
				return
			case <-time.After(leaderReacquireDelay):
			}
		}
	})
	return g
}

// startLoops 启动全部后台循环与控制器（仅 leader 调用；ctx 绑定单次领导任期，锁丢失时整组取消）。
func (g *Group) startLoops(ctx context.Context, d Deps) {
	if d.Store == nil {
		log.Println("worker: store unavailable, background loops not started")
		return
	}

	// 调度器：ticker 驱动，轮询 Queued/Blocked + Simulator。
	g.run("scheduler", func() { scheduler.Run(ctx, d.Config, d.Store, d.Queue) })

	if d.K8s != nil {
		kc := d.K8s
		cfg := d.Config
		trainNS := trainingNamespace(cfg)

		// CRD Controller：调和 Task CRD → 底层 Job → 回写 CRD status。
		g.run("task-controller", func() { k8s.RunController(ctx, kc, cfg.K8s.Namespace) })
		// 阶段 B：Training Controller（单卡/DDP Gang worker Jobs）+ 训练调度/对账循环。
		g.run("training-controller", func() { k8s.RunTrainingController(ctx, kc, trainNS) })
		g.run("training-dispatch", func() { runTrainingDispatchLoop(ctx, d.Store, kc, cfg, trainNS) })
		g.run("training-reconcile", func() { runTrainingReconcileLoop(ctx, d.Store, kc, d.MLflow, trainNS) })
		// 阶段 B4：训练流水线编排循环（数据准备 → 训练 → 评估 → 注册）。
		g.run("pipeline", func() { runPipelineLoop(ctx, d.Store, cfg, d.MLflow, d.Queue, d.ModelRegistrar) })
		// 阶段 C：Inference Controller + 自定义弹性伸缩 + 推理服务调度/对账循环。
		g.run("inference-controller", func() {
			k8s.RunInferenceController(ctx, kc, cfg.K8s.Namespace, d.TrafficStats)
		})
		g.run("inference-dispatch", func() { runInferenceDispatchLoop(ctx, d.Store, kc, cfg) })
		g.run("inference-reconcile", func() { runInferenceReconcileLoop(ctx, d.Store, kc, cfg) })
	}
	// backend=external 的外部推理服务不依赖 K8s，任何部署模式都需要独立健康探测对账。
	g.run("inference-external", func() {
		runInferenceExternalLoop(ctx, d.Store, d.Config.Gateway.AllowPrivateEndpoints)
	})

	if d.K8s != nil && d.RedisAvailable && d.Queue != nil {
		kc := d.K8s
		g.run("dispatch", func() {
			runDispatchWorker(ctx, g, d.Queue, d.Store, d.Limiter, kc, d.Config.K8s.Namespace, d.Config.Scheduler.ConcurrencyLimits)
		})
	} else if d.K8s != nil {
		// Redis 不可用（P1-08）：退回 DB 轮询派发，保证 K8s 托管任务仍能推进
		kc := d.K8s
		g.run("dispatch-db", func() {
			runDBDispatchLoop(ctx, g, d.Store, d.Limiter, kc, d.Config.K8s.Namespace, d.Config.Scheduler.ConcurrencyLimits)
		})
	}
	if d.K8s != nil {
		kc := d.K8s
		g.run("reconcile", func() {
			runReconcileLoop(ctx, kc, d.Store, d.Limiter, d.DoneCache, d.Config.K8s.Namespace)
		})
	} else {
		// 无 K8s 模式：仍消费 cancel_requested（P1-03），避免取消请求无人处理
		g.run("cancel-reconcile", func() {
			runCancelLoop(ctx, d.Store, d.Limiter, d.DoneCache)
		})
	}
	g.run("metrics", func() { runMetricsLoop(ctx, d.Store, d.Queue, d.Limiter) })
	g.run("drift-sensor", func() { runDriftSensor(ctx, d.Store) })
}
