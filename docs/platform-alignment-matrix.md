# 模块-平台对齐矩阵（最终版）

> 编制时间：2026-12-28（Phase 1 初稿；Phase 3 审计后更新落地状态）  
> 仓库：`/home/<deploy-user>/goproject/src/base`（Mini ML Platform）  
> 对齐基准：MLflow 2.17（Tracking + Model Registry）、Kubeflow Training Operator（TrainingJob CRD + Operator 模式）、Amazon SageMaker `SM_*` / `SM_HP_*` 规范、Google Vertex AI `AIP_*` 注入规范、vLLM OpenAI 兼容 API、NVIDIA Triton Inference Server HTTP/REST v2 协议，以及项目 `handler → logic → store → model` 单向分层铁律。  
> 状态口径：✅ 已实现并有自动化测试；🟡 已实现但需真实平台/集群集成验证；⛔ 不在本轮范围或按既有台账另阶段处理。

## 1. 13 个核心模块对齐矩阵

| # | 模块 | 代码归属 | MLflow 2.17 | Kubeflow / K8s Operator | SageMaker / Vertex 注入 | OpenAI / vLLM | Triton v2 | 输入/输出契约 | 容错/降级 | 本轮实现状态 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 身份认证与 RBAC | `internal/auth`、`internal/handler/auth*`、`web/src/views/auth` | 不适用 | 无 | 密钥经配置注入 | 不适用 | 不适用 | JWT 认证，`/api/v1/auth/me` 返回 `{username,roles,permissions}` | 认证 fail-closed | ✅ 仅回归验证，未改动 42 权限码/133 路由映射 |
| 2 | 通用计算任务与调度 | `internal/logic/tasklogic.go`、`internal/scheduler`、`internal/queue` | 无直接耦合 | Task CRD/Job 模式 | 不适用 | 不适用 | 不适用 | 任务提交/查询/取消/DAG | 状态以 PG 为准 | ✅ 回归通过；未扩大改动范围 |
| 3 | 训练任务 TrainingJob | `internal/logic/traininglogic.go`、`internal/worker/worker.go`、`internal/k8s/training_*`、`training/` | 提交前建 Experiment/Run，注入 `MLFLOW_*` | `compute.io/v1alpha1 TrainingJob` CRD + Controller 创建 ConfigMap/Job/Service；支持 Gang/GPU/Spot | 注入 `SM_MODEL_DIR`、`SM_CHANNEL_TRAIN/VALIDATION`、`SM_OUTPUT_DATA_DIR`、`SM_HYPERPARAMETERS` 与 `AIP_MODEL_DIR`、`AIP_DATASET_TRAIN/VALIDATION`、`AIP_CHECKPOINT_DIR`、`AIP_OUTPUT_DIR`、可选 `AIP_STORAGE_URI` | 不适用 | 不适用 | 提交 `SubmitTrainingReq` → `TrainingJobResp`；ConfigMap 键 `training.yaml` + `hyperparameters.json`，挂载 `/config` | MLflow 失败降级；K8s 未配置保持 PG；SIGTERM 保存 checkpoint 退出 143；对象存储未配置只跳过上传并日志告警 | ✅ 完成；新增 `TrainingConfig` 路径项（Viper 默认+YAML+env 覆盖）与 worker/env 单测 |
| 4 | 实验追踪 MLflow Tracking | `internal/mlflow/{client,lineage}.go`、`training/train.py` | 新增 `LogInputs`、`LogParam`、模型版本/注册模型 tag、`GetModelVersion`；训练侧写 params/tags/metrics/dataset inputs/environment/dataset artifact | 无 | 训练 Pod 用 `MLFLOW_TRACKING_URI`/`RUN_ID` | 不适用 | 不适用 | Go REST `/api/2.0/mlflow/*`；Python `Tracker` | MLflow 不可达 API 503 / 训练降级继续 | ✅ Go 客户端 httptest 覆盖；🟡 Python 与真实 MLflow 2.17 的 `log_model` 联调需在容器中验证 |
| 5 | 模型注册与版本生命周期 | `internal/mlflow/`、`training/train.py`、`internal/logic/traininglogic.go` | `mlflow.pytorch.log_model` 显式传 `signature`、`input_example`、`code_paths`（`ml_model.py`+`ml_preprocess.py`）、`registered_model_name` | 无 | 模型输出落 `SM_MODEL_DIR`/`AIP_MODEL_DIR` | 不适用 | 不适用 | Registered Model / Version / Stage transition；`model_bundle.pt` 含 state_dict、preprocessor、signature、lineage metadata | 注册失败使训练任务失败（不再静默吞错）；MLflow 不可用则本地降级 | ✅ 模型制品/签名/依赖代码写入；🟡 真实 MLflow Registry 注册待容器验证 |
| 6 | 训练流水线 | `internal/worker/worker.go`、`internal/logic/pipelinelogic.go` | 复用 Run ID 关联 | 复用 TrainingJob CRD | 复用训练 Pod 注入 | 不适用 | 不适用 | 步骤状态机、重试、注册 | 按既有 backoff/状态机 | ✅ 未破坏既有接口；回归通过 |
| 7 | 推理服务编排 InferenceService | `internal/logic/inferencelogic.go`、`internal/k8s/inference_*`、`internal/mapping/inference.go`、`inference/model_server.py` | 通过 `sourceRunId`/`modelVersionRef` 追溯 | `serving.compute.io/v1alpha1 InferenceService` → Deployment/Service/NodePort/HPA | 由训练产物目录加载 | 支持引擎 `vllm`/`openai-compatible`/`mock`/`pytorch_mlp`/`triton` | 推理容器暴露 `/v2/models/.../infer`、`/v2/health/ready`；平台默认探针按引擎选择 | 创建/更新/扩缩容/回滚/删除；healthPath 显式配置优先 | 端点未就绪置 Degraded；HPA `/metrics` 缺失按 0 | ✅ `pytorch_mlp`/`triton` 默认探针 `/v2/health/ready`；新增 `inference/Dockerfile.model`；🟡 未做真实 K8s 部署 |
| 8 | 推理网关（OpenAI + Triton） | `internal/gateway/gateway.go`、`completions.go`、`triton.go`、`internal/svc/gatewayclient.go`、`internal/handler/routes.go` | 不直接耦合 | 通过本地 InferenceService 端点路由 | 不适用 | 既有 `/v1/chat/completions`、`/v1/models`；新增 `/v1/completions`（含流式 SSE） | 新增 `/v2/health/live`、`/v2/health/ready`、`/v2/models`、`/v2/models/:model/config`、`/v2/models/:model/infer`、`/v2/models/:model/versions/:version/infer` | OpenAI JSON/SSE；Triton KServe v2 `{inputs,outputs}`；Triton 错误 `{error:{code,message}}` | API Key fail-closed；健康探针免鉴权；推理鉴权、配额、并发限制、熔断/重试复用网关机制 | ✅ httptest 覆盖鉴权、转发、版本不匹配、配置代理与指标日志；🟡 真实 vLLM/模型容器联调待平台环境 |
| 9 | 批量推理与评测 | `internal/logic/batchinferencelogic.go`、`internal/worker`、`internal/logic/inferenceeval*` | 不适用 | 不适用 | 不适用 | 复用 `/v1/chat/completions/batch` | 不适用 | 批次/子项状态 | 既有 P1 ISS-005 另阶段处理 | ⛔ 本轮不触碰批次状态机，未引入新 P0/P1 |
| 10 | IDE / 工作区 / 仓库 | `internal/logic/ide*`、`web/src/views/ide` | 不适用 | 不适用 | 不适用 | 不适用 | 不适用 | 工作区/文件/提交/实验运行 | 既有鉴权/RBAC | ✅ 回归构建通过 |
| 11 | AI 助手与 Webhook | `internal/logic/ai*`、`internal/webhook` | 不适用 | 不适用 | 不适用 | 复用 Provider 配置 | 不适用 | `/api/v1/ai/assist`、webhook 模板 | 外部调用超时降级 | ✅ 未扩范围 |
| 12 | 治理、审计、配额 | `internal/handler/routes.go`、`internal/logic/audit*`、`internal/ratelimit` | 不适用 | 不适用 | 不适用 | API Key 配额 | Triton 推理复用同一 API Key/配额 | 审计日志、限流、配额 | 既有 ISS-009 单独处理 | ✅ Triton 入口未绕过鉴权/配额；未新增 P0/P1 |
| 13 | 可观测、配置与部署 | `internal/config`、`internal/bootstrap`、`training/`、`inference/`、`deployments/`、`helm/` | 训练指标随 MLflow 上报 | CRD/探针 | Viper + YAML + env 表驱动 | `/metrics` | 模型服务 `/metrics`、`/healthz`、`/readyz`、`/v2/health/*` | 配置键/env 表驱动；健康/就绪探针 | 训练/推理缺关键配置时 fail-fast；MLflow/MinIO 不可用按既定策略降级 | ✅ Python 16 项单测 + 推理 5 项单测；清理 `pass`/硬编码；🟡 镜像构建与云平台部署需在目标 Docker/K8s 环境验证 |

## 2. 最终契约摘要

### 2.1 既有 HTTP API（保持不变）
- 训练：`/api/v1/training-jobs` CRUD、cancel/retry/clone/日志
- 实验/模型：`/api/v1/experiments*`、`/api/v1/runs/:runId`、`/api/v1/models/register`、`/api/v1/models/:name/versions`、stage 流转
- 推理服务：`/api/v1/inference-services*`、scale/release/rollback
- OpenAI 兼容：`GET /v1/models`、`POST /v1/chat/completions`、`POST /v1/completions`（新增）、stream SSE
- Triton v2：`GET /v2/health/live|ready`（免鉴权）、`GET /v2/models`、`GET /v2/models/:model/config`、`POST /v2/models/:model/infer`、`POST /v2/models/:model/versions/:version/infer`（API Key 鉴权）

### 2.2 训练 Pod 环境变量（最终）
| 类别 | 变量 | 来源 |
|---|---|---|
| 平台 | `TRAIN_CONFIG`、`TRAINING_JOB_ID`、`MLFLOW_TRACKING_URI`、`MLFLOW_RUN_ID`、`MLFLOW_EXPERIMENT_ID`、`MINIO_ENDPOINT`、`RESUME`、`CHECKPOINT_S3_URI`、`MODEL_NAME`、`REGISTER_MODEL`、`MODEL_BUCKET` | worker/controller 注入；配置来自 Viper/YAML/env |
| SageMaker | `SM_MODEL_DIR`、`SM_CHANNEL_TRAIN`、`SM_CHANNEL_VALIDATION`、`SM_OUTPUT_DATA_DIR`、`SM_HYPERPARAMETERS`；训练脚本另支持 `SM_HP_<NAME>` 逐超参环境变量 | `training.*` 配置 + ConfigMap `hyperparameters.json` |
| Vertex AI | `AIP_MODEL_DIR`、`AIP_DATASET_TRAIN`、`AIP_DATASET_VALIDATION`、`AIP_CHECKPOINT_DIR`、`AIP_OUTPUT_DIR`、可选 `AIP_STORAGE_URI` | 同源路径配置；`storageUri` 可选 |

路径优先级：**环境变量 > YAML > Viper 默认值**；`SM_*` 优先于 `AIP_*`；数据通道环境变量优先于 YAML `dataset.source`。

### 2.3 模型制品与共享预处理契约
- 唯一预处理实现：`training/ml_preprocess.py`（`generate_synthetic`、`fit_preprocessor`、`transform_features`、`preprocess_inputs`、`parse_prompt_features`、`make_signature`、`dataset_fingerprint`、`code_version`、`environment_snapshot`、`save_preprocessor/load_preprocessor`、`save_model_bundle/load_model_bundle`）。
- 训练输出 `model_bundle.pt`（原子写入）：`state_dict`、`model_config`、`preprocessor`、`signature`、`metadata{dataset hash, code_version, environment, metrics.stages, run_id, ...}`。
- 推理服务 `inference/model_server.py` 启动读取 `MODEL_BUNDLE` 或 `MODEL_DIR`；加载制品后暴露 `/healthz`、`/readyz`、`/health`、`/metrics`、`/v1/models`、`/v1/completions`、`/v1/chat/completions`、`/v2/health/*`、`/v2/models*`、`/v2/models/:model/infer`、`/v2/models/:model/config`。
- Triton 输入 `input__0` / `features` FP32 `[-1|batch, input_dim]`；输出 `output__0` 概率矩阵与 `class_ids`；推理调用与训练侧 `transform_features` 逐元素一致（单测覆盖）。

## 3. 红线验收结果

| 红线 | 证据 | 结果 |
|---|---|---|
| 防训练-推理偏差 | `training/ml_preprocess.py` 单一实现；`train.py`/`prepare_dataset.py`/`inference/model_server.py` 均 import；`test_model_server.test_triton_infer_matches_training_preprocess` 验证一致 | ✅ |
| 零硬编码 | `training/`、`inference/` 的 `.py`/`.yaml` 扫描无 `minioadmin`/`/tmp/`/`/app/`/localhost 默认值；路径/桶/凭证经配置/env；缺配置显式报错 | ✅（配置默认值位于 `internal/config` 的 Viper 默认表，可被 YAML/env 覆盖，非业务代码常量） |
| 完整血缘与可观测 | `Tracker` 写 params/tags/metrics/artifacts/dataset input/environment；`log_model` 传 signature/input_example/code_paths/register；Go MLflow 客户端新增 lineage REST 方法及 httptest | ✅（真实 MLflow 2.17 容器联调为 🟡 待验证项） |
| 云原生弹性与容错 | `train.py` 捕获 SIGTERM/SIGINT → `GracefulStop` → 原子保存 partial checkpoint → `end_run(KILLED)` → 退出码 143；resume 支持；`model_server.py` 健康探针 + Prometheus metrics + 优雅关闭 | ✅ 单测覆盖中断/续训；SIGTERM 信号处理单测 |
| 代码完整性 | 本轮涉及 Python 文件无 `pass`/`TODO`/`...`；新增 4 组 Go 单测 + 4 组 Python 测试文件 | ✅ |
| 分层铁律 | `python3 scripts/architecture/check_architecture.py` 通过：“web 9 层，Go 包依赖方向无违规”；新网关实现位于 `internal/gateway` 仅由 `handler/routes` 通过窄接口调用 | ✅ |
| 写接口幂等 | 既有训练提交幂等路径未改；`ensureTrainingConfigMap` 数据未漂移时不更新；ConfigMap 数据键 `training.yaml`/`hyperparameters.json` 合法性单测覆盖 | ✅ |
| 错误统一出口 | 新增网关协议入口使用 OpenAI/Triton 协议错误结构；未新增 handler 业务直写 JSON | ✅ |
| 组件降级 | MLflow 不可用训练降级；MinIO 未配置跳过上传并日志；K8s 未配置走既有逻辑；模型服务缺模型 fail-fast | ✅ |
| 既有 P0/P1 | 未修改既有问题台账；未触碰部署脚本/旧机地址；本轮新增问题均在自迭代中修复 | ✅ 无新增 P0/P1 |

## 4. 明确未覆盖 / 待验证项
- 🟡 真实 MLflow 2.17 服务联调（`mlflow.pytorch.log_model` + ModelSignature + Registry 自动注册）：本地环境无 `mlflow` 包，仅静态/结构单测；需在 `training` 镜像或 compose MLflow 中执行一次真实训练验证。
- 🟡 镜像构建：`training/Dockerfile` 与 `inference/Dockerfile.model` 未在本机实际 `docker build`（依赖拉取需网络/镜像源）。
- 🟡 K8s 集群端到端：TrainingJob ConfigMap 挂载、InferenceService `pytorch_mlp`/`triton` 探针与 `/metrics` 抓取需在 kind/目标集群验证。
- 🟡 vLLM/Triton 上游真实协议：网关转发已用 httptest mock 上游验证，真实 vLLM 的 `/v1/completions` 与真实 Triton Server 的 `/v2` 响应需环境联调。
- ⛔ 既有 P0/P1（ISS-001 干净环境构建、ISS-002 部署脚本硬编码旧机、ISS-004 gRPC 接入、ISS-005 批量推理、ISS-006 Redis fail-open、ISS-007 分层倒置等）按 `docs/issue-register-2026-12-28.md` 独立阶段处理，本轮不改变其结论。