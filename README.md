# Mini Compute Platform → Mini ML Platform

![CI](https://img.shields.io/github/actions/workflow/status/chyl00/goml/ci?branch=main&label=CI&style=for-the-badge)
![Go](https://img.shields.io/badge/Go-1.25-00ADD8?style=for-the-badge)
![K8s](https://img.shields.io/badge/Kubernetes-CRD%20%2B%20Operator-326CE5?style=for-the-badge)
![PyTorch](https://img.shields.io/badge/PyTorch-DDP-EE4C2C?style=for-the-badge)
![MLflow](https://img.shields.io/badge/MLflow-Tracking%20%2B%20Registry-0194E2?style=for-the-badge)
![Grafana](https://img.shields.io/badge/Grafana-11%20%E9%9D%A2%E6%9D%BF-F46800?style=for-the-badge)

> **阶段 A 通用计算平台**：提交容器化任务 → 队列派发 → K8s Job 执行 → 状态回写 → 全程可观测
> **阶段 B ML 工作负载平台**：提交训练任务 → 单卡/DDP 分布式训练 → MLflow 实验追踪 → 模型注册（MinIO 统一存储）

---

## ✨ 核心特性

| 能力 | 说明 |
|---|---|
| 🔄 **8 态状态机** | Pending / Queued / Blocked / Running / Succeeded / Failed / Cancelled / TimedOut，乐观锁防并发 |
| 🔁 **三层幂等** | PG `ON CONFLICT`（提交）· CRD 存在即跳过（下发）· Transition 乐观锁（回写） |
| 🚦 **并发限流** | Redis 信号量按分组限流（对标 K8s PodDisruptionBudget 思路） |
| 🔐 **JWT + RBAC** | HS256 签发，路由 → 角色映射表；secret 为空 = dev 免鉴权 |
| ⚖️ **优雅降级** | Redis 挂 → 直发 K8s · K8s 挂 → 停 Pending · secret 空 → dev 模式 |
| 📊 **全链路可观测** | Prometheus 9 指标 + Grafana 10 面板（provisioning 自动导入） |
| 🧩 **K8s Operator** | 自定义 Task CRD + Controller，调和 CRD → Job/Pod → 回写 status |
| 🧠 **ML 训练平台（B）** | TrainingJob CRD + Training Controller：单卡 / DDP 多 worker Gang 调度、训练配置化（ConfigMap 挂载）、Checkpoint 续训、失败自动重试退避 |
| 📈 **实验追踪（B）** | MLflow Tracking Server（PostgreSQL backend + MinIO artifact store），训练过程自动记录参数/指标/产物，支持实验对比与指标历史曲线 |
| 🗂️ **模型资产管理（B）** | MLflow Model Registry 注册/版本查询/Staging→Production 生命周期；MinIO 统一存储数据集、Checkpoint、模型与 MLflow artifacts |
| 🛠️ **工程化** | gofmt 门禁 + 集成测试（PG/Redis service 容器）+ Docker 多阶段构建 + Helm Chart |

---

## 🏗 架构总览

![架构图](docs/architecture.svg)

```
客户端 ──HTTP──> [API Server]
                   │ submit: 落 PG + 入 Redis 队列
                   ▼
              [Dispatch Worker] ──限流──> [Task CRD] ──Controller──> [K8s Job] ──执行──> Pod
                   ▲                        │                        │
                   │                        ▼                        ▼
                   │                 [PG 状态机回写] <── 5s 对账轮询
                   │
[Reconcile Loop] 5s 轮询 Job 状态 → 回写 PG phase（双状态机对账）
[Metrics Loop] 10s 采样任务分布 / 队列深度 / 并发占用
```

**双状态机对账**：Task CRD（集群侧）与 PG task 表（平台侧）由 5s 对账循环收敛，任何一侧漂移都会在 `task_event` 留痕。

### 阶段 B：ML 训练闭环

```
POST /api/v1/training-jobs（PG Pending + MLflow Experiment/Run 预创建 + RunID 注入）
        │ 训练 Dispatch Loop（2s）
        ▼
TrainingJob CRD ──Training Controller──> ConfigMap(training.yaml) + N×headless Service + N×worker Job
        │                                           │  env: WORLD_SIZE/RANK/MASTER_ADDR/MLFLOW_RUN_ID...
        │                                           ▼
        │                                   train.py（PyTorch 单卡/DDP + Checkpoint + MLflow + MinIO）
        │                                           │
        ▼ 5s 对账                                    ├──> MLflow：params / metrics / model / 注册版本
PG training_job 状态机 <──────────────────────────  └──> MinIO：datasets / checkpoints / models / mlflow
  （成功回填 checkpointS3Uri / modelVersion；失败 attempt++ 按 2^attempt 退避自动重试）
```

**DDP Gang 调度**：`workers > 1` 时 Controller 同时创建 N 个 worker Job，rank0 的 headless Service 作为
`MASTER_ADDR` 组成 gloo/nccl process group；任一 worker 失败即整任务失败并清理其余 worker（all-or-nothing），
重试/续训时训练脚本从 MinIO `latest.pt` 恢复 epoch/模型/优化器，并复用同一 MLflow Run。

**训练流水线（B4 工作流编排）**：`POST /api/v1/pipelines` 提交后由编排循环按顺序驱动
`data_prepare（Task 容器生成并上传数据集）→ train（TrainingJob 训练并记录 MLflow 产物）→ evaluate（读取 Run 的 val_accuracy 评估门槛）→ register（评估通过后注册模型版本）`，
每步写入 `pipeline_step` 时间线；组件级失败由 Task/TrainingJob 自身退避重试，流水线级失败可通过 retry API 整体重跑。
同时提供 Airflow 示例 DAG（`deployments/airflow/dags/ml_training_pipeline.py`，含 `KubernetesPodOperator`），用于对照学习 Airflow 编排方式。

---

## 🧰 技术栈

| 层 | 选型 |
|---|---|
| HTTP 框架 | go-zero（types / svc / handler / logic / store 五层） |
| 状态存储 | PostgreSQL（状态机 + 事件审计） |
| 队列 / 限流 / 幂等 | Redis（BRPOP / 信号量 / 终态缓存） |
| 执行引擎 | Kubernetes（Task CRD + TrainingJob CRD + Operator Controller → Job/Pod） |
| ML 训练 | PyTorch 2.5（CPU/GPU + DDP gloo/nccl）、YAML 配置化、Checkpoint 续训（MinIO） |
| 实验追踪 / 模型 | MLflow 2.17 Tracking Server（PostgreSQL backend）+ Model Registry + MinIO（S3 API） |
| 对象存储 | MinIO（datasets / checkpoints / models / mlflow 四个 bucket） |
| 可观测 | Prometheus（10 指标）+ Grafana（11 面板） |
| 部署 | Docker Compose（本地）· Helm Chart（集群） |
| CI | GitHub Actions（gofmt → 迁移 → vet → 测试 → 构建 → 镜像） |

---

## 🚀 快速开始

### Docker Compose（推荐，一条命令全栈）

```bash
docker compose -f deployments/docker-compose.yml up -d
```

| 服务 | 地址 | 说明 |
|---|---|---|
| API Server | http://localhost:8080 | `POST /api/v1/auth/login` 获取 JWT |
| MLflow UI | http://localhost:5000 | 实验/Run 对比、模型注册与版本管理 |
| MinIO Console | http://localhost:9001 | `minioadmin / minioadmin`，对象存储浏览 |
| Grafana | http://localhost:3000 | 匿名登录，大盘自动导入（11 面板） |
| Prometheus | http://localhost:9090 | 指标与告警规则 |

### 阶段 B 训练闭环（本地 kind，已验证）

```bash
# 1) 启动基础设施：MinIO（固定 IP .100）+ MLflow（固定 IP .101）+ PG backend
#    注意：Compose 内 server 容器无 kubeconfig，训练下发需在宿主机带 kubeconfig 启动
docker compose -f deployments/docker-compose.yml up -d postgres redis minio minio-init mlflow-db-init mlflow prometheus grafana

# 2) 构建训练镜像并加载进 kind（torch CPU + mlflow + boto3）
docker build -t mini-ml-trainer:latest -f training/Dockerfile training/
kind load docker-image mini-ml-trainer:latest --name mini-compute
kubectl apply -f deployments/trainingjob-crd.yaml

# 3) 让 kind 节点接入 compose 网络（训练 Pod 通过节点路由访问 MinIO/MLflow 静态 IP）
docker network connect deployments_default mini-compute-control-plane

# 4) 准备数据集上传 MinIO（datasets/synthetic-digits.npz）
docker run --rm --network deployments_default --entrypoint python mini-ml-trainer:latest \
  /app/prepare_dataset.py --endpoint http://minio:9000 --access-key minioadmin --secret-key minioadmin

# 5) 带 kubeconfig 启动平台服务（MLflow 默认 localhost:5000，Pod 访问 172.19.0.101:5000）
KUBECONFIG=~/.kube/config SIMULATE=false go run ./cmd/server
```

<details>
<summary>提交单卡 / DDP 训练、续训与重试示例</summary>

```bash
# 单卡训练：自动记录 MLflow 参数/指标/模型并注册为 synthetic-digits-clf 新版本
curl -X POST http://localhost:8080/api/v1/training-jobs -H 'Content-Type: application/json' -d '{
  "id": "train-single-001", "workers": 1, "experimentName": "ml-platform",
  "modelName": "synthetic-digits-clf", "submitter": "alice",
  "config": "epochs: 2\nbatch_size: 64\nlr: 0.01\nhidden: 64\ndataset:\n  name: synthetic-digits\n  source: minio\n  bucket: datasets\n  key: synthetic-digits.npz\ncheckpoint:\n  interval: 1\nmodel:\n  name: synthetic-digits-clf\n  register: true\n"
}'

# DDP 2 worker（Gang）：同一镜像，Controller 创建 2 个 worker Job + headless Service
curl -X POST http://localhost:8080/api/v1/training-jobs -H 'Content-Type: application/json' -d '{
  "id": "train-ddp-001", "workers": 2, "experimentName": "ml-platform",
  "modelName": "synthetic-digits-clf", "config": "epochs: 2\nlr: 0.01\nhidden: 64\n"
}'

# Checkpoint 续训：把上一任务回填的 checkpointS3Uri 传入，epochs 调大继续训练
curl -X POST http://localhost:8080/api/v1/training-jobs -H 'Content-Type: application/json' -d '{
  "id": "train-resume-001", "resume": true,
  "checkpointS3Uri": "s3://checkpoints/ml-platform/<run_id>/latest.pt",
  "experimentName": "ml-platform", "config": "epochs: 4\nlr: 0.01\nhidden: 64\n"
}'

# 查看训练日志 / 取消 / 手动重试
curl -N 'http://localhost:8080/api/v1/training-jobs/train-single-001/logs?rank=0'
curl -X POST http://localhost:8080/api/v1/training-jobs/train-single-001/cancel
curl -X POST http://localhost:8080/api/v1/training-jobs/train-fail-001/retry

# 训练流水线（数据准备 → 训练 → 评估门槛 → 注册），详情包含步骤时间线 steps
curl -X POST http://localhost:8080/api/v1/pipelines -H 'Content-Type: application/json' -d '{
  "id": "pipe-001", "modelName": "synthetic-digits-clf", "minAccuracy": 0.8,
  "experimentName": "ml-platform", "config": "epochs: 2\nlr: 0.01\nhidden: 64\n"
}'
curl http://localhost:8080/api/v1/pipelines/pipe-001
```

</details>

### 本地开发

```bash
go run ./cmd/server          # 需先执行 migrations/*.sql
go test ./tests/ -v -count=1 # 集成测试（需本地 PG/Redis）
```

### 集群部署（Helm）

```bash
helm upgrade --install mcp helm/ -n compute --create-namespace
```

---

## 📡 API 一览

鉴权：`POST /api/v1/auth/login`（用户名/密码 → JWT），业务路由需 `Authorization: Bearer <token>`。

| 方法 | 路径 | 角色 | 说明 |
|---|---|---|---|
| POST | `/api/v1/tasks` | submit | 幂等提交任务（id 客户端生成，重复提交返回同一任务） |
| GET | `/api/v1/tasks` | viewer | 分页列表（phase / limit / offset / labels 过滤） |
| GET | `/api/v1/tasks/:id` | viewer | 任务详情（当前 phase + spec 快照） |
| POST | `/api/v1/tasks/:id/cancel` | submit | 幂等取消（终态任务重复取消无副作用） |
| GET | `/api/v1/tasks/:id/logs` | viewer | SSE 流式查看 Pod 日志 |
| GET | `/api/v1/tasks/:id/dag` | viewer | 任务依赖 DAG 图 |
| GET | `/api/v1/stats` | viewer | 各 phase 计数 + 并发分组占用 |
| POST/GET/DELETE | `/api/v1/cron` | submit/viewer/admin | Cron 定时任务（到点自动创建任务） |
| POST/GET/DELETE | `/api/v1/templates` | submit/viewer/admin | 任务模板（可复用 spec 预设） |
| GET | `/api/v1/audit` | admin | 审计日志（对标 CloudTrail） |
| POST/GET/DELETE | `/api/v1/clusters` | admin/viewer | 多集群注册（K8s Federation 入口） |
| **阶段 B** | | | |
| POST | `/api/v1/training-jobs` | submit | 幂等提交单卡/DDP 训练任务（MLflow 实验/Run 自动预创建） |
| GET | `/api/v1/training-jobs` | viewer | 训练任务列表（phase / limit / offset） |
| GET | `/api/v1/training-jobs/:id` | viewer | 训练任务详情（phase/attempt/checkpointS3Uri/modelVersion） |
| POST | `/api/v1/training-jobs/:id/cancel` | submit | 取消训练（清理 worker Job/Service/ConfigMap/CRD） |
| POST | `/api/v1/training-jobs/:id/retry` | submit | 手动重试失败任务（复用 MLflow Run 与 Checkpoint） |
| GET | `/api/v1/training-jobs/:id/logs?rank=0` | viewer | SSE 流式查看指定 worker 训练日志 |
| GET | `/api/v1/experiments` | viewer | 列出 MLflow 实验 |
| GET | `/api/v1/experiments/:id/runs` | viewer | 实验下 Run 列表（参数+指标） |
| GET | `/api/v1/experiments/:id/compare?runIds=a,b` | viewer | 实验对比（不传 runIds 默认最近 20 个 Run） |
| GET | `/api/v1/runs/:runId` | viewer | Run 详情 + 指标历史曲线 |
| POST | `/api/v1/models/register` | submit | 从 Run 产物注册模型版本（Model Registry） |
| GET | `/api/v1/models` | viewer | 注册模型列表（含最新版本） |
| GET | `/api/v1/models/:name/versions` | viewer | 模型版本查询（可按 stage 过滤） |
| POST | `/api/v1/models/:name/versions/:version/stage` | admin | 模型版本生命周期流转（Staging/Production/Archived） |
| POST | `/api/v1/pipelines` | submit | 幂等提交训练流水线（数据准备→训练→评估→注册） |
| GET | `/api/v1/pipelines` | viewer | 流水线列表（limit / offset） |
| GET | `/api/v1/pipelines/:id` | viewer | 流水线详情 + 步骤时间线（steps） |
| POST | `/api/v1/pipelines/:id/retry` | submit | 重试失败流水线（整体重跑并递增 attempt） |
| GET | `/metrics` | — | Prometheus 指标（免鉴权） |

<details>
<summary>提交任务示例</summary>

```bash
curl -X POST http://localhost:8080/api/v1/tasks \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "id": "task-001",
    "image": "busybox",
    "command": ["echo", "hello"],
    "submitter": "alice",
    "concurrencyGroup": "cpu",
    "timeoutSeconds": 60
  }'
```

</details>

---

## 📁 项目结构

```
cmd/server/         入口：装配 + 后台循环（metrics/dispatch/reconcile + 阶段 B 训练 dispatch/reconcile）
internal/
  handler/          go-zero handler 层（薄壳：参数绑定 + 路由注册）
  logic/            业务逻辑层（任务/训练/MLflow 代理/模型注册/训练流水线）
  store/            PG 数据访问（task / training_job / training_pipeline / user 仓储）
  k8s/              client-go：Task/TrainingJob CRD 下发 + 两个 Controller + Job 查询
  mlflow/           MLflow REST API 2.0 客户端（实验/Run/指标历史/模型注册与版本）
  queue/            Redis 队列（BRPOP）
  limiter/          并发分组限流（Redis 信号量）
  ratelimit/        API 限流中间件（令牌桶）
  auth/             JWT 签发/解析 + RBAC 中间件
  metrics/          Prometheus 指标 + HTTP 中间件
  eventbus/        事件发布（状态变更广播）
  errcode/          统一错误码（枚举 + HTTP 映射）
  constants/        集中常量（API 前缀 / Redis key / devToken）
training/           PyTorch 训练项目：train.py / ml_model.py / prepare_dataset.py / config.example.yaml / Dockerfile
migrations/         15 个 SQL 迁移（task / task_event / cron / template / sensor / audit / cluster / users / training_job / training_pipeline…）
deployments/        Dockerfile / docker-compose（MinIO + MLflow）/ Task & TrainingJob CRD / mlflow Dockerfile / airflow 示例 DAG / Grafana provisioning
helm/               Helm Chart（PG / Redis / server / HPA / ServiceMonitor）
tests/              集成测试（REST API + PG 状态机 + 训练任务/MLflow 降级）
docs/               接入文档 / 故障排查手册 / 基准报告 / 架构图
```

---

## 📖 文档

- [接入文档](docs/integration.md) —— 完整请求/响应示例、部署配置
- [故障排查手册](docs/troubleshooting.md) —— 日志关键字 → 原因 → 处理（黄金三件套）
- [基准报告](docs/benchmark-report.html) —— 性能压测数据

---

## ⚙️ 配置

`configs/config.yml`（dev 默认值），优先级：**环境变量 > config.yml > 默认值**。

```yaml
database:    # host/port/user/password/dbname
redis:       # 队列/限流/幂等（不可用时降级）
auth:        # secret 为空 = dev 免鉴权；生产用 AUTH_SECRET 注入
rateLimit:   # rules: "POST /api/v1/tasks:50,GET /api/v1/stats:100"
scheduler:   # tickInterval / terminalTTLHours / elasticScaling
mlflow:      # trackingUri（平台访问）/ podTrackingUri（训练 Pod 访问，默认 compose 静态 IP）
minio:       # endpoint / podEndpoint / accessKey / secretKey（datasets/checkpoints/models/mlflow）
training:    # 默认训练镜像 / namespace / timeoutSeconds / defaultBackoffLimit
```
