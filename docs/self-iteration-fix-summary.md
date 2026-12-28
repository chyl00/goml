# 自我迭代修复摘要

> 对应 3 轮“构建/重构 → 对抗审计 → 修复”循环；本摘要只记录循环内实际发现并修复的问题及验证证据，未验证事项明确列出。

## 1. 迭代总览

| 轮次 | 审查焦点 | 发现并修复 | 门禁结果 |
|---|---|---|---|
| Round 1 | 构建兼容、训练-推理共享、SageMaker/Vertex 注入优先级、MLflow 重复写入、网关熔断误调用 | R1-01～R1-07（含 2 项 P1、3 项 P2、2 项 P3） | 通过修复后进入 Round 2 |
| Round 2 | K8s ConfigMap 运行时合法性、SageMaker `SM_HP_*` 标准兼容、数据准备测试守护 | R2-01（P1）、R2-02（P2）、R2-03（P2） | 修复后进入 Round 3 |
| Round 3 | 全量 Go 构建/测试/vet、路由查重、Python 单测/语法/占位符/硬编码扫描、架构门禁 | 无新增 P0/P1；登记 4 项 🟡 待验证 + 1 项既有 P2 | 通过本轮红线门禁 |

## 2. 修复明细

### Round 1
| 编号 | 级别 | 文件 | 问题与根因 | 修复方案 | 验证 |
|---|---|---|---|---|---|
| R1-01 | P1 | `training/Dockerfile` | 将 COPY 改为 `training/...` 与原有 `-f training/Dockerfile training/` 构建上下文不一致，会导致训练镜像构建失败 | 恢复 `training/` 上下文相对 COPY，仅追加 `ml_preprocess.py` | Dockerfile 人工复核；真实 `docker build` 列为 V-02 |
| R1-02 | P1 | `training/train.py` | 数据通道 env 仅在 `dataset.source=auto` 时生效；SageMaker/Vertex 注入会被 YAML `synthetic`/`minio` 覆盖，训练读错数据 | 通道解析成功即覆盖 `local_path` 且 `source=local`；保持 env > YAML | `test_platform_env_overrides_yaml` |
| R1-03 | P1 | `inference/model_server.py` | Triton 输入 `shape=[-1, dim]` 被 batch 乘积校验拒绝，与 metadata 的 `[-1, dim]` 声明冲突 | `-1` 视为通配 batch 维；仅在无通配符时校验乘积 | `test_triton_infer_matches_training_preprocess` |
| R1-04 | P2 | `training/train.py` | `log_dataset`/`log_lineage` 重复写 `dataset_hash`/`code_version` param，续训复用 Run 时可能触发参数不可覆盖错误 | 删除重复 param 写入，保留 `log_params` 一次写入 + tag | Python 训练单测通过；真实 MLflow 见 V-01 |
| R1-05 | P2 | `internal/gateway/completions.go` | 失败分支重复调用 `breaker.RecordFailure`（笔误），会重复计失败、影响熔断阈值 | 删除重复语句 | `go vet` + gateway 单测 |
| R1-06 | P3 | `training/train.py` | 注释包含 `/app/train.py` 触发硬编码扫描 | 改为相对命令说明 | 硬编码扫描 0 命中 |
| R1-07 | P3 | `training/tests/test_train.py` | 单测 `HOME` 回退硬编码 `/tmp` | 改用 `tempfile.gettempdir()` | 单测通过 |

### Round 2
| 编号 | 级别 | 文件 | 问题与根因 | 修复方案 | 验证 |
|---|---|---|---|---|---|
| R2-01 | **P1** | `internal/k8s/training_controller.go`、`internal/k8s/training_crd.go` | 把容器路径 `/config/training.yaml` 当作 ConfigMap `Data` key；K8s 要求 key 不含 `/`，训练 Pod 下发会在 API Server 失败（核心训练功能不可用） | 新增 `TrainingConfigFileName="training.yaml"` 专用于 Data key；`TrainingConfigPath` 仅用于容器挂载路径；抽取 `trainingConfigMapData` 并统一更新比较逻辑 | 新增 `TestTrainingConfigMapDataUsesValidKeys`；`go test ./internal/k8s` 通过 |
| R2-02 | P2 | `training/train.py` | 缺少 SageMaker `SM_HP_<NAME>` 逐超参环境变量解析 | 支持 `SM_HP_*` 标量解析（拒绝 dict/list/非法 YAML），在 YAML 之后、平台运行 env 之前合并 | 新增 `test_sagemaker_sm_hp_env_overrides_yaml`（含非法输入） |
| R2-03 | P2 | `training/tests/test_prepare_dataset.py` | 数据准备脚本缺少自动化测试，后续容易重新出现与训练脚本分叉的 `generate_synthetic` | 新增单测：本地 npz 与 metadata 输出、指纹长度/形状、共享函数来源断言、`--require-upload` 缺配置失败 | 训练测试 16 项全部通过 |

### Round 3
未发现需要修改代码的新增 P0/P1；完成全量复验并登记待验证项（详见 `平台合规审计报告.md` 第 5 节）：
- V-01 MLflow 2.17 真实容器联调（待验证）
- V-02 Docker 镜像构建（待验证）
- V-03 K8s ConfigMap 挂载/InferenceService 探针与 HPA 抓取（待验证）
- V-04 真实 vLLM/Triton 上游协议联调（待验证）
- V-05 既有配置默认口令清理（P2，既有范围）

## 3. 最终验证命令与结果

```bash
cd /home/<deploy-user>/goproject/src/base
export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"

go build ./...                                              # 通过
go test ./... -count=1                                      # 全部通过
go vet ./internal/mlflow ./internal/gateway ./internal/k8s \
       ./internal/worker ./internal/config ./internal/logic ./internal/handler  # 无输出
python3 scripts/architecture/check_architecture.py          # 通过（web 9 层，Go 无违规）

python3 -m unittest discover -s training/tests -p "test_*.py"   # 16 tests OK
python3 -m unittest discover -s inference/tests -p "test_*.py"  # 5 tests OK
python3 -m py_compile training/ml_preprocess.py training/train.py \
  training/prepare_dataset.py inference/model_server.py inference/mock_server.py  # 通过

# 占位符 / 硬编码扫描
grep -rnE "TODO|FIXME|XXX|not implemented|^\s*pass\s*$|^\s*\.\.\.\s*$" training inference --include="*.py"   # 0 命中
grep -rnE "minioadmin|/tmp/|/app/|localhost:9000|localhost:5000" training inference --include="*.py" --include="*.yaml"  # 0 命中
```

## 4. 本轮新增/修改文件清单

**新增**
- `training/ml_preprocess.py`
- `inference/model_server.py`、`inference/Dockerfile.model`
- `training/tests/{test_ml_preprocess.py,test_train.py,test_prepare_dataset.py}`
- `inference/tests/test_model_server.py`
- `internal/mlflow/{lineage.go,lineage_test.go}`
- `internal/gateway/{completions.go,triton.go,platform_protocol_test.go}`
- `internal/worker/training_env_test.go`
- `internal/k8s/training_hyperparams_test.go`
- `docs/{platform-alignment-matrix.md,platform-compliance-audit.md,self-iteration-fix-summary.md,platform-runbook.md}`

**修改**
- `training/{train.py,prepare_dataset.py,config.example.yaml,Dockerfile}`
- `inference/mock_server.py`（清理 `pass`、补充 `/readyz` 与 `/v2/health/*` 探针）
- `internal/config/config.go`、`configs/config.yml`
- `internal/worker/worker.go`
- `internal/k8s/{training_crd.go,training_controller.go,inference_controller.go}`
- `internal/logic/inferencelogic.go`
- `internal/handler/routes.go`
- `internal/svc/gatewayclient.go`

**未触碰**
- 既有未提交的前端/RBAC 改动、数据库迁移、部署脚本（含既有 ISS-002 旧机地址）；本轮所有改动与原工作区改动共存，未执行 `git reset`/`git checkout` 等破坏性操作。