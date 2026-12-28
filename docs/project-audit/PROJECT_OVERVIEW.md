# 项目整体审计总览（PROJECT_OVERVIEW）

- 审计对象：`/home/<deploy-user>/goproject/src/base`（Go 后端 + Vue 3 WebUI）
- 审计日期：2026-12-28
- 代码基线：`HEAD = e4ffe35`（`fix(web): 侧边栏选中样式不随页面切换 — 改用 selected-keys`）
- 工作区状态：`git status --porcelain` 共 **200** 条未提交/未跟踪变更（审计期间未做任何修改）
- 审计性质：**第一阶段只读审计**。本阶段未修改任何源码、配置、依赖，未执行依赖安装、升级或部署；只生成 `docs/project-audit/` 下 7 份审计文档。
- 说明：`docs/project-audit/` 原有一套 2026-12-26 的旧审计文档，本轮已按当前源码重新审计并覆盖同名 7 份文件。旧结论凡与当前源码不一致的，均以本轮源码证据为准。

---

## 1. 项目定位与整体健康状况

该项目是一个面向前端展示与后端编排的 **Mini ML Platform（迷你机器学习平台）**：提供计算任务提交/调度/队列/K8s 下发、训练任务与流水线、MLflow 实验追踪与模型注册、在线推理网关与模型服务、推理治理（API Key/用量/评测/血缘）、IDE 代码工作空间与 AI 辅助、Cron/模板/收藏/仪表盘等能力。

**整体健康判断（基于本轮源码可见证据）：**

| 维度 | 判断 | 主要依据 |
|---|---|---|
| 代码组织与规模 | 中大型单仓，分层名义存在，但核心链路多、横向耦合重 | 46 个 Go 包（internal 32 顶层 + gateway 4 子包 + cmd 2 + gen 8）；`logic` 约 30 个生产文件；`store` 单接口 158 个方法 |
| 核心任务链路 | **存在 P1 级可靠性/一致性问题**，正常路径可运行，异常与多副本路径缺陷集中 | 依赖任务推进不推队列、CRD 失败漏释放 PG 名额、数组作业部分失败不可恢复、Redis 故障无降级等（详见 `RISK_REGISTER.md`） |
| 安全与多租户 | **风险较高**，已确认任意本地文件读取（P0）与核心资源缺少归属校验（P1） | `modelversionlogic.go` / `exportlogic.go` 权重路径未限制；`authz.go` 仅用于 4 类资源；`submitter` 取自请求体 |
| 部署与交付 | **接近不可用**：干净检出构建、Docker 构建、CI 部署、默认 compose/Helm 启动均有阻断问题 | `web/embed.go` + `.gitignore/.dockerignore`；`Dockerfile.runtime` 依赖 `bin/server`；CI 与 Makefile 构建顺序；Helm 缺 `gateway.apiKeys` |
| 测试与门禁 | 单元测试有一定覆盖，但关键并发/调度/后台循环包无测试，CI 漏跑部分已存在测试的包，E2E/Lighthouse 未入 CI | `ci.yml` 仅列部分包；16 个 `internal` 包无 `*_test.go`；`web/e2e-ui` 未接入工作流 |
| 功能完整度 | 多数功能有实现，但存在明显“表面实现/未接线” | Webhook 回调 `FireWebhook` 全仓无调用方；EventBus 无订阅者；Clusters 仅 CRUD 不参与调度；Queues/Sensors 无公开 API；gRPC `gen/*` 生产零引用 |
| 文档与现状一致性 | 旧审计文档、README、Helm、配置注释存在明显漂移 | README 仍写 `deployments/web`；旧审计写 `cmd/server/main.go` 1102 行；`bootstrap.go` 保留不可达 dev 分支；双份 Helm Chart |

**审计结论摘要：** 项目功能面广、代码量较大，但当前处于“功能持续叠加、工程收口不足”的状态。首要任务不是继续加功能，而是先修复构建/部署链、任意文件读取与租户隔离，再收敛任务调度/训练/推理/导出的异常状态机，最后做架构分层与公共能力收口。

---

## 2. 技术栈

### 2.1 后端（Go）

| 项目 | 技术/版本 | 证据 |
|---|---|---|
| 语言/模块 | Go `1.26.0`，module `base` | `go.mod` |
| Web 框架 | `github.com/zeromicro/go-zero/rest`，`rest.MustNewServer` + 自定义路由/中间件 | `internal/bootstrap/bootstrap.go`、`internal/handler/routes.go` |
| 数据库 | PostgreSQL，标准库 `database/sql` + `pgx` 驱动 | `internal/store/task.go` 等 |
| 缓存/队列/限流 | Redis（go-redis v9）：List 队列、Pub/Sub、缓存、限流、语义缓存 | `internal/queue/queue.go`、`internal/eventbus/eventbus.go`、`internal/limiter/limiter.go`、`internal/ratelimit/ratelimit.go`、`internal/redisx` |
| 配置 | `spf13/viper`（YAML + 环境变量覆盖 + 启动强校验） | `internal/config/config.go` |
| 认证 | 自签 JWT（HS 系列 HMAC）、角色 `viewer/submit/admin`、用户 `token_version` | `internal/auth/auth.go`、`internal/logic/authz.go`、`internal/handler/routes.go` |
| 可观测性 | Prometheus 指标、OpenTelemetry（可选）、请求日志中间件 | `internal/metrics`、`internal/tracing`、`internal/bootstrap/bootstrap.go` |
| K8s 集成 | `k8s.io/client-go` 动态/类型化客户端；CRD：`Task`、`TrainingJob`、`InferenceService`；进程内控制器（任务/推理） | `internal/k8s/*.go`、`internal/worker/worker.go` |
| 实验追踪 | 自研 MLflow REST 客户端 | `internal/mlflow/client.go` |
| gRPC | `google.golang.org/grpc`；`proto/` 8 个文件、8 个 service、136 个 RPC、`gen/` 8 个 Go 文件；**生产代码零引用**，仅 `internal/grpcx` 有单测 | `proto/**`、`gen/**`、`internal/grpcx/*` |
| OpenAPI/Swagger | 自研 `cmd/openapi-gen` + `internal/swagger` Catalog | `cmd/openapi-gen`、`internal/swagger` |

### 2.2 前端（WebUI）

| 项目 | 技术 | 证据 |
|---|---|---|
| 框架 | Vue 3 + TypeScript + Vite | `web/package.json`、`web/vite.config.ts` |
| UI 组件 | Ant Design Vue（图标按需） | `web/package.json` |
| 状态/路由 | Pinia + Vue Router（路由级懒加载） | `web/src/router/index.ts`、`web/src/stores/*` |
| 编辑器 | CodeMirror 6（手动 chunk `codemirror`，构建告警约 702.56 kB / gzip 246.86 kB） | `web/vite.config.ts`、`web/src/shared/components/ide/CodeEditor.vue` |
| 测试 | Vitest（此前基线 16 个文件/69 用例）；Playwright/Lighthouse 脚本未接入 CI | `web/package.json`、`web/e2e-ui`、`.github/workflows/ci.yml` |
| 构建产物 | `web/dist` 由 `//go:embed all:dist` 嵌入 Go 二进制 | `web/embed.go` |

### 2.3 部署与运维

- 容器：`deployments/Dockerfile`（多阶段 Go 构建）、`deployments/Dockerfile.runtime`（复制本机 `bin/server`）
- Compose：`deployments/docker-compose.yml`（开发）、`deployments/docker-compose.prod.yml`（生产）
- Helm：存在 **两套** Chart：`helm/`（根）与 `deployments/helm/mini-ml-platform/`（旧版）
- CI/CD：`.github/workflows/ci.yml`、`release.yml`；Makefile 提供 build/deploy/arch-check/openapi/proto 等目标
- 迁移：`migrations/*.sql` 共 40 个文件，带 `migrations/embed.go`，通过 `server -migrate`（Helm migrate-job）执行

---

## 3. 程序入口与运行流程

### 3.1 后端入口

- `cmd/server/main.go`：仅 29 行，调用 `bootstrap.Run()`。
- `internal/bootstrap/bootstrap.go`（237 行）负责全部装配，主要顺序：
  1. 解析命令行参数（含 `-migrate`），加载配置 `config.Load(configPath)`；**配置校验失败会直接终止启动**（见 `internal/config/config.go:475-510`）。
  2. 初始化 tracing（可选）、连接 PostgreSQL 并 `Ping`。
  3. 若 `-migrate`：调用 `migration.Apply` 后退出（嵌入迁移文件）。
  4. 初始化 Redis（失败仅打日志继续）、K8s 客户端（失败置 nil 继续）、Store/UserStore、Cache、EventBus Publisher、Queue、Limiter、Gateway、MLflow Client，构造 `svc.ServiceContext`。
  5. 启动 `worker.Start(...)` 后台循环（调度、对账、队列消费、训练/推理派发等；**多数循环只在 K8s 客户端非 nil 时启动**）。
  6. 构建 `rest.Server`，挂载 `/api/v1/*` 业务路由、OpenAI 兼容 `/v1/*` 网关路由、`/metrics`、`/web` 嵌入静态资源与 SPA fallback；收到退出信号后优雅关闭。

### 3.2 前端入口

- `web/src/main.ts` 创建 Vue App（Pinia、Router、Ant Design Vue）。
- `web/src/router/index.ts`：路由级懒加载视图；`beforeEach` 读取 localStorage token 并调用 `auth.fetchMe()` 拉取用户信息/角色；未登录跳转 `/login`。
- `web/src/shared/api/client.ts`：统一 fetch 封装，注入 `Authorization: Bearer <token>`；响应为 JSON envelope `{code, message, data}` 时按 `code !== 0` 抛错；401 时清空 token 并 `window.location.href='/web/login'`。
- 后端通过 `rest.WithFileServer("/web", http.FS(web.DistFS()))` 托管嵌入的 `web/dist`；SPA 路由在 `/web` 前缀下由 fallback 处理。

### 3.3 配置与启动校验（关键事实）

- `internal/config/config.go` 对以下值 fail-fast：`db` 基础字段、`auth.secret` 为空或等于默认值 `dev-secret-change-in-production`、`gateway.apiKeys` 为空、`auth`/`db` 等非法值。
- `configs/config.yml` 中 `auth.secret` 正是 `dev-secret-change-in-production`，`gateway.apiKeys` 为 `sk-mini-inference-dev`，`scheduler.simulate: false`。
- 因此：**不带环境变量直接运行默认配置会启动失败**；`deployments/docker-compose.yml` 未注入 `AUTH_SECRET`，`helm` 默认 ConfigMap 未包含 `gateway` 段且 Deployment 未注入 `GATEWAY_API_KEYS`，详见 `RISK_REGISTER.md` P0-03。
- `internal/bootstrap/bootstrap.go:122-130` 仍保留 `if cfg.Auth.Secret == ""` 的 dev 模式告警分支，但在当前校验下不可达（代码/注释漂移）。

---

## 4. 目录结构与实际职责

| 目录/文件 | 实际职责 | 备注（审计发现） |
|---|---|---|
| `cmd/server/` | 后端主程序入口（29 行） | 装配集中在 `internal/bootstrap` |
| `cmd/openapi-gen/` | 从 `internal/swagger` 生成/校验 `docs/openapi.yaml` | CI 用 `-check` 校验漂移 |
| `internal/bootstrap/` | 依赖装配、启动/关闭、后台循环启动 | 降级分支与 worker 启动条件存在不一致（无 K8s 模式功能残缺、Redis 故障日志声称 direct-k8s 降级但无实现） |
| `internal/config/` | 配置结构、加载、环境变量、校验 | 默认配置与 deploy 配置不匹配 |
| `internal/handler/` | HTTP 路由、中间件、参数解析、错误响应、角色矩阵 | 29 个生产文件；`routes.go` 389 行；解析方式混用 `httpx.Parse`/`decodeJSONBody` |
| `internal/logic/` | 业务逻辑（任务、训练、推理、实验/模型/导出、IDE、AI、治理、用户等） | 约 30 个生产文件；含 `tasklogic.go` 660、`traininglogic.go` 637、`exportlogic.go` 770、`governance_logic.go` 677、`iderepositorylogic.go` 602 等大文件；`logic` 直接依赖 `gateway` |
| `internal/store/` | PostgreSQL 存储实现与 `Store` 接口 | `interfaces.go` 158 个方法、20 处 `any`；store 反向导入 `internal/types`（含 `CreateTemplate` 断言 `*types.TemplateReq`）；含 store 测试（testcontainers/PG） |
| `internal/model/` | 领域数据模型（Task/TrainingJob/Inference/Experiment/IDE/User 等） | 与 `types` 存在 DTO/领域模型重复（23 行 JSON 结构重复基线） |
| `internal/types/` | HTTP 请求/响应 DTO 与 OpenAPI 类型 | 导入 `internal/mlflow`（DTO 依赖外部客户端类型） |
| `internal/gateway/` | OpenAI 兼容推理网关：鉴权、路由、Provider 调用、限流/配额/语义缓存/日志 | `gateway.go` 1401 行；4 个子包 `auth/quota/semcache/stats`；依赖 `store` 仅取哨兵错误 |
| `internal/provider/` | 多厂商 Provider 注册表、OpenAI 兼容适配、Mock Upstream、熔断器 | 有单测，但 CI 未运行该包 |
| `internal/svc/` | `ServiceContext` 依赖容器 | 单一结构体暴露全部依赖（Store/UserStore/K8s/Queue/Cache/Events/MLflow/Gateway/Config） |
| `internal/auth/` | JWT 签发/解析、RBAC 中间件、角色表 | `Parse` 接受任意 HMAC 系列算法；`TokenVersion` 校验查 DB |
| `internal/scheduler/` | 任务调度循环：排队/依赖/并发组/抢占/模拟/清理 | 每 500ms 全量扫描有限页；WakeBlocked/WakeDependents 与派发脱节 |
| `internal/worker/` | 队列消费、K8s 下发、任务对账、训练/推理/流水线/Cron/Sensor 循环 | 多个后台循环无 leader 选举；部分分支只在 K8s 非 nil 时启动 |
| `internal/queue/` | Redis List 任务队列（LPUSH/BRPOP） | 无可靠性消费确认/重试；消息丢失依赖扫描兜底但兜底不全 |
| `internal/limiter/` | Redis 并发限流器（按并发组） | `cli==nil` 时 fail-open 返回允许 |
| `internal/ratelimit/` | API 限流（Redis） | nil/Redis 错误 fail-open（代码注释明确） |
| `internal/cache/` | Redis 通用缓存 | 未逐一核验 |
| `internal/redisx/` | Redis 客户端初始化 | — |
| `internal/eventbus/` | Redis Pub/Sub 事件发布（best-effort） | 全仓无订阅方，发布失败静默；无 Outbox |
| `internal/webhook/` | 回调 URL 校验与异步 POST | `ValidateURL` 有私网/回环拦截，但存在 DNS rebinding；调用方 `FireWebhook` 全仓无调用 |
| `internal/k8s/` | CRD 类型定义、客户端、Task/Inference 控制器、训练资源清理 | 依赖 `client-go`；外部推理后端由控制器探测 |
| `internal/mapping/` | 领域模型 → K8s CRD Spec 映射 | 有单测 |
| `internal/mlflow/` | MLflow REST Client | 无单测（零测试包） |
| `internal/cron/` | 5 字段 Cron 表达式匹配 | 有单测 |
| `internal/migration/` | 迁移加载与执行（embed） | 存在带破坏性的清理 SQL（迁移 038 删除孤儿行） |
| `internal/metrics/` `internal/tracing/` `internal/swagger/` `internal/errcode/` `internal/util/` `internal/constants/` | 指标、链路追踪、OpenAPI Catalog、错误码、工具、常量 | `errcode` 与 `util` 有测试，`swagger` 有测试，`tracing` 无测试 |
| `internal/grpcx/` | gRPC 客户端/服务端选项、重试、健康注册 | 有单测，但生产零引用 |
| `web/` | Vue 3 前端源码与嵌入入口 | 42 个 `.vue`、26 个视图；`src/views/IdeView.vue` 1904 行、`ReposView.vue` 830 行；`web/legacy` 仍有 7 个被 git 跟踪的旧文件 |
| `web/e2e-ui/` | Playwright/E2E 与 Lighthouse 脚本 | 未在 CI 工作流中执行 |
| `proto/` `gen/` | gRPC proto 与生成桩 | 生产零引用 |
| `migrations/` | PostgreSQL 迁移 SQL（40 个） | 启动/Job 重复执行依赖幂等写法；含清理型 DELETE |
| `deployments/` `helm/` | 容器、Compose、K8s 部署清单与 Chart | 构建/启动/密钥/模拟模式缺陷集中；双 Chart 不一致 |
| `.github/workflows/` `Makefile` | CI/CD 与本地构建入口 | 干净检出构建失败；deploy 指向旧主机 `<prod-host>` 与固定 SSH key |
| `scripts/architecture/` | 架构依赖门禁与重复代码扫描 | `check_architecture.py` 有白名单；`duplicate_scan.py` 阈值 min-lines 14 / fail-above 2 |
| `tests/` | 集成/API 测试脚本 | `test-integration` 需 `TEST_PG_DSN`，CI 未运行；`test-api.sh` 需运行中服务 |
| `docs/project-audit/` | 本轮审计文档目录 | 由本轮新文档覆盖旧版 |

---

## 5. 构建、测试与部署流程（现状）

### 5.1 本地/CI 构建链

- 正常预期顺序：`cd web && npm ci && npm run build` → `go build -o bin/server ./cmd/server`。
- 实际现状：
  - `web/embed.go:11` 使用 `//go:embed all:dist`，但 `.gitignore:8` 与 `.dockerignore:5` 排除 `web/dist`。
  - `Makefile:49-51` 的 `build` 先 `go build` 再 `npx vite build`（顺序错误，干净环境必失败）。
  - `.github/workflows/ci.yml` 的 `backend-lint` 在 checkout 后直接 `go build ./cmd/server`，未构建前端；`docker-build` 使用 `deployments/Dockerfile.runtime` 但未先产出 `bin/server`；`deploy` job 未 `setup-go`/`setup-node`/`npm ci`，且先 `go build` 后 `npx vite build`。
  - `deployments/Dockerfile` 用 `golang:1.25`（`go.mod` 要求 `go 1.26.0`），且直接 `go build`，无前端构建阶段；`.dockerignore` 排除 `web/dist`，多阶段构建也无法在构建上下文中生成 dist。

### 5.2 测试现状（源码证据 + 既有基线）

- 存在 `*_test.go` 的包：`auth, cache, config, gateway, grpcx, handler, k8s, limiter, logic, mapping, model, provider, ratelimit, store, swagger, util` 等。
- **16 个 `internal` 包没有任何 `*_test.go`**：`bootstrap, constants, cron, errcode, eventbus, metrics, migration, mlflow, queue, redisx, scheduler, svc, tracing, types, webhook, worker`（关键调度/派发/队列/事件/回调全覆盖缺口）。
- 有测试的包（16 个）：`auth, cache, config, gateway, grpcx, handler, k8s, limiter, logic, mapping, model, provider, ratelimit, store, swagger, util`。
- CI `backend-test` 只列出 `./internal/util/ ./internal/model/ ./internal/config/ ./internal/auth/ ./internal/cron/ ./internal/tracing/ ./internal/mapping/ ./internal/handler/ ./internal/logic/ ./internal/k8s/ ./internal/swagger/ ./internal/grpcx/ ./internal/store/`，**漏跑** `cache/gateway/limiter/provider/ratelimit` 等已有测试包。
- `web` 单测（Vitest）此前基线通过（16 文件/69 用例），但 E2E（`web/e2e-ui`）和 Lighthouse 未在 CI 执行；前端构建存在 >500 kB chunk 警告（CodeMirror 702.56 kB）。
- 本轮为只读审计，未重新执行测试/构建；上述测试运行结果引用前轮基线，需在整改阶段重新验证。

### 5.3 部署流程

- CI `deploy` job：SSH 到 `<prod-host>`，使用本机固定私钥 `~/.ssh/id_ed25519xd`，`StrictHostKeyChecking=no`，`rsync` 排除 `web/dist`，远端执行 `docker compose -f deployments/docker-compose.prod.yml up -d --build server`。
- 旧主机 `<prod-host>` 已送修停用，当前项目主机为 `<dev-host>`（见用户长期记忆/交接信息，代码中未体现）；`Makefile:58-63` 同样硬编码旧主机与 key。
- Helm：根 `helm/` Chart 默认 `configmap.simulate: true`、资源默认值弱口令、缺少 gateway 配置；另一套 `deployments/helm/mini-ml-platform/` 与根 Chart 并存且版本/模板不一致。

---

## 6. 数据存储与外部依赖

- PostgreSQL：任务、事件、并发计数、训练任务、推理服务/请求日志、API Key、用量、评测、流水线、模型版本、实验数据/血缘、导出任务、用户、工作空间/仓库/文件/提交/快照/实验运行、收藏、项目、审计、Cron、模板、传感器、集群等（约 35 张表 / 40 个迁移文件）。
- Redis：任务队列 `compute:queue:pending`（LPUSH/BRPOP）、通用缓存、限流计数、语义缓存、事件 Pub/Sub `compute:events:{taskID}`、API 限流。
- 本地文件系统：模型权重归档默认 `os.TempDir()/mini-compute-model-archive`（`MODEL_ARCHIVE_DIR` 可覆盖）；导出默认 `os.TempDir()/mini-compute-exports`（`EXPORT_ROOT_DIR` 可覆盖）。**多副本不共享、容器重建丢失**，且权重路径用户可控（P0-04）。
- 外部服务：MLflow（`mlflow.baseUrl`）、MinIO/对象存储（训练脚本参数使用 `minio.podEndpoint`）、Kubernetes API、LLM Providers、DuckDuckGo HTML 搜索端点（`ai.webSearchEndpoint`）。

---

## 7. 运行流程简图

```
用户/前端
  │  fetch /api/v1/* (JWT) 或 /v1/* (API Key)
  ▼
go-zero rest Server (handler 中间件: recovery/log/rate/auth/RBAC/metrics/audit?)
  ├─ /api/v1/tasks ──► TaskLogic.Submit ──► Store.Submit(PG 事务算初始 phase)
  │                         └─ Queue.Push(Redis) ──► Worker dispatchOne ──► K8s Task CRD
  │                                                    ▲
  │   Scheduler 每 500ms: 扫描 Queued/Blocked/Running ─┘
  │   Worker reconcile: K8s Job 状态 → Store.Transition/Complete → PG+事件+释放名额
  ├─ /api/v1/training-jobs ─► TrainingLogic ─► PG Pending ─► Worker 下发 TrainingJob CRD
  │                                              └─► 对账/自动重试 + MLflow 产物回填
  ├─ /api/v1/inference-services ─► InferenceLogic ─► Worker 下发 InferenceService CRD
  │   /v1/chat/completions ─► Gateway(API Key/限流/路由/Provider/缓存/用量)
  ├─ /api/v1/models|model-versions|experiment-data|exports ─► 本地归档/打包 zip
  ├─ /api/v1/workspaces|repositories|... ─► PG 存储源码/快照/提交 ─► IDE 实验运行 → TrainingLogic
  └─ /api/v1/ai/assist ─► AIAssistLogic ─► Gateway.PlaygroundCall + DuckDuckGo 网页搜索
```

---

## 8. 审计范围与覆盖记录（已分析 / 未逐行分析）

### 8.1 已重点阅读并形成证据（相对路径）

- 入口/装配/配置：`cmd/server/main.go`、`internal/bootstrap/bootstrap.go`（全文）、`internal/config/config.go`（默认值/环境变量/校验，行 300-520）、`configs/config.yml`、`internal/svc/servicecontext.go`（类型/构造）
- 任务核心链路：`internal/logic/tasklogic.go`（全文）、`internal/store/task.go`（提交/列表/Transition/Complete/RetryFailed/WakeDependents/CheckDeps/模板部分，行 105-776、860-955）、`internal/scheduler/scheduler.go`（全文）、`internal/worker/worker.go`（启动/队列/派发/对账/训练/流水线/推理循环大部分，行 70-135、200-470、490-1080 的已读段落）、`internal/queue/queue.go`、`internal/limiter/limiter.go`、`internal/ratelimit/ratelimit.go`（行 1-125）、`internal/model/task.go`
- 认证/用户/路由：`internal/handler/routes.go`（路由表/中间件/RBAC）、`internal/handler/authratelimit.go`、`internal/handler/authhandler.go`、`internal/handler/errorx.go`、`internal/handler/jsonbody.go`、`internal/handler/taskhandler.go`（关键 handler/SSE）、`internal/handler/batchhandler.go`、`internal/handler/playgroundhandler.go`、`internal/logic/authz.go`、`internal/auth/auth.go`、`internal/logic/userlogic.go`
- 训练/推理/实验/模型/导出：`internal/logic/traininglogic.go`（全文）、`internal/logic/inferencelogic.go`（全文）、`internal/logic/playgroundlogic.go`、`internal/logic/batchinferencelogic.go`、`internal/logic/aiassistlogic.go`、`internal/logic/ai_websearch.go`、`internal/logic/governance_logic.go`（前 220 行及函数清单）、`internal/logic/modelversionlogic.go`、`internal/logic/experimentdatalogic.go`（创建/血缘部分）、`internal/logic/exportlogic.go`（创建/执行/打包主体）、`internal/logic/experiment_helpers.go`（归档/解析辅助）、`internal/logic/iderepositorylogic.go`（全文）、`internal/logic/ide_helpers.go`（全文）、`internal/logic/ideworkspacelogic.go`、`internal/logic/aiassistlogic.go`
- 网关/存储/基础设施：`internal/gateway/security.go`、`internal/gateway/gateway.go`（初始化、模型列表、ChatCompletions 前半）、`internal/gateway/auth/*`、`internal/store/training.go`（取消/派发/重试相关）、`internal/store/interfaces.go`（统计）、`internal/eventbus/eventbus.go`、`internal/webhook/webhook.go`、`internal/k8s/inference_controller.go`（部分）、`internal/k8s/client.go`（CRD 创建幂等部分）、`internal/mapping/inference.go`
- 部署/CI/前端：`.github/workflows/ci.yml`、`Makefile`、`deployments/Dockerfile`、`deployments/Dockerfile.runtime`、`deployments/docker-compose.yml`、`deployments/docker-compose.prod.yml`（相关段）、`helm/values.yaml`、`helm/templates/configmap.yaml`、`helm/templates/server-deployment.yaml`、`helm/templates/secret.yaml`、`.gitignore`、`.dockerignore`、`web/embed.go`、`web/package.json`、`web/vite.config.ts`、`web/src/router/index.ts`、`web/src/shared/api/client.ts`、`web/src/stores/auth.ts`、`web/src/shared/composables/useLogStream.ts`、若干前端视图统计
- 测试/契约：`internal/store/harness_test.go`、`scripts/architecture/check_architecture.py`、`proto/`、`gen/` 规模统计

### 8.2 已浏览但未逐行核验（结论中标“待验证”）

- `internal/gateway/gateway.go` 的 Provider 路由、流式转发、语义缓存、配额与统计实现细节（行 240-645、900-1401 未逐行读）
- `internal/logic/governance_logic.go` 后半部分（行 220-677）；`internal/logic/exportlogic.go` 行 320-560、620-770；`internal/logic/experimentdatalogic.go` 后半部分；`internal/logic/ide_helpers.go` 中段快照拼接的完整分支；`internal/logic/traininglogics.go` 之外的其他较小 logic（dashboard/favorite/template/audit/webhooktemplate/costestimate 等）仅看函数清单或骨架
- `internal/k8s/controller.go`、`internal/k8s/training_cleanup.go` 等控制器完整实现；`internal/provider/*` 完整实现；`internal/cache` 实现；`internal/swagger` Catalog 逐条内容；全部 `migrations/*.sql` 逐条 DDL（只做了关键幂等/删除语句扫描）
- 前端各视图 `.vue` 完整逻辑（`IdeView.vue` 1904 行、`ReposView.vue` 830 行只读关键段/统计）；`web/src/stores` 其余 store；`web/e2e-ui` 用例内容
- `proto/*.proto` 逐服务定义、`gen/*` 生成代码内容（只做规模与引用统计）；`tests/` 下集成测试内容
- 旧审计文档 `docs/project-audit/*`（2026-12-26 版）仅作为线索比对，未逐段照搬；上一轮 2026-12-28 四份文档与本轮结论存在交集，但本轮以当前源码为准

### 8.3 “待验证”边界说明

本轮严格遵守“无源码证据不下结论”的原则：凡未完整阅读的模块，在 `MODULE_INVENTORY.md` 中标注审计深度；在 `RISK_REGISTER.md` 中对需要运行验证的条目明确写明“是否需要进一步验证=是”，不把推测写成已确认 Bug。