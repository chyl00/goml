# 模块依赖关系与核心调用链（DEPENDENCY_MAP）

- 基线：`/home/<deploy-user>/goproject/src/base`，`HEAD e4ffe35`，2026-12-28
- 方法：用 `go list -f '{{.ImportPath}}|{{join .Imports " "}}' ./cmd/... ./internal/... ./gen/...` 获取包级 import 边，结合源码阅读还原运行时调用链。Go 编译器保证**无包级循环依赖**，但存在**概念层倒置/回指耦合**（见第 3 节）。

## 1. 包级依赖总览（内部包）

```
cmd/server ──► internal/bootstrap
                  ├─► config, migration, tracing, redisx, k8s, queue, cache, eventbus, mlflow
                  ├─► store（含 UserStore 断言） ──► model, types, eventbus
                  ├─► gateway ──► provider, store(哨兵错误), cache/redis, config, metrics, gateway/{auth,quota,semcache,stats}
                  ├─► svc ──► store, gateway, k8s, queue, cache, eventbus, mlflow, config
                  ├─► worker ──► store, queue, k8s, mlflow, scheduler, limiter, cache, config, metrics
                  ├─► scheduler ──► store, queue, limiter, config, metrics
                  └─► handler ──► logic, auth, gateway, types, errcode, svc, webhook, ...
                                    └─► logic ──► store, model, types, gateway, k8s, mlflow, queue, eventbus, webhook, authz, cron 等

web/（Vue）──HTTP──► handler/routes ──► logic ──► store/scheduler/worker/gateway ...
```

### 1.1 关键包依赖明细（内部边，来自 `go list`）

| 包 | 直接依赖的内部包（关键） | 入口/说明 |
|---|---|---|
| `cmd/server` | `internal/bootstrap` | `main()` → `bootstrap.Run()` |
| `internal/bootstrap` | `auth, cache, config, eventbus, gateway, handler, k8s, limiter, logic, metrics, migration, mlflow, provider, queue, ratelimit, redisx, store, svc, tracing, util, web, worker` | 所有装配 |
| `internal/config` | 无内部依赖 | 配置读取与校验 |
| `internal/svc` | `cache, config, eventbus, gateway, k8s, mlflow, queue, store`（通过字段类型） | `ServiceContext` |
| `internal/handler` | `auth, errcode, gateway, logic, svc, types, util` | HTTP 适配 |
| `internal/logic` | `auth, constants, cron, gateway, k8s, mlflow, model, queue, store, types, util, webhook` | 业务逻辑；**依赖 gateway** |
| `internal/store` | `eventbus, model, types, util` | 存储层；**依赖 HTTP 类型 `types` 与事件总线** |
| `internal/scheduler` | `config, limiter, metrics, model, queue, store, util` | 调度循环 |
| `internal/worker` | `cache, config, k8s, limiter, mapping, metrics, mlflow, model, queue, store, types, util` | 后台循环；**依赖 `types`（测试/工具或部分结构）** |
| `internal/gateway` | `cache, config, gateway/auth, gateway/quota, gateway/semcache, gateway/stats, limiter, metrics, model, provider, store, types, util` | 推理网关；**依赖 `store` 仅取 `store.ErrNotFound`** |
| `internal/provider` | `config` | Provider 适配与熔断 |
| `internal/auth` | `config, store` | JWT/RBAC；`TokenVersion` 查 `store.UserStore` |
| `internal/k8s` | `model`（通过调用方传参/类型）、`client-go`、`config` 等 | K8s CRD/控制器 |
| `internal/mapping` | `k8s, model, util` | 领域模型→CRD Spec |
| `internal/mlflow` | `config`（URL 由调用方传入） | MLflow REST |
| `internal/worker`/`scheduler` | 通过 `store.Store` 调用 `WakeDependents`、`AcquireSlot` 等，间接依赖 `eventbus` | 任务状态推进 |
| `internal/types` | **`internal/mlflow`** | DTO 引用了 MLflow 的 `Run/ModelVersion` 等类型 |
| `internal/grpcx` / `gen/*` | 仅 grpc/protobuf；**无生产包导入 `gen`/`grpcx`** | gRPC 资产未接入 |
| `web`（Go embed 包） | 无内部依赖 | `//go:embed all:dist`，被 `bootstrap` 导入并挂载 `/web` |

### 1.2 分层架构现状图

```
┌──────────────────────────────────────────────────────────────────────┐
│ 接入层  cmd/server → bootstrap → go-zero rest Server               │
│         handler/routes（JWT/RBAC/限流/指标/审计）                  │
│         handler/*（httpx.Parse / decodeJSONBody / 手写 query）     │
└──────────────────────────────┬───────────────────────────────────────┘
                               │
┌──────────────────────────────▼───────────────────────────────────────┐
│ 业务层  logic/*（任务、训练、推理、模型/实验/导出、IDE、AI、治理）  │
│         scheduler（调度） + worker（派发/对账/后台循环）           │
│  ⚠ logic ──► gateway（反向依赖推理传输/编排包）                     │
│  ⚠ scheduler/store/worker 三处都改任务状态，无统一状态机            │
└──────────────────────────────┬───────────────────────────────────────┘
                               │
┌──────────────────────────────▼───────────────────────────────────────┐
│ 数据/基础设施层 store（158 方法巨接口）、queue、limiter、cache、    │
│ eventbus、webhook、k8s、mlflow、本地文件系统                        │
│  ⚠ store ──► types（HTTP DTO 反向依赖）                             │
│  ⚠ gateway ──► store（为哨兵错误耦合具体包）                        │
└──────────────────────────────┬───────────────────────────────────────┘
                               │
┌──────────────────────────────▼───────────────────────────────────────┐
│ 外部资源 PostgreSQL / Redis / Kubernetes API / MLflow / MinIO /     │
│ LLM Providers / DuckDuckGo / 本地 /tmp 归档与导出目录               │
└──────────────────────────────────────────────────────────────────────┘
```

---

## 2. 核心业务调用链（入口 → 参数 → 业务 → 数据 → 返回；含异常/资源）

### 2.1 计算任务提交 → 调度 → K8s 下发 → 对账（核心链路 A）

1. **入口与参数**
   - `POST /api/v1/tasks` → 路由中间件：`recover → log → rate limit → auth(JWT) → RBAC(RoleTable: submit) → metrics → handler`
   - `TaskSubmitHandler`：`httpx.Parse(r, &req)` → 调用 `TaskLogic.Submit(req)`。错误按 `err` 映射：校验失败 → 422（`errcode.ErrInvalidRequest`），其他 → 500 并直接返回 `err.Error()`（可能泄漏内部错误文本）。
2. **业务逻辑（`internal/logic/tasklogic.go`）**
   - 校验 `id/image/command`、`resources` 类型等；`emitMetricsIncTaskSubmit`。
   - **数组分支**（`req.ArraySize > 0`）：只预检 `baseID + "-0"` 是否存在；存在即返回 200，不补建其余索引（P1-06）；构造 `model.Task` 时**未赋值 `Resources`**；调用 `Store.SubmitArray`；遍历 `Queue.Push`；写审计。
   - **单任务分支**：构造 `model.Task`（含 `Resources`），`Store.Submit`（PG 事务内根据依赖是否全部 Succeeded 计算初始 phase：依赖未满足→`Blocked`；否则有 `ConcurrencyGroup`→`Queued`，否则→`Pending`；`INSERT ... ON CONFLICT (id) DO NOTHING`），随后 `Queue.Push(ctx, id)`。
   - **配额**：`checkQuota` 分页遍历所有 `Running` 任务（每页 `util.MaxListLimit` 条，offset 上限 1,000,000）按 submitter 计数与 `cfg.Quota.SubmitQuota[submitter]` 比较（P2-03）；submitter 直接取请求体（P1-02）。
   - 审计日志 `Store.AddAuditLog(submitter, "task.submit", ...)`；失败只记录？实现按原代码（若审计写失败返回错误时会导致任务已落库但 HTTP 500）。
3. **调度（`internal/scheduler/scheduler.go`）**
   - `Worker.Start` 总是启动 scheduler（`scheduler.Run` 每 500ms `tick`）。
   - `tick` 顺序：`wakeQueued` → `wakeGang` → `wakeBlocked` → `preempt` → `simulate` → `cleanupTerminal`。
   - `wakeQueued`：取 `phase=Queued` 前 100 条（`ORDER BY created_at DESC`），组内按 priority 排序；`AcquireSlot`（PG `concurrency_counter` 原子增并封顶）→ `Store.Transition(Queued→Running)`；失败则 `ReleaseSlot`。
   - `wakeGang`：取 `Queued` 前 100 条，GangSize>1 且组存在；GangSize>gangLimit 直接跳过（不失败、不告警，任务可能永久 Queued）；否则一次性申请 GangSize 个名额并转 Running。
   - `wakeBlocked`：取 `phase=Blocked` 前 100 条，调用 `CheckDeps`；满足后若 `ConcurrencyGroup==""` 直接 `Transition(Blocked→Running)` **不推队列**，若有并发组则 `AcquireSlot+Transition(→Running)` 也不推队列（P1-03）。`WakeDependents`（由 `Store.Complete` 内部调用）同样直接置 Running 不推队列。
   - `preempt`：若有最高优先级 Queued 任务等待 >30s，选择一个更低优先级的 Running 任务调用 `RequestCancel`（置 `cancel_requested=true`）；仅 K8s 模式下由 worker 对账/取消循环最终清理。
   - `simulate=true`：每 tick 把 `Running` 且 `updated_at` 超过 2s 的前 100 个任务按 90% 成功/10% 失败随机置为 `Succeeded`/`Failed`（**会误杀真实 K8s 任务**，见 P1-11）。
4. **派发（`internal/worker/worker.go`）**
   - 启动条件：`d.K8s != nil && d.RedisAvailable` → `runDispatchWorker`；`BRPOP` Redis 队列（`compute:queue:pending`）。
   - `dispatchOne(ctx, id)`：读取任务；仅处理 `phase ∈ {Pending, Running}`；**不检查 `JobName` 是否为空**。
     - 若任务 phase=Queued/Blocked → `requeueLater(ctx,id,500ms)`（用 `time.AfterFunc` 重新 Push）；若 phase=Running 且 JobName 为空也走类似延迟（关键兜底链）。
     - 若 `t.ConcurrencyGroup != ""`：`limiter.Acquire` Redis 令牌（失败则 `requeueLater(500ms)` 返回）。
     - 调用 `kc.SubmitCRD(ctx, t)`（K8s `Task` CRD），成功后 `Store.SetJobName`；若 `SubmitCRD` 失败：只 `limiter.Release` Redis 令牌并 log，**不重新入队、不释放 PG `concurrency_counter` 名额** → 若任务此前由 scheduler 置为 Running，任务永久卡 Running 且组名额泄漏（P1-04）。
     - 若 SetJobName 失败：CRD 已创建但 DB job_name 仍空；`requeueStalledTasks` 下一轮会重新 `SubmitCRD`（若 K8s 端幂等返回已有 name 可恢复；否则报错）。
   - 兜底 `requeueStalledTasks`：每 10s 扫描 `Pending/Queued` 且 `job_name` 为空的前 50 条重新入队；**不扫描 Blocked/Running**（P1-03）。
5. **K8s 对账（K8s 模式）**
   - `runReconcileLoop` 每 1s：`ListInFlightTasks`（Pending/Running 且 job_name 非空）→ `reconcileOne` → 读取 K8s Job 状态 → `mapJobPhase` → 合法则 `Store.Transition`；若转为终态，`Store` 内同事务写 `task_event`、释放 PG 并发名额（按 GangSize）；`reconcileOne` 另外兜底释放一次并发组名额（只针对从 Running 转终态且带并发组者）；释放失败只 log。
   - `processCancelRequests`：列出 `cancel_requested=true` 的未终态任务 → 若 K8s 可用则删除资源 → `Transition(→Cancelled)`，对曾 Running 且占名额者释放；**只由 `runReconcileLoop` 调用**，后者只在 `K8s != nil` 时启动（P1-08）。
   - Webhook：`TaskLogic.FireWebhook` 从未被 worker/store 调用（P2-08）；`Task` CRD spec 虽带 `WebhookURL` 字段，但内部 controller 未使用。
6. **返回与异常传播**
   - 提交接口返回 `201` 任务对象（包含客户端传回的 submitter 与初始 phase）；入队失败直接返回错误但 PG 任务已存在，重试同 ID 会返回既有任务并再次入队（幂等及竞态见 P1-06）。
   - 调度/派发/对账错误多数仅 `log.Printf`，不进入任务事件/告警；Redis/DB 异常会沿调用链返回或静默丢失。

### 2.2 训练任务链路（核心链路 B）

1. `POST /api/v1/training-jobs`（`TrainingCreateHandler`）→ `TrainingLogic.Submit`：
   - 校验必填字段 → 幂等：若 `GetTrainingJob(id)` 命中直接返回既有任务（不校验归属/参数）。
   - 创建 PG `TrainingJob`（初始 `Pending`，记录 image/command/dataset/hyperparams/backend/MLflow run id 等；`submitter` 来自请求体）。
   - 若配置了 MLflow tracking，`mlflow.CreateRun`（幂等/失败处理按源码），保存 run ID。
2. `Worker` 启动时（`K8s != nil` 分支）：
   - `runTrainingDispatchLoop` 每 2s：`ListPendingTrainingJobs(20)`（`phase='Pending' AND cancel_requested=false`）→ `SubmitTrainingJobCRD` → `SetTrainingJobCRD(job_name)`；若失败仅 log 下轮重试。
   - `runTrainingReconcileLoop` 每 2s：`ListInFlightTrainingJobs(20)`（Pending/Running 且 job_name 非空）→ 读取 CRD 状态 → `mapTrainingPhase` → `UpdateTrainingJobStatus`（终态时同步 MLflow 指标/产物、成本等）；失败且 `attempt <= backoffLimit` 则 `ResetTrainingJobForAutoRetry`（`Attempt` 保留）并延迟重试，否则终态 Failed。
   - 取消：`POST /training-jobs/:id/cancel` → `RequestCancelTrainingJob`（置 `cancel_requested=true`）→ 若 K8s 可用 `DeleteTrainingJobResources`（失败仅 log）→ **无条件** `UpdateTrainingJobStatus(Cancelled)`；无任何对账扫描补偿删除失败或取消竞态（P1-07）。
   - 重试：`RetryTrainingJob` 先校验 Failed/Cancelled/TimedOut → 清理 K8s 资源 → `RetryTrainingJob`（重置 Pending、attempt=0）→ 等 dispatch 循环重新创建 CRD。
3. IDE 实验运行链路会在 `TrainingLogic.Submit` 之前先 `SaveExperimentRun`，再调用 `TrainingLogic.Submit(launch.Req)`，最后 `SaveExperimentRun` 写回 `trainingJobId`；若第二步成功第三步失败，运行记录停留在 pending 且无 job 关联（异常恢复缺口，见 FUNCTION_AUDIT）。

### 2.3 训练流水线链路（核心链路 C）

- `Worker.Start` 的 `K8s != nil` 分支启动 `runPipelineLoop`（1s tick）。
- 每次 `ListActivePipelines(20)` → `drivePipeline`（状态机 `Pending/Running/DataPrepare → Train → Evaluate → Register`）：
  - 数据准备：提交任务 ID `<pipelineID>-prep-0` 到 `TaskLogic.Submit`；任务终态判断后推进。
  - 训练：创建 TrainingJob ID `<pipelineID>-train-0`；成功后推进。
  - 评估：读取 MLflow run 的 `val_accuracy`，与阈值比较决定通过/失败。
  - 注册：`mlflow.GetOrCreateRegisteredModel` / `SearchModelVersions` 按 run ID 查找或创建版本 → `CreateModelVersion` → 标记 `training_image` tag → pipeline Succeeded。
- **无事务/无租约**：读 stage → 动作 → `AdvancePipelineStep`，多副本或同副本重入可重复调用 MLflow `CreateRun`/创建相同 ID 训练任务；`CreateTrainingJob` 唯一冲突可能使 `failPipeline` 把正常进行的流水线置 Failed（P2-01）。
- 无 K8s 模式该循环根本不启动，Pipeline 永远停在 Pending（P1-08）。

### 2.4 推理服务与 OpenAI 兼容网关链路（核心链路 D）

**D1 服务生命周期**

- `POST /api/v1/inference-services` → `InferenceLogic.Submit`：校验 modelName 唯一、backend `k8s|external`、endpoint（仅检查非空与 http/https scheme，不限制私网/回环，P1-10）、image/replicas(≤100)/nodePort(30000-32767) 等 → PG 保存 `Pending` → worker（K8s 模式）`runInferenceDispatchLoop` 每 2s `ListInferenceServices(limit=200)` → `EnsureInferenceServiceCRD`（创建或更新 CRD）→ K8s inference controller 每 3s reconcile：k8s 后端部署 Deployment/Service 并按流量扩缩容；external 后端 `probeHTTP(endpoint+healthPath, 1.5s)` 更新 Ready/Healthy 状态。
- Worker `runInferenceReconcileLoop` 每 2s 将 CRD status 回写 PG `InferenceService`；`Delete` 清理 CRD/Deployment/Service。
- `Update` 复用同一逻辑但漏掉 `Submit` 的部分参数校验（nodePort/type/replicas 上限），且模型名变更只清旧名缓存/新名缓存不均（P2-07）。

**D2 网关请求**

1. 入口：`POST /v1/chat/completions`（路由级不使用平台 JWT/RBAC，由网关自身 API Key 鉴权）→ `gateway.ChatCompletionsHandler`。
2. 鉴权：`AuthenticateRequest` 提取 `Authorization: Bearer` 或 `x-api-key`；先查静态 `cfg.Gateway.APIKeys`，再查 Redis/DB `api_key` 缓存（TTL，默认 5s）；校验 enabled/expiresAt/allowedModels；DB 非 ErrNotFound 错误被当作 401 处理（P2-13）。
3. 读取请求体（`io.LimitReader(8MB)`）→ 解析 OpenAI 请求 → 校验 model/messages/参数 → 根据路由表解析 Provider/上游/本地服务；检查 AllowedModels 与配额（进程内存 `gwquota.Manager` + Redis 配额计数，多副本不一致/重启丢失）。
4. 语义缓存（若启用）：按 model+messages 生成 key 查 Redis；命中则返回缓存响应并写请求日志（不扣配额）。
5. `resolveRoutes` 选择路由：
   - `local` / K8s 推理服务：转发到 `InferenceService.Endpoint + /v1/chat/completions`；服务不可用时可回退到云 Provider（fallback 统计）。
   - 云 Provider：`provider.Registry` 选择 OpenAI 兼容上游/密钥/价格，熔断器（`provider.Breaker`）保护；失败重试/回退逻辑在 gateway.go 未逐行核验。
   - `external`：直接转发配置的 endpoint（SSRF 风险见 P1-10）。
6. 并发限流：内存 channel `acquire`（每 model MaxConcurrency，仅单副本有效）→ 流式 SSE 或非流式 JSON 返回；`finish()` 记录 usage、tokens、延迟、成本、请求日志（`Store.RecordInferenceRequest` 异步 goroutine，无重试/recover）并更新用量。
7. 批量推理：`POST /v1/chat/completions/batch` → 鉴权同上 → 存 batch 元数据 + `go runBatch`（无 recover/无恢复，10min 超时后写状态可能失败，P1-09）。

### 2.5 模型版本 / 实验数据 / 导出链路（核心链路 E）

1. `POST /api/v1/model-versions` → `ModelVersionLogic.Create`：校验 modelName，自动生成 `id`（或接受请求 id 直接返回旧记录），版本号自动 `vN` 或请求 version；计算消融基线差异；`archiveModelWeight(modelName, version, req.WeightPath)` 直接读取并复制**任意本地路径**到 `MODEL_ARCHIVE_DIR`（默认 `os.TempDir()/mini-compute-model-archive`），计算 SHA256/大小；PG 保存。**P0-04**：`weightPath` 可为 `/etc/passwd`、服务配置文件等，返回摘要/大小/归档路径；无根目录/后缀/符号链接校验。
2. `POST /api/v1/experiment-data` → `ExperimentDataLogic.Create`：写 ExperimentData、再写血缘关系边（`AddExperimentLineageEdges`）；边写入失败仅 log 忽略；同 ID 重试命中旧记录直接返回，不补边（P2-06）；`weightPath` 同样可指向任意本地路径。
3. `POST /api/v1/exports` → `ExportLogic.Create`：校验目标 ID、保存 pending ExportJob、`go executeExport(ctx, job)`：
   - `doExport` 收集模型版本/实验数据/关系边 → 复制权重（若 `WeightArchivePath` 为空则从 `WeightPath` 本地读取，P0-04）→ 生成 `metadata.json`、`relation_map.json`、`README.md`、`manifest.json`（格式细节行 320+ 未逐行）→ `zip` 到 `EXPORT_ROOT_DIR/<exportID>/<archive>` → 回写 completed。
   - 异常：goroutine 无 recover；进程重启/panic 留下 running；10 分钟 ctx 超时后 `SaveExportJob` 仍用过期 ctx → 写失败、状态停留 running（P1-09）。
4. `GET /api/v1/exports/:id/download` → `DownloadPath` 校验归档位于导出根目录内（`safeJoin` 已做）→ 返回文件流。多副本/重启下本地 `/tmp` 不共享或文件丢失（P1-09）。

### 2.6 IDE 工作空间 / 仓库 / 实验运行链路（核心链路 F）

- 入口：`/api/v1/workspaces`、`/api/v1/repositories`（含文件树/文件内容/提交/撤销/回滚/快照/隔离配置/实验运行）。
- `IDERepositoryLogic` 每个方法先按 `auth.FromContext` 取 actor，再调用 `authorizeWorkspace`/`authorizeRepository`（`authz.go`）校验工作空间 owner 或管理员；**这是全仓少数有归属校验的资源域**。
- 文件内容存 PostgreSQL（`ide_repo_file` 表），路径经 `normalizeRepoPath` 白名单字符与 `..` 拒绝；提交时保存 `commit snapshot`（JSON 文件集映射）与 diff/历史；回滚恢复快照。
- IDE 实验运行：`CreateExperimentRun` 读取 commit 快照（若 `commit.Snapshot` 为空则回退当前工作区文件——历史提交为空时行为不符预期，见 FUNCTION_AUDIT），调用 `buildExperimentLaunch` 生成训练请求：写入 `MODEL_WEIGHT` 环境变量（`er.ModelWeight`）、构造 shell 脚本（含用户 `rawShell` 原样拼接），选择镜像/资源/命令 → 调用 `TrainingLogic.Submit` → 回写 `ExperimentRun.TrainingJobID`。run ID 与训练 job ID 经 `experimentJobID` 归一化映射（不同 run ID 可能映射到同一训练 job ID，跨仓库碰撞风险待验证）。
- 实验运行日志通过 `/training-jobs/:id/logs` SSE 流式返回（fetch + Authorization，不使用 EventSource）。

### 2.7 AI 辅助与联网检索链路（核心链路 G）

- `POST /api/v1/ide/ai-assist`（路由需 submit）→ `AIAssistLogic.Assist`：
  - 校验要求/大小限制 → 可选执行 `defaultWebSearch`（DuckDuckGo HTML POST，10s 超时/512KB 限读，解析 top N 链接+snippet，失败作为 warning 不阻断）。
  - 拼接代码上下文 + 检索摘要 + 指令为 prompt → 调用 `svcCtx.Gateway.PlaygroundCall(l.ctx, req)`（进程内直调，无 API Key 鉴权/无单用户配额/无请求日志？部分待核验）→ 返回回答/建议/来源列表。
- 错误传播：网关错误直接返回给 handler；webSearch 失败降级；AI 调用超时依赖请求 context 与外部 Provider client 超时（待验证）。

### 2.8 前端关键请求链路

- 登录：`/web/login` → `POST /api/v1/auth/login` → 后端返回 JWT + 用户；前端 `authStore` 存 localStorage；后续 `client.request` 加 `Authorization`；401 触发整页跳转 `/web/login`。
- 页面访问：路由懒加载视图 → 视图调用 `shared/api/endpoints` 封装的 `request` → 后端 envelope。SSE（任务/训练日志、进度）通过 `useSSEStream` fetch 流式读取，按 SSE 帧解析；`useLogStream` 复用日志累积/loading/error/重试状态机。
- 打包：Vite `manualChunks` 将 CodeMirror 单独打包（约 702.56 kB / gzip 246.86 kB），但当前实现仍为单一大 chunk，超过 Vite 500 kB 告警阈值。

---

## 3. 架构依赖问题（概念循环 / 倒置 / 耦合）

| 问题 | 证据 | 影响 | 对应风险编号 |
|---|---|---|---|
| Store 反向依赖 HTTP DTO 并做运行时类型断言 | `internal/store/interfaces.go` 导入 `base/internal/types`；`internal/store/task.go` 的 `CreateTemplate` 接收 `req any` 并断言 `*types.TemplateReq` | 存储层无法独立演进，调用方改变 DTO 即破坏存储；单测需构造 HTTP 类型 | P2-11 |
| Logic 依赖 Gateway（传输/编排包） | `internal/logic/batchinferencelogic.go`、`aiassistlogic.go`、`inferencelogic.go` 调用 `svcCtx.Gateway.PlaygroundCall*` | 业务层依赖具体推理网关实现，无法替换/独立测试；与“接入→业务→基础设施”分层倒置 | P2-11 |
| Gateway 依赖 Store 具体包 | `internal/gateway/security.go` 使用 `store.ErrNotFound`，`gateway.go` 内嵌 `store.Store` | 网关与存储实现耦合 | P2-11 |
| DTO 依赖外部客户端类型 | `internal/types/types.go` 引用 `mlflow.Run/ModelVersion` 等 | HTTP 契约随 MLflow 客户端模型变化 | P2-11 |
| 任务状态机分散 3 处 | `store/task.go` (`Submit`/`Complete`/`WakeDependents`)、`scheduler/scheduler.go` (`wakeQueued/wakeGang/wakeBlocked/preempt`)、`worker/worker.go` (`dispatchOne/reconcileOne/processCancelRequests/requeueStalledTasks`) | 状态迁移与入队/名额/CRD 不一致（P1-03/P1-04/P1-12）；无法用一个状态机测试覆盖 | P1-03, P1-04, P1-12, P2-04 |
| 单一 `ServiceContext` 全量暴露 | `internal/svc/servicecontext.go` 字段：`Cfg/Store/UserStore/K8s/Queue/Cache/Events/MLflow/Gateway/Limiter/RateLimiter/...` | 所有 logic 都能触达任意基础设施，隐式依赖极多，测试困难 | P2-11 |
| 后台循环内联在 `worker.go` | 训练派发/对账、Pipeline、推理派发/外探、Cron、Sensor、取消对账均在同一文件 | 多副本无租约、启动条件/错误处理不一致（P1-08/P2-01） | P2-01 |
| 包级无循环但语义循环 | `logic → gateway → store → types → mlflow`；`worker → scheduler` 且 scheduler 由 worker.Start 启动；`store.Complete → eventbus.Publisher` 由 `SetPublisher` 注入 | 编译过但架构方向混乱，变更影响面大 | P2-11 |

---

## 4. 外部依赖与资源生命周期

| 资源 | 创建位置 | 释放/回收位置 | 风险 |
|---|---|---|---|
| PG 连接池 | `bootstrap` `sql.Open` + Ping | 进程退出 | 最大连接数 20/空闲 5 硬编码（前轮基线指出，本轮未重新核验行号），多副本叠加可能耗尽 PG 连接 |
| Redis 连接 | `redisx.New`，失败时 `rdb=nil` 继续启动 | 进程退出 | Redis 故障时限流/队列/缓存/事件全部降级（且部分 fail-open，P1-05） |
| K8s Task CRD | `worker.dispatchOne` → `SubmitCRD` | `processCancelRequests` 或 K8s controller/外部 TTL；任务终态时 controller 负责？`Task` controller 在内部实现作业创建/清理，具体 TTL 待复核 | 派发失败/无 K8s 模式/取消遗漏可留孤儿 CRD |
| K8s Job（TrainingJob CRD） | `runTrainingDispatchLoop` → `SubmitTrainingJobCRD` | `DeleteTrainingJobResources`（取消/重试）或终态清理；取消失败无补偿 | P1-07 资源泄漏 |
| MLflow Run | 训练提交 / Pipeline `CreateRun` | 无自动删除 | 重试/重复提交留下孤儿 run；`types` 引用 |
| 本地归档文件 | `archiveModelWeight`（`MODEL_ARCHIVE_DIR`，默认 `/tmp/...`） | 无清理策略 | 容器重建/多副本丢失；任意文件复制 P0-04 |
| 导出 zip/临时目录 | `executeExport`（`EXPORT_ROOT_DIR`，默认 `/tmp/...`） | `stagingDir` defer 清理；最终 zip 保留 | 无 TTL；重启/多副本不可用；超时后状态卡住 P1-09 |
| 后台 goroutine | `time.AfterFunc` requeue、批量推理、导出、webhook、gateway 日志 | 无全局 WaitGroup/退出协调；`requeueLater` 可能在关闭后继续执行 | 优雅关闭不等待后台任务；无 recover 的 goroutine panic 可终止进程（P1-09） |

---

## 5. 已分析 / 未完整分析清单（依赖专项）

- **完整/重点分析**：包 import 全量（`go list`）；`scheduler.go`、`queue.go`、`limiter.go`、`eventbus.go`、`webhook.go`、`tasklogic.go`、`store/task.go`（核心段）、`worker.go`（主要段）、`traininglogic.go`、`inferencelogic.go`、`ide_helpers.go`、`iderepositorylogic.go`、`exportlogic.go`（核心段）、`modelversionlogic.go`、`experimentdatalogic.go`（创建段）。
- **部分分析（依赖边已知，实现细节未逐行）**：`gateway.go` 240-645、900-1401；`governance_logic.go` 220-677；`exportlogic.go` 320-560、620-770；`worker.go` 135-200、303-340、470-490、805-850；`k8s/controller.go`；`provider/*`；`mlflow/*`；`cache/*`；`handler/*` 中除重点 handler 外的其余文件；`web/src/views/*` 完整逻辑。
- **未核验**：`web/e2e-ui` 用例、`proto/*` 逐接口、`tests/*` 内容、全部迁移 DDL、前端其余 store/components。上述未核验项在 `RISK_REGISTER.md` 中均标注待验证，不在结论中当作 Bug。