# 微服务拆分与数据归属方案

- 项目：ML Platform（Go 后端 + Vue 3 WebUI，仓库 `/home/<deploy-user>/goproject/src/base`）
- 文档版本：v2.3（v2.0 设计稿 + 2026-12-28 P0–P4 物理进程拆分与 gRPC 启用 + 2026-12-29 独立镜像部署与文档基线校正）
- 日期：2026-12-29
- 适用阶段：已将单进程模块化单体拆分为「BFF + 7 领域服务 + inference 数据面 gateway + worker」多进程部署，每角色独立 Dockerfile/镜像/容器；数据仍共用单 PostgreSQL 实例、按表归属单写方

---

## 1. 结论与现状边界

### 1.1 目标态一句话

保留一个 **BFF / API Gateway** 承接浏览器、OpenAI 兼容请求与流式 SSE，内部按业务边界拆成 **7 个领域服务**：

`identity`、`task`、`training`、`modelasset`、`inference`、`ide`、`governance`

- 北向（客户端→平台）：继续使用现有 REST `/api/v1/**` 与 OpenAI 兼容 `/v1/**`，**URL、请求体、响应体、错误码保持兼容**。
- 东向（服务间）：使用 gRPC（`proto/**` 包含 7 个服务包 + 公共包、8 个 proto 文件，当前保留 28 个跨服务 RPC，`gen/**` 已生成 Go 桩代码）；BFF 对外 REST 仍以 HTTP 反代为主，gRPC 用于服务端实现、worker→modelasset 调用与 BFF `/readyz` 探活，后续按领域逐步迁移 BFF 调用。
- 数据：每个服务独占自己的表（**共 44 张表、54 个迁移，单一写入方**），禁止跨服务直接 JOIN 或跨库事务，跨服务一致性通过幂等 + 事件最终一致实现（尚共用单个 PostgreSQL `compute` 库）。
- 通信基线：`internal/grpcx` 提供服务发现（DNS / 静态 Endpoints）、round_robin 负载均衡、超时、幂等重试、TLS/mTLS、keepalive、健康检查与 panic 恢复。

### 1.2 已落地 vs 目标态

| 项目 | 当前状态（2026-12-29） | 后续演进 |
|---|---|---|
| 进程形态 | 已物理拆分：BFF + 7 个领域服务 + gateway + worker 共 10 个生产容器；`services/server` 保留 all-in-one 兼容模式 | K8s 独立 Deployment/Service/HPA（目前仅 Compose 生产编排落地） |
| 领域边界 | 独立服务目录 `services/<role>`（`main.go` + `grpcserver/` + 独立 Dockerfile）；`internal/routing` 路由单一事实源；`business_routes.go` 路由同步登记权限与 OpenAPI | 持续收敛跨域调用，新增路由同步权限表与 OpenAPI |
| 数据存储 | 单个 PostgreSQL `compute` 库、44 张表、54 个迁移（001–054） | 按服务拆 schema/实例、Outbox 事件与只读投影（当前仅按表归属逻辑隔离） |
| 服务间调用 | gRPC 已启用：8 个下游 gRPC health、worker→modelasset `RegisterModelFromRun`；BFF REST 仍为 HTTP 反向代理 | 按领域把 BFF 业务路由切到 gRPC 客户端 |
| Proto 契约 | 8 个 proto 文件 / 7 个服务包 + common，28 个跨服务 RPC，buf lint/breaking 门禁与生成物漂移校验 | 随业务演进增量新增 RPC，遵循 gRPC 规范 |
| gRPC 通信基础能力 | `internal/grpcx` + 服务端拦截器（`x-internal-token` 内部令牌、Bearer JWT、health 免鉴权）、生产 mTLS、OTel 传播 | gRPC 指标与结构化日志完善 |
| 事件总线 | `internal/queue` 抽象与 `queue` 表已有；事件订阅尚未按服务拆分 | Outbox + 幂等消费，驱动审计/仪表盘/漂移监控 |
| 部署 | 10 角色独立 Dockerfile/镜像/容器；`deployments/docker-compose.prod.yml` 生产编排，统一入口 BFF :8088 | K8s 拆分部署与 NetworkPolicy |

> 说明：物理进程、独立镜像与独立容器拆分已在 Compose 生产形态落地，但仍是单仓库、单 PostgreSQL 库（按表归属逻辑隔离）、BFF 以 HTTP 反代为主；未实现的部分不虚假声明。

---

## 2. 拆分原则

1. **按业务能力而非技术层拆**：不以“一个 handler 一个服务”拆分，按限界上下文（任务、训练、模型资产、推理、IDE、治理、身份）拆分。
2. **高内聚低耦合**：把同时变化的数据与规则放在同一服务；跨服务只通过稳定 gRPC 契约交互。
3. **数据所有权唯一**：一张表只属于一个服务，只有该服务可写；其他服务持逻辑 ID 引用，不建跨服务外键。
4. **先保兼容再演进**：BFF 维持对外 REST/OpenAI 契约稳定（当前 `docs/openapi.yaml` 122 paths / 168 ops），内部逐步替换为 gRPC，前端无感知。
5. **无循环依赖**：依赖方向固定为 `BFF → 领域服务` 与 `ide → training → modelasset`、`inference → modelasset`、`governance → inference/modelasset`。
6. **可观测、可回滚**：每个阶段支持按服务/按路由灰度开关；出现 5xx、延迟或数据不一致可一键切回进程内实现。
7. **不引入不必要重型依赖**：复用现有 Go 技术栈、PostgreSQL、Redis/队列与 Protobuf，不为了微服务而额外引入服务网格（mTLS/NetworkPolicy 可按部署需要再启用）。

---

## 3. 目标架构与依赖关系

### 3.1 架构图

```
                       ┌──────────────────────────────────────────────┐
  浏览器 / 第三方 SDK   │            BFF / API Gateway                  │
  (REST / SSE / OpenAI)│  JWT 鉴权 · RBAC · 路由 · 聚合 · 限流 · API Key  │
                       └───────┬───────────┬───────────┬─────────────┘
                               │ gRPC      │ gRPC      │ gRPC
        ┌──────────────────────┼───────────┼───────────┼──────────────────────┐
        ▼                      ▼           ▼           ▼                      ▼
 ┌─────────────┐      ┌──────────────┐ ┌───────────┐ ┌──────────────┐  ┌─────────────┐
 │ identity    │      │ task-service │ │ training  │ │ modelasset   │  │ inference   │
 │ users/roles │      │ 任务/模板/   │ │ 训练/流水 │ │ 模型版本/实验│  │ 控制面+数据 │
 │ 密码重置    │      │ Cron/集群/队列│ │ 线/预估   │ │ 数据/血缘/导出│  │ 面 Gateway  │
 └─────────────┘      └──────────────┘ └─────┬─────┘ └──────▲───────┘  └──────┬──────┘
                                              │ 注册版本/数据 │               │ 查版本/血缘
                                              └──────────────┘               │
        ┌─────────────────────────────────────────────────────────────────────┘
        │ 调用 TrainingService.SubmitTraining / CancelTraining
 ┌─────────────┐          gRPC（调用 Training / Inference）              ┌─────────────┐
 │ ide-service │ ───────────────────────────────────────────────────────►│ governance  │
 │ 工作空间/仓 │                 ┌──────────────────────────────────────►│ 项目/审计/  │
 │ 文件/提交/  │                 │                                       │ 仪表盘/评测 │
 │ 实验运行/AI │                 │                                       └─────────────┘
 └─────────────┘                 │
        事件总线（Outbox + queue）：task/training/modelasset/inference ──► audit / dashboard / sensor
```

> BFF 承接全部 7 个服务的北向入口；图中只展开了服务之间的同步依赖。`identity` 只被 BFF 用于登录/注册/令牌校验，其他服务不直接依赖 identity（用户身份通过 BFF 透传的签名 claims/RequestMeta 获取）。

### 3.2 同步依赖矩阵

| 调用方 | 被调方 | 协议 | 典型 RPC / 用途 | 幂等/重试 |
|---|---|---|---|---|
| BFF / API Gateway | identity | gRPC | `Login`、`Register`、`ValidateToken`、`GetCurrentUser`、`ListUsers`、`UpdateUserRoles` | 查询可重试；写操作仅在幂等键保护下重试 |
| BFF / API Gateway | task | gRPC | `SubmitTask`、`ListTasks`、`CancelTask`、`StreamTaskLogs/Progress`、Cron/模板/集群 | 写操作带 `idempotency_key`，流式不自动重试 |
| BFF / API Gateway | training | gRPC | `SubmitTraining`、`CancelTraining`、`RetryTraining`、`CloneTraining`、`SubmitPipeline`、`EstimateTrainingCost` | 同上 |
| BFF / API Gateway | modelasset | gRPC | 模型版本/消融组、实验数据/血缘、导出（含 `DownloadExport` 流） | 导出下载流按调用方 ctx 控制 |
| BFF / API Gateway | inference | gRPC | `InferenceService` 控制面（提交/扩缩容/发布/回滚）+ `GatewayService` 数据面（Chat、Usage、API Key） | 推理请求默认不重试；`ChatCompletions` 为流 |
| BFF / API Gateway | ide | gRPC | 工作空间/仓库/文件/提交/回滚/实验运行/AI 辅助 | 写操作幂等键；AI 辅助可重试只读 |
| BFF / API Gateway | governance | gRPC | 项目、审计、仪表盘、收藏、Webhook 模板、评测、QuickStart | 查询可重试 |
| ide | training | gRPC | `CreateExperimentRun` 提交时调用 `TrainingService.SubmitTraining`；取消时调用 `CancelTraining` | 使用实验运行 ID 作幂等键；无训练侧状态时失败回滚运行状态 |
| training | modelasset | gRPC | 训练完成/流水线评估通过后注册模型版本与实验数据 | 以 `training_job_id` 为幂等键去重；失败重试使用 Outbox |
| inference | modelasset | gRPC | 查询模型版本、实验数据/血缘用于部署与评测溯源 | 只读查询，可重试 |
| governance | inference | gRPC | `Evaluate` 触发评测、查询用量/网关统计 | 评测以 `evaluation_id` 幂等 |
| governance | modelasset | gRPC | 评测关联模型版本与血缘 | 只读/幂等写入 |

依赖方向检查：**无环**（identity 无下游；modelasset 无下游；training→modelasset；ide→training；inference→modelasset；governance→inference/modelasset）。任何新增反向依赖都必须改为事件或由 BFF 聚合，禁止 `modelasset → training` 之类的回指。

### 3.3 异步事件流

| 事件来源 | 事件（示例） | 消费方 | 用途 |
|---|---|---|---|
| task | 任务提交/状态变更/取消 | governance（audit、dashboard） | 审计日志、统计聚合 |
| training | 训练开始/完成/失败/重试、流水线步骤完成 | governance（audit、dashboard）、modelasset（训练完成自动登记草稿元数据，可选） | 审计、仪表盘、训练-模型对账 |
| modelasset | 模型版本创建/归档、导出完成 | governance（audit、dashboard） | 审计、资产统计 |
| inference | 发布/回滚/扩缩容、用量汇总、漂移 sensor | governance（audit、dashboard）、governance 漂移评测 | 运营看板、漂移监控、告警 |

事件一致性要求：

- 业务写库与 Outbox 记录在**同一本地事务**提交；投递器异步发布到队列（`queue` 表或 Redis Stream，复用现有 `internal/queue` 抽象）。
- 消费端以 `event_id` 幂等；允许至少一次投递，不要求 exactly-once。
- 审计/仪表盘数据允许最终一致（秒级延迟）；资金/配额类（若未来引入）必须走同步校验 + 预留额度，不依赖异步事件。

---

## 4. 七服务职责与数据归属

### 4.1 服务总览

| 服务 | 定位 | 自有表（数量） | 已定义 gRPC RPC（跨服务） | 北向主要路由前缀 |
|---|---|---|---:|---|
| identity-service | 身份认证与用户/角色管理 | `users`、`roles`、`role_permissions`、`password_reset_tokens`（4） | `IdentityService`（1：`ValidateToken`） | `/api/v1/auth/**`、`/api/v1/users/**`、`/api/v1/roles` |
| task-service | 通用任务、Cron、模板、集群与队列视图 | `task`、`task_event`、`concurrency_counter`、`cron_job`、`task_template`、`cluster`、`queue`（7） | `TaskService`（7：任务/统计/集群） | `/api/v1/tasks/**`、`/api/v1/cron/**`、`/api/v1/templates/**`、`/api/v1/clusters/**`、`/api/v1/stats`、`/api/v1/quickstart` |
| training-service | 训练任务、训练流水线与成本预估 | `training_job`、`training_job_event`、`training_pipeline`、`pipeline_step`（4） | `TrainingService`（4：查询/列表/取消/重试） | `/api/v1/training-jobs/**`、`/api/v1/pipelines/**`、`/api/v1/training/**` |
| modelasset-service | 模型版本、消融、实验数据/血缘、导出、数据集与 MLflow 适配 | `model_version`、`experiment_data`、`experiment_lineage`、`export_job`、`dataset`、`dataset_version`（6） | `ModelAssetService`（6：版本查询/注册/阶段流转） | `/api/v1/model-versions/**`、`/api/v1/models/**`、`/api/v1/experiment-data/**`、`/api/v1/exports/**`、`/api/v1/datasets/**`、`/api/v1/experiments/**`、`/api/v1/runs/**` |
| inference-service | 推理控制面 + OpenAI 兼容数据面 | `inference_service`、`inference_api_key`、`inference_request_log`、`inference_usage`、`batch_inference`（5） | `InferenceService`（3）+ `GatewayService`（2）= 5 | `/api/v1/inference-services/**`、`/api/v1/inference/**`、`/api/v1/llm/**`、`/v1/**`（OpenAI 兼容） |
| ide-service | 在线 IDE：工作空间、仓库、文件/提交、实验运行、AI 辅助与用户 AI Provider | `workspace`、`repository`、`repo_file`、`repo_commit`、`experiment_run`、`user_ai_provider`（6） | `IdeService`（2：工作空间查询/列表） | `/api/v1/workspaces/**`、`/api/v1/repos/**`、`/api/v1/ai/**` |
| governance-service | 项目配额、审计、仪表盘、收藏、Webhook 模板、推理评测编排 | `project`、`project_members`、`audit_log`、`dashboard`、`favorite`、`webhook_template`、`sensor`、`inference_evaluation`（8） | `GovernanceService`（3：项目/快速开始） | `/api/v1/projects/**`、`/api/v1/audit`、`/api/v1/dashboards/**`、`/api/v1/favorites/**`、`/api/v1/webhook-templates/**` |

> 北向路由按 `internal/routing.ClassifyPath` 与 `swagger.Catalog` 归属；当前 OpenAPI 122 paths / 168 ops。跨服务 gRPC 契约只保留 28 个真实 RPC（见 `docs/grpc-communication-spec.md`），历史全量设计 RPC 已收缩。

### 4.2 逐服务职责与边界

#### 4.2.1 identity-service

- **职责边界**：用户注册/登录/当前用户、密码重置令牌、用户与角色 CRUD、JWT 签发与校验；不保存任何业务资源。
- **核心能力**：登录/注册/找回重置密码、当前用户、用户与角色管理；跨服务 gRPC 仅暴露 `ValidateToken`。
- **依赖关系**：无下游同步依赖；BFF 调用 `ValidateToken` 或本地验签（推荐本地校验 + 吊销版本号校验）。
- **数据表**：`users`（含 token_version 等扩展）、`roles`、`role_permissions`、`password_reset_tokens`。

#### 4.2.2 task-service

- **职责边界**：通用任务生命周期（提交/取消/日志/进度/DAG/统计）、Cron 定时任务、任务模板与画廊、集群注册、并发/队列读取视图。
- **核心能力**：任务提交/取消/日志/进度/DAG/统计、Cron、模板、集群注册；跨服务 gRPC 暴露 `GetTask`、`ListTasks`、`CancelTask`、`GetTaskStats`、`CreateCluster`、`ListClusters`、`DeleteCluster`。
- **依赖关系**：不直接依赖其他领域服务；任务状态事件写入 Outbox 供 governance 消费。
- **数据表**：`task`、`task_event`、`concurrency_counter`、`cron_job`、`task_template`、`cluster`、`queue`。

#### 4.2.3 training-service

- **职责边界**：训练任务全生命周期（提交/查询/取消/重试/克隆/日志流/成本预估）、训练流水线（数据准备→训练→评估→注册）及其步骤状态机。
- **核心能力**：训练提交/查询/取消/重试/克隆/日志流/成本预估与流水线；跨服务 gRPC 暴露 `GetTraining`、`ListTrainings`、`CancelTraining`、`RetryTraining`。
- **依赖关系**：训练或流水线完成后调用 `ModelAssetService` 注册模型版本/实验数据；供 ide-service 与 BFF 调用；事件驱动 governance。
- **数据表**：`training_job`、`training_job_event`、`training_pipeline`、`pipeline_step`。
- **事务边界**：训练状态变更与对应 Outbox 事件同事务；注册模型资产失败时进入重试队列，不回滚已完成的训练。

#### 4.2.4 modelasset-service

- **职责边界**：模型版本与权重归档、消融组与变量差异、实验数据版本与血缘、导出任务（含流式下载）、MLflow 注册模型/实验运行适配只读视图。
- **核心能力**：模型版本、消融、实验数据/血缘、导出、数据集与 MLflow 适配；跨服务 gRPC 暴露 `GetModelVersion`、`ListModelVersions`、`RegisterModelFromRun`、`ListRegisteredModels`、`ListRegisteredModelVersions`、`TransitionModelStage`。
- **依赖关系**：无下游领域服务依赖；被 training、inference、governance、BFF 调用。
- **数据表**：`model_version`、`experiment_data`、`experiment_lineage`、`export_job`、`dataset`、`dataset_version`。
- **文件/权重边界**：权重文件与导出包存共享对象存储或挂载卷，表内只存路径、SHA256、大小与元数据；导出必须附带对应版本完整元数据说明（现行为保持）。

#### 4.2.5 inference-service

- **职责边界**：推理服务控制面（提交/更新/扩缩容/发布/回滚/部署模型版本/血缘/评测）与 OpenAI 兼容数据面（Chat 流式、模型目录、批量推理、网关统计、请求日志、用量、灰度、供应商/模型列表、Playground、API Key）。
- **核心能力**：推理服务控制面、OpenAI 兼容网关、API Key/配额、评测与血缘；跨服务 gRPC 暴露 `GetInferenceService`、`ListInferenceServices`、`GetInferenceLineage` 与 `GatewayService` 的 `Models`、`GetGatewayStats`。
- **依赖关系**：控制面调用 `ModelAssetService` 校验模型版本与追溯血缘；数据面独立扩展，避免推理流量拖垮控制面；供 governance 调用 `Evaluate` 及查询统计。
- **数据表**：`inference_service`、`inference_api_key`、`inference_request_log`、`inference_usage`、`batch_inference`。
- **部署边界**：`InferenceService` 与 `GatewayService` 可同进程部署、独立扩缩；数据面高并发无状态，日志/用量异步落库。

#### 4.2.6 ide-service

- **职责边界**：多工作空间/多仓库隔离、文件读写/目录/移动、提交/回滚/diff、实验运行与训练任务关联、AI 编程辅助与配置。
- **核心能力**：工作空间/仓库/文件/提交/回滚/实验运行/AI 辅助与用户 AI Provider；跨服务 gRPC 暴露 `GetWorkspace`、`ListWorkspaces`，其余能力通过 REST 经 BFF 转发。
- **依赖关系**：`CreateExperimentRun` → `TrainingService.SubmitTraining`；`CancelExperimentRun` → `TrainingService.CancelTraining`。不直接写 `training_job` 表，只保存 `training_job_id` 引用。
- **数据表**：`workspace`、`repository`、`repo_file`、`repo_commit`、`experiment_run`、`user_ai_provider`。
- **隔离规则**：每个仓库独立文件快照/提交历史/依赖配置；实验运行保存 `commit_hash` 快照；跨仓库/跨用户访问在 ide-service 内部完成归属校验，不依赖 BFF 代做。

#### 4.2.7 governance-service

- **职责边界**：项目与配额、审计日志查询、仪表盘配置、用户收藏、Webhook 模板、推理评测编排与质量门禁、QuickStart 步骤、漂移 sensor 配置/读数。
- **核心能力**：项目与成员、审计、仪表盘、收藏、Webhook 模板、推理评测、漂移 sensor、QuickStart；跨服务 gRPC 暴露 `GetProject`、`ListProjects`、`GetQuickStart`。
- **依赖关系**：调用 `InferenceService.Evaluate` 执行评测，调用 `ModelAssetService` 关联模型/血缘；审计与仪表盘数据通过事件异步投影写入，不阻塞业务主链路。
- **数据表**：`project`、`project_members`、`audit_log`、`dashboard`、`favorite`、`webhook_template`、`sensor`、`inference_evaluation`。

### 4.3 44 张表逐一归属

| # | 表名 | 归属服务 | 用途说明 |
|---:|---|---|---|
| 1 | `users` | identity | 用户账号、密码哈希、角色扩展、token 版本 |
| 2 | `roles` | identity | 角色定义与权限描述 |
| 3 | `password_reset_tokens` | identity | 密码重置一次性令牌 |
| 4 | `task` | task | 通用任务主表 |
| 5 | `task_event` | task | 任务事件流水 |
| 6 | `concurrency_counter` | task | 并发配额计数 |
| 7 | `cron_job` | task | 定时任务定义 |
| 8 | `task_template` | task | 任务模板 |
| 9 | `cluster` | task | 注册集群信息 |
| 10 | `queue` | task | 任务队列/调度队列记录 |
| 11 | `training_job` | training | 训练任务主表 |
| 12 | `training_job_event` | training | 训练任务事件 |
| 13 | `training_pipeline` | training | 训练流水线 |
| 14 | `pipeline_step` | training | 流水线步骤 |
| 15 | `model_version` | modelasset | 模型版本、权重归档与指标 |
| 16 | `experiment_data` | modelasset | 实验数据版本与全链路元数据 |
| 17 | `experiment_lineage` | modelasset | 数据/模型/任务/代码血缘边 |
| 18 | `export_job` | modelasset | 模型/数据导出任务 |
| 19 | `inference_service` | inference | 推理服务实例与版本状态 |
| 20 | `inference_api_key` | inference | 推理 API Key 与作用域 |
| 21 | `inference_request_log` | inference | 推理请求日志 |
| 22 | `inference_usage` | inference | 用量统计记录 |
| 23 | `batch_inference` | inference | 批量推理任务 |
| 24 | `workspace` | ide | IDE 工作空间 |
| 25 | `repository` | ide | 仓库及隔离配置 |
| 26 | `repo_file` | ide | 仓库文件内容 |
| 27 | `repo_commit` | ide | 提交记录与快照 |
| 28 | `experiment_run` | ide | IDE 实验运行记录 |
| 29 | `project` | governance | 项目与配额 |
| 30 | `audit_log` | governance | 审计日志 |
| 31 | `dashboard` | governance | 仪表盘配置 |
| 32 | `favorite` | governance | 用户收藏 |
| 33 | `webhook_template` | governance | Webhook 模板 |
| 34 | `sensor` | governance | 漂移监控配置/读数 |
| 35 | `inference_evaluation` | governance | 推理评测结果与门禁 |
| 36 | `role_permissions` | identity | 角色与权限码多对多映射 |
| 37 | `project_members` | governance | 项目成员关系 |
| 38 | `dataset` | modelasset | 数据集注册元数据 |
| 39 | `dataset_version` | modelasset | 数据集不可变版本快照（MinIO 对象 + Schema/行数/分布） |
| 40 | `user_ai_provider` | ide | 用户自定义 AI Provider/模型配置（密钥加密/脱敏） |
| 41 | `ai_conversations` | ide | IDE AI 助手会话元数据 |
| 42 | `ai_messages` | ide | IDE AI 助手消息与上下文 |
| 43 | `model_version_counter` | modelasset | 模型版本号原子递增计数 |
| 44 | `experiment_data_counter` | modelasset | 实验数据版本号原子递增计数 |

**数据归属规则**：

1. 每张表只有一个写入服务；其他服务只持有逻辑 ID（`model_version_id`、`training_job_id`、`evaluation_id` 等），不建跨服务外键。
2. 禁止跨服务 SQL JOIN；列表/详情聚合由 BFF 并发调用多个 gRPC 后拼装，或在读多写少场景由服务维护只读投影（经事件更新，且投影表随消费方归属）。
3. 跨服务写操作采用“本地事务 + Outbox + 幂等消费”；下游失败可重试，不以分布式事务阻塞主链路。
4. 单服务内仍可使用本地事务与外键（如 `repo_file → repository`、`pipeline_step → training_pipeline`）。

---

## 5. 通信与数据流设计

### 5.1 北向 REST/SSE/OpenAI 兼容

- BFF 保留现有 `/api/v1/**` 全部对外语义（当前 `docs/openapi.yaml` 122 paths / 168 ops），以及 `/v1/**` OpenAI 兼容网关。
- `StreamTaskLogs`、`StreamTaskProgress`、`StreamTrainingLogs`、`ChatCompletions`、`DownloadExport` 在 gRPC 层为 server stream，BFF 转为 SSE 或 HTTP chunked 响应，保持前端现有流式消费方式。
- 鉴权：BFF 与各服务对 REST 请求执行 JWT/权限码 RBAC（`internal/auth/route_permissions.go`）；gRPC 服务端拦截器支持 `x-internal-token` 内部服务令牌与 `Authorization: Bearer <JWT>` 用户令牌，并按方法级权限表做二次校验（health 免鉴权；当前 BFF 的反向代理仍透传原始请求与 Authorization，由领域服务独立鉴权）。

### 5.2 东向 gRPC

- 每个服务实现 `gen/<svc>/v1` 中对应 `*Server` 接口，启动时使用 `grpcx.NewServer()` + `grpcx.RegisterHealth(srv, "<svc>")`，监听内部端口（建议 9090）。
- BFF 与依赖方通过 `grpcx.NewClient(grpcx.ClientConfig{...})` 建连；服务发现用 `dns:///`（K8s Headless Service）或静态 `Endpoints`（本地/测试）。
- 详细超时、重试、状态码、元数据、版本兼容与流式约定见《gRPC 通信规范与契约说明》。

### 5.3 典型数据流示例

**训练完成 → 模型版本登记**：
`training-service` 完成训练 → 本地事务更新 `training_job` 状态并写 Outbox（事件 `training.completed`）→ 投递器调用 `ModelAssetService.CreateModelVersion`（幂等键 `training_job_id` + 模型名）→ 成功后记录关联；失败重试按指数退避，管理端可见待重试事件。

**IDE 提交实验运行**：
`ide-service.CreateExperimentRun` 校验仓库/快照 → 调 `TrainingService.SubmitTraining`（`idempotency_key = run_id`）→ 回填 `training_job_id`；若训练服务超时，ide 以 `run_id` 查询/重试幂等提交，避免重复建任务。

**推理部署模型版本**：
`inference-service.DeployModelVersion` → 调 `ModelAssetService.GetModelVersion` 校验版本/权重路径 → 创建/更新 `inference_service` → 失败或超时由控制面按幂等键重试；发布/回滚状态事件写 Outbox 供审计与仪表盘消费。

**AI 评测**：
`governance-service.CreateEvaluation` → 写 `inference_evaluation`（pending）→ 调 `InferenceService.Evaluate` 执行样本集 → 将 `pass_rate`、`avg_latency_ms`、`total_cost` 与门禁阈值比较后写回，并调用 `ModelAssetService` 关联血缘；全过程以 `evaluation_id` 幂等。

---

## 6. 部署架构

> 当前生产落地为单机 Docker Compose 10 容器（见第 9 节）；本节保留 K8s 目标拓扑作为后续演进参考。

### 6.1 目标部署拓扑（Kubernetes）

| 组件 | 部署形态 | 端口/暴露 | 服务发现 | 扩缩容要点 |
|---|---|---|---|---|
| BFF / API Gateway | Deployment | 对外 8088/HTTPS（Ingress），metrics/health 保留 | 集群外入口 | 无状态按 QPS/连接数 HPA |
| identity-service | Deployment | gRPC 9090（ClusterIP） | `dns:///identity-service.<ns>.svc.cluster.local:9090` | 低流量，2 副本 |
| task-service | Deployment | gRPC 9090 | `dns:///task-service.<ns>.svc.cluster.local:9090` | 随任务数水平扩 |
| training-service | Deployment | gRPC 9090 | `dns:///training-service.<ns>.svc.cluster.local:9090` | 控制面副本，训练执行器/worker 另行扩缩 |
| modelasset-service | Deployment | gRPC 9090（`DownloadExport` 流） | `dns:///modelasset-service.<ns>.svc.cluster.local:9090` | 按导出/查询量扩；权重存储用共享对象存储/PVC |
| inference-service | Deployment（控制面 + Gateway 可同镜像分角色） | gRPC 9090；数据面经 BFF 暴露 `/v1/**` | `dns:///inference-service...`、`dns:///inference-gateway...` | 数据面独立 HPA；控制面低副本 |
| ide-service | Deployment | gRPC 9090（AI 辅助可能长耗时，单独超时策略） | `dns:///ide-service...` | 按在线用户/IDE 会话扩 |
| governance-service | Deployment | gRPC 9090 | `dns:///governance-service...` | 按仪表盘/审计查询量扩 |
| PostgreSQL | 每服务独立库或独立 schema（同实例起步） | 5432 | 连接串由 Secret 注入 | 主从/备份按服务拆分后独立治理 |
| Redis / 队列 | 共享基础设施，按 key 前缀/队列名隔离 | 6379 | 环境变量 | 训练/任务事件与缓存隔离命名空间 |
| Prometheus / Grafana | 保留现有监控体系 | — | — | 服务化后每服务暴露 metrics 与 gRPC 指标 |

### 6.2 关键部署约定

1. **服务发现**：K8s 使用 Headless Service（`clusterIP: None`）+ `dns:///`，客户端 `grpcx` 默认 `round_robin` 直接对 Pod IP 负载均衡；本地开发/测试使用静态 `Endpoints` 列表（`mcp-static:///` 内置 resolver）。
2. **安全**：生产环境必须 TLS/mTLS（`grpcx.ClientConfig.TLS` 非空，`Insecure=false`）；K8s 内用 NetworkPolicy 只允许 BFF 与依赖方访问对应服务端口；Secret 通过环境变量/挂载注入，不入日志。
3. **健康检查**：每个服务注册 `grpc.health.v1.Health`（`grpcx.RegisterHealth`），readiness/liveness 调 `Check`；优雅下线前 `SetServingStatus(service, NOT_SERVING)` / `Shutdown()`，等待在途 RPC 完成再 `GracefulStop`。
4. **配置隔离**：每个服务独立 ConfigMap/环境变量；下游地址统一格式 `dns:///<service>.<namespace>.svc.cluster.local:9090`，本地用 `Endpoints`。
5. **滚动升级与兼容**：gRPC 契约只做向后兼容新增（见 gRPC 规范）；先升级提供方（新增字段/RPC），再升级消费方；回滚只回滚消费方或开关，不删除旧字段。
6. **数据迁移**：同一 PostgreSQL 起步时按 schema 分：`identity`、`task`、`training`、`modelasset`、`inference`、`ide`、`governance`；迁移脚本按服务归属拆分目录，禁止跨 schema 外键。拆成独立实例时仅替换连接串与迁移任务，不改业务代码。

---

## 7. 分阶段迁移路线图

> 本节保留初期 Phase 0–4 规划作为设计背景；实际落地以第 9 节为准（10 角色已物理拆分并独立镜像部署，BFF REST 仍以 HTTP 反代为主）。

### Phase 0：契约对齐与通信地基（已完成）

- 路由/权限表/Catalog 三向一致，OpenAPI 生成器与 `docs/openapi.yaml` 同步（当前 122 paths / 168 ops）。
- 8 个 proto 文件、7 个服务包 + common、28 个跨服务 RPC 通过 `protoc`/buf 校验并生成 `gen/**` 桩代码。
- `internal/grpcx` 客户端/服务端基线能力与单测通过。
- 构建门禁：`make openapi-check`、`make proto-check`、全量 Go/前端测试通过。

**退出标准**：`go test ./...` 通过，`openapi-gen -check` 通过，`protoc` 与 `go build ./gen/...` 通过。

### Phase 1：抽离 identity-service 与 modelasset-service（建议先做）

**理由**：identity 依赖最少；modelasset 是训练/推理/治理/IDE 的共同下游且无下游依赖，适合作为第一个被多方 gRPC 调用的服务，验证契约与通信基线。

1. 在现有代码库为两个服务新增 gRPC server 适配层（复用现有 logic/store，先在同一进程监听内部端口，或以 feature flag 控制进程内/gRPC 调用切换）。
2. BFF 针对这两域的路由逐步切到 gRPC 客户端；保持 REST 响应完全一致（契约测试 + OpenAPI 不变）。
3. 拆分数据 schema：为 `users`/`roles`/`password_reset_tokens` 与 `model_version`/`experiment_data`/`experiment_lineage`/`export_job` 建独立 schema/账号；迁移迁移脚本按服务归档。
4. 加入 gRPC 集成测试：`identity.ValidateToken`、`modelasset.CreateModelVersion`、`DownloadExport` 流、非幂等调用不重试。

**退出标准**：两域路由 100% 经 gRPC；错误码与 REST 契约回归通过；可一键切回进程内实现；无跨 schema 查询。

### Phase 2：抽离 task-service 与 training-service

1. training-service 独立 gRPC server；训练完成通过 Outbox 调 modelasset 注册版本/数据。
2. task-service 承接任务/Cron/模板/集群；原 `worker`/`scheduler` 通过任务事件与控制面解耦。
3. ide-service 的 `CreateExperimentRun` 切换到 `TrainingService.SubmitTraining/CancelTraining`（幂等键 `run_id`）。
4. 审计/仪表盘改为事件投影，移除业务写路径中的同步审计双写。

**退出标准**：训练提交/取消/重试/克隆、流水线、任务日志/进度流经 gRPC 或事件正常；训练→模型登记端到端用例通过；无循环依赖。

### Phase 3：抽离 inference-service（控制面 + 数据面）

1. `InferenceService` 控制面独立；`GatewayService` 数据面独立扩容，OpenAI 兼容 `/v1/**` 由 BFF 转发至数据面。
2. `ChatCompletions` 流式与 `BatchInference` 在 BFF 转 SSE/HTTP 的链路压测通过。
3. API Key、用量、请求日志异步落库；限流/配额在 BFF 与数据面双层校验。
4. governance 的 `Evaluate` 与用量统计切到 gRPC。

**退出标准**：OpenAI 兼容接口回归（请求/SSE/错误格式）通过；数据面独立 HPA 生效；长流不因默认超时被截断。

### Phase 4：抽离 ide-service、governance-service，收敛为 BFF

1. ide-service 独立（文件/提交快照与训练任务解耦）；governance-service 独立（审计/仪表盘/评测/项目）。
2. 原单体仅保留 BFF（鉴权、路由、聚合、SSE/OpenAI 协议转换、限流）；删除进程内跨域直接调用。
3. 清理冗余代码与临时开关；按服务拆分 CI 构建矩阵，独立镜像与部署。

**退出标准**：7 个服务均可独立构建/部署/扩缩；BFF 无业务 SQL；全链路可观测（request_id 贯穿）；回滚演练通过。

### 迁移风险与回滚策略

| 风险 | 缓解措施 |
|---|---|
| 契约漂移导致前端 4xx/5xx | 三向一致性测试 + `openapi-gen -check` + BFF 契约回归；灰度切流按路由维度 |
| 跨服务数据不一致 | 本地事务 + Outbox + 幂等键；对账任务（training↔model_version、inference↔model_version） |
| 延迟放大 | 默认 3s RPC 超时、BFF 聚合并发执行、读多写少缓存；gRPC 连接复用与 `round_robin` |
| 服务化后故障扩散 | 超时/重试白名单、限流、熔断降级（读多可回退缓存或部分响应）；避免无界重试 |
| 数据拆分事故 | schema 按服务隔离、先读双写校验再切换、每阶段可回滚连接串；迁移前全量备份 |
| 回滚困难 | 每阶段 feature flag 支持按领域切回进程内；“先加新路径、后删旧路径”，不原地改契约 |

---

## 8. 验收清单（与拆分目标对应）

- [x] 7 个领域服务边界、职责、数据归属明确，44 张表全部有唯一归属。
- [x] 8 个 proto 文件、7 个服务包 + common、28 个跨服务 RPC 的 proto 契约定稿并通过 buf/protoc 检查。
- [x] `internal/grpcx` 提供服务发现、负载均衡、超时、重试、健康检查、panic 恢复并通过测试。
- [x] REST 契约（122 paths / 168 ops）由 `docs/openapi.yaml` 固化且可校验漂移。
- [x] 7 个领域服务 + gateway + worker + BFF 独立进程、独立 Dockerfile/镜像并部署到生产 Compose。
- [x] 服务间 gRPC 启用（health、worker→modelasset `RegisterModelFromRun`、BFF `/readyz` 探针）。
- [ ] 每服务独立 schema/实例迁移与 Outbox 事件化（当前仍单库按表归属逻辑隔离）。
- [ ] BFF 全部业务路由切到 gRPC 客户端、K8s 独立 Deployment/HPA 与回滚演练。

> 说明：未勾选项属于后续演进；当前生产已按 10 角色容器运行，不虚假声明尚未完成的拆库/K8s 化。
---

## 9. v2.1 物理拆分落地记录（2026-12-28，P0–P4）

> 数据基线更新（2026-12-31）：54 个迁移、44 张表（含 dataset/dataset_version/role_permissions/project_members/user_ai_provider、AI 对话持久化与版本计数表）、OpenAPI 122 paths / 168 ops。

### 9.1 实际采用方案

- **单仓库多角色二进制**：`internal/bootstrap.RunRole(role, ...)` 按角色装配；`services/<role>` 为每个角色独立目录（`main.go` + 领域服务专属 `grpcserver/`）；`services/server` 保留 `role=all` 单进程兼容。
- **路由单一事实源**：`internal/routing` 定义 7 个领域角色与 `ClassifyPath`；`handler.RegisterRoutesForRole` 按角色只注册归属本域的业务路由、公共 auth 路由（identity）与 `/v1`,`/v2`（gateway）。
- **BFF 统一入口**：`role=bff` 无状态运行，不访问数据库；内嵌 Web UI（`/web/`），以 `httputil.ReverseProxy` 按 `routing.ClassifyPath` 将 `/api/v1/**` 转发到对应领域服务，`/v1`,`/v2` 转发到 gateway（`FlushInterval=-1` 支持 SSE）；服务地址由 `IDENTITY_URL`/`TASK_URL`/`TRAINING_URL`/`MODELASSET_URL`/`INFERENCE_URL`/`IDE_URL`/`GOVERNANCE_URL`/`GATEWAY_URL` 配置。
- **worker 独立**：`role=worker` 只跑后台循环与 K8s 控制器，仅暴露 `/healthz` `/readyz`（`:8090` 宿主机端口）。
- **镜像与编排**：每个角色目录提供独立 `services/<role>/Dockerfile`，分别构建 `mini-compute-platform/<role>:<tag>`（镜像内仅含本角色二进制与配置）；`deployments/docker-compose.prod.yml` 按角色独立使用对应镜像启动 10 个容器，并映射宿主机端口 8081–8090；Prometheus 抓取全部角色 `/metrics`。详见 9.8。

### 9.2 运行角色与直连入口（60 服务器，Tailscale 100.74.90.37）

| 角色 | 容器名 | 宿主机端口 | 职责路由前缀 |
|---|---|---:|---|
| bff | compute-bff | 8088 | 统一入口 `/web/`、`/api/v1/**`、`/v1`,`/v2`、健康检查 |
| identity | compute-identity | 8081 | `/api/v1/{auth,users,roles,permissions,user-preferences,...}` |
| task | compute-task | 8082 | `/api/v1/{tasks,cron,templates,clusters,stats,form-options,quickstart,...}` |
| training | compute-training | 8091 | `/api/v1/{training,training-jobs,pipelines,...}` |
| modelasset | compute-modelasset | 8084 | `/api/v1/{models,datasets,model-versions,experiments,runs,experiment-data,exports,...}` |
| inference | compute-inference | 8085 | `/api/v1/inference-services/**`、`/api/v1/inference/**`（除 evaluations）、`/api/v1/llm/**`、`/api/v1/models/:n/versions/:v/deploy` |
| ide | compute-ide | 8086 | `/api/v1/{workspaces,repos,ai}/**` |
| governance | compute-governance | 8087 | `/api/v1/{projects,audit,dashboards,favorites,webhook-templates}/**`、`/api/v1/inference/evaluations/**` |
| gateway | compute-gateway | 8089 | `/v1/**`（OpenAI 兼容）、`/v2/**`（Triton） |
| worker | compute-worker | 8090 | 后台循环与 K8s 控制器（仅健康检查） |

### 9.3 阶段验收状态

- [x] P0 路由归属单一事实源 `internal/routing` + handler 全路由归属回归测试 + 架构门禁登记。
- [x] P1 角色化 bootstrap、BFF 代理、worker 独立健康端口、全角色 `services/*` 入口。
- [x] P2 7 个领域服务路由隔离与覆盖回归测试（每个领域至少拥有业务路由）。
- [x] P3 多角色镜像、compose 10 个服务编排、Prometheus 全角色抓取、CI 多命令构建与部署更新。
- [x] P4 本地 `go build ./services/...`、`go test ./services/... ./cmd/... ./internal/...`、架构门禁与 BFF 启动冒烟通过；文档同步为 40 表 / 122 paths / 168 ops。

### 9.4 后续（未在本轮改变）

- 仍为单 PostgreSQL 库逻辑拆分，未拆库。
- BFF 的 REST/OpenAI 数据面仍通过 HTTP 反向代理转发（保证对外契约零变更）；gRPC 已在服务端与核心服务间调用启用（见 9.7）。
- 各服务已拆分为独立镜像，但仍共用同一份 Go 代码仓库、`vendor/` 与构建上下文（共享 `internal/` 公共层），尚未拆仓/拆库；9.9 已按角色按需装配依赖（不再所有进程初始化全部外部客户端）。

### 9.5 生产部署与 CI（现行）

- **编排文件**：`deployments/docker-compose.prod.yml`（10 个平台角色服务 + `postgres` / `redis` / `minio` / `mlflow` / `prometheus` / `alertmanager` / `grafana`，可选 `vllm` profile）；每个角色使用独立 `services/<role>/Dockerfile` 与独立镜像 `mini-compute-platform/<role>:${<ROLE>_IMAGE_TAG:-latest}`，镜像内置 `ENTRYPOINT ["/app/<role>"]`。
- **手动部署流程**（部署目录 `/home/<deploy-user>/goproject`）：
  1. `docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --wait postgres redis` 拉起数据库/缓存；
  2. `docker compose ... build bff identity task training modelasset inference ide governance gateway worker` 按角色构建 10 个独立镜像；
  3. `docker compose ... run --rm --no-deps bff -migrate=all` 执行内嵌迁移（BFF 镜像入口支持 `-migrate`）；
  4. `docker compose ... up -d --remove-orphans --force-recreate bff identity task training modelasset inference ide governance gateway worker` 启动 10 角色；
  5. `docker compose ... up -d --force-recreate prometheus alertmanager grafana mlflow minio` 刷新监控与基础设施；
  6. 健康检查：`http://127.0.0.1:8088/healthz`、`http://127.0.0.1:8088/web/` 以及各角色 `8081–8090/healthz`。
- **CI/CD**（`.github/workflows/ci.yml`）：`backend-lint`（架构门禁、gofmt、web 构建、go vet、`go build ./services/...`、OpenAPI drift、proto）、`backend-test`（`go test -race ./services/... ./cmd/... ./internal/...`）、`frontend-lint`、`docker-build`（循环构建 11 个角色独立镜像 `mini-compute-platform/<role>:<sha|latest>` 与 mlflow 镜像）、`deploy`（60 服务器 self-hosted runner）。`deploy` 通过 GitHub API tarball 拉取源码快照（规避 60 直接访问 codeload 超时），rsync 同步时排除 `.git`、`web/node_modules`、`web/dist`、`docs/`、`/inference/`、`/training/`、`deployments/loadtest/`、`bin/`、`deployments/.env` 与 metrics token 文件；随后执行迁移、启动 10 角色并校验 BFF `/healthz`、`/web/` 与 `/readyz`（下游 gRPC health）。
- **监控**：`deployments/prometheus.prod.yml` 单 job `compute-server` 抓取 `bff:8088` 及 8 个领域服务 `:8080`，统一 Bearer token（`deployments/.prometheus_metrics_token`）；`vllm:8000` 为可选 profile job。
- **验证记录**：60 服务器上 10 个容器（`compute-bff/identity/task/training/modelasset/inference/ide/governance/gateway/worker`）均 Up，对应 `8088/8081/8082/8091/8084/8085/8086/8087/8089/8090` 健康检查全部 200；BFF 统一入口 `http://100.74.90.37:8088/web/`（Tailscale）可访问并已通过管理员登录验证关键 API。

### 9.6 文档同步与清理（2026-12-28 / 2026-12-29）

- 2026-12-28 已删除 46 个过时/一次性文档（`docs/project-audit/` 全部阶段性审计/对标/调试报告，以及 `api-alignment-report.md`、`architecture-audit-2026-12.md`、`feature-roadmap.md`、`issue-register-2026-12-28.md`、`optimization-roadmap-2026-12-28.md`、`platform-alignment-matrix.md`、`platform-compliance-audit.md`、`project-audit-report.md`、`technical-documentation.md`、`web-ui-rewrite.md` 等）。
- 2026-12-29 再次清理设计与审计类过期文档：删除 `docs/stage-b-optimization-plan.md`、`docs/stage-c-optimization-plan.md`、`docs/architecture.md`、`docs/architecture/ARCHITECTURE_REFACTORING_PLAN.md`、`docs/architecture/duplicate-scan-*.md`、`docs/architecture/SHARED_MODULE_CHANGELOG.md`、`docs/user-field-validation.md`、`docs/benchmark-report.html` 与根目录 `ITERATION_LOG.md`。
- 保留并同步现行文档：`README.md`、`AGENTS.md`、`CHANGELOG.md`、`docs/manual.md`、`docs/integration.md`、`docs/troubleshooting.md`、`docs/platform-runbook.md`、`docs/microservice-split.md`、`docs/grpc-communication-spec.md`、`docs/ide-workspace.md`、`docs/experiment-management.md`、`docs/architecture/SHARED_MODULE_GUIDELINES.md`、`web/README.md`、`web/src/shared/README.md`、`deployments/loadtest/README.md`；契约与图示保留 `docs/openapi.yaml`、`docs/architecture.svg`。

### 9.7 服务目录拆分与 gRPC 启用（2026-12-28 第二轮）

- **目录拆分**：服务入口从根 `cmd/<role>/main.go` 迁至独立目录：
  ```
  services/
    server/        all-in-one 兼容入口（role=all，注册全部 HTTP 路由 + 全部 gRPC 服务）
    bff/           HTTP 统一入口与反向代理（不暴露 gRPC 业务服务）
    identity/      main.go + grpcserver/（ValidateToken）
    task/          main.go + grpcserver/（GetTask/ListTasks/CancelTask/GetTaskStats/Clusters CRUD）
    training/      main.go + grpcserver/（GetTraining/ListTrainings/CancelTraining/RetryTraining）
    modelasset/    main.go + grpcserver/（RegisterModelFromRun/GetModelVersion/ListModelVersions/Registered Models/TransitionModelStage）
    inference/     main.go + grpcserver/（GetInferenceService/ListInferenceServices/InferenceLineage + GatewayService.Models/GetGatewayStats）
    ide/           main.go + grpcserver/（GetWorkspace/ListWorkspaces）
    governance/    main.go + grpcserver/（GetProject/ListProjects/GetQuickStart）
    gateway/       main.go + grpcserver/（GatewayService gRPC）
    worker/        后台循环与 K8s 控制器（通过 gRPC 调用 modelasset）
    internal/rpcutil/  服务目录侧 gRPC 错误映射与 proto 转换
  cmd/openapi-gen/ 仅保留开发工具
  ```
- **gRPC Server 装配**：`internal/bootstrap/grpc.go` 按角色注册 `gen/` 服务实现与 `grpc.health.v1.Health`，监听 `GRPC_ADDR`（默认 `:9090`，`off` 关闭）；`bootstrap.RunRole` 在 HTTP Server 前启动 gRPC 并随信号优雅停止（`GracefulStop`，5s 超时后 `Stop`）。
- **鉴权**：统一 unary/stream 拦截器；health 免鉴权；服务间携带独立的 `x-internal-token`（来自 `INTERNAL_RPC_TOKEN`，禁止复用 `AUTH_SECRET`，常量时间比较；认证后注入显式 `Internal=true` 主体，并按方法级权限表做 RBAC，未登记方法默认拒绝），外部/透传身份使用 `Authorization: Bearer <JWT>` 校验并注入 claims。
- **实际服务间调用**：worker 训练流水线 `register` 步骤优先经 `modelasset-service.RegisterModelFromRun` 注册 MLflow 模型版本（metadata 携带 `x-internal-token`），失败时记录日志并回退直连 MLflow；BFF `/readyz` 用 `grpcx.NewClient` 并发探活 8 个下游 gRPC health，任一失败返回 503。
- **部署**：每角色 `services/<role>/Dockerfile` 构建 `./services/<role>` 为独立镜像；compose `x-domain-env` 包含 `GRPC_ADDR: ":9090"`、`x-domain-service` 增加 `expose: ["9090"]`（不映射宿主机）；BFF 设置 `GRPC_ADDR: "off"` 与 8 个 `*_GRPC_ADDR` 指向 `<role>:9090`；worker 设置 `GRPC_ADDR: "off"`、`MODELASSET_GRPC_ADDR=modelasset:9090`。
- **BFF 仍以 HTTP 反代为主**：本轮保证现有 REST 路径与响应不变；gRPC 承载服务端提供 + worker→modelasset 调用 + 就绪探针，后续可按领域逐步把 BFF 路由切到 gRPC 客户端。

### 9.8 每角色独立镜像打包与部署（2026-12-29）

- **独立 Dockerfile**：`services/{server,bff,identity,task,training,modelasset,inference,ide,governance,gateway,worker}/Dockerfile` 各自构建，仅编译并打包本角色 `/app/<role>`，运行镜像仍为 `distroless/static-debian12:nonroot`，仅包含单个二进制与 `/configs/config.yml`。
- **镜像标签**：统一仓库前缀 + 角色名：`mini-compute-platform/<role>:<tag>`（如 `mini-compute-platform/bff:latest`、`mini-compute-platform/modelasset:<sha>`）；compose 支持 `BFF_IMAGE_TAG`、`IDENTITY_IMAGE_TAG`、`TASK_IMAGE_TAG`、`TRAINING_IMAGE_TAG`、`MODELASSET_IMAGE_TAG`、`INFERENCE_IMAGE_TAG`、`IDE_IMAGE_TAG`、`GOVERNANCE_IMAGE_TAG`、`GATEWAY_IMAGE_TAG`、`WORKER_IMAGE_TAG` 分别固定或升级某服务版本（默认 `latest`）。
- **compose 改造**：`deployments/docker-compose.prod.yml` 移除统一镜像与 `entrypoint` 覆盖，每个服务声明自己的 `image` + `build.dockerfile`；worker 不再声明 9090 暴露并显式设置 `GRPC_ADDR=off`；`deployments/docker-compose.yml` 本地 all-in-one 改引用 `services/server/Dockerfile`；删除旧的 `deployments/Dockerfile.runtime` 与 `deployments/Dockerfile`。
- **CI/Release 改造**：
  - `.github/workflows/ci.yml` 的 `docker-build` 循环构建 11 个角色镜像（同时打 `<sha>` 与 `latest` 标签）；
  - `deploy` 在 60 上按角色构建 10 个生产镜像，执行 `run --rm --no-deps bff -migrate=all`，再 `up -d --remove-orphans --force-recreate` 重建平台容器并校验 `/healthz`、`/web/`、`/readyz`；
  - `.github/workflows/release.yml` 改为角色矩阵，为每个角色推送多架构 GHCR 镜像 `ghcr.io/<owner>/mini-compute-platform/<role>`。
- **独立升级方式**：修改单个服务后只需重建该镜像并单独重建容器，例如
  ```bash
  docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml build task
  docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --no-deps --force-recreate task
  ```
  也可在 `.env` 中设置 `TASK_IMAGE_TAG=<tag>` 指向不同版本实现灰度/回滚。
- **边界**：已实现独立构建、独立镜像与独立容器部署；代码层仍是单仓库（共享 `internal/`、`gen/`、`vendor/` 与构建上下文）。Web UI 嵌入通过 `embed_web` 构建标签收敛到 `bff` / `server` 两个角色，其余 9 个角色镜像不再执行 `npm ci && npm run build`，也不依赖 `web/dist`；尚未拆分为独立代码仓库/Go module。
- **前端嵌入 build tag（2026-12-29）**：`web/embed.go` 增加 `//go:build embed_web`，未启用标签时由 `web/embed_stub.go` 提供空文件系统占位。仅 `bff` / `server` 的 Dockerfile 保留 Node builder 阶段并以 `-tags embed_web` 编译；其余 9 个角色移除 Node 阶段与 `web/dist` 拷贝，镜像构建不再执行 `npm ci && npm run build`。CI 在完成 web 构建后以 `-tags embed_web` 执行 vet/build/test，确保内嵌路径仍被验证；本地需 Web UI 时使用 `make build` 或 `go run -tags embed_web ./services/server`。

### 9.9 gRPC/内部架构阶段 2/3 收口（2026-12-29）

- **Proto 契约收缩与 buf 门禁**：8 个 proto 文件（7 个服务包 + common）仅保留 28 个真实跨服务 RPC（identity 1 / task 7 / training 4 / modelasset 6 / inference 3 / gateway 2 / ide 2 / governance 3）；消息定义暂保留以降低调用方风险；新增 `proto/buf.yaml`（STANDARD lint + FILE breaking）与 `proto/buf.gen.yaml`；`Makefile` 新增 `proto-lint`/`proto-breaking`/`proto-check`，CI `backend-lint` 安装 buf v1.50.0 与 protoc 插件、执行 lint/descriptor、PR 对比 `origin/main` 做 breaking 检查并校验 `gen/` 无漂移。
- **Store 强类型与哨兵错误下沉**：新增叶子包 `internal/domainerr` 统一定义共享哨兵（NotFound/IllegalTransition/NoSlot/CommitConflict/User/Role 等），handler、logic 与 `services/internal/rpcutil` 不再依赖 `internal/store`；新增 `internal/model/cluster.go`，`ClusterStore` 返回强类型 `*model.Cluster`/`[]*model.Cluster`，移除 `any` 断言。架构门禁登记 `domainerr` 并禁止 handler/rpcutil 导入 store。
- **logic 领域拆分**：MLflow Model Registry 从 `TrainingLogic` 拆到 `internal/logic/modelregistrylogic.go`（`ModelRegistryLogic`）与 `internal/handler/modelhandler.go`，modelasset-service 只消费 ModelRegistryLogic。
- **按角色装配依赖与 bootstrap 瘦身**：`internal/bootstrap/modules.go` 以 `roleModules` 表按角色开启 DB/UserStore/Redis/K8s/MLflow/ObjectStore/Gateway/AIProviders/Queue/WorkerRuntime/Events/ModelRegistrar/GatewayStats；bootstrap 仅按需构造连接与客户端，REST Server 依赖 go-zero 内置优雅停机，移除硬编码 sleep 与重复 Stop。
- **Worker 拆分与高可用**：原 1206 行 `internal/worker/worker.go` 拆为 `worker.go` + `metrics_worker.go`/`task_worker.go`/`training_worker.go`/`inference_worker.go`；`Group` 管理所有后台 goroutine 与延迟任务（`After` 绑定生命周期、panic recover、`WaitTimeout` 超时主动取消），`requeueLater` 纳入 Group；新增 `store.LeaderElector`（PostgreSQL 会话级 advisory lock `pg_try_advisory_lock(hashtextextended(...))`），多副本 worker 仅 leader 运行循环，其余 standby 退避重试并在 leader 断连后接管。
- **Gateway 拆分**：原 1673 行 `internal/gateway/gateway.go` 拆为 `gateway.go`/`models.go`/`quota_runtime.go`/`helpers.go`/`upstream.go`/`chat_completions.go`/`playground.go`，对外行为与测试保持不变。
- **全链路追踪**：`tracing.Init` 始终注册 W3C TraceContext/Baggage propagator；`grpcx` unary/stream 服务端/客户端拦截器创建/传播 OTel span 并以当前 span 的 traceparent 写入 metadata；BFF 代理接入 `otelhttp.NewHandler`/`NewTransport` 并透传当前 span traceparent；gateway、MLflow、AI Provider 与 WebSearch HTTP 客户端统一接入 `otelhttp.NewTransport`。
- **mTLS**：`config.GRPCTLSConfig`（`GRPC_TLS_ENABLED`/`CERT_FILE`/`KEY_FILE`/`CLIENT_CERT_FILE`/`CLIENT_KEY_FILE`/`CA_FILE`/`SERVER_NAME`）；`grpcx.LoadServerTLSConfig` 强制校验客户端证书、`LoadClientTLSConfig` 校验服务端；静态端点缺失 `ServerName` 时按 endpoint 主机名自动推导；生产环境启动强制 `grpcTls.enabled=true` 且证书有效；compose 挂载 `deployments/certs` 到 `/etc/grpc-tls`，CI 与 `scripts/gen_grpc_mtls_certs.sh` 幂等生成 CA/server/client 证书（目录不入库）。
- **PostgreSQL schema/权限隔离**：新增 `database.schema`（`DB_SCHEMA`，默认 `public` 兼容既有库）通过 DSN `search_path` 注入，迁移前 `EnsureSchema` 幂等建 schema；生产应用容器改用最小权限角色 `ml_app`（`DB_APP_PASSWORD`，仅 DML、无 DDL/超级权限，`scripts/setup_db_app_role.sh` 创建并授予当前 schema 表/序列权限及默认权限），迁移/DDL 由部署流程以 `postgres` 管理员账号执行；`scripts/ensure_deploy_env.sh` 幂等补齐应用口令。
- **验证**：`gofmt`、`go build ./...`、`go vet ./...`、`go test -race ./...`、`go vet/build -tags embed_web`、`make proto-check`、`openapi-gen -check`、架构门禁与重复代码扫描、前端 `vue-tsc/vitest/vite build` 全通过。
