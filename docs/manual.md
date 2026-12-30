# Mini ML Platform 使用手册

> 版本：2.5（2026-12-31，BFF + 微服务角色运行形态）· 适用读者：终端用户（运营/算法工程师）与开发者（二次开发/维护）
> 交叉引用：[微服务拆分与数据归属方案](microservice-split.md) · [共享模块规范](architecture/SHARED_MODULE_GUIDELINES.md) · [OpenAPI 契约](openapi.yaml) · [CHANGELOG](../CHANGELOG.md)

**目录**

- [第一部分 用户手册](#第一部分-用户手册)
  - [1.1 平台能力总览](#11-平台能力总览)
  - [1.2 安装部署](#12-安装部署)
  - [1.3 操作流程](#13-操作流程)
  - [1.4 常见问题排查](#14-常见问题排查)
  - [1.5 功能边界说明](#15-功能边界说明)
- [第二部分 开发者文档](#第二部分-开发者文档)
  - [2.1 架构设计](#21-架构设计)
  - [2.2 代码目录结构](#22-代码目录结构)
  - [2.3 核心模块逻辑](#23-核心模块逻辑)
  - [2.4 开发环境配置](#24-开发环境配置)
  - [2.5 代码规范](#25-代码规范)
  - [2.6 调试方法](#26-调试方法)
  - [2.7 版本迭代规范](#27-版本迭代规范)
  - [2.8 贡献指南](#28-贡献指南)

---

# 第一部分 用户手册

## 1.1 平台能力总览

| 平台层 | 能力 | 对标 |
|---|---|---|
| **通用计算** | 容器化任务提交 → 队列 → K8s Job 执行 → 状态回写；8 态状态机 + 三层幂等 | AWS Batch |
| **ML 训练** | 数据集+版本下拉直选（自动解析对象路径）、单卡/DDP 分布式训练（Gang 调度）、Checkpoint 续训、失败自动退避重试、MLflow 实验追踪、模型注册 | SageMaker Training |
| **MaaS 推理** | OpenAI 兼容网关、多厂商路由、Canary 灰度自动门禁、熔断重试、语义缓存、API Key 配额、评测门禁、发布回滚 | OpenRouter / 百炼 |
| **可观测** | Prometheus 指标 + Grafana 大盘 + OTel 追踪 + SLO 告警 | — |

## 1.2 安装部署

### 方式一：Docker Compose（本地开发全栈，all-in-one 单进程）

```bash
docker compose -f deployments/docker-compose.yml up -d
```

| 服务 | 地址 | 凭据 |
|---|---|---|
| API Server（all-in-one，8080） | http://localhost:8080/web/ | `POST /api/v1/auth/login` |
| MLflow UI | http://localhost:5000 | — |
| MinIO Console | http://localhost:9001 | `minioadmin / minioadmin` |
| Grafana | http://localhost:3000 | 匿名登录 |
| Prometheus | http://localhost:9090 | — |

> 本编排用于本地开发，只有一个 `server` 进程（`role=all`）。生产 10 角色微服务编排见「方式四」。

### 方式二：Helm Chart（生产集群）

```bash
helm upgrade --install mcp helm/ -n compute --create-namespace
```

迁移由 pre-install/pre-upgrade hook Job 自动执行（`server -migrate`，内嵌 SQL 随二进制发布），
PG 定时备份 CronJob（`postgresql.backup.enabled`）默认每天凌晨 2 点保留最近 7 份。

### 方式三：本地开发直跑

```bash
go run -tags embed_web ./services/server   # all-in-one 单进程（role=all，默认 8080；需先执行 npm run build 并建表）
go run -tags embed_web ./services/bff      # 微服务模式统一入口（默认 8088；上游地址由 IDENTITY_URL/TASK_URL/... 配置）
go build ./services/...                    # 构建全部角色（server/bff 默认不内嵌 Web UI；需要 UI 时追加 -tags embed_web）
```

### 方式四：生产微服务部署（Docker Compose，10 角色，现行生产形态）

生产编排 `deployments/docker-compose.prod.yml` 为每个角色使用独立 Dockerfile（`services/<role>/Dockerfile`）与独立镜像 `mini-compute-platform/<role>:latest`，分别启动 10 个角色容器；统一入口为 BFF `http://<host>:8088/web/`（同时代理 `/api/v1/**`、`/v1/**`、`/v2/**`），7 个领域服务 + `gateway` 映射宿主机 8081–8089，`worker` 映射 8090 健康端口。详细端口、地址与 CI 流程见 [README 生产部署与 CI](../README.md#9-生产部署与-ci) 与 [运维命令手册](platform-runbook.md)。

```bash
cd /home/<deploy-user>/goproject
bash scripts/ensure_deploy_env.sh deployments/.env
bash scripts/gen_grpc_mtls_certs.sh deployments/certs
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --wait postgres redis
bash scripts/setup_db_app_role.sh
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml build \
  bff identity task training modelasset inference ide governance gateway worker
PG_PASSWORD=$(grep -E '^POSTGRES_PASSWORD=' deployments/.env | tail -n 1 | cut -d= -f2- | tr -d '\r')
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml run --rm --no-deps \
  -e DB_USER=postgres -e DB_PASSWORD="$PG_PASSWORD" bff -migrate=all
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --remove-orphans --force-recreate \
  bff identity task training modelasset inference ide governance gateway worker
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --force-recreate prometheus alertmanager grafana mlflow minio
```

## 1.3 操作流程

### 3.1 通用任务

通用任务用于运行**任意容器镜像**的批处理、脚本或数据处理作业，不绑定数据集、模型或 MLflow；训练模型请使用「训练作业」。提交时除镜像外可配置启动参数（`command`）、可选覆盖入口命令（`entrypoint`）、工作目录（`workingDir`）、环境变量（`env`）、资源规格（`resources.cpu/memory/nvidia.com/gpu`）、超时与失败重试次数。

```bash
# 登录获取 JWT（使用管理员创建或 bootstrap 的账号，不存在默认口令）
TOKEN=$(curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"<用户名>","password":"<密码>"}' | jq -r .data.token)

# 幂等提交（id 客户端生成，重复提交返回同一任务）
curl -X POST http://localhost:8080/api/v1/tasks \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
    "id": "task-001", "name": "每日数据清洗",
    "image": "python:3.12-slim",
    "command": ["python3", "/app/job.py", "--limit", "100"],
    "workingDir": "/app", "env": {"BATCH_SIZE": "100"},
    "resources": {"cpu": "1", "memory": "512Mi"},
    "submitter": "alice", "concurrencyGroup": "cpu", "timeoutSeconds": 600
  }'

# 查询状态 / 取消 / 流式日志
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/tasks/task-001
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/tasks/task-001/cancel
curl -N -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/tasks/task-001/logs
```

### 3.2 训练作业

主路径：先在「数据集」上传 JSONL/CSV 生成版本，再在「训练作业」表单直接下拉选择**数据集 + 版本**；后端自动解析对象路径并注入容器环境变量（无需填写 bucket/key）。默认镜像 `mini-ml-trainer:cpu` 为 CPU 版，GPU 训练请选择 `mini-ml-trainer:gpu`（界面会提示 CPU 镜像与 GPU 申请不匹配）。基础设施参数（Checkpoint/Spot/手动 YAML）折叠在「高级配置」中。

```bash
# 也可用 API 直接传 datasetId + datasetVersion（不填 datasetVersion 取最新 ready 版本）
curl -X POST http://localhost:8080/api/v1/training-jobs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
    "id": "train-001", "workers": 1, "experimentName": "ml-platform",
    "modelName": "synthetic-digits-clf", "spot": false,
    "image": "mini-ml-trainer:cpu",
    "datasetId": "ds-demo", "datasetVersion": "v1",
    "config": "epochs: 2\nlr: 0.01\nhidden: 64\n"
  }'

curl http://localhost:8080/api/v1/training-jobs/train-001          # 详情（phase/attempt/checkpointS3Uri/modelVersion）
curl -N 'http://localhost:8080/api/v1/training-jobs/train-001/logs?rank=0'
curl -X POST http://localhost:8080/api/v1/training-jobs/train-001/retry
```

`spot: true` 使用 Spot 抢占式 GPU：中断自动续训（训练脚本从 MinIO `latest.pt` 恢复 epoch/优化器，复用同一 MLflow Run）。

### 3.3 推理网关与用量

```bash
# 创建 API Key（仅创建时返回一次明文，存储只留哈希）
curl -X POST http://localhost:8080/api/v1/inference/api-keys \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"key-001","name":"alice-key","project":"team-a","rpmLimit":60}'

# OpenAI 兼容调用（多厂商路由 + SSE 流式 + 语义缓存）
curl -N http://localhost:8080/v1/chat/completions \
  -H 'Authorization: Bearer sk-xxx' -H 'Content-Type: application/json' \
  -d '{"model":"qwen-plus","stream":true,"messages":[{"role":"user","content":"hi"}]}'

# 用量 / 计费聚合 / Canary 统计
curl http://localhost:8080/api/v1/inference/usage
curl http://localhost:8080/api/v1/inference/usage/summary?project=team-a
curl 'http://localhost:8080/api/v1/inference/canary/stats?model=qwen-plus&provider=dashscope'
```

响应头约定：`X-Request-Id` / `X-Provider` / `X-Model-Version` / `X-Canary` / `X-Cache`（HIT|MISS）。

### 3.4 发布与回滚

```bash
curl -X POST http://localhost:8080/api/v1/inference-services/svc-001/release   # 发布（保存上一可用版本快照）
curl -X POST http://localhost:8080/api/v1/inference-services/svc-001/rollback # 一键回滚
```

### 3.5 扩展能力与快捷入口（12 项）

```bash
# F1 推理 Playground——在线试模型（不部署服务）
curl -X POST http://localhost:8080/api/v1/inference/playground \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"model":"qwen-plus","messages":[{"role":"user","content":"hello"}]}'

# F2 Quick Start——首次引导（5 步北极星路径：上传数据→训练→对比实验→部署推理→API 调用）
curl http://localhost:8080/api/v1/quickstart

# F3 实时进度流——结构化 SSE（progress/loss/epoch/eta）
curl -N http://localhost:8080/api/v1/tasks/task-001/progress

# F4 模板画廊——预置场景一键部署
curl http://localhost:8080/api/v1/templates/gallery

# F5 批量推理——异步批量
curl -X POST http://localhost:8080/v1/chat/completions/batch \
  -H 'Authorization: Bearer sk-xxx' -H 'Content-Type: application/json' \
  -d '{"items":[{"model":"qwen-plus","messages":[{"role":"user","content":"hi"}]},{"model":"qwen-turbo","messages":[{"role":"user","content":"hello"}]}]}'
curl http://localhost:8080/v1/batch/batch-001

# F6 训练成本预估
curl 'http://localhost:8080/api/v1/training/cost-estimate?workers=4&gpuPerWorker=1&timeoutSeconds=3600'

# F7 模型版本对比
curl 'http://localhost:8080/api/v1/models/synthetic-digits-clf/versions/compare?v1=1&v2=2'

# F8 预算告警——80% 阈值预警（PrometheusRule + 飞书 webhook）
# helm/values.yaml: budget.enabled=true + budget.dailyPerProject + budget.warningRatio

# F9 自定义仪表盘
curl -X POST http://localhost:8080/api/v1/dashboards \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"my-dashboard","panels":[{"title":"任务成功率","query":"sum(rate(task_succeeded_total[5m]))"}]}'
curl http://localhost:8080/api/v1/dashboards

# F10 API Key 作用域（模型级/项目级白名单）
curl -X POST http://localhost:8080/api/v1/inference/api-keys \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"key-002","name":"scoped-key","project":"team-a","allowedModels":["qwen-plus"],"allowedProjects":["team-a"]}'

# F11 Webhook 模板
curl http://localhost:8080/api/v1/webhook-templates
curl -X POST http://localhost:8080/api/v1/webhook-templates \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"train-done","eventType":"training.completed","urlTemplate":"https://feishu.cn/webhook/{{token}}","payloadTemplate":{"msg":"训练 {{jobId}} 完成"}}'

# F12 收藏
curl -X POST http://localhost:8080/api/v1/favorites \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"fav-001","type":"template","spec":{"id":"mnist-train"}}'
curl http://localhost:8080/api/v1/favorites
curl -X DELETE http://localhost:8080/api/v1/favorites/fav-001
```

### 3.6 机器学习实验与模型管理

完整说明见 [实验管理模块](experiment-management.md)。

```bash
# M1 注册模型版本（训练完成后）
curl -X POST http://localhost:8080/api/v1/model-versions \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"mv-001","modelName":"clf","version":"v1","trainingJobId":"train-001",
       "weightPath":"s3://checkpoints/v1/model.pt","metrics":{"accuracy":0.95},
       "hyperparams":{"lr":0.001},"ablationGroup":"ablation-lr"}'

# M1 消融组对比（自动列出组内版本 + 变量差异矩阵）
curl 'http://localhost:8080/api/v1/model-versions/compare?group=ablation-lr'

# M2 创建实验数据记录（全链路关联）
curl -X POST http://localhost:8080/api/v1/experiment-data \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"ed-001","dataVersion":"data-v1","modelVersionId":"mv-001",
       "sourceDataset":"s3://datasets/mnist","experimenter":"alice",
       "hyperparams":{"lr":0.001},"metrics":{"accuracy":0.95}}'

# M2 按模型版本反向查询关联实验
curl 'http://localhost:8080/api/v1/experiment-data/by-model?modelVersionId=mv-001'

# M3 批量导出（自动附带 metadata.json）
curl -X POST http://localhost:8080/api/v1/exports \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"export-001","type":"batch","targetIds":["mv-001","ed-001"],"format":"zip"}'

# M3 查询导出状态
curl 'http://localhost:8080/api/v1/exports?id=export-001'
```

### 3.7 在线 IDE 工作空间

完整说明见 [IDE 工作空间模块](ide-workspace.md)。

```bash
# 创建工作空间
curl -X POST http://localhost:8080/api/v1/workspaces \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"ws-001","name":"my-lab"}'

# 创建代码仓库
curl -X POST http://localhost:8080/api/v1/workspaces/ws-001/repos \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"repo-001","name":"train-project","language":"python"}'

# 保存代码文件
curl -X PUT http://localhost:8080/api/v1/repos/repo-001/files/train.py \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"content":"import torch\nmodel = torch.nn.Linear(10, 2)\n"}'

# 提交版本
curl -X POST http://localhost:8080/api/v1/repos/repo-001/commits \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"message":"initial commit","files":[{"path":"train.py","action":"added"}]}'

# 一键触发实验运行
curl -X POST http://localhost:8080/api/v1/repos/repo-001/experiment-runs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"run-001","type":"training","modelWeight":"s3://models/v1/model.pt",
       "params":{"lr":0.001},"envConfig":{"gpu":"A100"}}'

# AI 辅助：代码补全
curl -X POST http://localhost:8080/api/v1/ai/assist \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"action":"complete","code":"import torch.nn as nn\nclass M(nn.Module):","language":"python"}'
```

### 3.8 WebUI 交互约定与防误操作

- **内部 ID 自动生成**：创建任务、训练作业、推理服务、项目、导出、模型版本、实验数据等对象时，界面不再要求用户填写内部 ID；系统自动生成幂等标识，关联对象通过下拉/搜索选择已有资源。
- **危险操作需确认**：删除数据集、清空对话、关闭未保存的代码标签、在有未保存修改时切换仓库均会二次确认，确认按钮显示具体动作而非笼统的“确认”；表单提交请求进行中会锁定弹窗，防止误点遮罩或 ESC 关闭。
- **训练作业配置规则**：默认由上方可视化微调参数（微调类型、基座模型、数据集、lr/epochs/batch_size、LoRA 参数等）自动生成训练配置 YAML；只有勾选「高级：手动编辑训练配置 YAML」后才以手写 YAML 为准。克隆历史作业时会解析原 YAML 回填表单，并默认进入手动模式以保留自定义字段，可取消勾选切回可视化参数生成。
- **统一日志查看器**：任务日志、训练日志与 IDE 训练日志弹窗均支持自动跟随最新日志、上滚暂停自动滚动并一键回到底部、复制、下载 txt 与失败重试；单次最多保留最近约 512KB 日志并在截断时提示，避免长时间训练导致页面卡顿。
- **IDE 未保存保护**：关闭未保存文件或切换代码仓库前会提示未保存修改数量，确认后才放弃修改；数据集样本预览在快速切换版本或翻页时只展示最新请求结果。
- **导航分组**：按模块注册表收敛为「开始 / 核心流程 / 开发环境 / 扩展模块 / 系统管理」；核心流程固定为数据集、训练作业、模型版本、推理服务、API Key、网关用量，扩展能力默认折叠在「扩展模块」。开发工具以代码编辑为首项，可直接在编辑器内选择工作空间/仓库。
- **审计日志筛选**：操作人、资源、资源 ID、时间范围均可筛选（服务端过滤），支持一键重置；筛选无结果时引导重置。
- **训练流水线详情**：列表支持打开详情抽屉查看步骤时间线、失败消息、关联训练作业/计算任务与训练日志，并可在抽屉内重试；失败原因与重试权限提示一一对应。
- **结构化配置表单**：环境变量统一使用「名称 + 值」逐行编辑器；额外运行参数、其它配置等自定义 JSON 收进高级折叠区，常规配置使用可视化表单（IDE 仓库设置支持 Python 版本、默认镜像、依赖包与环境变量）。
- **IDE 面板偏好与上下文**：AI 助手面板记住上次展开/折叠状态，窄屏首次进入默认折叠；切换菜单再回到编辑器会保留未保存标签与运行/AI 面板上下文；离开未保存文件改用站内确认弹窗。
- **权限提示前置**：无权限操作在按钮层禁用并说明原因，函数入口同样前置校验，不先让用户走确认流程。
- **危险操作确认可辨识**：吊销 API Key、取消任务/训练作业、删除项目、重试流水线、回滚/删除推理服务等确认框显示对象名称及短 ID，避免误删/误取消。
- **列表搜索与展示上限**：任务、训练作业、推理服务、API Key、审计日志、训练流水线列表支持关键字搜索；默认拉取最近 200 条并在达到上限时提示，分页显示总数；筛选无结果时与真正无数据区分提示。
- **统一中文错误反馈**：后端面向用户的错误提示统一为中文，不暴露内部英文或基础设施术语；空列表接口统一返回 `[]` 而非 `null`。

## 1.4 常见问题排查

| 现象 | 排查入口 | 处理 |
|---|---|---|
| 提交返回 422 | 响应 `message` 为字段校验错误 | 对照 [OpenAPI](openapi.yaml) schema 修正请求体 |
| 返回 429 | `Retry-After` 头 | 并发分组满（任务）或 RPM/TPM/项目预算超限（网关），退避后重试 |
| 任务卡 Pending | `GET /api/v1/tasks/:id` 看 message | Redis 挂时降级直发；K8s 不可用时平台停止派发，恢复后 5s 对账自动收敛 |
| 训练 Pod 起不来 | 训练日志（`?rank=0`） | 常见：训练镜像未在集群就绪（运维参考 `docs/platform-runbook.md`）、训练依赖服务不可达（`podEndpoint` 配置） |
| 推理 503 | `GET /api/v1/llm/providers` 看 Healthy | 上游熔断中（自动重试 + 主备降级），或冷却期内的 Canary 回滚 |
| 指标缺失 | Grafana 数据源 | Prometheus 抓 `GET /metrics`（生产需 Bearer Token `OBSERVABILITY_METRICS_TOKEN`；未配置时 fail-closed 403） |
| 详细诊断 | [故障排查手册](troubleshooting.md) | 日志关键字 → 原因 → 处理黄金三件套 |

**降级行为（重要）**：Redis 挂 → 直发 K8s · K8s 挂 → 停 Pending · MLflow 挂 → 训练降级（RunID 留空）；`AUTH_SECRET` 为空/默认值会直接启动失败（不存在免鉴权模式）。平台不因外部依赖故障崩溃。

## 1.5 功能边界说明

- **平台不做**：训练脚本/算法逻辑正确性（由用户镜像负责）、数据标注、GPU 集群物理运维；在线 IDE 与 AI 助手只提供辅助开发能力，不替代完整本地/云端 IDE
- **Spot 任务**：适合可中断训练；`checkpoint.interval` 建议 ≥1 epoch，否则中断丢失进度
- **语义缓存**：仅非流式请求；命中返回缓存响应（`X-Cache: HIT`），敏感数据场景请关闭（`gateway` 配置）
- **配额**：API Key 级（RPM/TPM/Token 预算）+ 项目级（`projectQuota` 日预算按天重置），超限 429
- **多租户隔离**：API Key/Usage 查询强制 `project` 过滤（空 project 返回空，不泄露全表）
- **审计**：写操作全记录 + GET 读操作审计中间件，`GET /api/v1/audit`（admin）查询

---

# 第二部分 开发者文档

## 2.1 架构设计

```
客户端 ──HTTP──> [API Server] ──submit──> [PG 状态机] + [Redis 队列]
                   │ dispatch loop（限流）──> [Task CRD] ──Controller──> [K8s Job] ──> Pod
                   │ reconcile loop 5s 对账（CRD ↔ PG 双状态机收敛）
                   ├── 训练 dispatch/reconcile（TrainingJob CRD → N×worker Job Gang 调度）
                   └── 网关 /v1/*（API Key 鉴权 → 多厂商路由 → 熔断重试 → 语义缓存 → 计量）
```

**分层依赖（单向，禁止反向/循环）**：

```
cmd → handler → logic → store → model
              ↘ gateway → provider/store（网关独立鉴权，不经 logic）
k8s/scheduler → store + model
util ← 任意层（叶子包，仅标准库）
```

**微服务运行拓扑（现行生产部署）**：

```
浏览器/客户端 ──> BFF :8088（内嵌 Web UI /web/ + 按路由前缀反向代理，不访问 DB）
                    ├── identity    :8081   认证 / 用户 / 角色 / 权限
                    ├── task        :8082   任务 / Cron / 模板 / 集群 / 统计 / 表单选项
                    ├── training    :8091   训练作业 / 流水线
                    ├── modelasset  :8084   数据集 / 实验 / Run / 模型版本 / 导出
                    ├── inference   :8085   推理服务 / 部署 / LLM（evaluations 归 governance）
                    ├── ide         :8086   工作空间 / 仓库 / IDE / AI 辅助与 AI Provider
                    ├── governance  :8087   项目 / 审计 / 看板 / Webhook / 推理评测
                    ├── gateway     :8089   OpenAI 兼容 /v1 与 Triton /v2
                    └── worker      :8090   后台循环与 K8s Controller（仅健康端口）
```

- 单仓库多角色：`services/{bff,identity,task,training,modelasset,inference,ide,governance,gateway,worker}` 独立目录启动，领域服务 + gateway 同时监听 HTTP `:8080` 与 gRPC `:9090`；`services/server -role=all` 保留单进程兼容（本地开发/排障）。
- 路由归属单一事实源：`internal/routing.ClassifyPath` 同时驱动 BFF 转发与各角色路由注册；领域服务只注册归属本域的业务路由。
- 数据仍共用 PostgreSQL `compute` 库，按表归属划分业务域（尚未拆库）；完整设计、数据归属与 gRPC 落地说明见 [微服务拆分与数据归属方案](microservice-split.md) 与 [gRPC 通信规范](grpc-communication-spec.md)。

完整分层体系与公共模块依赖约束见 [共享模块规范](architecture/SHARED_MODULE_GUIDELINES.md)。

## 2.2 代码目录结构

```
services/server/    all-in-one 兼容入口（默认 role=all；-migrate 执行迁移）
services/{bff,identity,task,training,modelasset,inference,ide,governance,gateway,worker}/
                    独立服务目录（main.go + grpcserver/ + Dockerfile 独立镜像）
internal/
  bootstrap/        角色装配（RunRole）、BFF 静态资源/反向代理、worker 健康端口
  routing/          路由归属单一事实源（ClassifyPath / RegisterRoutesForRole）
  types/            HTTP 契约（请求/响应 DTO，无逻辑）
  handler/          HTTP 适配（参数绑定 → logic → errcode；routes.go 集中注册）
  logic/            业务逻辑（编排 store + 校验，返回哨兵错误）
  store/            仓储层（唯一写 SQL；接口在 task.go，实现按资源分文件）
  model/            领域模型（Task/TrainingJob/InferenceService，无 IO）
  gateway/          推理网关（路由/安全/配额/熔断/缓存/canary/评测/playground/triton 等）
  provider/         多厂商 Provider Registry
  k8s/              CRD 类型 + 两个 Controller（Task/TrainingJob/InferenceService）
  scheduler/        事件驱动 + 5s 对账
  auth/ ratelimit/ metrics/ tracing/ migration/ mlflow/ webhook/ eventbus/
  queue/ limiter/ cache/ redisx/ config/ constants/ errcode/ svc/ cron/
  util/             公共工具（分页/JSON/请求 ID；准入：≥3 处调用、仅标准库）
training/           PyTorch 训练项目（train.py / Dockerfile / config 示例）
migrations/         SQL 迁移（54 个，go:embed 内嵌；44 张表）
deployments/        docker-compose.prod.yml（10 角色独立镜像）/ CRD / Grafana / Prometheus / MinIO / MLflow / Airflow DAG
helm/               Chart（server/PG/Redis/HPA/Alertmanager/PDB/备份/迁移 hook）
tests/              集成测试（REST + PG 状态机 + 训练降级）
docs/               使用手册 / 接入 / 故障排查 / 微服务拆分 / gRPC / IDE / 实验管理 / OpenAPI
```

## 2.3 核心模块逻辑

| 模块 | 入口文件 | 核心逻辑 |
|---|---|---|
| 状态机 | [store/task.go](../internal/store/task.go) | 乐观锁 UPDATE（WHERE phase=前态）+ 事件同事务；8 态合法转移表 |
| 幂等 | store/task.go `Create` | PG `ON CONFLICT (id) DO NOTHING`；CRD 存在即跳过；Transition 乐观锁 |
| 调度 | [scheduler](../internal/scheduler) | 事件驱动 + 5s 对账兜底，双状态机漂移留痕 `task_event` |
| 训练 | [traininglogic.go](../internal/logic/traininglogic.go) | MLflow Run 预创建注入 env；配额硬隔离（429）；Spot 续训 |
| 网关路由 | [gateway.go](../internal/gateway/gateway.go) `resolveRoutes` | model → 本地服务 + 厂商路由（顺序即 fallback，canary+weight） |
| 熔断重试 | [provider/circuitbreaker.go](../internal/provider) | closed/open/half-open；仅首字节前重试；主备降级 |
| Canary 门禁 | [canary.go](../internal/gateway/canary.go) | 窗口错误率/延迟超阈值 → 权重归零 + 冷却期 + 审计 |
| 语义缓存 | [cache.go](../internal/gateway/semcache/cache.go) | sha256(model+messages+采样参数) → Redis/内存 LRU |
| 配额 | [security.go](../internal/gateway/security.go) | API Key 级滑窗 + 项目级日预算（按天重置） |
| 错误出口 | [errcode](../internal/errcode) + [handler/errorx.go](../internal/handler/errorx.go) | logic 哨兵错误 → `WriteLogicError` 统一映射（唯一出口） |

## 2.4 开发环境配置

```bash
# 依赖：Go 1.26+、Docker（PG/Redis service 容器）、kubectl + kind（可选）
go run ./services/server                    # 启动（读 configs/config.yml）
TEST_PG_DSN=postgres://... go test ./tests/... -count=1  # 集成测试（需 TEST_PG_DSN；未设置时跳过）
go test -race ./...                    # 全量竞态测试

# 配置优先级：环境变量 > configs/config.yml > 默认值
AUTH_SECRET=xxx DB_HOST=localhost go run ./services/server
```

调试开关：`gateway.providers[].type: mock`（无云厂商密钥联调）、`scheduler.simulate: true`（不真下发 K8s）、`tracing.exporter: stdout`（本地看 span）。

## 2.5 代码规范

1. **分层铁律**：store 唯一写 SQL；handler 不含业务判断；logic 不 import `net/http`；model 不 import `internal/*`
2. **错误出口**：业务错误一律 logic 哨兵错误 + `errcode`，handler 只调 `WriteLogicError`，禁止散落 switch
3. **公共模块准入**：新工具函数先检索 `internal/util`；准入标准 = ≥3 处真实调用 + 仅标准库 + 无业务类型引用
4. **幂等**：所有 POST 创建接口 id 由客户端生成（幂等键），服务端 `ON CONFLICT` 兜底
5. **格式**：`gofmt` 零 diff、`go vet` 无告警方可提交（CI 门禁）
6. **测试**：状态机/并发逻辑必须 `-race` 通过；新接口补集成测试（tests/）

## 2.6 调试方法

| 场景 | 方法 |
|---|---|
| 请求链路 | `tracing.exporter: stdout` 或 OTLP → Tempo/Jaeger；`X-Request-Id` 贯穿 |
| 状态机异常 | `GET /api/v1/tasks/:id` + `task_event` 表（对账留痕） |
| 网关路由 | 响应头 `X-Provider` / `X-Canary` / `X-Cache`；`GET /api/v1/llm/providers` |
| 配额拒绝 | 429 响应 `message`（区分 API Key 级 / 项目级） |
| 训练失败 | `?rank=N` 日志流 + MLflow Run 指标 + MinIO checkpoint |
| 指标 | `GET /metrics`（`http_*` / `llm_*` / `ai_assist_*` / `reconcile_*` 指标族） |

## 2.7 版本迭代规范

- **语义化版本**：功能里程碑 minor（0.2.0 → 0.3.0），修复 patch；Chart 版本与之一致
- **CHANGELOG.md**：每次发版登记（能力/修复/破坏性变更）
- **迁移规则**：schema 变更只进 `migrations/`（go:embed，随二进制发布），禁止手工改库
- **发版链**：`git tag v0.2.0` → release.yml 构建多架构镜像 + Chart 发布 GHCR OCI
- **架构治理**：公共模块抽离走独立 refactor commit（见 [共享模块规范](architecture/SHARED_MODULE_GUIDELINES.md)）

## 2.8 贡献指南

1. **分支**：`feature/xxx` / `fix/xxx`，PR 描述声明"是否引入新的重复模式"（复用审核门禁）
2. **验证**：`gofmt -l .` + `go build ./...` + `go vet ./...` + `go test -race ./...` 全绿
3. **分层合规**：PR 自查依赖方向（第二节图）；`model`/`store` 包不得引入反向依赖
4. **文档同步**：接口变更同步 [OpenAPI](openapi.yaml) 与本手册；架构变更登记 CHANGELOG
5. **提交粒度**：一个 PR 只做一件事；重构与功能分离（refactor commit 单独提交）

---

**手册维护**：本手册随版本迭代更新——接口变更同步 1.3/2.3，架构调整同步 2.1/2.2，规范变更同步 2.5。
