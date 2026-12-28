# 模块清单（MODULE_INVENTORY）

- 审计基线：`/home/<deploy-user>/goproject/src/base`，`HEAD e4ffe35`，2026-12-28
- 统计口径：Go 包 46 个（`internal` 32 个顶层包 + `gateway` 4 个子包 + `cmd` 2 个 + `gen` 8 个）；前端 42 个 `.vue`、26 个视图。
- 深度标记：**已核验**＝本轮逐行/关键段阅读并有证据；**部分**＝仅读入口/函数清单/引用；**未核验**＝仅按包名/路由/文档归类，结论需后续确认（不能在整改时当作定论）。

## 1. 入口与装配层

| 模块 | 目录/文件 | 核心职责 | 主要类型/函数 | 输入/输出 | 依赖 | 被谁调用 | 职责重叠 / 异常处理不足 | 审计深度 |
|---|---|---|---|---|---|---|---|---|
| 服务入口 | `cmd/server/main.go` | 启动进程 | `main()` | 命令行参数 → 进程生命周期 | `internal/bootstrap` | 操作系统/容器 | 无；仅 29 行，装配全部委托 bootstrap | 已核验 |
| OpenAPI 生成 | `cmd/openapi-gen/` | 生成/校验 `docs/openapi.yaml` | `main`, 生成器 | swagger.Catalog → YAML；`-check` 漂移校验 | `internal/swagger` | CI/Makefile | 无 | 部分 |
| 依赖装配 | `internal/bootstrap/bootstrap.go` | 配置、DB、Redis、K8s、Gateway、MLflow、后台循环与服务装配 | `Run()` | CLI/env/config → `rest.Server` + worker 生命周期 | 几乎所有 internal 包 | `cmd/server` | 启动/降级逻辑与 worker 条件不一致（Redis 降级日志声称 direct k8s 但无实现；无 K8s 模式功能残缺）；保留不可达 dev 分支（122-130 行） | 已核验 |
| 服务上下文 | `internal/svc/servicecontext.go` | 依赖容器 | `ServiceContext`, `GatewayClient` | 依赖注入 → handler/logic | `config, store, k8s, queue, cache, eventbus, mlflow, gateway` | handler、logic、worker | 宽接口/巨上下文，所有逻辑可触达全部基础设施，测试替身困难 | 部分 |

## 2. 接口接入层（handler / 中间件）

| 模块 | 目录/文件 | 核心职责 | 主要类型/函数 | 输入/输出 | 依赖 | 被谁调用 | 职责重叠 / 异常处理不足 | 审计深度 |
|---|---|---|---|---|---|---|---|---|
| 路由与中间件 | `internal/handler/routes.go` | 注册 `/api/v1/*`、`/v1/*`、`/metrics`、`/web`；角色表、认证、恢复、日志、指标、审计 | `RegisterHandlers`, `RoleTable`, `auditMiddleware`, `sseFrameWriter` | HTTP 请求 → handler | `auth, gateway, metrics, errcode` | `bootstrap` | `RoleTable` 与路由注册双处维护（新增路由易漏角色）；公开路由与角色路由边界需测试守护 | 已核验 |
| 业务路由分组 | `internal/handler/business_routes.go` | 第二阶段业务路由注册（模型版本/实验数据/导出/IDE 等） | 路由注册函数 | 路由 → handler | 各 handler | `routes.go` | 路由数量约 129 条业务路由 + OpenAI 兼容接口；与 OpenAPI Catalog 一致性由测试/脚本守护 | 部分 |
| 业务 handler | `internal/handler/*.go`（29 个生产文件） | HTTP 参数解析、调用 logic、封装统一 envelope | `TaskSubmitHandler`, `TrainingCreateHandler`, `Inference*Handler`, `IDERepositoryHandler` 等 | HTTP → `{code,message,data}` | `logic, types, errcode, gateway` | 路由 | 解析方式混用 `httpx.Parse`/`decodeJSONBody`（templategallery/quickstart 忽略错误）；错误码 400/422/500 语义不统一；部分 500 返回 `err.Error()` 可能泄漏内部信息 | 部分（task/auth/error/json/batch/playground/SSE 重点已读） |
| 统一错误响应 | `internal/handler/errorx.go`, `internal/errcode/` | 逻辑错误 → HTTP 状态/envelope | `WriteLogicError`, `WriteError`, `ErrCode` | error → JSON | `store, logic` | handlers | `errcode` 无测试；错误码与 HTTP 状态耦合（422）；映射细节分散在各 handler 的 switch 中 | 已核验 |
| 鉴权限流 | `internal/handler/authratelimit.go`, `internal/auth/auth.go` | JWT 签发/解析、RBAC、登录 IP/账号限流 | `Sign`, `Parse`, `Middleware`, `loginRateLimiter` | Authorization Header → claims / 401/403 | `config` | routes/login | 登录限流为**进程内存态**（单副本失效）；JWT `Parse` 仅检查 HMAC 家族非固定 HS256；角色矩阵与资源归属校验脱节（只验角色不验 owner） | 已核验 |

## 3. 业务逻辑层（logic）

| 模块 | 目录/文件 | 核心职责 | 主要类型/函数 | 输入/输出 | 依赖 | 被谁调用 | 职责重叠 / 异常处理不足 | 审计深度 |
|---|---|---|---|---|---|---|---|---|
| 任务逻辑 | `internal/logic/tasklogic.go` (660 行) | 任务提交/幂等/列表/取消/配额/模板/Cron/审计 | `TaskLogic`, `Submit`, `CancelTask`, `ListTasks`, `checkQuota`, `FireWebhook` | `types.SubmitReq` → `model.Task`/响应 | `store, queue, model, webhook, limiter, metrics` | taskhandler/worker | 数组分支缺 `Resources`、仅查 `base-0` 幂等；`checkQuota` 全表扫描；`FireWebhook` 全仓无调用；`CancelTask` 无 K8s 模式不生效 | 已核验 |
| 训练逻辑 | `internal/logic/traininglogic.go` (637 行) | 训练任务提交、克隆、重试、取消、MLflow 产物回填/成本预估辅助 | `TrainingLogic`, `Submit`, `CancelTrainingJob`, `RetryTrainingJob`, `syncMLflowArtifacts` | `types.SubmitTrainingReq` → TrainingJob/CRD | `store, k8s, mlflow, queue, eventbus` | traininghandler/IDE/worker | 取消删除 K8s 失败仍置 Cancelled 且无对账扫描；`submitter` 请求体可控；跨资源无归属校验 | 已核验 |
| 推理服务逻辑 | `internal/logic/inferencelogic.go` (453 行) | 推理服务 CRUD/扩缩容/发布回滚/统计、外部后端健康探测（K8s 模式下由控制器探测） | `InferenceLogic`, `Submit`, `Update`, `Scale`, `Delete`, `Playground` | 请求 → InferenceService/CRD/响应 | `store, k8s, gateway, types` | inferencehandler/worker | `Update` 对 NodePort/type/replicas 校验弱于 `Submit`；换模型名只清旧缓存不彻底；external endpoint 无 SSRF 防护 | 已核验 |
| 批量推理 | `internal/logic/batchinferencelogic.go` (156 行) | `/v1/chat/completions/batch` 后台逐条调用 | `InferenceLogic.BatchInference`, `runBatch`, `GetBatchInferenceStatus` | HTTP 请求 → 异步结果 | `gateway, store` | batchhandler | goroutine 无 recover、10 分钟超时后仍用同 ctx 落库、无进程重启恢复 | 已核验 |
| 网关治理 | `internal/logic/governance_logic.go` (677 行) | API Key 管理、用量/成本汇总、模型目录、评测、发布/血缘、灰度 | `GovernanceLogic` 等 | DTO → store/网关 | `store, gateway/auth, provider` | governancehandler | API Key 项目/所有者校验仅部分覆盖；用量/配额在网关侧内存/Redis 与 DB 统计可能口径不一致（部分待复核） | 部分（前 220 行 + 函数清单） |
| 模型注册/MLflow 代理 | `internal/logic/modellogic.go` (72 行) | MLflow 模型注册/实验/运行查询 | `ModelLogic` | DTO → `mlflow` | `mlflow, types` | modelhandler 等 | 只做薄代理，无本地归属校验 | 部分 |
| 模型版本管理 | `internal/logic/modelversionlogic.go` (245 行)、`experiment_helpers.go` | 版本标识、消融基线/变量差异、权重归档、对比/归档 | `ModelVersionLogic.Create`, `archiveModelWeight` | `CreateModelVersionReq` → ModelVersion | `store, model, 本地文件系统` | modelversionhandler | 权重路径无根目录约束可读任意文件（P0）；归档写本地临时盘、并发同名版本 tmp 路径竞争；`Version` 自动编号依赖 DB 序号 | 已核验 |
| 实验数据关联 | `internal/logic/experimentdatalogic.go` (338 行)、`experiment_helpers.go` | 实验数据版本登记、全链路元数据、关系边、反查 | `ExperimentDataLogic.Create`, `ListByModel`, `GetLineage`, `enrichOne` | 请求 → ExperimentData/血缘图 | `store, model` | experimentdatahandler | 血缘边插入失败仅日志忽略；幂等重试直接返回旧记录不补边；反查有 N+1 查询风险 | 部分（创建/血缘核心已读） |
| 导出工具集 | `internal/logic/exportlogic.go` (770 行) | 创建导出任务、异步复制权重/元数据/关系映射、生成 zip、下载路径校验 | `ExportLogic.Create`, `executeExport`, `doExport`, `DownloadPath` | ExportReq → ExportJob/zip | `store, 本地文件系统` | exporthandler | 异步 goroutine 无 recover/无恢复；超时后同 ctx 写状态失败卡 Running；权重路径可携带任意本地文件（P0）；产物落单机 `/tmp`；任务/目标无归属校验 | 已核验 |
| IDE 工作空间/仓库 | `internal/logic/ideworkspacelogic.go` (106)、`iderepositorylogic.go` (602)、`ide_helpers.go` (579) | 工作空间、仓库、分支/文件树、提交/回滚/快照、隔离配置、IDE 实验运行 | `IDERepositoryLogic`、`normalizeRepoPath`、`buildExperimentLaunch` 等 | IDE 请求 → PG 存储文件/快照 → 训练任务 | `store, model, traininglogic` | ide*handler | 文件存 PG（非真实 git）、路径白名单较强；实验运行历史提交快照为空时回退当前文件；run ID 映射训练 ID 存在碰撞可能；无归属校验的部分 repo 操作需复核 | 已核验（主逻辑） |
| AI 辅助 | `internal/logic/aiassistlogic.go` (345)、`ai_websearch.go` (146) | 代码审查/生成/补全修复/联网检索增强提示词 | `AIAssistLogic.Assist`, `defaultWebSearch` | AICodeAssistReq → 回答/建议/来源 | `gateway, provider`、DuckDuckGo HTTP | aiassisthandler | 通过内部 `Gateway.PlaygroundCall` 调用，无平台配额/归属；搜索使用外部 HTML 端点（可配置），失败降级 warning；无单元测试覆盖联网解析核心？有 `ai_websearch_test.go` | 部分 |
| 用户与认证逻辑 | `internal/logic/userlogic.go` (255) | 注册/登录/改密/忘记/重置/用户列表 | `UserLogic` | 请求 → User/JWT | `store, auth` | authhandler/userhandler | 找回密码只在 `devResetToken=true` 时返回 token，生产无邮件通道；消费 token 后若改密失败不回滚 | 已核验 |
| 其他轻逻辑 | `authz.go`, `favoritelogic.go`, `dashboardlogic.go`, `quickstartlogic.go`, `templategallerylogic.go`, `webhooktemplatelogic.go`, `costestimatelogic.go`, `auditlogic.go`, `logstream.go`, `pipelinelogic.go` | 项目访问辅助、收藏、仪表盘、快速开始、模板画廊、Webhook 模板、成本估算、审计查询、日志流、流水线 CRUD/重试 | 对应 `*Logic` | DTO → store/k8s | `store, k8s` | 各 handler | `authz.go` 仅被 4 处使用（workspace/repo/project/governance），其余资源无归属校验；`quickstart/templategallery` handler 忽略解析错误；logstream SSE 每个 chunk 直接按行拆帧（跨 chunk 行会拆开） | 部分 |

## 4. 数据访问与领域模型

| 模块 | 目录/文件 | 核心职责 | 主要类型/函数 | 输入/输出 | 依赖 | 被谁调用 | 职责重叠 / 异常处理不足 | 审计深度 |
|---|---|---|---|---|---|---|---|---|
| Store 接口 | `internal/store/interfaces.go` (274 行) | 统一存储抽象 | `Store`（158 个方法、20 处 `any`）、`UserStore` | Go 调用 ↔ SQL | `model, eventbus, types` | logic/worker/scheduler/handler | 接口过宽导致任何业务重构影响面大；**依赖 `internal/types`（HTTP DTO）**；`CreateTemplate` 对 `*types.TemplateReq` 运行时断言，跨层耦合；20 处 `any` 削弱类型安全 | 已核验（统计+关键方法） |
| 任务存储 | `internal/store/task.go` (1172 行) | 任务提交/列表/Transition 乐观锁/Complete/名额/依赖/数组/抢占/取消 | `Submit`, `ListFiltered`, `Transition`, `Complete`, `AcquireSlot`, `WakeDependents`, `SubmitArray`, `CheckDeps`, `RetryFailed` | SQL ↔ Task/事件 | `database/sql, eventbus, model, types` | tasklogic/scheduler/worker | `SubmitArray` 非事务；`WakeDependents` 直接 Blocked→Running 推库但不推队列；`CheckDeps` 缺失上游返回 false,nil；`CreateTemplate` 类型断言；列表按 `created_at DESC` 被调度器当成队列顺序 | 已核验（核心段） |
| 训练存储 | `internal/store/training.go` (298 行) | 训练任务 CRUD/状态/取消/自动重试重置/事件 | `CreateTrainingJob`, `UpdateTrainingJobStatus`, `CancelTrainingJob`, `RetryTrainingJob`, `ListPendingTrainingJobs` | SQL ↔ TrainingJob | `database/sql, model, mlflow`? | traininglogic/worker | 取消请求只置位无对账查询；`UpdateTrainingJobStatus` 与 `ResetTrainingJobForAutoRetry` 的组合需严格状态机保护 | 已核验（关键段） |
| 实验/模型存储 | `internal/store/experiment.go` (625 行) | 模型版本、实验数据、血缘、批量查询 | `CreateModelVersion`, `CreateExperimentData`, `ListExperimentData`, 等 | SQL ↔ model | `database/sql, model` | 对应 logic、导出 logic | 关系写入无事务边界（应用层）；复杂查询需索引验证 | 部分 |
| IDE 存储 | `internal/store/ide.go` (744 行) | 工作空间/仓库/文件/提交/快照/运行/目录 | `IDERepository` 等存储方法 | SQL ↔ model | `database/sql, model` | ide logic | 文件内容存 PG；大型仓库读写性能与锁冲突需验证（部分） | 部分 |
| 推理/治理/项目/用户/流水线存储 | `internal/store/{inference,governance,project,user,pipeline}.go` | 各类 CRUD 与统计 | 对应方法 | SQL ↔ model | `database/sql` | 对应 logic | 大量重复的“查询-拼 SQL-扫描”样板；分页 limit 规范化；统计口径需复核 | 部分 |
| 领域模型 | `internal/model/*.go` | Task/Training/Inference/Experiment/IDE/User/Pipeline 等实体与阶段枚举 | `Task`, `Phase*`, `IsTerminal`, `TrainingJob`, `ModelVersion`, `ExperimentData` 等 | 领域数据 | `time` 等 | 全部 | 与 `types` JSON DTO 存在结构重复（`model/inference.go` 与 `types/types.go` 有 23 行重复基线） | 部分（task 已核验） |
| 契约类型 | `internal/types/types.go` 等 | HTTP 请求/响应 DTO、OpenAPI schema 来源 | 各 `*Req` / `*Resp` | JSON ↔ DTO | `internal/mlflow`（DTO 引用外部客户端类型） | handler/logic/store | 导入 `mlflow` 造成业务 DTO 依赖外部服务模型；`SubmitReq.Submitter` 注释称“缺省从 JWT 取”但无实现 | 部分 |

## 5. 基础设施与运行时模块

| 模块 | 目录/文件 | 核心职责 | 主要类型/函数 | 输入/输出 | 依赖 | 被谁调用 | 职责重叠 / 异常处理不足 | 审计深度 |
|---|---|---|---|---|---|---|---|---|
| 调度器 | `internal/scheduler/scheduler.go` (538 行) | 每 500ms Tick：wakeQueued/wakeGang/wakeBlocked/preempt/simulate/cleanup | `Scheduler.Start`, `tick`, `wakeQueued`, `wakeGang`, `wakeBlocked`, `preempt`, `simulate` | PG Task → Transition/Queue/AcquireSlot | `store, queue, limiter, metrics, config` | `worker.Start`（总是启动） | `wakeBlocked`/`WakeDependents` 直接置 Running 不推队列；所有列表 LIMIT 100 且按创建时间倒序易饥饿；`simulate=true` 时 2s 后任意完成 Running 任务；无主从选举 | 已核验 |
| Worker/后台循环 | `internal/worker/worker.go` (约 1080 行) | 启动/停止：队列消费、Stalled 重扫、训练派发/对账/自动重试、流水线推进、推理派发/外探、Cron/Sensor、取消处理、任务对账 | `Start`, `runDispatchWorker`, `dispatchOne`, `requeueStalledTasks`, `runReconcileLoop`, `reconcileOne`, `processCancelRequests`, `runTraining*Loop`, `runPipelineLoop`, `runInference*Loop`, `FireCronJob`, `checkSensors` | Redis/K8s/PG → 状态迁移/CRD | `store, queue, k8s, mlflow, limiter, cache, config, metrics` | `bootstrap` | `dispatchOne` SubmitCRD 失败不释放 PG 名额、不重新入队；队列消费循环仅 `K8s!=nil && RedisAvailable` 启动；`processCancelRequests` 只在 `K8s!=nil` 分支；多副本无租约；部分列表固定 20/50/100/200 条 | 已核验（主要段） |
| 队列 | `internal/queue/queue.go` (65 行) | Redis List 任务队列 | `Queue.Push/Pop/Len` | taskID ↔ Redis List | `go-redis, constants` | tasklogic/worker | 无消费确认/死信/重试；BRPOP 阻塞消费；Redis 失败即消息丢失（靠不完整的 DB 扫描兜底）；无测试 | 已核验 |
| 限流/配额 | `internal/limiter/limiter.go`, `internal/ratelimit/ratelimit.go` | Redis 并发组令牌、HTTP API 限流 | `Limiter.Acquire/Release`, `RateLimiter.Allow` | Redis 计数 → bool | `go-redis, config` | worker/routes | **fail-open**：nil 客户端/Redis 出错时放行；无测试包覆盖？limiter/ratelimit 有测试但 CI 漏跑；Token 释放/租约依赖进程存活 | 已核验（limiter 全部、ratelimit 1-125） |
| 认证基础 | `internal/auth/auth.go` | JWT、RBAC 校验 | `Sign`, `Parse`, `Middleware`, `RoleTable` | JWT → Claims/401/403 | `config, store` | routes/handler | `Parse` 接受任何 HMAC 算法；`TokenVersion` 查库失败即 fail-closed（正确）；无刷新令牌/吊销列表 | 已核验 |
| 网关核心 | `internal/gateway/gateway.go` (1401 行) + `auth/quota/semcache/stats` | OpenAI 兼容 `/v1/models`、`/v1/chat/completions`、批量接口；API Key 鉴权、身份、限流/配额、语义缓存、Provider 路由、日志统计 | `Gateway`, `ChatCompletionsHandler`, `ModelsHandler`, `PlaygroundCall`, `PlaygroundCallWithIdentity`, `resolveRoutes` | HTTP/内部 → Provider HTTP/SSE | `provider, store, limiter, config, metrics` | routes/batch/playground/AI logic | 限流/并发/配额含进程内存状态（多副本不一致、重启丢失）；语义缓存命中不计配额；`ModelsHandler` 返回全部模型未按 Key 的 AllowedModels 过滤；缓存 Key 5 秒跨副本失效延迟；网关业务调用依赖具体 Store 包取哨兵错误（分层倒置） | 部分（security.go 全读，gateway.go 关键段） |
| Provider 适配 | `internal/provider/*` | Provider 注册、OpenAI 兼容上游、熔断、mock | `Registry`, `NewMockUpstreamHandler`, `Breaker` | 配置 → 路由/HTTP | `config` | gateway | 有单测；熔断/重试细节未逐行核验；CI 未运行该包 | 部分（函数清单+统计） |
| 缓存 | `internal/cache` | Redis 缓存封装 | `Cache`, `New` | key → value | `go-redis` | svc/logic | 有测试；TTL/序列化细节未逐行核验 | 未核验（仅清单） |
| 事件总线 | `internal/eventbus/eventbus.go` (55 行) | 状态变更事件发布到 Redis Pub/Sub | `Publisher.Publish` | Event → Publish | `go-redis` | store.task | 无 Outbox/重试/持久化，发布失败静默；**全仓无 Subscribe 消费者**，事件实际未消费 | 已核验 |
| Webhook | `internal/webhook/webhook.go` (129 行) | 回调 URL 校验 + 异步 POST | `ValidateURL`, `Send` | callbackURL → HTTP POST | net/http | `TaskLogic.FireWebhook`（无调用方） | 仅校验态防 SSRF，执行请求时未重新按解析后 IP 连接，存在 DNS rebinding；重定向已禁；无重试/签名；**功能未接线** | 已核验 |
| K8s 客户端/控制器 | `internal/k8s/*.go` | CRD 类型、Client、Task/Inference 控制器、训练资源清理 | `Client`, `SubmitCRD`, `RunController`, `RunInferenceController`, `DeleteTrainingJobResources` 等 | 模型 → CRD / K8s 状态 → DB（通过 worker） | `client-go` | worker/logic | `SubmitCRD` 先 Get 不存在再 Create，有并发竞争窗口（第二方 AlreadyExists 返回错误）；控制器未全面审读；Inference 控制器外部后端 `probeHTTP` 无 SSRF 私网限制（端点来源同一 P1-10） | 部分（inference controller/client 部分已读） |
| 映射 | `internal/mapping` | 领域 → CRD Spec | 各 `*CRD` 映射 | model → spec | `model, k8s` | worker/logic | 有测试；字段完备性依赖测试 | 部分 |
| MLflow 客户端 | `internal/mlflow` | MLflow REST API 封装 | `Client`, `APIError`, 模型/运行类型 | HTTP ↔ MLflow | `net/http` | logic/worker | 无单测（零测试包）；超时/重试需复核；`types` 直接引用其类型 | 未核验（仅函数清单） |
| Cron | `internal/cron` | Cron 表达式匹配 | `Match` | expr+time → bool | 标准库 | scheduler | **无测试文件**（虽在 Makefile test-unit 列表中）；时区/秒级语义未核验 | 未核验（仅函数清单） |
| 迁移 | `internal/migration`, `migrations/` | 嵌入并执行 SQL 迁移 | `Apply`, `embed.go` | DB → schema | 标准库/database/sql | main `-migrate`、Helm job | 无单测；迁移 038 含清理型 `DELETE`（重跑会删孤儿数据）；重复执行的幂等性靠 SQL 写法 | 部分 |
| 指标/追踪 | `internal/metrics`, `internal/tracing` | Prometheus 指标、OTel 初始化 | `ObserveHTTPRequest`, `ObserveInferenceRequest`, `Init` 等 | 运行时事件 → 指标/span | prometheus/otel | bootstrap/handler/worker/gateway | 无测试；`/metrics` 被 Helm 用作探针（暴露监控与存活语义耦合）；指标路径维度需防高基数（待复核） | 部分（函数清单） |
| OpenAPI/Swagger | `internal/swagger` | 路由 Catalog 与 OpenAPI 文档 | Catalog 定义 | 路由清单 → 文档 | 标准库 | `cmd/openapi-gen`、测试 | 有测试；与路由的双向一致由脚本/测试守护 | 部分 |
| gRPC 基础 | `internal/grpcx`, `proto/`, `gen/` | gRPC 框架选项/重试/健康检查 + 8 proto（8 service/136 RPC） | `DialOptions`, `UnaryClientInterceptor`, `NewServer` 等 | gRPC 配置 ↔ conn/server | grpc/protobuf | 仅测试；生产无引用 | **生成资产与通信基础能力未接入生产**；`gen` 8 文件、proto 8 个；白做了契约与代码 | 部分（函数清单+引用统计） |

## 6. 前端（WebUI）

| 模块 | 目录/文件 | 核心职责 | 主要类型/函数 | 输入/输出 | 依赖 | 被谁调用 | 职责重叠 / 异常处理不足 | 审计深度 |
|---|---|---|---|---|---|---|---|---|
| 前端入口/路由 | `web/src/main.ts`, `web/src/router/index.ts` | Vue App 初始化、路由与登录守卫 | 路由表、`beforeEach` | URL → 视图/重定向 | vue-router, pinia, auth store | 浏览器 | 路由守卫 `fetchMe()` 网络失败时角色为空可能直接 403；全部业务视图懒加载（良好） | 已核验 |
| API 客户端 | `web/src/shared/api/client.ts` | fetch 封装、JWT 注入、envelope 解析、401 处理 | `request`, `downloadFile` | 请求参数 → 数据/抛错 | fetch | 全部视图/store | 无超时/AbortController；非 JSON 响应错误处理粗糙；`downloadFile` 点击后立即 `revokeObjectURL` 在部分浏览器存在下载失败风险 | 已核验 |
| 状态管理 | `web/src/stores/*` | 登录态、用户、偏好等 | `useAuthStore` 等 | API ↔ 组件状态 | pinia, client | 视图/路由 | token 存 localStorage（XSS 场景可窃取）；无 refresh token | 部分（auth 已读） |
| 共享组件与工具 | `web/src/shared/components/*`, `shared/utils/*`, `shared/composables/*` | 通用布局、IDE 编辑器（CodeMirror）、弹窗/图表/日志流、JSON 工具等 | `CodeEditor.vue`, `useLogStream.ts`, `useSSEStream` 等 | props/事件 | Vue, AntDV, CodeMirror | 视图 | `parseObject` 等存在重复实现基线；`useLogStream` 复用了任务/训练日志状态机（良好）；SSE 帧按 chunk 切行；CodeMirror chunk 702 kB | 部分（composable 已读） |
| 业务视图（26 个） | `web/src/views/*.vue` | 任务、训练、推理服务、模型/实验/导出、IDE/仓库、AI 助手、治理、设置等页面 | `IdeView.vue` (1904 行)、`ReposView.vue` (830 行)、`TasksView.vue`、`TrainingView.vue` 等 | store/API → UI | shared/* | 路由 | 大组件（IdeView 单体近 2k 行）维护难；42 个 `.vue` 中 81+ 处内联 `style=`；交互/无障碍覆盖需以 E2E 验证（未入 CI） | 部分（关键视图统计与片段） |
| 静态资产/遗留 | `web/legacy/`, `web/e2e-ui/`, `web/public/` | 旧前端文件（仍被 git 跟踪）、E2E/Lighthouse 脚本 | Playwright/Lighthouse 配置 | — | Playwright/Lighthouse | 人工/未接 CI | `web/legacy` 7 个文件仍 tracked；E2E/Lighthouse 未进入 CI，不能作为合并门禁 | 部分（文件清单/工作流核对） |

## 7. 测试、部署与工程支撑

| 模块 | 目录/文件 | 核心职责 | 主要发现 | 审计深度 |
|---|---|---|---|---|
| 单元测试 | 各 `*_test.go`（16 个测试包；含 `tasklogic_test.go`、`experiment_flow_test.go`、`aiassistlogic_test.go`、`ide_helpers_test.go`、`store/*_test.go` 等） | 逻辑/存储/handler/k8s 单测与 store 集成测试 | 16 个 internal 包零测试（含 scheduler/worker/queue/webhook/eventbus）；store 测试依赖 Docker/testcontainers；CI 漏跑 5 个已有测试包 | 部分 |
| 集成/API 测试 | `tests/`、`tests/integration/test_api.sh` | 端到端 API/集成脚本 | `make test-integration` 无 `TEST_PG_DSN` 时只打 SKIP；CI 未运行；API 脚本依赖服务已启动 | 部分（清单/入口） |
| 架构门禁/重复扫描 | `scripts/architecture/check_architecture.py`, `duplicate_scan.py` | 架构分层/循环依赖/重复代码检查 | 白名单覆盖有限（前轮指出漏包）；`duplicate_scan` 阈值 14 行、允许 2 块重复，model/types 重复基线来自该扫描（本轮未重跑） | 部分（脚本头部） |
| CI/CD | `.github/workflows/ci.yml`, `release.yml`, `Makefile`, `deployments/*`, `helm/*` | 构建、测试、镜像、部署 | 详见 P0-01/P0-02/P0-03 与 P2-09/P2-10：干净检出构建失败、镜像缺 `bin/server`、旧主机/SSH key、缺少 setup、前端 dist 被忽略、Helm 缺 gateway 配置且默认 simulate=true | 已核验（相关行） |
| 文档 | `README.md`, `CHANGELOG.md`, `ITERATION_LOG.md`, `docs/**` | 使用说明、迭代记录、旧审计/方案文档 | 与代码漂移：README 写 `deployments/web`；`docs/project-audit` 旧版已过时；`docs/` 混杂多轮报告/架构规范/旧审计 | 部分 |

---

## 8. 模块职责重叠 / 耦合重点（汇总）

1. **调度职责分散在三处**：`scheduler`（排队/依赖/并发组/抢占/模拟）、`store/task.go`（WakeDependents 直接改 Running、Submit 算初始状态）、`worker`（dispatch/reconcile/requeue/取消），没有单一状态机或统一入队出口，导致 P1-03/P1-04/P1-12。
2. **导出/归档职责横跨 logic 与本地文件系统**：模型版本 logic、实验数据 logic、导出 logic 都直接操作本机路径（无统一存储抽象），造成重复文件复制逻辑与 P0-04 安全问题。
3. **鉴权/归属职责不统一**：`authz.go` 只有 workspace/repo/project/governance 使用；多数平台资源在 logic 层没有任何项目/owner 过滤，路由中间件只做 RBAC 角色校验（P1-01）。
4. **Gateway 同时承担 HTTP 传输、Provider 编排、配额/缓存/统计**（1401 行），并被 `logic` 反向调用（`logic → gateway`），同时 gateway 依赖 `store` 哨兵错误，形成分层倒置/高耦合（P2-11）。
5. **Store 成为超级接口**：158 个方法 + 20 个 `any`，跨任务/训练/推理/实验/IDE/治理/用户全部混合在一个接口中，存储层反向依赖 HTTP DTO（`types`）并做类型断言（P2-11）。
6. **后台循环复制粘贴**：训练派发/流水线/推理派发/Cron/Sensor 都直接写在 `worker.go` 内，缺乏租约/幂等骨架和多副本协调（P2-01）。
7. **部分能力“有壳无实”**：Webhook、EventBus、Clusters、Queues、Sensors、gRPC/proto 未接线或未消费（P2-08/P2-09 及 FUNCTION_AUDIT）。