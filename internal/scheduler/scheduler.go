// Package scheduler 实现任务调度循环：ticker 驱动，轮询 PG 中的 Queued/Blocked 任务。
// 设计要点：
//   - Queued：尝试 AcquireSlot，成功则 Transition Queued→Running
//   - Blocked：检查依赖，满足后推进到 Queued（有并发限制）或 Running（无限制）
//   - Simulator（学习用）：Running 且 updated_at 超时 → Complete Succeeded(90%)/Failed(10%)
//   - K8s 事件驱动由 main.go 的 Controller/Reconcile loop 补充；本 ticker 为单机降级模式
package scheduler // scheduler 层：调度核心，不感知 HTTP/K8s，只调 store

import (
	"context"       // 上下文（取消信号）
	"encoding/json" // cron task_spec 反序列化
	"fmt"           // 错误包装 + ID 生成
	"log"           // 调度日志
	"math/rand"     // 模拟器：随机成功/失败
	"net/http"      // HTTP sensor 探测
	"sort"          // Queued 任务按 priority 排序（高优先准入）
	"time"          // ticker 间隔 + 超时判断

	"base/internal/config"       // 配置（TickInterval / ConcurrencyLimits / Simulate）
	cronpkg "base/internal/cron" // cron 表达式匹配（第一梯队-1，避免与函数名冲突）
	"base/internal/model"        // 领域模型（Phase）
	"base/internal/store"        // 仓储接口
	"base/internal/types"        // TaskSpec（cron task_spec 解析）
	"base/internal/util"         // 退避时长统一计算
)

// Enqueuer 调度器依赖的入队能力（由 redis 队列实现；nil 时由 dispatch 侧 DB 兜底扫描接管）。
type Enqueuer interface {
	Push(ctx context.Context, taskID string) error
}

// Run 启动调度循环：在独立 goroutine 中运行，直到 ctx 取消。
// q 为可选队列：Cron/Sensor 触发的任务创建后立即入队，避免永远停在 Pending（审计 P1-3）。
func Run(ctx context.Context, cfg *config.Config, st store.Store, q ...Enqueuer) {
	var enq Enqueuer
	if len(q) > 0 {
		enq = q[0]
	}
	interval := time.Duration(cfg.Scheduler.TickInterval) * time.Millisecond
	if interval <= 0 {
		interval = 500 * time.Millisecond // 默认 500ms
	}
	ticker := time.NewTicker(interval) // 定时器：每隔 interval 触发一次 ticker.C
	defer ticker.Stop()                // 主函数返回时停止定时器（防泄漏）
	log.Printf("scheduler started (tick=%v)", interval)

	// 主循环：select 多路等待（ctx 取消 或 ticker 触发）
	for {
		select {
		case <-ctx.Done(): // 收到取消信号（SIGTERM/超时）
			log.Println("scheduler stopped")
			return
		case <-ticker.C: // 每隔 interval 触发一次
			tick(ctx, cfg, st, enq)
		}
	}
}

// sortByPriority 按 priority 降序、同优先级按创建时间升序（先到先得）排序，保证高优任务先获名额。
func sortByPriority(tasks []*model.Task) {
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].Priority != tasks[j].Priority {
			return tasks[i].Priority > tasks[j].Priority
		}
		return tasks[i].CreatedAt.Before(tasks[j].CreatedAt)
	})
}

// listAllByPhase 分页拉取某状态任务（最多 max 条）并按优先级全局排序。
// 修复 P1-12：原实现只取第一页 100 条再页内排序，高优任务可能因分页截断被低优任务阻塞（饥饿）。
func listAllByPhase(ctx context.Context, st store.Store, phase string, max int) []*model.Task {
	const pageSize = 200
	if max <= 0 {
		max = 1000
	}
	out := make([]*model.Task, 0, pageSize)
	for offset := 0; len(out) < max; offset += pageSize {
		rows, err := st.List(ctx, phase, pageSize, offset)
		if err != nil {
			log.Printf("scheduler: list %s offset=%d: %v", phase, offset, err)
			break
		}
		out = append(out, rows...)
		if len(rows) < pageSize {
			break
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	sortByPriority(out)
	return out
}

// pushWake 准入/唤醒成功后立即入队（入队失败不阻塞调度，dispatch 兜底扫描 10s 内补齐）。
func pushWake(ctx context.Context, q Enqueuer, taskID string) {
	if q == nil {
		return
	}
	if err := q.Push(ctx, taskID); err != nil {
		log.Printf("scheduler: enqueue %s failed (dispatch fallback will recover): %v", taskID, err)
	}
}

// tick 单次调度：依次处理 Cron → Gang → Queued → Blocked → Simulator → 终态清理 → 重试退避 → 抢占 → 弹性伸缩。
// 设计：每一步独立执行，单步失败不影响其他步骤（best-effort 调度）。
// 参数：ctx → 上下文；cfg → 配置；st → 仓储接口
func tick(ctx context.Context, cfg *config.Config, st store.Store, q Enqueuer) {
	// 顶层 recover：tick 在独立 goroutine 的 for 循环里执行，任一步骤 panic
	// 都会终止整个进程（Go 语义），单步失败必须只记日志不杀进程。
	defer func() {
		if r := recover(); r != nil {
			log.Printf("scheduler tick panic recovered: %v", r)
		}
	}()

	// ⓪ Cron 定时任务触发（第一梯队-1，对标 Argo Workflows CronWorkflows）
	// 到点自动创建任务，cronEnabled=false 时跳过
	checkCron(ctx, cfg, st, q)
	// ⓪b Sensor 外部事件触发（第二梯队-9，对标 Argo Sensors）
	// HTTP sensor 轮询 source URL，2xx 视为就绪后触发任务
	checkSensors(ctx, cfg, st, q)
	// ① Gang Scheduling：全有或全无（第二梯队-6，对标 Volcano Gang Scheduling）
	// gangSize > 1 的任务必须同时拿到所有名额才放行，否则全等
	wakeGang(ctx, cfg, st, q)
	// ② Blocked 任务：检查依赖是否满足（CheckDeps）
	// 依赖满足 → Queued（有并发限制）或 Running（无限制），并立即入队唤醒派发
	wakeBlocked(ctx, cfg, st, q)
	// ③ Queued 任务：尝试获取并发名额（AcquireSlot）
	// 成功 → Transition Queued→Running；失败 → 保持 Queued 等下个 tick
	wakeQueued(ctx, cfg, st, q)
	// ④ Simulator：模拟执行（学习/无集群演示用）
	// K8s 事件驱动接入后此步由 Controller 替代
	if cfg.Scheduler.Simulate {
		wakePending(ctx, st, q)
		simulate(ctx, cfg, st)
	}
	// ⑤ 终态任务自动清理（对标 K8s TTLSecondsAfterFinished）
	// terminal_at < now - TTL 的任务从 PG 删除，task_event 保留（审计追溯）
	cleanupTerminal(ctx, cfg, st)
	// ⑥ Failed 任务重试退避（对标 K8s BackoffLimit + 指数退避）
	// 退避到期后重置为 Pending 重新调度
	retryBackoff(ctx, cfg, st)
	// ⑦ 优先级抢占：高优任务无名额时抢占低优（第二梯队-7，对标 Kueue Preemption）
	// 高优 Queued 任务等待 >30s 后抢占同分组低优 Running 任务
	preempt(ctx, cfg, st)
	// ⑧ 弹性伸缩：根据队列深度动态调整 worker 副本（第三梯队-13，对标 K8s HPA）
	elasticScale(ctx, cfg, st)
}

// checkCron 检查到期定时任务，到点自动创建任务（第一梯队-1，对标 Argo Workflows CronWorkflows）。
// 流程：ListDueCronJobs → cronMatch 表达式匹配 → fireCronJob 创建任务 → UpdateCronJobLastRun。
// 参数：ctx → 上下文；cfg → 配置（CronEnabled=false 时跳过）；st → 仓储接口
func checkCron(ctx context.Context, cfg *config.Config, st store.Store, q Enqueuer) {
	// 配置开关：cronEnabled=false 时完全跳过（降级为手动触发）
	if !cfg.Scheduler.CronEnabled {
		return
	}
	// 列出到期的 cron 任务（ListDueCronJobs 返回 enabled 且 last_run 不在当前周期的任务）
	jobs, err := st.ListDueCronJobs(ctx)
	if err != nil {
		log.Printf("scheduler: list due cron: %v", err)
		return
	}
	now := time.Now()
	for _, j := range jobs {
		// 类型断言：store 返回 any，需断言为具体类型 CronJobRow
		r, ok := j.(store.CronJobRow)
		if !ok {
			continue
		}
		// 匹配 cron 表达式（如 "0 */5 * * *" 每 5 分钟）
		matched, err := cronMatch(r.Expression, now)
		if err != nil || !matched {
			continue
		}
		// 解析 task_spec 并创建任务（best-effort，失败不阻塞其他 cron）
		if err := fireCronJob(ctx, st, q, r); err != nil {
			log.Printf("scheduler: cron fire %s failed: %v (will retry next tick)", r.ID, err)
			continue // 触发失败不更新 last_run，下个 tick 重试
		}
		// 更新 last_run_at（防止同一周期内重复触发）
		if err := st.UpdateCronJobLastRun(ctx, r.ID); err != nil {
			log.Printf("scheduler: cron update last_run %s: %v", r.ID, err)
		}
		log.Printf("scheduler: cron fired %s (expr=%s)", r.ID, r.Expression)
	}
}

// checkSensors 检查到期 sensor，HTTP 探测 source URL 就绪后触发任务（第二梯队-9，对标 Argo Sensors）。
// 流程：ListSensors → HTTP GET source URL（2xx = 就绪）→ fireSensor 触发任务 → UpdateSensorLastCheck。
// 参数：ctx → 上下文；cfg → 配置；st → 仓储接口
func checkSensors(ctx context.Context, cfg *config.Config, st store.Store, q Enqueuer) {
	sensors, err := st.ListSensors(ctx)
	if err != nil {
		log.Printf("scheduler: list sensors: %v", err)
		return
	}
	sensorClient := util.NewSafeHTTPClient(10*time.Second, cfg.Gateway.AllowPrivateEndpoints)
	for _, s := range sensors {
		r, ok := s.(store.SensorRow)
		if !ok {
			continue
		}
		if r.Type != "http" || r.Source == "" {
			continue // 非 HTTP sensor 或无 URL，跳过
		}
		// 探测间隔：从未检查过直接探测；否则间隔 30s
		if r.LastCheck.Valid && now().Sub(r.LastCheck.Time) < 30*time.Second {
			continue
		}
		// 真实 HTTP 探测：GET source URL，2xx 视为就绪
		probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, r.Source, nil)
		if err != nil {
			cancel()
			log.Printf("scheduler: sensor %s probe request build: %v", r.ID, err)
			continue
		}
		resp, err := sensorClient.Do(req)
		if err != nil {
			cancel()
			log.Printf("scheduler: sensor %s probe %s: %v", r.ID, r.Source, err)
			continue // 探测失败，不触发任务
		}
		resp.Body.Close()
		cancel()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			log.Printf("scheduler: sensor %s probe %s: HTTP %d (not ready)", r.ID, r.Source, resp.StatusCode)
			continue // 非 2xx，不触发
		}
		// 探测成功：触发任务
		if err := fireSensor(ctx, st, q, r); err != nil {
			log.Printf("scheduler: sensor %s fire: %v", r.ID, err)
		} else {
			log.Printf("scheduler: sensor %s fired (probe %s → HTTP %d)", r.ID, r.Source, resp.StatusCode)
		}
		_ = st.UpdateSensorLastCheck(ctx, r.ID)
	}
}

// enqueueTriggeredTask 统一处理 Cron/Sensor 触发任务：落库（初始态随 INSERT 原子计算）→ 入队。
// 修复审计 P1-3：此前只 st.Submit，任务永远停在 Pending（没有 HTTP handler 做 SetInitialPhase + Queue.Push）。
func enqueueTriggeredTask(ctx context.Context, st store.Store, q Enqueuer, t *model.Task) error {
	if _, err := st.Submit(ctx, t); err != nil {
		return err
	}
	if q != nil {
		if err := q.Push(ctx, t.ID); err != nil {
			// 入队失败不视为触发失败：任务已在库中（Queued/Pending），dispatch 兜底扫描会补发
			log.Printf("scheduler: enqueue %s failed (dispatch fallback will recover): %v", t.ID, err)
		}
	}
	return nil
}

// fireSensor 解析 sensor task_spec 并创建任务。
// 参数：ctx → 上下文；st → 仓储接口；q → 可选队列；r → SensorRow（sensor 记录）
// 返回：error（task_spec 解析失败或 Submit 失败）
func fireSensor(ctx context.Context, st store.Store, q Enqueuer, r store.SensorRow) error {
	// task_spec 是 JSONB，解析为 TaskSpec 结构体
	var spec types.TaskSpec
	if err := json.Unmarshal(r.TaskSpec, &spec); err != nil {
		return fmt.Errorf("parse sensor task_spec: %w", err)
	}
	// 生成任务 ID：sensor-<sensorId>-<unix时间戳>（保证唯一）
	taskID := fmt.Sprintf("sensor-%s-%d", r.ID, now().Unix())
	t := &model.Task{
		ID: taskID, Name: spec.Name, Image: spec.Image, Entrypoint: spec.Entrypoint, Command: spec.Command,
		WorkingDir: spec.WorkingDir, Env: spec.Env,
		TimeoutSeconds: spec.TimeoutSeconds, BackoffLimit: spec.BackoffLimit,
		ConcurrencyGroup: spec.ConcurrencyGroup, QueueID: spec.QueueID, Priority: spec.Priority,
		Spot: spec.Spot, CallbackURL: spec.CallbackURL,
		Labels: spec.Labels, Phase: model.PhasePending, // 初始态：Pending
	}
	return enqueueTriggeredTask(ctx, st, q, t)
}

// cronMatch 匹配 cron 表达式（委托给 internal/cron 包）。
// 参数：expr → cron 表达式（如 "0 */5 * * *"）；t → 当前时间
// 返回：(bool, error) → 是否匹配 / 表达式语法错误
func cronMatch(expr string, t time.Time) (bool, error) {
	return cronpkg.Match(expr, t)
}

// fireCronJob 解析 cron task_spec 并创建任务（落库 + 初始态路由 + 入队）。
// 参数：ctx → 上下文；st → 仓储接口；q → 可选队列；r → CronJobRow（cron 任务记录）
// 返回：error（task_spec 解析失败或 Submit 失败）
func fireCronJob(ctx context.Context, st store.Store, q Enqueuer, r store.CronJobRow) error {
	// task_spec 是 JSONB，解析为 TaskSpec 结构体
	var spec types.TaskSpec
	if err := json.Unmarshal(r.TaskSpec, &spec); err != nil {
		return fmt.Errorf("parse cron task_spec: %w", err)
	}
	// 生成任务 ID：cron-<cronJobId>-<unix时间戳>（保证唯一且可追溯来源）
	taskID := fmt.Sprintf("cron-%s-%d", r.ID, now().Unix())
	t := &model.Task{
		ID: taskID, Name: spec.Name, Image: spec.Image, Entrypoint: spec.Entrypoint, Command: spec.Command,
		WorkingDir: spec.WorkingDir, Env: spec.Env,
		TimeoutSeconds: spec.TimeoutSeconds, BackoffLimit: spec.BackoffLimit,
		ConcurrencyGroup: spec.ConcurrencyGroup, QueueID: spec.QueueID, Priority: spec.Priority,
		Spot: spec.Spot, CallbackURL: spec.CallbackURL,
		Labels: spec.Labels, Phase: model.PhasePending,
	}
	return enqueueTriggeredTask(ctx, st, q, t)
}

// now 返回当前时间（测试时可替换为固定值，便于断言）
func now() time.Time { return time.Now() }

// wakeGang Gang Scheduling：全有或全无（第二梯队-6，对标 Volcano Gang Scheduling）。
// gangSize > 1 的任务必须同时拿到所有名额才放行，否则全等（防止部分任务卡死）。
// 参数：ctx → 上下文；cfg → 配置；st → 仓储接口
func wakeGang(ctx context.Context, cfg *config.Config, st store.Store, q Enqueuer) {
	// 全局分页拉取 Queued 并按优先级排序（避免固定 LIMIT 100 造成跨页饥饿）
	tasks := listAllByPhase(ctx, st, string(model.PhaseQueued), 1000)
	for _, t := range tasks {
		if t.GangSize <= 1 {
			continue // 非 Gang 任务，跳过（普通任务由 wakeQueued 处理）
		}
		// Gang 任务用 gangSize 作为所需名额数（全有或全无）。
		// AcquireSlot(group, limit, count)：一次拿全 gangSize 席，否则全等。
		gangLimit := 100 // 分组上限默认（无配置时）
		if l, ok := cfg.Scheduler.ConcurrencyLimits[t.ConcurrencyGroup]; ok && l > 0 {
			gangLimit = l
		}
		// GangSize > gangLimit：名额永远不够，跳过（否则 AcquireSlot 内部 cap 到 limit
		// 只拿到部分名额却转 Running，Complete 时按 GangSize 释放超出计数 → 信号量永久泄漏）
		if t.GangSize > gangLimit {
			continue
		}
		ok, err := st.AcquireSlot(ctx, t.ConcurrencyGroup, gangLimit, t.GangSize)
		if err != nil || !ok {
			continue // 名额不够，下个 tick 再试（保持 Queued）
		}
		// 拿到全部名额：Transition Queued→Running
		if err := st.Transition(ctx, t.ID, model.PhaseQueued, model.PhaseRunning, "gang slot acquired"); err != nil {
			// 转移失败：释放刚拿到的名额（防名额泄漏，按 gangSize 释放）
			_ = st.ReleaseSlot(ctx, t.ConcurrencyGroup, t.GangSize)
			continue
		}
		pushWake(ctx, q, t.ID)
	}
}

// preempt 优先级抢占：高优任务无名额时抢占低优 Running 任务（第二梯队-7，对标 Kueue Preemption）。
// 规则：高优 Queued 任务等待超时（>30s）后，找同分组低优 Running 任务抢占（取消低优 → 高优获名额）。
// 参数：ctx → 上下文；cfg → 配置；st → 仓储接口
func preempt(ctx context.Context, cfg *config.Config, st store.Store) {
	// 全局分页拉取 Queued 任务并按优先级排序，找出真正最高优任务
	tasks := listAllByPhase(ctx, st, string(model.PhaseQueued), 1000)
	if len(tasks) == 0 {
		return
	}
	// 找最高优先级任务（priority 大的先获名额）
	highest := tasks[0]
	for _, t := range tasks {
		if t.Priority > highest.Priority {
			highest = t
		}
	}
	// 等待超时检查（>30s 才抢占，避免频繁抢占造成抖动）
	if now().Sub(highest.UpdatedAt) < 30*time.Second {
		return
	}
	// 尝试获取名额（先试正常获取，拿不到再抢占）
	limit := 100 // 默认上限（无分组配置时）
	if l, ok := cfg.Scheduler.ConcurrencyLimits[highest.ConcurrencyGroup]; ok && l > 0 {
		limit = l // 用配置的分组上限
	}
	// 注意：不能在此试探性 AcquireSlot——AcquireSlot 是真实占用名额（UPDATE running+1），
	// 拿了不 Transition/Release 就是每 tick 泄漏 1 个名额，最终整组死锁。
	// 名额由 wakeQueued 在 Queued→Running 时正常获取；抢占只负责取消低优任务释放名额。
	_ = limit // limit 用于日志（保留引用避免 unused 编译错误）
	// 没拿到名额：找同分组低优 Running 任务抢占
	running, err := st.List(ctx, string(model.PhaseRunning), 100, 0)
	if err != nil {
		return
	}
	for _, r := range running {
		if r.ConcurrencyGroup != highest.ConcurrencyGroup {
			continue // 只抢占同分组任务（跨组抢占无意义）
		}
		if r.Priority >= highest.Priority {
			continue // 不抢占同等或更高优先级的
		}
		// 抢占低优任务：RequestCancel → 调度器收尾（释放名额 → 高优获名额）
		if err := st.RequestCancel(ctx, r.ID); err == nil {
			log.Printf("scheduler: preempted %s (priority %d) for %s (priority %d)",
				r.ID, r.Priority, highest.ID, highest.Priority)
			return // 抢占一个就够了（名额释放后下个 tick 高优获名额）
		}
	}
}

// wakeQueued 扫描 Queued 任务，逐个尝试 AcquireSlot。
// 成功 → Transition Queued→Running；失败 → 保持 Queued 等下个 tick。
// 参数：ctx → 上下文；cfg → 配置（ConcurrencyLimits）；st → 仓储接口
func wakeQueued(ctx context.Context, cfg *config.Config, st store.Store, q Enqueuer) {
	// 全局分页拉取 Queued 并按 priority 降序处理（高优先级先获名额）
	tasks := listAllByPhase(ctx, st, string(model.PhaseQueued), 1000)
	for _, t := range tasks {
		if t.GangSize > 1 {
			continue // Gang 任务由 wakeGang 按 GangSize 全有或全无处理，此处只占 1 席会破坏语义
		}
		limit := 100 // 默认上限（无分组配置时）
		if l, ok := cfg.Scheduler.ConcurrencyLimits[t.ConcurrencyGroup]; ok && l > 0 {
			limit = l // 用配置的分组上限
		}
		// AcquireSlot：尝试占用 1 个并发名额
		ok, err := st.AcquireSlot(ctx, t.ConcurrencyGroup, limit, 1)
		if err != nil {
			log.Printf("scheduler: acquire slot %s: %v", t.ID, err)
			continue
		}
		if !ok {
			continue // 名额满，下个 tick 再试
		}
		// 拿到名额：Transition Queued→Running
		if err := st.Transition(ctx, t.ID, model.PhaseQueued, model.PhaseRunning, "slot acquired"); err != nil {
			// 转移失败（可能已被并发改走）：释放刚拿到的名额（防泄漏）
			_ = st.ReleaseSlot(ctx, t.ConcurrencyGroup, 1)
			log.Printf("scheduler: transition queued→running %s: %v", t.ID, err)
			continue
		}
		pushWake(ctx, q, t.ID)
	}
}

// wakeBlocked 扫描 Blocked 任务，逐个检查依赖。
// 依赖满足 → Queued（有并发限制）或 Running（无限制）。
// 参数：ctx → 上下文；cfg → 配置；st → 仓储接口
func wakeBlocked(ctx context.Context, cfg *config.Config, st store.Store, q Enqueuer) {
	tasks := listAllByPhase(ctx, st, string(model.PhaseBlocked), 1000)
	for _, t := range tasks {
		// CheckDeps：检查 depends_on 是否全部 Succeeded
		allMet, err := st.CheckDeps(ctx, t.ID)
		if err != nil || !allMet {
			continue // 依赖还没全满足
		}
		// 依赖满足：尝试推进
		if t.ConcurrencyGroup != "" {
			// 有并发限制：先进 Queued 等名额（再由 wakeQueued 处理）
			if err := st.Transition(ctx, t.ID, model.PhaseBlocked, model.PhaseQueued, "deps satisfied"); err != nil {
				log.Printf("scheduler: transition blocked→queued %s: %v", t.ID, err)
				continue
			}
			pushWake(ctx, q, t.ID)
		} else {
			// 无并发限制：直接 Running（跳过 Queued）
			if err := st.Transition(ctx, t.ID, model.PhaseBlocked, model.PhaseRunning, "deps satisfied"); err != nil {
				log.Printf("scheduler: transition blocked→running %s: %v", t.ID, err)
				continue
			}
			pushWake(ctx, q, t.ID)
		}
	}
}

// wakePending 模拟模式：将无并发分组的 Pending 任务推进 Running 并通知派发/模拟器。
// 无集群且 SCHEduLER_SIMULATE=true 时补齐 Pending→Running，否则任务会永久停在 Pending（P1-03）。
func wakePending(ctx context.Context, st store.Store, q Enqueuer) {
	tasks := listAllByPhase(ctx, st, string(model.PhasePending), 200)
	for _, t := range tasks {
		if t.JobName != "" {
			continue // 已下发 CRD，由对账循环推进
		}
		if t.ConcurrencyGroup != "" {
			continue // 有并发分组应由 wakeBlocked/wakeQueued 准入
		}
		if err := st.Transition(ctx, t.ID, model.PhasePending, model.PhaseRunning, "simulate: pending admitted"); err != nil {
			log.Printf("scheduler: transition pending→running %s: %v", t.ID, err)
			continue
		}
		pushWake(ctx, q, t.ID)
	}
}

// simulate 模拟 Running 任务完成（学习用，阶段 2 换成 K8s 事件驱动）。
// 规则：updated_at < now - 2s 的 Running 任务，按 90% 成功 / 10% 失败完成。
// 参数：ctx → 上下文；cfg → 配置（Simulate=true 才执行）；st → 仓储接口
func simulate(ctx context.Context, cfg *config.Config, st store.Store) {
	tasks, err := st.List(ctx, string(model.PhaseRunning), 100, 0)
	if err != nil {
		log.Printf("scheduler: list running: %v", err)
		return
	}
	now := time.Now()
	for _, t := range tasks {
		if now.Sub(t.UpdatedAt) < 2*time.Second {
			continue // 还在执行中（至少跑 2s 才模拟完成）
		}
		// 模拟完成：90% 成功，10% 失败（rand.Float64() < 0.1 为失败）
		to := model.PhaseSucceeded
		msg := "simulated success"
		if rand.Float64() < 0.1 {
			to = model.PhaseFailed
			msg = "simulated failure"
		}
		if err := st.Complete(ctx, t.ID, to, msg); err != nil {
			log.Printf("scheduler: complete %s: %v", t.ID, err)
		}
	}
}

// cleanupTerminal 清理终态超时任务（对标 K8s TTLSecondsAfterFinished）。
// terminal_at < now - TTL 的任务从 PG 删除，task_event 保留（审计追溯）。
// 参数：ctx → 上下文；cfg → 配置（TerminalTTLHours）；st → 仓储接口
func cleanupTerminal(ctx context.Context, cfg *config.Config, st store.Store) {
	ttl := cfg.Scheduler.TerminalTTLHours
	if ttl <= 0 {
		ttl = 24 // 默认 24h
	}
	n, err := st.CleanupTerminal(ctx, ttl)
	if err != nil {
		log.Printf("scheduler: cleanup terminal: %v", err)
		return
	}
	if n > 0 {
		log.Printf("scheduler: cleaned up %d terminal tasks (TTL=%dh)", n, ttl)
	}
}

// retryBackoff Failed 任务重试退避（对标 K8s BackoffLimit + 指数退避）。
// 规则：Failed 且 updated_at < now - 2^attempt 秒 → RetryFailed 重置为 Pending。
// attempt=1 失败后 2s 重试；attempt=2 失败后 4s 重试；attempt=3 失败后 8s 重试...
// 参数：ctx → 上下文；cfg → 配置；st → 仓储接口
func retryBackoff(ctx context.Context, cfg *config.Config, st store.Store) {
	tasks, err := st.ListFailed(ctx, 100)
	if err != nil {
		log.Printf("scheduler: list failed: %v", err)
		return
	}
	now := time.Now()
	for _, t := range tasks {
		// K8s 托管任务（有 job_name）由派发 worker 统一做退避重试（需清理旧 CRD/Job）
		if t.JobName != "" {
			continue
		}
		// 达到 BackoffLimit 后不再重试
		if int(t.Attempt) > int(t.BackoffLimit) {
			continue
		}
		// 指数退避：2^attempt 秒
		backoff := util.Backoff(int(t.Attempt))
		if now.Sub(t.UpdatedAt) < backoff {
			continue // 还没到退避时间
		}
		// 退避到期：重置为 Pending 重新调度
		if err := st.RetryFailed(ctx, t.ID); err != nil {
			log.Printf("scheduler: retry failed %s: %v", t.ID, err)
		} else {
			log.Printf("scheduler: retrying %s after %v backoff (attempt was %d)", t.ID, backoff, t.Attempt)
		}
	}
}

// elasticScale 弹性伸缩：队列深度超阈值时建议扩容，低于阈值时建议缩容（第三梯队-13，对标 K8s HPA）。
// 统计 Queued+Pending 积压量：> scaleUpThreshold 建议扩容；< scaleDownThreshold 建议缩容。
// 实际 K8s HPA 调用由 main.go 的弹性伸缩 goroutine 执行（scheduler 不持有 K8s client）。
// 参数：ctx → 上下文；cfg → 配置（ElasticScaling）；st → 仓储接口
func elasticScale(ctx context.Context, cfg *config.Config, st store.Store) {
	es := cfg.Scheduler.ElasticScaling
	if !es.Enabled {
		return
	}
	// 统计积压量：Queued + Pending 任务总数（limit=200 足够采样）
	queued, err := st.List(ctx, string(model.PhaseQueued), 200, 0)
	if err != nil {
		log.Printf("elastic-scale: list queued: %v", err)
		return
	}
	pending, err := st.List(ctx, string(model.PhasePending), 200, 0)
	if err != nil {
		log.Printf("elastic-scale: list pending: %v", err)
		return
	}
	backlog := len(queued) + len(pending)
	// 扩容建议：积压量超过 scaleUpThreshold * maxReplicas
	if es.MaxReplicas > 0 && backlog > int(float64(es.MaxReplicas)*es.ScaleUpThreshold) {
		log.Printf("elastic-scale: backlog=%d > threshold=%d, SCALE UP recommended (maxReplicas=%d)",
			backlog, int(float64(es.MaxReplicas)*es.ScaleUpThreshold), es.MaxReplicas)
	} else if es.MinReplicas > 0 && backlog < es.MinReplicas {
		log.Printf("elastic-scale: backlog=%d < minReplicas=%d, SCALE DOWN recommended", backlog, es.MinReplicas)
	}
}
