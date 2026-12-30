# Mini ML Platform

基于 Go + Vue 3 的多租户机器学习与通用容器批处理平台：覆盖「数据集 → 训练作业 → 模型版本 → 推理服务 → API 调用」核心闭环，同时以扩展模块提供在线 IDE、AI 辅助、通用任务、流水线、导出工具、监控与治理能力。

> 架构与接口契约：[微服务拆分与数据归属方案](docs/microservice-split.md) · [接入文档](docs/integration.md) · [OpenAPI](docs/openapi.yaml) · [用户手册](docs/manual.md) · [运维命令手册](docs/platform-runbook.md) · [故障排查](docs/troubleshooting.md) · [变更记录](CHANGELOG.md)

---

## 1. 产品边界与主路径

平台功能分为两层，避免扩展模块稀释主流程体验：

- **核心主路径（5 分钟可跑通的闭环）**：数据集 → 训练作业 → 模型版本 → 推理服务（或网关）→ API 调用。对应导航分组「开始 / 核心流程」。
- **扩展模块（按需使用）**：通用任务、在线 IDE / AI 辅助、流水线、实验数据、导出工具、多租户项目、Webhook 模板、批量推理、Playground、成本预估等。对应导航分组「开发环境 / 扩展模块 / 系统管理」。

**通用任务 vs 训练作业**：

| 维度 | 通用任务（`/api/v1/tasks`） | 训练作业（`/api/v1/training-jobs`） |
|---|---|---|
| 定位 | 运行任意容器镜像的批处理、脚本、数据处理任务 | 绑定数据集、训练参数、指标与模型产物的训练流程 |
| 是否绑定数据集/模型 | 否 | 是（数据集 + 版本、MLflow 实验、模型版本） |
| 运行参数 | 镜像、入口命令/参数、工作目录、环境变量、CPU/内存/GPU、超时、重试、优先级等 | 数据集版本、训练镜像、超参数、资源规格 |
| 前端入口 | 「通用任务」页（extensions 分组） | 「训练作业」页（核心流程） |

---

## 2. 架构

```text
Browser / CLI / SDK
        │  HTTP + SSE（/web/、/api/v1/**、/v1/**、/v2/**）
        ▼
   BFF :8088（统一入口 + Web UI + 反向代理）
        │
        ├─ identity :8081   ├─ task :8082      ├─ training :8091
        ├─ modelasset :8084 ├─ inference :8085 ├─ ide :8086
        ├─ governance :8087 ├─ gateway :8089   └─ worker :8090
        │
        ├─ PostgreSQL（状态机与业务真相源）
        ├─ Redis（队列 / 限流 / 并发名额 / 幂等缓存 / 事件）
        ├─ MinIO（数据集、Checkpoint、模型权重、MLflow artifacts）
        ├─ MLflow（实验指标与模型注册）
        └─ K8s：Task CRD → Operator Controller → Job → Pod
```

关键约定：

- **PG 是状态真相源**：任务状态迁移使用乐观锁；K8s 仅作为执行层，Controller 每 5s 对账回写 PG。
- **异步派发**：提交请求只落库 + 入 Redis 队列，K8s 故障不阻塞提交；无 K8s client 时任务保持 `Pending`。
- **单一事实源**：实验指标与注册阶段归 MLflow，物理权重/数据对象归 MinIO，权限/版本索引/血缘/训练快照归平台 PostgreSQL。详见 [资产事实源约定](docs/asset-sources.md)。
- **所有路径强制鉴权**：`AUTH_SECRET` 缺失或为公开默认值时拒绝启动；路由权限按权限码 fail-closed 校验，共 46 个权限码。
- **可观测性**：Prometheus 指标 + 19 面板 Grafana 大盘 + Alertmanager；生产 `/metrics` 需 Bearer token。

当前仓库规模基线：54 个 SQL 迁移 / 44 张业务表；23 个前端模块（13 核心 + 10 扩展）；OpenAPI 122 条路径 / 168 个操作。

---

## 3. 技术栈

| 层 | 技术 |
|---|---|
| 后端 | Go 1.26、go-zero REST、gRPC（proto + mTLS）、pgx/PostgreSQL、go-redis、client-go |
| 前端 | Vue 3.5、Vite 6、TypeScript 5.9、Ant Design Vue 4、Pinia、Vue Router、CodeMirror 6 |
| 数据与 ML | PostgreSQL 17、Redis、MinIO、MLflow（实验追踪 / Model Registry） |
| 执行与部署 | Kubernetes（Task CRD + Controller）、Docker Compose（2 套编排）、Helm（根目录 `helm/`） |
| 观测 | Prometheus、Grafana、Alertmanager、OpenTelemetry 风格请求追踪 |
| 工程门禁 | gofmt、go vet、`go test -race`、架构分层/重复代码扫描、OpenAPI 漂移、buf/proto 兼容性、vue-tsc、Vitest、Vite build |

---

## 4. 仓库结构

```text
.
├── services/              # 10 个独立运行角色（server / bff / 7 领域服务 / worker）与各自 Dockerfile
├── internal/              # 领域逻辑、handler、store、gateway、k8s、metrics、migration 等
├── migrations/            # 内嵌 SQL 迁移（001–054）
├── proto/ + gen/          # gRPC 契约与生成桩
├── web/                   # Vue 3 前端（src/shared/modules/registry.ts 为模块单一事实源）
├── helm/                  # 唯一 Helm Chart（含 CRD、迁移 Job、监控配置）
├── deployments/            # 本地/生产 compose、Prometheus/Grafana 配置、CRD、loadtest
├── training/ inference/   # 训练与推理脚本、镜像、单测
├── scripts/               # 部署辅助与架构门禁
└── docs/                  # 用户手册、接入、运维、故障排查、架构与 OpenAPI
```

前端模块注册表 `web/src/shared/modules/registry.ts` 是导航、权限码与路由的唯一事实源：每个模块声明 `tier: 'core' | 'extension'`、分组、路径与权限码；扩展模块默认折叠在侧栏「扩展模块」分组中。分层约束见 [docs/architecture/SHARED_MODULE_GUIDELINES.md](docs/architecture/SHARED_MODULE_GUIDELINES.md)。

---

## 5. 本地开发与验证

```bash
# 工具链（示例路径按本机调整）
export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"
export PATH="$HOME/.nvm/versions/node/v24.18.1/bin:$PATH"

# 后端
gofmt -l . && go vet -tags embed_web ./...
python3 scripts/architecture/check_architecture.py
python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2 --output /tmp/duplicate-scan.md
go run ./cmd/openapi-gen -check
go test -race -tags embed_web ./services/... ./cmd/... ./internal/... ./migrations/... -count=1

# 前端
cd web
npx vue-tsc -b
npx vitest run
npx vite build
# Playwright UI 冒烟/无障碍（e2e-ui）：npm run test:e2e

# 本地 Compose（all-in-one :8080 + PG/Redis/MinIO/MLflow/监控）
docker compose -f deployments/docker-compose.yml up -d
docker compose -f deployments/docker-compose.yml run --rm server -migrate=all
```

更多本地命令（集成测试、Helm 渲染、镜像构建）见 [docs/platform-runbook.md](docs/platform-runbook.md)。

---

## 6. 核心主路径（5 分钟）

1. **上传数据集**：「数据集」创建数据集并上传版本（JSONL/CSV 等，平台解析 Schema/坏行、计算 SHA-256）。
2. **提交训练**：「训练作业」选择数据集与版本、镜像与资源，提交后自动注入数据集对象路径与环境变量，可在「训练作业」查看状态与日志。
3. **对比实验**：「训练作业 / 实验数据 / 模型版本」查看 MLflow 指标、消融组对比与版本血缘。
4. **归档模型**：在模型版本中归档权重（本地不可变快照 + SHA-256），或关联 MLflow Run 产物。
5. **部署推理与调用**：「推理服务」选择模型版本与镜像部署，使用 API Key 调用 OpenAI 兼容网关或推理服务端点。

本地 compose 默认开启模拟调度器，可在无 K8s 环境下演示任务状态流转；生产环境需将集群 kubeconfig 正确挂载给 worker 才能执行真实 K8s 作业。

---

## 7. API 与契约

- 完整 REST 契约：[docs/openapi.yaml](docs/openapi.yaml)（由 `cmd/openapi-gen` 从 `internal/swagger/catalog.go` 与 `internal/types` 生成，CI 校验漂移）。
- 接入指南（鉴权、通用任务/训练/推理、CRD、Redis、监控、FAQ）：[docs/integration.md](docs/integration.md)。
- 统一响应：`{"code": 0, "message": "", "data": {...}}`；失败时 `code` 为 HTTP 状态码。
- 认证：`Authorization: Bearer <jwt>`（HS256）；生产入口为 BFF `:8088`，领域服务直连端口仅供内网/健康检查。

常用入口：

| 路径 | 说明 |
|---|---|
| `GET /healthz`、`GET /readyz` | 存活与就绪检查（`/readyz` 含下游 gRPC 探活） |
| `/web/` | Web UI（Go embed，SPA history 回退） |
| `/api/v1/auth/login` | 登录获取 JWT |
| `/api/v1/datasets`、`/api/v1/training-jobs` | 数据集与训练作业（核心闭环） |
| `/api/v1/model-versions`、`/api/v1/inference-services` | 模型版本与推理服务（核心闭环） |
| `/api/v1/tasks` | 通用任务（任意容器镜像批处理/脚本） |
| `/v1/**`、`/v2/**` | OpenAI 兼容 / Triton 兼容推理网关 |

---

## 8. 关键配置

优先级：**环境变量 > configs/config.yml > 默认值**。完整配置表见 [docs/integration.md](docs/integration.md)。

| 配置 | 环境变量 | 说明 |
|---|---|---|
| `database.*` | `DB_HOST` / `DB_PORT` / `DB_USER` / `DB_PASSWORD` / `DB_NAME` / `DB_SSLMODE` / `DB_SCHEMA` | PostgreSQL 连接；`DB_NAME` 必填 |
| `redis.*` | `REDIS_ADDR` / `REDIS_PASSWORD` / `REDIS_DB` | 队列、限流、并发名额、幂等缓存 |
| `auth.secret` | `AUTH_SECRET` | JWT HS256 密钥，**必填且不能为公开默认值** |
| `internalRpcToken` | `INTERNAL_RPC_TOKEN` | 服务间 gRPC 内部令牌，生产必填 |
| `grpcTls.*` | `GRPC_TLS_*` | 服务间 mTLS，生产强制开启 |
| `quota.submitQuota` | — | 租户并发配额 |
| `rateLimit.rules` | — | API 限流规则（Redis 不可用时 fail-open） |
| `CONFIG_PATH` | `CONFIG_PATH` | 覆盖默认配置文件路径 |

---

## 9. 生产部署与 CI

- **生产编排**：`deployments/docker-compose.prod.yml`，BFF `:8088` 统一入口 + 9 个角色服务（identity/task/training/modelasset/inference/ide/governance/gateway/worker），各角色独立镜像 `mini-compute-platform/<role>:<tag>`，宿主机映射 `8081–8090`。
- **数据库账号**：应用使用 `ml_app`（仅 DML，由 `scripts/setup_db_app_role.sh` 初始化）；迁移使用 `bff -migrate=all`（54 个内嵌迁移，幂等）。
- **CI/CD**：`.github/workflows/ci.yml` 包含 `backend-lint`、`backend-test`、`frontend-lint`、`docker-build`、`deploy` 五个任务；推送到 `main` 后由 self-hosted runner 执行迁移、重建并启动全部角色容器。
- **发布核验**：`http://<host>:8088/healthz`、`/readyz`、`/web/` 返回 200；生产部署与排障命令见 [docs/platform-runbook.md](docs/platform-runbook.md) 与 [docs/troubleshooting.md](docs/troubleshooting.md)。
- **Helm**：根目录 `helm/` 为唯一 Chart（含 CRD、迁移 Job、PrometheusRule、ServiceMonitor、PDB）；`make helm-template` 渲染校验。旧 `deployments/helm/` 副本已删除。

---

## 10. 文档索引

| 文档 | 内容 |
|---|---|
| [docs/manual.md](docs/manual.md) | 面向使用者的功能手册（核心流程、扩展能力、API 示例） |
| [docs/integration.md](docs/integration.md) | 接入方 API / 鉴权 / CRD / Redis / 监控 / 降级与 FAQ |
| [docs/asset-sources.md](docs/asset-sources.md) | 模型、权重、数据集单一事实源与删除清理约定 |
| [docs/experiment-management.md](docs/experiment-management.md) | 模型版本、实验数据血缘与导出工具集说明 |
| [docs/ide-workspace.md](docs/ide-workspace.md) | 在线 IDE、代码工作空间、AI 助手与实验运行说明 |
| [docs/microservice-split.md](docs/microservice-split.md) | 微服务拆分、数据归属、gRPC 与部署架构 |
| [docs/grpc-communication-spec.md](docs/grpc-communication-spec.md) | gRPC 服务契约与调用约定 |
| [docs/module-convergence.md](docs/module-convergence.md) | 前端模块收敛规范（core/extension 分层） |
| [docs/platform-runbook.md](docs/platform-runbook.md) | 本地开发、测试、构建、部署与运维命令集 |
| [docs/troubleshooting.md](docs/troubleshooting.md) | 故障定位路径与处理预案 |
| [docs/architecture/SHARED_MODULE_GUIDELINES.md](docs/architecture/SHARED_MODULE_GUIDELINES.md) | 前端公共层分层与复用治理 |
| [docs/openapi.yaml](docs/openapi.yaml) | 自动生成的 REST API 契约（122 paths / 168 ops） |
| [docs/architecture.svg](docs/architecture.svg) | 架构总览图 |

---

## 11. 贡献约定

- 修改接口或 DTO 后运行 `go run ./cmd/openapi-gen` 更新 `docs/openapi.yaml`，并同步 `internal/swagger/catalog.go`、`internal/auth/route_permissions.go` 与前端 `web/src/shared/types`。
- 新增/调整前端模块必须修改 `web/src/shared/modules/registry.ts`，遵守 `docs/module-convergence.md` 的 core/extension 分层。
- 不提交生成物与中间产物（`bin/`、`web/dist/`、`node_modules/`、`__pycache__/`、Playwright 报告等）。
- 提交前至少通过第 5 节对应侧的检查，推送 `main` 后确认 CI 全绿与生产健康检查 200。
