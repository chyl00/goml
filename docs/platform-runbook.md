# Mini ML Platform 本地开发、测试与一键启动命令集

> 工作目录：`/home/<deploy-user>/goproject/src/base`（WSL Ubuntu）；以下命令在 WSL 中执行。  
> 工具路径（本机实际环境）：Go `export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"`；Node `export PATH="$HOME/.nvm/versions/node/v24.18.1/bin:$PATH"`。  
> 说明：`Makefile` 中个别旧目标（如 `helm-template` 路径、`deploy` 旧主机）属于既有台账 ISS-002 范围，本命令集给出当前仓库正确目录下的可执行命令。

## 1. 环境准备

```bash
cd /home/<deploy-user>/goproject/src/base
export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"
export PATH="$HOME/.nvm/versions/node/v24.18.1/bin:$PATH"
go version        # go1.26.x
node --version    # v24.18.1
python3 --version # 3.10+（当前 3.12）
```

## 2. 单元测试

### 2.1 Go 后端

```bash
# 全量（推荐）
go test ./... -count=1

# 本轮重点包（快速回归）
go test ./internal/mlflow ./internal/gateway ./internal/worker ./internal/k8s \
        ./internal/config ./internal/logic ./internal/handler ./internal/auth -count=1

# 静态检查与构建
go vet ./internal/mlflow ./internal/gateway ./internal/k8s ./internal/worker \
       ./internal/config ./internal/logic ./internal/handler
go build ./...
```

### 2.2 Python 训练/数据/推理服务（stdlib unittest，无需 pytest）

```bash
# 共享预处理 + 训练 + 数据准备（16 tests）
python3 -m unittest discover -s training/tests -p "test_*.py" -v

# 推理服务（5 tests：探针/指标、Triton、OpenAI 补全/对话/流式、错误路径）
python3 -m unittest discover -s inference/tests -p "test_*.py" -v

# 语法检查
python3 -m py_compile training/ml_preprocess.py training/train.py \
  training/prepare_dataset.py inference/model_server.py inference/mock_server.py
```

### 2.3 前端（本轮未改动，用于回归）

```bash
cd web
npm test            # vitest run
npm run build       # vue-tsc -b && vite build
cd ..
```

### 2.4 架构门禁与契约检查

```bash
python3 scripts/architecture/check_architecture.py
go run ./cmd/openapi-gen -check
```

## 3. 本地开发启动

### 3.1 仅后端（依赖本机/已启动的 PG、Redis、MinIO）

```bash
# 配置校验要求 AUTH_SECRET 不能为空或默认 dev 值；本地开发用随机值注入
export CONFIG_PATH=configs/config.yml
export AUTH_SECRET="$(openssl rand -hex 32)"
go run ./cmd/server
# 另开终端健康检查（端口以配置为准，默认 8080，configs/config.yml 的 addr 为 ":8080"）
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
```

### 3.2 数据库迁移

```bash
# 方式 A：服务内置迁移（执行后退出）
go run ./cmd/server -migrate all
# 方式 B：compose 启动后由 server 启动自动处理（以实际 bootstrap 行为为准）
```

### 3.3 本地运行训练脚本（不依赖集群）

```bash
tmpdir=$(mktemp -d)
cp training/config.example.yaml "$tmpdir/train.yaml"
# 将 config 中的 paths 与 dataset.local_path 指到临时目录（示例）
python3 - "$tmpdir" <<'PY'
import sys, yaml
from pathlib import Path
tmp = sys.argv[1]
p = Path(tmp) / "train.yaml"
cfg = yaml.safe_load(p.read_text())
cfg["epochs"] = 1
cfg["dataset"]["source"] = "synthetic"
cfg["dataset"]["samples"] = 128
cfg["dataset"]["features"] = 8
cfg["dataset"]["classes"] = 2
cfg["paths"] = {"model_dir": f"{tmp}/model", "checkpoint_dir": f"{tmp}/checkpoints", "output_dir": f"{tmp}/output"}
cfg["checkpoint"]["resume"] = False
cfg["model"]["register"] = False
p.write_text(yaml.safe_dump(cfg, allow_unicode=True))
PY

# 模拟容器内运行（MLflow/MinIO 未配置时自动降级为本地模式）
TRAINING_JOB_ID=local-smoke PYTHONPATH=training \
python3 training/train.py --config "$tmpdir/train.yaml"
ls -lh "$tmpdir/model/model_bundle.pt" "$tmpdir/checkpoints/latest.pt"
```

### 3.4 本地启动模型推理服务并冒烟

```bash
MODEL_BUNDLE="$tmpdir/model/model_bundle.pt" MODEL_NAME=mlp-local MODEL_VERSION=v1 PORT=8000 \
PYTHONPATH=training python3 inference/model_server.py &

curl -fsS http://127.0.0.1:8000/healthz
curl -fsS http://127.0.0.1:8000/readyz
curl -fsS http://127.0.0.1:8000/metrics | head
curl -fsS http://127.0.0.1:8000/v1/models

# OpenAI 兼容补全（8 个数值特征）
curl -fsS http://127.0.0.1:8000/v1/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"mlp-local","prompt":"0,0,0,0,0,0,0,0","max_tokens":1}'

# Triton v2 推理
curl -fsS http://127.0.0.1:8000/v2/models/mlp-local/versions/v1/infer \
  -H 'Content-Type: application/json' \
  -d '{"inputs":[{"name":"input__0","shape":[1,8],"datatype":"FP32","data":[0,0,0,0,0,0,0,0]}]}'
```

### 3.5 训练数据准备（可选，上传 MinIO 时）

```bash
# 仅本地生成（验证共享生成器）
python3 training/prepare_dataset.py --samples 256 --features 8 --classes 2 \
  --local-path /tmp/synthetic.npz --metadata-path /tmp/synthetic.metadata.json

# 上传 MinIO（凭证只从环境变量读取）
export MINIO_ENDPOINT=http://127.0.0.1:9000
export MINIO_ACCESS_KEY=... MINIO_SECRET_KEY=...
DATASET_BUCKET=datasets DATASET_KEY=synthetic-digits.npz \
python3 training/prepare_dataset.py --samples 2048 --features 64 --classes 10 --require-upload
```

## 4. 一键启动（Docker Compose）

```bash
# 仓库根目录执行；会启动 postgres/redis/server/minio/mlflow/vllm/prometheus/grafana 等
docker compose -f deployments/docker-compose.yml up -d --build

# 查看状态与日志
docker compose -f deployments/docker-compose.yml ps
docker compose -f deployments/docker-compose.yml logs -f server

# 停止（保留数据卷）
docker compose -f deployments/docker-compose.yml down

# 彻底清理（含数据卷，谨慎）
docker compose -f deployments/docker-compose.yml down -v
```

构建训练与模型推理镜像（使用本仓库新增/现有 Dockerfile）：

```bash
# 训练镜像（构建上下文必须是 training/，与既有 Makefile/部署约定一致）
docker build -f training/Dockerfile -t mini-ml-trainer:latest training/

# 模型推理镜像（构建上下文为仓库根目录）
docker build -f inference/Dockerfile.model -t mini-ml-model-server:latest .

# LLM mock 镜像（既有）
docker build -f inference/Dockerfile.mock -t mini-ml-mock:latest inference/
```

## 5. Kubernetes / Helm 部署校验

```bash
# Helm 模板渲染（当前 Chart 位于仓库根目录 helm/）
helm template mini-ml-platform ./helm --debug > /tmp/mini-ml-platform-rendered.yaml
kubectl apply --dry-run=client -f /tmp/mini-ml-platform-rendered.yaml

# 应用 CRD（如集群尚未安装）
kubectl apply -f deployments/trainingjob-crd.yaml -f deployments/inferenceservice-crd.yaml

# 实际安装（示例，需目标集群 kubeconfig 与镜像可达）
helm upgrade --install mini-ml-platform ./helm \
  --namespace mini-ml --create-namespace \
  --set server.image.repository=<your-registry>/mini-ml-server \
  --set server.image.tag=<tag>
```

> 注意：`Makefile` 的 `helm-template` 目标仍指向 `deployments/helm/...`（与当前根目录 `helm/` 不一致），`deploy` 目标仍含旧主机 `<prod-host>`，属于既有问题台账 ISS-002，本轮未修改；请以上述命令为准。

## 6. 网关协议冒烟（需要 server + 网关 API Key）

```bash
export API_KEY="<configs gateway.apiKeys 中的 key>"
export BASE="http://127.0.0.1:8080"

# OpenAI 补全
curl -fsS "$BASE/v1/completions" \
  -H "Authorization: Bearer $API_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"mlp-local","prompt":"0,0,0,0,0,0,0,0","max_tokens":1}'

# Triton 健康（免鉴权）
curl -fsS "$BASE/v2/health/ready"

# Triton 模型目录与推理
curl -fsS "$BASE/v2/models" -H "X-API-Key: $API_KEY"
curl -fsS "$BASE/v2/models/mlp-local/config" -H "X-API-Key: $API_KEY"
curl -fsS "$BASE/v2/models/mlp-local/versions/v1/infer" \
  -H "X-API-Key: $API_KEY" -H 'Content-Type: application/json' \
  -d '{"inputs":[{"name":"input__0","shape":[1,8],"datatype":"FP32","data":[0,0,0,0,0,0,0,0]}]}'
```

## 7. 一次性验收脚本（建议在目标环境 CI/本地执行）

```bash
set -euo pipefail
cd /home/<deploy-user>/goproject/src/base
export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"
go build ./...
go test ./... -count=1
python3 -m unittest discover -s training/tests -p "test_*.py"
python3 -m unittest discover -s inference/tests -p "test_*.py"
python3 scripts/architecture/check_architecture.py
(cd web && npm test && npm run build)
helm template mini-ml-platform ./helm > /dev/null
echo "ALL_CHECKS_PASSED"
```

## 8. 仍需在目标环境补做的验证（对应审计 V-01～V-04）

```bash
# V-01 MLflow 2.17 真实联调：compose 启动后查看实验/模型注册
curl -fsS http://127.0.0.1:5000/api/2.0/mlflow/experiments/search?max_results=10
# 在 mlflow UI 核对 Run 的 dataset_hash/code_version/staged 指标与 Model Version Signature

# V-02 镜像真实构建
docker build -f training/Dockerfile -t mini-ml-trainer:latest training/
docker build -f inference/Dockerfile.model -t mini-ml-model-server:latest .

# V-03 kind/K8s 提交训练与推理服务，检查：
kubectl get configmap -l app=training-task -o yaml   # 应含 training.yaml 与 hyperparameters.json 两个合法 key
kubectl describe pod -l app=training-task             # SM_*/AIP_* 环境变量与 /config 挂载
kubectl get inferenceservice -o yaml                  # healthPath 默认 /v2/health/ready（pytorch_mlp/triton）

# V-04 真实 vLLM/Triton 协议冒烟（GPU 集群）
curl -fsS $VLLM_URL/v1/completions -H 'Content-Type: application/json' -d '{"model":"...","prompt":"hi"}'
curl -fsS $TRITON_URL/v2/models/$MODEL/infer -H 'Content-Type: application/json' -d '{...}'
```