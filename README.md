# Mini ML Platform

![CI](https://img.shields.io/github/actions/workflow/status/chyl00/goml/ci?branch=main&label=CI&style=for-the-badge)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge)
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
| 🔐 **JWT + RBAC** | HS256 签发；JWT claims（`sub/roles/tv/exp`）+ 45 个权限码 + 路由权限表，默认拒绝（fail-closed）；角色/密码变更使 `token_version` 失效 |
| ⚖️ **优雅降级** | Redis 挂 → 直发 K8s / 限流降级 · K8s 挂 → 任务停 Pending · 生产强制 `AUTH_SECRET` 非空且非默认值 |
| 📊 **全链路可观测** | Prometheus 9 指标 + Grafana 10 面板（provisioning 自动导入） |
| 🧩 **K8s Operator** | 自定义 Task CRD + Controller，调和 CRD → Job/Pod → 回写 status |
| 🧠 **ML 训练平台（B）** | TrainingJob CRD + Training Controller：单卡 / DDP 多 worker Gang 调度、训练配置化（ConfigMap 挂载）、Checkpoint 续训、失败自动重试退避 |
| 📈 **实验追踪（B）** | MLflow Tracking Server（PostgreSQL backend + MinIO artifact store），训练过程自动记录参数/指标/产物，支持实验对比与指标历史曲线 |
| 🗂️ **资产单一事实源** | **MLflow** 管实验指标与 Registry 注册状态；**MinIO** 管数据集/Checkpoint/模型权重等物理制品；**平台 DB** 管权限、数据集版本、模型版本索引/血缘与导出任务；删除联动规则见 [docs/asset-sources.md](docs/asset-sources.md) |
| 🗂️ **数据集管理** | 数据集注册 + JSONL/CSV 版本上传（内容存 MinIO，边传边算 SHA-256），自动解析列 Schema/行数/标签分布/坏行样本，版本快照不可变 + 分页预览 |
| 🛠️ **工程化** | gofmt 门禁 + 集成测试（PG/Redis service 容器）+ Docker 多阶段构建 + Helm Chart |
| 🎮 **推理 Playground** | 在线试模型，不部署服务直接路由 provider，含延迟 + token 用量 |
| 🚀 **Quick Start** | 首次引导，5 步跑通北极星主路径：上传数据集 → 发起训练 → 对比实验 → 一键部署推理 → API 调用 |
| 📊 **实时进度流** | 结构化 SSE 推送 progress/loss/epoch/eta，进度条 + loss 曲线 |
| 🖼️ **模板画廊** | 预置场景一键部署（训练/推理/数据处理） |
| 📦 **批量推理** | 异步批量推理 API，一次提交 N 条，单次配额扣减 |
| 💰 **成本预估** | 训练前预估 GPU 时长 × 单价 = 总成本 |
| 🔄 **版本对比** | 模型版本评测分数并排对比 |
| 🔔 **预算告警** | 80% 阈值预警（飞书 webhook），避免超限后服务中断 |
| 📈 **自定义仪表盘** | 按自己关注的指标组合仪表盘 |
| 🔐 **Key 作用域** | API Key 模型级/项目级白名单 |
| 📋 **Webhook 模板** | 预置通知模板（飞书/PagerDuty/Slack） |
| ⭐ **收藏** | 常用模型/模板/任务 spec 一键复用 |
| 🔬 **模型版本管理** | 原子分配的自动版本标识 + 不可变权重归档检索 + 消融实验组对比 + 变量差异矩阵 + 安全删除（推理服务/实验数据引用 409） |
| 📊 **实验数据关联** | 全局唯一的 `dv-N` 数据版本化 + 全链路元数据（来源数据集版本/模型/权重/超参数/环境/人员）+ 多维度反向查询 |
| 📦 **导出工具集** | 批量/单独导出模型权重 + 实验数据，自动附带元数据说明文件，自定义格式路径 |
| 💻 **在线 IDE** | 工作空间 + 多仓库隔离 + 文件系统 + 版本控制（commit/diff）+ 一键实验运行 |
| 🤖 **AI 辅助编辑** | 内嵌 IDE 右侧面板：解释/审查/修复/补全/生成/对话/联网检索 7 种动作，支持平台模型与用户自定义 API 模型 |
| 🌐 **Web UI 控制台** | Vue 3 + Vite 6 + TS + Ant Design Vue 4 工程化前端，覆盖全部业务模块（AI 助手融合在 IDE 内），响应式（1920→768）+ WCAG 无障碍，静态资源由 BFF 二进制内嵌（go:embed），仅通过 `/api/v1` 交互 |

---

## 🏗 架构总览

> 现行生产形态为 **BFF 统一入口 + 9 个运行角色（7 个领域服务、推理网关、后台 worker）**；下方 SVG 与阶段 B/C 说明展示任务、训练、推理的业务执行链路，微服务运行拓扑见本节下方文字图与 [微服务拆分方案](docs/microservice-split.md)。

### 微服务运行架构（现行生产形态）

```text
浏览器 / 客户端
   │ HTTP / SSE / OpenAI 兼容协议
   ▼
compute-bff :8088  （内嵌 Web UI /web/；按路由前缀反向代理，不访问数据库）
   ├── identity    :8081  /api/v1/{auth,users,roles,permissions}
   ├── task        :8082  /api/v1/{tasks,cron,templates,clusters,stats,form-options,quickstart}
   ├── training    :8091  /api/v1/{training,training-jobs,pipelines}
   ├── modelasset  :8084  /api/v1/{experiments,runs,experiment-data,exports,datasets,model-versions,models}
   ├── inference   :8085  /api/v1/{inference-services,inference,llm}、/api/v1/models/:n/versions/:v/deploy
   ├── ide         :8086  /api/v1/{workspaces,repos,ai}（含 AI Provider 与辅助编程）
   ├── governance  :8087  /api/v1/{projects,audit,dashboards,favorites,webhook-templates}、/api/v1/inference/evaluations
   ├── gateway     :8089  /v1/**（OpenAI 兼容）、/v2/**（Triton）
   └── worker      :8090  后台循环与 K8s Controller（仅 /healthz、/readyz）
```

- **单仓库多角色**：`services/{bff,identity,task,training,modelasset,inference,ide,governance,gateway,worker}` 各自独立目录（`main.go` + 专属 `grpcserver/`）；`services/server` 保留 `-role=all` 单进程兼容模式（本地开发/排障）。每个领域服务与 gateway 同时监听 HTTP `:8080` 与 gRPC `:9090`（`GRPC_ADDR` 可配，`off` 关闭）。
- **路由单一事实源**：`internal/routing.ClassifyPath` 统一决定 BFF 转发目标与各角色路由注册，每个领域服务只注册归属自己的业务路由；服务间共享 PostgreSQL `compute` 库按表归属划分，尚未拆库。
- **独立镜像**：每个角色在 `services/<role>/Dockerfile` 独立构建，镜像 `mini-compute-platform/<role>:<tag>` 仅包含本角色二进制与配置（BFF 额外内嵌 Web UI）；生产 compose 按角色分别启动 10 个容器，可通过 `BFF_IMAGE_TAG`、`IDENTITY_IMAGE_TAG` 等环境变量单独固定或升级某个服务版本。

**业务执行链路（任务 / 训练 / 推理）**：

![业务执行链路架构图](docs/architecture.svg)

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

### 阶段 C：Mini Inference Platform（LLM 推理平台）

**vLLM 真实推理服务**：`deployments/docker-compose.yml` 提供 `vllm` 服务（`profiles: ["llm"]`，
`gpus: all`，固定 IP `172.19.0.102:8000`），默认以 `Qwen/Qwen2.5-0.5B-Instruct` 起 OpenAI 兼容 API
（`--served-model-name qwen2.5-0.5b`、`--dtype float16`、`--enable-prefix-caching`、`--max-model-len 2048`；
6GB 显存可跑，可替换为 7B AWQ 或双卡 TP=2 的 14B 模型）。vLLM 原生 `/metrics` 暴露
`vllm:gpu_cache_usage_perc`、`vllm:num_requests_running/waiting` 等指标，由 Prometheus 直接抓取。

**InferenceService CRD + Controller**（`serving.compute.io/v1alpha1`，`deployments/inferenceservice-crd.yaml`）：
- `backend=k8s`：Controller 渲染 **Deployment**（readiness/liveness 探针、RollingUpdate maxUnavailable=0/maxSurge=1、
  模板 hash 驱动滚动更新）+ **Service**（NodePort 便于宿主机网关访问 / ClusterIP 集群内访问），
  模型版本/镜像/参数变更触发滚动更新，Pod 故障由 Deployment 自动恢复。
- `backend=external`：纳管宿主机 GPU 上的真实 vLLM 端点，健康探测并同步状态（平台无需 GPU 节点即可声明式路由）。
- **自定义弹性伸缩**（`spec.autoscaling`）：Controller 结合网关侧 p95 延迟、入口并发、空闲时间，以及推理引擎
  `/metrics` 的 `vllm:gpu_cache_usage_perc`（KV Cache / 显存信号）在 `minReplicas..maxReplicas` 区间扩缩容并带冷却期，
  日志与 CRD status 记录 `lastScaleReason`。

**OpenAI 兼容推理网关**（`internal/gateway`，挂载在平台服务 `/v1/chat/completions`、`/v1/models`）：
- 统一 API Key 鉴权（`Authorization: Bearer sk-...` 或 `X-API-Key`，配置 `gateway.apiKeys`）；
- 按请求 `model` 字段路由到对应 InferenceService，多模型统一 API；
- 单模型并发上限与有界排队（超时返回 429，队列深度指标）；SSE 流式透传与客户端断开取消；
- 逐请求采集 **TTFT、TPOT、端到端延迟、prompt/completion token 吞吐、错误率** 到 Prometheus，
  并异步写入 `inference_request_log`（可通过 `/api/v1/inference/requests` 查询）。

**生产化升级（多厂商推理网关与治理）**：
- **多厂商 Provider Registry 与模型目录**（`internal/provider`）：统一接入百炼 DashScope、火山方舟 Ark、OpenAI 兼容、
  本地 vLLM 与 Mock 上游；密钥仅从环境变量读取（`DASHSCOPE_API_KEY` / `ARK_API_KEY`），`ProviderInfos` 脱敏返回；
  模型别名可绑定多厂商路由（顺序即 fallback 顺序，`canary` + `weight` 灰度加权），支持 `X-Provider` 强选与
  `X-Canary: true` 强制命中灰度；上游失败自动重试（仅首字节前）+ 熔断（closed/open/half-open）+ 主备降级，
  响应头回写 `X-Provider` / `X-Model-Version` / `X-Canary`。
- **多租户安全与配额**：API Key 表仅存 SHA-256 哈希，支持项目、模型白名单、RPM/TPM/Token 预算与过期时间，
  缓存 + 吊销即时失效；配额为 **Redis Lua 原子计数**（多副本一致计数，Redis 故障降级内存 fail-open）；
  认证限流同样 Redis 原子固定窗口降级内存；网关提供 `/healthz`、`/readyz`。
- **可观测与成本治理**：请求日志/台账记录 provider、模型版本、API Key、项目、Canary、缓存 token 与估算成本；
  新增 provider/version 维度指标（请求、延迟、token、成本、fallback、熔断状态、缓存命中）；
  `GET /api/v1/inference/usage` 查询 Token 成本台账，`GET /api/v1/llm/providers|models` 查询厂商与模型目录。
- **灰度自动门禁与发布闭环**：Canary 窗口错误率/平均延迟超阈值自动回滚（权重归零 + 冷却期 + 审计），支持手动 Reset；
  `InferenceService` 记录 `modelVersionRef` / `sourceRunId` 并保存上一可用版本快照，提供 `release` / `rollback` 与
  MLflow Registered Model 版本一键部署（`POST /api/v1/models/:name/versions/:version/deploy`）及血缘查询；
  `POST /api/v1/inference/evaluations` 通过真实路由执行 Golden Set 评测（质量/延迟/成本 + 门禁判定，结果写评测表与 MLflow）。

**监控大盘**：Grafana `compute-platform.json` 新增 7 个阶段 C 面板（请求 QPS/错误、token 吞吐、TTFT/TPOT P95、
端到端延迟 P95/P99、网关并发与排队、服务副本数 ready/current、vLLM KV Cache 与引擎队列）。

> 本地说明：本机 WSL 中宿主机无法直连 Docker 网桥 IP（compose 静态 IP / kind NodePort），因此真实 vLLM 部署在
> compose 网络内由平台容器/网关通过 `172.19.0.102:8000` 访问；kind 内推理服务由接入 `kind` + `deployments_default`
> 双网络的平台服务容器（Controller 与网关同进程）访问 NodePort。生产集群中直接用集群内 Service DNS 即可。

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
| 部署 | Docker Compose（本地）· 60 服务器 docker-compose.prod.yml（生产单机）· Helm Chart（集群） |
| CI/CD | GitHub Actions（lint → 测试 → 构建 → 镜像 → 60 服务器 self-hosted runner 部署：本机 rsync + 迁移 + compose + 监控重建 + 健康检查；tag 触发多架构镜像 + Helm Chart 发布） |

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

> 说明：`deployments/docker-compose.yml` 是本地开发用 all-in-one 单进程编排（`server` 监听 8080）；生产 10 角色微服务编排使用 `deployments/docker-compose.prod.yml`，统一入口为 BFF `8088`，详见「60 服务器生产部署」。

### 阶段 B 北极星路径（5 分钟跑通主闭环）

主路径不暴露底层基础设施参数，按产品界面 5 步完成：

1. **上传数据**：「数据集」上传 JSONL/CSV，平台解析 Schema/坏行并计算 SHA-256，生成不可变版本 `vN`；
2. **发起训练**：「训练作业」直接下拉选择「数据集 + 版本」，后端自动解析对象路径注入容器环境变量（无需填写 bucket/key）；默认镜像 `mini-ml-trainer:cpu`，GPU 训练请选 `mini-ml-trainer:gpu`；
3. **对比实验**：「模型版本」查看消融组对比与指标差异（指标来自 MLflow）；
4. **一键部署推理**：从已注册模型版本部署推理服务；
5. **API 调用**：创建 API Key，经 OpenAI 兼容网关调用并在「调用与用量」核对统计。

```bash
# 训练提交示例：只需 datasetId + datasetVersion，对象路径/校验和由平台解析
curl -X POST http://localhost:8080/api/v1/training-jobs -H 'Content-Type: application/json' -d '{
  "id": "train-single-001", "workers": 1, "experimentName": "ml-platform",
  "modelName": "synthetic-digits-clf", "image": "mini-ml-trainer:cpu",
  "datasetId": "ds-demo", "datasetVersion": "v1",
  "config": "epochs: 2\nbatch_size: 64\nlr: 0.01\nhidden: 64\n"
}'
```

<details>
<summary>运维 / 本地开发：训练镜像构建与底层基础设施（普通用户无需阅读）</summary>

```bash
# 1) 启动基础设施：MinIO（固定 IP .100）+ MLflow（固定 IP .101）+ PG backend
#    注意：Compose 内 server 容器无 kubeconfig，训练下发需在宿主机带 kubeconfig 启动
docker compose -f deployments/docker-compose.yml up -d postgres redis minio minio-init mlflow-db-init mlflow prometheus grafana

# 2) 构建 CPU / GPU 训练镜像并按需加载进 kind
docker build -t mini-ml-trainer:cpu -f training/Dockerfile training/
docker build -t mini-ml-trainer:gpu -f training/Dockerfile.gpu training/
kind load docker-image mini-ml-trainer:cpu --name mini-compute
# 需要 GPU 训练时再加载 mini-ml-trainer:gpu
kubectl apply -f deployments/trainingjob-crd.yaml

# 3) 让 kind 节点接入 compose 网络（训练 Pod 通过节点路由访问 MinIO/MLflow 静态 IP）
docker network connect deployments_default mini-compute-control-plane

# 4) 带 kubeconfig 启动平台服务（MLflow 默认 localhost:5000，Pod 访问 172.19.0.101:5000）
KUBECONFIG=~/.kube/config SIMULATE=false go run ./services/server
```

底层兼容说明（保留作为底层能力，不属于用户主路径）：

- 训练 Pod 仍会注入 `SM_CHANNEL_TRAIN` / `SM_MODEL_DIR` / `AIP_*` 等 SageMaker/Vertex AI 兼容环境变量，以及 `MLFLOW_*` / `MINIO_*` 服务地址；平台选择数据集后额外注入 `DATASET_ID`、`DATASET_VERSION`、`DATASET_BUCKET`、`DATASET_KEY`、`DATASET_SHA256`、`DATASET_S3_URI`。
- `training/config.example.yaml` 是平台表单生成的用户配置示例，仅保留算法超参与默认路径；对象存储 bucket/key 由平台内部注入，无需手填。
- 训练容器内 `train.py` 仍兼容 `.npz`（`x_train/y_train/x_val/y_val`）与带 `label/target/y/class` 列的 JSONL/CSV 数据集。

</details>

<details>
<summary>提交单卡 / DDP 训练、续训与重试示例</summary>

```bash
# 单卡训练：从已上传的数据集版本启动（对象路径/校验和由平台解析注入），自动记录 MLflow 并注册模型版本
curl -X POST http://localhost:8080/api/v1/training-jobs -H 'Content-Type: application/json' -d '{
  "id": "train-single-002", "workers": 1, "experimentName": "ml-platform",
  "modelName": "synthetic-digits-clf", "submitter": "alice",
  "image": "mini-ml-trainer:cpu", "datasetId": "ds-demo", "datasetVersion": "v1",
  "config": "epochs: 2\nbatch_size: 64\nlr: 0.01\nhidden: 64\n"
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

### 阶段 C 推理平台（vLLM + 网关 + InferenceService + 监控）

```bash
# 1) 启动真实 vLLM（GPU 宿主机 / WSL，首次会从 hf-mirror 下载 Qwen2.5-0.5B-Instruct）
docker compose -f deployments/docker-compose.yml --profile llm up -d vllm
# 等待健康检查通过；可直接验证 OpenAI 兼容 API 与流式输出
curl -s http://localhost:8001/v1/models
curl -N http://localhost:8001/v1/chat/completions -H 'Content-Type: application/json' \
  -d '{"model":"qwen2.5-0.5b","stream":true,"messages":[{"role":"user","content":"你好"}]}'

# 2) 声明式纳管外部 vLLM（平台服务需带 kubeconfig 以运行 Inference Controller；
#    本地 WSL 可让平台服务容器同时接入 kind 与 deployments_default 双网络）
curl -X POST http://localhost:8080/api/v1/inference-services -H 'Content-Type: application/json' -d '{
  "id":"qwen-vllm","modelName":"qwen2.5-0.5b","engine":"vllm","backend":"external",
  "endpoint":"http://172.19.0.102:8000","healthPath":"/health","maxConcurrency":4,"submitter":"alice"
}'

# 3) 提交 kind 内自定义弹性伸缩推理服务（mock OpenAI 兼容后端，验证滚动更新/扩缩容）
docker build -q -t mini-mock-llm:latest -f inference/Dockerfile.mock inference/
kind load docker-image mini-mock-llm:latest --name mini-compute
curl -X POST http://localhost:8080/api/v1/inference-services -H 'Content-Type: application/json' -d '{
  "id":"mock-llm","modelName":"mock-qwen","engine":"mock","backend":"k8s","image":"mini-mock-llm:latest",
  "replicas":1,"minReplicas":1,"maxReplicas":3,"serviceType":"NodePort","nodePort":30081,"maxConcurrency":4,
  "env":{"TOKEN_DELAY_MS":"50","MAX_TOKENS":"8","MODEL_VERSION":"v1"},
  "autoscaling":{"enabled":true,"targetLatencyMs":80,"targetGpuCacheUsage":0.8,"scaleUpCooldownSeconds":4,"scaleDownAfterSeconds":12}
}'

# 4) 通过统一网关调用（API Key 鉴权 + 模型路由 + SSE 流式；TTFT/TPOT 自动入指标与请求日志）
curl -s -H 'Authorization: Bearer sk-mini-inference-dev' http://localhost:8080/v1/models
curl -N http://localhost:8080/v1/chat/completions \
  -H 'Authorization: Bearer sk-mini-inference-dev' -H 'Content-Type: application/json' \
  -d '{"model":"mock-qwen","stream":true,"messages":[{"role":"user","content":"hi"}]}'
curl -s http://localhost:8080/api/v1/inference/stats
curl -s 'http://localhost:8080/api/v1/inference/requests?model=mock-qwen&limit=5'

# 5) 滚动更新（PUT 改版本触发 Deployment RollingUpdate）与手动扩缩容
curl -X PUT http://localhost:8080/api/v1/inference-services/mock-llm -H 'Content-Type: application/json' \
  -d '{"modelVersion":"v2","env":{"MODEL_VERSION":"v2","TOKEN_DELAY_MS":"50","MAX_TOKENS":"8"}}'
curl -X POST http://localhost:8080/api/v1/inference-services/mock-llm/scale -H 'Content-Type: application/json' \
  -d '{"replicas":2}'
```

### 本地开发

**后端**（Go 1.26，vendor 模式，无需网络即可编译）：

```bash
make test-unit        # 单元测试（-race，cmd + internal 全量）
make test-integration # 集成测试（需 TEST_PG_DSN，未设置自动 SKIP）
make lint-go         # gofmt + go vet 门禁
make arch-check       # 架构分层依赖 + 循环依赖 + 重复代码阈值
make build            # 前端构建（供 go:embed）+ Go 二进制（CGO_ENABLED=0 静态）
go run -tags embed_web ./services/server   # all-in-one 单进程（默认 role=all，8080；需先 npm run build 生成 web/dist）
go run -tags embed_web ./services/bff      # 微服务模式统一入口（默认 8088；上游地址由 IDENTITY_URL/TASK_URL/... 配置）
go build ./services/...                    # 构建全部角色（server/bff 默认不内嵌 Web UI；需要 UI 时追加 -tags embed_web）
```

**数据库迁移**（迁移 SQL 随二进制 `//go:embed` 内嵌，幂等可重复执行）：

```bash
go run ./services/server -migrate            # 执行全部迁移（Helm hook Job 同款入口）
go run ./services/server -bootstrap-admin <用户名>   # 一次性创建管理员（密码读 BOOTSTRAP_ADMIN_PASSWORD env，未设则生成一次性密码）
```

**前端**（Vue 3 + Vite 6 + TS，产物 `dist/` 由 `go:embed` 内嵌进二进制）：

```bash
cd web
npm install
npm run dev      # 开发服务器（代理 /api/v1 与 /web 到后端）
npm run build    # 产物输出至 dist/，随后随 Go 二进制内嵌
npm test         # vitest 单测
```

启动后浏览器访问 **http://localhost:8080/web**（all-in-one 单进程）或 **http://localhost:8088/web**（BFF 微服务模式）即可打开 Web UI 控制台（前端已 go:embed 内嵌进二进制，无需额外部署）。
开发模式可用 `npm run dev`（vite dev server，代理 `/api/v1` 与 `/web`）。`make build` 目前只产出 `bin/server`（all 兼容，已带 `-tags embed_web`），构建全部角色请用 `go build ./services/...` 或直接构建镜像；Web UI 只嵌入 `bff` / `server` 两个角色（`embed_web` 构建标签），其余 9 个服务构建不依赖 `web/dist`。

> **当前开发机实际情况**：后端在 WSL Ubuntu 用 Go 1.26 + `vendor/` 开发与测试；Windows 侧 Node 22（CI 使用 Node 24，可在 Windows 侧执行 `npm test` / `npm run build`）；本机 Docker Desktop 未启用 WSL integration 且未启动，因此本地不跑完整 Compose 栈，容器/数据库/监控联调统一在 60 服务器执行。Playwright E2E 不写死内网地址：`E2E_BASE_URL=http://<prod-host>:8088 npm run test:e2e`（默认 `http://localhost:8088`）。

**配置**：`configs/config.yml` 为默认值，优先级 **环境变量 > config.yml > 默认值**（viper 表驱动绑定 70+ 项 env，如 `DB_HOST`、`REDIS_ADDR`、`AUTH_SECRET`、`MINIO_ENDPOINT` 等，`config.EffectiveLines()` 启动回显关键开关生效值）。生产环境启动防呆：弱口令 / 匿名网关 / 模拟调度直接拒绝启动。

### 60 服务器生产部署

生产单机部署在 **60 服务器**，编排文件 `deployments/docker-compose.prod.yml`，采用 **BFF 统一入口 + 9 个角色服务** 形态：10 个平台容器分别使用独立镜像 `mini-compute-platform/<role>:latest`（由 `services/<role>/Dockerfile` 单独构建），分别运行 `bff/identity/task/training/modelasset/inference/ide/governance/gateway/worker`。平台统一入口为 **8088**（BFF 同时提供 Web UI 与 API 反向代理），各领域服务另映射 8081–8090 便于内网 IP+端口直连和健康检查。部署根目录为 **`/home/<deploy-user>/goproject`**（不要把仓库同步到 `~/goproject/deployments`，否则会形成 `deployments/deployments` 嵌套旧副本）。`.env` 位于部署根下的 `deployments/.env`（权限 600）；Compose 命令统一显式传入 `--env-file deployments/.env`，避免依赖不同 Compose 版本的默认 `.env` 加载位置。生产环境变量必须显式提供，缺失时 compose 直接报错：

```bash
# deployments/.env 必需环境变量（示例，chmod 600；模板见 deployments/.env.example）
POSTGRES_PASSWORD=<强口令>
DB_APP_PASSWORD=<应用账号 ml_app 强口令，至少 16 位；scripts/ensure_deploy_env.sh 可自动补齐>
# 可选：DB_SCHEMA=public（默认；新环境可设为独立 schema 如 ml_platform）
AUTH_SECRET=<长随机串>
GATEWAY_API_KEYS=<网关 API Key>
MINIO_ROOT_USER=<MinIO 用户>
MINIO_ROOT_PASSWORD=<MinIO 口令>
GRAFANA_ADMIN_USER=<Grafana 用户>
GRAFANA_ADMIN_PASSWORD=<Grafana 口令>
OBSERVABILITY_METRICS_TOKEN=<随机长串，Prometheus 抓取 /metrics 用>
# 可选：vLLM 模型目录（--profile llm 时使用）；云端 Provider Key 按需填写
VLLM_MODEL_DIR=/home/<deploy-user>/vLLM-Qwen/models
DASHSCOPE_API_KEY=
ARK_API_KEY=
```

手动部署 / 迁移（统一使用 `--env-file deployments/.env`；每个服务使用独立 Dockerfile 与独立镜像标签，可单独构建/升级某个服务）：

```bash
cd /home/<deploy-user>/goproject
# 如从旧单进程部署迁移，先清理旧 compute-server 容器释放 8088 端口
docker rm -f compute-server 2>/dev/null || true
bash scripts/ensure_deploy_env.sh deployments/.env          # 幂等生成 DB_APP_PASSWORD
bash scripts/gen_grpc_mtls_certs.sh deployments/certs       # 生成服务间 gRPC mTLS 证书（目录不入库）
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --wait postgres redis
bash scripts/setup_db_app_role.sh                           # 创建最小权限应用角色 ml_app（仅 DML，无 DDL）
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml build \
  bff identity task training modelasset inference ide governance gateway worker
# 迁移/DDL 用 postgres 管理员账号执行；应用容器默认用 ml_app
PG_PASSWORD=$(grep -E '^POSTGRES_PASSWORD=' deployments/.env | tail -n 1 | cut -d= -f2- | tr -d '\r')
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml run --rm --no-deps \
  -e DB_USER=postgres -e DB_PASSWORD="$PG_PASSWORD" bff -migrate=all
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --remove-orphans --force-recreate \
  bff identity task training modelasset inference ide governance gateway worker
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --force-recreate prometheus alertmanager grafana mlflow minio
```

> 角色说明：`bff` 不访问数据库，只负责静态资源与 `/api/v1/**`、`/v1`、`/v2` 反向代理；7 个领域服务与 `gateway` 监听容器内 8080（分别映射宿主机 8081–8089）；`worker` 仅暴露 8090 健康端口。所有领域服务仍校验 JWT/RBAC，绕过 BFF 直连领域端口也不会绕过鉴权。服务间 gRPC 生产强制 mTLS（`/etc/grpc-tls` 挂载 server/client 证书 + CA，`GRPC_TLS_ENABLED=true`）；PostgreSQL 应用容器使用 `ml_app`（仅 DML）而迁移使用 `postgres`，并可用 `DB_SCHEMA` 切换表所在 schema。

**生产直连地址**（60 服务器 Tailscale 地址 + 端口，无需 SSH 隧道）：

| 服务 | 直连地址 | 说明 |
|---|---|---|
| 平台 Web / API（BFF） | http://100.74.90.37:8088/web/ | 平台账号登录，API 同端口 `/api/v1`、`/v1`、`/v2` |
| identity | http://100.74.90.37:8081/healthz | 认证、用户、角色、权限 |
| task | http://100.74.90.37:8082/healthz | 任务、Cron、模板、集群、统计、表单选项、快速开始 |
| training | http://100.74.90.37:8091/healthz | 训练作业、流水线（8083 被 60 宿主其他服务占用，改用 8091） |
| modelasset | http://100.74.90.37:8084/healthz | 数据集、实验、Run、模型版本、导出 |
| inference | http://100.74.90.37:8085/healthz | 推理服务、部署、LLM、评测转发（除 evaluations） |
| ide | http://100.74.90.37:8086/healthz | 工作空间、仓库、IDE、AI 辅助与 AI Provider |
| governance | http://100.74.90.37:8087/healthz | 项目、审计、看板、收藏、Webhook 模板、推理评测 |
| gateway | http://100.74.90.37:8089/healthz | OpenAI 兼容 `/v1`、Triton `/v2` |
| worker | http://100.74.90.37:8090/healthz | 后台循环与 K8s Controller 健康端口 |
| Grafana | http://100.74.90.37:3000/ | `GRAFANA_ADMIN_USER / GRAFANA_ADMIN_PASSWORD` 登录，匿名关闭 |
| Prometheus | http://100.74.90.37:9090/ | 指标查询与告警规则，无独立登录（仅限可信内网） |
| Alertmanager | http://100.74.90.37:9093/ | 告警路由与静默，无独立登录（仅限可信内网） |
| MLflow | http://100.74.90.37:5000/ | 实验/Run 与模型注册，无独立登录（仅限可信内网） |
| MinIO Console | http://100.74.90.37:9001/ | `MINIO_ROOT_USER / MINIO_ROOT_PASSWORD` 登录 |

**部署栈**（平台角色端口 8081–8090 与 Grafana 3000、Prometheus 9090、Alertmanager 9093、MLflow 5000、MinIO Console 9001 绑定宿主机 `0.0.0.0`，内网可直连；PostgreSQL 5432、Redis 6379、MinIO S3 API 9000、vLLM 8001 仅绑定 `127.0.0.1`，不对外暴露）：

| 服务 | 宿主机端口 | 说明 |
|---|---:|---|
| compute-bff | 8088 | BFF 统一入口：内嵌 Web UI + API 反向代理，不访问 DB |
| compute-identity | 8081 | 身份/RBAC 领域服务（APP_ENV=production，拒绝模拟调度） |
| compute-task | 8082 | 任务调度领域服务 |
| compute-training | 8091 | 训练作业与流水线领域服务（避开被占用的 8083） |
| compute-modelasset | 8084 | 模型/数据集/实验资产领域服务 |
| compute-inference | 8085 | 推理控制面领域服务 |
| compute-ide | 8086 | IDE/仓库/AI 辅助服务 |
| compute-governance | 8087 | 项目/审计/看板/推理评测治理服务 |
| compute-gateway | 8089 | OpenAI 兼容推理网关（`/v1`、`/v2`） |
| compute-worker | 8090 | 后台 worker 与 K8s Controller（仅健康端口） |
| compute-pg (postgres:17) | 5432（仅本机） | 状态机 + 事件审计 + 各领域表，命名卷 `pgdata` 持久化 |
| compute-redis (redis:7) | 6379（仅本机） | 队列 / 限流 / 配额原子计数 / 终态缓存 |
| mlflow-server | 5000 | MLflow Tracking（PG backend + MinIO artifact），独立 `mlflow` 库由 `mlflow-db-init` 幂等创建；内网直连 `http://100.74.90.37:5000` |
| mlflow-minio | 9000（仅本机）/ 9001（内网） | 对象存储：datasets / checkpoints / models / mlflow 四 bucket（bucket 由宿主机 `mc` 预创建）；Console 直连 `http://100.74.90.37:9001` |
| compute-prometheus | 9090 | 指标抓取（`prometheus.prod.yml` 抓取 bff:8088 与 8 个服务 :8080，15d 保留；Bearer 读取 `deployments/.prometheus_metrics_token`）；内网直连 `http://100.74.90.37:9090` |
| compute-alertmanager | 9093 | 告警路由（`alerting-rules.yml` 规则挂载）；内网直连 `http://100.74.90.37:9093` |
| compute-grafana | 3000 | 大盘自动导入（provisioning），匿名关闭；内网直连 `http://100.74.90.37:3000` |

**GPU 推理（vLLM，本地 qwen-7b）**：60 服务器未装 nvidia-container-toolkit（CDI 不可用），vLLM 走设备透传 + 宿主驱动库挂载；模型目录 `/home/<deploy-user>/vLLM-Qwen/models` 只读挂载（由 `.env` 的 `VLLM_MODEL_DIR` 配置）。GPU 与同机其他 GPU 进程共享，`--gpu-memory-utilization 0.72` + `--enforce-eager` 规避显存挤占。模型下载较重，按需启动：

```bash
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml --profile llm up -d
curl -sf http://127.0.0.1:8001/v1/models   # 期望返回 qwen-7b
```

平台侧 `configs/config.yml` 推理 provider 默认走 60 服务器本地 vLLM（OpenAI 兼容，模型别名 `qwen-7b`），免费 AI 辅助默认模型即它。vLLM 是可选 `llm` profile，不随核心栈启动；未启动时 Prometheus 的 `vllm:8000` target down / `AIAssistVLLMDown` 告警属于预期状态，按需启动后自动恢复。

**CI/CD（方案 A：60 服务器 self-hosted runner）**：

GitHub 托管的 `ubuntu-latest` runner 无法访问内网 `<prod-host>`；deploy job 改为在 60 服务器本机的 **self-hosted runner** 上执行。由于 60 访问 `github.com` / `codeload.github.com` 不稳定，deploy job 不使用 `actions/checkout`，而是通过可达的 `api.github.com` tarball 接口拉取当前 commit 源码快照（带 5 次重试和 180s 超时）。

一次性注册（在 60 服务器上以部署用户 `<deploy-user>` 操作）：

1. 确认 60 已安装 `docker`、`docker compose` v2、`rsync`、`curl`，且 `<deploy-user>` 在 `docker` 组（`groups <deploy-user>` 应包含 docker；如新加入需重新登录/重启 runner）。
2. 打开 GitHub 仓库 **Settings → Actions → Runners → New self-hosted runner**，选择 Linux / x64，按页面提示下载并解压 runner 到 `/home/<deploy-user>/actions-runner`。
3. 使用页面生成的 registration token 注册（token 有时效，不要写入仓库）：
   ```bash
   cd /home/<deploy-user>/actions-runner
   ./config.sh --url https://github.com/chyl00/goml --token <RUNNER_TOKEN> \
     --name t640-deploy-60 --labels ml-platform-deploy --work _work
   sudo ./svc.sh install <deploy-user>
   sudo ./svc.sh start
   ```
   workflow 通过 labels `[self-hosted, linux, x64, ml-platform-deploy]` 精确匹配该 runner。
4. GitHub 仓库 **Settings → Secrets and variables → Actions → Variables** 配置：
   - `DEPLOY_PATH`（可选）：60 上的仓库根目录，例如 `/home/<deploy-user>/goproject`；未配置时 deploy job 默认使用 runner 用户主目录下的 `goproject`（`$HOME/goproject`）。不能是旧嵌套路径 `.../deployments`。
   - `DEPLOY_HEALTH_URL`（可选，默认 `http://127.0.0.1:8088`）。
   - 原 `DEPLOY_HOST`、`DEPLOY_USER`、`SSH_PRIVATE_KEY`、`SSH_KNOWN_HOSTS` 仅旧远程 SSH 部署用，方案 A 下 deploy job 不再读取。
5. 若从旧布局迁移：把旧嵌套位置的 `.env` 复制到规范位置并补充指标 token（当前 60 已于 2026-12-28 完成迁移，规范路径已就绪）：
   ```bash
   cp -a /home/<deploy-user>/goproject/deployments/deployments/.env /home/<deploy-user>/goproject/deployments/.env
   chmod 600 /home/<deploy-user>/goproject/deployments/.env
   # 在 .env 中加入 OBSERVABILITY_METRICS_TOKEN=<随机长串>
   # 如启用 vLLM profile，再加入 VLLM_MODEL_DIR=/home/<deploy-user>/vLLM-Qwen/models
   ```
   迁移完成后，旧嵌套目录 `/home/<deploy-user>/goproject/deployments/deployments` 与旧代码副本应删除，避免两份代码/两份 `.env` 同时存在。

`deploy` job 实际执行流程（`main` 分支 push 自动触发）：

1. **Fetch source snapshot**：通过 `https://api.github.com/repos/<owner>/<repo>/tarball/<sha>` 下载并解压当前提交源码（失败重试，避免 `actions/checkout` 卡死）；
2. **Validate + Sync**：校验本机 `docker`、`docker compose v2`、`rsync` 及 `DEPLOY_PATH`（拒绝以 `/deployments` 结尾的旧嵌套路径）；将源码 rsync 到 `$DEPLOY_PATH`（`--delete` 清理陈旧文件；排除 `.env`、`deployments/.prometheus_metrics_token`、`docs/`、`inference/`、`training/`、`bin/` 等）；
3. **准备部署凭据、TLS 与指标 token**：`scripts/ensure_deploy_env.sh` 幂等生成 `DB_APP_PASSWORD`；`scripts/gen_grpc_mtls_certs.sh deployments/certs` 生成/复用 gRPC mTLS 证书（rsync 排除证书目录）；从 `.env` 的 `OBSERVABILITY_METRICS_TOKEN` 生成 `deployments/.prometheus_metrics_token`（权限 644，仅本机 Prometheus 容器可读）；为空时给出 warning，`/metrics` 按 fail-closed 保持 403；
4. **构建镜像 + 迁移**：`up -d --wait postgres redis` → `scripts/setup_db_app_role.sh` 创建/授权最小权限角色 `ml_app` → `build bff identity task training modelasset inference ide governance gateway worker`（按角色分别构建独立镜像）→ 用 `-e DB_USER=postgres -e DB_PASSWORD="$PG_PASSWORD"` 执行 `run --rm --no-deps bff -migrate=all`（DDL 仅管理员执行）；
5. **重建 10 个平台容器 + 可观测栈**：清理旧 `compute-server` 后 `up -d --remove-orphans --force-recreate bff identity task training modelasset inference ide governance gateway worker`，再 `up -d --force-recreate prometheus alertmanager grafana mlflow minio`；
6. **健康检查**：轮询 BFF `http://127.0.0.1:8088/healthz`、`/web/` 与 `/readyz`（下游 gRPC health，30 次 × 2s）；各领域服务另有 `/healthz` 可单独检查（如 `curl http://100.74.90.37:8081/healthz`）。

注意：手动部署时也需要先生成指标 token 文件，否则 Prometheus 无法读取 `credentials_file`：

```bash
cd /home/<deploy-user>/goproject
printf '%s' "$OBSERVABILITY_METRICS_TOKEN" > deployments/.prometheus_metrics_token
chmod 644 deployments/.prometheus_metrics_token
```

**发布标签（Release，tag 触发）**：`git tag v0.2.0 && git push origin v0.2.0` → [release.yml](.github/workflows/release.yml) 按 11 个角色构建多架构镜像（amd64/arm64）推 GHCR（`mini-compute-platform/<role>`）+ 打包 Helm Chart 推 OCI 仓库 + GitHub Release 附件。

```bash
helm upgrade --install mcp helm/ -n compute --create-namespace
```

---

## 📡 API 一览

> 生产环境统一通过 BFF `http://<host>:8088` 访问（`/api/v1/**`、`/v1/**`、`/v2/**` 会按 `internal/routing.ClassifyPath` 转发到对应领域服务，鉴权与 RBAC 不变）；本地 all-in-one 模式默认端口为 `8080`，两者 API 路径一致。

鉴权：`POST /api/v1/auth/login`（用户名/密码 → JWT），业务路由需 `Authorization: Bearer <token>`。

| 方法 | 路径 | 所需权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/tasks` | tasks:write | 幂等提交通用任务（任意容器镜像 + 启动参数/环境变量/资源规格，不绑定数据集或模型） |
| GET | `/api/v1/tasks` | tasks:view/dashboard:view | 分页列表（phase / limit / offset / labels 过滤） |
| GET | `/api/v1/tasks/:id` | tasks:view | 任务详情（当前 phase + spec 快照） |
| POST | `/api/v1/tasks/:id/cancel` | tasks:write | 幂等取消（终态任务重复取消无副作用） |
| GET | `/api/v1/tasks/:id/logs` | tasks:view | SSE 流式查看 Pod 日志 |
| GET | `/api/v1/tasks/:id/dag` | tasks:view | 任务依赖 DAG 图 |
| GET | `/api/v1/stats` | dashboard:view | 各 phase 计数 + 并发分组占用 |
| POST/GET/DELETE | `/api/v1/cron` | tasks:write / tasks:view | Cron 定时任务（到点自动创建任务） |
| POST/GET/DELETE | `/api/v1/templates` | tasks:write / tasks:view | 任务模板（可复用 spec 预设） |
| GET | `/api/v1/audit` | audit:view | 审计日志（对标 CloudTrail） |
| POST/GET/DELETE | `/api/v1/clusters` | clusters:manage / clusters:view | 多集群注册（K8s Federation 入口） |
| **阶段 B** | | | |
| POST | `/api/v1/training-jobs` | training:write | 幂等提交单卡/DDP 训练任务（MLflow 实验/Run 自动预创建） |
| GET | `/api/v1/training-jobs` | training:view/dashboard:view | 训练任务列表（phase / limit / offset） |
| GET | `/api/v1/training-jobs/:id` | training:view | 训练任务详情（phase/attempt/checkpointS3Uri/modelVersion） |
| POST | `/api/v1/training-jobs/:id/cancel` | training:write | 取消训练（清理 worker Job/Service/ConfigMap/CRD） |
| POST | `/api/v1/training-jobs/:id/retry` | training:write | 手动重试失败任务（复用 MLflow Run 与 Checkpoint） |
| GET | `/api/v1/training-jobs/:id/logs?rank=0` | training:view | SSE 流式查看指定 worker 训练日志 |
| GET | `/api/v1/experiments` | experiments:view | 列出 MLflow 实验 |
| GET | `/api/v1/experiments/:id/runs` | experiments:view | 实验下 Run 列表（参数+指标） |
| GET | `/api/v1/experiments/:id/compare?runIds=a,b` | experiments:view | 实验对比（不传 runIds 默认最近 20 个 Run） |
| GET | `/api/v1/runs/:runId` | experiments:view | Run 详情 + 指标历史曲线 |
| POST | `/api/v1/models/register` | models:write | 从 Run 产物注册模型版本（Model Registry） |
| GET | `/api/v1/models` | models:view | 注册模型列表（含最新版本） |
| GET | `/api/v1/models/:name/versions` | models:view | 模型版本查询（可按 stage 过滤） |
| POST | `/api/v1/models/:name/versions/:version/stage` | models:admin | 模型版本生命周期流转（Staging/Production/Archived） |
| POST | `/api/v1/pipelines` | pipelines:write | 幂等提交训练流水线（数据准备→训练→评估→注册） |
| GET | `/api/v1/pipelines` | pipelines:view | 流水线列表（limit / offset） |
| GET | `/api/v1/pipelines/:id` | pipelines:view | 流水线详情 + 步骤时间线（steps） |
| POST | `/api/v1/pipelines/:id/retry` | pipelines:write | 重试失败流水线（整体重跑并递增 attempt） |
| POST | `/api/v1/inference-services` | inference:write | 幂等提交推理服务（InferenceService CRD） |
| GET | `/api/v1/inference-services` | inference:view | 推理服务列表（phase / limit / offset） |
| GET | `/api/v1/inference-services/:id` | inference:view | 推理服务详情（phase/endpoint/副本/节点） |
| PUT | `/api/v1/inference-services/:id` | inference:write | 更新部署配置/模型版本（触发滚动更新） |
| DELETE | `/api/v1/inference-services/:id` | inference:admin | 删除推理服务（CRD + Deployment/Service + PG） |
| POST | `/api/v1/inference-services/:id/scale` | inference:write | 手动扩缩容 |
| GET | `/api/v1/inference/stats` | inference:view/playground:view/gateway:view | 网关流量统计（p95 延迟/TTFT/TPOT/并发/队列/token） |
| GET | `/api/v1/inference/requests` | inference:view | 推理请求日志（provider/版本/API Key/项目/Canary/TTFT/TPOT/token/成本/状态） |
| GET | `/api/v1/llm/providers` | gateway:view/inference:view/playground:view | 多厂商 Provider 目录（脱敏 HasKey/Healthy/绑定模型） |
| GET | `/api/v1/llm/models` | gateway:view/inference:view/playground:view/dashboard:view | 模型目录（能力/上下文/本地与云绑定/Canary） |
| POST | `/api/v1/inference/api-keys` | apikeys:write | 创建推理 API Key（仅创建时返回一次明文，存哈希 + 项目/白名单/配额） |
| GET | `/api/v1/inference/api-keys` | apikeys:view | API Key 列表（不返回哈希/明文） |
| DELETE | `/api/v1/inference/api-keys/:id` | apikeys:admin | 吊销 API Key（缓存即时失效） |
| GET | `/api/v1/inference/usage` | gateway:view | Token/成本台账（model/project/limit 过滤） |
| POST | `/api/v1/inference/evaluations` | gateway:write | 提交异步评测任务（Golden Set + 质量/延迟门禁） |
| GET | `/api/v1/inference/evaluations` | gateway:view | 评测列表 |
| GET | `/api/v1/inference/evaluations/:id` | gateway:view | 评测结果与门禁判定 |
| GET | `/api/v1/inference-services/:id/lineage` | inference:view | 推理服务 ↔ MLflow Run/Registered Model 血缘 |
| POST | `/api/v1/inference-services/:id/release` | inference:write | 发布版本/镜像（保存上一可用版本快照 + 审计） |
| POST | `/api/v1/inference-services/:id/rollback` | inference:write | 一键回滚上一可用版本（同步 CRD + 网关缓存） |
| POST | `/api/v1/models/:name/versions/:version/deploy` | models:write | 从 MLflow 模型版本一键部署推理服务（写入血缘） |
| POST | `/v1/chat/completions` | API Key | OpenAI 兼容推理入口（多厂商路由/灰度/重试熔断/SSE/配额/成本） |
| GET | `/v1/models` | API Key | OpenAI 兼容模型列表（合并本地 Running 服务与云厂商目录） |
| GET | `/healthz` `/readyz` | — | 存活/就绪探针（免鉴权；BFF `/readyz` 通过 gRPC `grpc.health.v1.Health/Check` 检查 8 个下游） |
| GET | `/metrics` | Bearer Token | Prometheus 指标；production 配置 `OBSERVABILITY_METRICS_TOKEN` 后必须带正确 Bearer（缺失/错误返回 401），未配置 token 时 fail-closed 返回 403；Prometheus 使用 `deployments/.prometheus_metrics_token` 认证 |

<details>
<summary>提交通用任务示例（任意容器镜像；训练模型请使用「训练作业」）</summary>

```bash
curl -X POST http://localhost:8080/api/v1/tasks \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "id": "task-001",
    "name": "每日数据清洗",
    "image": "python:3.12-slim",
    "command": ["python3", "/app/job.py", "--limit", "100"],
    "workingDir": "/app",
    "env": {"BATCH_SIZE": "100"},
    "resources": {"cpu": "1", "memory": "512Mi"},
    "submitter": "alice",
    "concurrencyGroup": "cpu",
    "timeoutSeconds": 600,
    "backoffLimit": 2
  }'
```

</details>

---

## 📁 项目结构

```
services/server/    all-in-one 兼容入口（默认 role=all）：装配 + 后台循环 + 全部 gRPC 服务
services/{bff,identity,task,training,modelasset,inference,ide,governance,gateway,worker}/
                    独立服务目录：main.go 进程入口 + grpcserver/（注册 base/gen 对应 RPC 实现）
services/internal/rpcutil/  服务目录侧 gRPC 错误映射与 proto 转换辅助
cmd/openapi-gen/   开发工具（OpenAPI 生成/漂移校验，非服务进程）
internal/
  routing/          路由归属单一事实源（BFF 反代目标 + 领域角色路由注册）
  bootstrap/        角色装配（RunRole）、BFF 静态资源/反向代理、worker 健康端口
  handler/          go-zero handler 层（薄壳：参数绑定 + 路由注册）
  logic/            业务逻辑层（任务/训练/MLflow 代理/模型注册/训练流水线/推理服务）
  gateway/          阶段 C 推理网关（多厂商路由/灰度自动回滚/熔断重试/配额/SSE/用量成本/评测）
  provider/         阶段 C 多厂商 Provider Registry（百炼/火山/OpenAI 兼容/本地 vLLM/Mock/熔断器）
  store/            PG 数据访问（task / training_job / training_pipeline / inference_service / user / dataset 仓储）
  k8s/              client-go：Task/TrainingJob CRD 下发 + 两个 Controller + Job 查询
  mlflow/           MLflow REST API 2.0 客户端（实验/Run/指标历史/模型注册与版本）
  objectstore/      对象存储抽象（MinIO 实现 + 内存实现：数据集内容流式上传/读取/前缀清理）
  queue/            Redis 队列（BRPOP）
  limiter/          并发分组限流（Redis 信号量）
  ratelimit/        API 限流中间件（令牌桶）
  auth/             JWT 签发/解析 + RBAC 中间件
  metrics/          Prometheus 指标 + HTTP 中间件
  eventbus/        事件发布（状态变更广播）
  errcode/          统一错误码（枚举 + HTTP 映射）
  constants/        集中常量（API 前缀 / Redis key / devToken）
training/           PyTorch 训练项目：train.py / ml_model.py / prepare_dataset.py / config.example.yaml / Dockerfile
migrations/         46 个 SQL 迁移（40 张表：task / cron / template / sensor / audit / cluster / users / training_job / training_pipeline / inference_service / 网关治理 / dataset / user_ai_provider 等）
services/<role>/    main.go + grpcserver/ + Dockerfile（每角色独立镜像构建文件）
deployments/        docker-compose.yml（本地 all-in-one）/ docker-compose.prod.yml（10 角色独立镜像生产编排）/ CRD / mlflow / Grafana / Prometheus / airflow DAG
inference/          阶段 C 推理后端（mock_server.py：OpenAI 兼容 + SSE + vLLM 风格 /metrics，用于 kind 弹性伸缩/滚动更新验证）
helm/               Helm Chart（PG / Redis / server / HPA / ServiceMonitor）
tests/              集成测试（REST API + PG 状态机 + 训练任务/MLflow 降级）
docs/               使用手册 / 接入文档 / 故障排查 / 微服务拆分 / 运维手册 / OpenAPI / 架构图
```

---

## 📖 文档

- [项目使用手册](docs/manual.md) —— 用户操作指引 + 开发者维护指南（分层目录导航）
- [接入文档](docs/integration.md) —— 完整请求/响应示例、鉴权/RBAC、部署配置
- [故障排查手册](docs/troubleshooting.md) —— 日志关键字 → 原因 → 处理（黄金三件套）
- [微服务拆分与数据归属方案](docs/microservice-split.md) —— 10 个角色服务、路由归属、端口、数据归属与落地记录
- [运维命令手册](docs/platform-runbook.md) —— 本地开发、测试、构建与一键启动命令
- [gRPC 通信规范](docs/grpc-communication-spec.md) —— 服务间通信契约、安全元数据与已启用 RPC 说明
- [在线 IDE 说明](docs/ide-workspace.md) / [实验与模型管理说明](docs/experiment-management.md)
- [共享模块规范](docs/architecture/SHARED_MODULE_GUIDELINES.md) —— 公共模块边界、复用准入与架构门禁
- [功能收敛与模块扩展指南](docs/module-convergence.md) —— 核心流程 / 扩展模块分层、模块注册表接入步骤与演进规则
- [前端开发说明](web/README.md) —— Web UI 技术栈、RBAC 权限码、测试与部署

---

## ⚙️ 配置

`configs/config.yml`（dev 默认值），优先级：**环境变量 > config.yml > 默认值**。

```yaml
database:    # host/port/user/password/dbname
redis:       # 队列/限流/幂等（不可用时降级）
auth:        # 启动强制 AUTH_SECRET 非空且非默认值；生产用环境变量注入随机长串；smtp/resetPasswordUrl 用于找回密码邮件（见 configs/config.yml）
rateLimit:   # rules: "POST /api/v1/tasks:50,GET /api/v1/stats:100"
scheduler:   # tickInterval / terminalTTLHours / elasticScaling
mlflow:      # trackingUri（平台访问）/ podTrackingUri（训练 Pod 访问，默认 compose 静态 IP）
minio:       # endpoint / podEndpoint / accessKey / secretKey（datasets/checkpoints/models/mlflow）
training:    # 默认训练镜像 / namespace / timeoutSeconds / defaultBackoffLimit
gateway:     # 阶段 C 推理网关：apiKeys / timeoutSeconds / queueTimeoutMs / defaultMaxConcurrency
             # providers[]（百炼/火山/OpenAI 兼容，apiKeyEnv 读密钥）+ models[]（本地/云绑定/权重/Canary/价格）
             # circuitBreaker* / maxRetries / routeCacheTtlMs / canaryAutoRollback*（灰度自动门禁）
```
