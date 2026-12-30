package k8s // k8s 层：Controller 调和循环（CRD → 底层 Job → 回写 CRD status）

import (
	"context" // 请求上下文：透传取消信号
	"log"     // 调和日志：记录扫描/创建/同步结果
	"time"    // ticker 间隔控制
)

// RunController 启动 Controller 调和循环：在独立 goroutine 中运行，直到 ctx 取消。
// 每个 tick 执行三步：① 扫描 Task CRD → 创建/更新底层 Job ② 读 Job 状态 → 回写 CRD status ③ 清理终态 CRD。
// 对标 K8s Controller 模式：watch/informer → 事件 → reconcile。
//
// 【Operator 模式核心】Controller 是 Operator 的"大脑"：
//   - K8s 只提供 CRD 定义和 API Server（不提供调和逻辑）
//   - Controller 自己写（reconcile loop），实现"期望状态 → 实际状态"的拉齐
//
// 参数：
//
//	ctx       → 生命周期控制（收到信号后退出循环）
//	c         → K8s Client（clientset + dynamic）
//	namespace → 调和范围（只扫描此命名空间的 CRD）
func RunController(ctx context.Context, c *Client, namespace string) {
	interval := 5 * time.Second // 调和间隔（生产可用 watch/informer 替代 ticker 轮询）
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	log.Printf("controller started (tick=%v, namespace=%s)", interval, namespace)

	for {
		select {
		case <-ctx.Done(): // 收到取消信号（如 SIGTERM）
			log.Println("controller stopped")
			return
		case <-ticker.C: // 每隔 5 秒触发一次调和
			reconcile(ctx, c, namespace)
		}
	}
}

// reconcile 单次调和：扫描所有 Task CRD，确保底层 Job 存在且状态同步
// 这是 Operator 模式的"level-triggered"实现：不依赖事件序列，
// 每次 reconcile 看当前状态，把期望（spec）和实际（status）拉齐。
func reconcile(ctx context.Context, c *Client, namespace string) {
	// 顶层 recover：控制器在独立 goroutine 的 for 循环里执行，panic 会终止整个进程
	defer func() {
		if r := recover(); r != nil {
			log.Printf("controller reconcile panic recovered: %v", r)
		}
	}()

	// ① 扫描所有 Task CRD（ListCRDs 按 label 过滤平台下发的 CRD）
	crds, err := c.ListCRDs(ctx, namespace)
	if err != nil {
		log.Printf("controller: list crds: %v", err)
		return
	}

	// 一次性列出 Job，避免每个 Task CRD 各调一次 ListJobs（N+1 API 调用）
	jobsByName := map[string]JobStatus{}
	if jobs, err := c.ListJobs(ctx, namespace); err != nil {
		log.Printf("controller: list jobs (fallback per-task): %v", err)
	} else {
		for _, j := range jobs {
			jobsByName[j.JobName] = j
		}
	}

	// ② 逐个调和（ensureJob + syncStatus）
	for i := range crds {
		task := &crds[i]
		// ensureJob：确保底层 Job 存在（幂等：Job 已存在则跳过）
		if err := ensureJob(ctx, c, namespace, task); err != nil {
			log.Printf("controller: ensure job %s: %v", task.Name, err)
			continue // 单条失败不阻塞其他 CRD
		}
		// syncStatus：读 Job 状态 → 回写 CRD status（使用批量快照查表）
		if err := syncStatus(ctx, c, namespace, task, jobsByName); err != nil {
			log.Printf("controller: sync status %s: %v", task.Name, err)
			continue
		}
	}
}

// ensureJob 确保 Task CRD 对应的底层 K8s Job 存在且 spec 一致
// 参数：ctx/namespace/task → 寻址参数 + Task CRD
// 返回：error
//
// 【幂等设计】Job 已存在且名匹配 → 跳过；不存在 → 根据 CRD spec 创建。
// 这是 Operator 模式的核心：reconcile 可重复执行，不会重复创建 Job。
func ensureJob(ctx context.Context, c *Client, namespace string, task *Task) error {
	jobName := jobNameFor(task.Labels[labelTaskID]) // 从 label 反查 task.id

	// Job 已存在且 Job 名匹配 → 无需操作（幂等）
	if exists, err := c.jobExists(ctx, namespace, jobName); err == nil && exists {
		return nil
	}

	// Job 不存在 → 根据 CRD spec 创建底层 Job
	spec := &task.Spec
	jobName, err := c.submitJobFromSpec(ctx, namespace, task.Labels[labelTaskID], spec, task.Name, string(task.UID))
	if err != nil {
		return err
	}

	// 回写 CRD status：记录底层 Job 名（下次 syncStatus 据此读 Job 状态）
	_ = c.UpdateCRDStatus(ctx, namespace, task.Name, &TaskStatus{
		Phase:   "Running", // Job 创建成功 → Running
		JobName: jobName,   // 关联底层 Job 名
	})
	return nil
}

// syncStatus 读取底层 Job 的实际状态，回写到 CRD status
// 参数：ctx/namespace/task → 寻址参数 + Task CRD
// 返回：error
//
// 【状态映射】Job status → CRD phase：
//
//	Job.Succeeded > 0 → CRD phase = "Succeeded"
//	Job.Failed > 0     → CRD phase = "Failed"
//	Job.Active > 0     → CRD phase = "Running"
//	否则                → CRD phase = "Pending"
func syncStatus(ctx context.Context, c *Client, namespace string, task *Task, jobsByName map[string]JobStatus) error {
	jobName := task.Status.JobName
	if jobName == "" {
		return nil // Job 还没创建（ensureJob 刚跑，下次再同步）
	}

	// 从本轮批量快照查找对应 Job（避免每任务一次 ListJobs）
	found, ok := jobsByName[jobName]
	if !ok {
		return nil // Job 还没被 K8s 调度器创建（刚 Create，Pod 还没起来）
	}

	// 根据 Job 状态映射 CRD phase
	var phase string
	switch {
	case found.Succeeded > 0: // Job 完成（至少一个 Pod 成功退出）
		phase = "Succeeded"
	case found.TimedOut: // Job 超时终止（ActiveDeadlineSeconds）
		phase = "TimedOut"
	case found.Failed > 0: // Job 失败（失败 Pod 数达 backoffLimit）
		phase = "Failed"
	case found.Active > 0: // Job 运行中（有 Pod 在跑）
		phase = "Running"
	default:
		phase = "Pending" // Job 已创建但 Pod 还没调度
	}

	// 只在 phase 变化时回写（减少 API 调用：status 没变就不写）
	if task.Status.Phase == phase {
		return nil
	}

	// 回写 CRD status（phase 变化 → 通知 Reconcile Loop 同步 PG）
	return c.UpdateCRDStatus(ctx, namespace, task.Name, &TaskStatus{
		Phase:   phase,
		JobName: jobName,
	})
}

// submitJobFromSpec 根据 Task CRD spec 创建底层 K8s Job
// 参数：ctx/namespace/taskID → 寻址参数；spec → Task CRD 的 spec
// 返回：(string, error) → Job 名或错误
//
// 【三层关系】Task CRD（平台语义）→ batchv1.Job（K8s 执行）→ Pod（容器运行）
// Controller 负责 CRD → Job 的翻译（spec → JobSpec）
func (c *Client) submitJobFromSpec(ctx context.Context, namespace string, taskID string, spec *TaskSpec, crdName string, crdUID string) (string, error) {
	return c.SubmitTask(ctx, namespace, taskID,
		spec.Image, spec.Entrypoint, spec.Command, spec.WorkingDir, spec.Env,
		spec.TimeoutSeconds, spec.BackoffLimit,
		spec.Spot, spec.Resources, crdName, crdUID)
}
