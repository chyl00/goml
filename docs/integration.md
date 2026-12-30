# Mini ML Platform 接入文档

> 版本：v2.3（2026-12-29）

通用计算平台：提交容器化任务 → 队列派发 → K8s Job 执行 → 状态回写 → 全程可观测。
本文档面向**接入方**（调用 API 的客户端）与**运维方**（部署配置）。
线上故障排查见 [故障排查手册](./troubleshooting.md)。

> **运行形态说明**：当前生产部署（60 服务器）采用 **BFF 统一入口（:8088）+ 9 个角色服务**（identity/task/training/modelasset/inference/ide/governance/gateway/worker，每个角色独立 Dockerfile 与独立镜像 `mini-compute-platform/<role>`）；本地开发仍可使用 `services/server` all-in-one 单进程（:8080，同时注册全部 gRPC 服务 :9090）。生产端口、直连地址、部署命令与 CI 流程见 [README「60 服务器生产部署」](../README.md#60-服务器生产部署)、[微服务拆分与数据归属方案](./microservice-split.md) 和 [运维命令手册](./platform-runbook.md)。调用方在生产只需访问 BFF 的 `http://<host>:8088`，API 路径与本文档一致。

---

## 1. 架构总览

```
客户端 ──HTTP──> [API Server]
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
| CRD 声明式 | Dispatch Worker 下发 Task CRD（声明式），Controller 调和 CRD → 底层 Job |
| Controller 调和 | 5s ticker 扫描 CRD：ensureJob（创建 Job）→ syncStatus（回写 status） |
| 提交异步化 | HTTP 只落库 + 入队，K8s 故障不拖住提交响应 |
| 全链路降级 | Redis 挂 → 直发 K8s；K8s 挂 → 任务停 Pending；依赖不可用自动降级，但 `AUTH_SECRET` 缺失/默认值直接拒绝启动 |

---

## 2. 快速开始

### 2.1 Helm 部署（推荐，K8s 环境）

```bash
# 部署 Mini ML Platform（含 Server + CRD + PG + Redis + HPA）
helm install mini-ml-platform ./helm \
  --set server.extraEnv.AUTH_SECRET=your-jwt-secret \
  --namespace compute --create-namespace

# 查看状态
kubectl -n compute get pods

# 卸载
helm uninstall mini-ml-platform -n compute
```

Helm Chart 覆盖：Server Deployment + Service + ConfigMap + Secret + CRD + PostgreSQL + Redis + HPA + ServiceMonitor。

### 2.2 Docker Compose 一键起（本地开发）

```bash
# 本地开发：all-in-one 单进程 server（:8080）；生产 10 角色微服务使用 deployments/docker-compose.prod.yml
docker compose -f deployments/docker-compose.yml up -d
```

启动后端口：

| 服务 | 端口 | 用途 |
|---|---|---|
| API Server | 8080 | REST API（本文档第 4 节） |
| PostgreSQL | 5432 | 状态机存储（库 `compute`） |
| Redis | 6379 | 队列 / 限流 / 幂等缓存 |
| Prometheus | 9090 | 指标抓取 |
| Grafana | 3000 | 面板（匿名免登录，admin/admin 兜底） |

首次启动需执行迁移；当前版本推荐直接用内嵌迁移命令（46 个迁移幂等执行）：`docker compose -f deployments/docker-compose.yml run --rm server -migrate=all`（或对运行中的 compose 栈执行 `docker compose -f deployments/docker-compose.yml exec server /server -migrate=all`）。下面为旧版手工逐条灌入 SQL 的历史步骤，仅作参考：

```bash
# 迁移文件在仓库 migrations/，通过 stdin 灌进容器
docker exec -i compute-pg psql -U postgres -d compute < migrations/001_init.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/002_extensions.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/003_spot.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/004_cron.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/005_template.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/006_webhook_labels.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/007_queue.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/008_sensor.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/009_audit.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/010_cluster.sql
docker exec -i compute-pg psql -U postgres -d compute < migrations/011_resources.sql
```

迁移内容总览：

| 迁移 | 内容 |
|---|---|
| 001_init.sql | 状态机基础表（task / task_event / concurrency_counter） |
| 002_extensions.sql | 优先级 + 依赖 DAG 列 |
| 003_spot.sql | Spot 抢占式实例列 |
| 004_cron.sql | Cron 定时任务表（第一梯队-1） |
| 005_template.sql | 任务模板表（第一梯队-2） |
| 006_webhook_labels.sql | webhook_url + labels 列（第一梯队-3/4） |
| 007_queue.sql | 层级队列表（第二梯队-8） |
| 008_sensor.sql | Sensors 表（第二梯队-9） |
| 009_audit.sql | 审计日志表（第三梯队-15） |
| 010_cluster.sql | 多集群表（第三梯队-11） |
| 011_resources.sql | GPU/CPU 资源声明列（第三梯队-12） |

### 2.3 CRD 部署（有 K8s 集群时必做）

Helm 部署已自动包含 CRD（`helm/templates/crd.yaml`）。手动部署时：

```bash
# 部署 Task CRD 定义（compute.io/v1alpha1）
kubectl apply -f deployments/crd.yaml
```

CRD 是平台的核心资源类型：声明式定义计算任务，Controller 调和 CRD 状态与实际 K8s Job 执行状态。

### 2.4 本地开发模式

```bash
# 前置：PG（compute-pg 容器）+ Redis（compute-redis 容器）已在跑
go run ./services/server       # all-in-one 单进程（role=all，默认 HTTP 8080 / gRPC 9090）
# 微服务模式：分别启动各角色 + BFF（默认 8088，见 docs/platform-runbook.md 3.6 节）
go build ./services/... && go run ./services/bff
# 无 K8s 集群时自动降级（日志：k8s client unavailable）
```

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
| `auth.secret` | `AUTH_SECRET` | 无（必填） | JWT HS256 密钥；启动强制非空且非公开默认值，生产必须随机长串 |
| `internalRpcToken` | `INTERNAL_RPC_TOKEN` | 空 | 服务间 gRPC 内部令牌；生产必填且禁止复用 `AUTH_SECRET` |
| `grpcTls.enabled` | `GRPC_TLS_ENABLED` | false | 服务间 gRPC mTLS 开关；**生产强制 true** |
| `grpcTls.certFile` / `keyFile` | `GRPC_TLS_CERT_FILE` / `GRPC_TLS_KEY_FILE` | 空 | 服务端证书/私钥路径 |
| `grpcTls.clientCertFile` / `clientKeyFile` | `GRPC_TLS_CLIENT_CERT_FILE` / `GRPC_TLS_CLIENT_KEY_FILE` | 空 | 客户端证书/私钥路径 |
| `grpcTls.caFile` | `GRPC_TLS_CA_FILE` | 空 | 校验对端证书的 CA |
| `grpcTls.serverName` | `GRPC_TLS_SERVER_NAME` | 空 | 客户端校验服务端证书名；留空按 endpoint 主机名推导 |
| `auth.ttlHours` | `AUTH_TTL_HOURS` | 24 | token 有效期（小时） |
| `auth.devResetToken` | `AUTH_DEV_RESET_TOKEN` | false | 仅本地开发/演示：找回密码直接回传令牌；生产强制 false |
| `auth.resetPasswordUrl` | `AUTH_RESET_PASSWORD_URL` | 空 | 密码重置页面地址（如 `https://ml.example.com/web/reset-password`），邮件将追加 `token` 参数；配置 SMTP 时必填 |
| `auth.smtp.host` / `port` | `AUTH_SMTP_HOST` / `AUTH_SMTP_PORT` | 空 / 587 | 出站 SMTP 主机与端口（STARTTLS） |
| `auth.smtp.username` / `password` | `AUTH_SMTP_USERNAME` / `AUTH_SMTP_PASSWORD` | 空 | SMTP 认证账号（可留空表示本地中继） |
| `auth.smtp.from` | `AUTH_SMTP_FROM` | 空 | 发件人地址（如 `ML 平台 <noreply@example.com>`） |
| `scheduler.tickInterval` | — | 500 | 调度器轮询间隔（毫秒） |
| `scheduler.terminalTTLHours` | — | 24 | 终态任务保留时长（小时） |
| `scheduler.cronEnabled` | — | true | 启用 Cron 定时任务触发（第一梯队-1） |
| `scheduler.elasticScaling.enabled` | — | false | 启用弹性伸缩（第三梯队-13） |
| `scheduler.elasticScaling.minReplicas` | — | 1 | 最小 worker 副本数 |
| `scheduler.elasticScaling.maxReplicas` | — | 10 | 最大 worker 副本数 |
| `scheduler.elasticScaling.scaleUpThreshold` | — | 0.8 | 队列深度 > 此值时扩容 |
| `scheduler.elasticScaling.scaleDownThreshold` | — | 0.2 | 队列深度 < 此值时缩容 |
| `scheduler.elasticScaling.cooldownSeconds` | — | 60 | 伸缩冷却期（秒） |
| `quota.submitQuota` | — | 空 | 租户并发配额，如 `{"alice": 5, "bob": 10}` |
| `rateLimit.rules` | — | 空 | API 限流规则 |
| 配置文件路径 | `CONFIG_PATH` | configs/config.yml | 覆盖默认查找 |

K8s 连接：服务进程内按 `KUBECONFIG` 环境变量 > `~/.kube/config` > in-cluster 顺序加载。

### 3.2 生产部署要点

- 生产使用 `deployments/docker-compose.prod.yml`：每个角色使用独立镜像 `mini-compute-platform/<role>:<tag>` 启动 10 个容器（由 `services/<role>/Dockerfile` 构建）；对外统一入口为 BFF `8088`，领域服务端口 8081–8090 仅建议内网/健康检查使用
- 应用容器使用最小权限数据库账号 `ml_app`（`DB_APP_PASSWORD`，仅 DML 无 DDL，由 `scripts/setup_db_app_role.sh` 创建/授权），迁移通过 `docker compose ... run --rm --no-deps -e DB_USER=postgres -e DB_PASSWORD="$POSTGRES_PASSWORD" bff -migrate=all` 以管理员执行（46 个内嵌迁移，幂等）；`DB_SCHEMA` 可将平台表隔离到独立 schema
- 服务间 gRPC 生产强制 mTLS：`scripts/gen_grpc_mtls_certs.sh deployments/certs` 生成 CA/服务端/客户端证书并挂载 `/etc/grpc-tls`，compose 注入 `GRPC_TLS_*` 环境变量
- `auth.secret` 必须注入非空——否则任何人可匿名提交；各领域服务仍会独立校验 JWT/RBAC
- `database.password` / `redis.password` 走环境变量，不进镜像
- `/metrics` 在生产要求 Bearer token（`OBSERVABILITY_METRICS_TOKEN`，未配置时 fail-closed 403）；Prometheus 通过 `deployments/.prometheus_metrics_token` 认证
- 多实例部署：队列/限流走 Redis，天然多实例一致；PG 连接池建议 `SetMaxOpenConns` 按实例数调

---

## 4. REST API

统一响应外壳：`{"code": 0, "message": "", "data": {...}}`，失败时 `code` = HTTP 状态码。

### 4.1 提交任务

```
POST /api/v1/tasks
Content-Type: application/json
Authorization: Bearer <jwt>        # dev 模式可省略
```

请求体：

```json
{
  "id": "train-20261208-001",        // 必填，客户端生成的幂等键
  "image": "busybox",                 // 必填，容器镜像
  "command": ["sh", "-c", "echo hi"], // 可选，容器入口参数
  "timeoutSeconds": 600,              // 可选，默认 600
  "backoffLimit": 2,                  // 可选，默认 2
  "concurrencyGroup": "gpu-a100",     // 可选，进入该分组受并发上限约束
  "priority": 10,                     // 可选，优先级（越大越先被调度，默认 0）
  "dependsOn": ["upstream-1"],        // 可选，依赖的上游任务 id（全部 Succeeded 后才放行）
  "arraySize": 100,                   // 可选，数组作业规模（对标 AWS Batch array jobs，上限 10000）
  "spot": true,                      // 可选，Spot 抢占式实例（省 90% 成本，可被回收）
  "submitter": "alice",              // 可选，鉴权后以 JWT subject 为准
  "callbackUrl": "https://example.com/hook",  // 可选，终态 Webhook 回调 URL（第一梯队-3）
  "labels": {"team": "ml", "env": "prod"},    // 可选，任务标签（第一梯队-4）
  "gangSize": 4,                      // 可选，Gang Scheduling 大小（第二梯队-6，全有或全无）
  "resources": {"nvidia.com/gpu": "1", "cpu": "4"},  // 可选，GPU/CPU 资源声明（第三梯队-12）
  "queueId": "gpu-queue"              // 可选，绑定队列（第二梯队-8）
}
```

响应：

- 首次提交：`201 Created`，`data.phase = "Pending"`
- 重复提交同一 `id`：`200 OK`，返回**同一任务**（幂等，不产生重复 Job）
- 租户配额超限：`429 Too Many Requests`（`submitter` 当前 Running 任务数达到 `quota.submitQuota` 上限）

幂等语义：同一 `id` 无论提交多少次，集群里只有一个 Job（Job 名固定为 `task-<清洗后id>`，DNS-1123 合法）。

#### 数组作业（arraySize > 1）

对标 AWS Batch array jobs：一次提交创建 N 个任务，`id` 自动派生为 `<id>-0`、`<id>-1` …（上限 10000）。响应返回第一个任务，其余按派生 id 查询。数组任务共享同一份 spec 快照（镜像/命令/超时/分组/优先级）。

#### Spot 抢占式实例（spot = true）

对标各厂商 Spot 实例：任务调度到 Spot 节点池（NodeSelector `compute.io/spot=true` + 容忍 Spot 中断污点），成本低至按需实例的 10%。Spot 节点可能被平台回收（回收前约 5 分钟驱逐），适合可容忍中断的批处理负载；对可靠性要求高的任务请保持 `spot=false`。

#### Webhook 回调（callbackUrl，第一梯队-3）

任务进入终态（Succeeded/Failed/Cancelled/TimedOut）后，平台异步 POST 到 `callbackUrl`，payload：

```json
{
  "taskId": "demo-1",
  "phase": "Succeeded",
  "message": "job succeeded",
  "timestamp": "2026-12-15T08:30:00Z"
}
```

best-effort：回调失败不影响任务状态（仅记日志），接入方需自行做幂等处理。

#### 任务标签（labels，第一梯队-4）

任意 key-value 对，用于分类和过滤。查询：`GET /api/v1/tasks?labels=team=ml,env=prod`（逗号分隔 key=value 对，AND 语义）。

#### Gang Scheduling（gangSize > 1，第二梯队-6）

对标 Volcano Gang Scheduling：`gangSize > 1` 的任务必须同时拿到所有并发名额才放行，否则全等。适合分布式训练等需要 Pod 间通信的场景。

#### GPU 资源声明（resources，第三梯队-12）

```json
"resources": {
  "nvidia.com/gpu": "1",
  "cpu": "4",
  "memory": "8Gi"
}
```

声明后 K8s Job 的容器资源 Limits 会设置对应值；含 `nvidia.com/gpu` 时自动添加 GPU 节点选择器（只调度到 GPU 节点）。

#### API 限流

按路由配置 TPS 上限（`rateLimit.rules`），超限返回 `429` 并带 `Retry-After: 1` 头。Redis 不可用时限流自动放行（fail-open，避免限流组件故障导致全站不可用）。

### 4.2 查询任务

```
GET /api/v1/tasks/{id}        # 详情，不存在返回 404
GET /api/v1/tasks?phase=Running&limit=20&offset=0   # 列表，limit 上限 100
GET /api/v1/tasks?labels=team=ml,env=prod          # 按标签过滤（第一梯队-4）
```

### 4.3 取消任务

```
POST /api/v1/tasks/{id}/cancel
```

幂等：已终态直接返回当前状态，不报错。Pending 可直接取消；Running 由对账循环按 K8s Job 终止收尾。

### 4.4 任务日志流（第一梯队-5）

```
GET /api/v1/tasks/{id}/logs
```

SSE（Server-Sent Events）流式输出 Job Pod 日志。Content-Type: `text/event-stream`，实时刷新。需 K8s 集群连接（无集群返回 503）。

### 4.5 状态机

```
Pending ──> Running ──> Succeeded / Failed / TimedOut / Cancelled
   ├────────────> Queued ──> Running / Cancelled        （并发分组名额已满，排队等名额）
   ├────────────> Blocked ──> Queued / Running / Cancelled（依赖未满足，阻塞等上游）
   └────────────> Cancelled
```

`phase` 取值：`Pending` `Queued` `Blocked` `Running` `Succeeded` `Failed` `Cancelled` `TimedOut`。
终态不可逆（`IsTerminal`），所有非法跳变被 store 层乐观锁拦截。

补充语义：

- **Queued**：并发分组名额已满，调度器每个 tick 重试 `AcquireSlot`，拿到名额即转 Running
- **Blocked**：`dependsOn` 的上游未全部 Succeeded；上游完成后由唤醒逻辑推进到 Queued/Running
- **Failed → Pending**：Failed 任务按指数退避（2^attempt 秒）自动重置为 Pending 重试，`attempt` 归零重新计数
- **优先级抢占**：高优 Queued 任务等待超 30s 后抢占同分组低优 Running 任务（第二梯队-7）

### 4.6 Cron 定时任务（第一梯队-1，对标 Argo Workflows CronWorkflows）

```
POST /api/v1/cron         # 创建定时任务
GET  /api/v1/cron         # 列出
GET  /api/v1/cron/:id     # 详情
DELETE /api/v1/cron/:id   # 删除
```

创建请求体：

```json
{
  "id": "backup-cron",
  "name": "每日备份",
  "expression": "0 2 * * *",     // 标准 5 字段 cron（分 时 日 月 周）
  "taskSpec": {
    "image": "backup-tool",
    "command": ["backup.sh"],
    "timeoutSeconds": 3600,
    "labels": {"purpose": "backup"}
  }
}
```

到点后自动创建任务（task id 派生为 `cron-<cronJobId>-<timestamp>`）。`scheduler.cronEnabled` 控制是否启用。

### 4.7 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）

```
POST   /api/v1/templates     # 创建模板
GET    /api/v1/templates     # 列出
GET    /api/v1/templates/:id # 详情
DELETE /api/v1/templates/:id # 删除
```

模板可复用 spec 快照（镜像/命令/超时/分组），提交任务时引用模板名。

### 4.8 层级队列（第二梯队-8，对标 Kueue ClusterQueue）

```
POST   /api/v1/queues     # 创建队列（支持 parent_id 层级）
GET    /api/v1/queues     # 列出
GET    /api/v1/queues/:id # 详情
DELETE /api/v1/queues/:id # 删除
```

提交任务时通过 `queueId` 字段绑定队列。

### 4.9 Sensors（第二梯队-9，对标 Argo Sensors）

外部事件触发任务（如 HTTP 探测就绪后自动触发）。简化实现：轮询 source URL，2xx 状态码视为就绪，每 30s 检查一次。

### 4.10 多集群（第三梯队-11，对标 K8s Federation）

```
POST   /api/v1/clusters     # 注册集群
GET    /api/v1/clusters     # 列出
DELETE /api/v1/clusters/:id # 删除
```

注册多个 K8s 集群，任务可路由到指定集群执行。

### 4.11 DAG 可视化（第三梯队-14，对标 Argo Workflows DAG）

```
GET /api/v1/tasks/:id/dag
```

返回以指定任务为根的依赖 DAG 图：

```json
{
  "nodes": [
    {"id": "task-a", "phase": "Succeeded"},
    {"id": "task-b", "phase": "Running"},
    {"id": "task-c", "phase": "Pending"}
  ],
  "edges": [
    {"from": "task-a", "to": "task-b"},
    {"from": "task-a", "to": "task-c"}
  ]
}
```

BFS 遍历所有 depends_on 下游任务。

### 4.12 审计日志（第三梯队-15，对标 CloudTrail）

```
GET /api/v1/audit?resource=task&resourceId=demo-1&limit=50
```

按资源/资源 ID 过滤查询审计日志。仅 admin 角色可访问。

### 4.13 curl 示例

```bash
# 提交（dev 模式）
curl -s -X POST localhost:8080/api/v1/tasks \
  -H 'Content-Type: application/json' \
  -d '{"id":"demo-1","image":"busybox","command":["echo","hello"],"submitter":"me"}'

# 查询
curl -s localhost:8080/api/v1/tasks/demo-1

# 取消
curl -s -X POST localhost:8080/api/v1/tasks/demo-1/cancel

# 标签过滤
curl -s 'localhost:8080/api/v1/tasks?labels=team=ml'

# 创建 Cron
curl -s -X POST localhost:8080/api/v1/cron \
  -H 'Content-Type: application/json' \
  -d '{"id":"daily-backup","expression":"0 2 * * *","taskSpec":{"image":"backup","command":["run"]}}'

# 查看 DAG
curl -s localhost:8080/api/v1/tasks/demo-1/dag

# 审计日志
curl -s 'localhost:8080/api/v1/audit?resource=task&resourceId=demo-1'
```

---

## 5. 鉴权接入（JWT + RBAC）

- 算法：HS256，密钥 = `AUTH_SECRET`（对应 `auth.secret`）。服务启动强制校验密钥非空且非公开默认值，生产环境必须由环境变量注入随机长串，不存在免鉴权 dev 模式。
- 请求头：`Authorization: Bearer <token>`。
- Claims：`sub`（用户标识）、`roles`（角色列表）、`tv`（token 版本，对应用户表 `token_version`）、`exp`（过期时间）。修改用户角色或密码后 `token_version` 递增，旧 token 自动失效。
- 权限模型：按权限码校验（`internal/auth/permissions.go` 共 45 个权限码，`internal/auth/route_permissions.go` 为每条路由声明所需权限，任一命中即放行）；`admin` 角色全通，未登记路由默认拒绝（fail-closed）；无 token/过期返回 401，权限不足返回 403。常见权限如下：

| 路由示例 | 所需权限码 |
|---|---|
| `POST /api/v1/tasks`、`POST /api/v1/tasks/{id}/cancel` | `tasks:write` |
| `GET /api/v1/tasks`、`GET /api/v1/tasks/{id}`、日志/DAG | `tasks:view`（列表也允许 `dashboard:view`） |
| `POST/GET /api/v1/cron`、`POST/GET /api/v1/templates` | 写 `tasks:write` / 读 `tasks:view` / 删 `tasks:admin` |
| `GET /api/v1/audit` | `audit:view` |
| `POST /api/v1/clusters` / `GET /api/v1/clusters` | `clusters:manage` / `clusters:view` |
| `POST /api/v1/training-jobs` / `GET /api/v1/training-jobs` | `training:write` / `training:view` |
| `POST /api/v1/models/register` / 版本 stage | `models:write` / `models:admin` |
| `POST/GET/PUT/DELETE /api/v1/inference-services/**` | `inference:write` / `inference:view` / `inference:admin` |
| `POST/GET/DELETE /api/v1/inference/api-keys/**` | `apikeys:write` / `apikeys:view` / `apikeys:admin` |
| `POST/GET/DELETE /api/v1/datasets/**` | `datasets:write` / `datasets:view` / `datasets:admin` |
| `POST/GET/PUT /api/v1/workspaces/**`、`/repos/**` | `ide:write` / `ide:view`（部分读取也允许 `workspaces:view`、`repos:view`） |
| `POST /api/v1/ai/assist` / `POST /api/v1/ai/providers` | `ai:use`（provider 管理也允许 `ide:write`） |

- 完整映射以 `internal/auth/route_permissions.go` 与 `docs/openapi.yaml` 为准；新增业务路由必须同时登记路由权限表与 OpenAPI 目录（一致性测试会检查）。
- `GET /metrics` 在生产环境要求 `Authorization: Bearer <OBSERVABILITY_METRICS_TOKEN>`；未配置 token 时 fail-closed 返回 403。

**签发 token**（自持密钥的接入方/测试脚本）：

```bash
python3 -c "
import jwt
print(jwt.encode({'sub':'alice','roles':['editor'],'tv':0}, 'YOUR_SECRET', algorithm='HS256', headers={'typ':'JWT'}))
"
```

> 首次部署通过 `./server -bootstrap-admin <username>` 创建管理员（密码取 `BOOTSTRAP_ADMIN_PASSWORD`），其他账号由管理员在用户管理中创建。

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
    compute.io/task-id: demo-1  # 对账反查
spec:
  image: busybox              # 必填
  command: ["echo", "hello"]  # 可选
  timeoutSeconds: 600        # 可选
  backoffLimit: 2            # 可选
  concurrencyGroup: gpu-a100 # 可选
  priority: 10               # 可选
  dependsOn: ["upstream-1"]  # 可选
  spot: false                # 可选
  webhookUrl: ""             # 可选
  labels: {team: ml}         # 可选
  gangSize: 1                # 可选
  resources: {nvidia.com/gpu: "1"}  # 可选
  queueId: ""                # 可选
status:
  phase: Running             # Controller 回写
  jobName: task-demo-1       # Controller 创建的底层 Job 名
  conditions: []            # 事件条件（时间线）
```

### 6.2 Controller 调和流程

```
┌─ 5s ticker ─────────────────────────────────┐
│                                             │
│  ① ListCRDs → 扫描所有 Task CRD            │
│       │                                     │
│       ▼                                     │
│  ② ensureJob：CRD 存在但 Job 不存在？       │
│       │  → 根据 CRD spec 创建底层 Job       │
│       │  → 回写 CRD status.phase=Running    │
│       ▼                                     │
│  ③ syncStatus：读 Job 状态 → 回写 CRD      │
│       │  Active>0 → Running                 │
│       │  Succeeded>0 → Succeeded            │
│       │  Failed>0 → Failed                  │
│       ▼                                     │
│  ④ Reconcile Loop：读 CRD status → 回写 PG  │
│                                             │
└─────────────────────────────────────────────┘
```

### 6.3 底层 Job 约定

| 项 | 约定 |
|---|---|
| Job 名 | `task-<清洗后id>`（小写字母数字 `-`，≤63 字符） |
| Labels | `app=compute-task`，`compute.io/task-id=<task.id>`（对账反查） |
| backoffLimit | 请求体 `backoffLimit`（默认 2） |
| activeDeadlineSeconds | 请求体 `timeoutSeconds`（默认 600） |
| TTL | 完成后 1 小时自动清理（`ttlSecondsAfterFinished=3600`） |
| RestartPolicy | Never（重试由 Job backoff 承担） |
| 资源限制 | `resources` 字段非空时设置 container Resources.Limits（第三梯队-12） |
| GPU 节点选择器 | `resources` 含 `nvidia.com/gpu` 时自动添加 NodeSelector |

对账循环 5s 轮询，映射规则：`Active>0 → Running`，`Succeeded>0 → Succeeded`，`Failed>0 → Failed`。

**接入方注意**：Job TTL 清理后任务仍可在 PG 查询（状态机与执行层解耦）。

---

## 7. Redis 键约定

接入方若自建监控/运维工具，建议避开以下 key 命名空间：

| Key | 类型 | 用途 |
|---|---|---|
| `compute:tasks:pending` | List | 派发队列（LPUSH 入 / BRPOP 出） |
| `compute:concurrency:<group>` | String(int) | 并发分组信号量（INCR/DECR） |
| `compute:done:<taskID>` | String(24h TTL) | 终态幂等缓存 |
| `ratelimit:<METHOD path>:<minute>` | String(int, 60s TTL) | API 限流计数（固定窗口，对标 AWS Batch TPS） |
| `compute:events:<taskID>` | Pub/Sub 频道 | 任务状态变更事件（对标 EventBridge，订阅者实时接收） |

事件频道 payload：

```json
{ "taskId": "demo-1", "fromPhase": "Running", "toPhase": "Succeeded",
  "reason": "job succeeded", "timestamp": "2026-12-15T08:30:00Z" }
```

订阅方式：`SUBSCRIBE compute:events:<taskID>`（Redis 不可用时事件不发布，best-effort 不影响状态转移）。

---

## 8. 监控接入

### 8.1 指标清单

| 指标 | 类型 | 标签 | 说明 |
|---|---|---|---|
| `http_requests_total` | Counter | method, path, status | 请求量 |
| `http_inflight_requests` | Gauge | — | 在途请求 |
| `http_request_duration_seconds` | Histogram | method, path | 延迟分布 |
| `tasks_submitted_total` | Counter | — | 提交计数 |
| `tasks_by_phase` | Gauge | phase | 各阶段任务数 |
| `queue_depth` | Gauge | — | 队列积压 |
| `reconcile_total` | Counter | — | 对账成功次数 |
| `reconcile_errors_total` | Counter | — | 对账失败（集群故障信号） |
| `concurrency_in_use` | Gauge | group | 并发分组占用 |

### 8.2 Prometheus 抓取

生产配置 `deployments/prometheus.prod.yml` 使用单一 job `compute-server`（保持 Grafana 既有面板兼容），同时抓取 BFF 与全部领域角色，并统一带 Bearer token：

```yaml
scrape_configs:
  - job_name: compute-server
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/metrics_token # 由 deployments/.prometheus_metrics_token 只读挂载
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

抓取端点：`GET /metrics`（生产需 `Authorization: Bearer <OBSERVABILITY_METRICS_TOKEN>`；未配置 token 时按 fail-closed 返回 403）。开发/测试环境可通过配置放开。

### 8.3 Grafana

compose 已内置 provisioning 自动导入数据源与面板（`deployments/grafana/dashboards/compute-platform.json`，10 图）：
面板覆盖状态分布 / 队列深度 / 请求速率 / P95 延迟 / 提交吞吐 / 对账错误 / 在途请求 / 并发水位 / HTTP 错误速率（4xx/5xx）/ 对账吞吐。

---

## 9. 降级行为矩阵

| 故障 | 行为 | 接入方感知 |
|---|---|---|
| Redis 不可用 | submit 退化为直发 K8s（同步语义）；事件不发布；限流放行 | 无感，响应仍 201 |
| K8s 不可用 | 任务停 `Pending`，不报错 | phase 长期 Pending 即信号 |
| PG 不可用 | 启动 fail fast 拒绝启动 | 部署层告警 |
| 鉴权 secret 缺失/默认值 | 启动校验失败并拒绝启动 | 必须由环境变量注入随机长串，不存在免鉴权降级 |
| 终态任务超 TTL | 调度器自动从 PG 删除（task_event 保留审计） | 任务详情查询返回 404（属预期） |
| Webhook 回调失败 | best-effort，仅记日志 | 接入方需自行做幂等重试 |

---

## 10. 常见问题

**Q: 重复提交会创建多个 Job 吗？**
不会。`id` 是幂等键，Job 名固定；并发下 SQL `ON CONFLICT DO NOTHING` + Job 已存在检查双保险。

**Q: 任务一直 Pending？**
查 `queue_depth`（队列堵）与 `reconcile_errors_total`（集群故障）；无集群时 Pending 是预期。

**Q: 取消后 Job 还在跑？**
Running 的取消是标记语义（`cancel_requested`），对账循环按 K8s Job 终止收尾；最终 phase 为 Cancelled。

**Q: 终态任务多久从 K8s 消失？**
Job TTL 3600s 后自动清理；PG 数据保留 `scheduler.terminalTTLHours`（默认 24h），到期后调度器自动删除 task 行（task_event 审计记录永久保留），之后详情查询返回 404 属预期行为。

**Q: Failed 任务会自动重试吗？**
会。Failed 任务按指数退避（2^attempt 秒）自动重置为 Pending 重新调度，`attempt` 归零重新计数。重试次数由 K8s Job `backoffLimit` 与 PG `attempt` 共同约束。

**Q: 怎么接入任务状态实时通知？**
订阅 Redis 频道 `compute:events:<taskID>`，每次状态变更会收到一条事件 JSON（详见第 7 节）。

**Q: Gang Scheduling 怎么用？**
提交时设置 `gangSize` > 1（如 4），平台会同时为该任务分配 4 个并发名额，全部拿到才放行；任一拿不到则全部等待。适合分布式训练等需要 Pod 间通信的场景。

**Q: GPU 任务怎么提交？**
提交时在 `resources` 声明 `{"nvidia.com/gpu": "1"}`，平台自动设置 K8s 资源限制 + GPU 节点选择器。同时建议设置 `concurrencyGroup` 为 GPU 分组（如 `gpu-a100`），配合 `CONCURRENCY_LIMITS="gpu-a100:4"` 限制 GPU 并发数。

**Q: Cron 定时任务怎么配置？**
`POST /api/v1/cron` 创建，expression 为标准 5 字段 cron（分 时 日 月 周），到点自动创建任务。`scheduler.cronEnabled` 控制是否启用。

**Q: 怎么查看任务依赖关系？**
`GET /api/v1/tasks/{id}/dag` 返回以该任务为根的 DAG 图（节点 + 边），BFS 遍历所有 depends_on 下游任务。

**Q: CRD 和原生 Job 有什么区别？**
CRD 是声明式资源，用户只声明"想跑什么"（spec），Controller 负责调和"实际发生了什么"（status）。原生 Job 是命令式操作，Dispatch Worker 直接创建 Job。CRD 解耦了声明与执行，支持 Controller 自愈、状态回写、审计追踪等高级语义。

**Q: CRD 部署后 Controller 会自动运行吗？**
会。Server 启动时自动启动 Controller 调和循环（`go k8s.RunController(...)`），5s ticker 扫描所有 Task CRD，确保底层 Job 存在且状态同步。无需额外部署。

**Q: Helm 部署后需要手动跑迁移吗？**
默认不需要。Helm Chart 内置迁移 Job（`migrate.enabled=true` 时作为 post-install / pre-upgrade hook 执行 `server -migrate`，内嵌全部 46 个 SQL 迁移且幂等）；仅当显式关闭 `migrate.enabled` 时才需手工按序执行 `migrations/*.sql`。

**Q: Helm 部署怎么配置 JWT 密钥？**
`--set server.extraEnv.AUTH_SECRET=<随机长串>`（或通过已有 Secret 注入）；后端启动强制校验 `AUTH_SECRET` 非空且非公开默认值，未设置会直接拒绝启动，不存在 dev 免鉴权模式。
