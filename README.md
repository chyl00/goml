<h1 align="center">Mini ML Platform</h1>

<p align="center">
  <strong>面向算法团队的轻量级 MLOps 与通用容器批处理平台</strong><br>
  把「数据集 → 训练 → 模型版本 → 推理服务 → API 调用」收进一条清晰的主路径
</p>

<p align="center">
  <a href="https://github.com/chyl00/goml/actions/workflows/ci.yml"><img src="https://github.com/chyl00/goml/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&amp;logo=go&amp;logoColor=white" alt="Go 1.26">
  <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&amp;logo=vuedotjs&amp;logoColor=white" alt="Vue 3.5">
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat-square&amp;logo=postgresql&amp;logoColor=white" alt="PostgreSQL 17">
  <img src="https://img.shields.io/badge/Kubernetes-K8s-326CE5?style=flat-square&amp;logo=kubernetes&amp;logoColor=white" alt="Kubernetes">
</p>

<p align="center">
  <a href="docs/manual.md">用户手册</a> ·
  <a href="docs/integration.md">接入文档</a> ·
  <a href="docs/openapi.yaml">OpenAPI</a> ·
  <a href="docs/platform-runbook.md">运维手册</a> ·
  <a href="CHANGELOG.md">变更记录</a>
</p>

---

Mini ML Platform 是一个基于 **Go + Vue 3** 的多租户机器学习与通用容器批处理平台。它把数据、训练、模型版本、推理服务与 API 网关串成一条可落地的闭环，同时为在线 IDE、AI 辅助、流水线、监控治理等能力预留了统一的扩展框架。

> [!TIP]
> **先跑通，再扩展。** 核心主路径位于导航「开始 / 核心流程」，扩展模块按需使用，不打扰最常用的 ML 工作流。

## 核心主路径

```mermaid
flowchart LR
    Dataset["数据集<br/>版本 · Schema · SHA-256"] --> Training["训练作业<br/>镜像 · 超参 · 资源"]
    Training --> Experiment["实验与模型版本<br/>MLflow 指标 · 权重快照"]
    Experiment --> Inference["推理服务<br/>在线端点 · 批量推理"]
    Inference --> API["API 调用<br/>OpenAI / Triton 兼容"]
```

主路径之外，平台以扩展模块提供：**通用任务、在线 IDE / AI 辅助、流水线、实验数据、导出工具、批量推理、Playground、成本预估、监控与治理**等能力。核心模块与扩展模块在导航中分层展示，详见 [模块收敛规范](docs/module-convergence.md)。

## 平台亮点

- **端到端主路径**：上传数据集 → 选择数据集版本提交训练 → 对比实验与模型版本 → 部署推理 → API 调用，5 分钟跑通完整闭环。
- **两种执行模式**：训练作业绑定数据集、超参与模型产物；通用任务运行任意容器镜像，适合批处理、脚本和数据处理。
- **单一事实源**：MLflow 管理实验指标与注册状态，MinIO 存储物理权重与数据对象，PostgreSQL 管理权限、版本索引、血缘与训练快照。
- **生产级底座**：多租户 RBAC（46 个权限码）、异步派发、乐观锁状态机、内部 gRPC + mTLS、Prometheus / Grafana / Alertmanager 可观测体系。
- **可扩展架构**：10 个独立运行角色 + 内嵌式 Web UI；前端模块由注册表统一驱动，按 `core / extension` 分层演进。

## 架构总览

<p align="center">
  <img src="docs/architecture.svg" alt="Mini ML Platform 架构总览" width="860">
</p>

关键设计：

- **PostgreSQL 是状态真相源**：任务状态迁移使用乐观锁；K8s 仅作为执行层，Controller 每 5 秒对账回写数据库。
- **异步派发**：提交请求只落库并入 Redis 队列，K8s 短暂故障不阻塞提交；无 K8s client 时任务保持 `Pending`。
- **所有路径强制鉴权**：`AUTH_SECRET` 缺失或为公开默认值时拒绝启动；路由权限按权限码 fail-closed 校验。
- **可观测性**：Prometheus 指标 + 19 面板 Grafana 大盘 + Alertmanager；生产 `/metrics` 需 Bearer token。

当前仓库规模：**54 个 SQL 迁移 / 44 张业务表 / 46 个权限码 / 23 个前端模块（13 核心 + 10 扩展） / OpenAPI 122 条路径、168 个操作**。

## 通用任务 vs 训练作业

| 维度 | 通用任务（`/api/v1/tasks`） | 训练作业（`/api/v1/training-jobs`） |
|---|---|---|
| 定位 | 运行任意容器镜像的批处理、脚本、数据处理任务 | 绑定数据集、训练参数、指标与模型产物的训练流程 |
| 是否绑定数据集 / 模型 | 否 | 是（数据集 + 版本、MLflow 实验、模型版本） |
| 运行参数 | 镜像、入口命令 / 参数、工作目录、环境变量、CPU / 内存 / GPU、超时、重试、优先级等 | 数据集版本、训练镜像、超参数、资源规格 |
| 前端入口 | 「通用任务」页（扩展模块分组） | 「训练作业」页（核心流程分组） |

## 技术栈

| 层 | 技术 |
|---|---|
| 后端 | Go 1.26、go-zero REST、gRPC（proto + mTLS）、pgx / PostgreSQL、go-redis、client-go |
| 前端 | Vue 3.5、Vite 6、TypeScript 5.9、Ant Design Vue 4、Pinia、Vue Router、CodeMirror 6 |
| 数据与 ML | PostgreSQL 17、Redis、MinIO、MLflow（实验追踪 / Model Registry） |
| 执行与部署 | Kubernetes（Task CRD + Controller）、Docker Compose（本地 / 生产两套编排）、Helm（根目录 `helm/`） |
| 观测 | Prometheus、Grafana、Alertmanager、OpenTelemetry 风格请求追踪 |
| 工程门禁 | gofmt、go vet、`go test -race`、架构分层 / 重复代码扫描、OpenAPI 漂移检查、buf / proto 兼容性、vue-tsc、Vitest、Vite build |

## 快速开始

**环境要求**：Go 1.26+、Node 24+、Docker Compose；生产执行真实 K8s 作业还需要可用的集群 kubeconfig。

```bash
# 1. 启动本地全栈（Web + PostgreSQL + Redis + MinIO + MLflow + 监控）
docker compose -f deployments/docker-compose.yml up -d

# 2. 执行数据库迁移
docker compose -f deployments/docker-compose.yml run --rm server -migrate=all

# 3. 打开 Web UI
# http://localhost:8080/web/
```

本地 Compose 默认开启模拟调度器，可在无 K8s 环境下体验任务状态流转。

<details>
<summary><strong>开发与验证命令</strong></summary>

```bash
# 后端
gofmt -l .
go vet -tags embed_web ./...
python3 scripts/architecture/check_architecture.py
python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2 --output /tmp/duplicate-scan.md
go run ./cmd/openapi-gen -check
go test -race -tags embed_web ./services/... ./cmd/... ./internal/... ./migrations/... -count=1

# 前端
cd web
npm ci
npx vue-tsc -b
npx vitest run
npx vite build
# 可选：Playwright UI 冒烟与无障碍测试
npm run test:e2e
```

</details>

## API 一览

- 完整 REST 契约：[docs/openapi.yaml](docs/openapi.yaml)（由 `cmd/openapi-gen` 从 `internal/swagger/catalog.go` 与 `internal/types` 生成，CI 校验漂移）。
- 接入指南（鉴权、任务、训练、推理、CRD、Redis、监控与 FAQ）：[docs/integration.md](docs/integration.md)。
- 统一响应：`{"code": 0, "message": "", "data": {...}}`；失败时 `code` 为 HTTP 状态码。
- 认证：`Authorization: Bearer <jwt>`（HS256）；生产入口为 BFF `:8088`，领域服务直连端口仅供内网访问与健康检查。

| 路径 | 说明 |
|---|---|
| `GET /healthz`、`GET /readyz` | 存活与就绪检查（`/readyz` 含下游 gRPC 探活） |
| `/web/` | Web UI（Go embed，SPA history 回退） |
| `/api/v1/auth/login` | 登录获取 JWT |
| `/api/v1/datasets`、`/api/v1/training-jobs` | 数据集与训练作业（核心闭环） |
| `/api/v1/model-versions`、`/api/v1/inference-services` | 模型版本与推理服务（核心闭环） |
| `/api/v1/tasks` | 通用任务（任意容器镜像批处理 / 脚本） |
| `/v1/**`、`/v2/**` | OpenAI 兼容 / Triton 兼容推理网关 |

关键配置优先级：**环境变量 > `configs/config.yml` > 默认值**。生产必须配置 `AUTH_SECRET`（不可为公开默认值）、`INTERNAL_RPC_TOKEN` 与 gRPC mTLS 相关参数；完整配置见 [docs/integration.md](docs/integration.md)。

## 项目结构

| 目录 | 说明 |
|---|---|
| `services/` | 10 个独立运行角色（server / bff / 7 个领域服务 / worker）及各自 Dockerfile |
| `internal/` | 领域逻辑、handler、store、gateway、k8s、metrics、migration 等 |
| `migrations/` | 内嵌 SQL 迁移（001–054） |
| `proto/` + `gen/` | gRPC 契约与生成桩 |
| `web/` | Vue 3 前端；`web/src/shared/modules/registry.ts` 为模块单一事实源 |
| `helm/` | 唯一 Helm Chart（含 CRD、迁移 Job、监控配置） |
| `deployments/` | 本地 / 生产 Compose、Prometheus / Grafana 配置、CRD、loadtest |
| `training/`、`inference/` | 训练与推理脚本、镜像、单测 |
| `scripts/` | 部署辅助与架构门禁脚本 |
| `docs/` | 用户手册、接入、运维、故障排查、架构与 OpenAPI |

前端模块注册表 `web/src/shared/modules/registry.ts` 统一声明 `tier: 'core' | 'extension'`、分组、路径与权限码；扩展模块默认折叠在侧栏「扩展模块」分组中。分层约束见 [docs/architecture/SHARED_MODULE_GUIDELINES.md](docs/architecture/SHARED_MODULE_GUIDELINES.md)。

## 生产部署与 CI

- **生产编排**：`deployments/docker-compose.prod.yml`，BFF `:8088` 统一入口 + 9 个角色服务，各角色独立镜像 `mini-compute-platform/<role>:<tag>`，宿主机映射 `8081–8090`。
- **数据库账号**：应用使用 `ml_app`（仅 DML，由 `scripts/setup_db_app_role.sh` 初始化）；迁移使用 `bff -migrate=all`（54 个内嵌迁移，幂等）。
- **CI/CD**：`.github/workflows/ci.yml` 包含 `backend-lint`、`backend-test`、`frontend-lint`、`docker-build`、`deploy` 五个任务；推送到 `main` 后由 self-hosted runner 执行迁移、重建并启动全部角色容器。
- **发布核验**：`/healthz`、`/readyz`、`/web/` 返回 200；生产部署与排障命令见 [运维手册](docs/platform-runbook.md) 与 [故障排查](docs/troubleshooting.md)。
- **Helm**：根目录 `helm/` 为唯一 Chart（含 CRD、迁移 Job、PrometheusRule、ServiceMonitor、PDB）；`make helm-template` 可渲染校验。

## 文档导航

**使用与接入**

- [用户手册](docs/manual.md) — 功能说明、核心流程与扩展能力
- [接入文档](docs/integration.md) — 鉴权、任务、推理、CRD、监控与 FAQ
- [OpenAPI 契约](docs/openapi.yaml) — 122 paths / 168 operations
- [资产事实源](docs/asset-sources.md) — 数据、权重、模型版本的单一事实源与删除约定

**架构与开发**

- [微服务拆分](docs/microservice-split.md) — 服务边界、数据归属与 gRPC
- [gRPC 通信规范](docs/grpc-communication-spec.md) — 服务契约与调用约定
- [模块收敛规范](docs/module-convergence.md) — 前端 `core / extension` 分层
- [实验管理](docs/experiment-management.md) — 模型版本、实验数据与导出工具集
- [IDE 工作空间](docs/ide-workspace.md) — 在线 IDE、AI 助手与实验运行
- [前端公共层规范](docs/architecture/SHARED_MODULE_GUIDELINES.md) — 公共层分层与复用治理
- [架构总览图](docs/architecture.svg)

**运维与排障**

- [运维命令手册](docs/platform-runbook.md) — 本地开发、测试、构建、部署与运维命令
- [故障排查](docs/troubleshooting.md) — 故障定位路径与处理预案
- [变更记录](CHANGELOG.md) — 版本演进与验证记录

## 贡献约定

- 修改接口或 DTO 后运行 `go run ./cmd/openapi-gen` 更新 `docs/openapi.yaml`，并同步 `internal/swagger/catalog.go`、`internal/auth/route_permissions.go` 与前端 `web/src/shared/types`。
- 新增或调整前端模块必须修改 `web/src/shared/modules/registry.ts`，遵守 [模块收敛规范](docs/module-convergence.md)。
- 不提交生成物与中间产物（`bin/`、`web/dist/`、`node_modules/`、`__pycache__/`、Playwright 报告等）。
- 提交前至少通过对应端的验证命令；推送 `main` 后确认 CI 全绿与生产健康检查返回 200。

---

<p align="center">
  <sub>Mini ML Platform · Built with Go, Vue 3 &amp; Kubernetes</sub>
</p>