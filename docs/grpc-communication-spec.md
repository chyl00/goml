# gRPC 跨服务通信规范

> 适用范围：拆分后各领域服务（task / training / inference / ide / governance）与 bff-gateway 之间的内部通信。
> 接口定义位于 `proto/<service>/v1/*.proto`。

---

## 一、目录与命名规范

```
proto/
├── common/v1/common.proto          # 公共类型：Empty / PageRequest / PageResponse / ErrorDetail
├── task/v1/task.proto              # TaskService
├── training/v1/training.proto      # TrainingService
├── inference/v1/inference.proto    # InferenceService + GatewayService
├── ide/v1/ide.proto                # IdeService
└── governance/v1/governance.proto  # GovernanceService
```

**规范**：
- package 命名：`<domain>.v1`（如 `task.v1`）；目录 `proto/<domain>/v1/`。
- `option go_package = "base/gen/<domain>/v1;<domain>v1";`。
- 字段命名采用 proto 官方 `snake_case`，经 gRPC-JSON transcoding 自动映射为 REST 的 `lowerCamelCase`（`timeout_seconds ↔ timeoutSeconds`），与现有 `types.go` 的 json tag 保持一致。
- 自由结构 JSON 字段（对应现有 `any`，如 `config/metrics/hyperparams/params/env_config`）在 proto 中以 `*_json` 字符串承载序列化后的 JSON 文本，避免 `google.protobuf.Struct` 带来的动态类型复杂度。
- 所有写请求携带客户端生成的 `id`（幂等键），与现有 REST 契约一致。
- 时间统一使用 RFC3339 字符串（`created_at`/`updated_at`），跨语言友好。

---

## 二、服务注册与发现

- **首选：Kubernetes 原生服务发现**
  - 每个服务部署为 `ClusterIP: None` 的 Headless Service（如 `task-service.compute.svc.cluster.local`）。
  - 客户端使用 gRPC `dns:///task-service.compute.svc.cluster.local:9090` resolver 解析全部 Pod IP，实现实例发现。
- **备选（非 K8s 环境）：Consul**
  - 服务启动时注册 `serviceName` + `health check`（gRPC health），客户端通过 Consul resolver 发现。
- **健康检查**：统一实现 `grpc.health.v1.Health`，注册 `Check`/`Watch`；K8s liveness/readiness 探针调用。

---

## 三、负载均衡

- **客户端负载均衡**：gRPC 默认 `round_robin`（`grpc.WithDefaultServiceConfig` 指定 `loadBalancingConfig: round_robin`），基于 DNS resolver 返回的 Pod 列表分发。
- **服务端负载均衡**：K8s Service 也可提供 L4 均衡，但推荐客户端 LB 以减少一跳并提升故障感知速度。
- **连接管理**：长连接复用；`MaxConnectionIdle`/`MaxConnectionAge` 控制优雅重连；配合 `keepalive` 探活。

```go
conn, _ := grpc.NewClient(
    "dns:///task-service.compute.svc.cluster.local:9090",
    grpc.WithTransportCredentials(creds),
    grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
)
```

---

## 四、超时与截止时间（Deadline）

- **强制**：所有 RPC 必须设置 `context.WithTimeout`；服务端通过 unary/stream interceptor 检查剩余 deadline，超时返回 `DEADLINE_EXCEEDED`。
- **默认值（可按方法覆写）**：

| 场景 | 默认 Deadline |
|------|---------------|
| 普通读（Get/List） | 2s |
| 普通写（Create/Update/Delete） | 5s |
| 跨服务编排写（如实验运行触发训练） | 10s |
| 流式响应（日志/进度/对话） | 连接级 keepalive，空闲 30s 断开 |

- BFF 对外的 HTTP 超时应 ≥ 下游 gRPC deadline 之和（含重试预算）。

---

## 五、重试与幂等

- **可重试状态码**：`UNAVAILABLE`、`DEADLINE_EXCEEDED`、`RESOURCE_EXHAUSTED`（仅当服务端明确可重试）；**不重试**：`INVALID_ARGUMENT`、`NOT_FOUND`、`PERMISSION_DENIED`、`ALREADY_EXISTS`。
- **重试策略**：指数退避 + 抖动（如 100ms → 200ms → 400ms，最大 3 次），总重试预算不超过 deadline。
- **幂等保障**：所有写 RPC 以请求 `id` 为幂等键（服务端 `INSERT ... ON CONFLICT DO NOTHING` / 幂等查询后返回），重试不会产生重复数据。
- 可通过 gRPC service config 声明重试策略：

```json
{
  "methodConfig": [{
    "name": [{"service": "task.v1.TaskService"}],
    "retryPolicy": {
      "maxAttempts": 3,
      "initialBackoff": "0.1s",
      "maxBackoff": "0.4s",
      "backoffMultiplier": 2,
      "retryableStatusCodes": ["UNAVAILABLE", "DEADLINE_EXCEEDED"]
    }
  }]
}
```

---

## 六、熔断与限流

- **客户端熔断**：连续失败（`UNAVAILABLE`/`DEADLINE_EXCEEDED`）达到阈值打开熔断，半开探测恢复（可复用 `internal/provider/breaker.go` 思路，通过 gRPC interceptor 实现）。
- **服务端限流**：沿用 `internal/ratelimit`（令牌桶）与 `internal/limiter`（并发信号量），在 gRPC interceptor 中按方法/租户限流，超限返回 `RESOURCE_EXHAUSTED`。

---

## 七、安全

- **传输层**：服务间 mTLS（SPIFFE/SPIRE 或 cert-manager 签发证书），`credentials.NewTLS`。
- **身份透传**：BFF 校验用户 JWT 后，将用户身份写入 gRPC metadata（`x-user-id`、`x-user-roles`、`x-project`），下游服务做服务级 RBAC 校验；不信任客户端直传。
- **审计**：写操作由服务端发布事件，`governance-service` 异步落 `audit_log`。

---

## 八、错误模型与状态码映射

统一通过 gRPC status + `ErrorDetail`（`common.v1.ErrorDetail`，随 `status.WithDetails` 返回）承载业务错误，映射现有 `errcode` 与 HTTP 状态：

| gRPC Status | HTTP（BFF 输出） | errcode | 典型场景 |
|-------------|------------------|---------|----------|
| `OK` | 200/201 | 0 | 成功 |
| `INVALID_ARGUMENT` | 422 | ErrInvalidRequest | 参数校验失败 |
| `NOT_FOUND` | 404 | ErrNotFound | 资源不存在 |
| `ALREADY_EXISTS` | 409 | ErrConflict | 幂等冲突/重名 |
| `FAILED_PRECONDITION` | 409 | ErrIllegalTransition | 状态机非法迁移 |
| `UNAUTHENTICATED` | 401 | ErrUnauthorized | 未认证 |
| `PERMISSION_DENIED` | 403 | ErrForbidden | RBAC 拒绝 |
| `RESOURCE_EXHAUSTED` | 429 | ErrRateLimited | 限流/配额超限 |
| `DEADLINE_EXCEEDED` | 504 | ErrTimeout | 下游超时 |
| `UNAVAILABLE` | 503 | ErrServiceUnavailable | 依赖不可用（K8s/Redis/MLflow） |
| `INTERNAL` | 500 | ErrInternal | 未知内部错误 |

> 与现有 `internal/errcode` + `handler/errorx.go` 的 `WriteLogicError` 映射保持一致。

---

## 九、可观测性

- **追踪**：BFF 与各服务接入 `go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc`，自动传播 `traceparent`；沿用 `internal/tracing`。
- **指标**：gRPC interceptor 采集 `rpc_server_duration_ms`、`rpc_client_duration_ms`、`rpc_errors_total`（按 method/status 维度），接入现有 Prometheus（`internal/metrics`）。
- **日志**：结构化日志携带 `trace_id`、`span_id`、`rpc_service`、`rpc_method`、`peer`。

---

## 十、流式 RPC 约定

| 场景 | RPC | 说明 |
|------|-----|------|
| 任务/训练日志 | `StreamTaskLogs` / `StreamTrainingLogs` | server streaming，`LogChunk{data, eof}` |
| 任务进度 | `StreamTaskProgress` | server streaming，`ProgressEvent{type, data}` |
| 对话推理 | `GatewayService.ChatCompletions` | server streaming，`ChatCompletionChunk{delta, done, ...}` |

流式 RPC 不启用自动重试；断线由客户端按游标/幂等键续传。

---

## 十一、代码生成与版本管理

```bash
# 依赖：protoc + protoc-gen-go + protoc-gen-go-grpc（或 buf）
buf generate            # 推荐：buf.yaml + buf.gen.yaml 统一生成到 gen/
# 或：
protoc -I proto \
  --go_out=gen --go_opt=paths=source_relative \
  --go-grpc_out=gen --go-grpc_opt=paths=source_relative \
  proto/**/v1/*.proto
```

**兼容性规则**：
- 字段编号只增不复用；删除字段需 `reserved`。
- 禁止修改已发布字段的类型/语义；破坏性变更需升 `v2` 包。
- CI 中执行 `buf breaking --against '.git#branch=main'` 做破坏性变更检测。
- 契约测试：为每个服务生成桩服务，验证 BFF 调用与既有 REST 契约一致。
