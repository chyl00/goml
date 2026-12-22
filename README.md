# Mini Compute Platform

![CI](https://img.shields.io/github/actions/workflow/status/chyl00/goml/ci?branch=main&label=CI&style=for-the-badge)
![Go](https://img.shields.io/badge/Go-1.25-00ADD8?style=for-the-badge)
![K8s](https://img.shields.io/badge/Kubernetes-CRD%20%2B%20Operator-326CE5?style=for-the-badge)
![Grafana](https://img.shields.io/badge/Grafana-10%20%E9%9D%A2%E6%9D%BF-F46800?style=for-the-badge)

> 通用计算平台 —— 对标 AWS Batch / Argo Workflows 的学习型实现
> **提交容器化任务 → 队列派发 → K8s Job 执行 → 状态回写 → 全程可观测**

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

---

## 🧰 技术栈

| 层 | 选型 |
|---|---|
| HTTP 框架 | go-zero（types / svc / handler / logic / store 五层） |
| 状态存储 | PostgreSQL（状态机 + 事件审计） |
| 队列 / 限流 / 幂等 | Redis（BRPOP / 信号量 / 终态缓存） |
| 执行引擎 | Kubernetes（Task CRD + Operator Controller → Job/Pod） |
| 可观测 | Prometheus（9 指标）+ Grafana（10 面板） |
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
| Grafana | http://localhost:3000 | 匿名登录，大盘自动导入 |
| Prometheus | http://localhost:9090 | 指标与告警规则 |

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
cmd/server/         入口：装配 + 三个后台循环（metrics/dispatch/reconcile）
internal/
  handler/          go-zero handler 层（薄壳：参数绑定 + 路由注册）
  logic/            业务逻辑层
  store/            PG 数据访问（task / user 仓储）
  k8s/              client-go：CRD 下发 + Operator Controller + Job 查询
  queue/            Redis 队列（BRPOP）
  limiter/          并发分组限流（Redis 信号量）
  ratelimit/        API 限流中间件（令牌桶）
  auth/             JWT 签发/解析 + RBAC 中间件
  metrics/          Prometheus 指标 + HTTP 中间件
  eventbus/        事件发布（状态变更广播）
  errcode/          统一错误码（枚举 + HTTP 映射）
  constants/        集中常量（API 前缀 / Redis key / devToken）
migrations/         12 个 SQL 迁移（task / task_event / cron / template / sensor / audit / cluster / users…）
deployments/        Dockerfile / docker-compose / CRD / Grafana provisioning
helm/               Helm Chart（PG / Redis / server / HPA / ServiceMonitor）
tests/              集成测试（REST API + PG 状态机）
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
```
