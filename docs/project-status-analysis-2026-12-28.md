# 项目现状分析报告

> 项目：`/home/<deploy-user>/goproject/src/base`（Go 后端 + Vue 3 WebUI 的机器学习平台）  
> 报告日期：2026-12-28  
> 代码基线：`main` 分支 HEAD `e4ffe35`（`fix(web): 侧边栏选中样式不随页面切换 — 改用 selected-keys`）；工作区另有 **136 个已修改路径、60 个未跟踪路径**，尚未提交。  
> 分析口径：只读静态扫描 + 依赖/路由/契约/迁移统计 + 现有测试与构建命令复核；本轮未修改任何源码。  
> 关联文档：《问题汇总清单_2026-12-28.md》《架构迭代方案_2026-12-28.md》《优化实施路线图_2026-12-28.md》。

---

## 1. 执行摘要

该项目是一个功能面完整的**模块化单体（Modular Monolith）机器学习平台**，覆盖身份认证、任务与定时调度、训练、模型版本、推理网关、在线 IDE、治理审计等业务域，并以 Vue 3 提供 26 个页面。模块边界、接口契约与工程基础设施已经具备较好的基础，但当前处于“**能力已铺开、交付闭环未收口**”的阶段，主要矛盾集中在四类问题：

1. **交付链不可复现（P0）**：前端嵌入依赖 `web/dist`，但该目录被 Git 忽略；CI 的 `go build`、Docker 镜像构建与部署 job 均未按正确顺序构建前端，干净环境无法稳定产出可运行二进制/镜像；部署脚本仍指向旧服务器 `<prod-host>` 且关闭 SSH 主机密钥校验。
2. **上一版架构目标未闭环（P1）**：`proto/`、`gen/`、`internal/grpcx` 已就绪（8 个 gRPC service、136 个 RPC），但生产代码无一处引用，仍是单进程 `cmd/server`；事件总线为 Redis Pub/Sub best-effort，缺少 Outbox；“可拆分微服务”目前只完成了契约与设计，不是已实现能力。
3. **核心可靠性存在缺口（P1）**：批量推理使用进程内 goroutine，无 `recover`、无重启恢复、超时后复用同一个 ctx 写回状态，存在批次永久 `pending` 风险；Redis 故障时限流、并发配额 fail-open；登录限流为单进程内存态。
4. **前端与可维护性债（P2）**：IDE 视图 1,904 行、仓库视图 830 行；CodeMirror 全部语言静态导入导致 702.56 kB chunk（gzip 246.86 kB）触发 Vite 体积告警；Store 接口 158 个方法、20 处 `any`；`gateway.go` 1,401 行；部分关键运行时包无单测，Playwright 用例 `web/e2e-ui` 未被 Git 跟踪且未接入 CI。

**正面结论**：当前 `go test ./...`、`go test -race ./internal/...`、`go vet ./...`、`gofmt`、`vue-tsc`、`vitest`（16 文件 / 69 用例）、`vite build`、OpenAPI 一致性检查、架构检查脚本均可通过；内部 36 个包依赖图**无循环依赖**，129 条业务路由有统一 `RoleTable` 权限表，接口、数据、前端共享层的骨架清晰，具备在现有基础上渐进式收口而不推倒重来的条件。

---

## 2. 项目规模仪表盘

| 维度 | 指标 | 当前值 | 说明 |
|---|---|---:|---|
| 后端规模 | Go 生产代码（`cmd` + `internal`，不含测试与 `gen`） | ≈ 29,365 行 | 最大单文件 `internal/gateway/gateway.go` 1,401 行 |
| 后端规模 | `internal` 测试代码 | ≈ 4,800+ 行 | 32 个顶层内部包中 16 个含 `*_test.go` |
| 后端模块 | Go 包总数 | 46 个 | `internal` 32 顶层 + `gateway/{auth,quota,semcache,stats}` 4 子包 + `cmd` 2 + `gen` 8 |
| HTTP 接口 | 业务路由 / Swagger Catalog 操作 / OpenAPI path | 129 / 137 / 102 | OpenAPI 3.0.3，`docs/openapi.yaml` 8,421 行 / 205,656 bytes |
| gRPC 契约 | proto 文件 / 服务定义 / RPC 总数 / 生成文件 | 8 / 8 / 136 / 15 | 7 个服务域 + common；**尚未接入任何生产进程** |
| 数据层 | 迁移文件 / 数据表 | 40 个（001~040） / 35 张 | PostgreSQL；`Store` 组合接口约 158 个方法 |
| 前端规模 | `.vue` / 非测试 `.ts` / 测试文件 | 42 / 25 / 16 | 26 个视图（18 顶层 + 2 admin + 6 auth）；Vitest 69 用例 |
| 前端共享层 | 共享组件 / IDE 组件 / composables | 6 / 4 / 6 | 另有 `shared/api`、`shared/utils/json.ts`、Pinia `auth` |
| 前端构建 | 最大业务 chunk | CodeMirror 702.56 kB（gzip 246.86 kB） | `IdeView` 单独 chunk 95.26 kB（gzip 30.95 kB）；触发 >500 kB 告警 |
| 部署资产 | Dockerfile / Compose / Helm Chart / CI 工作流 | 2 / 2 / 2 套 / 2 个 | `deployments/Dockerfile`、`Dockerfile.runtime`；双 Helm Chart 漂移 |
| 文档资产 | `docs/` 文档数 | 23 份 | 含多份 2026-12 旧审计，部分数字已过时 |
| 交付状态 | 未提交路径 | 136 modified + 60 untracked | `gen/`、`internal/grpcx`、`web/e2e-ui`、`cmd/openapi-gen` 等均未入库 |

### 2.1 后端各层代码量（生产 / 测试，单位：行）

| 分层 | 主要包 | 生产行数 | 测试行数 | 备注 |
|---|---|---:|---:|---|
| 接入层 | `handler` | 3,800 | 151 | 路由、中间件、Swagger Catalog |
| 接入层 | `gateway`（含 4 子包） | 1,883 | 527 | 推理网关 HTTP、计费、缓存、统计 |
| 接入层 | `swagger` | 595 | — | 规范生成与一致性测试（测试计在 swagger 包内） |
| 业务层 | `logic` | 7,563 | 2,535 | 29 个文件，按 7 个业务域组织 |
| 业务层 | `k8s` | 2,562 | — | 集群适配、推理控制器、训练资源 |
| 业务层 | `worker` / `scheduler` | 1,056 / 538 | 0 / 0 | 异步执行器与定时调度器，均无单测 |
| 业务层 | `mlflow` | 540 | 0 | MLflow 客户端，无单测 |
| 业务层 | `provider` | 547 | — | 推理/模型供应适配 |
| 数据层 | `store` | 4,623 | 896 | `interfaces.go` 274 行，`task.go` 1,172 行 |
| 平台层 | `config` / `metrics` | 517 / 486 | — | 配置校验与 Prometheus 指标 |
| 平台层 | `grpcx` | 462 | — | 含 5 组单测；生产零引用 |
| 平台层 | 其他（`auth/cache/cron/eventbus/limiter/queue/ratelimit/redisx/svc/tracing/util/webhook/...`） | 较小 | 部分 | `bootstrap` 237 行、`cmd/server/main.go` 29 行 |

### 2.2 最大文件 Top 12（可维护性关注点）

| 文件 | 行数 | 主要风险 |
|---|---:|---|
| `internal/gateway/gateway.go` | 1,401 | 接入/业务/计费/缓存/审计混合，请求上下文与模型定义耦合 |
| `internal/types/types.go` | 1,327 | God DTO 文件，无单测；与 `model/inference.go` 存在 23 行重复定义 |
| `internal/store/task.go` | 1,172 | 任务持久化上帝文件 |
| `internal/worker/worker.go` | 1,056 | 调度、执行、清理、状态流转集中，无单测 |
| `internal/logic/exportlogic.go` | 770 | 导出打包逻辑（zip/tar、元数据、路径处理） |
| `internal/store/ide.go` | 744 | 仓库/文件/提交/运行记录共存 |
| `internal/logic/governance_logic.go` | 677 | 反向依赖 `gateway` |
| `internal/logic/tasklogic.go` / `internal/k8s/inference_controller.go` | 各 660 | 任务编排 / K8s 推理控制器 |
| `internal/logic/traininglogic.go` | 637 | 训练提交与状态协调 |
| `internal/store/experiment.go` | 625 | 实验数据版本/关系映射 |
| `internal/logic/iderepositorylogic.go` | 602 | IDE 仓库与版本管理逻辑 |
| `internal/logic/ide_helpers.go` | 579 | IDE 工具函数集合 |

---

## 3. 业务域模块清单（按业务域拆解）

系统按业务域划分为 **7 个核心域 + 1 个平台基础域**，与 `proto/` 的 7 个服务域及 `docs/microservice-split.md` 的拆分方案对齐：

| 业务域 | 核心职责 | 后端主要模块 | 前端主要页面 | 数据归属（主要表） | 现状评价 |
|---|---|---|---|---|---|
| 身份与访问（identity） | 注册/登录、JWT、用户、角色 RBAC、API Key、审计主体 | `handler/auth*.go`、`logic/user*`、`auth`、`ratelimit`、`store`（users/apikeys） | `Login/Register/Forgot/Reset`、`admin/Users`、`admin/Roles`、`ApiKeys` | `users`、`roles`、`user_roles`、`api_keys`、`audit_logs` | 功能完整；登录限流为进程内存态（ISS-009）；JWT 存 localStorage（ISS-008） |
| 任务与调度（task） | 任务提交、定时任务、模板、队列、配额与租户隔离 | `logic/tasklogic.go`、`cron`、`scheduler`、`worker`、`queue`、`store/task.go`、`store/cron.go`、`store/template.go` | `Tasks`、`Pipelines` | tasks、cron_jobs、task_templates、queues、quotas 等 | 核心流程可用；worker/scheduler 无单测（ISS-012）；`task.go` 1,172 行（ISS-016） |
| 训练（training） | 训练任务资源编排、K8s Job 提交、MLflow 指标回写、数据集挂载 | `logic/traininglogic.go`、`k8s`、`mlflow`、`logic/exportlogic.go`、`store/training.go` | `Training`、`Experiments`、`ExperimentData` | training_jobs、datasets、dataset_versions、experiments、metrics、artifacts 等 | 功能闭环；`mlflow`/`k8s` 测试薄；DB 连接池硬编码（ISS-023） |
| 模型资产（modelasset） | 模型版本、权重文件归档、变量/消融对比、导出 | `logic/modelversion*`、`logic/experimentdata*`、`logic/exportlogic.go`、`store/model.go`、`store/modelversion.go`、`store/experiment.go` | `ModelVersions`、`ExperimentData`、`Exports` | model_versions、model_weights、experiment_data、experiment_lineage 等 | 业务能力较完整；导出 770 行集中式实现；模型类型与 DTO 重复（ISS-016） |
| 推理（inference） | 推理服务/部署/扩缩容、OpenAI 兼容代理、SSE 流式、语义缓存、用量计费、模型供应 | `gateway/*`、`logic/inferencelogic.go`、`k8s/inference_controller.go`、`provider`、`gateway/semcache`、`gateway/quota`、`gateway/stats` | `Inference`、`Playground`、`Gateway` | inference_services、deployments、usage_records、api_keys（共用） | 请求链完整；`gateway.go` 1,401 行（ISS-017）；批量推理可靠性缺陷（ISS-005） |
| 在线 IDE（ide） | 多仓库隔离、文件树、代码编辑、提交/回溯/差异、实验运行、AI 助手 | `logic/iderepositorylogic.go`、`logic/ide_helpers.go`、`logic/aiassistlogic.go`、`logic/ai_websearch.go`、`store/ide.go`、`store/ai.go`、`auth` | `Ide`、`Repos`、`AiAssist` | ide_repos、ide_files、ide_commits、ide_runs、ai_conversations 等 | 用户感知强；`IdeView` 1,904 行 + 702 kB chunk（ISS-013/014）；AI 检索依赖外部 HTML（ISS-022） |
| 治理（governance） | 审计日志、系统设置、配额策略、数据导出合规、Webhook 通知 | `logic/governance_logic.go`、`webhook`、`handler/audit*`、`handler/settings*`、`store/audit.go` | `Audit`、`Exports`、`Admin` | audit_logs、settings、notifications、webhook_deliveries | 审计主体已从 JWT claims 获取（已修复）；反向依赖 gateway（ISS-007） |
| 平台基础（platform） | 配置、迁移、启停装配、指标、追踪、事件总线、缓存、ID 服务、通用工具 | `bootstrap`、`config`、`migration`、`metrics`、`tracing`、`eventbus`、`cache`、`redisx`、`svc`、`constants`、`errcode`、`util`、`grpcx`、`swagger` | 布局/路由/守卫、`shared/api`、`shared/components`、`shared/composables`、`shared/utils` | `schema_migrations` 及公共枚举/配置 | 无循环依赖；事件总线弱一致（ISS-010）；`grpcx` 未接入（ISS-004） |

---

## 4. 技术分层清单

### 4.1 后端分层（现状 → 职责）

| 层次 | 目录/包 | 当前职责 | 依赖方向（现状） | 主要问题 |
|---|---|---|---|---|
| 契约与类型层 | `internal/types`、`internal/model`、`proto/`、`gen/`、`docs/openapi.yaml`、`internal/swagger` | DTO、领域实体、REST/gRPC 契约、OpenAPI 生成与校验 | `types → mlflow`（异常）；`model → 无内部依赖`；`gen/* → gen/common` | `types.go` 1,327 行；`types → mlflow` 让 DTO 层依赖外部客户端；`gen/grpcx` 生产零引用 |
| 接入层 | `cmd/server`、`internal/bootstrap`、`internal/handler`、`internal/gateway` | 路由注册、鉴权/RBAC、参数绑定、SSE、OpenAI 兼容入口、推理网关计费与缓存 | `bootstrap → 17 包`；`handler → 13 包`；`handler → logic/gateway/store` | `handler` 越层直接依赖 `store`、`gateway`；`gateway` 同时承担接入、业务、仓储职责 |
| 业务层 | `internal/logic`、`internal/k8s`、`internal/mlflow`、`internal/provider`、`internal/worker`、`internal/scheduler`、`internal/mapping` | 用例编排、训练/推理资源控制、实验版本与导出、后台异步任务 | `logic → 12 包`（含 `gateway`、`store`、`k8s`、`mlflow`、`svc`）；`worker → 12 包`；`svc → 10 包` | `logic → gateway` 分层倒置；`svc`（生命周期/门面）成为新的“什么都依赖”的协调包 |
| 数据层 | `internal/store`、`internal/migration`、`migrations/` | PostgreSQL 持久化、事务、迁移、35 张表 | `store → eventbus, model, types, util`；被 7 个包依赖 | 接口过宽（158 方法、20 处 `any`）；`store/task.go` 1,172 行；`store` 直接 `eventbus.Publish`（发布不可靠） |
| 平台层 | `internal/config`、`auth`、`cache`、`cron`、`eventbus`、`limiter`、`metrics`、`queue`、`ratelimit`、`redisx`、`tracing`、`util`、`webhook`、`constants`、`errcode`、`grpcx` | 配置加载与校验、JWT、指标、追踪、限流、缓存、队列、事件、Webhook、gRPC 基础设施 | 基础包依赖较少；`config`、`types` 被广泛依赖 | `redisx/queue/eventbus` 与 `svc` 的降级/生命周期规则不清晰；`grpcx` 未接入；16/32 包无单测 |

### 4.2 前端分层（Vue 3 + Vite + Pinia + Vue Router + Ant Design Vue + CodeMirror）

| 层次 | 位置 | 现状 |
|---|---|---|
| 应用入口与路由 | `web/src/main.ts`、`App.vue`、`router/index.ts` | 路由级懒加载（`() => import(...)`）、全局鉴权守卫、角色守卫、404 兜底；`router` 直达 26 个视图 |
| 布局与全局组件 | `web/src/layouts/`（`MainLayout`、`AuthLayout`、`AppNav`、`MobileNavDrawer`、`NotificationBell`） | 桌面侧边栏 + 移动端抽屉；通知中心走 SSE/轮询（需结合 `useSSEStream`） |
| 页面视图 | `web/src/views/` 26 个 | 18 个顶层业务页 + 2 个管理页 + 6 个认证/错误页；`IdeView.vue` 1,904 行、`ReposView.vue` 830 行 |
| 共享 UI 组件 | `web/src/shared/components/` 6 个 + `ide/` 4 个 | `ListPage`、`FormModal`、`StatCards`、`PageContainer`、`Breadcrumb`、`StatusTag`；`CodeEditor`、`DiffViewer`、`IdeFileTree`、`AiAssistantPanel` |
| 逻辑复用 | `web/src/shared/composables/` | `useAsyncData`、`useAutoRefresh`、`useCrud`、`useFormModal`、`useLogStream`、`useSSEStream` |
| API 与认证 | `web/src/shared/api/client.ts`、`endpoints.ts`、`stores/auth.ts` | 统一 `api.get/post/put/delete` 封装、token 注入、401 跳转、错误 message；token 存 `localStorage['mcp_token']` |
| 工具与样式 | `web/src/shared/utils/json.ts` 等 | 已有 `parseObject` 工具，但 3 个视图重复实现；视图内 81 处内联 `style` |

---

## 5. 依赖关系图谱

### 5.1 业务域与部署单元关系（逻辑视图）

```mermaid
flowchart TB
    subgraph Client["客户端"]
        Browser["WebUI (Vue 3 SPA)"]
        SDK["OpenAI 兼容 SDK / 外部调用方"]
    end

    subgraph Edge["接入层（当前单进程 cmd/server）"]
        Handler["HTTP Handler / 路由 / 中间件<br/>129 业务路由"]
        Gateway["推理网关<br/>OpenAI 兼容 + SSE + 计费/缓存"]
        GRPC["gRPC 适配层（已定义未接入）<br/>proto 8 服务 / 136 RPC"]
    end

    subgraph Business["业务域（逻辑模块，当前同进程）"]
        Identity["identity 身份与访问"]
        Task["task 任务与调度"]
        Training["training 训练"]
        ModelAsset["modelasset 模型资产"]
        Inference["inference 推理管理"]
        IDE["ide 在线 IDE"]
        Governance["governance 治理审计"]
    end

    subgraph Infra["基础设施适配"]
        PG[("PostgreSQL 35 表")]
        Redis[("Redis<br/>缓存/限流/队列/PubSub")]
        K8s["Kubernetes<br/>训练/推理工作负载"]
        MLflow["MLflow<br/>实验/模型注册"]
        Provider["外部模型 Provider"]
        Webhook["Webhook 通知"]
    end

    Browser -->|"HTTPS REST /api/v1/* + SSE"| Handler
    SDK -->|"/v1/chat/completions 等"| Gateway
    Handler --> Identity
    Handler --> Task
    Handler --> Training
    Handler --> ModelAsset
    Handler --> Inference
    Handler --> IDE
    Handler --> Governance
    Gateway -.->|"反向依赖（待解除）"| Governance
    Gateway --> Inference
    GRPC -.->|"待接入 BFF/服务进程"| Business
    Identity --> PG
    Task --> PG
    Training --> PG
    ModelAsset --> PG
    Inference --> PG
    IDE --> PG
    Governance --> PG
    Identity --> Redis
    Task --> Redis
    IDE --> Redis
    Gateway --> Redis
    Training --> K8s
    Inference --> K8s
    Training --> MLflow
    ModelAsset --> MLflow
    Gateway --> Provider
    Governance --> Webhook
    Task -.->|"事件（当前 Pub/Sub best-effort）"| Redis
```

### 5.2 Go 内部包依赖总览（实际导入边，46 节点中 36 个 internal 包）

> 扫描命令：`go list -f '{{.ImportPath}}|{{join .Imports " "}}' ./cmd/... ./internal/... ./gen/...`；全图**无环（cycles: []）**。`bootstrap` 额外导入 `base/web` 用于嵌入前端。

```mermaid
flowchart LR
    server["cmd/server"] --> bootstrap
    bootstrap --> handler & gateway & logic & svc & worker & store & migration & k8s & mlflow & queue & ratelimit & limiter & redisx & cache & eventbus & auth & config & metrics & tracing

    GWAUTH["gateway/auth"]
    GWQUOTA["gateway/quota"]
    GWSEM["gateway/semcache"]
    GWSTAT["gateway/stats"]

    handler --> logic & gateway & store & auth & svc & swagger & ratelimit & metrics & mlflow & model & types & errcode & constants
    logic --> gateway & store & k8s & mlflow & svc & mapping & webhook & auth & config & model & types & util
    gateway --> GWAUTH & GWQUOTA & GWSEM & GWSTAT & store & provider & model & types & metrics & config & util
    GWQUOTA --> GWAUTH & config
    svc --> store & gateway & k8s & mlflow & provider & queue & cache & eventbus & types & config
    worker --> scheduler & queue & store & k8s & mlflow & limiter & cache & mapping & metrics & model & util & config
    scheduler --> cron & store & model & types & util & config
    store --> model & types & util & eventbus
    types --> mlflow
    handler --> swagger
    swagger --> model & types
```

**关键结论：**

- **无循环依赖**：36 个内部包组成的子图无环，`python3 scripts/architecture/check_architecture.py` 也通过（但检查脚本的 `GO_ALLOWED` 白名单未覆盖新包，见 ISS-024）。
- **fan-in Top 10**：`types` 9、`config` 9、`model` 8、`store` 7、`gen/common` 7、`mlflow` 6、`k8s` 5、`util` 5、`gateway` 4、`cache`/`constants`/`eventbus`/`queue` 各 3。
- **fan-out Top 6**：`bootstrap` 17、`handler` 13、`logic` 12、`worker` 12、`gateway` 11、`svc` 10。`bootstrap` 承担全部装配，`handler`/`logic`/`worker`/`gateway`/`svc` 的广泛依赖是拆分时的主要耦合面。
- **两处显著反常依赖**：`logic → gateway`（2 个文件直接导入，ISS-007）；`types → mlflow`（DTO 包依赖外部客户端包，增加编译耦合与替换成本）。
- **依赖门禁覆盖不全**：架构检查脚本的 Go 白名单只覆盖旧包（`model/types/store/handler/logic/worker/...`），`grpcx`、`bootstrap`、`svc`、`swagger`、`gateway/auth/quota/semcache/stats`、`queue` 等未纳入规则检查，当前“无违规”不等于全仓库受控。

#### 5.2.1 完整内部包依赖邻接表（36 个包）

| 包（`internal/` 下） | 直接依赖的内部包 | 被依赖数（fan-in） |
|---|---|---:|
| `auth` | `types` | 3 |
| `bootstrap` | `auth`, `cache`, `config`, `eventbus`, `gateway`, `handler`, `k8s`, `limiter`, `migration`, `mlflow`, `queue`, `ratelimit`, `redisx`, `store`, `svc`, `tracing`, `worker`（另 `base/web`） | 1 |
| `cache` | `constants` | 3 |
| `config` | — | 9 |
| `constants` | — | 3 |
| `cron` | — | 1 |
| `errcode` | `types` | 1 |
| `eventbus` | — | 3 |
| `gateway` | `config`, `gateway/auth`, `gateway/quota`, `gateway/semcache`, `gateway/stats`, `metrics`, `model`, `provider`, `store`, `types`, `util` | 4 |
| `gateway/auth` | — | 2 |
| `gateway/quota` | `config`, `gateway/auth` | 1 |
| `gateway/semcache` | — | 1 |
| `gateway/stats` | — | 1 |
| `grpcx` | — | 0 |
| `handler` | `auth`, `constants`, `errcode`, `gateway`, `logic`, `metrics`, `mlflow`, `model`, `ratelimit`, `store`, `svc`, `swagger`, `types` | 1 |
| `k8s` | — | 5 |
| `limiter` | — | 2 |
| `logic` | `auth`, `config`, `gateway`, `k8s`, `mapping`, `mlflow`, `model`, `store`, `svc`, `types`, `util`, `webhook` | 1 |
| `mapping` | `k8s`, `model` | 2 |
| `metrics` | — | 3 |
| `migration` | `base/migrations` | 1 |
| `mlflow` | — | 6 |
| `model` | — | 8 |
| `provider` | `config` | 2 |
| `queue` | `constants` | 3 |
| `ratelimit` | — | 2 |
| `redisx` | `config` | 1 |
| `scheduler` | `config`, `cron`, `model`, `store`, `types`, `util` | 1 |
| `store` | `eventbus`, `model`, `types`, `util` | 7 |
| `svc` | `cache`, `config`, `eventbus`, `gateway`, `k8s`, `mlflow`, `provider`, `queue`, `store`, `types` | 3 |
| `swagger` | `model`, `types` | 2 |
| `tracing` | — | 1 |
| `types` | `mlflow` | 9 |
| `util` | — | 5 |
| `webhook` | — | 1 |
| `worker` | `cache`, `config`, `k8s`, `limiter`, `mapping`, `metrics`, `mlflow`, `model`, `queue`, `scheduler`, `store`, `util` | 1 |

补充：`cmd/server → bootstrap`；`cmd/openapi-gen → swagger`；`gen/<domain>/v1 → gen/common/v1`（7 个域包），`gen/common/v1` 无内部依赖。

### 5.3 前端模块依赖（实际）

```mermaid
flowchart TB
    Main["main.ts"] --> Router["router/index.ts"]
    Main --> Pinia["stores/auth.ts"]
    Main --> App["App.vue"]
    Router --> Layouts["layouts/* (5)"]
    Layouts --> Views["views/* (26)"]
    Views --> SharedUI["shared/components/* (6)"]
    Views --> IdeUI["shared/components/ide/* (4)"]
    Views --> Composables["shared/composables/* (6)"]
    Views --> API["shared/api/{client,endpoints}.ts"]
    Views --> Utils["shared/utils/json.ts 等"]
    Composables --> API
    API --> AuthStore["stores/auth.ts"]
    API -->|"fetch + Bearer token / SSE"| Backend["后端 /api/v1/*"]
    IdeUI --> CodeMirror["CodeMirror 语言包（当前 9 个静态 import）"]
```

---

## 6. 核心数据流

| 场景 | 数据流 | 关键现状/风险 |
|---|---|---|
| 普通 REST 请求 | Browser → `handler` 路由（`businessRoutes` + `RoleTable` 权限校验）→ `logic` 用例 → `store`（PostgreSQL）/`k8s`/`mlflow` → JSON 响应 | 129 条业务路由与 137 条 Swagger Catalog 已通过一致性测试；`handler` 存在直接调用 `store`/`gateway` 的越层路径 |
| 推理代理请求 | SDK → `/v1/chat/completions` 等 → `gateway`（鉴权/配额/语义缓存）→ `provider` 或 K8s 推理服务 → SSE/JSON → 用量记账（`gateway/stats`、`gateway/quota`） | 缓存已要求 `temperature==0` 且键包含 `top_p`/`max_tokens` 等参数（已修复）；`gateway.go` 过大；Redis 不可用时限流/配额策略 fail-open（ISS-006） |
| 训练提交 | 前端 Training → 建任务（`store`）→ 入队（Redis `queue`）→ `worker`/`scheduler` → `k8s` 创建 Job → `mlflow` 拉指标/模型 → 状态回写、模型版本登记 | `pipeline`/`training` 重试有 `RowsAffected` 校验（已修复）；`worker`/`scheduler`/`queue`/`mlflow` 无单测；Redis 故障时降级为直接提交 K8s、失去队列削峰 |
| 批量推理 | 请求 → `logic.BatchInference` 创建批次记录 → `go runBatch` 逐项调用网关 → `CompleteBatchInference` 回写汇总 | `runBatch` 无 `recover`；与查询复用同一个 10 分钟超时 ctx，超时/panic/进程重启会卡在 `pending`（ISS-005） |
| IDE 实验运行 | IDE 编辑/提交 → `logic/ide*` 保存提交记录 → 触发运行（指定权重/参数/环境）→ K8s Job → 日志流（SSE）→ 运行结果与实验数据关联 | 功能链路已实现；`IdeView` 单文件承载过多交互；代码编辑器语言包全量加载（ISS-013） |
| 导出 | Exports/ModelVersions → `logic/exportlogic.go` → `store` 聚合模型/样本/元数据 → zip/tar → `exporthandler` 下载 | 导出 770 行集中式实现；仅导出响应设置 `nosniff`，无全局安全头（ISS-008） |
| 事件通知 | `store`/业务动作 → `eventbus.Publish` → Redis Pub/Sub → 订阅方（审计/通知/仪表盘） | Redis 不可用或无订阅者时事件直接丢失；无 Outbox、无重试/重放（ISS-010） |

---

## 7. 部署与运行架构现状

| 部署形态 | 资产 | 实际状态 |
|---|---|---|
| 单进程运行 | `cmd/server/main.go`（29 行）→ `internal/bootstrap.Run`（237 行） | 所有 7 个业务域同进程；`bootstrap` 负责 DB/Redis/迁移/K8s/队列/worker/gateway 装配；`web` 以 `//go:embed all:dist` 嵌入二进制 |
| 本地/开发 | `Makefile`、`go test`、`vite dev` | `go:embed all:dist` 要求 `web/dist` 预先存在；干净 checkout 不满足 |
| 容器运行时 | `deployments/Dockerfile.runtime`（拷贝预构建 `bin/server`）、`deployments/Dockerfile`（多阶段构建） | `Dockerfile.runtime` 依赖外部先建构二进制；`Dockerfile` 使用 `golang:1.25` 低于 `go.mod` 的 `go 1.26.0`，且 `.dockerignore` 排除 `web/dist`、构建阶段未执行前端构建 |
| CI/CD | `.github/workflows/ci.yml`（backend-lint/test、frontend、docker-build、deploy）、`release.yml` | `backend-lint` 先 `go build` 未构建前端；`docker-build` 未构建 `bin/server`；deploy job 缺 `setup-go`/`setup-node`/`npm ci`，且构建顺序 `go build` 在 `vite build` 前；部署目标硬编码 `<deploy-user>@<prod-host>`、`~/.ssh/<deploy-key>`、`StrictHostKeyChecking=no` |
| Kubernetes/Helm | 根 `helm/`（`mini-compute-platform` v0.4.0）与 `deployments/helm/mini-ml-platform/`（`mini-ml-platform` v1.0.0） | 双 Chart 并存：CRD、migrate、rbac、告警模板只在根 Chart；`Makefile helm-template` 指向 deployments 下 Chart，`release.yml` 打包根 Chart；根 Chart 默认 `DB_PASSWORD: postgres`、`AUTH_SECRET: ""`，探针均指向 `/metrics` |
| 可观测性 | `/metrics`、`/healthz`、`/readyz`、`tracing`、审计日志 | 健康端点已实现但 Helm 探针未使用；`tracing` 与 `metrics` 无单测；`grpcx` 未接入，无跨服务追踪 |

---

## 8. 质量与工程基线复核（2026-12-28 实测）

| 检查项 | 命令 | 结果 | 说明 |
|---|---|---|---|
| Go 单元测试 | `go test ./...` | ✅ 通过 | 退出码 0 |
| Go 竞态检测 | `go test -race ./internal/...` | ✅ 通过 | 退出码 0 |
| Go 静态检查 / 格式 | `go vet ./...`；`gofmt -l internal cmd gen` | ✅ 通过 / 无输出 | — |
| 架构依赖检查 | `python3 scripts/architecture/check_architecture.py` | ✅ 通过 | web 9 层、Go 无违规；但 Go 白名单覆盖不全（ISS-024） |
| 重复代码扫描 | `python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2` | ✅ 通过 | web 无 ≥14 行重复块；Go 有 23 行重复：`internal/model/inference.go:118 ↔ internal/types/types.go:598` |
| 前端类型检查 | `npx vue-tsc -b --force` | ✅ 通过 | 退出码 0 |
| 前端单元测试 | `npx vitest run` | ✅ 通过 | 16 个测试文件，69 个用例全部通过 |
| 前端生产构建 | `npx vite build` | ⚠️ 通过但告警 | `codemirror-lUPzv6NK.js` 702.56 kB（gzip 246.86 kB）> 500 kB 警告；`IdeView-CmoVQuur.js` 95.26 kB |
| OpenAPI 一致性 | `go test ./internal/handler -run TestRoutesConsistency`、`go run ./cmd/openapi-gen -check` | ✅ 通过 | 129 业务路由 / 137 Catalog 操作 / 102 path 一致 |
| gRPC 契约 | `protoc` 检查（CI 无 protoc 时仅 warning 跳过） | ⚠️ 本地通过 | `gen/` 15 文件已生成，生产零引用 |
| 前端 E2E / 可访问性 | `web/e2e-ui/{a11y,responsive,smoke}.spec.ts` | ⚠️ 未纳入仓库与 CI | `git ls-files web/e2e-ui` 为 0；`package.json` 无 `test:e2e` 脚本；Lighthouse 未执行 |
| 干净环境构建验证 | 模拟 clean clone（缺 `web/dist`） | ❌ 预期失败 | `web/embed.go` 使用 `//go:embed all:dist`，`.gitignore` 忽略 `web/dist`，CI 未先构建前端 |

> 说明：以上“实测通过”仅代表当前工作区（含 196 个未提交路径）在本机环境的结果，不等于干净克隆或发布流水线可复现。

---

## 9. 已核验的历史修复（避免误报为现状问题）

以下来自旧审计的缺陷，经当前源码复核已修复/已具备，不属于本轮新问题：

| 旧问题 | 当前核验结果 | 证据 |
|---|---|---|
| Helm migrate hook 使用旧 hook 注解 | ✅ 已改为 `post-install,post-upgrade` 兼容写法 | `helm/templates/migrate-job.yaml:13` |
| Helm 缺少 CRD | ✅ 已含 Task / TrainingJob / InferenceService 三类 CRD | `helm/templates/crd.yaml` |
| Helm configmap/DB 地址模板缺失 | ✅ `DB_HOST`/`REDIS_ADDR` 已由 fullname 模板默认 | `helm/templates/server-deployment.yaml` |
| RBAC 模板缺失 | ✅ `helm/templates/rbac.yaml` 已存在 | — |
| 空/默认 `AUTH_SECRET` 被静默接受 | ✅ `config.Load` 已 fail-fast 拒绝空值与占位值 | `internal/config/config.go:485-487` |
| 审计 actor 可伪造 | ✅ 从 JWT claims 获取 | `internal/handler/routes.go:309-311` |
| 语义缓存未校验 temperature/参数 | ✅ 要求 `temperature==0`，缓存键覆盖 `top_p`/`max_tokens` 等 | `internal/gateway/semcache/cache.go:16,134-138` |
| Pipeline/Training 重试无影响行数校验 | ✅ 已有 `RowsAffected` 校验 | `internal/store/pipeline.go:149`、`internal/store/training.go:173,225` |
| Helm PDB 单副本配置不可用 | ✅ 已改 `maxUnavailable: 1` | `helm/templates/pdb.yaml` |
| 生产 compose 弱默认密码 | ✅ 对关键变量使用 `${VAR:?...}` 强制注入 | `deployments/docker-compose.prod.yml` |
| `cmd/server/main.go` 过重 | ✅ 已瘦身为 29 行，装配迁至 `internal/bootstrap` | `cmd/server/main.go` |
| `Store` 为单一 God interface | ⚠️ 已拆为 20 个子接口并由 `Store` 组合，但总方法数仍约 158 | `internal/store/interfaces.go` |
| 前端 `any` 滥用 | ✅ 非测试代码仅约 7 处 | `web/src` 扫描 |

---

## 10. 现状结论与下一阶段输入

1. **业务能力齐全、模块边界可辨识**：7 个业务域在路由、逻辑、存储、前端页面、proto 契约与数据库表上基本同名对齐，适合以“模块化单体 + 可拆分适配层”方式演进，而不是立即物理拆成 7 个微服务进程。
2. **最优先矛盾是交付链与工作区基线**：在修复构建发布链并把 196 个未提交路径形成可追溯提交（或明确丢弃）之前，任何 CI/部署/发布结论都不可信。
3. **其次是可靠性与安全边界**：批量推理、Redis 降级、事件总线、登录限流、Token/安全头需要在架构迭代的第一阶段闭环。
4. **再后是前端 IDE 性能与可维护性、gRPC 接入及测试/可观测体系**：详见《问题汇总清单_2026-12-28.md》与《架构迭代方案_2026-12-28.md》。