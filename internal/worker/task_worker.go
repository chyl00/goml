package worker

import (
	"context"
	"log"
	"time"

	"base/internal/cache"
	"base/internal/k8s"
	"base/internal/limiter"
	"base/internal/metrics"
	"base/internal/model"
	"base/internal/queue"
	"base/internal/store"
	"base/internal/util"
)

// runDBDispatchLoop Redis 不可用时的 DB 轮询派发：每 2s 扫描 Pending/Queued/Running 且
// job_name 为空的任务并尝试下发（P1-08）。
func runDBDispatchLoop(ctx context.Context, g *Group, st store.Store, lim *limiter.Limiter,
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
					dispatchOne(ctx, g, nil, st, lim, kc, namespace, limits, t.ID)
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

func runDispatchWorker(ctx context.Context, g *Group, q *queue.Queue, st store.Store,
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
		dispatchOne(ctx, g, q, st, lim, kc, namespace, limits, taskID)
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

// requeueLater 异步延迟重新入队（替代 worker 内 time.Sleep，避免阻塞队头，审计 P1-4）。
// 延迟任务统一纳入 worker.Group：进程退出时随 Group ctx 取消，不再游离于生命周期之外。
func requeueLater(g *Group, q *queue.Queue, taskID string, delay time.Duration) {
	if q == nil {
		return
	}
	if g == nil {
		// 兜底：测试/无 Group 场景保持行为（有超时上限，不泄漏无限 goroutine）
		time.AfterFunc(delay, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := q.Push(ctx, taskID); err != nil {
				log.Printf("dispatch %s: requeue: %v", taskID, err)
			}
		})
		return
	}
	g.After(delay, "requeue-"+taskID, func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(g.ctx), 3*time.Second)
		defer cancel()
		if err := q.Push(ctx, taskID); err != nil {
			log.Printf("dispatch %s: requeue: %v", taskID, err)
		}
	})
}

func dispatchOne(ctx context.Context, g *Group, q *queue.Queue, st store.Store,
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
		requeueLater(g, q, taskID, time.Second)
		return
	}
	if !ok {
		requeueLater(g, q, taskID, time.Second)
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
		Name:             t.Name,
		Entrypoint:       t.Entrypoint,
		Command:          t.Command,
		WorkingDir:       t.WorkingDir,
		Env:              t.Env,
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
			requeueLater(g, q, taskID, time.Second)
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
