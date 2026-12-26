# 微服务拆分方案（业务边界 / 数据归属 / 依赖关系）

> 目标：基于现有单体（`cmd/server` + `internal/*`）的业务边界进行合理拆分，明确各服务职责、数据归属与依赖，配合 gRPC 作为跨服务通信机制，保持原有业务逻辑 100% 兼容。

---

## 一、拆分原则

1. **按业务域（DDD Bounded Context）拆分**，而非按技术层拆分；每个服务拥有独立的数据表与生命周期。
2. **高内聚低耦合**：服务内部沿用现有 `handler → logic → store → model` 分层；跨服务只通过 gRPC 契约交互，禁止跨服务直连数据库。
3. **数据归属单一**：每张表只归属一个服务（见 §三），其他服务通过 RPC 读取。
4. **兼容优先**：对外 REST 契约（`/api/v1/*`）与 `/web` 静态资源保持不变，由 BFF 聚合，前端零改动。
5. **渐进迁移**：先模块化分包（单体内部边界清晰）→ 抽取 gRPC 服务端 → 按域独立部署（Strangler Fig 绞杀者模式）。

---

## 二、服务清单与职责边界

| 服务 | 职责 | 主要 RPC（proto） | 运行组件 |
|------|------|-------------------|----------|
| **bff-gateway**（对外入口） | 对外 REST `/api/v1/*`、静态资源 `/web`、JWT 认证/RBAC、限流、聚合调用各领域服务、OpenAI 兼容 `/v1/*` 转发 | 无（消费各服务） | go-zero `rest.Server`、`WithFileServer`、`ratelimit`、`auth` |
| **task-service** | 算力任务：任务提交/取消/查询/日志/进度、定时任务、任务模板、队列、集群、调度器、任务 CRD 控制器 | `TaskService` | `scheduler`、`k8s` Task/Training 控制器中任务部分 |
| **training-service** | 训练与实验：训练作业、流水线编排、MLflow 集成、模型版本（M1）、实验数据（M2）、导出（M3） | `TrainingService` | `k8s` Training 控制器、`mlflow`、pipeline 循环 |
| **inference-service** | 推理与网关：推理服务生命周期、网关路由/Canary/熔断/语义缓存、用量计费、API Key、评测、Playground | `InferenceService`、`GatewayService` | `gateway`、`provider`、`k8s` Inference 控制器 |
| **ide-service** | 在线 IDE：工作空间、仓库、文件、版本控制、实验运行、AI 辅助 | `IdeService` | 无（纯 CRUD + 触发 training-service） |
| **governance-service** | 治理：多租户项目（K8s namespace 配额）、审计日志、仪表盘、收藏、Webhook 模板 | `GovernanceService` | 无（消费事件写审计） |

> 共享基础设施（不单独成服务）：PostgreSQL（按服务分 schema/库）、Redis（队列/限流/缓存/事件总线）、事件总线 `eventbus`（当前 Redis Pub/Sub，可平滑替换为 Kafka/NATS）。

---

## 三、数据归属（每表仅属一个服务）

| 服务 | 拥有数据表 |
|------|-----------|
| task-service | `task`、`cron_job`、`task_template`、`queue`、`cluster`、`task_sensor` |
| training-service | `training_job`、`training_pipeline`、`training_pipeline_step`、`model_version`、`experiment_data`、`export_job` |
| inference-service | `inference_service`、`inference_api_key`、`inference_usage`、`inference_request_log`、`inference_evaluation` |
| ide-service | `workspace`、`repository`、`repo_file`、`repo_commit`、`experiment_run` |
| governance-service | `project`、`audit_log`、`dashboard`、`favorite`、`webhook_template` |

**跨服务数据访问规则**：
- 需要其他域的数据时，通过 gRPC 读取，不直连对方表。
- 高读低写数据（如 project 配额、模型版本元数据）可在调用方做短 TTL 缓存（Redis），失效由事件驱动。

---

## 四、依赖关系与数据流

```
                       ┌──────────────────────────────┐
                       │        Web UI (Vue 3)        │
                       └──────────────┬───────────────┘
                                      │ HTTP /api/v1, /web
                                      ▼
                       ┌──────────────────────────────┐
                       │      bff-gateway (REST)      │
                       │  auth/JWT · RBAC · ratelimit │
                       └──┬─────┬─────┬─────┬─────┬───┘
             gRPC ┌────────┘     │     │     │     └────────┐ gRPC
                  ▼              ▼     ▼     ▼              ▼
        ┌──────────────┐ ┌──────────────┐ ┌──────────────┐ ┌──────────────┐ ┌──────────────────┐
        │ task-service │ │training-svc  │ │inference-svc │ │  ide-service │ │ governance-svc   │
        └──────┬───────┘ └──┬─────┬─────┘ └──┬───────────┘ └──────┬───────┘ └────────┬─────────┘
               │            │     │          │                    │                  │
               │            │     └──────────┼─── gRPC(触发任务) ─┘                  │
               │            │                │                    │                  │
               ▼            ▼                ▼                    ▼                  ▼
           ┌─────────────────────────────────────────────────────────────────────────────┐
           │  PostgreSQL（按服务 schema 隔离） · Redis（队列/限流/缓存/事件） · K8s · MLflow  │
           └─────────────────────────────────────────────────────────────────────────────┘
```

**依赖方向（保持无环）**：
- `bff-gateway → 所有领域服务`（只读/写入编排）。
- `ide-service → training-service`（实验运行触发训练作业，gRPC 调用 `TrainingService.SubmitTraining`）。
- `training-service → task-service`（流水线中的数据准备/评估步骤复用任务执行，gRPC 调用 `TaskService.SubmitTask`）。
- `inference-service` 独立（网关运行时不反向依赖其他服务）。
- `governance-service` 作为审计消费者：订阅各服务事件（`eventbus`），异步写 `audit_log`；其他服务不反向依赖它。
- 所有服务 → `governance-service` 的配额查询为只读、可缓存。

**数据流类型**：
1. **同步请求流**：Web → BFF →（gRPC）领域服务 → DB/K8s/MLflow。
2. **流式响应**：日志（`StreamTaskLogs`/`StreamTrainingLogs`）、任务进度（`StreamTaskProgress`）、对话（`ChatCompletions`）采用 gRPC server streaming。
3. **异步事件流**：状态迁移（任务/训练终态、推理发布）发布到 `eventbus`，由 `governance-service`（审计）与 `webhook` 投递消费。
4. **后台循环**：`scheduler`（task-service）、pipeline 循环（training-service）、inference 对账（inference-service）各自独立进程/协程，不跨服务。

---

## 五、迁移策略（分阶段，兼容优先）

| 阶段 | 内容 | 兼容性保障 |
|------|------|-----------|
| P0 模块化分包 | 在现有单体内部按上述服务边界整理包结构（如 `internal/task`, `internal/training`…），明确 store 按聚合拆分 | 不改对外 REST，构建与冒烟通过 |
| P1 契约先行 | 落地 `proto/*/v1/*.proto`（已完成），生成 Go 桩代码，定义 gRPC 服务端骨架 | proto 字段与现有 json tag 一一映射 |
| P2 内部 gRPC 化 | BFF 仍为单体进程，但 handler 改为通过本机 gRPC 调用各服务实现（进程内监听或 Unix socket） | 行为等价，可灰度切流 |
| P3 独立部署 | 各服务拆分独立二进制与 Helm chart，接入服务注册发现与负载均衡；数据库按 schema 隔离 | BFF 契约不变，前端零改动 |
| P4 清理 | 移除 BFF 内的领域 logic/store 直连，仅保留聚合与鉴权；统一可观测性 | 全量回归 + 冒烟 + 契约测试 |

**数据一致性**：
- 强一致：服务内部单库事务（沿用现有 `store`）。
- 最终一致：跨服务状态通过事件补偿（如推理发布 → 通知审计/计费）；写操作均带客户端 `id` 幂等键，重试安全。
- 分布式事务：优先避免；确需时采用 Saga（编排式，由 BFF 或领域服务编排）。

---

## 六、可观测性与运维

- **链路追踪**：沿用 `internal/tracing`（OpenTelemetry），gRPC 拦截器自动注入/提取 `traceparent`，BFF→服务→DB 全链路贯通。
- **指标**：沿用 `internal/metrics`（Prometheus），各服务暴露 `/metrics`，按 `service` 标签聚合；告警规则复用 `deployments/alerting-rules.yml`。
- **日志**：结构化日志统一携带 `trace_id`/`service`/`rpc_method`。
- **健康检查**：每服务实现 `grpc.health.v1.Health`，K8s liveness/readiness 探针接入。

---

## 七、风险与对策

| 风险 | 对策 |
|------|------|
| 拆分引入网络延迟 | 同集群内 gRPC + 连接复用；热点读加 Redis 缓存；BFF 侧并发聚合 |
| 跨服务调用失败放大 | 超时 + 重试 + 熔断（见 `docs/grpc-communication-spec.md`）；幂等键保证重试安全 |
| 数据迁移不一致 | 按 schema 隔离 + 双写校验期 + 事件补偿；迁移前全量备份 |
| 契约漂移 | proto 单一事实源 + buf breaking 检测 + 契约测试纳入 CI |
| 运维复杂度上升 | Helm 统一部署、共享基础设施、统一可观测性栈 |
