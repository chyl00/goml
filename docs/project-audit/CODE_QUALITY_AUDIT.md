# 代码质量与架构审计（CODE_QUALITY_AUDIT）

- 审计对象：`/home/<deploy-user>/goproject/src/base`（Go 后端 + Vue 3 前端），`HEAD e4ffe35`，2026-12-28
- 审计方式：只读源码阅读 + `go list` 包依赖导出 + 静态 grep 证据核对；本轮**未运行**构建/测试（保持只读）
- 问题字段说明：本文件按质量维度呈现证据；所有问题的标准登记字段（编号、级别、文件、函数、问题、原因、影响、修复建议、修复风险、是否需验证）以 `RISK_REGISTER.md` 中同编号条目为准（唯一事实源，避免多处口径漂移）。

---

## 1. 代码规模与复杂度概览

| 指标 | 数值/事实 | 证据 |
|---|---|---|
| Go 包 | 46 个（internal 32 顶层 + gateway 4 子包 + cmd 2 + gen 8） | `go list ./cmd/... ./internal/... ./gen/...` |
| 大文件（logic） | `exportlogic.go` 770、`governance_logic.go` 677、`tasklogic.go` 660、`traininglogic.go` 637、`iderepositorylogic.go` 602、`ide_helpers.go` 579、`inferencelogic.go` 453、`aiassistlogic.go` 345、`experimentdatalogic.go` 338、`experiment_helpers.go` 298 | 文件统计 |
| 大文件（store） | `task.go` 1172、`ide.go` 744、`experiment.go` 625、`project.go` 396、`inference.go` 310、`training.go` 298、`governance.go` 283、`interfaces.go` 274 | 文件统计 |
| 大文件（handler/worker/gateway） | `taskhandler.go` 467、`iderepositoryhandler.go` 407、`routes.go` 389、`traininghandler.go` 300、`worker.go` 约 1080、`gateway.go` 1401 | 文件统计 |
| 接口复杂度 | `store.Store` 158 个方法、20 处 `any` | `internal/store/interfaces.go` |
| 前端复杂度 | 42 个 `.vue`、26 视图；`IdeView.vue` 1904 行、`ReposView.vue` 830 行；内联 `style="..."` 86 处；`web/legacy` 7 个被跟踪文件 | `wc -l`、grep、`git ls-files` |
| 重复代码基线 | `duplicate_scan.py` 曾报告 `internal/model/inference.go:118 ↔ internal/types/types.go:598` 约 23 行重复（本轮未重跑，待复核） | 前轮基线/脚本 |
| 未提交工作区 | `git status --porcelain` 200 条 | `git status` |
| 测试覆盖 | 有测试包 16 个；**零测试包 16 个**（含 `scheduler, worker, queue, eventbus, webhook, mlflow, migration, bootstrap` 等）；`web` 此前基线 16 文件/69 用例 | 目录扫描 + 前轮基线 |

---

## 2. 架构质量问题（深度分析）

### 2.1 分层与依赖倒置（对应 P2-12）

| 观察 | 证据 | 判断 |
|---|---|---|
| 存储层依赖 HTTP DTO 并运行时断言 | `internal/store/interfaces.go` 导入 `base/internal/types`；`internal/store/task.go` 的 `CreateTemplate` 接收 `req any`，断言 `*types.TemplateReq` 失败返回 `CreateTemplate: unsupported request type` | **架构问题**：存储层不应感知传输 DTO；类型断言把编译期错误推迟到运行期 |
| 业务逻辑依赖传输/网关包 | `logic/batchinferencelogic.go`、`logic/aiassistlogic.go`、`logic/playgroundlogic.go` 直接调用 `svcCtx.Gateway.PlaygroundCall*`；`logic` 包 import `internal/gateway` | **架构问题**：业务层与推理传输层反向耦合，网关无法独立演进 |
| 网关依赖具体存储包 | `gateway/security.go:95` 使用 `store.ErrNotFound`；`gateway/gateway.go` 使用 `store.Store` | **架构问题**：本可通过 ErrNotFound 抽象/接口剥离 |
| DTO 引用外部客户端类型 | `internal/types/types.go` 引用 `internal/mlflow` 的模型类型 | **架构问题**：契约层依赖外部 SDK 数据模型 |
| 宽接口与宽上下文 | `store.Store` 158 方法/20 any；`svc.ServiceContext` 暴露所有基础设施依赖 | **架构问题**：修改/测试任一业务都需理解/构造整个平台依赖；测试替身巨大 |
| 状态机分散、多写路径 | 任务状态在 `store/task.go`（Submit/Complete/WakeDependents）、`scheduler/scheduler.go`（wakeQueued/wakeGang/wakeBlocked/preempt/simulate）、`worker/worker.go`（dispatchOne/reconcileOne/processCancelRequests/requeueStalledTasks）分别修改 | **架构问题**：状态迁移、队列、名额、CRD 之间没有单一协调点，是 P1-03/P1-04/P1-12 的根因 |

### 2.2 后台任务与并发模型（对应 P1-03/04/05/07/08/09/12、P2-01/04）

- 后台循环全部在 `worker.Start` 中按条件启动：`if d.K8s != nil { go runReconcileLoop; go runTraining*; go runPipelineLoop; ... }` 与 `if d.K8s != nil && d.RedisAvailable { go runDispatchWorker }`。**无 K8s 集群时大部分循环不启动**（P1-08）。
- 没有 leader election / PostgreSQL advisory lock / 租约；所有 server 副本都会启动相同后台循环（`bootstrap` 每个副本都调用 `worker.Start`）。默认 Helm replicaCount=1，但 Chart 支持 `replicaCount` 与 HPA；扩容后 Cron、Sensor、Pipeline、Training 派发都会重复触发（P2-01）。
- `time.AfterFunc` 的 `requeueLater` 每 500ms 将 Blocked/Running 未派发任务重新入队，形成无限重试的隐式轮询；同时 `requeueStalledTasks` 每 10s 入队未派发任务，两者都可能产生重复消息；`dispatchOne` 无数据库原子认领（无 `SELECT FOR UPDATE SKIP LOCKED` / CAS `job_name IS NULL`），存在重复派发竞态（P2-04）。
- 后台 goroutine 无全局 WaitGroup；导出、批量推理、Webhook、Gateway 日志记录等 goroutine 没有顶层 recover，panic 会终止进程（Go 运行时语义）（P1-09）。

### 2.3 异常处理与资源生命周期（对应 P1-04/P1-07/P1-09/P2-02/P2-06）

- 训练取消失败路径：`traininglogic.go:293-300` 删除 K8s 资源失败仅 `log.Printf`，随后仍 `UpdateTrainingJobStatus(Cancelled)`；`worker.go` 对账函数无 `cancel_requested` 扫描，注释所称“对账循环按它扫描未清理的取消任务”与实现不符（P1-07）。
- 导出/批量推理：`context.WithTimeout(..., 10*time.Minute)` 用于 `doExport`/逐条推理后，错误分支继续用同一 ctx 调 `SaveExportJob`/`CompleteBatchInference`；超时后 ctx 已取消，最终状态无法落库（P1-09）。
- 任务依赖：`store/task.go:573-597 CheckDeps` 当依赖 ID 不存在时返回 `false, nil`（把缺失当未满足），任务永久 Blocked 且无超时/告警（P2-02）。
- ExperimentData：`experimentdatalogic.go` 创建血缘边失败只日志；再次提交同 ID 在函数开头直接返回已有记录，注释声称“重试创建会幂等补齐”与实现不符（P2-06）。
- 很多 DB/Redis 错误被忽略或只打印日志；任务/训练/推理内部状态与 HTTP 错误信息不统一（P2-14）。

### 2.4 请求处理与输入校验（对应 P0-04、P1-02、P1-10、P2-07/14）

- **文件路径未限制**：`modelversionlogic.go:64,99` + `experiment_helpers.go:95-130`；`exportlogic.go:266,276`；`experimentdatalogic.go` 的 `WeightPath`。用户可控路径被 `os.Stat`、`os.Open`、`io.Copy` 直接读取归档/打包（P0-04，任意本地文件读取）。
- **外部 URL 未限制**：`inferencelogic.go` 对 `external` 后端仅检查 `http://`/`https://` 前缀，无禁止回环/私网/链路本地/DNS 重绑定；`k8s/inference_controller.go:122` 与服务端网关会向该 endpoint 发 HTTP 请求（P1-10）。
- **身份字段信任客户端**：`tasklogic.go:133`、`traininglogic.go` 的 `Submitter: req.Submitter`、流水线/推理 `Creator/Operator` 等字段；`types.SubmitReq` 注释声称缺省从 JWT 取，但 handler 未注入 claims；配额又按 submitter 计数 → 可伪造他人身份或留空绕过配额（P1-02）。
- **Webhook URL 校验存在 DNS rebinding 窗口**：`webhook.go:24-69` 在 ValidateURL 时解析域名并要求公网；实际 HTTP 请求（行 111-127）由默认 Transport 再次解析，攻击者可将域名先解析为公网、发请求时解析到 127.0.0.1/内网；且 `FireWebhook` 未被任何生产代码调用（P2-08）。
- **请求体/查询解析不一致**：`TaskSubmitHandler` 用 `httpx.Parse`（go-zero 对字段必填/类型错误语义与自研解析不同），IDE/导出等用 `decodeJSONBody`（1MB 限制）；`templategalleryhandler.go` / `quickstarthandler.go` 对解析错误 `_ =` 忽略；OpenAI 端点返回 OpenAI 风格错误壳而 `/api/v1` 返回统一 envelope；错误码 422/400/500 语义不统一（P2-14）。
- **错误信息泄漏**：`TaskSubmitHandler` 对 500 直接 `WriteError(..., err.Error())`（`taskhandler.go:36`），可能把 DB/SQL 错误或内部路径返回给客户端（P2-14）。
- **密码重置**：`userlogic.go` 生产模式不发送邮件，token 仅 devResetToken 时返回；若开启 devResetToken，任何人只需知道用户名即可请求重置 token 并接管账号（P2-05）。

### 2.5 资源/文件/事务安全

- `SubmitArray` 逐条插入无事务（`store/task.go:639-678`），失败时已插入部分子任务；`tasklogic.go:79-90` 仅以 `base-0` 存在判断幂等，后续重试直接 200 不补建（P1-06）。
- `Submit` 使用 `INSERT ... ON CONFLICT DO NOTHING` 后未检查影响行数，logic 仍执行 `Queue.Push` 并返回 201；两并发同 ID 请求都可能入队（P1-06）。
- `archiveModelWeight` 固定临时文件 `dst + ".tmp"` 且 `os.Rename` 覆盖；不同任务/并发归档同一 model+version 时可能互相覆盖/损坏（P3 级并发边界，归入 P1-06 或 P3 说明）。
- 导出/归档目录在 `os.TempDir()`：多副本 Pod 不共享、容器重启丢失、无清理策略；下载接口在另一副本会 404（P1-09）。
- 迁移 `038_cleanup_orphan_rows.sql` 含 `DELETE` 清理孤儿数据（见迁移扫描）；每次迁移 job/启动重跑都会执行清理（数据保留风险，应在 REFACTOR_PLAN 中标注复核）。

### 2.6 安全基线

- 认证：登录限流为进程内 map（`authratelimit.go`），多副本下可绕过；`/auth/forgot` 限流与登录限流共用进程内状态；JWT 解析仅断言 `*jwt.SigningMethodHMAC`（`auth.go:85`），未固定 HS256（签发用 HS256，但校验接受 HS384/HS512）；JWT 存 localStorage 无 HttpOnly cookie。
- 网关 API Key：`security.go:93-101` 对 DB 查询非 ErrNotFound 错误返回 `nil,false` → 上层统一 401 invalid api key，数据库故障被误报为密钥无效；`InvalidateAPIKeyCache` 只清当前进程缓存，多副本最长 `keyTTL`（默认 5s）内仍接受已吊销 Key；`ModelsHandler` 调 `g.authenticate` 但丢弃返回的 Identity（`_, status, msg`），未按 Key 的 AllowedModels 过滤模型列表（P2-14）。
- 配置默认值：`configs/config.yml` 提交了 `gateway.apiKeys: [sk-mini-inference-dev]`、`db.password: postgres`、`minioadmin` 等开发默认值；启动校验只拒绝空/默认 auth secret，不拒绝默认 gateway key（P2-11）。
- 安全响应头（CSP/X-Frame-Options 等）本轮未在代码中检索到配置（`gateway.go`/routes 中间件未见）；**待验证**，未作为已确认 Bug 登记。

---

## 3. 代码质量与潜在缺陷（按维度检查）

### 3.1 空值/参数/边界检查

| 检查项 | 结果 | 证据 |
|---|---|---|
| 指针/空值 | 多处依赖调用方判空；`svcCtx.K8s != nil` 检查较普遍；但 `runPipelineLoop`/`runInference*` 等仅在 K8s 非 nil 分支启动；`queue.New(nil)` 返回错误；`limiter`/`ratelimit` nil → fail-open（安全边界） | `limiter.go:42-44`、`ratelimit.go:113-123`、`worker.go:111-116` |
| 请求体大小限制 | `/api/v1` 中 `decodeJSONBody` 1MB；网关 `io.LimitReader(8MB)` 超限不返回 413 而是解析失败 400（语义边界） | `handler/jsonbody.go`、`gateway.go` ChatCompletions |
| 分页边界 | `util.NormalizeListLimit` 归一上限；但 scheduler/worker 固定小 limit 导致饥饿（P1-12）；`ListTasks` offset 字符串 `Atoi` 错误被忽略（`limitN,_ := strconv.Atoi`） | `tasklogic.go:196-200` |
| 数组长度/数量 | `Submit` 校验 `ArraySize` 范围（见 tasklogic 顶部）；数组分支漏 `Resources` | `tasklogic.go:79-111` |
| Pod 资源/副本边界 | `Submit` 限定 replicas≤100、nodePort 30000-32767、type 仅 NodePort/ClusterIP；`Update`/`Scale` 校验弱于 Submit（可写非法 nodePort/type/超大 min/max 副本） | `inferencelogic.go` Submit vs Update |
| 路径边界 | IDE 路径 `normalizeRepoPath` 白名单较严谨；导出 `safeJoin` 校验导出根；权重路径完全缺失边界 | `ide_helpers.go`、`exportlogic.go:49+`、`experiment_helpers.go:95-130` |

### 3.2 异常处理/并发/资源泄漏

- **并发安全**：
  - `store.Task.Submit` 幂等仅靠 `ON CONFLICT DO NOTHING`，未向 logic 返回是否插入（RowsAffected 丢失）→ 并发重复入队（P1-06）。
  - `dispatchOne` 无原子认领；`requeueLater`/`requeueStalledTasks` 双源重复消息；多副本同时消费（P2-04）。
  - 后台循环无 leader/lease；Cron/Sensor 以秒级 ID 生成任务（`<id>-<unix>`），同一秒多副本可竞争同 ID（`ON CONFLICT` 可防重，但会重复 `Queue.Push`），Training/Pipeline 的 MLflow `CreateRun` 无幂等 ID，可重复创建 run（P2-01）。
- **资源泄漏**：
  - 训练取消删除 K8s 资源失败仍置终态且无对账（P1-07）。
  - `dispatchOne` `SubmitCRD` 失败不释放 PG `concurrency_counter` 名额、不重新入队；Redis limiter 已释放但 PG 未释放（P1-04）。
  - `Dispatch` 任务卡 Running 时 `requeueStalledTasks` 不扫描 Running → 永久 Running（P1-03/P1-04）。
  - 迁移/导出/归档无清理策略（P3/设计项）。
- **goroutine 恢复**：
  - `exportlogic.go:154`、`batchinferencelogic.go:70` 均 `go func`/`go l.runBatch` 无 recover；`webhook.Send` 有 recover；`gateway` 日志 goroutine 有 recover? 需复核（未逐行，标待验证）。
  - `runPipelineLoop` 等后台循环的 panic 是否有顶层 recover 未逐行核验（标待验证；K8s controller `reconcileInferenceServices` 有 recover，见 `inference_controller.go:65-70`）。

### 3.3 状态管理与数据一致性

- 任务状态机见 P1-03/P1-04/P1-12；`Transition` 使用 `WHERE phase=$4` 乐观锁并同事务写 `task_event`（正确），`Complete` 同事务释放名额（正确），`RetryFailed` 保留 attempt（正确）——这些是代码中做得较好的点，整改时应保留。
- `WakeDependents`（`store/task.go:506-571`）和 `scheduler.wakeBlocked`（`scheduler.go:404-428`）重复实现“依赖满足→Running”，都未推队列，属于**重复实现 + 状态不一致**（P1-03）。
- `AcquireSlot` 对 `count > limit` 直接 `count = limit`（`store/task.go:385-413`），`wakeGang` 已在调用前跳过 `GangSize > gangLimit` 防泄漏；其他调用方若传 `count > limit` 语义需保护（待核验）。
- 训练 `RetryTrainingJob` 与 `ResetTrainingJobForAutoRetry` 重置状态但 K8s 清理失败仅日志（P1-07）；Pipeline 读改写无事务（P2-01）。

### 3.4 文件/命令/输入安全

- 任意本地文件读取（P0-04）：`archiveModelWeight` 使用 `filepath.Abs` 后直接 `os.Stat`/`os.Open`，未校验是否在 `MODEL_ARCHIVE_DIR` 或权重根目录下，支持 `file://` 前缀；导出同样从 `WeightArchivePath/WeightPath` 复制文件进 zip。攻击者只需 `POST /api/v1/model-versions` 或 `/experiment-data`（角色 `submit`，或直接让已有记录带路径）再 `POST /api/v1/exports` + 下载，即可读取服务进程有权限读取的任意文件（如 `/configs/config.yml`、`/var/run/secrets/kubernetes.io/serviceaccount/token` 等，取决于容器权限）。
- IDE 实验运行构造 `sh -c` 脚本并把 `rawShell` 原样拼入（`ide_helpers.go:354-400` 附近）；该脚本在训练容器中作为命令执行，属于功能设计（用户可自定义训练命令），但若训练镜像/权限未隔离会放大风险；需平台侧对镜像/命令/资源做审批或限制（安全建议，非直接 Bug）。
- Webhook SSRF 防护仅校验时 DNS，存在 rebinding；`inferencelogic` external endpoint SSRF 为直接确认（P1-10）。

### 3.5 日志、错误信息、隐藏副作用

- 大量 `log.Printf` 使用默认 logger，无结构化字段/请求 ID/级别；错误在 worker 循环仅打印不落 `task_event`/告警，运维排障困难。
- `TaskSubmitHandler` 500 返回 `err.Error()`；其他 handler `WriteLogicError` 使用固定 defaultMsg（较好），但解析错误信息如 `"invalid json body"` 与真实校验原因不一致。
- 隐藏副作用：`Store.Complete` 内部调用 `WakeDependents` 修改下游任务状态（存储层产生状态机副作用）；`Submit` 插入 DB 后在 logic 中入队/审计（两步非原子）；导出 `Create` 启动 goroutine 并修改 job 状态（调用返回后后台继续写同一 `ExportJob` 指针副本 `job := *ej`，列表浅拷贝 `TargetIDs` 已复制，但其他切片字段未深拷贝，存在数据竞争风险，见 P1-09 修复建议）。

---

## 4. 测试与工程门禁质量

| 项目 | 现状 | 证据/影响 |
|---|---|---|
| 零测试包 | 16 个：`bootstrap, constants, cron, errcode, eventbus, metrics, migration, mlflow, queue, redisx, scheduler, svc, tracing, types, webhook, worker` | 关键调度/派发/队列/事件/回调整体无单测；`cron` 在 Makefile test-unit 列表但无 `*_test.go` |
| 已有但 CI 漏跑 | `cache, gateway, limiter, provider, ratelimit` | `ci.yml` backend-test 列表未包含；Makefile `test-unit` 也未包含这些包 |
| store 集成测试 | 使用 testcontainers/PG；CI ubuntu runner 依赖 Docker 可用，但无显式服务步骤 | `internal/store/harness_test.go`；CI backend-test 包含 `./internal/store/`，若 Docker/testcontainers 失败将导致构建失败（需 CI 实测） |
| 前端测试 | Vitest 基线 16 文件/69 用例通过（前轮）；E2E/Lighthouse 脚本存在但未入 CI | 无法防回归；`vite build` 存在 CodeMirror 702KB >500KB 告警 |
| 架构门禁 | `check_architecture.py` + `duplicate_scan.py`；脚本有白名单/阈值 | 无法阻止现有类型倒置/重复实现；本轮未重跑脚本 |
| 契约测试 | `routes_consistency_test.go`、OpenAPI `-check`、`proto-check`（无 protoc 时 CI 跳过） | CI 无 `protoc`，proto 语法校验实际跳过（`ci.yml` 中 `command -v protoc` 分支） |
| 仓库卫生 | 200 条未提交/未跟踪变更；`web/legacy` 7 文件 still tracked；旧审计文档/多轮报告混在 `docs/` | 发布不可复现，评审噪音大（P3-01） |

---

## 5. 质量维度核查清单（逐项结论）

| 维度 | 是否存在问题 | 关键结论/编号 |
|---|---|---|
| 空值处理 | 有边界缺陷 | nil 客户端 fail-open（P1-05/P2-14）；worker/pipeline 分支依赖 nil 判断；`ListTasks` offset 解析忽略错误 |
| 参数校验 | 有 | 数组 `Resources` 丢失、Inference Update 校验弱、外部 URL 无 SSRF 约束、模型权重路径无约束 |
| 边界条件 | 有 | 调度 LIMIT 100/created_at DESC 饥饿、训练/导出 20/50/200 条上限、batch >10min 卡住、数组部分失败 |
| 异常处理 | 不足 | 大量 log-only；导出/批量推理 goroutine 无 recover；训练取消失败仍置终态；lineage 边静默失败 |
| 并发安全 | 有 | submit 幂等竞态、dispatch 无原子认领、多副本后台循环无租约、归档 tmp 文件竞争 |
| 线程安全 | 部分 | 内存限流/登录限流/配额的 map 是否有锁未逐行复核（标待验证）；gateway keyCache 有锁；stats 待验证 |
| 资源泄漏 | 有 | PG 并发名额（P1-04）、K8s 训练资源（P1-07）、无 K8s 取消/队列消息（P1-03/P1-08） |
| 文件操作安全 | 有严重问题 | 任意本地文件读取 P0-04；导出路径有 safeJoin 但权重路径绕过；本地 `/tmp` 不共享 |
| 数据一致性 | 有 | 数组部分提交、lineage 漏边、训练取消状态与资源不一致、Pipeline 读改写无事务、事件无 Outbox |
| 状态管理 | 有 | 任务状态机三处分散；无 K8s 模式取消无效；模拟模式可误完成真实任务 |
| 权限与输入安全 | 有严重问题 | IDOR P1-01、submitter 伪造 P1-02、SSRF P1-10、任意文件读 P0-04；`ModelsHandler` 未过滤 AllowedModels；登录限流单副本；JWT 存 localStorage |
| 超时/重试 | 部分不足 | 导出/批量 10min 超时后状态写不回；队列无重试/死信；requeueLater 500ms 忙轮询；AI web 搜索 10s 固定超时（配置项可能未生效，待验证）；DB 连接池 20/5 硬编码（前轮基线待复核） |
| 日志与错误信息 | 有 | 500 直接返回 err.Error（task submit）；worker 仅 log；无结构化日志/请求 ID；大量错误静默 |
| 隐藏副作用 | 有 | 存储层 Complete 触发下游状态迁移；提交 DB 与入队非原子；导出后台修改共享对象副本 |

---

## 6. 已分析 / 未完整分析

- **已重点核验**：配置加载/校验、路由与认证/限流、任务提交/数组/配额/取消、调度器全文件、worker 主要循环、store 任务/训练关键段、训练逻辑、推理逻辑、实验/模型/导出核心、IDE 主逻辑、AI 辅助、gateway security/入口、queue/limiter/ratelimit/eventbus/webhook、CI/Makefile/Docker/Compose/Helm 关键模板、前端入口/API client/日志流。
- **未逐行核验**：`gateway.go` 240-645、900-1401；`governance_logic.go` 220-677；`exportlogic.go` 320-560、620-770；`k8s/controller.go` 与训练清理；`provider/*` 完整实现；`mlflow/*`；`cache/*`；`web/src/views/*` 完整模板与脚本；`web/e2e-ui`；`proto/*` 与 `gen/*` 逐定义；`tests/*`；全部迁移 SQL 逐条 DDL；`internal/util` 全部实现。以上均已明确标注“待验证”，不作为已确认缺陷写入整改承诺。