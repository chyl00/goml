# 任务调度模块对标分析与改进方案（2026-12-28）

> 分析范围：`/home/<deploy-user>/goproject/src/base` 的 `internal/scheduler/scheduler.go`、`internal/store/task.go`，并联动检查 `internal/worker/worker.go`、`internal/k8s/job.go`、`internal/k8s/controller.go`、`internal/k8s/training_controller.go`、`internal/store/training.go`、`training/train.py`、`internal/util/backoff.go`、`internal/model/task.go`、`internal/logic/tasklogic.go`
> 对标：Argo Workflows（main）、Kubeflow Training Operator（v1.9.0；`github.com/kubeflow/training-operator` 当前 301 重定向到 `kubeflow/trainer`，路径以 v1.9.0 tag 为准）、AWS Batch（闭源托管服务，参考 `aws/aws-sdk-go-v2/service/batch` 公开 API 模型与官方概念）、Ray（master）
> 说明：本次为只读源码分析，未修改任何文件；行号以当前工作区源码为准。

---

## 0. 总体判断

当前任务调度模块是一个**功能点比较全的单进程调度原型**：已有任务优先级排序、多依赖（成功路径可形成菱形依赖）、按并发组做 PG + Redis 名额控制、Gang 名额预留、基础抢占、Cron/Sensor 触发、指数退避重试（`2^attempt` 秒）、终态 TTL 清理、训练 Spot + S3 Checkpoint 续训脚本。

但它距离生产级分布式调度器仍有本质差距：

1. **调度器没有主从/租约/ack 机制**：`scheduler.Run` 在每个 server 进程里直接起 500ms ticker；Redis 队列 `BRPOP` 出队即删，无 in-flight/lease/DLQ；多副本会同时扫描、同时抢占、同时推进状态，单副本崩溃可能丢派发消息。
2. **真实 K8s 执行链路没有接上 `WakeDependents`**：`WakeDependents` 只在 `store.Complete`（仅 scheduler 的 `simulate` 调用）里触发；真实任务完成走 `worker.reconcileOne → st.Transition`，不会调用 `WakeDependents`。下游唤醒实际依赖 500ms 的 `wakeBlocked` 全量轮询；取消/失败更不会唤醒或传播。
3. **Gang Scheduling 名不副实**：通用 Task 的 `gangSize` 只在 PG `concurrency_counter` 和 Redis limiter 里占 N 个名额，但 K8s 侧只创建一个单 Pod 的 `batch/v1.Job`，`submitJobFromSpec` 根本没把 `GangSize/Priority/QueueID` 传给 K8s；训练 DDP 只设置了 `SchedulerName="volcano"`，**没有创建 PodGroup**，且强制同节点 `podAffinity`，导致跨节点分布式训练无法调度。
4. **取消/失败不级联**：`RequestCancel` 只打标记，`processCancelRequests` 只处理目标任务；上游失败/取消后下游永远停留在 `Blocked`（`CheckDeps` 只认 `Succeeded`），没有 `Skipped/Failed` 传播，也没有 workflow 级取消。
5. **优先级抢占和队列是半成品**：`queue` 表（`quota`/`parent_id`）和 `task.queue_id` 在调度器中完全未使用；抢占只支持同 `concurrency_group`、等待 30s 后取消一个低优 Running 任务，victim 是 `created_at DESC` 的第一个低优任务（不是最低优先级/最低成本），被抢占任务进 `Cancelled` 不重排，且 `gangSize > limit` 时会每个 tick 持续抢占无辜任务。
6. **重试存在“双重重试”**：K8s Job 设了 `BackoffLimit = t.BackoffLimit`，平台 `retryFailedTasks` 又在 Job Failed 后按同样 `BackoffLimit` 重建整个 Job，实际 Pod 尝试次数可放大为 `(N+1)^2`；退避无 jitter、无上限、无错误分类，`TimedOut` 不重试。
7. **弹性伸缩是日志空操作**：`elasticScale` 只打印 `SCALE UP/DOWN recommended`；`ScaleDownThreshold` 与 `CooldownSeconds` 从未被使用；不存在被扩缩的 worker Deployment/HPA 对象；`minReplicas` 与队列深度直接比较，量纲错误。
8. **超时与 TTL 边界不完整**：任务超时只靠 K8s `ActiveDeadlineSeconds`，PG 对 Pending/Queued/Blocked 没有兜底超时；Cron/Sensor 触发绕过了 `TaskLogic.Submit` 的默认 600s 超时补全；`CleanupTerminal` 注释说保留 `task_event`，代码实际先删了 `task_event`，且不删除 K8s Task CRD（孤儿 CRD 残留）。

---

## 1. 七项重点检查结论速览

| # | 检查项 | 结论 | 关键代码证据 | 优先级 |
| --- | --- | --- | --- | --- |
| 1 | DAG 依赖 | **部分支持**：多依赖、多分支、菱形依赖在“全部上游成功”路径可工作；失败/取消不传播、无跳过、无单次 DAG 提交、无并行度/分支条件 | `store/task.go:115-165` 提交算 Blocked；`store/task.go:585-677` WakeDependents/CheckDeps；`scheduler.go:431-458` 500ms 轮询 `wakeBlocked`；`worker.go:980-1030` 真实完成走 `Transition` 不 wake | P0（失败/取消传播）/ P1（DAG 编排能力） |
| 2 | 优先级抢占 | **部分支持**：有任务级 priority 排序与 30s 后同分组抢占；**无队列优先级/队列 quota/fair-share**，`queue` 表与 `task.queue_id` 未参与调度；victim 不重排、无 grace、无最低优先级选择、存在 gang 无限抢占 bug | `scheduler.go:60-69` 排序；`scheduler.go:347-395` preempt；`store/task.go:1035-1102` queue CRUD；`worker.go:876-889` 仅透传 queueId | P1 |
| 3 | Gang Scheduling | **实质不完整**：通用 Task 只做名额计数，仍创建单 Pod Job；训练 DDP 只写 `SchedulerName=volcano`，无 PodGroup，且 `workers>1` 强制同节点亲和，无法多机 DDP | `scheduler.go:312-345` wakeGang；`store/task.go:396-425` AcquireSlot；`k8s/controller.go:167-171` 忽略 gang/priority/queue；`k8s/job.go:58-92` 单 Job；`k8s/training_controller.go:390-425` 同节点亲和+volcano | P0 |
| 4 | Checkpoint 恢复 | **有基础但自动恢复不闭环**：`train.py` 支持 SIGTERM 保存 S3 checkpoint 与 `RESUME` 加载；Spot 节点选择/容忍存在；但自动重试不置 `Resume=true`、无 terminationGracePeriod/preStop、无 checkpoints 运行中元数据、通用 Task 不支持 checkpoint | `training/train.py:73-82,616-641,870-930`；`worker.go:360-403,466-530`；`store/training.go:258-279` Reset 不改 resume；`k8s/training_controller.go` 无 grace/preStop | P1 |
| 5 | 弹性伸缩 | **未实现（日志空操作）**：每 tick 统计 Queued+Pending 前 200 条，仅打印建议；`ScaleDownThreshold`/`cooldownSeconds` 未使用；无 HPA/KEDA 调用与 worker 扩缩对象；无稳定窗口；`minReplicas` 与 backlog 直接比较量纲不对 | `scheduler.go:560-584` elasticScale；`config.go:177-198` ElasticScalingConfig；全仓无 HPA 调用 | P1 |
| 6 | 重试策略 | **基础指数退避，但语义有缺陷**：`2^attempt` 秒无 jitter/无上限；K8s Job BackoffLimit 与平台重试双重重试；无错误分类/可重试判断；TimedOut 不重试；无 nextRetryAt/Retry-After 通知；`RetryFailed` 后未立即入队 | `util/backoff.go:7-9`；`scheduler.go:526-558`；`worker.go:324-357`；`k8s/job.go:82-87`；`store/task.go:824-861` | P1 |
| 7 | 超时与取消 | **部分支持但无级联/无兜底**：取消只打标并清理单任务；下游依赖不级联取消；Pending/Queued/Blocked 无 PG 侧超时；Cron/Sensor 未补默认 timeout；TTL 删了 `task_event` 且不清理 Task CRD | `store/task.go:330-372`；`worker.go:937-978`；`scheduler.go:507-524`；`store/task.go:767-801`；`scheduler.go:260-305`；`tasklogic.go:52-57` | P0（级联）/ P2（TTL 细节） |

---

## 2. 差距清单（含参考代码位置、改造方案、优先级）

> 参考位置说明：Argo 路径基于 `argoproj/argo-workflows` main；Kubeflow 路径基于 `kubeflow/trainer` **v1.9.0**（Training Operator 归档代码）；AWS Batch 为托管服务，无调度器源码，给出 `aws/aws-sdk-go-v2/service/batch` 的 API 定义文件及对应设计概念；Ray 基于 `ray-project/ray` master。

| 编号 | 差距 | 优先级 | 当前代码位置与证据 | 参考项目代码位置 | 改造方案 |
| --- | --- | --- | --- | --- | --- |
| **S-01** | 调度器无 leader 选举/任务租约；队列 `BRPOP` 出队即删，无 ack/in-flight/DLQ，崩溃/多副本会丢任务或重复派发；tick 内全量扫描 | **P0** | `scheduler.go:34-55` 每进程直接起 ticker；`scheduler.go:108-152` 串行全量 scan；`queue/queue.go:52-82` LPUSH/BRPOP 无 ack；`worker.go:265-304` 每 10s `requeueStalledTasks`；`store/task.go` 无 lease/claim 字段；多副本都会执行 `preempt/elasticScale` 与派发 | Argo：`workflow/controller/operator.go`（单 controller workqueue + informer 事件驱动）、`workflow/sync/semaphore.go`；Temporal 风格的工作流状态机/重试（本项目可用 PG lease + outbox 实现）；AWS Batch：`aws-sdk-go-v2/service/batch/api_op_SubmitJob.go`（提交与队列解耦、异步状态机） | ① 新增 `scheduler_leader`/PG advisory lock（`pg_try_advisory_lock`）或 K8s Lease，仅 leader 执行 tick/preempt/elasticScale；② 建 `task_lease` 表或 Redis Streams consumer group，字段 `task_id, owner, lease_until, heartbeat_at, attempt`，派发前 `FOR UPDATE SKIP LOCKED` 认领，worker 心跳续租，超时回收并重入队，超过次数进 DLQ；③ 去掉 `BRPOP` 直接执行：队列只做唤醒，真实 claim 以 PG 租约为准（幂等去重）；④ 拆分 `worker.go:265-357` 的 DB 兜底/重试逻辑成独立 reconciler；验收：双副本压测无重复 Job、kill -9 worker 后租约过期任务自动恢复、Redis 宕机不丢 Pending 任务 |
| **S-02** | 真实 K8s 完成链路不调用 `WakeDependents`，依赖唤醒靠 500ms 全量轮询；`CheckDeps` 对每个依赖 N+1 查询；`listAllByPhase` 只取前 1000 条并按内存排序；1000 条之外的高优老任务会饥饿 | **P0** | `worker.go:980-1030` `reconcileOne` 调用 `st.Transition` 而非 `Complete`；`store/task.go:441-517` `Complete` 才调用 `WakeDependents`，全仓仅 `scheduler.go:498`（simulate）调用；`scheduler.go:431-458` wakeBlocked 500ms 轮询；`store/task.go:654-677` 依赖逐个 `Get`；`listAllByPhase` `scheduler.go:71-94` 上限 1000；`ListFiltered` `store/task.go:225` 按 `created_at DESC` | Argo：`workflow/controller/dag.go`（DAG 节点依赖状态机/表达式求值）、`pkg/apis/workflow/v1alpha1/workflow_types.go:3710-3763`（`DAGTask.Depends`/`WithItems`/`FailFast`）；Kubeflow：`pkg/controller.v1/common/job.go`（按 Job/Pod 事件 reconcile） | ① 所有终态迁移统一走一个事务函数 `finalizeTask(taskID, toPhase, reason)`：更新 phase + 写 task_event + 释放槽位 + 计算并写入下游 outbox/唤醒记录；`Transition` 与 `Complete` 合并语义；② `wakeBlocked` 改为 SQL 批量判断 `NOT EXISTS (dep NOT Succeeded)`（复用 `submitTaskTx` 的 SQL），避免 N+1；③ 新增部分索引 `task(phase, priority DESC, created_at ASC)` 与 `task(phase, queue_id, priority DESC, created_at)`，按队列+优先级分页取可调度任务，不再全量扫 1000；④ `TaskLogic.Submit` 已做依赖存在校验，但仍需要 DAG 级“单次提交拓扑/环检测”（见 S-09）；验收：真实 K8s 任务成功后下游在 1s 内入队（非等 10s 兜底），10000 条 Queued 压力下高优任务不被截断 |
| **S-03** | Gang Scheduling 非原子：通用 Task 的 `gangSize` 只占 PG/Redis 名额、不创建多 Pod；Task CRD 字段未映射到 K8s；训练 DDP 仅设置 `schedulerName=volcano` 无 PodGroup，且强制同节点亲和阻断多机多卡 | **P0** | `scheduler.go:312-345` wakeGang 只 `AcquireSlot(count=gangSize)`；`store/task.go:396-425` AcquireSlot（`count>limit` 被 cap 成 limit，可能返回成功，语义 bug）；`k8s/crd_types.go:40-68` 有 GangSize/Priority/QueueID；`k8s/controller.go:167-171` `submitJobFromSpec` 只传 image/command/timeout/backoff/spot/resources，丢弃 gang/priority/queue；`k8s/job.go:58-92` 创建单 Pod `batch/v1.Job`；`k8s/training_controller.go:390-425` 同节点 `Required` podAffinity + `SchedulerName="volcano"`，没有创建 PodGroup；`aggregateTrainingStatus` 427-485 只是失败后清理非运行 Job，不是原子调度 | Kubeflow Training Operator v1.9.0：`pkg/controller.v1/common/job.go`（PodGroup 创建/清理，`FillPodGroupSpecFunc`，Volcano 与 scheduler-plugins 两套，254-316 行）、`pkg/controller.v1/common/scheduling.go`、`pkg/controller.v1/pytorch/pytorchjob_controller.go:63,91,209-225`（GangSchedulingSetupFunc + watch PodGroup）、`pkg/controller.v1/pytorch/elastic.go`、`pkg/apis/kubeflow.org/v1/common_types.go:194-245`（`RunPolicy`/`SchedulingPolicy.MinAvailable`）；Volcano/Kueue：PodGroup + queue | ① 通用 Task：若 `gangSize>1`，改用 `JobSet`（多 Job）或 Indexed Job + 每组一个 `PodGroup`（`scheduling.volcano.sh/v1beta1`，`minMember=gangSize`、`queue`、`minTaskMember`），并设置 `SchedulerName=volcano`；`submitJobFromSpec` 增加映射 `PriorityClassName`/PodGroup/Queue；② 修复 `AcquireSlot`：`count > limit` 直接返回 `false, ErrExceedsLimit`（或改签名为不截断），避免静默少占；③ 训练：`TrainingJob` 由 `ensureTrainingWorkerGroup` 创建 PodGroup（minMember=workers，queue=project/queue），不再用“单个 Job 逐 rank 创建”；或直接改用 Kubeflow Training Operator `PyTorchJob`/JobSet CRD 由 Operator 负责；④ 移除跨节点 DDP 的强制同节点 `podAffinity`，改为 rank0 headless Service + 拓扑约束（`topologySpreadConstraints` 或 NVLink 同机可选、跨机 `maxSkew`）；⑤ `aggregateTrainingStatus` 失败清理改由 PodGroup/JobSet 控制面负责，保留当前清理作为兜底；验收：GPU 仅够 workers-1 时整组不启动（无半启动死锁），跨 2 节点 16 卡 DDP 正常调度 |
| **S-04** | 取消/失败不级联：上游失败或取消后下游永久 Blocked；`RequestCancel` 只标单任务；没有 `Skipped/Failed` 下游传播，没有 workflow 级取消 | **P0** | `model/task.go:32-49` 状态机无 Skipped/Failed 传播规则；`store/task.go:330-348` RequestCancel 只 set flag；`worker.go:937-978` processCancelRequests 只处理目标；`store/task.go:654-677` CheckDeps 只认 `Succeeded`；`store/task.go:585-652` WakeDependents 仅在 Complete 调用且只处理全成功；失败任务 `Reconcile` 走 `Transition` 不会触发下游处理 | Argo：`workflow/controller/dag.go`（DAG 节点失败/跳过/依赖表达式处理、`FailFast`）、`pkg/apis/workflow/v1alpha1/workflow_types.go:3699-3703`（`DAGTask.FailFast`）、`workflow/controller/operator.go`（shutdown/terminate 传播）；AWS Batch：`aws-sdk-go-v2/service/batch/api_op_CancelJob.go` & `api_op_TerminateJob.go`（取消单个 job；失败传播需业务/DAG 层，参考 Argo） | ① 明确依赖结果语义：新增 `trigger`（`allSucceeded` 默认、`anySucceeded`、`allCompleted`、`onFailure`、`onExit`），`CheckDeps` 返回 `(ready bool, outcome)`；② 上游终态为 Failed/Cancelled/TimedOut 时，按 trigger 将下游 `Blocked→Skipped`（新增终态）或 `Blocked→Failed(reason=upstream failed)`，逐层事务传播；③ 取消改为级联：在 `processCancelRequests`/单独 cancel API 中 BFS 遍历 `depends_on` 反向边；Blocked/Pending/Queued 直接置 `Cancelled(reason=parent cancelled)`，Running 发 `cancel_requested=true` 并由 reconcile 收尾；④ 提供 `POST /api/v1/tasks/:id/cancel?cascade=true`（默认 true）；验收：菱形 DAG 任一分支失败，下游全部在 2s 内进入 Skipped/Failed，无残留 Blocked |
| **S-05** | 优先级抢占与多队列不完整：`queue` 表/`queue_id` 未参与调度；无队列 quota/优先级/fair-share；抢占只看同 concurrency_group、victim 选择随意、不重排被抢占任务、无 grace；`gangSize>limit` 时无限抢占；`preempt` 只扫 Running 前 100 条 | **P1** | `scheduler.go:347-395` preempt：仅取最高 Queued，等待 30s，只匹配同 `ConcurrencyGroup`，`List(Running, 100, 0)`（按 `created_at DESC`）取第一个 `Priority < highest`，`RequestCancel` 后直接 return；无 `queue_id` 使用；`store/task.go:1035-1102` queue CRUD 字段 `parent_id/quota`；`worker.go:876-889` 只透传 QueueID 到 CRD；`tasklogic.go:198-220` 仅按 submitter Running 数做提交配额 | AWS Batch：`aws-sdk-go-v2/service/batch/api_op_CreateJobQueue.go`、`api_op_UpdateJobQueue.go`（JobQueue priority/state）、`api_op_SubmitJob.go`（`SchedulingPriorityOverride`/`ShareIdentifier`/`DependsOn`）、`api_op_CreateSchedulingPolicy.go`（fair-share）；Argo：`workflow/sync/semaphore.go`（并行度/信号量控制）、`workflow_types.go:1965` `Synchronization`；Ray：`python/ray/autoscaler/v2/scheduler.py`/`resource_demand_scheduler.py`（资源需求与公平） | ① `queue` 表升级为一级调度实体：`id, parent_id, weight, priority, concurrency_limit, quota, state`，支持层级队列（父队列继承/配额上限）；`Task.QueueID` 默认队列，调度准入同时校验 `ConcurrencyLimits` + 队列层级 quota + submitter quota；② 抢占算法：仅当高优任务因**同队列/父队列配额满**而不可调度时触发（排除 `gangSize > limit`、依赖未满足等不可抢占原因）；victim 按 `priority ASC, spot DESC, created_at ASC` 选最低优先级/最便宜/最新任务，且带 `gracePeriodSeconds`（先发 eviction 标记，超时后删除）；被抢占任务置 `Pending(preemptedBy=highID)` 重新排队，不置 Cancelled；一次抢占需要 N 个名额时按所需数量选 victim 集合并原子预占；③ K8s 侧映射 `PriorityClassName` 与 PodGroup `queue`；④ 指标记录 `preempted_total{queue,victim_priority}`；验收：两队列按权重轮转不饿死，高优任务等待时只抢占必要数量的最低优 victim，被抢占任务最终重跑 |
| **S-06** | 重试策略：`2^attempt` 秒无 jitter/无最大上限；K8s Job `BackoffLimit` 与平台重试叠加造成双重重试；无错误分类（超时/节点抢占/代码错误）；`TimedOut` 不重试；`RetryFailed` 未推队列/无 nextRetryAt；无 Retry-After/通知 | **P1** | `util/backoff.go:7-9` `1<<attempt` 秒；`scheduler.go:526-558` retryBackoff；`worker.go:324-357` retryFailedTasks（`attempt > BackoffLimit` 才停）；`k8s/job.go:84-86` K8s Job `BackoffLimit: &backoffLimit`；`store/task.go:803-861` ListFailed 只查 `Failed`，RetryFailed 不 push 队、不写 nextRetryAt；`worker.go:1016-1027` 仅 Failed 重试 | Argo：`workflow/controller/operator.go:1179-1274` `processNodeRetries`（`RetryStrategy`：Limit/RetryPolicy/Backoff Backoff.Duration/Factor/MaxDuration）、`pkg/apis/workflow/v1alpha1/workflow_types.go:2408-2450` `Backoff/RetryStrategy`；AWS Batch：`aws-sdk-go-v2/service/batch/types/types.go`（`RetryStrategy` + `EvaluateOnExit`）与 `api_op_SubmitJob.go`（`retryStrategy`）；Ray Train：`python/ray/train/_internal/checkpoint_manager.py`（重试与 checkpoint 协同） | ① 抽象 `RetryPolicy`：`maxAttempts`, `initialDelay`, `factor`, `maxDelay`, `jitter`（full/equal，0~20%）, `retryOn`（`5xx`, `timeout`, `spot_eviction`, `exitCodes`）, `nonRetryableExitCodes`, `budget`；② 消除双重重试：K8s Job 层 `BackoffLimit=0`（由 Pod 级失败直接交给平台 Job 级重试），或保留 K8s Pod 重试则平台不再按相同 BackoffLimit 重复重建并记录 `podRestarts` 区分；③ 失败后写 `next_retry_at`、`last_error_class`，由 scheduler 租约扫描到期任务并 Push 队（不再依赖 10s 兜底）；④ `TimedOut` 按策略决定是否重试（默认不重试但可配置 `retryOnTimeout`）；⑤ 入队/提交接口被限流时 HTTP 响应带 `Retry-After`，终态事件/Webhook 携带 `willRetry/nextRetryAt`；验收：连续失败任务退避时间带抖动、达到 maxAttempts 停止、无 `(N+1)^2` 放大；故障注入 429 时客户端收到 `Retry-After` |
| **S-07** | Checkpoint 恢复不闭环：自动重试不设置 `Resume=true`；Spot 驱逐无 terminationGracePeriodSeconds/preStop；训练运行中 checkpoint URI 不回写 PG；通用 Task 无 checkpoint 机制；checkpoint 固定按 epoch 间隔，长 epoch 中途被抢占最多丢一个 epoch | **P1** | `training/train.py:73-82` SIGTERM handler；`616-641` `find_resume_checkpoint` 需 `cfg.checkpoint.resume`；`870-930` rank0 按 interval/中断保存；`worker.go:360-403` env 注入 `RESUME`/`CHECKPOINT_S3_URI`；`worker.go:466-530` 自动重试调用 `ResetTrainingJobForAutoRetry`；`store/training.go:258-279` Reset 不改 `resume`；`k8s/training_controller.go:309-425` 无 `TerminationGracePeriodSeconds`/`PreStop`（grep 无匹配）；`store/training.go:281-299` 仅成功回填 checkpoint URI | Kubeflow Training Operator v1.9.0：`pkg/controller.v1/pytorch/pytorchjob_controller.go:429-433`（RestartPolicy 重启语义）、`pkg/controller.v1/pytorch/elastic.go`、`pkg/apis/kubeflow.org/v1/pytorch_types.go:98` `ElasticPolicy`；Ray：`python/ray/train/_internal/checkpoint_manager.py`、`python/ray/train/context.py`、`python/ray/train/_internal/session.py`；AWS Batch Spot + checkpoint 最佳实践 | ① `ResetTrainingJobForAutoRetry` 对 Spot/基础设施失败自动置 `resume=true`（可加 `auto_resume` 开关）并保留/生成 `checkpoint_s3_uri_prefix`；② `trainingPodTemplate` 设置 `TerminationGracePeriodSeconds`（如 120s，覆盖 checkpoint flush）+ `preStop`/生命周期钩子；Spot 节点通过 NTH/taint 通知触发优雅终止；③ `train.py` 增加按时间/step 的 checkpoint 触发（不只是 epoch）与原子写（tmp→rename→S3 多段上传后写 `latest.pt` 标记），确保被抢占最多丢一个小窗口；④ 运行中每次 checkpoint 保存后上报 MLflow/PG（新增 `latest_checkpoint_uri/last_checkpoint_at`），训练失败重试前可校验 checkpoint 存在；⑤ 通用 Task 提供可选 `checkpoint_uri` 契约或明确声明仅 TrainingJob 支持；⑥ 验收：模拟 Spot 驱逐（删除 Pod/节点 drain）后自动重试从最近 checkpoint 续训，epoch/step 不回退到 0 |
| **S-08** | 弹性伸缩未落地：`elasticScale` 仅日志；无 worker Deployment/HPA/KEDA；`ScaleDownThreshold`/`CooldownSeconds` 未使用；`minReplicas` 与 backlog 直接比较量纲错误；无稳定窗口/扩容速度上限；训练不支持弹性 worker | **P1** | `scheduler.go:560-584` 仅 `log.Printf("SCALE UP/DOWN recommended")`；`config.go:181-198` 有 `ScaleUpThreshold/ScaleDownThreshold/CooldownSeconds`；`config.go` 注释称 `main.go` 有弹性伸缩 goroutine，但全仓无 HPA 调用；`worker.go` 无 autoscaler；`training_controller.go` 固定 `workers`；`scheduler.go:571-577` 取前 200 条 Queued/Pending 计算 backlog | Ray：`python/ray/autoscaler/_private/autoscaler.py`（`upscaling_speed`、`idle_timeout_minutes`、up/down scaling）、`python/ray/autoscaler/_private/resource_demand_scheduler.py`、`python/ray/autoscaler/v2/scheduler.py`；Kubeflow：`pkg/controller.v1/pytorch/hpa.go`、`pkg/controller.v1/pytorch/elastic.go`、`ElasticPolicy`；AWS Batch：`api_op_UpdateJobQueue.go`（队列容量调整，托管侧自动扩缩） | ① 先把“worker 副本”变成真实 K8s 对象：将 task/worker 执行器部署为独立 Deployment（无状态消费 PG 租约队列），HPA（Prometheus Adapter 指标 `queue_depth`/`oldest_pending_age`）或 KEDA ScaledObject 按队列深度扩缩；② 调度器 `elasticScale` 只做需求计算/记录建议，不再假称已扩缩；或直接在进程内实现 `WorkerPoolScaler` 接口调用 K8s Scale 子资源；③ 正确算法：`desired = ceil(backlog / tasksPerWorker)`，`desired = clamp(desired, min, max)`；扩缩判定用当前副本数而非 `minReplicas`；使用 `CooldownSeconds`/扩容稳定窗口/缩容稳定窗口（默认 scaleDown 300s），并参考 `ScaleDownThreshold`（队列深度占比或利用率）；④ 训练弹性使用 Kubeflow `ElasticPolicy`（min/maxReplicas + RDZV）或 Ray Train 弹性；⑤ 指标/验收：突发 100 个任务 30s 内 worker 从 2 扩到 10，队列清空后冷却期内不抖动缩容，缩容时不中断运行中任务 |
| **S-09** | DAG 编排能力弱：只能提交时依赖已存在的任务 ID（上游必须先创建），不能单次声明一个完整 DAG；无环检测 API；无失败分支/条件/onExit；无 `withItems`/fan-out；无 DAG 级并行度上限；无 Artifact/输出传递与模板复用 | **P1**（失败传播已并入 S-04） | `tasklogic.go:110-124` 提交要求每个 dep 已存在且可访问（因此天然不能先提交 DAG 后提交上游；也无需环检测）；`model/task.go:57-80` 只有 `DependsOn []string`，无 `trigger/withItems/params`；`store/task.go:585-677` 全成功才唤醒；`scheduler.go` 仅全局 `ConcurrencyLimits`，无 workflow 级 `Parallelism`；无 artifact 表/字段 | Argo：`workflow/controller/dag.go`（依赖表达式/分支状态）、`pkg/apis/workflow/v1alpha1/workflow_types.go:3699-3763`（`DAGTask.Depends/WithItems/FailFast`）、`workflow/sync/semaphore.go`、`workflow/sync/mutex.go`（并行度/同步锁）、`workflow/artifacts/s3/s3.go`（Artifact 存储）、`workflow/controller/artifact_gc.go`（Artifact 清理）；Flyte 声明式任务/缓存（此项目可选）；AWS Batch：`SubmitJob.go` 的 `DependsOn` type `N_TO_N/SEQUENTIAL`（线性/扇入，能力弱于 Argo，仅作 API 参考） | ① 新增 `workflow` + `workflow_step`（或 `task_template` + `dag_edges`）声明式定义：步骤含 `id/template/params/dependsOn/trigger/withItems/retry/timeout/parallelism`；提交时先拓扑排序校验环路，再一次性创建或由 workflow controller 按 DAG 推进；② 支持 `DependsOn` 表达式（`A.Succeeded`、`A.Failed`、`A.Skipped`、`A.AnySucceeded`、`A.Exit`，`&&`/`||`）与 `FailFast`；③ 增加 `WithItems` fan-out（展开为 N 个 step/子任务，支持并发上限）与 `Parallelism`；④ 增加步骤级输入/输出参数与 Artifact URI（MinIO/S3），下游通过 `from: steps.x.outputs.y` 引用；⑤ 保留 `Task.DependsOn` 作为底层展开结果，不破坏现有 `tasks` 表；验收：单次 API 提交菱形 + 条件分支 + fan-out DAG，任一分支失败可按配置 skip 或 failFast，且能看到每个节点状态/产物 |
| **S-10** | 超时与 TTL 边界不完整：PG 侧对 Pending/Queued/Blocked 无超时兜底；Cron/Sensor 触发任务绕过 `TaskLogic.Submit` 默认 `timeoutSeconds=600`；`Task` 的 `ActiveDeadlineSeconds` 对 0 值直接下发；`CleanupTerminal` 删除 `task_event` 与“保留审计”注释矛盾，且不删除 Task CRD/Job；无 workflow 级 `TTLStrategy`；`TimedOut` 不重试 | **P2** | `tasklogic.go:52-57` 默认 600s；`scheduler.go:260-305` fireCronJob/fireSensor 直接构造 Task 无默认超时；`k8s/job.go:82-87` 无条件 `ActiveDeadlineSeconds: ptrTo64(timeoutSeconds)`、`TTLSecondsAfterFinished: 3600`；`scheduler.go:507-524` cleanupTerminal；`store/task.go:769-801` 先删 `task_event` 再删 `task`，无 `DeleteTask`；`worker.go:937-978` 取消只清目标；`scheduler.go` 无 Pending/Queued/Blocked 超时扫描 | Argo：`pkg/apis/workflow/v1alpha1/workflow_types.go:289` `TTLStrategy`（可分别设置 finished/success/failure TTL）、`workflow/controller/operator.go` shutdown/deadline 处理；Kubeflow：`pkg/apis/kubeflow.org/v1/common_types.go:194-212` `RunPolicy.TTLSecondsAfterFinished/ActiveDeadlineSeconds`；AWS Batch：`SubmitJob.go` `timeout`（attemptDurationSeconds） | ① 为 Task 增加 `deadline_at`/`queue_timeout_seconds`/`ttl_seconds_after_finished`，调度器 watchdog 扫描 `Pending/Queued/Blocked` 超过 `queue_timeout_seconds`（默认 24h 或配置）置 `TimedOut(reason=queue timeout)`，Running 侧仍由 K8s ActiveDeadline + PG 兜底超时双保险；② Cron/Sensor 构造 Task 时复用统一 `NormalizeTaskSpec`（timeout 默认 600、backoff 默认、资源校验）；`TimeoutSeconds>0` 才下发 `ActiveDeadlineSeconds`；③ `CleanupTerminal` 改为协调流程：先 `DeleteTask` 清 Task CRD + 底层 Job（幂等忽略 not found），再删 PG `task`；`task_event` 默认保留或归档到 `task_event_archive`（按保留策略清理），不再与注释相反；④ 增加 `WorkflowTTLStrategy`；⑤ 验收：挂起/排队超时自动 TimedOut 并通知，TTL 到期后 PG 无任务行且 K8s 无 Task CRD/Job 孤儿 |
| **S-11** | 调度可观测性与通知缺口：无 `next_retry_at`/`preempted_by`/`scheduled_at` 字段与等待时长指标；无租约/leader 指标；抢占原因只写日志；`task_event` 仅记录 phase 迁移；`TaskLogic.FireWebhook` 全仓无调用方（终态回调和重试通知实际未生效） | **P2** | `store/task.go` `task_event` 仅 from/to/reason；`worker.go:265-357` 无 retry/preempt 指标；`scheduler.go:347-395` 日志仅 `preempted %s`；`eventbus.Publish` 无订阅消费；`tasklogic.go` `FireWebhook` 调用点为 0（此前已核验） | Argo：`workflow/controller/operator.go` 事件/条件（`Conditions`）与 `Recorder`、`workflow/controller/metrics.go`；Kubeflow：`common/job.go` EventRecorder/JobConditions；AWS Batch：`api_op_SubmitJob.go` 返回 jobId 可查询状态、`RetryStrategy` 事件通过 CloudWatch Events（托管） | ① 扩展 `task_event` 为结构化事件：`event_type(Scheduled/Started/RetryScheduled/Preempted/CancelRequested/TimedOut/Requeued)`、`attempt`、`next_retry_at`、`preempted_by`、`queue_wait_ms`；② 暴露 Prometheus 指标：`scheduler_queue_depth{queue}`、`scheduler_queue_wait_seconds`、`scheduler_gang_wait_seconds`、`scheduler_preempt_total`、`worker_lease_reclaim_total`、`scheduler_leader`；③ 终态/重试/抢占通过 outbox+webhook 通知（HMAC 签名、重试、DLQ），入队失败/限流响应头 `Retry-After`；④ 验收：每次重试/抢占可在事件流与 Webhook 中查到原因和时间戳，Grafana 面板可看队列等待 P95 |

---

## 3. 可落地改造核心设计

### 3.1 调度执行内核：PG 租约 + 单一 leader + 统一终态事务

**核心目标**：把“ticker 扫表 + Redis BRPOP 直接执行”改为“PG 为唯一真相源，队列只做低延迟唤醒，worker 凭租约认领，leader 只做不可并行的调度决策”。

建议新增迁移：

```sql
-- 任务调度租约（worker 认领凭证）
CREATE TABLE IF NOT EXISTS task_lease (
  task_id      TEXT PRIMARY KEY REFERENCES task(id) ON DELETE CASCADE,
  owner        TEXT NOT NULL,             -- worker 实例 ID / pod name
  lease_until  TIMESTAMPTZ NOT NULL,
  heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  attempt      INT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_task_lease_expiry ON task_lease (lease_until);

-- 调度相关字段
ALTER TABLE task ADD COLUMN IF NOT EXISTS next_retry_at TIMESTAMPTZ;
ALTER TABLE task ADD COLUMN IF NOT EXISTS scheduled_at TIMESTAMPTZ;
ALTER TABLE task ADD COLUMN IF NOT EXISTS started_at TIMESTAMPTZ;
ALTER TABLE task ADD COLUMN IF NOT EXISTS deadline_at TIMESTAMPTZ;
ALTER TABLE task ADD COLUMN IF NOT EXISTS preempted_by TEXT;
ALTER TABLE task ADD COLUMN IF NOT EXISTS queue_wait_ms BIGINT;

-- 高频部分索引
CREATE INDEX IF NOT EXISTS idx_task_sched_priority
  ON task (priority DESC, created_at ASC)
  WHERE phase IN ('Pending', 'Queued');
CREATE INDEX IF NOT EXISTS idx_task_blocked
  ON task USING GIN (depends_on) WHERE phase = 'Blocked';
```

**终态统一入口**（替换当前 `Transition` / `Complete` 分叉）：

```text
finalizeTask(tx, taskID, from, to, reason, eventPayload):
  1. UPDATE task SET phase=to, attempt = attempt + (to='Failed'), terminal_at=now()
     WHERE id=taskID AND phase=from  -- 乐观锁；0 行则返回
  2. INSERT task_event(structured event)
  3. 释放该任务在 concurrency_counter / queue_quota / 分布式 limiter 的名额
  4. 依赖传播：对 task_dependency 中 downstream 任务按 trigger 规则求值（SQL 批量）
     - ready 且 outcome=success → Blocked→Pending/Queued（写 outbox 唤醒）
     - 不可满足（trigger 要求失败但上游成功 / failFast）→ Blocked→Skipped
  5. 写 outbox_events（task.wake / task.retry / webhook）与事务一起提交
```

**leader 选举**：`bootstrap` 启动 scheduler 前获取 PG advisory lock（`SELECT pg_try_advisory_lock(hash('scheduler_leader'))`）或 K8s `coordination.k8s.io/v1 Lease`，锁续期失败立即停止 tick；旧 leader 失去连接后租约到期，新 leader 接管。仅 leader 执行 `preempt / elasticScale / cron / sensor`，其余只做 worker 租约执行。指标 `scheduler_leader{instance}` 与 fencing token（写入调度决策）防止旧 leader 脑裂写。

### 3.2 DAG 依赖与失败传播

1. 保留 `task.depends_on` 作为兼容字段，新增 `task_dependency` 表（或继续 JSONB + GIN，但 trigger 必须结构化）：
   `task_id, upstream_id, trigger ('all_succeeded'|'any_succeeded'|'all_completed'|'on_failure'|'on_exit'), created_at`，联合主键 `(task_id, upstream_id)`。
2. 提交 DAG：新增 `workflow` / `workflow_step`（或允许 `POST /api/v1/tasks` 批量 DAG 载荷）。提交时先做 Kahn 拓扑排序检测环，校验 step 引用完整，再在单事务写入全部任务与边；不再要求上游先存在。
3. 依赖求值 SQL 化（避免 `CheckDeps` N+1）：对目标任务一次性查询所有上游 phase 并汇总：
   - `all_succeeded`: 上游全部 Succeeded → ready；任一终态失败/取消/跳过 → 不可满足；
   - `on_failure`: 至少一个上游 Failed → ready；全部成功 → 跳过；
   - `on_exit`: 上游全部终态 → 总是 ready；
   - `failFast`: 同 workflow 内任一节点失败，按配置取消/跳过其余未启动节点（参考 Argo `DAGTask.FailFast`）。
4. 取消传播：在 `finalizeTask` 或 `CancelTask(cascade)` 内，用递归 CTE 查询下游：

```sql
WITH RECURSIVE sub AS (
  SELECT id FROM task WHERE id = $1
  UNION
  SELECT t.id FROM task t JOIN task_dependency d ON d.task_id = t.id
  JOIN sub ON d.upstream_id = sub.id
  WHERE t.phase IN ('Blocked', 'Pending', 'Queued')
)
UPDATE task SET phase='Cancelled', cancel_requested=true, message='cascade cancelled'
WHERE id IN (SELECT id FROM sub WHERE id <> $1);
```

Running 的下游只置 `cancel_requested=true`，由 worker 清理 K8s 资源后终态化；所有迁移写结构化事件。

### 3.3 多队列、优先级与抢占

`queue` 从“只用 CRUD 的表”升级为调度实体：

```sql
ALTER TABLE queue ADD COLUMN IF NOT EXISTS weight INT NOT NULL DEFAULT 1;
ALTER TABLE queue ADD COLUMN IF NOT EXISTS priority INT NOT NULL DEFAULT 0;
ALTER TABLE queue ADD COLUMN IF NOT EXISTS concurrency_limit INT;
ALTER TABLE queue ADD COLUMN IF NOT EXISTS state TEXT NOT NULL DEFAULT 'enabled';
ALTER TABLE task ADD COLUMN IF NOT EXISTS queue_id TEXT REFERENCES queue(id);
```

- 准入：任务需同时满足 `queue` 层级（本队列 + 祖先队列）并发/配额、全局 `ConcurrencyLimits`、submitter quota、资源向量（CPU/GPU/内存）。队列选择用 DRF/加权轮询（weighted fair queuing），防止大组饿死小组。
- 抢占条件：仅当高优任务已 `Queued` 且唯一阻塞因素是队列/分组容量，且不存在 `gangSize > limit`、依赖未满足、资源不可满足（GPU 型号/节点标签）等不可抢占原因；每个 tick 对同一 high task 记录 `preemption_in_flight` 防止重复抢占。
- victim 排序：`priority ASC` → `spot DESC`（优先抢占 Spot，降低成本）→ `created_at DESC`（先中断最新启动的，减少任务损失）→ `queue_weight`；支持批量选 N 个 victim 原子预占名额（给新任务预留），不依赖下一 tick 再次抢占。
- 被抢占处理：New phase `Preempting`（或 Running + `preempted_by` + `cancel_requested` + `reason=preempted`）→ K8s 删除资源 → `Pending(preempted_by=highID)`，attempt 不增加（不能消耗用户 backoffLimit）；高优任务完成后重新调度。若配置 `gracePeriodSeconds`，给 victim 宽限窗口。
- K8s 映射：Task CRD → `PodTemplate.Spec.PriorityClassName`（高/中/低 PriorityClass）与 PodGroup `Queue`；本地 PG 语义仍为最终真相源。

### 3.4 Gang Scheduling（以 Kubeflow Training Operator 为参照）

**训练任务**：优先直接使用 `kubeflow Training Operator` 的 `PyTorchJob`/`JobSet`（v1.9.0 `pkg/controller.v1/common/job.go` 会自动创建 Volcano/scheduler-plugins `PodGroup` 并设置 `MinMember`）；如暂不引入 Operator，至少在本项目 `k8s/training_controller.go` 中创建 PodGroup：

```yaml
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata:
  name: train-<jobId>
  namespace: <project-ns>
spec:
  minMember: <workers>
  minTaskMember:
    master: 1
    worker: <workers-1>
  queue: <queueId>
  scheduleTimeoutSeconds: 300
```

- 每个 rank Pod 设置 `schedulerName: volcano`（或 `scheduler-plugins`）；
- 删除 `workers > 1` 的强制同节点 `Required` podAffinity，改用 rank0 headless Service + `topologySpreadConstraints`/可选同机 NVLink 节点亲和（高优请求）；跨节点 DDP 用 `MASTER_ADDR=train-<id>-worker-0.<svc>`；
- `aggregateTrainingStatus` 的失败清理保留作兜底，但原子性由 PodGroup/JobSet 保证：`minMember=workers` 未满足时全部 Pod 不进入 Running；K8s 层面不再逐个 rank 创建独立 `batch/v1.Job`（JobSet 或单个 PyTorchJob 多 replica 更好）；
- 通用 Task：`gangSize>1` 时改用 Indexed Job/JobSet 多 Pod + 同任务 PodGroup，`submitJobFromSpec` 增加 `PriorityClassName`、PodGroup/Queue、`GangSize` 映射；`AcquireSlot` 对 `count > limit` 返回 `false`（明确拒绝，不 cap 成 limit）。

### 3.5 Checkpoint / Spot 恢复

- `ResetTrainingJobForAutoRetry` 自动置 `resume=true`（针对 Spot/节点驱逐/超时中断；可在 `TrainingJob` 增加 `autoResumeOnFailure` 默认 true 字段）；
- 自动重试前 worker 检查 S3 前缀存在 `latest.pt`（`HEAD` 请求），无 checkpoint 则正常从头开始并记录事件；
- `trainingPodTemplate` 增加：
  - `TerminationGracePeriodSeconds: 120`（至少覆盖一个 checkpoint flush 周期）；
  - `PreStop` 或 SIGTERM handler 保留（train.py 已支持 SIGTERM → 保存 partial checkpoint → exit 143）；
  - Spot 容忍/节点选择保留，兼容 NTH 的 `node.kubernetes.io/not-ready`/`unschedulable` 容忍；
- `train.py`：
  - checkpoint 间隔支持 `checkpoint.interval_seconds` 与 step 触发，避免长 epoch 全丢；
  - 原子写入（`tmp` → rename → 上传 S3 `checkpoint-epoch-x.pt` → 覆盖 `latest.pt` 指针）；rank0 写完后 broadcast 成功信号再继续；
  - 每次保存后上报 MLflow metric/tag `latest_checkpoint_uri`、`last_checkpoint_epoch`；worker reconcile 可写回 `training_job.latest_checkpoint_uri`；
- checkpoint 生命周期：新增 `checkpoint_manager` 策略（保留最近 N 个/最优 1 个/清理过期），参考 Ray `checkpoint_manager.py`；通用 Task 可在 `TaskSpec` 增加 `checkpoint_uri/resume` 可选字段并透传（不支持的镜像明确文档化）。

### 3.6 弹性伸缩

将 worker 从 server 进程内 goroutine 拆成独立 Deployment（`worker` 角色，消费 PG 租约队列），扩缩对象真实存在：

- KEDA `ScaledObject` 或 Prometheus Adapter + HPA 指标：`queue_depth`（Pending+Queued 任务数）、`oldest_pending_age_seconds`、`worker_utilization`；
- 扩缩算法（调度器侧只做建议或由 HPA 执行）：
  ```text
  backlog = queue_depth(metrics)
  desired = ceil(backlog / targetTasksPerWorker)
  if desired > current: scaleUp after short stabilization (e.g. 0-30s), step limited by maxStep
  if desired < current: scaleDown only after scaleDownThreshold met AND cooldownSeconds elapsed AND no busy workers
  ```
- 修复当前变量语义：删除 `backlog < minReplicas` 的错误比较；`scaleDownThreshold` 以利用率/队列深度占比表达；`cooldownSeconds` 真正参与 lastScaleAt 判定；指标采样使用 `COUNT(*)` SQL 而非取前 200 条；
- 训练弹性：Kubeflow `ElasticPolicy`（`minReplicas/maxReplicas`）+ `RANK`/`WORLD_SIZE` 动态更新 + RDZV（`elastic.go` 模式）；非必要可 Phase 2 再上；
- 验收：50 个任务突发 → 1 分钟内 worker 扩容；缩容冷却 300s，运行中任务不被驱逐。

### 3.7 重试、超时、取消与 TTL 统一语义

- `RetryPolicy` 配置化（Task/TrainingJob 共用）：
  ```json
  {
    "maxAttempts": 3,
    "initialDelaySeconds": 2,
    "factor": 2,
    "maxDelaySeconds": 600,
    "jitter": "full",
    "retryOn": ["upstream_5xx", "timeout", "spot_eviction", "node_lost"],
    "nonRetryableExitCodes": [2, 126, 127]
  }
  ```
  退避计算：`delay = min(maxDelay, initialDelay * factor^(attempt-1))`，再乘 `[0.5, 1.0)` 抖动（full jitter），写 `next_retry_at`。K8s Job 设置 `backoffLimit=0`，避免与平台重试叠加；错误分类通过 Job condition reason / Pod exitCode / Spot 节点终止事件判定。
- 超时兜底：Task 增加 `queue_timeout_seconds`/`deadline_at`；leader watchdog 定期扫描 Pending/Queued/Blocked 超期任务 → `TimedOut`；Running 侧 K8s `ActiveDeadlineSeconds` + PG watchdog 双保险；Cron/Sensor 触发统一走 `normalizeSpec`（默认 timeout 600）。
- 取消级联：见 3.2 的递归 CTE；取消 API 默认 `cascade=true`；running 任务先删 K8s CRD+Job（已有 `DeleteTask`，Background 传播），再写终态并释放名额（当前顺序正确，保留）。
- TTL 协调：`CleanupTerminal` 只作为 DB 清理，新增 `cleanupK8sTerminals` 先周期扫描终态且超过 K8s TTL 的 Task CRD 并删除（参考 `Task CRD` 存在即可能泄漏），然后 DB 删除 `task`；`task_event` 写入归档表/按审计保留期清理；支持 workflow 级 `TTLStrategy`（区分 finished/succeeded/failed）。`TimedOut` 默认不自动重试（可配置）。

---

## 4. 实施路线与验收标准

| 阶段 | 内容 | 覆盖条目 | 验收标准（必须可自动化测试） |
| --- | --- | --- | --- |
| **Phase 1（P0，先修正确性）** | leader 选举 + PG 租约/outbox；统一 `finalizeTask` 终态传播；DAG 失败/取消传播；Gang PodGroup + 移除强制同节点亲和；修复 AcquireSlot cap bug | S-01、S-02、S-03、S-04 | 双副本无重复 Job；kill -9 worker 后任务租约过期自动恢复；上游失败/取消 2s 内下游进入 Skipped/Failed；GPU 不足时 Gang 零半启动；2 节点 DDP 跑通 |
| **Phase 2（P1，补调度能力）** | 多队列/配额/公平与正确抢占；RetryPolicy（去双重重试、jitter、错误分类、nextRetryAt、Retry-After）；Checkpoint 自动续训 + grace；真实 HPA/KEDA 扩缩；DAG 声明式模板/fan-out/Artifact | S-05、S-06、S-07、S-08、S-09 | 抢占选最低优 victim 且被抢占任务可重跑；退避带抖动且无 `(N+1)^2` 放大；Spot 驱逐自动续训；突发任务 worker 自动扩缩；单次 API 提交条件分支 DAG |
| **Phase 3（P2，治理与观测）** | Pending/Queued 超时 watchdog；TTL 清 CRD/归档事件；结构化事件、指标、Webhook/Retry-After；queue/scheduler 监控面板 | S-10、S-11 | 排队超时自动 TimedOut；TTL 后无 K8s CRD 孤儿且事件可审计；Grafana 展示队列等待/P95/抢占/重试 |

### 附：参考代码位置索引（均已核对存在）

- **Argo Workflows**（`main`）
  - `workflow/controller/dag.go`（DAG 执行/依赖状态）
  - `workflow/controller/operator.go`（`processNodeRetries` 1179-1274；shutdown/terminate 传播）
  - `pkg/apis/workflow/v1alpha1/workflow_types.go`（`TTLStrategy` 289、`WorkflowSpec.Parallelism` 340、`Synchronization` 1965、`Backoff` 2408、`RetryStrategy` 2434、`DAGTask` 3710、`WithItems` 3734、`Depends` 3762、`FailFast` 3699）
  - `workflow/sync/semaphore.go`、`workflow/sync/mutex.go`（并行度/互斥）
  - `workflow/artifacts/s3/s3.go`、`workflow/controller/artifact_gc.go`（Artifact 传递/回收）
- **Kubeflow Training Operator**（`kubeflow/trainer` **v1.9.0**；原 `kubeflow/training-operator` 已重定向）
  - `pkg/controller.v1/common/job.go`（PodGroup 创建/清理 254-316 行；Backoff/ActiveDeadline 189-210 行）
  - `pkg/controller.v1/common/scheduling.go`（Gang 调度器配置）
  - `pkg/controller.v1/pytorch/pytorchjob_controller.go`（GangSchedulingSetupFunc 63/91；PodGroup watch 209-225；RestartPolicy 429-433）
  - `pkg/controller.v1/pytorch/elastic.go`、`pkg/controller.v1/pytorch/hpa.go`
  - `pkg/apis/kubeflow.org/v1/common_types.go:194-245`（`RunPolicy`/`SchedulingPolicy`）
  - `pkg/apis/kubeflow.org/v1/pytorch_types.go:98`（`ElasticPolicy`）
- **AWS Batch**（闭源托管；公开 API 模型来自 `aws/aws-sdk-go-v2/service/batch`）
  - `api_op_SubmitJob.go`（`ArrayProperties`、`DependsOn`、`RetryStrategy`、`Timeout`、`SchedulingPriorityOverride`、`ShareIdentifier`）
  - `api_op_CreateJobQueue.go`、`api_op_UpdateJobQueue.go`（队列 priority/state）
  - `api_op_CancelJob.go`、`api_op_TerminateJob.go`
  - `api_op_CreateSchedulingPolicy.go`、`api_op_UpdateSchedulingPolicy.go`（fair-share）
  - `types/types.go`（`JobDependency`、`RetryStrategy`/`EvaluateOnExit`、`ArrayProperties` 等）
- **Ray**（`master`）
  - Placement Group：`python/ray/util/placement_group.py`、`src/ray/common/scheduling/placement_group.cc`、`src/ray/raylet/scheduling/policy/bundle_scheduling_policy.cc`、`src/ray/raylet/scheduling/placement_group_resource_manager.cc`
  - Autoscaler：`python/ray/autoscaler/_private/autoscaler.py`、`python/ray/autoscaler/_private/resource_demand_scheduler.py`、`python/ray/autoscaler/v2/scheduler.py`
  - Ray Train Checkpoint：`python/ray/train/_internal/checkpoint_manager.py`、`python/ray/train/context.py`、`python/ray/train/_internal/session.py`