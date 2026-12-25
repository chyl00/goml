# Mini Compute Platform — 完整技术文档

> 版本：v1.0 | 日期：2026-12-23 | 适用对象：开发 / 测试 / 运维

---

## 一、项目概述

Mini Compute Platform 是一个基于 go-zero 框架实现的"迷你 ML 计算平台"，分三个阶段演进：

| 阶段 | 定位 | 核心能力 |
|------|------|----------|
| 阶段 A | 通用计算平台 | REST API + PG 状态机 + K8s Job 执行 |
| 阶段 B | ML 工作负载平台 | TrainingJob CRD + DDP 训练 + MLflow 追踪 + 模型注册 |
| 阶段 C | 推理平台 | InferenceService CRD + OpenAI 兼容网关 + 多厂商路由 |

**技术栈**：Go 1.22+ / go-zero / PostgreSQL (pgx) / Redis / client-go / MLflow / MinIO / Prometheus / Grafana / vLLM

---

## 二、整体架构设计

### 2.1 系统分层架构

```
┌─────────────────────────────────────────────────────────────────┐
│                        客户端 / CLI / SDK                        │
└────────────────────────────┬────────────────────────────────────┘
                             │ HTTP REST / SSE
┌────────────────────────────▼────────────────────────────────────┐
│                     Handler 层（go-zero 路由壳）                  │
│  职责：路由注册、请求解析、鉴权入口、响应序列化                      │
│  文件：internal/handler/*.go                                    │
└────────────────────────────┬────────────────────────────────────┘
                             │
┌────────────────────────────▼────────────────────────────────────┐
│                       Logic 层（业务核心）                        │
│  职责：业务编排、参数校验、调用 Store/K8s/MLflow/网关              │
│  文件：internal/logic/*.go                                      │
└──────┬──────────────┬──────────────┬──────────────┬─────────────┘
       │              │              │              │
┌──────▼──────┐ ┌─────▼──────┐ ┌─────▼──────┐ ┌────▼─────────┐
│  Store 层    │ │  K8s 层    │ │  Gateway   │ │  MLflow 层   │
│  PG 仓储     │ │  client-go│ │  推理网关   │ │  实验追踪    │
│  状态机/幂等 │ │  CRD/Job  │ │  多厂商路由 │ │  模型注册    │
└──────┬──────┘ └─────┬──────┘ └─────┬──────┘ └──────────────┘
       │              │              │
┌──────▼──────┐ ┌─────▼──────┐ ┌─────▼──────┐
│ PostgreSQL  │ │  K8s API  │ │  Redis     │
│ 状态机/事件 │ │  Job/Pod  │ │  队列/限流  │
└─────────────┘ └────────────┘ └────────────┘
```

### 2.2 核心组件关系

```
                    ┌──────────────┐
                    │  Scheduler   │
                    │  (ticker)    │
                    └──────┬───────┘
                           │ 驱动
              ┌────────────▼────────────┐
              │    Dispatch Worker      │
              │  (队列消费→K8s 下发)    │
              └────────────┬────────────┘
                           │
        ┌──────────────────▼──────────────────┐
        │           K8s Controller             │
        │  Task CRD → Job / TrainingJob       │
        │  InferenceService CRD → Deployment   │
        └──────────────────┬──────────────────┘
                           │ 同步状态
        ┌──────────────────▼──────────────────┐
        │        Reconcile Loop (5s)          │
        │  K8s Job → PG task 乐观锁回写       │
        └──────────────────┬──────────────────┘
                           │
                    ┌──────▼──────┐
                    │ PostgreSQL  │
                    │ task 表     │
                    └─────────────┘
```

### 2.3 数据流向（端到端）

```
用户 POST /api/v1/tasks
  → Handler 解析请求
  → Logic.TaskLogic.Submit()
    → Store.Submit() 落 PG（ON CONFLICT 幂等）
    → Store.SetInitialPhase() 设初始 phase
    → Queue.Push() 入 Redis 队列
  → Dispatch Worker 消费
    → Limiter.Acquire() 获取并发名额
    → K8s.SubmitCRD() 下发 Task CRD
    → Store.SetJobName() 记录 Job 名
  → K8s Controller reconcile
    → ensureJob() CRD → batchv1.Job
    → syncStatus() Job 状态 → CRD.status
  → Reconcile Loop (5s)
    → K8s.ListJobs() 查询 Job 状态
    → Store.Transition() 乐观锁回写 PG
    → Limiter.Release() 释放并发名额
    → done.MarkDone() 终态缓存
    → eventbus.Publish() 发布事件
```

---

## 三、分层详解

### 3.1 技术层

| 组件 | 职责 | 核心文件 | 依赖 |
|------|------|----------|------|
| `config` | 配置加载（viper），默认值，环境变量绑定 | `internal/config/config.go` | viper, go-zero RestConf |
| `auth` | JWT 签发/解析 + RBAC 中间件 + RoleTable | `internal/auth/auth.go` | JWT secret, go-zero middleware |
| `errcode` | 统一错误码枚举与 HTTP 响应 | `internal/errcode/errcode.go` | go-zero httpx |
| `types` | HTTP 请求/响应契约（结构体 + json tag） | `internal/types/types.go` | mlflow DTO |
| `metrics` | Prometheus 指标定义 + HTTP 中间件 | `internal/metrics/metrics.go` | Prometheus client |
| `ratelimit` | API 令牌桶/固定窗口限流中间件 | `internal/ratelimit/ratelimit.go` | Redis |
| `redisx` | Redis 客户端封装（降级处理） | `internal/redisx/` | go-redis |
| `eventbus` | 状态变更发布到 Redis Pub/Sub | `internal/eventbus/eventbus.go` | Redis |
| `cache` | 终态幂等缓存 MarkDone/IsDone | `internal/cache/cache.go` | Redis |
| `webhook` | 终态回调异步 POST | `internal/webhook/webhook.go` | HTTP |

**中间件链**（`internal/handler/routes.go`）：
```
请求 → ratelimit → auth(RBAC) → metrics → handler → logic → store
```

### 3.2 业务层

| 组件 | 职责 | 核心文件 | 依赖 |
|------|------|----------|------|
| `svc` | go-zero 依赖容器，ServiceContext | `internal/svc/servicecontext.go` | 全部 |
| `handler` | go-zero handler 薄壳 + 路由注册 | `internal/handler/routes.go` | logic, auth, errcode |
| `logic` | 业务核心，不感知 HTTP | `internal/logic/*.go` | store, k8s, mlflow, gateway |
| `store` | PG 状态机仓储，乐观锁转移 | `internal/store/*.go` | pgx, model |
| `k8s` | client-go 三套 Controller + CRD 下发 | `internal/k8s/*.go` | client-go |
| `scheduler` | ticker 调度循环 | `internal/scheduler/scheduler.go` | store, k8s |
| `queue` | Redis List 队列 | `internal/queue/queue.go` | Redis |
| `limiter` | Redis 信号量并发分组限流 | `internal/limiter/limiter.go` | Redis |
| `gateway` | 推理网关（多厂商路由/熔断/SSE/配额） | `internal/gateway/gateway.go` | provider, store |
| `provider` | 多厂商 Provider Registry + 熔断器 | `internal/provider/*.go` | config |
| `mlflow` | MLflow REST 2.0 客户端 | `internal/mlflow/client.go` | HTTP |
| `cron` | 标准 5 字段 cron 表达式匹配 | `internal/cron/cron.go` | 无 |
| `model` | 领域模型 + Phase 状态机 | `internal/model/*.go` | 无 |

### 3.3 数据层

**PostgreSQL 表结构**（migrations/001~017）：

| 迁移 | 表/列 | 用途 |
|------|-------|------|
| 001 | `task`, `task_event`, `concurrency_counter` | 任务状态机主表 + 转移事件 + 并发计数 |
| 002 | task 加 `priority`, `depends_on` | DAG 依赖 |
| 003 | task 加 `spot` | Spot 抢占 |
| 004 | `cron_job` | 定时任务定义 |
| 005 | `task_template` | 任务模板 |
| 006 | task 加 `webhook_url`, `labels` | 回调 + 标签 |
| 007 | `queue`, task 加 `queue_id` | 层级队列 |
| 008 | `sensor` | 外部事件触发 |
| 009 | `audit_log` | 审计日志 |
| 010 | `cluster` | 多集群注册 |
| 011 | task 加 `resources` | GPU/CPU JSONB |
| 012 | `users` | 用户 + bcrypt + 角色 |
| 013 | task 加 `gang_size` | Gang 调度 |
| 014 | `training_job`, `training_job_event` | 训练状态机 |
| 015 | `training_pipeline`, `pipeline_step` | 流水线 + 步骤时间线 |
| 016 | `inference_service`, `inference_request_log` | 推理服务 + 请求日志 |
| 017 | `inference_api_key`, `inference_usage`, `inference_evaluation` + 血缘字段 | 网关治理 |

**MinIO Bucket**：
- `datasets` — 数据集
- `checkpoints` — 训练 checkpoint
- `models` — 模型产物
- `mlflow` — MLflow artifact store

**Redis 用途**：
- `queue:*` — 任务队列（List）
- `limiter:*` — 并发信号量（String + Lua）
- `done:*` — 终态幂等缓存（String）
- `pubsub:task` — 状态变更事件（Pub/Sub）

### 3.4 部署层

**Docker Compose 编排**（`deployments/docker-compose.yml`）：

| 服务 | 镜像 | 端口 | 依赖 | 用途 |
|------|------|------|------|------|
| postgres | postgres:16 | 5432 | 无 | 状态机主库（task/training_job/pipeline/inference_service 等 17 张表） |
| redis | redis:7 | 6379 | 无 | 队列（LPUSH/BRPOP）+ 并发限流（INCR/DECR）+ 幂等缓存 + Pub/Sub 事件总线 |
| minio | minio/minio | 9000/9001 | 无 | 对象存储：datasets / checkpoints / models / mlflow-artifacts 四个 bucket |
| mlflow | mlflow/mlflow | 5000 | postgres, minio | 实验追踪（Run/Metric）+ 模型注册（Model/Version） |
| platform | 本地构建（`deployments/Dockerfile`） | 8080 | postgres, redis, k8s | 控制面：REST API + 调度器 + Controller + 网关 |
| kind | kindest/node | - | Docker | 本地 K8s 集群（训练/推理 Job 执行） |

#### 各容器详细说明

**postgres:16**
- 角色：平台唯一持久化层，所有状态机的 source of truth
- 数据卷：`pgdata` 命名卷，容器删除后数据保留
- 健康检查：`pg_isready -U postgres -d compute`，5s 间隔
- 关键表：`task`（状态机主表）、`task_event`（转移事件）、`training_job`、`training_pipeline`、`pipeline_step`、`inference_service`、`inference_request_log`、`inference_usage`、`inference_api_key`、`inference_evaluation`、`audit_log`、`users`
- 迁移：`migrations/001_init.sql` ~ `018_drift_monitoring.sql`，按顺序执行

**redis:7**
- 角色：实时数据面（队列/限流/缓存/事件），不持久化核心状态
- 数据卷：`redisdata` 命名卷（RDB/AOF 持久化，容器重建数据不丢）
- 四个用途：
  - `queue:*` — 任务队列，LPUSH 入队 / BRPOP 阻塞消费
  - `limiter:*` — 并发分组限流，INCR/DECR + Lua 防减穿
  - `done:*` — 终态幂等缓存，TTL 1h
  - `events` — Pub/Sub 频道，状态变更发布

**minio/minio**
- 角色：S3 兼容对象存储，训练数据/checkpoint/模型权重/MLflow artifact
- 四个 bucket：
  - `datasets` — 训练数据集（prepare_dataset.py 上传）
  - `checkpoints` — 训练 checkpoint（latest.pt，续训恢复）
  - `models` — 导出模型权重（推理服务加载）
  - `mlflow-artifacts` — MLflow artifact 存储
- 端点：平台侧 `localhost:9000`，训练 Pod 侧 `minio:9000`（compose 网络内）

**mlflow/mlflow**
- 角色：实验追踪 + 模型注册，对标 MLflow Tracking Server
- 后端：PostgreSQL（metadata）+ MinIO（artifact）
- 关键 API：`GetOrCreateExperiment`、`CreateRun`、`GetRun`、`SearchRuns`、`CreateModelVersion`、`SearchModelVersions`
- 训练 Pod 内通过 `MLFLOW_TRACKING_URI` 写入 metrics，推理服务通过 model URI 加载模型

**platform（本地构建）**
- 构建：`docker build -f deployments/Dockerfile -t mini-compute-platform .`
- 入口：`cmd/server/main.go`，go-zero REST Server + 10+ 后台 goroutine
- 依赖：postgres（状态机）+ redis（队列/限流）+ k8s（Job 执行）
- 优雅关闭：SIGTERM → 10s drain 在途流式请求

**kindest/node**
- 角色：本地 K8s 集群，训练/推理 Job 实际执行环境
- 镜像：`kindest/node:v1.31.0`（或 `deployments/kind-config.yaml` 配置）
- GPU：需 NVIDIA device plugin（`deployments/kind-config.yaml` 配置 GPU 节点）
- Controller：Task Controller（5s reconcile）、Training Controller（5s）、Inference Controller（3s）

**vllm（推理镜像，阶段 C）**
- 角色：本地推理后端，OpenAI 兼容 API
- 镜像：`vllm/vllm-openai`（或自建推理镜像）
- 指标：原生 Prometheus 指标（KV Cache / 队列 / TTFT / TPOT），被 Prometheus 抓取
- 加载：推理服务 Deployment 启动时从 MinIO `models` bucket 加载 checkpoint

**mock 上游（压测用）**
- 角色：轻量 OpenAI 兼容 mock，压测网关链路
- 实现：`tests/mock_upstream.py`（Python 标准库，无依赖）
- 端点：`POST /v1/chat/completions`，固定返回 `{"content": "mock reply", "usage": {...}}`
- 配置：config.yml 加 `mock-local` provider + `mock-model` 绑定

**Helm Chart**（`helm/`）：PG / Redis / server / HPA / ServiceMonitor

**可观测性**：
- Prometheus 20+ 指标（HTTP/任务/队列/对账/并发/训练/推理 TTFT-TPOT-provider-cost-circuit-cache）
- Grafana 11 面板

---

## 四、API 接口清单

### 4.1 统一响应格式

所有 API 响应使用 `types.Envelope` 统一外壳：

```json
// 成功
{"code": 0, "data": {...}}
// 失败
{"code": 422, "message": "invalid request"}
```

### 4.2 错误码

| 错误码 | HTTP 状态 | 含义 | 适用场景 |
|--------|-----------|------|----------|
| 422 | 422 Unprocessable Entity | 参数错误 | JSON 解析失败/路径参数缺失/校验失败 |
| 401 | 401 Unauthorized | 鉴权失败 | token 无效/凭据错误 |
| 403 | 403 Forbidden | 权限不足 | RBAC 拒绝/模型白名单不匹配 |
| 404 | 404 Not Found | 资源不存在 | 任务/训练/推理服务不存在 |
| 409 | 409 Conflict | 并发冲突 | 乐观锁失败/重复提交 |
| 429 | 429 Too Many Requests | 限流 | 超过 TPS/并发上限 |
| 500 | 500 Internal Server Error | 服务端错误 | DB/K8s/Redis 故障 |
| 503 | 503 Service Unavailable | 依赖不可用 | K8s 未连接/Redis 宕机/MLflow 未配 |

### 4.3 免鉴权端点

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| GET | `/metrics` | 无 | Prometheus 指标文本 | 监控采集 |
| POST | `/api/v1/auth/login` | `{"username":"...","password":"..."}` | `{"code":0,"data":{"token":"..."}}` | 用户登录 |
| GET | `/healthz` | 无 | `{"code":0,"data":{"status":"ok"}}` | 存活探针 |
| GET | `/readyz` | 无 | `{"code":0,"data":{"status":"ready","gateway":true}}` | 就绪探针（PG 可达） |
| POST | `/v1/chat/completions` | OpenAI 兼容 chat 请求 | OpenAI 兼容响应（SSE/JSON） | 推理网关（独立 API Key 鉴权） |
| GET | `/v1/models` | 无 | OpenAI 兼容模型列表 | 推理网关模型目录 |

### 4.4 任务管理 API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| POST | `/api/v1/tasks` | `SubmitReq`（见下） | `TaskResp` | 提交计算任务 |
| GET | `/api/v1/tasks` | `?phase=&limit=&offset=` | `[]TaskResp` | 任务列表 |
| GET | `/api/v1/tasks/:id` | 路径参数 id | `TaskResp` | 任务详情 |
| POST | `/api/v1/tasks/:id/cancel` | 路径参数 id | `{"code":0}` | 取消任务 |
| GET | `/api/v1/tasks/:id/logs` | 路径参数 id, `?limit=` | `[]string` | 任务日志 |
| GET | `/api/v1/tasks/:id/dag` | 路径参数 id | `DAGResp` | DAG 可视化 |
| GET | `/api/v1/stats` | 无 | `StatsResp` | 任务统计 |

**SubmitReq 核心字段**：

```json
{
  "id": "task-001",           // 必填：幂等键
  "image": "ubuntu:22.04",    // 必填：容器镜像
  "command": ["echo", "hi"],  // 可选：启动命令
  "timeoutSeconds": 600,      // 可选：默认 600
  "backoffLimit": 2,          // 可选：默认 2
  "concurrencyGroup": "gpu",  // 可选：并发分组
  "priority": 0,              // 可选：优先级
  "dependsOn": ["task-000"],  // 可选：DAG 依赖
  "submitter": "alice",       // 可选：缺省从 JWT 取
  "arraySize": 1,             // 可选：数组作业规模
  "spot": false,              // 可选：Spot 抢占
  "callbackUrl": "",          // 可选：终态回调 URL
  "labels": {"env": "prod"},  // 可选：标签
  "gangSize": 1,              // 可选：Gang 调度大小
  "resources": {"gpu": "2"}   // 可选：GPU 资源声明
}
```

### 4.5 Cron / 模板 / 审计 / 多集群 API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| POST | `/api/v1/cron` | `CronJobReq` | `CronJobResp` | 创建定时任务 |
| GET | `/api/v1/cron` | `?limit=` | `[]CronJobResp` | 定时任务列表 |
| GET | `/api/v1/cron/:id` | 路径参数 id | `CronJobResp` | 定时任务详情 |
| DELETE | `/api/v1/cron/:id` | 路径参数 id | `{"code":0}` | 删除定时任务 |
| POST | `/api/v1/templates` | `TemplateReq` | `TemplateResp` | 创建任务模板 |
| GET | `/api/v1/templates` | `?limit=` | `[]TemplateResp` | 模板列表 |
| GET | `/api/v1/templates/:id` | 路径参数 id | `TemplateResp` | 模板详情 |
| DELETE | `/api/v1/templates/:id` | 路径参数 id | `{"code":0}` | 删除模板 |
| GET | `/api/v1/audit` | `?resource=&resourceId=&limit=` | `[]AuditLogResp` | 审计日志 |
| POST | `/api/v1/clusters` | `ClusterReq` | `ClusterResp` | 注册多集群 |
| GET | `/api/v1/clusters` | 无 | `[]ClusterResp` | 集群列表 |
| DELETE | `/api/v1/clusters/:id` | 路径参数 id | `{"code":0}` | 删除集群 |

### 4.6 训练 API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| POST | `/api/v1/training-jobs` | `SubmitTrainingReq` | `TrainingJobResp` | 提交训练任务 |
| GET | `/api/v1/training-jobs` | `?limit=` | `[]TrainingJobResp` | 训练任务列表 |
| GET | `/api/v1/training-jobs/:id` | 路径参数 id | `TrainingJobResp` | 训练任务详情 |
| POST | `/api/v1/training-jobs/:id/cancel` | 路径参数 id | `{"code":0}` | 取消训练 |
| POST | `/api/v1/training-jobs/:id/retry` | 路径参数 id | `TrainingJobResp` | 重试训练 |
| GET | `/api/v1/training-jobs/:id/logs` | 路径参数 id, `?limit=` | `[]string` | 训练日志 |

**SubmitTrainingReq 核心字段**：

```json
{
  "id": "train-001",           // 必填：幂等键
  "image": "mini-ml-trainer",  // 可选：默认训练镜像
  "config": "YAML 文本",        // 可选：训练 YAML 配置
  "workers": 1,                // 可选：worker 数（1=单卡，>1=DDP）
  "gpuPerWorker": 1,           // 可选：每 worker GPU 数
  "resources": {"cpu": "8"},   // 可选：cpu/memory 限制
  "timeoutSeconds": 3600,      // 可选：超时秒数
  "backoffLimit": 2,           // 可选：失败重试次数
  "resume": false,             // 可选：Checkpoint 续训
  "checkpointS3Uri": "",       // 可选：指定续训 checkpoint
  "experimentName": "ml-platform", // 可选：MLflow 实验名
  "modelName": "my-model",     // 可选：非空时自动注册模型
  "submitter": "alice"         // 可选：提交人
}
```

### 4.7 MLflow API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| GET | `/api/v1/experiments` | `?limit=` | `[]Experiment` | 实验列表 |
| GET | `/api/v1/experiments/:id/runs` | 路径参数 id, `?limit=` | `[]Run` | 实验下 Run 列表 |
| GET | `/api/v1/experiments/:id/compare` | 路径参数 id | `CompareResp` | 实验对比 |
| GET | `/api/v1/runs/:runId` | 路径参数 runId | `RunDetailResp`（含指标历史） | Run 详情 + Loss 曲线 |
| POST | `/api/v1/models/register` | `RegisterModelReq` | `ModelVersionResp` | 注册模型版本 |
| GET | `/api/v1/models` | `?limit=` | `[]Model` | 模型列表 |
| GET | `/api/v1/models/:name/versions` | 路径参数 name, `?limit=` | `[]ModelVersion` | 模型版本列表 |
| POST | `/api/v1/models/:name/versions/:version/stage` | `TransitionStageBody` | `{"code":0}` | 版本阶段流转 |

### 4.8 流水线 API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| POST | `/api/v1/pipelines` | `SubmitPipelineReq` | `PipelineResp` | 提交训练流水线 |
| GET | `/api/v1/pipelines` | `?limit=` | `[]PipelineResp` | 流水线列表 |
| GET | `/api/v1/pipelines/:id` | 路径参数 id | `PipelineResp`（含 steps） | 流水线详情 |
| POST | `/api/v1/pipelines/:id/retry` | 路径参数 id | `PipelineResp` | 重试流水线 |

**SubmitPipelineReq 核心字段**：

```json
{
  "id": "pipe-001",           // 必填：幂等键
  "image": "mini-ml-trainer", // 可选：训练镜像
  "config": "YAML 文本",       // 可选：训练 YAML
  "experimentName": "ml-platform", // 可选：MLflow 实验名
  "modelName": "my-model",    // 必填：评估通过后注册的模型名
  "minAccuracy": 0.5,         // 可选：评估门槛（默认 0.5）
  "workers": 1,               // 可选：DDP worker 数
  "timeoutSeconds": 3600,     // 可选：训练超时
  "backoffLimit": 2,          // 可选：失败重试
  "submitter": "alice"        // 可选：提交人
}
```

### 4.9 推理服务 API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| POST | `/api/v1/inference-services` | `SubmitInferenceServiceReq` | `InferenceServiceResp` | 创建推理服务 |
| GET | `/api/v1/inference-services` | `?limit=` | `[]InferenceServiceResp` | 推理服务列表 |
| GET | `/api/v1/inference-services/:id` | 路径参数 id | `InferenceServiceResp` | 服务详情 |
| PUT | `/api/v1/inference-services/:id` | `UpdateInferenceServiceReq` | `InferenceServiceResp` | 更新服务 |
| DELETE | `/api/v1/inference-services/:id` | 路径参数 id | `{"code":0}` | 删除服务 |
| POST | `/api/v1/inference-services/:id/scale` | `{"replicas":2}` | `InferenceServiceResp` | 扩缩容 |
| GET | `/api/v1/inference/stats` | 无 | `InferenceStatsResp` | 推理统计 |
| GET | `/api/v1/inference/requests` | `?model=&limit=` | `[]InferenceRequestLogResp` | 请求日志 |

### 4.10 网关治理 API

| 方法 | 路径 | 请求参数 | 响应 | 适用场景 |
|------|------|----------|------|----------|
| GET | `/api/v1/llm/providers` | 无 | `[]ProviderInfo` | 厂商目录（脱敏） |
| GET | `/api/v1/llm/models` | 无 | `[]ModelInfo` | 模型目录 |
| POST | `/api/v1/inference/api-keys` | `CreateInferenceAPIKeyReq` | `InferenceAPIKeyResp`（含明文，仅一次） | 创建 API Key |
| GET | `/api/v1/inference/api-keys` | `?project=&limit=` | `[]InferenceAPIKeyResp` | API Key 列表 |
| DELETE | `/api/v1/inference/api-keys/:id` | 路径参数 id | `{"code":0}` | 吊销 API Key |
| GET | `/api/v1/inference/usage` | `?model=&project=&limit=` | `[]InferenceUsageResp` | Token/成本台账 |
| POST | `/api/v1/inference/evaluations` | `CreateInferenceEvaluationReq` | `InferenceEvaluationResp`（202 Accepted） | 创建评测任务 |
| GET | `/api/v1/inference/evaluations` | `?model=&limit=` | `[]InferenceEvaluationResp` | 评测列表 |
| GET | `/api/v1/inference/evaluations/:id` | 路径参数 id | `InferenceEvaluationResp` | 评测详情 |
| GET | `/api/v1/inference-services/:id/lineage` | 路径参数 id | `InferenceLineageResp` | 模型血缘 |
| POST | `/api/v1/inference-services/:id/release` | `ReleaseInferenceServiceReq` | `InferenceServiceResp` | 发布新版本 |
| POST | `/api/v1/inference-services/:id/rollback` | 路径参数 id | `InferenceServiceResp` | 一键回滚 |
| POST | `/api/v1/models/:name/versions/:version/deploy` | `DeployModelVersionReq` | `InferenceServiceResp` | 一键部署模型版本 |

### 4.11 RBAC 角色映射

| 角色 | 权限范围 |
|------|----------|
| `submit` | 提交任务/训练/流水线/推理服务/API Key/评测 |
| `viewer` | 查看任务/训练/流水线/推理服务/Usage/评测/审计 |
| `admin` | 全部权限（含删除/回滚/发布） |

未配置路由的端点 **fail-closed 拒绝**（返回 403）。

---

## 五、核心业务链路

### 5.1 任务提交 → 调度 → K8s 执行 → 状态回写

```
POST /api/v1/tasks
  → TaskLogic.Submit() 落 PG（ON CONFLICT 幂等）+ SetInitialPhase
  → Queue.Push() 入 Redis 队列
Dispatch Worker
  → Limiter.Acquire() 并发名额 → K8s.SubmitCRD() 下发 Task CRD
Task Controller (5s reconcile)
  → ensureJob() CRD → batchv1.Job → 回写 CRD.status Running
  → syncStatus() Job 状态 → CRD phase (Succeeded/Failed/TimedOut)
Reconcile Loop (5s)
  → K8s.ListJobs() → Store.Transition() 乐观锁回写 PG
  → Limiter.Release() + done.MarkDone() + eventbus.Publish()
```

**三层幂等**：PG `ON CONFLICT`（提交）→ CRD 存在即跳过（下发）→ Transition 乐观锁（回写）

### 5.2 训练流水线

```
runPipelineLoop (2s ticker)
  → drivePipeline() 四步驱动：
    1. data_prepare: 提交 Task 容器跑 prepare_dataset.py → MinIO
    2. train: MLflow GetOrCreateExperiment + CreateRun
       → CreateTrainingJob → Training Dispatch → TrainingJob CRD
       → Training Controller 创建 ConfigMap + headless Service + N worker Job (DDP Gang)
    3. evaluate: MLflow GetRun 读 val_accuracy，低于 minAccuracy 则 failPipeline
    4. register: MLflow CreateModelVersion 注册模型版本
```

**流水线原子推进**：`AdvancePipelineStep` 单事务内同时写入 `pipeline_step` 事件 + 推进 `pipeline.phase`

### 5.3 推理网关

```
POST /v1/chat/completions
  1. authenticate() API Key 校验（Bearer / X-API-Key）
  2. resolveRoutes() 本地 Running InferenceService + 云厂商绑定
  3. orderRoutes() X-Provider 强选 / X-Canary / 权重灰度加权
  4. acquire() 并发槽（满则排队超时 429）
  5. attemptLoop() 熔断器 Allow → sendUpstream 重试 → 失败 fallback 下一 Provider
  6. SSE 流式透传，逐 chunk 采集 TTFT/TPOT/token
  7. finish() 异步写 inference_request_log + inference_usage + Canary 自动回滚判定
```

---

## 六、配置说明

### 6.1 配置优先级

```
环境变量 > configs/config.yml > 默认值
```

### 6.2 主要配置段

| 配置段 | 关键项 | 默认值 |
|--------|--------|--------|
| `database` | host/port/user/password/dbname/sslmode | localhost:5432/postgres/compute |
| `addr` | 监听地址 | `:8080` |
| `k8s.namespace` | Job 下发命名空间 | `default` |
| `redis` | addr/password/db | localhost:6379 |
| `auth` | secret（空=dev 模式）/ ttlHours | `""`/24 |
| `scheduler` | simulate/tickInterval/terminalTTLHours/cronEnabled | true/500/24/true |
| `mlflow` | trackingUri/podTrackingUri | localhost:5000/172.19.0.101:5000 |
| `minio` | endpoint/podEndpoint/accessKey/secretKey | localhost:9000/minioadmin |
| `training` | image/experimentName/timeoutSeconds/defaultBackoffLimit | mini-ml-trainer/ml-platform/3600/2 |
| `gateway` | apiKeys/timeoutSeconds/queueTimeoutMs/defaultMaxConcurrency | `""`/120/2000/8 |
| `gateway.providers` | 百炼/火山方舟（密钥走 apiKeyEnv） | 见 config.yml |
| `gateway.models` | 模型别名→Provider 绑定+价格 | 见 config.yml |

### 6.3 环境变量覆盖

| 环境变量 | 配置项 |
|----------|--------|
| `DB_HOST`/`DB_PORT`/`DB_USER`/`DB_PASSWORD`/`DB_NAME` | database |
| `REDIS_ADDR`/`REDIS_PASSWORD`/`REDIS_DB` | redis |
| `AUTH_SECRET`/`AUTH_TTL_HOURS` | auth |
| `MLFLOW_TRACKING_URI`/`MLFLOW_POD_TRACKING_URI` | mlflow |
| `MINIO_ENDPOINT`/`MINIO_POD_ENDPOINT`/`MINIO_ACCESS_KEY`/`MINIO_SECRET_KEY` | minio |
| `TRAIN_IMAGE`/`TRAIN_NAMESPACE` | training |
| `GATEWAY_API_KEYS`/`GATEWAY_TIMEOUT_SECONDS`/`GATEWAY_QUEUE_TIMEOUT_MS` | gateway |
| `CONCURRENCY_LIMITS` | scheduler.concurrencyLimits（格式 `gpu:2,cpu:10`） |
| `CONFIG_PATH` | 配置文件路径 |

---

## 七、优雅降级策略

| 依赖 | 降级行为 |
|------|----------|
| Redis 不可用 | 队列直发 K8s（跳过队列）；限流/幂等缓存降级为 no-op |
| K8s 不可用 | 任务停在 Pending；推理服务不创建；训练不提交 |
| MLflow 未配置 | 实验/模型 API 返回 503；训练仍可跑（MLflow 降级为本地日志） |
| auth.secret 为空 | dev 模式免鉴权（启动时 WARNING 日志） |
| MinIO 不可用 | 数据集降级为合成数据；checkpoint 不上传 |

---

## 八、可观测性

### 8.1 Prometheus 指标

| 指标名 | 类型 | 说明 |
|--------|------|------|
| `http_request_duration_seconds` | Histogram | HTTP 请求延迟 |
| `task_submitted_total` | Counter | 任务提交总数 |
| `task_phase_transitions_total` | Counter | 状态转移次数 |
| `queue_depth` | Gauge | 队列深度 |
| `reconcile_duration_seconds` | Histogram | 对账循环耗时 |
| `concurrent_tasks` | Gauge | 当前并发任务数 |
| `training_job_duration_seconds` | Histogram | 训练耗时 |
| `inference_request_duration_seconds` | Histogram | 推理请求延迟 |
| `inference_ttft_seconds` | Histogram | 首 token 延迟 |
| `inference_tpot_seconds` | Histogram | token 间延迟 |
| `inference_provider_requests_total` | Counter | 按 provider 请求数 |
| `inference_circuit_state` | Gauge | 熔断器状态 |
| `inference_fallback_total` | Counter | fallback 次数 |
| `inference_cost_total` | Counter | 推理总成本 |

### 8.2 Grafana 面板

11 面板覆盖：任务概览 / 队列深度 / 并发分布 / 训练耗时 / 推理延迟 / Provider 健康 / 熔断状态 / 成本趋势 / Canary 回滚 / 对账耗时 / 系统资源

### 8.3 Prometheus 告警规则

文件：`deployments/alerting-rules.yml`，挂载于 `prometheus.yml` 的 `rule_files`。

| 告警 | 表达式 | 持续 | 严重度 | 说明 |
|------|--------|------|--------|------|
| `HighTTFTP99` | P99 > 2 × 历史 P50（5m 窗口 vs 1h 基线） | 5m | warning | 推理延迟退化，可能上游 provider 慢或 GPU 饱和 |
| `HighInferenceErrorRate` | 5xx 错误率 > 5%（5m 窗口） | 5m | critical | 上游 provider 故障或熔断器失效 |
| `CircuitBreakerOpen` | `llm_circuit_state == 1` | 2m | critical | 熔断器打开，fallback 路由激活中 |
| `ConcurrencySlotFull` | inflight > 0 且 429 速率 > 0 | 5m | warning | 并发槽满，需扩容或提高 defaultMaxConcurrency |

Alertmanager 配置位预留（`prometheus.yml` 的 `alerting.alertmanagers`），可接飞书/钉钉/PagerDuty。

### 8.4 数据漂移监控

`runDriftSensor`（`cmd/server/main.go`）每 5 分钟采样线上 `prompt_length` 分布：
- 首次采样 ≥ 100 条建立基线（avg / p50 / p95）
- avg 偏离基线 > 30% 或 p95 偏离 > 50% → 日志告警（可能需要重训）
- 滑动窗口更新基线，避免固化

---

## 九、测试

| 测试类型 | 文件 | 说明 |
|----------|------|------|
| 单元测试 | `internal/gateway/gateway_test.go` | 网关路由/熔断/fallback/配额/评测 |
| 单元测试 | `internal/provider/provider_test.go` | Provider Registry/Mock/熔断器 |
| 单元测试 | `internal/store/task_test.go` | 状态机并发回写（10 goroutine 0 重复写，testcontainers-go） |
| 集成测试 | `tests/integration_test.go` | 端到端任务提交→K8s→回写 |
| 集成测试 | `tests/inference_test.go` | 推理网关流式/SSE/TTFT/TPOT |
| 集成测试 | `tests/pipeline_test.go` | 流水线四步驱动 |
| 集成测试 | `tests/training_test.go` | 训练 DDP/续训/MLflow |
| 集成测试 | `tests/redis_test.go` | Redis 队列/限流/幂等 |
| 压测脚本 | `tests/benchmark_gateway.sh` | hey 压测网关（QPS/P99/错误率/Prometheus 指标） |
| Mock 上游 | `tests/mock_upstream.py` | 轻量 OpenAI 兼容 mock（Python 标准库，无依赖） |

**验证命令**：
```bash
gofmt -w ./internal/ ./cmd/
go build ./...
go vet ./...
go test -race ./internal/...
go test -race ./internal/...
```
