# 功能完整性审计（FUNCTION_AUDIT）

- 审计对象：`/home/<deploy-user>/goproject/src/base`，`HEAD e4ffe35`，2026-12-28
- 判定口径：
  - **已实现**：入口（路由/前端）→ 业务逻辑 → 数据持久化/外部动作链路完整，本轮未发现阻断性缺陷；
  - **部分实现**：主流程存在，但缺少关键分支/异常闭环/重启恢复/校验；
  - **表面实现/未接线**：只有数据结构、CRUD 或孤立函数，没有实际执行链路或调用方；
  - **失效**：在默认部署/配置/模式下无法完成用户预期功能。
- 每个问题的完整 10 项字段见 `RISK_REGISTER.md` 同编号条目；本文给出功能视角的实现判定与潜在缺陷。

---

## 1. 功能矩阵总览

| 功能域 | 主要入口/API | 实现判定 | 关键证据 | 主要缺陷（编号） |
|---|---|---|---|---|
| 用户注册/登录/JWT/RBAC | `/api/v1/auth/*`、`/api/v1/users*`（以路由为准） | 部分实现 | `auth.go`、`userlogic.go`、`routes.go` RoleTable | 登录限流内存态、找回密码无投递、submitter 可伪造、多数资源无归属校验（P2-05, P1-02, P1-01） |
| 任务生命周期（单任务） | `POST/GET /api/v1/tasks`、`/cancel`、`/logs`、`/dag`、`/progress` | 部分实现 | `tasklogic.go`、`store/task.go`、`scheduler.go`、`worker.go` | 依赖/Blocked 推进脱节、CRD 失败卡 Running/漏名额、取消无 K8s 无效、Redis 故障停摆、调度饥饿（P1-03/04/05/08/12, P2-02/03/04） |
| 任务数组模式（Array Job） | `POST /api/v1/tasks`（`arraySize>0`） | 部分实现 | `tasklogic.go:79-127`、`store/task.go:639-678` | 部分失败不可恢复、丢失 `Resources`、并发幂等竞态（P1-06） |
| 任务配额/限流/审计 | 由 `POST /tasks` 与全局中间件触发；`GET /audit` | 部分实现 | `tasklogic.go:161-183`、`authratelimit.go`、`routes.go` | 配额全表扫描/TOCTOU、submitter 伪造、限流 fail-open/内存态（P2-03, P1-02/05, P2-05） |
| 任务日志流 / 进度 SSE | `GET /api/v1/tasks/:id/logs`、`/progress`、训练日志 `/training-jobs/:id/logs` | 已实现但有边界缺陷 | `taskhandler.go:290-374`、`useLogStream.ts`、`worker.logstream` | SSE 分块按行直接输出（跨 chunk 拆行）；无 K8s/未下发时返回 422/503（设计如此）；部分前端体验问题（P3-02） |
| Webhook 回调 | 提交字段 `callbackUrl` | **表面实现/未接线** | `webhook.go:93-129`、`tasklogic.go:407-413`、grep `FireWebhook` 无调用 | 终态回调从未发送；URL 校验存在 DNS rebinding（P2-08） |
| Cron 定时任务 | `/api/v1/cron*` | 部分实现 | `scheduler.go FireCronJob`、`handler/routes` | 多副本重复触发；Cron 包无单测；Sensor/队列数据面未暴露 API（P2-01, P2-09） |
| 任务模板 / 模板画廊 | `/api/v1/templates*`、`/templates/gallery` | 已实现（部分边界） | `taskhandler.go`、`store/task.go CreateTemplate`、`templategalleryhandler.go` | 模板解析忽略错误；Store 对 `*types.TemplateReq` 运行时断言（P2-12/14） |
| 训练任务生命周期 | `/api/v1/training-jobs*`、`/clone`、`/retry`、`/cancel`、`/logs` | 部分实现 | `traininglogic.go`、`worker.go` 训练循环、`store/training.go` | 取消删资源失败仍置 Cancelled 且无对账；无 K8s 模式任务不推进；多副本派发无租约（P1-07/08, P2-01） |
| MLflow 实验追踪/模型注册 | `/api/v1/experiments*`、`/runs/:runId`、`/models/*` | 部分实现（薄代理） | `logic/modellogic.go`、`mlflow/client.go` | MLflow 客户端无单测；`types` 直接引用 MLflow 类型；训练失败/重试可产生孤儿 Run（待验证细节） |
| 训练流水线（数据准备→训练→评估→注册） | `/api/v1/pipelines*` | 部分实现 | `worker.go:502-697`、`logic/pipelinelogic.go` | 无 K8s 不运行；多副本/重试非原子，CreateRun 无幂等，唯一冲突可能误标 Failed（P2-01, P1-08） |
| 模型版本管理/消融实验 | `/api/v1/model-versions*`、`/compare`、`/ablation-groups`、`/archive` | 部分实现（存在 P0 安全） | `modelversionlogic.go`、`experiment_helpers.go` | 权重路径任意本地文件读取（P0-04）；归档本地 /tmp 无共享；并发 tmp 竞争；无归属校验（P1-01） |
| 实验数据/血缘 | `/api/v1/experiment-data*`、`/by-model`、`/:id/lineage` | 部分实现 | `experimentdatalogic.go`、`store/experiment.go` | 血缘边写入失败忽略、幂等重试不补齐；`WeightPath` 同一 P0；N+1 查询风险（P2-06, P0-04） |
| 导出工具集 | `/api/v1/exports*`、`/:id/download` | 部分实现（存在 P0 安全） | `exportlogic.go` | 任意本地文件打包泄漏（P0-04）；异步无 recover/重启不恢复/超时状态丢失；本地 /tmp 不共享（P1-09） |
| 推理服务管理 | `/api/v1/inference-services*`、`/scale`、`/release`、`/rollback`、`/lineage` | 部分实现 | `inferencelogic.go`、`worker.go` 推理循环、`k8s/inference_controller.go` | external endpoint SSRF（P1-10）；Update 校验弱/缓存不一致（P2-07）；无归属校验（P1-01） |
| OpenAI 兼容推理网关 | `/v1/models`、`/v1/chat/completions` | 部分实现 | `gateway.go`、`gateway/security.go`、`provider/*` | 限流/配额进程内存多副本不一致；ModelsHandler 未按 Key 过滤；DB 故障误报 401；默认开发 Key（P2-14, P1-05） |
| 批量推理 | `/v1/chat/completions/batch`、`/v1/batch/:id` | 部分实现 | `batchinferencelogic.go`、`batchhandler.go` | goroutine 无 recover、10min 超时后状态写不回、无重启恢复（P1-09） |
| 推理 Playground | `POST /api/v1/inference/playground` | 部分实现 | `playgroundlogic.go`、`gateway.PlaygroundCall` | 无平台配额/用量记录（部分待验证）；需 submit 角色（合理） |
| 推理治理（API Key/用量/成本/评测/血缘/灰度） | `/api/v1/inference/api-keys*`、`/usage*`、`/evaluations*`、`/canary/stats`、`/llm/*` | 部分实现 | `governance_logic.go`、`gateway/auth` | API Key 缓存跨副本延迟、DB 错误处理；用量口径与网关内存统计可能不一致（部分待复核）；多数读取接口无归属过滤（P1-01） |
| IDE 工作空间/仓库/文件/提交/回滚 | `/api/v1/workspaces*`、`/repositories*`、文件/提交/快照 | 已实现（核心链路） | `ideworkspacelogic.go`、`iderepositorylogic.go`、`ide_helpers.go` | 文件存 PG（非真实 git）；历史提交快照为空时回退当前文件（边界缺陷）；run ID 与训练 ID 映射碰撞风险（待验证） |
| IDE 实验运行 | 仓库实验运行 API | 部分实现 | `iderepositorylogic.go`、`buildExperimentLaunch`、`traininglogic` | 依赖训练链路缺陷（取消/派发/无 K8s）；保存运行与提交训练非原子；多副本/重启恢复不足 |
| AI 辅助/联网检索 | `POST /api/v1/ai/assist`、`GET /api/v1/ai/assist/config` | 部分实现 | `aiassistlogic.go`、`ai_websearch.go` | 无平台配额；搜索依赖 DuckDuckGo HTML 结构（易变）；主流程通过内部网关调用，失败语义需复核；已有单测 `aiassistlogic_test.go`/`ai_websearch_test.go` |
| 多集群（Clusters） | `/api/v1/clusters*` | **表面实现** | `routes.go:59-61`、`logic`/`store` CRUD、grep `ListClusters` 仅 handler/logic/store | 仅 PG CRUD，不参与调度/下发/多集群选择；看不到多集群路由实现（P2-09） |
| 层级队列 / Sensors | 无公开 API | **表面实现/未接线** | `store` 有 `ListQueues`/`CreateQueue`/`ListSensors` 等，`scheduler.go` 直接读 store 处理 Sensor | 用户无法通过 API 创建/管理队列与 Sensor；队列字段未参与调度（P2-09） |
| 事件总线 | 无对外 API | **表面实现/无消费方** | `eventbus.go`、grep `Subscribe` 无生产代码 | 发布到 Redis Pub/Sub 无消费者、无 Outbox、失败静默（P2-08） |
| gRPC 服务/Proto | 无生产入口 | **表面实现/未接线** | `proto/` 8 文件/8 service/136 RPC、`gen/` 8 文件、`grpcx` 仅测试 | 生产代码零引用（P2-09） |
| 前端 WebUI | `/web/*` 26 个视图 | 部分实现 | `web/src/router/index.ts`、`views/*.vue` | 大组件、CodeMirror 702KB chunk、无请求超时、token localStorage、部分表单/交互需 E2E 验证（P2-13） |
| 收藏/仪表盘/QuickStart/成本预估/Webhook 模板 | 对应 `/api/v1/*` 路由 | 已实现或部分实现（轻量） | `favorite/dashboard/quickstart/costestimate/webhooktemplate` logic | 解析错误忽略（quickstart/template gallery）；测试与归属校验弱；不阻断主流程 |
| 审计日志 | `GET /api/v1/audit` | 部分实现 | `routes.go:55`、`auditlogic.go` | 写审计与业务操作非同一事务（任务已落库后写入失败会 500 或丢失审计）；仅 admin 查询（合理） |

---

## 2. 各功能域详细审计与潜在缺陷

### 2.1 计算任务（Task）

**调用链：** 见 `DEPENDENCY_MAP.md` §2.1。

**已核验的正确实现（避免误报）：**

- 单任务初始阶段在 `Store.Submit` 事务内计算（依赖未满足→Blocked；有并发组→Queued；否则 Pending），消除了“先 Pending 落库再改状态”的窗口（`store/task.go:124-169`）。
- `Transition` 使用 `WHERE phase=$4` 乐观锁并在同事务写 `task_event`（`store/task.go:233-284`）。
- `Complete` 同事务完成终态迁移 + 事件 + PG 并发名额按 `GangSize` 释放（`store/task.go:430-502`）。
- `RetryFailed` 保留 `Attempt` 并写事件（`store/task.go:735-759`）。
- `wakeGang` 在调用 `AcquireSlot` 前跳过 `GangSize > gangLimit`，避免名额泄漏（`scheduler.go:292-296`）；`wakeQueued` 在 `Transition` 失败时释放刚拿名额（`scheduler.go:392-397`）。
- `processCancelRequests` 只对 Running 且占过名额的任务释放名额（`worker.go:835-848`）；`reconcileOne` 只对从 Running 终态化且带并发组的任务释放（`worker.go:892-904`）。

**已确认缺陷（问题字段见 RISK_REGISTER）：**

1. **P1-03 依赖/Blocked 推进与派发脱节**：`WakeDependents` 和 `wakeBlocked` 对无并发组任务直接置 Running 而不推队列；`requeueStalledTasks` 不扫 Blocked/Running；`dispatchOne` 会处理 Running 但依赖此前 `requeueLater(500ms)` 的 `time.AfterFunc` 重试链。若 Redis 消息丢失/Redis 不可用/进程重启，任务永久 Running 且无 JobName；同时产生每 500ms 的忙轮询。
2. **P1-04 CRD 下发失败泄漏 PG 名额**：`dispatchOne` 对 Running 任务 `SubmitCRD` 失败只释放 Redis limiter 并 log；不 requeue、不 `ReleaseSlot`；`requeueStalledTasks` 不扫 Running → 任务永久 Running 且并发组 PG 名额泄漏。
3. **P1-05 Redis 不可用导致派发停摆**：`worker.go:111-116` 仅在 `K8s != nil && RedisAvailable` 时启动 dispatch worker；`bootstrap.go:109-113` 日志称“submit degrades to direct k8s”，但全仓无 direct k8s 降级实现；scheduler 仍可能把 Queued→Running（PG `AcquireSlot` 不依赖 Redis），无 worker 消费 → Running 卡死、名额泄漏；限流/API 限流 fail-open（`limiter.go:42-44`、`ratelimit.go:113-123`）。
4. **P1-06 数组作业**：`tasklogic.go:79-90` 只预检 `base-0`，`SubmitArray` 非事务逐条插入失败即返回；部分落库后重试因 `base-0` 存在返回 200，缺失子任务永不补建；数组分支未设置 `Resources`（对比单任务 130-138 行）；`Submit` 对重复 ID 不检查 `RowsAffected`，logic 仍 `Queue.Push` 并返回 201，并发同 ID 双入队。
5. **P1-08 无 K8s 模式**：取消请求永不消费（`processCancelRequests` 仅在 `runReconcileLoop` 内且 K8s!=nil）；单任务无并发组初始 Pending，scheduler 只处理 Queued/Blocked/Running，simulate 只处理 Running → Pending 永不执行；训练/流水线派发循环仅 K8s 分支启动；dev compose 无 K8s 且 `scheduler.simulate=false`，核心任务链路不可用。
6. **P1-12 调度饥饿**：`wakeQueued/wakeGang/wakeBlocked/preempt/simulate` 都只取前 100 条；`store.List` 按 `created_at DESC` 排序，优先级排序只在页内进行。超过 100 条 Queued/Blocked 时后页任务可能永不被调度（跨组队头阻塞、老任务饿死）。
7. **P2-02 上游缺失永久 Blocked**：`store.CheckDeps` 对 `ErrNotFound` 返回 `false,nil`；依赖不存在的任务永远 Blocked，无超时/失败策略。
8. **P2-03 配额问题**：`checkQuota` 分页扫描全表 Running 任务按 submitter 内存计数（`tasklogic.go:161-183`），性能差；预检与插入非原子可超额；只约束 Running，不约束大量 Queued/Pending 堆积；submitter 来自请求体可伪造（P1-02）。
9. **P2-04 重复派发竞态**：`requeueLater`（500ms）+ `requeueStalledTasks`（10s）可产生重复队列消息；`dispatchOne` 无 DB 原子认领，多副本/同副本多个消息可同时通过 `JobName==""` 检查并 `limiter.Acquire`，导致重复 CRD 下发尝试/Redis 令牌泄漏（需并发测试验证）。
10. **取消语义（K8s 模式）**：`CancelTask` 只置 `cancel_requested`；`processCancelRequests` 通过 `runReconcileLoop` 处理（1s tick）；若 K8s 删除资源失败，`Transition` 仍可能置 Cancelled？需进一步验证 `processCancelRequests` 内删除失败分支（本轮读到它调用 `Transition` 前的错误处理逻辑未逐行核验 → 标待验证，不写成已确认）。
11. **Webhook（P2-08）**：`callbackUrl` 校验/传递到 CRD，但 `FireWebhook` 全仓无调用，内部 controller 也未读 `WebhookURL`（grep 仅 CRD 类型注释/字段定义）。

### 2.2 训练任务与流水线

**已确认：**

- 训练任务 `Submit` 幂等命中既有 ID 直接返回，不校验请求参数/归属；`submitter` 直接取请求体（P1-02）。
- 取消：`CancelTrainingJob` 清理失败仅 log 后仍置 Cancelled；无 `cancel_requested` 对账扫描（P1-07）；dispatch 循环先查 Pending 后，取消可能在查询与创建 CRD 之间发生，导致为已取消任务创建 CRD（竞态，修复建议一并处理）。
- 自动重试：`UpdateTrainingJobStatus` 失败时 `Attempt++`；`runTrainingReconcileLoop` 中 `t.Attempt <= t.BackoffLimit` 时 `ResetTrainingJobForAutoRetry`（保留 attempt）并按 `util.Backoff` 延迟，语义上对应“重试次数=backoffLimit”，需单元/集成测试验证（当前 worker 无测试）→ 待验证。
- Pipeline：无 K8s 不运行；`drivePipeline` 读-改-写非原子、无租约；`CreateRun` 每次新建无幂等键；在 `AdvancePipelineStep` 失败或唯一键冲突时 `failPipeline` 可能误伤正在运行任务（P2-01/P1-08）。

### 2.3 模型版本、实验数据、导出

- **P0-04 任意本地文件读取**链路已在 `DEPENDENCY_MAP.md` §2.5 详述：
  - `ModelVersionLogic.Create`：`req.WeightPath` → `archiveModelWeight`（无根目录限制、支持 `file://` 前缀）→ 返回 SHA256/size/归档路径。
  - `ExperimentDataLogic.Create`：`req.WeightPath` 存库；导出时 `exportlogic.go:275-278` 从该路径读取并放入 zip。
  - `Export`：即使不显式创建新版本，只要存在带本地路径的模型版本/实验数据（任何 viewer 可查询 list 得到 ID？提交者或拥有 list 权限者可读取全部），`submit` 角色创建 export 并下载即可带走任意文件。
  - 修复建议：统一定义权重根目录（`WEIGHT_ROOT`），`EvalSymlinks` 后 `filepath.Rel(root, abs)` 必须不以 `..` 开头；拒绝 `file://` 与符号链接逃逸；仅允许 `.pt/.pth/.bin/.safetensors` 等后缀及大小上限；导出阶段只允许导出归档目录内文件或对象存储 key；对 `WeightPath` 在创建/归档/导出三处统一校验。
- **P2-06 血缘边**：`experimentdatalogic.go` 创建后写边，失败仅 `log.Printf("... lineage ...")`；同 ID 重试早退不补边；修复需把数据与边放在同一 PG 事务内，或幂等 upsert 边。
- **P1-09 导出异步**：`Create` 中 goroutine 无 recover；`executeExport` 使用同一个 10 分钟 ctx 保存 running/final 状态，超时后最终状态写失败；无后台恢复扫描；产物在单机 `/tmp`，多副本/容器重启丢失；`Get/List/Download` 无归属校验（P1-01）。
- 正面：`DownloadPath`/`safeJoin` 已对导出根做逃逸校验（但管不住权重源路径，P0-04 在其上游）。

### 2.4 推理服务与网关

- **P1-10 SSRF**：`InferenceLogic.Submit/Update` 对 `backend=external` 的 `endpoint` 只检查 `http://` 或 `https://` 前缀；K8s inference controller 的 `reconcileExternalInference` 每 3 秒 `probeHTTP(endpoint+healthPath, 1.5s)`；网关对 `external` 路由直接向其发起 chat/completions 转发。任意 `submit` 角色用户可创建指向 `http://169.254.169.254`、`http://kubernetes.default.svc`、内网管理端口的服务，进行服务端请求探测/转发。需做 URL 白名单/私网阻断/DNS rebinding 防护，并限制 `external` 后端仅管理员可配。
- **P2-07 Update 校验不一致**：`Submit` 校验 `nodePort 30000-32767`、`type ∈ {NodePort, ClusterIP}`、副本上限 100、external 必须有 endpoint；`Update` 未做同等校验（直接写 DB，CRD 更新失败只在 worker log 反复重试）；更新 `ModelName` 时缓存失效逻辑未覆盖旧模型（需复核行号细节，见 RISK_REGISTER）。
- **网关核心（已核验点）**：
  - `ModelsHandler` 鉴权后丢弃 Identity，未按 API Key 的 AllowedModels 过滤模型列表（`gateway.go:170-175`）。
  - `lookupAPIKeyByCache` 对 DB 非 NotFound 错误返回 false → `authenticate` 返回 401 invalid api key（`security.go:93-101`）；DB 故障应返回 503。
  - Key 缓存 5s 且 `InvalidateAPIKeyCache` 只清本进程，多副本吊销延迟最多 5s。
  - 并发/配额/统计有进程内存状态（`gwquota.Manager`、`stats.Stats`、并发 channel），多副本不共享，重启丢失；且语义缓存命中不扣配额（设计选择，需在文档中明确）。
  - 批量推理见 P1-09；Playground 内部直调无平台配额/归属审计（待验证是否有额外限流）。
- 正面：`AuthenticateRequest` 复用于 batch 端点（避免批量接口裸奔）；API Key 哈希存储/一次性明文返回（`governance/auth`）；`ValidateURL` 对 webhook 有私网阻断但非执行期绑定（P2-08）。

### 2.5 IDE 与 AI 辅助

- IDE 工作空间/仓库/文件/提交/回滚主逻辑完整，且是少数有 owner/workspace 归属校验的模块（`authz.go`）。文件存 PG，非真实文件系统/Git；快照 JSON 存提交。
- 边界缺陷：
  - 历史 commit 的 `Snapshot` 为空（例如空仓库/删除全部文件后的提交）时，`CreateExperimentRun` 退化为使用当前工作区文件，与“运行指定历史提交”语义不符（`iderepositorylogic.go` 相关分支；建议为空快照时明确报错或运行空文件集）。
  - `experimentJobID` 对 run ID 的字符替换可能使不同 run ID 归一为同一 training job ID（跨仓库/仓库内命名冲突风险；需构造用例验证 → 待验证）。
  - `CreateExperimentRun` 先 `SaveExperimentRun` → `TrainingLogic.Submit` → 更新 run；中间失败/重试存在状态不一致（run 已存在但无训练任务、重试直接返回旧记录），需事务/补偿。
- AI 辅助：`aiassistlogic.go` 实现提示词与规则化审查/补全，联网检索走 DuckDuckGo HTML 解析（`ai_websearch.go`），有对应单元测试（`aiassistlogic_test.go` 535 行、`ai_websearch_test.go` 175 行）；通过内部 `Gateway.PlaygroundCall` 无 API Key/配额控制，若平台用户量大可能被滥用消耗 Provider 配额；Web 搜索 10s 固定超时（配置项是否覆盖待验证）。

### 2.6 多集群 / 队列 / Sensor / 事件 / gRPC（表面功能核对）

- **Clusters**：路由有 `POST/GET/DELETE /api/v1/clusters`（`routes.go:59-61`），logic/store 有 CRUD 表；但 `scheduler`/`worker`/`k8s` 无任何集群选择/切换逻辑（无 `cluster_id` 参与任务/训练/推理下发）→ 只是登记表，不具备“多集群”功能。
- **Queues**：`store` 有队列 CRUD，但 handler/routes 中无 `/queues` 路由（grep 无路由），任务模型有 `QueueID` 字段但调度未按队列限制/优先级消费 → 未对外可用。
- **Sensors**：`scheduler` 中实现了 `checkSensors`（HTTP 轮询 source 并在触发时提交 task），但无 API 管理 Sensor（只能直接写 DB）；且多副本会重复触发（P2-01）。
- **EventBus**：只有 `Publisher.Publish`，全仓无 `Subscribe` 调用方；无 Outbox，事件仅 best-effort Pub/Sub。
- **gRPC/Proto**：`proto/` 8 文件、8 个 service、136 个 RPC、`gen/` 8 个 Go 文件；`grep base/gen` 生产代码零引用；`internal/grpcx` 仅在 `*_test.go` 使用 → 通信基础能力与契约资产未接入生产（可删除/冻结或规划真正的微服务拆分后再启用）。

### 2.7 前端功能完整性

- 路由懒加载 26 个视图，核心业务页面均有对应 API client 封装；`useLogStream`/`useSSEStream` 复用日志流；IDE 使用 CodeMirror。
- 缺陷：`IdeView.vue` 1904 行、`ReposView.vue` 830 行单体；CodeMirror chunk 702.56 kB（gzip 246.86 kB）超 Vite 警告阈值；86 处内联 style；API client 无超时/Abort；token 存 localStorage；E2E/Lighthouse 未入 CI，无法证明“全浏览器/无障碍/Lighthouse≥90”验收项（前轮基线曾验证，但不作为持续门禁 → 待验证）。
- 前端与后端契约：路由/OpenAPI 有测试与脚本校验（`routes_consistency_test.go`、openapi-gen -check），但解析方式（httpx.Parse vs JSON）与错误码存在差异，前端仅按 envelope `code` 判断，遇到 Gin/go-zero 原生 404/405 或非 JSON 错误页会退化到通用错误提示（P2-14）。

---

## 3. 功能完整性结论

| 类别 | 功能清单 |
|---|---|
| **存在严重安全/数据风险，必须先修** | 模型版本/实验数据/导出（P0-04）、任务提交/调度/数组（P1-02/03/04/05/06/12）、训练取消（P1-07）、无 K8s 模式（P1-08）、异步导出/批量推理（P1-09）、外部推理 SSRF（P1-10）、Helm simulate（P1-11） |
| **主流程可用但需补异常闭环** | 任务提交/查询/日志/SSE、训练生命周期、流水线、推理服务、Gateway、IDE、AI 辅助、模型版本/实验数据/导出 |
| **表面实现/未接线（应冻结或补全）** | Webhook 回调、EventBus 消费、Clusters 多集群、Queues 队列 API/调度、Sensors 管理 API、gRPC/proto 生成资产 |
| **不能作为“已完成”验收的功能声明** | 多租户隔离（仅 workspace/repo/project/governance 部分实现）、Helm 默认部署、CI 自动部署、E2E/Lighthouse/跨浏览器验收（脚本未接 CI）、Webhook 回调、多集群调度、gRPC 通信 |