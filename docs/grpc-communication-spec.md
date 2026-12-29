# gRPC 通信规范与契约说明

- 项目：ML Platform（Go 后端 + Vue 3 WebUI，仓库 `/home/<deploy-user>/goproject/src/base`）
- 文档版本：v2.3（2026-12-29，按当前实现同步）
- 日期：2026-12-29
- 适用范围：BFF 与 7 个领域服务之间的内部同步/流式通信；不改变现有对外 REST / OpenAI 兼容接口
- 配套文档：
  - [微服务拆分与数据归属方案](./microservice-split.md)

---

## 1. 范围与基本原则

1. **契约优先（Contract-first）**：所有跨服务接口先定义在 `proto/`，再生成 `gen/` 桩代码；手写业务代码不得修改生成文件。
2. **现有对外契约不变**：浏览器/第三方仍使用 `/api/v1/**`（REST/SSE）与 `/v1/**`（OpenAI 兼容）；gRPC 仅承载 BFF→服务、服务→服务通信。
3. **默认安全**：生产必须 TLS/mTLS（`ClientConfig.TLS != nil` 且 `Insecure=false`）；明文 `Insecure=true` 仅允许本地/测试使用。
4. **超时与有限重试**：每个 RPC 有默认超时；只对显式声明可重试的幂等调用重试，写操作默认不重试。
5. **数据归属隔离**：服务只能访问自有表，不能通过 gRPC 要求其他服务执行跨域事务；跨服务一致性依赖幂等键 + 事件（详见拆分文档）。
6. **向后兼容演进**：`v1` 包内只做增量修改；破坏性变更升 `v2`，旧版本至少保留一个迁移窗口。

---

## 2. 目录结构、工具链与生成链路

### 2.1 目录布局

```
proto/
  common/v1/common.proto            # 公共消息：Empty/PageRequest/PageResponse/ErrorDetail/RequestMeta
  buf.yaml / buf.gen.yaml           # buf lint/breaking 与生成配置
  identity/v1/identity.proto        # IdentityService（1 RPC：ValidateToken）
  task/v1/task.proto                # TaskService（8 RPC：任务/集群）
  training/v1/training.proto        # TrainingService（4 RPC）
  modelasset/v1/modelasset.proto    # ModelAssetService（6 RPC）
  inference/v1/inference.proto      # InferenceService（3 RPC）+ GatewayService（2 RPC）
  ide/v1/ide.proto                  # IdeService（2 RPC）
  governance/v1/governance.proto    # GovernanceService（3 RPC）
gen/                                # protoc 生成物，go_package 前缀 base/gen/...
  common/v1/common.pb.go
  identity/v1/identity.pb.go, identity_grpc.pb.go
  ...（共 15 个生成文件）
internal/grpcx/                     # 通信基础包（客户端/服务端/健康检查/拦截器）
docs/openapi.yaml                   # 北向 REST 契约（与本规范互补）
```

### 2.2 版本与命令

- `libprotoc` 3.21.12；`protoc-gen-go` v1.36.10；`protoc-gen-go-grpc` 1.5.1。
- `go_package` 规则：`base/gen/<service>/v1;<service>v1`（如 `base/gen/task/v1;taskv1`）；common 为 `base/gen/common/v1;commonv1`。
- 生成/校验命令（仓库根目录执行）：

```bash
# 校验 proto 语法 + import，并确认生成桩可编译
make proto-check
# 等价于：
protoc -I proto -I /usr/include --descriptor_set_out=/dev/null --include_imports proto/*/v1/*.proto
go build ./gen/...

# 重新生成 Go 桩代码（清空 gen 后重生成）
make proto
```

- `common.v1.Empty`：仓库 vendor 中未包含 `google.golang.org/protobuf/types/known/emptypb`，因此空响应统一使用自定义 `common.v1.Empty`，不引入额外依赖。
- Proto 中自由结构（原后端 `any`/JSON）统一使用 `google.protobuf.Struct`；时间统一 `google.protobuf.Timestamp`（UTC）；禁止用字符串塞 JSON。

---

## 3. 公共契约 `common.v1`

文件：`proto/common/v1/common.proto`，包名 `common.v1`。

| 消息 | 字段 | 说明 |
|---|---|---|
| `Empty` | — | 无返回体的写操作响应（如 DELETE、ResetPassword、RevokeAPIKey） |
| `PageRequest` | `int32 limit = 1`、`int32 offset = 2` | 与 `util.NormalizeListLimit` 对齐：`limit <= 0` 或 `> 200` 回落默认 50；`offset < 0` 回落 0 |
| `PageResponse` | `int32 total = 1`、`int32 limit = 2`、`int32 offset = 3` | 分页元数据 |
| `ErrorDetail` | `int32 code = 1`、`string message = 2`、`string trace_id = 3`、`string reason = 4` | 随 gRPC `status details` 返回；`code` 对应现有 `errcode.ErrCode`，`reason` 为机器可读原因（如 `IDEMPOTENT_CONFLICT`） |
| `RequestMeta` | `string request_id = 1`、`string idempotency_key = 2`、`string user_id = 3`、`repeated string roles = 4`、`string client_ip = 5` | 调用上下文，显式透传到领域服务，用于审计、归属校验与幂等 |

**上下文约定**：

- BFF/入口服务在 gRPC metadata 中写入：`mcp-request-id`、`mcp-user-id`、`mcp-roles`（逗号分隔或重复 key，由调用方统一）、`mcp-client-ip`；同时将关键字段填入各写请求的 `RequestMeta`。
- 业务服务必须同时校验 metadata/RequestMeta 的认证信息与资源归属（例如 workspace/repo 是否属于该 `user_id`，非 admin 不允许越权）；**不能因为内网流量而跳过权限校验**。
- `request_id` 贯穿 BFF、gRPC、日志与 `ErrorDetail.trace_id`；缺失时由服务端生成并回写日志上下文。

---

## 4. 服务与 RPC 全量清单

共 **8 个 gRPC service 定义**（分布在 7 个服务包，inference 包含控制面与数据面两个 service），合计 **28 个真实跨服务 RPC**（其余 REST 业务能力不经 gRPC 暴露；消息定义暂保留以减少调用方迁移风险）。

### 4.1 服务总表

| 服务包 | gRPC Service | RPC 数 | 领域职责 | 数据归属表数 |
|---|---|---:|---|---:|
| `identity.v1` | `IdentityService` | 10 | 登录注册、令牌校验、用户与角色 | 3 |
| `task.v1` | `TaskService` | 20 | 任务、日志/进度流、Cron、模板、集群、统计 | 7 |
| `training.v1` | `TrainingService` | 12 | 训练任务、日志流、成本预估、训练流水线 | 4 |
| `modelasset.v1` | `ModelAssetService` | 24 | 模型版本/消融、实验数据/血缘、导出、MLflow 适配 | 4 |
| `inference.v1` | `InferenceService` | 11 | 推理控制面：部署、扩缩容、发布/回滚、评测 | 5（共享 inference 域） |
| `inference.v1` | `GatewayService` | 15 | OpenAI 兼容数据面：Chat 流、模型、批量、用量、API Key、Playground | 同上 |
| `ide.v1` | `IdeService` | 27 | 工作空间/仓库/文件/提交/回滚/实验运行/AI 辅助 | 5 |
| `governance.v1` | `GovernanceService` | 17 | 项目、审计、仪表盘、收藏、Webhook 模板、评测编排、QuickStart | 7 |

### 4.2 全量 RPC 清单

#### IdentityService（`proto/identity/v1/identity.proto`，10）

`Login`、`Register`、`ForgotPassword`、`ResetPassword`、`GetCurrentUser`、`ListUsers`、`CreateUser`、`UpdateUserRoles`、`ListRoles`、`ValidateToken`

#### TaskService（`proto/task/v1/task.proto`，20）

`SubmitTask`、`GetTask`、`ListTasks`、`CancelTask`、`StreamTaskLogs`（server stream）、`StreamTaskProgress`（server stream）、`GetTaskDAG`、`GetTaskStats`、`CreateCronJob`、`GetCronJob`、`ListCronJobs`、`DeleteCronJob`、`CreateTemplate`、`GetTemplate`、`ListTemplates`、`DeleteTemplate`、`GetTemplateGallery`、`CreateCluster`、`ListClusters`、`DeleteCluster`

#### TrainingService（`proto/training/v1/training.proto`，12）

`SubmitTraining`、`GetTraining`、`ListTrainings`、`CancelTraining`、`RetryTraining`、`CloneTraining`、`StreamTrainingLogs`（server stream）、`EstimateTrainingCost`、`SubmitPipeline`、`GetPipeline`、`ListPipelines`、`RetryPipeline`

#### ModelAssetService（`proto/modelasset/v1/modelasset.proto`，24）

`CreateModelVersion`、`GetModelVersion`、`ListModelVersions`、`CompareAblationGroup`、`ListAblationGroups`、`ArchiveModelVersion`、`CreateExperimentData`、`GetExperimentData`、`ListExperimentData`、`FindExperimentDataByModel`、`GetExperimentDataLineage`、`CreateExport`、`GetExport`、`ListExports`、`DownloadExport`（server stream）、`RegisterModelFromRun`、`ListRegisteredModels`、`ListRegisteredModelVersions`、`CompareRegisteredModelVersions`、`TransitionModelStage`、`ListExperiments`、`ListExperimentRuns`、`CompareExperimentRuns`、`GetRun`

#### InferenceService（`proto/inference/v1/inference.proto`，11）

`SubmitInferenceService`、`GetInferenceService`、`ListInferenceServices`、`UpdateInferenceService`、`DeleteInferenceService`、`ScaleInferenceService`、`ReleaseInferenceService`、`RollbackInferenceService`、`DeployModelVersion`、`GetInferenceLineage`、`Evaluate`

#### GatewayService（`proto/inference/v1/inference.proto`，15）

`ChatCompletions`（server stream）、`Models`、`BatchInference`、`GetBatchInference`、`GetGatewayStats`、`ListRequestLogs`、`ListUsage`、`GetUsageSummary`、`GetCanaryStats`、`ListProviders`、`ListModels`、`Playground`、`CreateAPIKey`、`ListAPIKeys`、`RevokeAPIKey`

#### IdeService（`proto/ide/v1/ide.proto`，27）

`CreateWorkspace`、`GetWorkspace`、`ListWorkspaces`、`UpdateWorkspace`、`DeleteWorkspace`、`CreateRepo`、`GetRepo`、`ListRepos`、`UpdateRepo`、`DeleteRepo`、`SaveFile`、`GetFile`、`ListFiles`、`DeleteFile`、`Mkdir`、`MovePath`、`CreateCommit`、`ListCommits`、`GetCommit`、`DiffCommit`、`RollbackCommit`、`CreateExperimentRun`、`GetExperimentRun`、`ListExperimentRuns`、`CancelExperimentRun`、`Assist`、`GetAssistConfig`

#### GovernanceService（`proto/governance/v1/governance.proto`，17）

`CreateProject`、`GetProject`、`ListProjects`、`UpdateProject`、`DeleteProject`、`ListAuditLogs`、`CreateDashboard`、`ListDashboards`、`CreateFavorite`、`ListFavorites`、`DeleteFavorite`、`CreateWebhookTemplate`、`ListWebhookTemplates`、`CreateEvaluation`、`ListEvaluations`、`GetEvaluation`、`GetQuickStart`

> 上述清单与 `proto/**`、`gen/**` 一一对应；新增/删除 RPC 必须同步更新本文档与拆分文档，并通过 `make proto-check`。

---

## 5. 接口设计规范

### 5.1 命名与消息约定

- 字段名使用 `snake_case`；BFF 负责与 REST `lowerCamelCase` JSON 互转，禁止直接暴露 proto 二进制给浏览器。
- 请求/响应消息命名：`<Verb><Resource>Request` / `<Verb><Resource>Response`；资源实体直接以资源名命名（如 `Task`、`ModelVersion`）。
- 分页列表统一返回 `List<Resource>sResponse { repeated <Resource> items = 1; common.v1.PageResponse page = 2; }`；分页入参统一 `common.v1.PageRequest page = 1`（无分页的列表用 `limit` 时保持各 proto 内定义一致）。
- 所有写请求（创建/更新/删除/状态变更）带 `common.v1.RequestMeta meta = 1`；只读请求按需带 `request_id`（多数通过 metadata 传入即可）。
- 枚举/状态字段保持与现有 REST 一致的字符串或枚举语义；不得在 proto 中改变既有状态机取值。
- 未知字段必须忽略（proto3 默认行为）；服务端不得因未知字段报错，保证灰度发布兼容。

### 5.2 状态码与错误模型

gRPC 状态码由服务端返回；同时可在 `status.WithDetails(&common.v1.ErrorDetail{...})` 携带业务错误码与追踪信息（字段以 `common.v1.ErrorDetail` 为准）。BFF 按下表映射为现有 REST `types.Envelope{code,message,data}`：

| gRPC Code | 典型场景 | BFF HTTP / `Envelope.code` | 客户端是否可重试（需幂等标记） |
|---|---|---|---|
| `OK` | 成功 | 200 + 数据 | — |
| `INVALID_ARGUMENT` | 参数校验失败、非法路径/ID | 422（`ErrInvalidRequest`） | 否 |
| `UNAUTHENTICATED` | 未登录、令牌无效/过期 | 401（`ErrUnauthorized`） | 否（刷新令牌后重新调用） |
| `PERMISSION_DENIED` | 越权访问他人工作空间/仓库/项目 | 403（`ErrForbidden`） | 否 |
| `NOT_FOUND` | 资源不存在 | 404（`ErrNotFound`） | 否 |
| `ALREADY_EXISTS` | 幂等键相同但业务键冲突 | 409（`ErrConflict`） | 否 |
| `FAILED_PRECONDITION` / `ABORTED` | 状态机非法迁移、并发冲突 | 409（`ErrConflict`） | 否（重新读取状态后决策） |
| `RESOURCE_EXHAUSTED` | 配额/并发/限流触发 | 429 或 503（`ErrRateLimited`/`ErrServiceUnavailable`） | 仅只读或带幂等键的写操作，按退避重试 |
| `DEADLINE_EXCEEDED` | 超过单次 RPC 超时 | 504（可映射 503/自定义网关超时） | 仅幂等调用（写操作需先按幂等键查询结果） |
| `UNAVAILABLE` | 下游不可用、连接失败、灰度下线 | 503（`ErrServiceUnavailable`） | 仅幂等调用（`grpcx` 默认重试码） |
| `INTERNAL` | 未预期错误、panic 恢复 | 500（`ErrInternal`） | 默认不重试（记录 `trace_id` 排查） |
| `UNIMPLEMENTED` | 旧服务尚未实现新 RPC | 501 或 500 | 否 |

**错误返回规范**：

1. 禁止把内部堆栈、SQL、密钥、宿主路径写入 `message`；日志记录完整错误并用 `request_id` 关联。
2. 业务错误必须显式区分：用 `status.Error(codes.Xxx, "safe message")`，需要机器判断时附带 `ErrorDetail.code/reason`。
3. 资源归属校验失败统一返回 `PERMISSION_DENIED`（不泄露资源是否存在）；不存在返回 `NOT_FOUND`。
4. 幂等冲突返回 `ALREADY_EXISTS` 或 `FAILED_PRECONDITION`，并在 `ErrorDetail.reason` 标注 `IDEMPOTENT_CONFLICT`。

### 5.3 幂等与重试语义

- **幂等键**：写操作优先使用业务资源 ID（如 `experiment_run.id`、`model_version` 请求中的 ID）或 `RequestMeta.idempotency_key`；服务端必须对相同幂等键返回同一结果，不得重复创建/扣费。
- **重试开关**：`internal/grpcx` 默认**不重试**；仅当调用方用 `grpcx.WithRetryable(ctx)` 显式标记“只读或已带幂等键的写操作”时，才按 `RetryConfig` 重试。
- **默认策略**（`grpcx.DefaultRetryConfig()`）：`MaxAttempts=3`（含首次）、`InitialBackoff=100ms`、`MaxBackoff=1s`、`BackoffMultiplier=2.0`、可重试码 `UNAVAILABLE` 与 `RESOURCE_EXHAUSTED`。
- **超时**：客户端默认每次尝试 3s（`ClientConfig.Timeout`）；若调用方 ctx 剩余 deadline 更短，则尊重调用方 deadline。写操作重试前应确保业务幂等；非幂等写（如创建任务且无幂等键）禁止调用 `WithRetryable`。
- **非幂等场景**：`SubmitTraining`、`SubmitTask`、`CreateExperimentRun`、`CreateExport`、`CreateAPIKey`、`CreateEvaluation` 等写 RPC 仅在其 ID/幂等键被服务端持久化去重时才可标记可重试；否则重试由上层显式查询状态后决定。

### 5.4 流式 RPC 约定

| Service | Stream RPC | 用途 | 约束 |
|---|---|---|---|
| TaskService | `StreamTaskLogs`、`StreamTaskProgress` | 任务日志/结构化进度 | 客户端 ctx 控制生命周期；断线由调用方携带 offset/游标续传（若请求含游标字段）；流式不自动重试 |
| TrainingService | `StreamTrainingLogs` | 训练日志 | 同上 |
| GatewayService | `ChatCompletions` | OpenAI 兼容流式输出 | BFF 转为 SSE/HTTP chunked；需正确转发 `finish_reason` 与 usage（按现有 OpenAI 契约） |
| ModelAssetService | `DownloadExport` | 导出包分块下载（`stream ExportChunk`） | 大文件分块传输；BFF 流式转发并设置下载文件名；不缓存整包到内存 |

- 流式 RPC 默认**不施加客户端超时**（`ClientConfig.StreamTimeout <= 0` 时仅由调用方 ctx 控制），避免长日志/大文件被 3s 默认超时截断；调用方应传入可取消 ctx 并在客户端断开时取消流。
- 流式调用不做自动重试；业务方若需续传，应在请求消息中携带 offset/游标并在服务端保证可重放。
- 流内业务错误用 gRPC trailer 的 status 返回；已发送部分数据后失败时，BFF 需按协议终止对端响应并记录日志。

### 5.5 版本兼容规则

1. 包版本（`*.v1`）内允许：新增字段（使用新字段号）、新增 RPC、新增枚举值（消费方需容忍未知值）、新增 message；禁止修改已有字段号/类型/语义、删除字段、重命名字段、修改既有 RPC 的请求/响应类型。
2. 删除字段必须先 `reserved` 字段号与名称，至少保留一个发布周期；不得复用已删除字段号。
3. 破坏性变更（如改变分页语义、改变错误语义、删除 RPC）必须新建 `v2` 包并双跑迁移，BFF 按服务版本路由；`v2` 稳定后再下线 `v1`。
4. 生成物（`gen/**`）必须与 `proto/**` 同步提交或由 CI 统一生成；PR 修改 proto 时必须同时更新受影响的文档与桩代码，CI 执行 `make proto-check`。

---

## 6. 通信安全与元数据规范

### 6.1 元数据（Metadata）

| Key | 示例 | 写入方 | 用途 |
|---|---|---|---|
| `x-request-id` | `req-7f3a...` | 调用方 / gRPC 拦截器 | 全链路日志、审计、错误追踪（缺失时生成并写回响应） |
| `traceparent` / `tracestate` | W3C TraceContext | OTel 拦截器 | 跨进程追踪上下文传播 |
| `x-internal-token` | `<INTERNAL_RPC_TOKEN>` | 服务间调用方 | 服务间 gRPC 认证，认证后注入 `Internal=true` 主体；独立于 `AUTH_SECRET`，生产必填 |
| `authorization` | `Bearer <jwt>` | 携带用户身份的调用方 | 校验签名/有效期/`token_version` 后注入 claims，并按方法级权限表做 RBAC |
| `grpc-timeout` | 由 gRPC 运行时生成 | 客户端 | Deadline 传播 |

> `RequestMeta` 消息仍可携带 `request_id/user_id/roles/idempotency_key/client_ip` 等业务上下文，但认证以 metadata 中的 `x-internal-token` 或 `authorization: Bearer <jwt>` 为准；health 检查接口免鉴权，未登记权限的方法默认拒绝。

- 禁止把密码、API Key 明文、JWT 私钥、数据库 DSN 放入 metadata 或 `RequestMeta`。
- 服务端应从可信 metadata 中读取 `user_id/roles`，同时以 `RequestMeta` 字段交叉校验；若两者不一致，按 `UNAUTHENTICATED`/`PERMISSION_DENIED` 拒绝。

### 6.2 传输安全

- **开发/测试/单测**：允许 `ClientConfig{Insecure: true}`（明文，`insecure.NewCredentials()`），仅用于本机回环/静态 Endpoints；禁止在共享环境默认开启。
- **预发/生产**：强制 mTLS（`grpcx.LoadServerTLSConfig` 要求并校验客户端证书、`LoadClientTLSConfig` 校验服务端并出示客户端证书，最低 TLS 1.2）；生产配置校验 `grpcTls.enabled=true` 且证书路径非空，启动时提前校验证书可读有效；compose 通过 `scripts/gen_grpc_mtls_certs.sh` 生成 CA/server/client 证书并挂载 `/etc/grpc-tls`，证书轮换替换文件后重启即可。
- **网络边界**：K8s NetworkPolicy 只允许 BFF 与白名单依赖方访问服务端口；数据面 `GatewayService` 与内部管理 RPC 可按端口/Service 隔离。
- **租户/用户隔离**：所有资源型 RPC 必须进行归属校验；列表类 RPC 必须按用户/项目过滤，不能依赖前端传参过滤。

---

## 7. 客户端与服务端通信基线：`internal/grpcx`

### 7.1 包能力总览

| 能力 | 实现 | 说明 |
|---|---|---|
| 服务发现 | `dns:///`（gRPC 内置 DNS resolver）+ 静态 `Endpoints` 列表（内置 `mcp-static` resolver） | `Endpoints` 非空时优先于 `Target`，便于本地开发/测试/多地址直连 |
| 负载均衡 | `round_robin`（默认）/ `pick_first` | 通过服务配置 `loadBalancingConfig` 下发；K8s Headless Service 下直接对 Pod 负载均衡 |
| 单次 RPC 超时 | `ClientConfig.Timeout`（默认 3s） | 若调用方 ctx deadline 更短则尊重调用方；超时自动 cancel |
| 可选重试 | `UnaryClientInterceptor` + `WithRetryable(ctx)` | 默认不重试；仅幂等调用标记后按 `RetryConfig` 退避重试，默认最多 3 次尝试 |
| 流式超时 | `ClientConfig.StreamTimeout` | 默认 0（不额外施加超时），长流由调用方 ctx 取消；流式不做自动重试 |
| 连接安全 | `TLS *tls.Config` 或 `Insecure bool` | 两者都未配置时 `NewClient` 直接报错，防止误用明文 |
| Keepalive | `KeepaliveConfig{Time,Timeout,PermitWithoutStream}` | `Time=0` 不启用；`Time>0` 时通过 `keepalive.ClientParameters` 注入 |
| 服务端基线 | `grpcx.NewServer(opts...)` | 内置 `RecoveryUnaryInterceptor`：handler panic 转 `codes.Internal`，避免进程崩溃 |
| 健康检查 | `grpcx.RegisterHealth(srv, "<service-name>")` | 注册标准 `grpc.health.v1.Health` 的 `Check`/`List`/`Watch`；返回 `*HealthServer` 支持 `SetServingStatus`/`Shutdown` |

### 7.2 `ClientConfig` 字段与默认值

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `ServiceName` | `string` | 空 | 下游服务名（日志/错误上下文），建议与 K8s service 同名，如 `task-service` |
| `Target` | `string` | 空 | gRPC target，如 `dns:///task-service.default.svc.cluster.local:9090` |
| `Endpoints` | `[]string` | nil | 静态地址（`host:port`）；非空时忽略 `Target`，使用内置 `mcp-static:///configured` resolver |
| `Timeout` | `time.Duration` | 3s | 每次 Unary 尝试超时 |
| `StreamTimeout` | `time.Duration` | 0（不施加） | 流式 RPC 超时；长流务必依赖调用方 ctx |
| `Balancer` | `string` | `round_robin` | 仅支持 `round_robin` / `pick_first`，其他值返回错误 |
| `Insecure` | `bool` | false | 仅开发/测试可用；与 `TLS` 都未设置时 `NewClient` 返回错误 |
| `TLS` | `*tls.Config` | nil | 生产必填（TLS/mTLS） |
| `Retry` | `RetryConfig` | `DefaultRetryConfig()` | `MaxAttempts=3`、`InitialBackoff=100ms`、`MaxBackoff=1s`、`BackoffMultiplier=2.0`、`RetryableCodes=[Unavailable,ResourceExhausted]` |
| `Keepalive` | `KeepaliveConfig` | 零值不启用 | `Time>0` 时启用客户端心跳 |

### 7.3 客户端示例

```go
package example

import (
	"context"
	"crypto/tls"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	taskv1 "base/gen/task/v1"
	"base/internal/grpcx"
)

func NewTaskClient(target string) (*grpc.ClientConn, taskv1.TaskServiceClient, error) {
	conn, err := grpcx.NewClient(grpcx.ClientConfig{
		ServiceName: "task-service",
		Target:      target, // 如 dns:///task-service.default.svc.cluster.local:9090
		Timeout:     3 * time.Second,
		Balancer:    "round_robin",
		TLS:         &tls.Config{MinVersion: tls.VersionTLS12},
		Retry:       grpcx.DefaultRetryConfig(),
		Keepalive: grpcx.KeepaliveConfig{
			Time:                30 * time.Second,
			Timeout:             5 * time.Second,
			PermitWithoutStream: false,
		},
	})
	if err != nil {
		return nil, nil, err
	}
	return conn, taskv1.NewTaskServiceClient(conn), nil
}

func GetTask(ctx context.Context, c taskv1.TaskServiceClient, id string) (*taskv1.Task, error) {
	// 只读查询：显式标记可重试（瞬时 Unavailable/ResourceExhausted 会自动退避重试）
	resp, err := c.GetTask(grpcx.WithRetryable(ctx), &taskv1.GetTaskRequest{Id: id})
	if err != nil {
		st, _ := status.FromError(err)
		switch st.Code() {
		case codes.NotFound:
			return nil, nil
		case codes.Unavailable, codes.DeadlineExceeded:
			// BFF 层转换为 503/504 并记录 request_id
		}
		return nil, err
	}
	return resp, nil
}
```

### 7.4 服务端示例与优雅下线

```go
package main

import (
	"net"
	"os"
	"os/signal"
	"syscall"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	taskv1 "base/gen/task/v1"
	"base/internal/grpcx"
)

func ServeTask(impl taskv1.TaskServiceServer) error {
	srv := grpcx.NewServer() // 内置 panic 恢复
	healthSrv := grpcx.RegisterHealth(srv, "task-service")
	taskv1.RegisterTaskServiceServer(srv, impl)

	lis, err := net.Listen("tcp", ":9090")
	if err != nil {
		return err
	}

	// 优雅下线：SIGTERM/SIGINT 到达时先置 NOT_SERVING，再 GracefulStop
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		healthSrv.SetServingStatus("task-service", healthpb.HealthCheckResponse_NOT_SERVING)
		healthSrv.Shutdown()
		srv.GracefulStop()
	}()
	return srv.Serve(lis)
}
```

### 7.5 服务发现与负载均衡

- **Kubernetes 生产**：使用 Headless Service（`clusterIP: None`）暴露每个服务的 gRPC 端口（建议 9090），客户端 target 为 `dns:///<service>.<namespace>.svc.cluster.local:9090`；`grpcx` 默认 `round_robin` 会在所有解析到的 Pod IP 间轮询。
- **本地/单机多实例/测试**：使用 `ClientConfig.Endpoints` 传入多个 `host:port`（内置 `mcp-static` resolver），无需修改 DNS/注册中心；测试已验证双地址分流。
- **DNS 刷新**：`dns:///` 由 gRPC 内置 DNS resolver 定期重解析（受客户端配置影响），Pod 扩缩后新地址自动进入 round_robin 列表。
- **失败处理**：目标地址暂时无法连接时，RPC 返回 `Unavailable`；仅 `WithRetryable` 标记的调用按 `RetryConfig` 退避重试，否则快速失败由 BFF 映射 503。

### 7.6 健康检查行为

`grpcx.RegisterHealth(srv, serviceName)` 的实现不依赖 `google.golang.org/grpc/health` 服务端包（当前 vendor 仅包含 `health/grpc_health_v1` 生成码），而是基于 `healthpb.UnimplementedHealthServer` 实现标准协议：

- `Check(service)`：已知服务返回当前状态；未知服务返回 `NOT_FOUND`；空服务名查询整体状态。
- `List()`：返回所有已注册服务状态快照。
- `Watch(service)`：立即返回当前状态（未知服务返回 `SERVICE_UNKNOWN`），之后状态变化或关闭时推送；`Shutdown()` 将全部服务置 `NOT_SERVING` 并关闭订阅者。
- 建议：启动时注册服务名为 `<k8s-service-name>`（如 `task-service`），同时默认给 `""` 设为 `SERVING`；readiness 探针调 `Check`，下线前置 `NOT_SERVING`。

---

## 8. 可观测性、超时预算与可靠性

### 8.1 超时预算建议

| 调用场景 | 建议单次超时 | 重试 | 说明 |
|---|---|---|---|
| 常规 BFF→服务 读/写 | 3s（默认） | 幂等调用最多 3 次，指数退避 | 快速失败优于长时间挂起；写操作必须幂等 |
| 训练提交/流水线提交 | 5~10s | 用幂等键查询/重试 | 提交可能触发 K8s 资源创建，适当放宽 |
| 模型版本查询/注册 | 3s | 幂等写最多 3 次 | 权重归档为本地/对象存储操作，大文件路径可异步化 |
| IDE AI 辅助 | 15~60s（由调用方 ctx 设定，可覆盖默认） | 不重试或仅一次 | 大模型调用波动大；BFF 单独配置超时，注意取消传播 |
| 导出下载/任务日志/聊天流 | 不设默认超时（调用方 ctx） | 不重试 | 时长不可控，依赖流控与客户端断开取消；详细续传由业务游标处理 |
| 健康检查 | 1s | 1 次 | 不重试，避免探针堆积 |

### 8.2 日志与链路追踪

- 全链路 W3C TraceContext：`tracing.Init` 始终注册 TraceContext/Baggage 传播器；HTTP 入口使用 `otelhttp`，gRPC 服务端/客户端拦截器 `grpcx` 自动 Extract/Start span 并把当前 span 的 traceparent 注入下游 metadata；BFF 代理 Transport、gateway 上游客户端、MLflow/AI Provider HTTP 客户端均接入 `otelhttp.NewTransport`。
- 每个请求在 BFF 生成/透传 `x-request-id`（gRPC metadata 同名字段），服务端记录结构化日志 `request_id`/`trace_id`；Prometheus 记录 `grpc_server_requests_total` 与 `grpc_server_request_duration_seconds`。
- 日志禁止打印密码、JWT 全文、API Key、Authorization metadata；敏感字段统一脱敏。

### 8.3 安全与权限检查清单

- [x] 客户端禁止 `TLS` 与 `Insecure` 都未配置（`NewClient` 显式报错）。
- [x] 默认不自动重试非幂等写，降低重复提交风险。
- [x] 服务端 panic 恢复为 `codes.Internal`，不泄露堆栈。
- [x] 服务端/客户端 mTLS 配置接入（`grpcx.LoadServerTLSConfig` / `LoadClientTLSConfig` + bootstrap 生产强制校验）。
- [x] 服务端 gRPC 拦截器校验内部 token / Bearer JWT 并注入 claims（资源归属校验由 logic 层按 claims 执行）。
- [ ] 审计事件 Outbox 与幂等消费（随 Phase 2 事件化落地）。

---

## 9. 验证记录

| 验证项 | 命令 | 结果 |
|---|---|---|
| proto 语法、import 与生成桩编译 | `make proto-check`（`protoc -I proto -I /usr/include --descriptor_set_out=/dev/null --include_imports proto/*/v1/*.proto` + `go build ./gen/...`） | 通过；8 个 proto 全部通过，`gen/` 15 个文件编译成功 |
| 服务端/客户端通信基础能力 | `go test ./internal/grpcx/ -count=1 -v` | 5 组顶层测试全过（见下表） |
| Go 全量测试 | `go test ./...` | 退出码 0（含 `internal/grpcx`、`internal/swagger`、`internal/handler` 等） |
| Go 静态检查 | `go vet ./...` | 退出码 0 |
| REST OpenAPI 漂移校验 | `make openapi-check` | `docs/openapi.yaml is up to date` |

`internal/grpcx/grpcx_test.go` 覆盖明细：

| 测试 | 验证内容 | 结果 |
|---|---|---|
| `TestNewClientValidation` | 目标/地址缺失报错；TLS 与 Insecure 均未设报错；不支持的 balancer 报错 | PASS |
| `TestUnaryTimeout` | 服务端处理 300ms、客户端 50ms 超时：返回 `DeadlineExceeded` 且耗时 < 250ms | PASS |
| `TestRetryOnlyWhenMarkedRetryable` | 未标记调用失败不重试（calls=1）；`WithRetryable` 标记后两次 `Unavailable` 后第 3 次成功（calls=3）；`InvalidArgument` 即使标记也不重试 | PASS |
| `TestRoundRobinAcrossStaticEndpoints` | 两个静态服务地址下 `round_robin` 均收到流量 | PASS |
| `TestHealthServiceAndRecovery` | `Health.Check("task-service")` 返回 `SERVING`；handler panic 被恢复拦截器转为 `codes.Internal` | PASS |

---

## 10. 已知约束与后续待办

1. **gRPC 已接入业务进程（核心 RPC）**：`services/<role>/grpcserver/` 注册 `gen/` 服务实现，bootstrap 按角色监听 `GRPC_ADDR`（默认 `:9090`）并开启统一 JWT/内部 token 拦截器；worker→modelasset 的 `RegisterModelFromRun` 与 BFF `/readyz` 健康探针已实际走 gRPC，BFF 的 REST 反代仍保留以维持对外契约不变，其余 RPC 按领域逐步补齐。
2. **vendor 精简影响**：vendor 无 `emptypb` 与 `grpc/health` 服务端包，分别以 `common.v1.Empty` 与自研 `HealthServer` 解决；升级 gRPC/protobuf 版本或运行 `go mod vendor` 时需复核生成物与 health 行为。
3. **`go.mod` 间接依赖标记**：`google.golang.org/grpc`、`google.golang.org/protobuf` 目前在 `go.mod` 中仍带 `// indirect`（历史 tidy 状态），但已被业务直接 import 且 vendor 完整；后续在联网环境执行 `go mod tidy` 时应收敛为直接依赖，不要在离线 vendor 模式贸然改动。
4. **Proto/buf 门禁**：CI `backend-lint` 固定安装 buf v1.50.0 与 protoc 插件，执行 `proto-lint`、descriptor 生成与相对 `origin/main` 的 breaking 检查，并校验 `gen/` 无漂移；本地可用 `make proto-check` 复核。
5. **服务端拦截器现状**：已实现 panic 恢复 + 认证拦截器（health 免鉴权；`x-internal-token` 服务间凭据；`Authorization: Bearer` JWT 校验并注入 claims）；结构化日志、Prometheus gRPC 指标、Outbox 事件与全量 RPC 实现仍待后续补齐。
6. **多语言/外部调用方**：当前生成 Go 桩；如后续有 Python/Java 调用方，直接用同一 proto 生成对应语言桩，无需改契约。

---

## 11. 变更记录

| 日期 | 版本 | 变更 |
|---|---|---|
| 2026-12-28 | v2.0 | 重写：8 个 proto 文件 / 7 服务包 / 8 service / 136 RPC；新增 `internal/grpcx` 与测试；统一 `common.v1`；明确状态码映射、幂等重试、元数据、流式与版本兼容规范 |
| 2026-12-28 | v2.1 | gRPC Server 按角色装配到 `services/<role>/grpcserver`，启用 `GRPC_ADDR`、health、JWT/内部 token 拦截器；worker→modelasset `RegisterModelFromRun` 与 BFF `/readyz` 探针接入 gRPC |
| 2026-12-29 | v2.3 | 同步最终通信元数据（`x-internal-token` / `authorization` / `x-request-id` / `traceparent`）与 buf 门禁实现；文档基线对齐 28 个跨服务 RPC |
