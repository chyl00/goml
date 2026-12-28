# Mini ML Platform 生产级增量构建与合规审计报告

> 审计日期：2026-12-28  
> 仓库：`/home/<deploy-user>/goproject/src/base`  
> 角色：Builder（增量实现） + Auditor（对标 MLflow 2.17 / Kubeflow Training Operator / SageMaker / Vertex AI / vLLM / Triton / 项目分层铁律）  
> 结论：**3 轮迭代后通过本轮红线门禁**；无新增 P0/P1；已识别 2 项需真实平台联调的 🟡 待验证项（见第 5 节）。

## 1. 审计范围与判定口径

### 1.1 范围
- 训练侧：`training/{ml_preprocess.py,train.py,prepare_dataset.py,config.example.yaml,Dockerfile,requirements.txt}`、`training/tests/`。
- 推理侧：`inference/{model_server.py,Dockerfile.model,mock_server.py}`、`inference/tests/`。
- 平台 Go 侧：`internal/mlflow/{lineage.go,lineage_test.go}`、`internal/gateway/{completions.go,triton.go,platform_protocol_test.go}`、`internal/svc/gatewayclient.go`、`internal/handler/routes.go`、`internal/config/config.go`、`configs/config.yml`、`internal/worker/worker.go`、`internal/k8s/{training_crd.go,training_controller.go,inference_controller.go}`、`internal/logic/inferencelogic.go`、`internal/k8s/training_hyperparams_test.go`、`internal/worker/training_env_test.go`。
- 对齐文档：`docs/platform-alignment-matrix.md`、`docs/platform-compliance-audit.md`、`docs/self-iteration-fix-summary.md`、`docs/platform-runbook.md`。

### 1.2 判定级别
- **P0**：无法构建/启动、数据丢失、严重安全问题、核心功能不可用。
- **P1**：核心业务逻辑错误、关键功能失效、严重数据一致性/运行时失败。
- **P2**：耦合、接口不一致、重复代码、异常处理不足。
- **P3**：命名、注释、非关键优化。
- 无法在本地环境验证的事项按用户规则标记为 **待验证（🟡）**，不冒充已通过。

## 2. 对抗审计逐轮记录

### Round 1：构建与核心实现审计

审查项：业务模块完备度、平台协议兼容性、生产隐患扫描、分层依赖一致性、测试覆盖度。

| 编号 | 级别 | 位置 | 问题 | 修复 | 验证 |
|---|---|---|---|---|---|
| R1-01 | P1 | `training/Dockerfile` | 初次修改把 COPY 改为 `training/...`，但既有构建命令上下文是 `training/`，会导致镜像构建失败（破坏构建链路） | 恢复上下文相对路径：`COPY train.py ml_model.py ml_preprocess.py prepare_dataset.py config.example.yaml /app/`、`COPY requirements.txt ...` | 文件静态核对；构建命令放入 runbook（镜像实构建待验证） |
| R1-02 | P1 | `training/train.py` `load_config` | `SM_CHANNEL_TRAIN`/`AIP_DATASET_TRAIN` 仅在 `dataset.source=auto` 时生效，配置为 `synthetic`/`minio` 时被忽略，违背 SageMaker/Vertex 注入优先级 | 数据通道存在且解析成功时无条件覆盖 `dataset.local_path` 与 `source=local`（env 优先级最高） | `test_platform_env_overrides_yaml` 通过 |
| R1-03 | P1 | `inference/model_server.py` `_handle_triton_infer` | 拒绝 `shape=[-1, input_dim]` 的通配 batch 维（与自身 metadata 声明不一致），KServe/Triton 客户端可能 400 | 识别 `-1` 通配符，仅在无通配符时做 batch 乘积校验 | `test_triton_infer_matches_training_preprocess` 等通过 |
| R1-04 | P2 | `training/train.py` `Tracker.log_dataset/log_lineage` | 与 `log_params` 重复写 `dataset_hash`/`code_version` param；续训复用 Run 时可能触发 MLflow 参数不可覆盖错误（依赖 fallback 噪音） | 删除重复 `_safe_param`，仅保留 `log_params` 一次写入 + tag | 单元测试运行无异常；真实 MLflow 待验证 |
| R1-05 | P2 | `internal/gateway/completions.go` | 失败分支存在重复熔断 `RecordFailure` 的笔误（多调用一次并产生无效赋值） | 删除重复调用，仅保留一次 `RecordFailure` + `updateCircuitMetric` | `go vet` 无告警；网关测试通过 |
| R1-06 | P3 | `training/train.py` 注释 | 注释中出现 `/app/train.py` 绝对容器路径，被硬编码扫描命中 | 改为 `python train.py ...` 相对表述 | 硬编码扫描 0 命中 |
| R1-07 | P3 | `training/tests/test_train.py` | 单测环境 `HOME` 回退硬编码 `/tmp` | 改为 `tempfile.gettempdir()` | 单测通过 |

**Round 1 决策门**：R1-01/R1-02 为 P1，不通过；进入 Round 2 修复并复验。

### Round 2：平台兼容性与 K8s 运行时审计

| 编号 | 级别 | 位置 | 问题 | 修复 | 验证 |
|---|---|---|---|---|---|
| R2-01 | **P1** | `internal/k8s/training_controller.go` `ensureTrainingConfigMap` + `training_crd.go` | 初次引入 `TrainingConfigPath`（`/config/training.yaml`）作为 ConfigMap `Data` key，Kubernetes ConfigMap key 不允许包含 `/`，训练任务下发时会被 API Server 拒绝，属于运行时关键故障 | 拆分 `TrainingConfigFileName="training.yaml"` 与挂载路径 `TrainingConfigPath="/config/training.yaml"`；新增 `trainingConfigMapData` 专门构造合法 key，比较更新也改用文件名 key | 新增 `TestTrainingConfigMapDataUsesValidKeys` 校验 key 无 `/`、值非空、挂载路径常亮正确；`go test ./internal/k8s` 通过 |
| R2-02 | P2 | `training/train.py` `load_config` | 仅支持自定义 `SM_HYPERPARAMETERS` 文件，缺少 SageMaker 标准 `SM_HP_<NAME>` 逐超参环境变量解析 | 增加 `SM_HP_<NAME>` 标量解析与 deep-merge（拒绝 dict/list/无效 YAML），优先级：平台 env 覆盖 > SM_HP_* > SM_HYPERPARAMETERS > YAML | 新增 `test_sagemaker_sm_hp_env_overrides_yaml`（合法与非法输入）通过 |
| R2-03 | P2 | `training/` 测试 | `prepare_dataset.py` 复用了共享实现但没有自动化测试守护（回归时可能重新分叉） | 新增 `training/tests/test_prepare_dataset.py`：本地写入/元数据/指纹、共享函数来源断言、`--require-upload` 缺配置失败 | 16 项训练/预处理测试全部通过 |

**Round 2 决策门**：R2-01 为 P1，不通过；修复后进入 Round 3 全量复验。

### Round 3：全量验证与残余风险审计

| 审查项 | 命令/方法 | 结果 |
|---|---|---|
| Go 编译 | `go build ./...` | ✅ 通过 |
| Go 全量单测 | `go test ./... -count=1` | ✅ 全部通过（含新增 mlflow/gateway/k8s/worker 测试） |
| Go 静态检查 | `go vet ./internal/{mlflow,gateway,k8s,worker,config,logic,handler}` | ✅ 无输出 |
| 路由重复 | 对 `internal/handler/routes.go` 的 `Path:` 提取排序查重；核对 `/v1/completions` 与 `/v2/*` | ✅ 无重复路径；7 条新路由已注册 |
| 分层架构门禁 | `python3 scripts/architecture/check_architecture.py` | ✅ “架构依赖检查通过：web 9 层，Go 包依赖方向无违规。” |
| Python 语法 | `python3 -m py_compile training/*.py inference/*.py`（5 个文件） | ✅ 通过 |
| Python 单测 | `python3 -m unittest discover -s training/tests -p "test_*.py"` | ✅ 16 tests OK |
| 推理服务单测 | `python3 -m unittest discover -s inference/tests -p "test_*.py"` | ✅ 5 tests OK（健康/就绪/指标、Triton 推理与共享预处理一致性、OpenAI 补全/对话/流式、错误路径、MODEL_DIR 解析） |
| 占位符扫描 | `grep -rnE "TODO\|FIXME\|XXX\|not implemented\|^\s*pass\s*$\|^\s*\.\.\.\s*$" training inference --include="*.py"` | ✅ 0 命中（本轮涉及 Python 文件） |
| 硬编码扫描 | `grep -rnE "minioadmin\|/tmp/\|/app/\|localhost:9000\|localhost:5000" training inference --include="*.py" --include="*.yaml"` | ✅ 0 命中 |
| 配置加载 | `configs/config.yml` 新增 training 路径项语法；Viper envBindings 表测试 | ✅ `TestEnvBindingTable` 通过 |
| K8s 探针 | 单测 `TestDefaultInferenceHealthPath` | ✅ `triton`/`mlp`/`pytorch_mlp` → `/v2/health/ready`，其余 `/health` |
| 训练环境注入 | 单测 `TestTrainingPodEnvInjectsSageMakerAndVertexCompatibility` | ✅ 校验 `SM_*`/`AIP_*`/`MODEL_BUCKET` 与空 `storageUri` 不注入 `AIP_STORAGE_URI` |
| ConfigMap 数据 | 单测 `TestTrainingConfigMapDataUsesValidKeys`、`TestTrainingHyperparametersJSON` | ✅ key 合法、YAML→JSON 嵌套转换、空配置 `{}`、非法 YAML 报错 |
| MLflow 客户端 | `internal/mlflow/lineage_test.go`（httptest） | ✅ 路径/请求体/错误处理覆盖 `LogInputs`、`LogParam`、`SetModelVersionTag`、`SetRegisteredModelTag`、`GetModelVersion` |

**Round 3 决策门**：通过的检查项全部通过；存在仅能在真实依赖环境验证的 🟡 项，不构成代码门禁失败，但必须如实登记（见第 5 节）。

## 3. 业务模块完备度检查

| 模块 | 检查结论 |
|---|---|
| 训练提交/续训 | 训练脚本从 YAML+env 加载配置；checkpoint 原子落盘本地+MinIO+MLflow artifact；`RESUME=true` 恢复 epoch/模型/优化器；收到 SIGTERM/SIGINT 后保存 partial checkpoint、标记 Run `KILLED`、返回 143。测试覆盖中断与续训完成。 |
| 训练-推理一致性 | `ml_preprocess.py` 为唯一预处理/样本生成实现；`prepare_dataset.py`、`train.py`、`inference/model_server.py` 全部复用；测试对比训练侧 `transform_features + model forward` 与 Triton HTTP 推理输出，`atol=1e-6` 一致。 |
| 血缘与模型注册 | 训练 Run 写入 `dataset_hash`、`code_version`、环境依赖 artifact、`lineage/dataset.json`、分阶段指标（epoch/final/best + per-class recall）、Model Signature 与 input_example、`code_paths`；注册使用 `registered_model_name`；`model_bundle.pt` 内嵌 signature/preprocessor/metadata。 |
| 推理服务与协议 | 新模型服务暴露 `/healthz`、`/readyz`、`/metrics`（Prometheus 文本）、OpenAI `/v1/models` `/v1/completions` `/v1/chat/completions`（含 SSE）、Triton v2 `/v2/health/*` `/v2/models` `/v2/models/:model/config` `/v2/models/:model/infer`。网关新增 `/v1/completions` 与 `/v2/*` 入口，复用 API Key 鉴权、模型白名单、项目白名单、配额、并发限制、熔断重试、请求日志。 |
| 推理编排 | `InferenceService` 默认健康探针按 `engine` 选择（`triton`/`mlp`/`pytorch_mlp` → `/v2/health/ready`，`vllm` 等保持 `/health`）；显式 `healthPath` 仍优先；既有 HPA 指标抓取不变。 |
| 配置与部署兼容 | Viper 默认值 + `configs/config.yml` + `TRAIN_*` env 覆盖；worker 向训练 Pod 注入 SageMaker/Vertex 同源环境变量；ConfigMap 同时挂载 `training.yaml` 与 `hyperparameters.json`（合法 key）；训练镜像依赖文件已包含 `ml_preprocess.py`。 |

## 4. 生产隐患扫描结论

- **协议错误泄露**：Triton 转发上游 4xx/5xx 时统一返回 `{"error":{"code":"UPSTREAM_ERROR","message":"upstream status ..."}}`，不透传上游原始 body；OpenAI 错误保持脱敏口径。
- **输入边界**：模型服务限制请求体 4MiB；网关补全入口限制 8MiB；Triton 入口限制 8MiB；特征维度、NaN/Inf、非数值、空 prompt、JSON 格式、batch 形状、数据类型均返回明确 4xx。
- **并发/资源**：模型服务 `ThreadingHTTPServer` + 推理锁保护共享模型；请求完成关闭连接；信号触发优雅 `shutdown()`；网关转发使用带超时 context 并关闭上游响应体。
- **可观测**：模型服务每次请求记录 method/endpoint/status/duration/inflight/model_info/uptime；网关复用 `ObserveInferenceRequest`/`ObserveInferenceProvider`/`ObserveInferenceFallback`（completions）与 Triton 请求日志。
- **训练数据安全**：模型制品使用 `torch.load(weights_only=True)`；checkpoint 同样 `weights_only=True`；对象存储凭证仅从 env 读取，未配置时跳过上传并日志（不写入默认密钥）。
- **剩余非本轮范围风险（既有台账）**：`docs/issue-register-2026-12-28.md` 中的 ISS-001/002/004/005/006/007/009/010 等继续保留；本轮未修改部署脚本和无关模块，避免引入新的 P0/P1。

## 5. 待验证项与后续动作（不冒充已通过）

| 编号 | 状态 | 待验证内容 | 建议验证方式 |
|---|---|---|---|
| V-01 | 🟡 待验证 | `mlflow.pytorch.log_model` + `ModelSignature.from_dict` + Registry 自动注册在真实 MLflow 2.17.2 上的行为（本地无 mlflow 包，仅结构单测） | 启动 compose 的 `mlflow`，运行一次真实训练容器，检查 Run tags/artifacts/dataset inputs 与 Model Version signature |
| V-02 | 🟡 待验证 | `training/Dockerfile` 与 `inference/Dockerfile.model` 的真实构建（网络拉取 torch cpu / numpy） | `docker build -f training/Dockerfile -t mini-ml-trainer:test training/`; `docker build -f inference/Dockerfile.model -t mini-ml-model-server:test .` |
| V-03 | 🟡 待验证 | kind/K8s 中 TrainingJob ConfigMap 挂载与 `SM_HYPERPARAMETERS` 可读；InferenceService `pytorch_mlp` 探针与 HPA `/metrics` 抓取 | 按 runbook 启动 compose/kind，提交训练与推理服务并查看 Pod events/logs |
| V-04 | 🟡 待验证 | 真实 vLLM `/v1/completions` 与真实 Triton Server `/v2` 响应兼容性（本轮为 httptest mock 上游） | 在含 GPU 的 K8s 集群部署 vLLM 与 Triton，跑 `curl` 冒烟 |
| V-05 | P2（既有） | Viper 默认表与 `configs/config.yml` 仍含本地开发默认口令（如 `minioadmin`），生产需由 Helm Secret/env 覆盖 | 在既有配置安全专项中统一清理，避免本轮扩大改动导致部署不兼容 |

## 6. 最终门禁结论

- 本轮涉及代码：**无新增 P0/P1**；Round 1/2 发现的 2 项 P1 已在迭代内关闭并由单测覆盖。
- Go 全量构建、测试、vet、架构检查均通过；Python 21 项单测通过；前端未改动，既有构建链不受影响。
- 建议进入下一阶段时优先处理既有台账中的 P0/P1（ISS-001/002 等）及本报告 V-01～V-04 的真实环境联调；本次交付不将其标记为已完成。