# Mini ML Platform 本地开发、测试与一键启动命令集

> 工作目录：`/home/<deploy-user>/goproject/src/base`（WSL Ubuntu）；以下命令在 WSL 中执行。  
> 工具路径（本机实际环境）：Go `export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"`；Node `export PATH="$HOME/.nvm/versions/node/v24.18.1/bin:$PATH"`。  
> 说明：`Makefile` 的 `helm-template` 目标仍指向旧目录，本命令集直接给出当前仓库 `helm/` 下的可执行命令。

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

### 2.3 前端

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
export INTERNAL_RPC_TOKEN="$(openssl rand -hex 32)"
go run ./services/server
# 另开终端健康检查（端口以配置为准，默认 8080，configs/config.yml 的 addr 为 ":8080"）
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
```

### 3.2 数据库迁移

```bash
# 方式 A：服务内置迁移（执行后退出）
go run ./services/server -migrate all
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

### 3.6 微服务角色本地启动（与生产同形态）

```bash
# 全部角色构建（server/bff/identity/task/training/modelasset/inference/ide/governance/gateway/worker）
go build ./services/...

# 数据库迁移（可用 all-in-one server 或 bff 镜像执行）
go run ./services/server -migrate all

# 单角色启动示例（各进程均需同一套 DB/REDIS/AUTH_SECRET 等配置，ADDR 按角色错开）
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8081 GRPC_ADDR=:9091 go run ./services/identity &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8082 GRPC_ADDR=:9092 go run ./services/task &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8091 GRPC_ADDR=:9093 go run ./services/training &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8084 GRPC_ADDR=:9094 go run ./services/modelasset &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8085 GRPC_ADDR=:9095 go run ./services/inference &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8086 GRPC_ADDR=:9096 go run ./services/ide &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8087 GRPC_ADDR=:9097 go run ./services/governance &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8089 GRPC_ADDR=:9098 go run ./services/gateway &
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8090 GRPC_ADDR=off go run ./services/worker &

# BFF 指向本地各角色（统一入口 :8088，静态资源由 go:embed 提供）
CONFIG_PATH=configs/config.yml AUTH_SECRET=local-dev-secret ADDR=:8088 \
  IDENTITY_URL=http://127.0.0.1:8081 TASK_URL=http://127.0.0.1:8082 \
  TRAINING_URL=http://127.0.0.1:8091 MODELASSET_URL=http://127.0.0.1:8084 \
  INFERENCE_URL=http://127.0.0.1:8085 IDE_URL=http://127.0.0.1:8086 \
  GOVERNANCE_URL=http://127.0.0.1:8087 GATEWAY_URL=http://127.0.0.1:8089 \
  IDENTITY_GRPC_ADDR=127.0.0.1:9091 TASK_GRPC_ADDR=127.0.0.1:9092 \
  TRAINING_GRPC_ADDR=127.0.0.1:9093 MODELASSET_GRPC_ADDR=127.0.0.1:9094 \
  INFERENCE_GRPC_ADDR=127.0.0.1:9095 IDE_GRPC_ADDR=127.0.0.1:9096 \
  GOVERNANCE_GRPC_ADDR=127.0.0.1:9097 GATEWAY_GRPC_ADDR=127.0.0.1:9098 \
  GRPC_ADDR=off go run ./services/bff

curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
curl -fsS http://127.0.0.1:8088/web/
```

> 说明：`services/server`（`-role=all`，默认 HTTP 8080 / gRPC 9090）仍保留单进程兼容模式，本地单机调试/跑集成测试更简单；微服务模式主要用于验证 BFF 转发、角色路由隔离和生产同构行为。

## 4. 一键启动（Docker Compose）

### 4.1 本地开发 Compose（all-in-one）

```bash
# 仓库根目录执行；deployments/docker-compose.yml 启动 postgres/redis/server/minio/mlflow/vllm/prometheus/grafana 等
# 注意：本地 compose 仅运行单个 server 进程（all 角色，8080），不是生产 10 角色编排
docker compose -f deployments/docker-compose.yml up -d --build

# 查看状态与日志
docker compose -f deployments/docker-compose.yml ps
docker compose -f deployments/docker-compose.yml logs -f server

# 停止（保留数据卷）
docker compose -f deployments/docker-compose.yml down

# 彻底清理（含数据卷，谨慎）
docker compose -f deployments/docker-compose.yml down -v
```

### 4.2 生产微服务编排（10 角色，docker-compose.prod.yml）

```bash
# 生产部署根：/home/<deploy-user>/goproject；.env 位于 deployments/.env
bash scripts/ensure_deploy_env.sh deployments/.env
bash scripts/gen_grpc_mtls_certs.sh deployments/certs
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --wait postgres redis
bash scripts/setup_db_app_role.sh
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml build \
  bff identity task training modelasset inference ide governance gateway worker  # 按角色构建独立镜像
PG_PASSWORD=$(grep -E '^POSTGRES_PASSWORD=' deployments/.env | tail -n 1 | cut -d= -f2- | tr -d '\r')
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml run --rm --no-deps \
  -e DB_USER=postgres -e DB_PASSWORD="$PG_PASSWORD" bff -migrate=all
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --remove-orphans --force-recreate \
  bff identity task training modelasset inference ide governance gateway worker
docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --force-recreate prometheus alertmanager grafana mlflow minio

# 验证：BFF 统一入口 + 各领域服务健康端口
for p in 8088 8081 8082 8091 8084 8085 8086 8087 8089 8090; do
  echo -n "$p: "; curl -fsS --max-time 3 "http://100.74.90.37:$p/healthz" || echo FAIL
done
curl -fsS http://100.74.90.37:8088/web/ >/dev/null && echo "web ok"
```

> 端口映射：`bff 8088`、`identity 8081`、`task 8082`、`training 8091`（8083 被 60 宿主其他服务占用）、`modelasset 8084`、`inference 8085`、`ide 8086`、`governance 8087`、`gateway 8089`、`worker 8090`。CI `deploy` job 会自动完成上述 build/migrate/up/health 流程（见 `README.md` 的「60 服务器生产部署」）。

构建训练与模型推理镜像（使用本仓库新增/现有 Dockerfile）：

```bash
# 训练镜像（构建上下文必须是 training/，与既有 Makefile/部署约定一致）
docker build -f training/Dockerfile -t mini-ml-trainer:cpu training/
docker build -f training/Dockerfile.gpu -t mini-ml-trainer:gpu training/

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

> 注意：`Makefile` 的 `helm-template` 目标仍指向 `deployments/helm/...`（与当前根目录 `helm/` 不一致），请以上述 `helm template ./helm` 命令为准。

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

## 8. 目标环境补充验收（可选）

```bash
# V-01 MLflow 2.17 真实联调：compose 启动后查看实验/模型注册
curl -fsS http://127.0.0.1:5000/api/2.0/mlflow/experiments/search?max_results=10
# 在 mlflow UI 核对 Run 的 dataset_hash/code_version/staged 指标与 Model Version Signature

# V-02 镜像真实构建
docker build -f training/Dockerfile -t mini-ml-trainer:cpu training/
docker build -f training/Dockerfile.gpu -t mini-ml-trainer:gpu training/
docker build -f inference/Dockerfile.model -t mini-ml-model-server:latest .

# V-03 kind/K8s 提交训练与推理服务，检查：
kubectl get configmap -l app=training-task -o yaml   # 应含 training.yaml 与 hyperparameters.json 两个合法 key
kubectl describe pod -l app=training-task             # SM_*/AIP_* 环境变量与 /config 挂载
kubectl get inferenceservice -o yaml                  # healthPath 默认 /v2/health/ready（pytorch_mlp/triton）

# V-04 真实 vLLM/Triton 协议冒烟（GPU 集群）
curl -fsS $VLLM_URL/v1/completions -H 'Content-Type: application/json' -d '{"model":"...","prompt":"hi"}'
curl -fsS $TRITON_URL/v2/models/$MODEL/infer -H 'Content-Type: application/json' -d '{...}'
```

### 3.7 gRPC 服务端与就绪探针（2026-12-28 启用）

- 每个领域服务（identity/task/training/modelasset/inference/ide/governance）与 gateway 通过 `GRPC_ADDR`（默认 `:9090`）监听 gRPC，注册 `gen/<svc>/v1` 中已实现的核心 RPC 与标准 `grpc.health.v1.Health`；`bff` 与 `worker` 不暴露 gRPC 业务服务（`GRPC_ADDR=off`）。
- 服务端拦截器要求凭据：服务间调用携带 metadata `x-internal-token=<INTERNAL_RPC_TOKEN>`（独立于 `AUTH_SECRET`，生产必填）；携带用户身份时使用 `authorization: Bearer <JWT>`（校验签名/有效期/token_version 后注入 claims，并按方法级权限表做 RBAC）。health 探针免鉴权。
- BFF `/readyz` 通过 `grpcx.NewClient` 调用 8 个下游 `grpc.health.v1.Health/Check`，任一不可用返回 503；地址可用 `IDENTITY_GRPC_ADDR` 等覆盖，compose 内默认 `<role>:9090`。
- 本地多角色直跑时 8 个进程不能共用同一 `:9090`，应像上方命令一样为每个角色分配独立 `GRPC_ADDR`（如 9091–9098），并同步设置 BFF 的 `*_GRPC_ADDR`。
