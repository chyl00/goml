# 项目整体介绍 · PROJECT_OVERVIEW

## 1. 项目定位

Mini Compute Platform（MCP）：一个面向 ML 训练/推理的工作负载平台，提供算力任务调度、训练流水线、推理网关（OpenAI 兼容）、在线 IDE、模型资产与多租户治理能力。

## 2. 技术栈

| 层 | 技术 | 版本/证据 |
|----|------|-----------|
| 后端语言 | Go | go.mod `go 1.26.0` |
| Web 框架 | go-zero（rest 五层分层） | `github.com/zeromicro/go-zero v1.11.0` |
| ORM/DB | database/sql + pgx v5 | `github.com/jackc/pgx/v5 v5.13.0`，PostgreSQL |
| 缓存/队列/限流 | go-redis v9 | `github.com/redis/go-redis/v9 v9.22.0` |
| 配置 | viper | `github.com/spf13/viper v1.21.0` |
| 鉴权 | JWT (golang-jwt/v5) | `v5.3.1` |
| 可观测 | Prometheus client_golang + OpenTelemetry（otlp/stdout） | `v1.24.1` |
| K8s | client-go v0.35.9（CRD/Job/Informer） | `k8s.io/*` |
| 前端 | Vue 3.5 + TypeScript 5.9 + Vite 6.3 + Ant Design Vue 4.2 + Pinia 3 + Vue Router 4 | `deployments/web/package.json` |
| 容器/编排 | Docker、docker-compose、Helm（deployments/）、CRD（trainingjob/inferenceservice） | `deployments/` |
| 测试 | Go `testing`（store/gateway/provider/tests 包）；前端 vitest 已声明但无测试文件 | 见 §6 |

## 3. 入口与启动

- 后端入口：`cmd/server/main.go`（约 1102 行）
  - 流程：加载配置 → 初始化 tracing → 信号监听 → 打开 PG 连接池 → `-migrate` CLI 分支（执行内嵌迁移后退出）→ K8s client（连不上不阻塞）→ Redis（连不上降级）→ 组装 queue/limiter/doneCache/apiLimiter/eventPublisher → auth（secret 为空 = DEV 免鉴权）→ store/userStore/mlflow → svc.ServiceContext → gateway（含语义缓存）→ `rest.MustNewServer` → `handler.RegisterRoutes` → 挂 `/metrics`、静态 `/web` → 启动 8+ 后台循环（scheduler/k8s 控制器/training/pipeline/inference/dispatch/reconcile/metrics/drift）→ `server.Start()` → 10s 排空后退出。
- 前端入口：`deployments/web/src/main.ts` → `App.vue`（包 `MainLayout`）→ `router`（`createWebHistory('/web/')`，18 路由懒加载 + MENU）。
- 迁移入口：`internal/migration`（`migrations/*.sql` 33 个文件 + `embed.go`），`go run ./cmd/server -migrate` 触发。

## 4. 目录结构与职责

```
cmd/server/        组合根（main.go：组装 + 后台循环 + 流水线状态机）
internal/
  handler/         路由层（routes.go + 22 个 handler，解析请求/写响应 envelope）
  logic/           业务层（20 文件：任务/训练/推理/模型版本/实验数据/导出/IDE/治理/AI 辅助）
  store/           仓储层（task.go 1282 行上帝文件 + 其余聚合）
  model/           领域模型（状态机定义，json tag 单一事实源）
  types/           HTTP 契约（types.go 1152 行，~70 结构）
  gateway/         推理网关（OpenAI 兼容入口/路由/熔断/语义缓存，1316 行）
  provider/        模型供应商抽象
  k8s/             K8s 适配（CRD/Job/Informer/3 控制器）
  scheduler/       准入调度（队列/并发分组/限流）
  mlflow/          MLflow 集成（实验/模型注册）
  queue/ limiter/ cache/ eventbus/ ratelimit/ metrics/ tracing/ redisx/ migration/ auth/ config/ util/ constants/ errcode/ svc/
deployments/web/  Vue 3 前端（src/{api,router,stores,layouts,composables,components,views,styles,types,utils}）
migrations/        33 个 SQL 迁移（001_init … 033_ide_experiment_run）
deployments/       Dockerfile/compose/Helm/CRD/Prometheus/Grafana/airflow/mlflow/loadtest
docs/              设计/审计/契约文档
proto/             gRPC 契约（6 服务，已 protoc 校验，未生成代码）
tests/             集成/流水线/推理/训练/redis 测试
```

## 5. 数据存储

- PostgreSQL：唯一持久化（任务/训练/流水线/模型版本/实验数据/导出/推理服务/用量/API Key/IDE/项目/审计等）。
- Redis：队列消费、并发限流、终态幂等缓存、API 限流、事件总线、语义缓存（多实例共享）。
- K8s：任务 Job、训练 Job（Gang）、推理 Service/Deployment、CRD（Task/TrainingJob/InferenceService）。
- MLflow：实验与模型注册（Tracking URI 可空，空则相关 API 503 降级）。

## 6. 测试方式

- 后端：`internal/store/{task,ide,experiment}_test.go`、`internal/gateway/gateway_test.go`、`internal/provider/provider_test.go`、`tests/{pipeline,integration,inference,redis,training}_test.go`（10 个文件）。
- 前端：`vitest` 已声明（package.json），但 `src/` 下无任何 `.test.ts`/`.spec.ts`——**前端测试覆盖为 0**。

## 7. 构建/部署流程

- 后端：`go build ./cmd/server`；迁移内嵌（`//go:embed migrations`）；Web 静态资源 `//go:embed dist`（`deployments/web/embed.go`，`fs.Sub` 到根）。
- 前端：`cd deployments/web && npm run build`（vue-tsc -b && vite build）→ 产出 `dist/`，由后端 embed 托管于 `/web`。
- 部署：`deployments/Dockerfile`、`docker-compose.yml`、Helm chart、CRD、Prometheus/Grafana 配置、`alerting-rules.yml`。
