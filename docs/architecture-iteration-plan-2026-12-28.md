# 架构迭代方案

> 项目：`/home/<deploy-user>/goproject/src/base`（Go 后端 + Vue 3 WebUI）  
> 方案日期：2026-12-28  
> 输入依据：《项目现状分析报告_2026-12-28.md》《问题汇总清单_2026-12-28.md》（ISS-001 ~ ISS-027）  
> 定位：**架构级迭代设计**，不是已完成实现。文中“现状”与“目标”严格区分；不在本轮修改源码。

---

## 1. 背景、目标与约束

### 1.1 当前基线

- 形态：单进程 Go 后端（`cmd/server` → `bootstrap`）+ 嵌入式 Vue 3 前端；PostgreSQL（35 表）+ Redis + 可选 Kubernetes + 可选 MLflow。
- 规模：46 个 Go 包（36 个 internal 包、2 个 cmd、8 个 gen 包）；约 29,400 行 Go 生产代码；129 条业务路由 / 137 条 Swagger 操作 / 102 个 OpenAPI path；8 个 gRPC service、136 个 RPC 但生产零引用；前端 42 个 `.vue`、26 个视图。
- 结构：已按 `handler / logic / store / gateway / k8s / mlflow / types` 等分层与 7 个业务域组织，内部包依赖**无环**；但存在 `logic → gateway` 倒置、`gateway.go` 1,401 行、`Store` 158 方法等边界问题，且构建发布链在干净环境不可复现（ISS-001）。

### 1.2 设计目标

| 目标 | 可度量结果 |
|---|---|
| 交付可复现 | 任意干净克隆一条命令完成前端构建、Go 构建、测试与镜像构建；部署目标通过配置注入，无硬编码主机 |
| 模块边界可执行 | 分层规则覆盖全部 36 个 internal 包并 fail-closed；`logic` 不依赖 `gateway` 具体实现；无环形依赖 |
| 核心链路可靠 | 批量推理/任务不再因 panic、超时、重启永久 pending；Redis 故障时关键配额与限流不 fail-open；业务事件可重放 |
| 上一版目标闭环 | gRPC 契约接入真实生产路径（先进程内适配、可切远程）；7 个服务域可按拆分文档独立抽出，但默认部署仍是可一键运行的单体 |
| 前端体验与可维护性 | IDE 主 chunk 体积下降 ≥30%、`IdeView.vue` ≤500 行；Playwright + Lighthouse 进入 CI |
| 安全基线 | 全局安全响应头/CSP、分布式认证限流、无默认弱口令、关闭 SSH 主机校验绕过 |
| 演进成本可控 | 不引入服务网格、Kafka、GraphQL、独立配置中心等重型基础设施；不搞一次性大重构 |

### 1.3 约束与假设

- 技术栈保持 **Go（net/http + 现有 gRPC 栈）+ Vue 3 + Vite + Pinia + Vue Router + Ant Design Vue + CodeMirror**，避免为“架构感”替换框架。
- 团队规模按小团队/单人全栈估算；所有改造必须支持**渐进式合入**，每个阶段可独立回滚。
- 对外 REST 契约（129 条业务路由、102 个 OpenAPI path）保持向后兼容；gRPC 作为**内部服务间契约**，不直接替代对外 REST。
- 当前数据库为单 PostgreSQL 实例；近期不拆库，先用 schema/表归属与服务边界约束为物理拆分做准备。
- 物理多副本/多服务按需启用；默认 `docker compose` 与 Helm 单实例部署必须继续可用。

---

## 2. 架构原则与关键决策（ADR 摘要）

| 编号 | 决策 | 理由 | 后果 / 边界 |
|---|---|---|---|
| **ADR-01** | **模块化单体优先，gRPC 适配层先行、按需抽出进程**，不立即把 7 个域部署为 7 个微服务 | 当前业务量、团队规模与运维能力不支持 7 套服务的发布/监控成本；但契约与边界必须真实可运行 | 先做进程内 gRPC 适配 + feature flag；只对 identity、modelasset 先落地；其余域按触发条件（独立扩缩容/故障隔离/团队分工）再抽取 |
| **ADR-02** | **端口-适配器（Ports & Adapters）为业务层唯一边界** | 消除 `logic → gateway` 倒置、让用例脱离 HTTP/DB/K8s 可测 | 新增 `internal/ports`（或按域定义接口）；`logic` 只声明接口；`gateway`/`store`/`k8s`/`mlflow` 等实现接口并在 `bootstrap` 注入 |
| **ADR-03** | **业务事件采用 Transactional Outbox + 消费者幂等**；Redis Pub/Sub 仅作在线提示 | 支撑审计、仪表盘、模型登记的服务化最终一致；Pub/Sub 无持久化会丢事件（ISS-010） | 新增 `outbox_events` 表与 relay 进程；消费失败重试 + 死信；不引入 Kafka，先复用 PostgreSQL + Redis Streams/队列 |
| **ADR-04** | **构建产物单一真源：前端在流水线内构建后嵌入 Go 二进制**；删除“先手工构建 `bin/server` 再进 Docker”的隐式契约 | 修复干净环境不可构建（ISS-001）与发布漂移 | `make build`、CI、Dockerfile 共用同一步骤；`Dockerfile.runtime` 归档或改为多阶段；不再提交/依赖本机 `web/dist` |
| **ADR-05** | **发布与部署配置参数化、单一 Helm Chart** | 消除旧主机硬编码（ISS-002）与双 Chart 漂移（ISS-003） | 部署变量走 GitHub `vars`/`secrets`；根 `helm/` 为唯一真源；Chart 默认值不包含可用弱口令 |
| **ADR-06** | **前端按 Feature Slice 组织，`shared` 单向依赖；IDE 拆子组件 + 语言包按需加载** | 控制 `IdeView` 1,904 行与 702 kB chunk 的维护/性能债（ISS-013/014） | `features/*` 之间禁止直接跨目录 import，跨域能力提升到 `shared` 或组合层 |
| **ADR-07** | **安全默认值收敛**：全局安全头/CSP、分布式认证限流、会话令牌优先 `HttpOnly` Cookie + CSRF | 解决 localStorage JWT 与进程内限流（ISS-008/009） | 先以 CSP + 安全头 + 缩短 TTL 止血，再完成 Cookie 迁移；保留 Bearer 兼容期 |
| **ADR-08** | **可观测性一等公民**：请求 ID、指标、追踪、降级开关、探针语义统一 | 当前 `metrics`/`tracing` 颗粒度不足，探针误用 `/metrics`（ISS-019） | `/healthz`=存活、`/readyz`=依赖就绪；Redis 降级、批量任务、Outbox、gRPC 全部有指标 |

**非目标（明确不做）**：不引入服务网格（Istio/Linkerd）、不引入 Kafka/RabbitMQ、不拆数据库实例、不重写前端、不将 REST API 推翻为 GraphQL、不为拆而拆 7 个独立仓库。

---

## 3. 目标架构总览

### 3.1 逻辑架构图（近期目标：模块化单体 + 可拆分服务适配层）

```mermaid
flowchart TB
    subgraph Clients["客户端"]
        Browser["WebUI Vue 3 SPA"]
        OpenAISDK["OpenAI 兼容 SDK / 外部调用方"]
    end

    subgraph Edge["接入层 transport"]
        HTTP["HTTP Handler + 路由 + 中间件<br/>鉴权/RBAC/安全头/限流/请求ID"]
        OpenAIGW["OpenAI 兼容推理入口<br/>SSE / 计费 / 语义缓存"]
        GRPCServer["gRPC Server（进程内或独立进程）<br/>gen/* 服务实现 + grpcx 拦截器"]
    end

    subgraph App["业务用例层 app / logic（7 个域）"]
        D_Identity["identity"]
        D_Task["task"]
        D_Training["training"]
        D_Model["modelasset"]
        D_Infer["inference"]
        D_IDE["ide"]
        D_Gov["governance"]
    end

    subgraph Ports["端口层 internal/ports"]
        P_Store["Store 窄接口"]
        P_Gateway["InferenceExecutor / Quota / Cache 端口"]
        P_Event["EventPublisher / Outbox 端口"]
        P_External["K8s / MLflow / Provider / Search 端口"]
    end

    subgraph Adapters["适配器层 adapters"]
        A_PG["PostgreSQL<br/>按域划分表/schema + outbox_events"]
        A_Redis["Redis<br/>缓存 / 限流 / 队列 / 在线通知"]
        A_K8s["Kubernetes 适配"]
        A_MLflow["MLflow 适配"]
        A_Provider["模型 Provider 适配"]
        A_Search["SearchProvider 适配"]
        A_Webhook["Webhook 适配"]
    end

    subgraph Runtime["平台与运行时 platform"]
        Config["config 校验"]
        Metrics["metrics / tracing / logging"]
        Limit["ratelimit / limiter（本地+Redis）"]
        Outbox["Outbox Relay + Worker 租约调度"]
        GRPCX["grpcx（拦截器/重试/健康/负载均衡）"]
    end

    Browser -->|"HTTPS REST/SSE + 安全头"| HTTP
    OpenAISDK -->|"/v1/*"| OpenAIGW
    HTTP --> D_Identity & D_Task & D_Training & D_Model & D_Infer & D_IDE & D_Gov
    OpenAIGW --> D_Infer
    GRPCServer -.->|"进程内适配 / 远程调用"| App
    App --> Ports
    Ports --> Adapters
    App -.->|"同事务写 outbox"| A_PG
    Outbox -->|"relay 投递"| A_Redis
    Outbox --> A_PG
```

### 3.2 部署形态演进

| 阶段 | 形态 | 说明 |
|---|---|---|
| **默认形态（近期）** | 单进程 `cmd/server`（内嵌 WebUI）+ 单个 PostgreSQL + Redis；worker/scheduler 作为进程内组件 | 与现在一致，修复可靠性与构建链后即可稳定交付；gRPC 以**进程内适配**方式运行，不增加运维对象 |
| **可选形态 A（Phase 3 起）** | 单进程 + 可选独立 gRPC 服务（identity、modelasset） | 通过配置开关 `SERVICE_MODE=monolith|hybrid|distributed` 与 `GRPC_TARGETS` 控制；K8s Service DNS/静态地址做服务发现，gRPC 客户端 round-robin；每个独立服务具备 `/healthz`、`/readyz`、`/metrics` |
| **目标形态 B（按需）** | 7 个域服务 + BFF/网关 + 独立 worker | 严格按 `docs/microservice-split.md` 的归属表迁移；只有在出现独立扩缩容/故障隔离/团队分工的真实需求时推进，不设强制日期 |

**服务注册与发现**：不引入 Consul/Eureka。K8s 内使用 Headless Service + DNS（`<svc>.<ns>.svc.cluster.local`）；非 K8s 环境用静态 `GRPC_TARGETS` 列表；客户端通过 `grpcx` 的 resolver/round_robin 负载均衡，配合健康检查与断路器。

**gRPC 通信保障（与《gRPC通信规范与契约说明_2026-12-28.md》一致）**：
- 拦截器统一实现：请求 ID 透传、日志、Prometheus 指标、panic recovery、超时（默认 unary 5s / 流式按场景）、错误码映射。
- 重试仅限幂等一元 RPC（`Get*/List*`）；使用指数退避 + jitter，最多 2 次；非幂等写操作依靠调用方幂等键，不自动重试。
- 健康检查实现 `grpc.health.v1.Health`；K8s 使用 gRPC probe 或独立 HTTP `/readyz` 探针。
- 服务间 TLS/mTLS 预留配置（证书挂载），内网默认开启 token 校验；proto 变更遵循字段号不复用、`reserved`、向后兼容，CI 增加 breaking check。
- 契约演进：`v1` 内只增不改；不兼容变更新建 `v2`，双版本并行一个发布周期。

### 3.3 目标目录结构（演进式，不一次性迁移）

**近期（Phase 0~2）保持现有包路径，只新增/拆分文件，降低迁移风险：**

```text
cmd/
  server/                 # 入口（29 行）
  openapi-gen/            # OpenAPI 生成器
internal/
  bootstrap/              # 唯一装配根（依赖注入、生命周期）
  handler/                # HTTP 接入层（不直接访问 DB）
  logic/                  # 业务用例（逐步拆出 ports 依赖）
  gateway/                # 推理接入 + 拆分为 gateway/http、service、quota、stats、semcache
  store/                  # 持久化适配（拆文件/窄接口）
  ports/                  # 【新增】用例层依赖的接口定义
  types/、model/          # 领域实体/DTO（合并重复定义）
  k8s/、mlflow/、provider/、mapping/
  platform/               # 【可选新增，按需归位】config/auth/metrics/tracing/ratelimit/limiter/eventbus/outbox/queue/cache/grpcx
  contracts/              # 【可选新增】swagger
web/
  src/
    app/                  # router、layouts、providers、guards
    features/             # 按业务域组织（详见 §5）
    shared/               # 无业务耦合的 UI/composables/api/utils
```

**中期（v1.0 后按域渐进）** 将 `logic/<domain>`、`store/<domain>` 收敛为 `app/<domain>`、`adapters/postgres/<domain>`；可通过短期 alias/转发包保持旧 import 路径，待全部调用迁移后再删除旧包。**禁止一次性全仓重命名。**

---

## 4. 后端分层与模块边界设计

### 4.1 分层职责与允许依赖矩阵

| 调用方 \ 被调用方 | `transport/http`（handler） | `transport/grpc` | `app`（logic 用例） | `domain`（model/types） | `ports` | `adapters`（store/k8s/mlflow/provider/gateway 内核） | `platform`（config/auth/metrics/...） | `bootstrap` |
|---|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|
| `transport/http` | — | — | ✅ | ✅ | ✅（仅 DTO/入参） | — | ✅ | — |
| `transport/grpc` | — | — | ✅ | ✅ | ✅ | — | ✅ | — |
| `app`（logic） | ❌ | ❌ | 同域内 ✅；跨域仅经端口 ✅ | ✅ | ✅ 接口 | ❌（禁止 import store/gateway/k8s 具体包） | ✅ 少量（config/metrics/util 等无状态工具） | ❌ |
| `domain`（model/types） | ❌ | ❌ | ❌ | 同层值对象 ✅ | ❌ | ❌ | ❌（移除 `types → mlflow`） | ❌ |
| `ports` | ❌ | ❌ | ❌ | ✅ | — | ❌ | ❌ | — |
| `adapters` | ❌ | ❌ | ❌（只实现 ports；需要调用其他域用例时由 app 编排或事件） | ✅ | 实现接口 | 同适配器内 ✅；适配器之间不直接 import | ✅ | ❌ |
| `platform` | ❌ | ❌ | ❌ | 仅 `types` 基础枚举可收窄 | ❌ | ❌ | 平台内部按子域 | ❌ |
| `bootstrap` | ✅ 装配 | ✅ 装配 | ✅ 装配 | ✅ | ✅ | ✅ | ✅ | — |

**硬规则（由架构检查脚本执行）：**
1. `app/logic` **禁止** import `handler`、`gateway` 具体包、`store`、`k8s`、`mlflow`、`provider` 具体包；只依赖 `ports`（临时兼容期允许 `store` 接口迁移完成前保留白名单并设到期日，不能新增）。
2. `domain/types/model` 禁止 import 外部适配器与平台实现；`types → mlflow` 必须移除（把需要的结构定义搬回 `types` 或 `ports`）。
3. `handler` 不直接访问 `store`；现有越层调用逐步收口到 `logic`/`ports`。
4. `adapters` 不反向 import `app`；需要跨域协作由 `app` 编排或订阅 Outbox 事件。
5. 所有 `gen/*` gRPC 生成代码只允许出现在 `transport/grpc` 与 `grpcx`/测试；禁止业务逻辑直接依赖生成消息。

### 4.2 公共模块（Ports）抽离清单

| 端口接口（建议命名） | 当前具体实现 | 调用方（logic） | 主要解决的问题 |
|---|---|---|---|
| `store.TaskRepository` / `TaskStore` 等窄接口 | `internal/store` 按域拆出的子接口 | task/training/modelasset/ide/governance | 收窄 158 方法 God 接口；20 处 `any` 改具体类型/泛型；便于 mock 与拆服务 |
| `ports.InferenceExecutor` | 现 `gateway` 的推理执行 + 缓存 + 配额 + 计费链路 | `batchinferencelogic`、推理用例 | 解除 `logic → gateway` 倒置（ISS-007）；网关内部再拆 HTTP 适配与核心服务 |
| `ports.QuotaChecker` / `ports.UsageRecorder` | `gateway/quota`、`gateway/stats` | 推理、批量、任务提交 | 配额与用量从 handler/gateway 解耦，可独立测试 |
| `ports.EventPublisher` + `outbox` 实现 | 新 `outbox_events` + relay；`eventbus` 降级为在线通知 | 全部写业务 | 保证审计/仪表盘/模型登记事件可靠（ISS-010） |
| `ports.JobQueue`（租约型） | 新持久化/worker 认领队列（复用 `queue` 或 PG 表） | batch、training、export | 批量推理 panic/超时/重启恢复（ISS-005）；训练任务可追踪 |
| `ports.ResourceOrchestrator` | `k8s` 适配 | training、inference、ide run | 隔离 K8s 客户端，可用 fake 测试 |
| `ports.ExperimentTracker` | `mlflow` 适配 | training、modelasset | 去除 `types → mlflow` 与业务直接依赖外部 SDK |
| `ports.SearchProvider` | 新 `adapters/search`（DuckDuckGo 等） | ide AI 助手 | 统一超时/降级/指标（ISS-022） |
| `ports.Secret/Session` | `auth` + 新 Cookie/CSRF 方案 | handler 中间件 | 会话安全改造（ISS-008） |

### 4.3 模块拆分与文件治理目标

| 模块 | 现状 | 目标形态 | 约束 |
|---|---|---|---|
| `gateway` | 1,401 行单文件 + 4 子包，混合 HTTP/业务/计费/缓存/审计 | `gateway/http.go`（HTTP/SSE 适配，≤400 行）、`gateway/service.go`（编排）、复用 `quota`/`stats`/`semcache`；端口注入 `logic` | 禁止 `logic → gateway` 具体包；handler 不再绕过 logic 直接调 gateway 内部 |
| `store` | 接口 274 行 158 方法；`task.go` 1,172 行；`ide.go` 744 行；`experiment.go` 625 行 | 按域拆文件（每文件 ≤600 行），每个消费者用窄接口；大查询/事务抽至专用 repo 方法；`any` 清零或有注释的兼容例外 | 每个写方法定义明确事务边界；跨表事务只在一个 repo 方法内 |
| `logic` | 7,563 行 / 29 文件，含 `exportlogic.go` 770、`governance_logic.go` 677、`tasklogic.go` 660、`traininglogic.go` 637、`iderepositorylogic.go` 602、`ide_helpers.go` 579 | 保持按域命名，但拆出 `export`、`ide_run` 等子文件；公共校验/权限/分页/导出构建器下沉到 `logic/internalutil` 或 `platform/util`；业务用例只依赖 ports | 单文件 ≤600 行；新增 logic 文件必须对应一个明确用例入口 |
| `handler` | 3,800 行；路由/业务混合 | 保持薄接入：参数绑定、校验、鉴权、调用 logic、映射响应；路由与 Swagger/Catalog 同源生成校验继续保留 | 禁止新增直接 `store.*` 调用；现有调用登记迁移清单 |
| `types` / `model` | `types.go` 1,327 行；与 model 23 行重复 | 将请求/响应 DTO 按域拆分到 `types/<domain>.go`（或保留单包多文件），共享子结构单一真源；删除重复定义；补表驱动/序列化测试 | 禁止 `types` import 外部适配器 |
| `bootstrap` | 237 行，17 个内部包装配，装配全部集中在 `Run` | 抽出 `newDependencies(cfg)`、`startWorkers()`、`shutdown()` 小函数；资源关闭顺序显式化；配置/依赖可替换便于测试 | `Run` 主体 ≤100 行；每个长生命周期组件有 `Close()` 并纳入 shutdown |
| `types → mlflow` | DTO 包依赖 MLflow 客户端 | `types` 只保留纯数据结构；MLflow 结构映射放到 `mlflow` 适配器内部 | 依赖图中移除边 `types → mlflow` |

---

## 5. 前端架构迭代设计

### 5.1 目标结构（Feature Slices）

```text
web/src/
  app/
    router/            # 路由表、懒加载、守卫、title
    layouts/           # MainLayout / AuthLayout / AppNav / MobileNavDrawer
    providers/         # 全局主题、通知、错误边界（如需要）
  features/
    dashboard/         # 各 feature 内聚：views/、components/、composables/、api.ts、types.ts
    tasks/
    pipelines/
    training/
    model-versions/
    experiment-data/
    exports/
    inference/
    playground/
    gateway/
    ide/
      views/IdeView.vue            # ≤500 行，仅编排
      components/                  # IdeWorkspace、FileExplorer、EditorPane、CommitPanel、RunPanel、AiPanel
      composables/                 # useIdeSession、useEditorTabs、useCommitPanel、useRunConfig
      editor/                      # CodeMirror 语言注册表与懒加载
    repos/
    workspaces/
    ai-assist/
    governance/        # audit、exports(治理视角)、settings
    admin/             # users、roles
    auth/              # login/register/forgot/reset/forbidden/not-found
  shared/
    ui/                # ListPage、FormModal、StatCards、PageContainer、Breadcrumb、StatusTag、EmptyState
    components/ide/    # 可复用纯展示/编辑器组件（不依赖具体 feature 状态）
    composables/       # useAsyncData、useAutoRefresh、useCrud、useFormModal、useLogStream、useSSEStream
    api/               # client.ts、endpoints.ts（按域命名空间导出）
    utils/             # json.ts 等纯函数
    styles/            # 设计 token、响应式断点、全局样式
  stores/              # Pinia：auth（+ 可选 notification/ui 全局状态）
```

**依赖规则（脚本/ESLint `no-restricted-imports` 或自定义检查）：**
- `app` → `features`、`shared`、`stores`；
- `features/*` → `features/<自身>`、`shared`、`stores`；**禁止直接 import 其他 feature 的 views/components 内部路径**；
- `shared/*` → 仅 `shared` 与纯工具库，**禁止 import `features`、`app`、`stores`**；
- 路由级页面全部动态 `import()`，布局内非首屏重组件（CodeMirror、DiffViewer、AiAssistantPanel）异步组件加载。

### 5.2 IDE 大视图拆分方案

| 子模块 | 职责 | 从 `IdeView.vue` 抽离的状态/动作 |
|---|---|---|
| `IdeWorkspace.vue`（容器） | 组合面板、响应式布局（桌面三栏 / 平板双栏 / 移动抽屉）、路由参数与仓库切换 | `selectedRepoId`、布局断点、面板可见性 |
| `IdeFileTree.vue`（复用现有 `shared/components/ide/IdeFileTree`） | 文件树渲染、新建/重命名/删除/上传入口、右键菜单 | 文件节点操作回调（不发请求，由容器注入） |
| `EditorPane.vue` | 标签页、脏标记、保存、格式化、AI 内联操作入口 | 文件内容/保存状态、快捷键、CodeMirror 实例桥接 |
| `CommitPanel.vue` | 变更列表、提交信息、历史记录、版本回溯、差异对比（复用 `DiffViewer`） | 提交/回滚/查看 diff 的弹窗与表单校验 |
| `RunPanel.vue` | 运行配置（模型权重、超参数、环境）、一键运行、日志流（SSE）、运行历史 | 运行表单、日志订阅、状态轮询 |
| `AiAssistantPanel.vue`（复用现有组件） | 对话、代码生成/修复建议、联网检索开关 | 会话消息、流式响应、上下文引用 |
| composables | `useIdeSession`（仓库/文件/提交加载与刷新）、`useEditorTabs`、`useRunConfig`、`useIdeAi` | 所有请求与状态机放在 composable，可独立单测 |

### 5.3 CodeMirror 语言包按需加载

- 新增 `features/ide/editor/languageRegistry.ts`：
  - 维护 `extension → () => import(...)` 映射（python、javascript、json、html、css、markdown、yaml、sql 等）；
  - `CodeEditor.vue` 只静态引入 `@codemirror/state/view/commands/language` 等核心（保持轻量），语言扩展通过 `async` 解析后 `Compartment.reconfigure` 注入；切换标签时加载并缓存；
  - 常见语言可在空闲时 `requestIdleCallback` 预取，但**不进入首屏主 chunk**；
  - AI 代码差异仍复用 `DiffViewer`。
- 构建设置：`manualChunks` 将 `@codemirror/*`、`ant-design-vue`、`echarts`（若使用）拆为独立 vendor chunk；CI 记录各 chunk 体积并设预算（目标：最大 chunk <400 kB、gzip <150 kB，无 >500 kB 警告）。
- 首开 IDE 交互目标：进入页面到可编辑 ≤1s（桌面/本地网络）；页面切换与常见操作反馈 <100ms（通过路由懒加载 + 骨架屏 + 避免同步大计算）。

### 5.4 共享组件与复用规范

- `ListPage` / `FormModal` / `StatCards` / `StatusTag` 作为列表页标准组合；新页面默认使用，禁止重复实现分页/搜索/空态/弹窗壳；已有 12 个视图接入，剩余视图（尤其 `ReposView`、`WorkspacesView`、`IdeView`、`AiAssistView`）在 Phase 2 迁移。
- 统一空状态、加载骨架、错误重试、确认弹窗；`a-modal` 不再在业务视图中重复手写基础壳（统一 `FormModal` 或专用 `components/ui/*`）。
- 81 处内联 `style` 逐步迁移到 scoped class + 设计 token；新增代码禁止内联样式（动态计算尺寸除外）。
- `parseObject` 统一从 `shared/utils/json.ts` 导入，删除 3 个视图重复实现及 `web/legacy` 死代码。

### 5.5 前端安全与可访问性

- **会话令牌**：目标改为 `HttpOnly; Secure; SameSite=Lax` Cookie + 双提交/同步器 CSRF Token；短期过渡保留 `Authorization: Bearer` 兼容，但配合全局 CSP、缩短 access token TTL、静默刷新；`localStorage` 不再新增敏感数据。
- **安全头**：后端中间件统一输出 `Content-Security-Policy`（脚本 `'self'` + 必要 nonce/hash，禁 inline script）、`X-Frame-Options: DENY`、`frame-ancestors 'none'`、`Referrer-Policy: strict-origin-when-cross-origin`、`Permissions-Policy`；Vite 仅用外部资源清单，不依赖 `unsafe-eval`。
- **可访问性**：键盘全操作（Tab 焦点顺序、Esc 关闭弹窗、快捷键不劫持基础操作）、`:focus-visible` 样式、ARIA 标签/角色、颜色对比度；Playwright a11y 用例 + Lighthouse Accessibility ≥90 作为 CI 门禁。
- **响应式断点**：桌面 1440/1366、平板 1024/768、移动抽屉导航；IDE 在窄屏切换为“编辑器单栏 + 抽屉文件树/运行面板”，不横向溢出。

---

## 6. 数据架构与一致性设计

### 6.1 数据归属与分阶段拆分

- 维持单 PostgreSQL 实例、35 张表（迁移 001~040）；按 `docs/microservice-split.md` 的 7 域数据归属划分边界。
- **阶段 1（不物理拆库）**：在迁移中为每个域建立 schema 或表名前/清单约束（如 `identity.*`、`task.*` 等，可先以文档 + 代码所有权 + 迁移目录分组落地，避免一次性 rename 破坏兼容）；每个表只有一个“写归属域”，其他域不得直接写。
- **阶段 2（按需物理拆）**：独立服务使用独立 schema/角色；跨服务只读需求走 API/gRPC 或由本域维护投影表（事件驱动），禁止跨库 JOIN。
- **迁移规则**：严格 expand → migrate → contract；新增列先可空/默认、回填、再加约束；删除列先在代码停止读写一个版本后再删；每个迁移提供可回滚说明；CI 跑迁移测试（临时 PG 从 001 升到最新 + 回滚最近一步，若数据库支持）。

### 6.2 Outbox 事件表（新增）

```sql
CREATE TABLE outbox_events (
  id            BIGSERIAL PRIMARY KEY,
  aggregate_type VARCHAR(64) NOT NULL,
  aggregate_id   VARCHAR(128) NOT NULL,
  event_type     VARCHAR(128) NOT NULL,
  payload        JSONB NOT NULL,
  status         VARCHAR(16) NOT NULL DEFAULT 'pending', -- pending|processing|published|dead
  attempts       INT NOT NULL DEFAULT 0,
  available_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  locked_by      VARCHAR(128),
  locked_until   TIMESTAMPTZ,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  published_at   TIMESTAMPTZ,
  last_error     TEXT
);
CREATE INDEX idx_outbox_pending ON outbox_events (status, available_at);
```

- 业务事务内写业务表 + `INSERT outbox_events`；事务提交即事件不丢。
- Relay 批量认领（`FOR UPDATE SKIP LOCKED` + 租约），投递到 Redis Streams/队列或由消费者拉取；失败指数退避，超过阈值进 `dead` 并告警；消费端以 `event_id` 做幂等表/唯一键。
- `eventbus` 仅保留“在线通知”角色（SSE 推送）；审计、仪表盘聚合、训练→模型登记等改走 Outbox。

### 6.3 持久化任务模型（批量推理/运行/导出）

`batch_inference` 与其子项改为数据库状态机：

```text
pending → running → succeeded
                  ↘ failed
         ↘ cancelled（用户取消/超时）
```

- Worker 以 `lease_until` 认领子项（`FOR UPDATE SKIP LOCKED`）；定期 heartbeat 续约；进程崩溃后 `lease_until` 过期由 reconciler 回收重试（限定最大次数）。
- 执行函数入口 `defer recover()` 将 panic 转成该项 `failed(last_error)`；批次汇总使用独立短超时（不能复用主循环 ctx）。
- 幂等键：`batch_id + item_index` 唯一；重复执行不重复计费/写结果。
- API 增加取消、重试失败项、按状态过滤；查询不阻塞在内存。

### 6.4 数据库连接与事务边界

- 配置项：`DB_MAX_OPEN_CONNS`（默认按环境 20，压测后调整）、`DB_MAX_IDLE_CONNS`、`DB_CONN_MAX_LIFETIME`、`DB_CONN_MAX_IDLE_TIME`；启动时校验范围。
- 指标：`db_pool_in_use`、`db_pool_idle`、`db_pool_wait_count`、`db_pool_wait_duration_seconds`；告警阈值（如等待数持续 > 0 或等待时间 P99 > 50ms）。
- 批量/后台任务使用独立并发上限（信号量/工作池），避免占满在线请求连接；长事务拆分；只读查询可走事务读或未来只读副本。

---

## 7. 可靠性、降级与安全设计

### 7.1 依赖降级矩阵

| 依赖 | 故障表现 | 缓存/读路径 | 关键写路径/配额 | 降级机制 | 指标/告警 |
|---|---|---|---|---|---|
| Redis | 连接失败/超时 | **fail-open**（回源 DB） | **限流/并发配额 fail-closed 或切本地令牌桶**（按副本数保守拆分） | 本地令牌桶 + 并发信号量；熔断 5s~30s 半开探测；恢复自动切回 | `redis_fallback_total{mode}`、`ratelimit_local_active` |
| Redis 队列 | 不可用/积压 | — | 任务提交：入持久化队列（PG/outbox）优先，不再直接绕过队列打 K8s；如极端降级需开关显式开启并限流 | 开关 `ALLOW_DIRECT_K8S_FALLBACK=false` 默认关闭；开启需告警 | `queue_depth`、`queue_enqueue_failed_total` |
| PostgreSQL | 不可用/池满 | 读缓存（若有）短期兜底；否则 503 | 拒绝写请求；`/readyz` 503 | 池等待超时（2s）+ 快速失败；重试仅限幂等请求 | `db_up`、`http_5xx_total` |
| K8s API | 超时/不可达 | 查询走 DB 缓存状态 | 训练/推理提交标记 `submission_failed` 可重试，不吞失败 | 客户端超时 + 指数退避；任务状态 reconciliation | `k8s_api_errors_total` |
| MLflow | 超时/不可达 | 已落库指标正常返回 | 训练指标同步进重试队列，不阻塞任务终态 | 异步补偿 + 死信 | `mlflow_sync_failures_total` |
| 外部搜索（AI） | 超时/页面改版 | 返回缓存/空结果并明确提示 | — | 适配器超时取 `WebSearchTimeoutSeconds`、熔断、结构化错误 | `websearch_requests_total{result}` |
| 登录限流 Redis | 不可用 | — | **不可 fail-open**；进程内保守限流兜底并全局告警 | 本地令牌桶 + 审计 | `auth_ratelimit_fallback_total` |

**配置默认值**：`ALLOW_DIRECT_K8S_FALLBACK` 默认 `false`；Redis 连接失败时 `/readyz` 返回 degraded（或 503，按部署模式决定：单实例可 200 + degraded 标志，集群模式 503，防止流量进入无保护实例）。

### 7.2 安全体系

| 领域 | 现状 | 目标措施 |
|---|---|---|
| Web 会话 | JWT 存 `localStorage`；无全局安全头 | 安全头中间件（CSP、X-Frame-Options/frame-ancestors、Referrer-Policy、HSTS、nosniff）；Cookie 会话 + CSRF（或短期 Bearer + CSP 过渡）；令牌短 TTL + 刷新/吊销 |
| 登录限流 | 单进程内存 map | Redis 滑动窗口（账号+IP+路径），本地保守兜底，锁定审计与指标（ISS-009） |
| Secret 管理 | `config.Load` 已拒绝空/占位 `AUTH_SECRET`；Helm 默认空值/弱口令 | Helm 使用 `existingSecret` 或 `required`；`values.yaml` 不含可用口令；DB/Redis/MinIO/MLflow 凭据统一由 Secret 注入；支持外部密钥挂载 |
| 容器与供应链 | `latest` 镜像、golang:1.25 与 go.mod 1.26 不一致 | 固定镜像 tag/digest；Dockerfile 多阶段使用 `golang:1.26`；镜像扫描（Trivy/grype 可选项）；CI 锁定 npm（`npm ci` + lockfile）与 Go 模块校验 |
| 权限与审计 | 129 路由 + `RoleTable`；审计主体来自 JWT | 保持路由-权限同源校验测试；新增路由必须同时在 `businessRoutes` + `RoleTable` + Swagger Catalog 登记，否则测试失败；管理操作审计脱敏 |
| 传输与部署 | 部署 SSH 关闭 host key 校验 | 部署用受信 known_hosts / 指纹；K8s Ingress TLS；内部 gRPC 预留 mTLS |
| 导出安全 | 导出仅有 nosniff | 全部响应统一安全头；导出文件访问鉴权、短期签名 URL（若外部存储）、路径穿越防护与单测 |

### 7.3 可观测性设计

- **日志**：结构化 JSON（level、ts、service、request_id、trace_id、user_id 脱敏、route、status、latency）；敏感字段（token、密码、密钥）过滤。
- **指标（Prometheus）**：
  - HTTP：`http_requests_total{route,method,status}`、`http_request_duration_seconds`；
  - DB：连接池（§6.4）、慢查询计数；
  - Redis/限流：降级次数、本地限流命中、队列深度；
  - 批量/任务：`batch_pending_age_seconds`、`batch_items_total{status}`、`job_lease_reclaimed_total`；
  - Outbox：`outbox_pending_count`、`outbox_lag_seconds`、`outbox_dead_total`；
  - gRPC：`grpc_server_handled_total{service,method,code}`、`grpc_client_duration_seconds`；
  - AI 搜索/助手：调用量、失败率、超时。
- **追踪**：HTTP 中间件 + gRPC 拦截器统一传递 trace/request ID；关键用例（训练提交、推理、批量、导出）打 span；采样可配。
- **健康探针**：`/healthz` 仅进程存活（不依赖外部）；`/readyz` 检查 DB ping + 迁移版本 + Redis 状态（按配置）+ Outbox/worker 心跳；Helm/K8s 使用 `/readyz` 与 `/healthz`，启动加 `startupProbe`（ISS-019）。
- **告警建议**：5xx 比例 >2%（5 分钟）、`/readyz` 失败、DB 池等待、Outbox lag >60s、批量 pending >10min、Redis 降级开启、登录限流触发激增、Pod 重启循环。

---

## 8. 构建、发布与部署架构迭代

### 8.1 单一构建链（修复 ISS-001）

```text
make build
  1) cd web && npm ci && npx vite build      # 产出 web/dist（被 .dockerignore 允许进入 Go 构建上下文）
  2) go build -trimpath -ldflags "-s -w -X main.version=..." -o bin/server ./cmd/server
  3) go test ./...  （可选 make check）
```

- `.gitignore` 仍忽略 `web/dist`（不提交构建产物），但 **所有 Go 构建入口（本地 make、CI、Docker）必须先执行步骤 1**；不能假设 `web/dist` 存在。
- `web/embed.go` 保持 `//go:embed all:dist`；本地 `go test ./...` 若缺 `dist`，由 `make test` 先触发一次前端构建或提交占位 `web/dist/.keep` 并配置构建校验；**推荐**：CI/脚本统一经 `make` 入口，Docker 内多阶段构建生成 `dist`。
- **Dockerfile 统一**：`deployments/Dockerfile` 多阶段：
  - stage `web`：`node:24-alpine` → `npm ci` → `vite build`；
  - stage `builder`：`golang:1.26` → 复制 `web/dist` 到 `web/dist` → `CGO_ENABLED=0 go build`；
  - stage `runtime`：`gcr.io/distroless/static` 或 `alpine` + 非 root 用户 + 健康检查；
  - `Dockerfile.runtime`：归档，不再作为发布路径（或改为仅 `COPY` CI 已构建产物并在 CI 中先运行 `make build`）。

### 8.2 CI/CD 流水线（修复 ISS-001/002/003）

| Job | 触发 | 步骤（必须顺序） | 门禁 |
|---|---|---|---|
| `backend` | PR / push | `setup-go 1.26` → 缓存 Go → `go mod download` → `go vet` → `go test ./...` → `go test -race ./internal/...` → 架构/重复扫描 → `go run ./cmd/openapi-gen -check` | 全部必须通过 |
| `frontend` | PR / push | `setup-node 24` → `npm ci`（`web/`）→ `vue-tsc -b --force` → `vitest run` → `vite build` → 体积预算断言 | 全部必须通过 |
| `e2e` | PR（chromium）/ nightly（firefox/webkit/edge） | `npm ci` → `npx playwright install --with-deps` → 启动后端/前端测试栈 → `npm run test:e2e` → Lighthouse CI（关键页 ≥90） | 目标 Phase 2 起设为必需 |
| `docker` | main / tag | 依赖 `backend`+`frontend` 成功 → `docker buildx build -f deployments/Dockerfile`（多平台）→ 扫镜像（可选）→ 推送不可变 tag（commit sha / semver） | 失败阻断发布 |
| `deploy` | main / 手动 | 仅在 `docker` 成功后；`environment` 保护；使用 `DEPLOY_HOST`/`DEPLOY_USER`/`DEPLOY_PATH`/`DEPLOY_SSH_KEY`/`KNOWN_HOSTS` Secrets；远端 `docker compose pull/up`（或 Helm upgrade）→ 冒烟 `curl /healthz`、`/readyz`、`/web/` | 部署失败自动告警，不自动回滚数据 |
| `release` | `v*` tag | 打包唯一 `helm/` Chart（appVersion=tag，image.tag=tag）→ GitHub Release → 推送镜像 | Chart 与镜像 digest 对应 |

### 8.3 单一 Helm Chart 与 K8s 运行规范（修复 ISS-003/018/019）

- 合并原则：根 `helm/` 为唯一 Chart（`mini-compute-platform`，版本随 release 递增）；把 `deployments/helm/mini-ml-platform/` 中独有的 ingress/mlflow/外部依赖模板评审后迁入根 Chart；旧 Chart 移至 `deployments/helm/archive/` 或删除（保留 Git 历史）。
- values 分层：`values.yaml` 只放安全默认值（无密码、无空 secret、合理资源限制）；环境差异放 `values.<env>.yaml`/CI `--set`；敏感信息用 `existingSecret` 或 `secretRef`。
- 探针：`startupProbe → /healthz`、`readinessProbe → /readyz`、`livenessProbe → /healthz`；`/readyz` 检查 DB 与迁移状态，Redis 按部署模式检查。
- 安全上下文：`runAsNonRoot: true`、只读根文件系统（如可行）、drop capabilities；NetworkPolicy（可选）。
- 迁移 Job：保持 `post-install,post-upgrade` hook 与幂等；失败可见并可重跑。
- Chart 契约测试：`helm lint` + `helm template` 快照（含正常 values 与缺少 secret 的失败用例）。

---

## 9. 上一版本未完成 / 未优化 / 未闭环功能专项

| 遗留项 | 现状（截至 2026-12-28） | 差距 | 本次架构方案闭环动作 | 路线图阶段 | 验收标准 |
|---|---|---|---|---|---|
| 微服务拆分与 gRPC 通信 | proto/gen/grpcx 已就绪，生产未引用；单进程 | 无 gRPC 适配、无 BFF 调用、无服务发现/健康/重试落地；7 服务未拆 | 进程内 gRPC 适配 + `grpcx` 拦截器/健康/重试；先 identity、modelasset 两域真实走 gRPC；其余域给抽取清单与门禁 | Phase 3 | 2 个域生产路径经 gRPC；单进程仍可运行；proto breaking check 入 CI |
| WebUI 重构验收（性能/可访问性/跨浏览器） | 视图/共享层/响应式已重写；E2E 文件未跟踪、无 Lighthouse 记录 | 无 CI 门禁、CodeMirror 全量加载、IDE 巨型视图 | §5 前端改造 + Playwright/Lighthouse 入 CI（4 浏览器 + 关键页评分≥90） | Phase 2 | 体积预算达标、CI E2E/Lighthouse 全绿、a11y/keyboard 用例通过 |
| 构建与部署闭环 | CI/多 Dockerfile/双 Helm 存在断点 | 干净 clone 不可构建；部署主机硬编码；Chart 漂移 | §8 单一构建链、参数化部署、单 Chart、修 probes/values | Phase 0 | 干净 clone 构建/镜像/部署冒烟全通过 |
| 批量推理与异步任务可靠性 | 内存 goroutine 执行，无恢复 | panic/超时/重启卡 pending | §6.3 持久化状态机 + 租约 worker + 独立完成超时 + reconciler | Phase 1 | 故障注入（panic/超时/重启）后批次最终态正确 |
| 事件总线/服务化一致性 | Redis Pub/Sub best-effort，store 直接 Publish | 无 Outbox、无重试/重放，不能支撑服务化 | §6.2 Outbox + relay + 幂等消费者 + DLQ | Phase 1 | 故障注入下事件不丢；Outbox lag 指标可见 |
| 限流/配额与 RBAC 安全加固 | 路由 RoleTable 完整、审计主体已修；Redis 故障 fail-open、登录限流内存态 | 多副本/故障时安全边界失守 | §7.1 降级矩阵 + §7.2 分布式登录限流 + 安全头/CSP | Phase 1~2 | 断 Redis 集成测试仍限流；多副本限流测试通过；安全头测试通过 |
| 接口契约与代码一致性 | 129 路由/137 Catalog/102 OpenAPI path 已对齐并有测试；gRPC 契约未接入 | 契约与实现仅 REST 侧闭环；新包超出门禁 | 契约测试扩到 gRPC（buf/proto 生成校验）；扩展架构检查至全部包；OpenAPI 变更需同步端点封装 | Phase 1~3 | 全包架构检查 fail-closed；REST/gRPC 契约测试全绿 |
| 实验/模型管理模块 | 模型版本、实验数据血缘、导出均已实现并通过 Vitest/Go 测试 | 无遗留功能缺口在案；但缺端到端导出回归与并发/大数据量测试 | 纳入 Phase 2/3 E2E 与性能用例；复用 shared 组件；错误码统一 | Phase 2~4 | 核心用户旅程 E2E 通过；导出边界用例（空数据/大包/路径）通过 |
| 文档与审计基线 | docs/ 23 份，新旧混杂 | 旧文档数字过时，无索引 | 建 `docs/README.md` 索引；旧文档加归档标记；本次四份文档作为 2026-12-28 基线 | Phase 0/4 | 唯一入口可查当前基线，过期文档明确标注 |

---

## 10. 兼容性、迁移与回滚策略

| 维度 | 兼容策略 | 迁移步骤 | 回滚方式 |
|---|---|---|---|
| 对外 REST | 129 条业务路由与 OpenAPI 保持；只做加法（新字段可选、新路径）；废弃路径先标记 `Deprecation` 至少保留 1 个版本 | OpenAPI 先更新 → 实现 → 契约测试 → 前端端点封装同步 | 代码 revert + 迁移向前兼容（不删列/不改列义） |
| 前端路由/URL | 既有路径保持不变；`features` 目录重排只改文件位置，不改路由 path/name | 每次迁移一个 feature，移动后跑 E2E 冒烟 | 单 feature 目录与 import 调整可独立 revert |
| 数据库 | Expand-Contract：只增不删；新列可空/有默认；旧代码可继续读写 | 迁移先上 → 代码双写/回填 → 切读 → 旧列延后删除 | 保留旧列/旧表一个版本；备份与恢复演练 |
| gRPC/服务拆分 | 默认 `local` 模式（进程内），远程模式 feature flag；proto `v1` 只增不改 | 先接口并行（旧直调保留）→ 切 gRPC 适配 → 观察 → 再切远程 | 配置切回 `local` 即刻回滚，无需回滚 DB |
| 事件总线 | `eventbus` 保留作为在线通知；Outbox 与旧通知并行一个周期 | 新增 Outbox 写 → 新消费者上线 → 旧 Pub/Sub 消费下线 | 保留旧路径开关；Outbox 表只增 |
| 构建/部署 | `make build` 与 CI 为唯一入口；旧 `Dockerfile.runtime` 过渡期保留但不再被 CI 使用 | Phase 0 先转 CI/Docker，再清理旧脚本 | 旧镜像 tag 可回滚；Chart 使用 `helm rollback` |
| 认证 | Bearer 与 Cookie 双模式过渡；角色/权限矩阵不变 | 后端同时支持两种令牌载体 → 前端切 Cookie+CSRF → 下掉 localStorage | 开关切回 Bearer；旧登录接口保留 |

---

## 11. 架构治理与复用审核机制（防反弹）

### 11.1 自动化门禁

| 门禁 | 工具/位置 | 规则 |
|---|---|---|
| Go 分层依赖 | 扩展 `scripts/architecture/check_architecture.py` | 覆盖全部 36 个 internal 包 + cmd；未登记包 fail-closed；禁止 `logic → gateway`、`types → 非平台`、`handler → store`（存量白名单带到期日） |
| 循环依赖 | `go list` 图 + 脚本 | 任意新增环立即失败 |
| 重复代码 | `scripts/architecture/duplicate_scan.py` | `--min-lines 14 --fail-above 0`（Phase 2 起）；Go/Web 统一阈值；允许显式 `// dup-ok: reason` 豁免 |
| 前端依赖与复用 | ESLint `no-restricted-imports` + 自定义脚本 | 禁止 feature 横向 import、shared 反向 import；禁止重复 `parseObject`/基础 modal 壳 |
| 文件体量预算 | 脚本 | 新增文件 ≤500 行；存量 >700 行纳入“待拆清单”，只减不增 |
| 类型与契约 | `go vet`、`vue-tsc`、OpenAPI 生成检查、buf/proto 检查 | `any` 新增需注释豁免；REST/gRPC 契约变更必须同步生成物 |
| 构建与测试 | CI（§8.2） | `go test ./...`、`-race`、`vitest`、`vite build` 体积预算、Playwright、Lighthouse ≥90、E2E 冒烟 |
| 文档同步 | PR 模板 + 检查 | 修改路由/环境变量/部署方式/表结构必须更新 `docs/README.md` 对应条目；新增 API 必须更新 OpenAPI 与 endpoints.ts |

### 11.2 流程规范

1. **ADR 机制**：架构级决策（新依赖、分层调整、跨域数据访问、部署形态变化、公共组件边界）先写 `docs/adr/NNNN-*.md`（模板：背景/决策/备选/影响/回滚），评审后实施。
2. **公共模块准入（Reuse Review）**：
   - 出现第 2 处相同逻辑/UI 时，必须评估抽到 `shared/`（前端）或 `ports/platform`（后端）；PR 检查清单勾选“是否复用已有组件/工具”。
   - 公共模块必须满足：单一职责、无业务域状态耦合、可配置（通过 props/options/接口参数）、有单元测试、有明确导出入口（`index.ts` / 包级接口），禁止 `shared` 反向依赖业务。
3. **依赖变更审核**：新增 Go/npm 依赖需说明替代方案、维护活跃度、许可证、包体影响；优先标准库/已有依赖；Docker/Go/Node 版本统一由 `.tool-versions`/`go.mod`/`package.json engines` 说明并在 CI 校验。
4. **代码评审清单（PR Template）**：改动关联 Issue ID；分层/依赖规则；测试与覆盖率；错误码与日志；安全（鉴权/输入/密钥）；迁移/回滚；文档；性能影响（前端 chunk、SQL 索引）。
5. **版本与发布**：SemVer 用于应用与 Helm Chart；`v*` tag 唯一发布触发；镜像 tag 用 `vX.Y.Z` + commit sha；Hotfix 从 tag 分支；变更日志自动生成。
6. **文档治理**：`docs/README.md` 为唯一索引，分为“当前基线 / 设计与规范 / 历史归档”；每次架构迭代结束更新状态；旧审计文档顶部加归档声明，禁止把设计稿当已实现说明。
7. **定期健康检查**：每月执行一次架构指标快照（包行数 Top10、依赖 fan-in/out、无测试包清单、chunk 体积、重复扫描、覆盖率、未提交路径数），纳入 `docs/health/YYYY-MM.md`。

---

## 12. 方案验收总览（与路线图对应）

| 架构目标 | 量化验收 | 对应问题 | 阶段 |
|---|---|---|---|
| 构建发布可复现 | 干净 clone 执行 `make build`/`make ci`/`docker build` 全通过；仓库无旧主机/密钥路径硬编码 | ISS-001, ISS-002, ISS-011 | Phase 0 |
| 部署配置收敛 | 仅 1 套 Helm Chart；`helm lint/template` 通过；默认 values 无弱口令；探针为 `/healthz`/`/readyz` | ISS-003, ISS-018, ISS-019, ISS-026 | Phase 0 |
| 分层与端口清晰 | 架构检查覆盖全部包并 fail-closed；`logic` 不依赖 `gateway`；`gateway.go` ≤400 行；Store 主文件 ≤600~700 行 | ISS-007, ISS-016, ISS-017, ISS-024 | Phase 1 |
| 核心可靠性 | 批量推理 panic/超时/重启恢复测试通过；断 Redis 时限流与配额仍生效；Outbox 事件不丢 | ISS-005, ISS-006, ISS-010, ISS-023 | Phase 1 |
| 前端性能与质量 | 最大 chunk <400 kB（gzip <150 kB）、无 >500 kB 告警；`IdeView` ≤500 行；CI 跑 Playwright 4 浏览器 + Lighthouse Perf/A11y ≥90 | ISS-013, ISS-014, ISS-015, ISS-021 | Phase 2 |
| 安全基线 | 全局安全头/CSP 生效；认证限流多副本/Redis 故障测试通过；Token 不存 localStorage（或完成 Cookie 迁移） | ISS-008, ISS-009, ISS-022 | Phase 2 |
| gRPC 闭环 | identity、modelasset 生产路径经 gRPC（可切远程）；健康检查/拦截器/重试可用；单体模式仍一键运行 | ISS-004, ISS-020 | Phase 3 |
| 可观测与测试网 | 关键运行时包全部有测试；DB 池/Redis 降级/批量/Outbox/gRPC 指标齐全；无测试 internal 包 ≤5 | ISS-012, ISS-023, ISS-024 | Phase 1~4 |
| 文档与治理 | `docs/README.md` 唯一索引；旧文档归档标记；ADR/复用审核/根因检查规则运行 | ISS-025, ISS-027 | Phase 0/4 |

> 详细时间节点、每阶段交付物与验收命令见《优化实施路线图_2026-12-28.md》。