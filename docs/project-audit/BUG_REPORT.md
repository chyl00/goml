# 缺陷排查报告 · BUG_REPORT

> 排查范围：任务生命周期核心链路（handler → logic → store → scheduler）。
> 方法：只读代码追踪 + 最小复现测试。分类：A=代码/测试确认，B=高度疑似需进一步测试，C=理论风险。

---

## A 类：已确认缺陷

### BUG-1 · 数组作业幂等语义不一致 + 部分成功返回 500
- **位置**：`internal/logic/tasklogic.go:74-94`（Submit 数组分支）、`internal/store/task.go:747-786`（SubmitArray）
- **触发条件**：`arraySize > 1` 的提交；中途 DB 错误或重复提交同一 baseID。
- **执行过程**：
  - 数组分支**跳过**单任务分支的幂等快速路径（`Get` 预检），直接 `SubmitArray`。
  - `SubmitArray` 循环 N 个任务，任一失败即 `return out, err`（部分成功：前面已落 PG）。
  - logic 收到 err → `return nil, 500, err`，但已创建的任务确实存在。
- **预期**：幂等提交同一数组应返回 200 + 既有任务；部分失败应明确告知哪些成功。
- **实际**：重复提交数组返回 201（新建语义）；中途失败返回 500 但任务已存在——客户端重试会再次 201/500，行为不确定。
- **影响**：数组作业幂等性失效；失败重试语义混乱。
- **复现**：对同一 baseID 两次 `POST /tasks`（body 含 `arraySize:3`）→ 两次 201；构造中途失败（如唯一约束）观察 500 + 部分存在。
- **等级**：P2。

### BUG-2 · WakeDependents 直改 phase 绕过派发链路
- **位置**：`internal/store/task.go:673-680`（WakeDependents 无并发分组分支：`UPDATE ... SET phase='Running' WHERE phase='Blocked'`）
- **触发条件**：上游任务 Complete 后，下游 Blocked 任务无并发分组。
- **执行过程**：
  - `Complete` → `WakeDependents` → 下游 Blocked→**Running**（直接 UPDATE，无 task_event、无 queue.Push、无 K8s 下发）。
  - scheduler 只派发 `Queued`（`wakeQueued`/`wakeGang` 均查 `PhaseQueued`）；`Blocked→Running` 的任务**不在队列、无 Job**。
  - simulator 段：`Running 且 updated_at 超时 → Complete Succeeded/Failed`——该任务最终被**模拟完成**，从未真正执行。
- **预期**：依赖满足的任务应进入 Queued 由调度器派发（或直接派发 K8s）。
- **实际**：phase=Running 但无底层 Job，simulator 假完成。
- **影响**：依赖任务静默"假成功"；K8s 资源未创建。
- **复现**：提交任务 B（dependsOn=[A]，无并发分组）→ A 成功 → B phase=Running 但 `kubectl get job` 无对应 Job；等待超时后 B 被 simulator 标 Succeeded。
- **等级**：P1（核心调度链路）。
- **验证**：scheduler.go `wakeQueued`/`wakeGang`/`preempt` 均只查 `PhaseQueued`（代码确认）。

### BUG-3 · CheckDeps 上游缺失导致下游永久 Blocked
- **位置**：`internal/store/task.go:690-705`（CheckDeps：`dep, err := s.Get(ctx, depID); if err != nil || dep.Phase != Succeeded { return false }`）
- **触发条件**：depends_on 引用了不存在/被删除的上游 id。
- **执行过程**：`Get(depID)` 返回 ErrNotFound → 判定"未满足" → 下游永远 Blocked，无超时/失败/告警。
- **预期**：上游缺失应快速失败或标记任务异常（可配置）。
- **实际**：静默永久阻塞。
- **影响**：DAG 死锁不可观测；用户任务卡死无反馈。
- **复现**：提交 B(dependsOn=["ghost"]) → B Blocked 永不变。
- **等级**：P2。

### BUG-6 · 租户配额被 List 上限截断绕过
- **位置**：`internal/logic/tasklogic.go:146`（`List(ctx, PhaseRunning, 10000, 0)`）、`internal/util/list.go:13-18`（`NormalizeListLimit` 上限 200）
- **触发条件**：同一 submitter 的 Running 任务数 > 200。
- **执行过程**：`checkQuota` 传 limit=10000 → store 归一化为 200 → 只统计前 200 个 Running → 计数 < limit → 放行。
- **预期**：按 submitter 统计全部 Running 任务计数。
- **实际**：超过 200 后计数被截断，配额失效。
- **影响**：租户配额形同虚设（大规模下）。
- **复现**：见 `internal/logic/tasklogic_test.go`（fake store 模拟 200 截断；300 Running + limit 250 → 放行）。
- **等级**：P2。
- **注**：测试当前锁定现状（计数逻辑），修复后应改为 store 侧 SQL `COUNT(*) WHERE submitter=$1`。

### BUG-7 · matchLabels 畸形过滤项匹配全部
- **位置**：`internal/logic/tasklogic.go:197-208`（`len(kv) != 2 { continue }` 后 `return true`）
- **触发条件**：labels 过滤参数含无 `=` 的项（如 `"team"` 或 `"a,b"` 中 `b` 无值）。
- **执行过程**：`SplitN(pair,"=",2)` 得 len=1 → `continue` 跳过该条件 → 该条件不参与校验 → 最终 `return true`。
- **预期**：畸形项应忽略（宽松）或报错（严格），但不应使**其他**条件失效；当前实现使整个过滤对畸形项放行。
- **实际**：`matchLabels(task, "team")` 返回 true（本意 team=xxx），过滤形同虚设。
- **影响**：标签过滤可被畸形参数绕过。
- **复现**：见 `internal/logic/tasklogic_test.go:TestMatchLabelsMalformedFilterMatchesAll`。
- **等级**：P3。

---

## B 类：高度疑似（需进一步测试/压测）

### BUG-4 · 并发同 id 提交 → 重复入队/重复派发
- **位置**：`internal/logic/tasklogic.go:96-136`（Get 预检与 Submit 之间无锁）
- **触发条件**：两个并发请求同一 id（幂等键）。
- **过程**：均 Get=NotFound → 均 Submit（DB ON CONFLICT 去重）→ 均 `SetInitialPhase` + 均 `Queue.Push` → 队列两条 → worker 派发两次（第二次 K8s Job 名冲突或 AcquireSlot 失败）。
- **等级**：P2（需 loadtest 验证；store 层 ON CONFLICT 已兜底 DB 双写，但队列双 push 未兜底）。

### BUG-5 · CancelTask 忽略回读错误 → 空响应
- **位置**：`internal/logic/tasklogic.go:222`（`updated, _ := l.svcCtx.Store.Get(...)`）
- **触发条件**：RequestCancel 成功后 Get 失败（DB 抖动）。
- **过程**：`updated=nil` → `convertTask(nil)=nil` → handler 返回 `data:null`，用户看不到取消结果。
- **等级**：P3（罕见；应透传错误）。

---

## C 类：理论风险（暂不认定）

| 编号 | 位置 | 风险 | 说明 |
|------|------|------|------|
| BUG-8 | `tasklogic.go:233-234` | `Stats` 未检查类型断言 `data["byPhase"].(map[string]int)` | store 契约保证返回两键，当前安全；若 store 实现变更可能 panic |
| BUG-9 | `store/task.go:505-508` | `SetInitialPhase` 影响行数 0 静默忽略 | 与调度器竞态时静默 no-op，行为符合"调度器兜底"设计 |
| BUG-10 | `store/task.go:450-466` | `RequestCancel` 仅置标记不转态 | Pending 取消依赖对账循环收尾，设计如此（延迟可见） |

---

## 修复建议（未授权，未实施）

| BUG | 修复方向 | 风险 |
|-----|----------|------|
| BUG-1 | 数组分支补幂等预检；SubmitArray 部分失败返回明确错误 + 已创建 id 列表 | 低 |
| BUG-2 | WakeDependents 无并发分支改为 `Transition(Blocked→Queued)` 交由调度器派发；删除直改 Running | 中（调度链路） |
| BUG-3 | CheckDeps 上游缺失时标记任务 Failed/Blocked 超时告警（可配置） | 低 |
| BUG-6 | 配额计数下沉 store SQL `COUNT(*) WHERE submitter=$1 AND phase='Running'` | 低 |
| BUG-7 | 畸形项跳过但继续校验其余项；全畸形时返回 true（宽松）或 422（严格，二选一） | 低 |
| BUG-4 | 入队改为 INSERT ON CONFLICT 或队列去重 | 中 |
| BUG-5 | 透传 Get 错误 | 低 |

## 复现测试

- `internal/logic/tasklogic_test.go`：BUG-7（matchLabels 畸形项）、BUG-6 行为基线（checkQuota 截断语义）。
- `go test ./internal/logic/...` 通过（锁定现状行为；修复后需更新断言）。
