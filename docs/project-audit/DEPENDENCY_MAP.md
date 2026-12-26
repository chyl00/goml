# 模块依赖与核心调用链 · DEPENDENCY_MAP

## 一、后端依赖方向（import 图，已验证无环）

```
cmd/server ──▶ handler, svc, scheduler, k8s, store, gateway, mlflow, queue, cache, eventbus, metrics, tracing, config, auth, redisx, migration, ratelimit, limiter, util, constants, types, model
handler ──▶ logic, auth, errcode, metrics, ratelimit, svc, types
logic ──▶ store, model, svc, types, util, webhook, mlflow, gateway   ⚠️ logic→gateway 倒置
store ──▶ model, constants, eventbus, util
gateway ──▶ store（Store 接口）, provider, model, metrics, types, util
scheduler ──▶ config, cron, model, store, types, util
k8s ──▶ client-go（唯一 K8s 出口）
svc ──▶ store, gateway, k8s, mlflow, queue, cache, eventbus, config
```
**无环结论**：import 图无环（`go list -deps` 实证）；但 `logic → gateway` 与 `gateway → store.Store` 存在**语义倒置**（业务层依赖网关运行时、网关另立仓储抽象）。

## 二、核心调用链（任务提交 → K8s 下发）

```
Web UI (POST /api/v1/tasks)
  → handler/taskhandler.go: TaskCreateHandler（decodeJSONBody → logic.TaskLogic.Submit）
  → logic/tasklogic.go: Submit（参数校验 → store.Submit 落库 Pending → 事件发布）
  → store/task.go: Submit（INSERT + 状态机初始化 + eventPublisher.Publish）
  → main.go: runDispatchWorker（queue 消费 → limiter.Acquire 并发闸 → k8s.CreateJob）
  → k8s/job.go: CreateJob（下发 K8s Job；失败回写 Failed）
  → k8s/controller.go: Informer 监听 Job → store.Transition（Pending→Queued→Running→终态）
  → store: Transition（状态机校验 + 幂等缓存 + 事件发布）
  → webhook: 终态回调（CallbackURL）
返回 envelope {code:0, data:Task}
```

**数据流**：请求体（JSON）→ TaskSpec → model.Task（领域）→ PG 行 → K8s Job → 状态回写 → 事件/审计/Webhook。

## 三、核心调用链（推理网关请求）

```
客户端 (POST /v1/chat/completions, Bearer API Key)
  → gateway/gateway.go: ChatCompletions（鉴权 → 路由 → 限流 → 熔断 → 语义缓存 → provider 转发 → 流式）
  → provider/*: 供应商适配（OpenAI/Anthropic/...）
  → store: RecordUsage（计费流水）+ InferenceRequestLog
  → metrics: ObserveInferenceRequest
返回 stream（SSE）
```

## 四、跨模块依赖关系表

| 调用方 → 被调方 | 机制 | 说明 |
|----------------|------|------|
| logic → gateway | 进程内函数调用 | ⚠️ API Key/评测/部署逻辑调用网关运行时，层级倒置 |
| ide logic → training logic | 进程内调用（实验运行触发训练） | 跨业务域耦合 |
| training pipeline → task（数据准备/评估步骤） | main 编排循环 | 流水线复用任务执行 |
| 各服务 → governance（审计） | 事件消费（eventbus） | 异步写 audit_log |
| handler → logic → store | 标准三层 | ✅ |
| main → 8+ 后台循环 | goroutine | ⚠️ 组合根承载业务编排 |

## 五、异常传播路径

- handler：`decodeJSONBody` 失败 → `errcode.WriteError(422)`；logic 错误经 `WriteLogicError` 映射（404/409/503/500）。
- store：`Transition` 非法迁移返回 `ErrIllegalTransition`（409）；DB 错误上抛。
- gateway：供应商不可用 → 熔断/降级/503；流式中断 → SSE 错误事件。
- **风险点**：SSE 头已发出后不能再写 JSON envelope（已修复为 SSE 错误事件）；drift sensor SQL 参数类型（已修复）。
