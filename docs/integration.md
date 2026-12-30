# Mini ML Platform 接入文档

> 版本：v2.4（2026-12-31）

本文档面向调用 API 的接入方与运维方，说明平台运行形态、配置、REST API、鉴权、Task CRD 与监控约定。完整接口字段以 [openapi.yaml](./openapi.yaml) 为准；线上排障见 [故障排查手册](./troubleshooting.md)，部署与日常命令见 [README](../README.md) 与 [运维命令手册](./platform-runbook.md)。

> **运行形态**：生产采用 **BFF 统一入口（:8088）+ 9 个角色服务**（identity / task / training / modelasset / inference / ide / governance / gateway / worker，每个角色独立 Dockerfile 与镜像 `mini-compute-platform/<role>`）；BFF 同时承载 Web UI（`/web/`）与 OpenAI 兼容网关路径（`/v1`、`/v2`）。本地开发可使用 `services/server` all-in-one 单进程（:8080，gRPC :9090）。调用方只需访问 BFF 的 `http://<host>:8088`。

---

## 1. 架构总览

```
客户端 ──HTTP──> [BFF :8088]
                   │ 按路由归属转发到领域服务（REST / SSE）
                   ▼
       [task / training / inference / ... 领域服务]
                   │ submit: 落 PG + 入 Redis 队列
                   ▼
              [Dispatch Worker] ──限流──> [Task CRD] ──Controller──> [K8s Job] ──执行──> Pod
                   ▲                        │                        │
                   │                        ▼                        ▼
              [Reconcile Loop] <──轮询状态── CRD Status <──回写── K8s API
                   │ 终态回写 PG + 释放名额 + 幂等打标
                   ▼
                [PG 状态机]（业务真相源）
                        ▲
        [Prometheus] ──抓取── /metrics ──> [Grafana 面板]
```

关键设计：

| 决策 | 说明 |
|---|---|
| PG 是真相源 | K8s 只是执行层，冲突以 PG 乐观锁（`WHERE phase = from`）为准 |
| CRD 声明式 | Dispatch Worker 下发 Task CRD，Controller 每 5s 调和平滑到底层 Job |
| 提交异步化 | HTTP 只落库 + 入队，K8s 故障不拖住提交响应 |
| 通用任务与训练作业分离 | 通用任务跑任意容器镜像（不绑定数据集/模型）；训练作业负责数据集、实验追踪与模型产物 |
| 全链路降级 | Redis 挂 → 直发 K8s；K8s 挂 → 任务停 Pending；`AUTH_SECRET` 缺失/默认值直接拒绝启动 |

---

## 2. 快速开始

### 2.1 Helm 部署（K8s 环境）

```bash
# 部署 Mini ML Platform（Chart 位于仓库根目录 helm/）
helm install mini-ml-platform ./helm \
  --set server.extraEnv.AUTH_SECRET=<随机长串> \
  --namespace compute --create-namespace

kubectl -n compute get pods
helm uninstall mini-ml-platform -n compute
```

Chart 覆盖 Server Deployment / Service / ConfigMap / Secret / CRD / PostgreSQL / Redis / HPA / ServiceMonitor，并内置迁移 Job（`migrate.enabled=true` 时作为 hook 执行 `-migrate=all`）。

### 2.2 Docker Compose（本地开发）

```bash
# all-in-one 单进程 server（:8080）；生产 10 角色使用 deployments/docker-compose.prod.yml
docker compose -f deployments/docker-compose.yml up -d

# 首次启动执行内嵌迁移（54 个迁移，幂等）
docker compose -f deployments/docker-compose.yml run --rm server -migrate=all
```

本地端口：API `8080`、PostgreSQL `5432`、Redis `6379`、Prometheus `9090`、Grafana `3000`（本地 compose 匿名免登录，默认兜底账号 `admin/admin`）。

### 2.3 Task CRD（有 K8s 集群时）

Helm 已包含 CRD（`helm/templates/crd.yaml`）；手动部署执行：

```bash
kubectl apply -f deployments/crd.yaml
```

### 2.4 本地开发模式

```bash
# 前置：PG（compute-pg）+ Redis（compute-redis）已启动
go run ./services/server       # all-in-one（role=all，HTTP 8080 / gRPC 9090）
go build ./services/... && go run ./services/bff   # 微服务模式（BFF :8088）
```

无 K8s 集群时自动降级（日志 `k8s client unavailable`），任务停留 Pending。

---

## 3. 配置

优先级：**环境变量 > configs/config.yml > 默认值**。

### 3.1 核心配置项

| 配置键 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `database.host` | `DB_HOST` | localhost | PG 地址 |
| `database.port` | `DB_PORT` | 5432 | PG 端口 |
| `database.user` | `DB_USER` | postgres | PG 用户 |
| `database.password` | `DB_PASSWORD` | postgres | PG 密码 |
| `database.dbname` | `DB_NAME` | compute | 库名（**必填校验**） |
| `database.sslmode` | `DB_SSLMODE` | disable | SSL 模式 |
| `database.schema` | `DB_SCHEMA` | public | 平台表所在 schema；非 public 通过 DSN `search_path` 隔离，迁移时幂等创建 |
| `database.maxOpenConns` | `DB_MAX_OPEN_CONNS` | 20 | 单进程连接池上限 |
| `addr` | `ADDR` | :8080 | HTTP 监听地址 |
| `k8s.namespace` | `K8S_NAMESPACE` | default | Job 下发目标命名空间 |
| `redis.addr` | `REDIS_ADDR` | localhost:6379 | Redis 地址 |
| `redis.password` | `REDIS_PASSWORD` | 空 | Redis 密码 |
| `redis.db` | `REDIS_DB` | 0 | Redis 逻辑库 |
| `auth.secret` | `AUTH_SECRET` | 无（必填） | JWT HS256 密钥；启动强制非空且非公开默认值 |
| `internalRpcToken` | `INTERNAL_RPC_TOKEN` | 空 | 服务间 gRPC 内部令牌；生产必填且禁止复用 `AUTH_SECRET` |
| `grpcTls.enabled` | `GRPC_TLS_ENABLED` | false | 服务间 gRPC mTLS 开关；**生产强制 true** |
| `grpcTls.certFile` / `keyFile` | `GRPC_TLS_CERT_FILE` / `GRPC_TLS_KEY_FILE` | 空 | 服务端证书/私钥路径 |
| `grpcTls.clientCertFile` / `clientKeyFile` | `GRPC_TLS_CLIENT_CERT_FILE` / `GRPC_TLS_CLIENT_KEY_FILE` | 空 | 客户端证书/私钥路径 |
| `grpcTls.caFile` | `GRPC_TLS_CA_FILE` | 空 | 校验对端证书的 CA |
| `grpcTls.serverName` | `GRPC_TLS_SERVER_NAME` | 空 | 客户端校验服务端证书名；留空按 endpoint 主机名推导 |
| `auth.ttlHours` | `AUTH_TTL_HOURS` | 24 | token 有效期（小时） |
| `auth.devResetToken` | `AUTH_DEV_RESET_TOKEN` | false | 仅本地开发/演示：找回密码直接回传令牌 |
| `auth.resetPasswordUrl` | `AUTH_RESET_PASSWORD_URL` | 空 | 密码重置页面地址，邮件将追加 `token` 参数 |
| `auth.smtp.host` / `port` | `AUTH_SMTP_HOST` / `AUTH_SMTP_PORT` | 空 / 587 | 出站 SMTP 主机与端口（STARTTLS） |
| `auth.smtp.username` / `password` | `AUTH_SMTP_USERNAME` / `AUTH_SMTP_PASSWORD` | 空 | SMTP 认证账号（可留空表示本地中继） |
| `auth.smtp.from` | `AUTH_SMTP_FROM` | 空 | 发件人地址 |
| `scheduler.tickInterval` | — | 500 | 调度器轮询间隔（毫秒） |
| `scheduler.terminalTTLHours` | — | 24 | 终态任务保留时长（小时） |
| `scheduler.cronEnabled` | — | true | 启用 Cron 定时任务触发 |
| `quota.submitQuota` | — | 空 | 租户并发配额，如 `{"alice": 5}` |
| `rateLimit.rules` | — | 空 | API 限流规则 |
| 配置文件路径 | `CONFIG_PATH` | configs/config.yml | 覆盖默认查找 |

K8s 连接：按 `KUBECONFIG` > `~/.kube/config` > in-cluster 顺序加载。

### 3.2 生产部署要点

- 生产编排 `deployments/docker-compose.prod.yml`：10 个角色容器（`services/<role>/Dockerfile` 独立镜像），BFF 暴露 `8088`，领域服务 `8081–8090` 仅内网/健康检查使用。
- 应用容器使用最小权限数据库账号 `ml_app`（仅 DML 无 DDL，由 `scripts/setup_db_app_role.sh` 创建/授权）；迁移以管理员账号执行 `bff -migrate=all`（54 个内嵌迁移，幂等）。
- 服务间 gRPC 生产强制 mTLS：`scripts/gen_grpc_mtls_certs.sh deployments/certs` 生成证书并挂载 `/etc/grpc-tls`。
- `/metrics` 在生产要求 `Authorization: Bearer <OBSERVABILITY_METRICS_TOKEN>`，未配置时 fail-closed 返回 403。

---

## 4. REST API

统一响应外壳：`{"code": 0, "message": "", "data": {...}}`，失败时 `code` = HTTP 状态码。完整路径与 schema 见 [openapi.yaml](./openapi.yaml)。

### 4.1 提交通用任务

```
POST /api/v1/tasks
Content-Type: application/json
Authorization: Bearer <jwt>
```

通用任务只运行容器镜像，不绑定数据集、模型或 MLflow；训练模型请使用 `/api/v1/training-jobs`。

```json
{
  "id": "task-20261231-001",               // 必填，客户端生成的幂等键
  "name": "每日数据清洗",                   // 可选，≤120 字符
  "image": "python:3.12-slim",             // 必填，任意可拉取镜像
  "entrypoint": ["/bin/sh"],               // 可选，覆盖镜像 ENTRYPOINT（容器 Command）
  "command": ["-c", "python3 /app/job.py"], // 可选，启动参数（容器 Args / 覆盖 CMD）
  "workingDir": "/app",                    // 可选，容器内绝对路径（≤256 字符）
  "env": {"BATCH_SIZE": "100"},            // 可选，≤64 个变量，总大小 ≤32KiB
  "resources": {                           // 可选，仅允许 cpu / memory / nvidia.com/gpu
    "cpu": "1",
    "memory": "512Mi",
    "nvidia.com/gpu": "1"
  },
  "timeoutSeconds": 600,                   // 可选，默认 600，最大 86400
  "backoffLimit": 2,                       // 可选，默认 2
  "concurrencyGroup": "cpu",               // 可选，受并发上限约束
  "priority": 10,                          // 可选，默认 0
  "dependsOn": ["upstream-1"],             // 可选，上游全部 Succeeded 后放行
  "arraySize": 10,                         // 可选，数组作业规模，≤1000
  "spot": false,                           // 可选，Spot 抢占式实例
  "callbackUrl": "https://example.com/hook", // 可选，终态 Webhook 回调 URL（校验防 SSRF）
  "labels": {"team": "ml"},                // 可选，任务标签
  "gangSize": 4,                           // 可选，Gang Scheduling 大小
  "submitter": "alice"                     // 可选，鉴权后以 JWT subject 为准
}
```

响应：

- 首次提交：`201 Created`，`data.phase = "Pending"`
- 重复提交同一 `id`：`200 OK`，返回同一任务（幂等，不产生重复 Job；重复提交不会被 GPU 容量变化误判为 422）
- 校验失败：`422 Unprocessable Entity`（非法 env/工作目录/资源规格、依赖不存在等）
- 租户配额超限：`429 Too Many Requests`

运行参数约束：

- `resources` 仅支持 `cpu`、`memory`、`nvidia.com/gpu`，必须为正数；GPU 必须为整数。K8s Job 同时设置 requests 与 limits；申请 GPU 时自动添加 `nvidia.com/gpu=true` 节点选择器。
- `env` 键名需匹配 `^[A-Za-z_][A-Za-z0-9_]*$`，禁止 NUL 与重复规范化键名。
- `entrypoint` / `command` 按数组传入（不经过 shell 解析）；`command` 在未设置 entrypoint 且镜像无 ENTRYPOINT 时覆盖 CMD，否则作为 ENTRYPOINT 的参数。
- `arraySize > 1` 时一次创建 N 个任务，子任务 id 为 `<id>-0` … `<id>-N-1`，上限 1000；响应返回第一个子任务。
- 终态任务回调 payload：`{"taskId","phase","message","timestamp"}`，best-effort 异步 POST。
- 标签过滤：`GET /api/v1/tasks?labels=team=ml,env=prod`（逗号分隔 `key=value`，AND 语义）。

### 4.2 查询任务

```
GET /api/v1/tasks/{id}                               # 详情，不存在返回 404
GET /api/v1/tasks?phase=Running&limit=20&offset=0    # 列表，limit 上限 100
GET /api/v1/tasks?labels=team=ml,env=prod            # 标签过滤
```

### 4.3 取消、日志与 DAG

```
POST /api/v1/tasks/{id}/cancel    # 幂等取消；Pending 直接取消，Running 由对账循环终止收尾
GET  /api/v1/tasks/{id}/logs      # SSE 日志流（text/event-stream；无 K8s 返回 503）
GET  /api/v1/tasks/{id}/dag       # 任务依赖 DAG（nodes + edges）
```

### 4.4 状态机

```
Pending ──> Running ──> Succeeded / Failed / TimedOut / Cancelled
   ├────────────> Queued ──> Running / Cancelled          （并发分组名额已满）
   ├────────────> Blocked ──> Queued / Running / Cancelled（依赖未满足）
   └────────────> Cancelled
```

`phase` 取值：`Pending` `Queued` `Blocked` `Running` `Succeeded` `Failed` `Cancelled` `TimedOut`。终态不可逆，状态跳变由 store 层乐观锁保护。Failed 任务按指数退避重新入队重试，`backoffLimit` 与 PG `attempt` 共同约束重试次数。

### 4.5 Cron 定时任务

```
POST   /api/v1/cron
GET    /api/v1/cron
GET    /api/v1/cron/:id
DELETE /api/v1/cron/:id
```

```json
{
  "id": "daily-backup",
  "name": "每日备份",
  "expression": "0 2 * * *",
  "taskSpec": {
    "name": "备份任务",
    "image": "backup-tool",
    "entrypoint": ["/bin/sh"],
    "command": ["backup.sh"],
    "workingDir": "/app",
    "env": {"BACKUP_MODE": "full"},
    "timeoutSeconds": 3600,
    "labels": {"purpose": "backup"}
  }
}
```

到点后创建任务（id 派生为 `cron-<cronJobId>-<timestamp>`）；`taskSpec` 的 `name` / `entrypoint` / `workingDir` / `env` 与 Submit 使用同一套校验。`scheduler.cronEnabled` 控制是否启用。

### 4.6 任务模板

```
POST   /api/v1/templates
GET    /api/v1/templates
GET    /api/v1/templates/:id
DELETE /api/v1/templates/:id
```

模板复用镜像 / 命令 / 超时 / 并发分组等 spec 快照。

### 4.7 集群、审计与 DAG

```
POST   /api/v1/clusters       # 注册集群
GET    /api/v1/clusters       # 列出集群
DELETE /api/v1/clusters/:id   # 删除集群
GET    /api/v1/audit?resource=task&resourceId=demo-1&limit=50
```

### 4.8 curl 示例

```bash
TOKEN=<jwt>
# 提交
curl -s -X POST http://localhost:8080/api/v1/tasks \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"demo-1","name":"示例任务","image":"alpine:3.20","command":["sh","-c","echo hello"],"resources":{"cpu":"500m","memory":"128Mi"}}'

# 查询 / 取消 / 标签过滤
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/tasks/demo-1
curl -s -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/tasks/demo-1/cancel
curl -s -H "Authorization: Bearer $TOKEN" 'http://localhost:8080/api/v1/tasks?labels=team=ml'
```

---

## 5. 鉴权接入（JWT + RBAC）

- 算法 HS256，密钥来自 `AUTH_SECRET`（`auth.secret`）。服务启动强制校验密钥非空且非公开默认值，**不存在免鉴权 dev 模式**。
- 请求头：`Authorization: Bearer <token>`。
- Claims：`sub`、`roles`、`tv`（token 版本，对应 `users.token_version`）、`exp`。修改角色或密码后 `token_version` 递增，旧 token 自动失效。
- 权限模型：按权限码校验（`internal/auth/permissions.go` 共 46 个权限码，`internal/auth/route_permissions.go` 为每条路由声明所需权限，任一命中即放行）；`admin` 角色全通，未登记路由默认拒绝（fail-closed）；无 token/过期返回 401，权限不足返回 403。

| 路由示例 | 所需权限码 |
|---|---|
| `POST /api/v1/tasks`、`POST /api/v1/tasks/{id}/cancel` | `tasks:write` |
| `GET /api/v1/tasks`、`GET /api/v1/tasks/{id}`、日志/DAG | `tasks:view`（列表也允许 `dashboard:view`） |
| `POST/GET /api/v1/cron`、`POST/GET /api/v1/templates` | 写 `tasks:write` / 读 `tasks:view` / 删 `tasks:admin` |
| `GET /api/v1/audit` | `audit:view` |
| `POST /api/v1/clusters` / `GET /api/v1/clusters` | `clusters:manage` / `clusters:view` |
| `POST /api/v1/training-jobs` / `GET /api/v1/training-jobs` | `training:write` / `training:view` |
| `POST /api/v1/models/register` / 版本 stage | `models:write` / `models:admin` |
| `/api/v1/inference-services/**` | `inference:write` / `inference:view` / `inference:admin` |
| `/api/v1/inference/api-keys/**` | `apikeys:write` / `apikeys:view` / `apikeys:admin` |
| `/api/v1/datasets/**` | `datasets:write` / `datasets:view` / `datasets:admin` |
| `/api/v1/workspaces/**`、`/repos/**` | `ide:write` / `ide:view` |
| `POST /api/v1/ai/assist` / `POST /api/v1/ai/providers` | `ai:use`（provider 管理也允许 `ide:write`） |

- 完整映射以 `internal/auth/route_permissions.go` 与 `docs/openapi.yaml` 为准；新增业务路由必须同时登记路由权限表与 OpenAPI 目录（一致性测试会检查）。
- `GET /metrics` 生产要求 `Authorization: Bearer <OBSERVABILITY_METRICS_TOKEN>`；未配置 token 时 fail-closed 返回 403。

**签发 token**（自持密钥的测试脚本）：

```bash
python3 -c "
import jwt
print(jwt.encode({'sub':'alice','roles':['admin'],'tv':0}, 'YOUR_SECRET', algorithm='HS256', headers={'typ':'JWT'}))
"
```

> 首次部署通过 `./server -bootstrap-admin <username>` 创建管理员（密码取 `BOOTSTRAP_ADMIN_PASSWORD`，未设置时随机生成并输出一次）；其他账号由管理员在用户管理中创建。

---

## 6. K8s 集成约定（CRD + Controller）

平台使用 **Task CRD**（`compute.io/v1alpha1`）作为下发载体，Controller 调和 CRD → 底层 `batch/v1 Job`。

### 6.1 Task CRD 结构

```yaml
apiVersion: compute.io/v1alpha1
kind: Task
metadata:
  name: task-demo-1          # task-<清洗后id>，DNS-1123 合法
  namespace: default
  labels:
    app: compute-task
    compute.io/task-id: demo-1
spec:
  name: 示例任务
  image: python:3.12-slim
  entrypoint: ["/bin/sh"]     # 覆盖 ENTRYPOINT
  command: ["-c", "echo hi"]  # 启动参数
  workingDir: /app
  env: {BATCH_SIZE: "100"}
  timeoutSeconds: 600
  backoffLimit: 2
  concurrencyGroup: cpu
  priority: 10
  dependsOn: ["upstream-1"]
  spot: false
  webhookUrl: ""
  labels: {team: ml}
  gangSize: 1
  resources: {cpu: "500m", memory: "256Mi", nvidia.com/gpu: "1"}
  queueId: ""
status:
  phase: Running
  jobName: task-demo-1
  conditions: []
```

### 6.2 Controller 调和流程

```
① ListCRDs 扫描所有 Task CRD
② ensureJob：CRD 存在但 Job 不存在 → 创建 Job，回写 status.phase=Running
③ syncStatus：Active>0 → Running；Succeeded>0 → Succeeded；Failed>0 → Failed
④ Reconcile Loop：读 CRD status → 回写 PG
```

### 6.3 底层 Job 约定

| 项 | 约定 |
|---|---|
| Job 名 | `task-<清洗后id>`（小写字母数字 `-`，≤63 字符） |
| Labels | `app=compute-task`，`compute.io/task-id=<task.id>` |
| 容器入口 | `entrypoint` → `Command`；`command` → `Args` |
| 工作目录 / 环境变量 | `workingDir` → `WorkingDir`；`env` → `Env`（按变量名排序） |
| backoffLimit | 请求体 `backoffLimit`（默认 2） |
| activeDeadlineSeconds | 请求体 `timeoutSeconds`（默认 600） |
| TTL | 完成后 1 小时自动清理（`ttlSecondsAfterFinished=3600`） |
| RestartPolicy | Never（重试由 Job backoff 承担） |
| 资源规格 | `resources` 同时写入 requests 与 limits；非法 quantity 在提交时已拒绝 |
| GPU 节点选择器 | `resources` 含正整数 `nvidia.com/gpu` 时添加 `nvidia.com/gpu: "true"` |

对账循环 5s 轮询；Job TTL 清理后任务仍可在 PG 查询（状态机与执行层解耦）。

---

## 7. Redis 键约定

| Key | 类型 | 用途 |
|---|---|---|
| `compute:tasks:pending` | List | 派发队列（LPUSH 入 / BRPOP 出） |
| `compute:concurrency:<group>` | String(int) | 并发分组信号量 |
| `compute:done:task:<taskID>` | String(24h TTL) | 任务终态幂等缓存（训练/推理使用各自 kind 段） |
| `ratelimit:<pattern>:<unix-second>` | String(int, 2s TTL) | API 限流计数（1 秒固定窗口） |
| `compute:events:<taskID>` | Pub/Sub 频道 | 任务状态变更事件（best-effort） |

事件 payload：

```json
{ "taskId": "demo-1", "fromPhase": "Running", "toPhase": "Succeeded",
  "reason": "job succeeded", "timestamp": "2026-12-15T08:30:00Z" }
```

---

## 8. 监控接入

### 8.1 指标

核心指标包括 `http_requests_total`、`http_inflight_requests`、`http_request_duration_seconds`、`tasks_submitted_total`、`tasks_by_phase`、`queue_depth`、`reconcile_total`、`reconcile_errors_total`、`concurrency_in_use`；完整指标族（含训练、推理网关、AI 辅助、限流等）见 `internal/metrics/metrics.go`。

### 8.2 Prometheus 抓取

生产配置 `deployments/prometheus.prod.yml` 使用单一 job `compute-server` 抓取 BFF 与全部领域角色，并统一带 Bearer token：

```yaml
scrape_configs:
  - job_name: compute-server
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/metrics_token
    static_configs:
      - targets:
          - "bff:8088"
          - "identity:8080"
          - "task:8080"
          - "training:8080"
          - "modelasset:8080"
          - "inference:8080"
          - "ide:8080"
          - "governance:8080"
          - "gateway:8080"
```

### 8.3 Grafana

compose 内置 provisioning 自动导入 `deployments/grafana/dashboards/compute-platform.json`（19 个面板），覆盖任务状态分布、队列深度、HTTP 请求/延迟/错误、提交与对账吞吐、并发水位、ML 训练状态，以及推理请求 QPS、Token 吞吐、TTFT/TPOT、端到端延迟、网关排队与 vLLM 指标。

---

## 9. 降级行为矩阵

| 故障 | 行为 | 接入方感知 |
|---|---|---|
| Redis 不可用 | submit 退化为直发 K8s；事件不发布；限流放行 | 无感，响应仍 201 |
| K8s 不可用 | 任务停 `Pending`，不报错 | phase 长期 Pending 即信号 |
| PG 不可用 | 启动 fail fast 拒绝启动 | 部署层告警 |
| 鉴权 secret 缺失/默认值 | 启动校验失败并拒绝启动 | 必须由环境变量注入随机长串 |
| 终态任务超 TTL | 调度器自动从 PG 删除（task_event 保留审计） | 详情查询返回 404（属预期） |
| Webhook 回调失败 | best-effort，仅记日志 | 接入方需自行做幂等重试 |

---

## 10. 常见问题

**Q: 重复提交会创建多个 Job 吗？**
不会。`id` 是幂等键，Job 名固定；重复提交直接返回已有任务（`200`），不受当前 GPU 容量变化影响。

**Q: 通用任务和训练作业怎么选？**
只需要运行任意镜像、脚本或批处理时用通用任务（`/api/v1/tasks`）；需要绑定数据集、训练参数、MLflow 指标与模型版本时用训练作业（`/api/v1/training-jobs`）。

**Q: 任务一直 Pending？**
查 `queue_depth` 与 `reconcile_errors_total`；无 K8s client 时 Pending 是预期行为。

**Q: 取消后 Job 还在跑？**
Running 的取消是标记语义（`cancel_requested`），对账循环按 K8s Job 终止收尾，最终 phase 为 Cancelled。

**Q: GPU 任务怎么提交？**
在 `resources` 中声明 `{"nvidia.com/gpu": "1"}`（正整数），平台自动设置 requests+limits 与 GPU 节点选择器；建议配合 GPU `concurrencyGroup` 限制并发。

**Q: Cron 定时任务的 taskSpec 支持哪些运行参数？**
支持 `name`、`image`、`entrypoint`、`command`、`workingDir`、`env`、`timeoutSeconds`、`backoffLimit`、`concurrencyGroup`、`priority`、`spot`、`callbackUrl`、`labels`；其中 `name`/`workingDir`/`env`/`entrypoint`/`command` 与 Submit 走同一套校验。

**Q: 怎么查看任务依赖关系？**
`GET /api/v1/tasks/{id}/dag` 返回以该任务为根的依赖 DAG（节点 + 边）。

**Q: 终态任务多久清理？**
K8s Job 在 `ttlSecondsAfterFinished=3600` 后清理；PG 数据保留 `scheduler.terminalTTLHours`（默认 24h），到期后调度器自动删除 task 行（task_event 审计保留），之后详情查询返回 404 属预期。

**Q: Helm 部署后需要手动跑迁移吗？**
默认不需要。Chart 内置迁移 Job（`migrate.enabled=true` 时作为 hook 执行 `-migrate=all`，内嵌全部 54 个 SQL 迁移且幂等）；显式关闭 `migrate.enabled` 时需手工执行 `migrations/*.sql`。

**Q: Helm 部署怎么配置 JWT 密钥？**
`--set server.extraEnv.AUTH_SECRET=<随机长串>`（或通过已有 Secret 注入）；后端启动强制校验 `AUTH_SECRET` 非空且非公开默认值，未设置会拒绝启动。
