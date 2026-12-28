# Mini ML Platform 全局代码梳理与修复报告（2026-12-28）

- 仓库：`/home/<deploy-user>/goproject/src/base`（基线 `HEAD e4ffe35`；工作区保留此前未提交改动，本轮未执行 `git reset/checkout`）
- 范围：Go 后端（`cmd/`、`internal/`、`tests/`）、Vue 前端（`web/`）、部署与 CI（`Makefile`、`deployments/`、`helm/`、`.github/workflows/`）、训练/推理 Python 组件（`training/`、`inference/`）
- 方法：静态扫描 + 核心调用链人工走查 + 契约/架构门禁 + 单元/集成/前端构建回归验证

## 1. 代码架构视图

### 1.1 后端分层（`internal/`，33 个已登记包）

```
cmd/server ──► bootstrap ──► handler ──► logic ──► store ──► model/types
                   │            │           │          │
                   ├─► worker ──┼─► scheduler ─► queue/limiter/ratelimit
                   ├─► k8s ─────┘           └─► eventbus/webhook/metrics
                   ├─► gateway ──► provider / gateway/auth / gateway/quota / gateway/stats
                   └─► auth / cache / config / util / tracing / swagger / grpcx
```

- `handler` 仅负责参数解析、RBAC 角色校验与响应封装；`logic` 承担业务编排、配额、归属与事务补偿；`store` 封装 PG 访问；`worker`/`scheduler`/`k8s` 构成异步执行与对账闭环。
- `util` 为纯标准库基础包，新增 SSRF 出站端点校验与安全 HTTP 客户端；`types` 允许依赖 `model`/`mlflow` 契约 DTO（已由 `check_architecture.py` 校验）。
- 推理网关有两条入口（`/v1/chat/completions` 与 `/v1/completions`），已抽取公共请求预处理、错误状态映射与路由响应头写入逻辑。

### 1.2 前端分层（`web/src`，9 层）

- `views` → `components`（通用 `ListPage`/`StatCards`/`FormModal`）→ `shared/composables`（`useSSEStream`、`useFormModal`、`useCrud`、`useAsyncData` 等）→ `shared/api` 强类型客户端 → `stores`（Pinia）→ `types`/`constants`。
- 设计 Token 统一定义在样式变量与 Ant Design Theme Token 中，页面复用通用组件与四态（Loading/Empty/Error/Success）交互。

### 1.3 异步与外部集成链路

- 提交链路：`handler → logic.Submit（身份/归属/配额/依赖校验）→ store（事务幂等写入）→ queue（Lua 去重入队）→ worker.dispatchOne → k8s.SubmitCRD`。
- 调度链路：`scheduler.tick` 全量分页拉取后全局按优先级排序唤醒（Gang/Blocked/Queued/simulate Pending），状态迁移成功后立即入队并保留兜底扫描。
- 对账链路：`worker` 的 dispatch/reconcile/cancel 循环处理 K8s 任务状态、取消请求、训练取消清理、外部推理健康周期探测。
- 流式链路：前端 `useSSEStream` 解析 `data:` 帧，支持自动重连、手动中断与 `onUnmounted` 清理。

## 2. 本轮修复明细

> 位置均以当前文件中的函数/符号定位；同一问题的关联文件一并列出。标注“本轮新增”的文件为本轮创建。

### 2.1 构建、CI/CD 与部署链

| 编号 | 位置（文件/函数） | 问题 | 修复方案 | 效果 |
|---|---|---|---|---|
| P0-01 | `Makefile`（`build`/`test-unit`）；`.github/workflows/ci.yml`；`deployments/Dockerfile` | `web/embed.go` 强制嵌入 `web/dist`，但干净检出无 `dist`；Makefile 先 `go build` 后构建前端；Dockerfile 无 Node 阶段且 Go 版本不一致；CI `backend-lint` 在 `go vet` 前未构建前端 | Makefile `build` 改为先 `cd web && npm run build` 再 `CGO_ENABLED=0 go build -o bin/server ./cmd/server`，`test-unit` 改为 `-race` 全量；CI 在 `go vet` 与 `go test` 前均构建前端产物；Dockerfile 改为 Node 24 builder → Go 1.26 builder → 运行阶段 | 干净检出可构建服务单二进制与镜像，CI 步骤顺序自洽 |
| P0-01/02 | `deployments/Dockerfile.runtime` | 仅 `COPY bin/server`，独立 CI runner 上必然失败 | 改为自包含多阶段构建（Node 构建前端 + Go 编译 + 运行阶段），不再依赖预构建 `bin/server` | `docker build -f deployments/Dockerfile.runtime .` 可独立完成 |
| P0-02 | `Makefile`（`deploy`）；`.github/workflows/ci.yml`（`deploy` job） | 硬编码已下线主机 `<prod-host>` 与私钥 `~/.ssh/id_ed25519xd`；CI 使用 `ssh-keyscan` + `StrictHostKeyChecking=no`；健康检查固定旧地址 | Makefile 改为必填 `DEPLOY_HOST`/`DEPLOY_PATH` 等变量校验；CI deploy 要求 `DEPLOY_HOST/DEPLOY_USER/DEPLOY_PATH/DEPLOY_HEALTH_URL` vars 与 `SSH_PRIVATE_KEY/SSH_KNOWN_HOSTS` secrets，`StrictHostKeyChecking=yes`，构建前端与 Go 二进制，健康检查走 `$DEPLOY_HEALTH_URL/healthz` 与 `/web/`；修复 CI YAML 冒号未引号导致解析失败 | 去除硬编码主机与弱校验，YAML 解析通过，发布参数可配置 |
| P0-03 | `deployments/docker-compose.yml`；`helm/values.yaml`；`helm/templates/server-deployment.yaml`；`helm/templates/secret.yaml`；`internal/bootstrap/bootstrap.go` | 默认 Compose/Helm 缺少 `AUTH_SECRET`/`GATEWAY_API_KEYS` 导致启动校验失败；`extraEnv` 未渲染；bootstrap 残留不可达 dev 分支与错误日志 | Compose 注入非默认本地 `AUTH_SECRET`、`SCHEDULER_SIMULATE=true`、`GATEWAY_API_KEYS`；Helm 增加 `server.extraEnv`、`GATEWAY_API_KEYS`/`SCHEDULER_SIMULATE`、`secret.yaml` required；readiness/liveness 改为 `/readyz` `/healthz`；bootstrap 移除不可达分支并修正 Redis 降级日志 | 默认模板与配置校验对齐，启动日志不再误导；Compose/Helm values YAML 解析通过 |
| P1-11 | `helm/values.yaml`（`configmap.simulate`）；`helm/templates/server-deployment.yaml`；`internal/scheduler/scheduler.go`（`wakePending`） | 旧 Helm 默认 `simulate: true` 会把真实 K8s Running 任务随机判完成；无 K8s 时 Pending 永不推进 | 旧 Helm 默认改为 `false`；仅 `scheduler.simulate=true` 时 `wakePending` 将无并发组 Pending 推进 Running 并入队 | 真实集群不被模拟器误判；本地演示模式 Pending 可推进 |
| 其他 | `.github/workflows/ci.yml`；`deployments/docker-compose.yml`；`docs/openapi.yaml` | CI `backend-test` 缺少前端产物；OpenAPI 契约漂移 | 为 `backend-test` 补前端构建步骤；重新生成 `docs/openapi.yaml` | `go run ./cmd/openapi-gen -check` 通过 |

### 2.2 安全修复

| 编号 | 位置（文件/函数） | 问题 | 修复方案 | 效果 |
|---|---|---|---|---|
| P0-04 | `internal/logic/experiment_helpers.go`（`modelWeightRootDir`/`resolveSafeLocalWeightPath`/`archiveModelWeight`）；`internal/logic/exportlogic.go`（`localWeightPath`） | 模型权重/导出路径可读取任意本地文件（含符号链接逃逸、外部 URI、任意后缀），认证用户可借导出接口带出敏感文件 | 新增权重根目录配置 `MODEL_WEIGHT_ROOT`（缺省归档根）；拒绝空/NUL/外部 URI、仅允许权重后缀；拒绝符号链接与非普通文件；`EvalSymlinks` 后强制位于权重根或归档根内；归档与导出共用校验 | 阻止 `/etc/passwd`、`file://`、`../`、符号链接逃逸读取；新增 `TestWeightPathSandboxRejectsEscapeAndSymlink` |
| P1-02 | `internal/logic/authz.go`（`actorSubmitter`/`actorCanAccessOwner`）；`tasklogic.go`、`traininglogic.go`、`pipelinelogic.go`、`inferencelogic.go` 的 `Submit` | `submitter` 直接取自请求体可伪造，绕过归属记录与配额；幂等快速路径未校验归属 | 有 JWT claims 时强制使用 `claims.Subject`，仅无 claims 内部调用回退请求字段；Submit 与幂等快速路径接入归属校验，非本人非 admin 返回 403 | 防身份伪造与跨用户抢占已有 ID；新增 `TestActorSubmitterAndOwnerAccess`、`TestInferenceSubmitForcesJWTSubmitterAndRejectsForeignID` |
| P1-10 | 本轮新增 `internal/util/endpoint_guard.go`（`IsAllowedEndpointIP`/`ValidateEndpointURL`/`NewSafeHTTPClient`）；`internal/config/config.go`（`GatewayConfig.AllowPrivateEndpoints`）；`internal/logic/inferencelogic.go`（`validateInferenceService`）；`internal/worker/worker.go`（`runInferenceExternalLoop`）；`internal/scheduler/scheduler.go`（`checkSensors`）；`internal/k8s/inference_controller.go`（`probeHTTP`/`fetchGauge`） | external 推理 endpoint 仅校验非空/http 前缀，可探测/转发内网、回环、云元数据；DNS rebinding 未防护 | 仅允许 http/https、无 userinfo/query/fragment、校验端口与 DNS 全部解析地址；默认拒绝 loopback/private/unspecified/link-local/多播/CGNAT，配置开启 `gateway.allowPrivateEndpoints` 后仍拒绝链路本地元数据；`NewSafeHTTPClient` 在 DialControl 再次校验实际 IP、禁用 Proxy/重定向、设置 Dial/TLS/整体超时；Submit/Update 共用校验并接入外部推理探测、传感器与 K8s 探针 | 阻止 SSRF 与 DNS rebinding；配置默认安全，可由部署显式允许私网；新增 `endpoint_guard_test.go`、`TestValidateInferenceServiceSSRF` |
| P2-07 | `internal/logic/inferencelogic.go`（`validateInferenceService`/`Update`） | Update 未复用完整校验，非法 min/max/replicas 被静默 clamp；模型名变更未清旧网关缓存 | Update 复用校验并拒绝非法值不静默修正；记录 `prevModelName`，模型名变更时失效新旧网关缓存 | 配置合法性与缓存一致性修复 |

### 2.3 任务提交、数组作业、依赖与派发闭环

| 编号 | 位置（文件/函数） | 问题 | 修复方案 | 效果 |
|---|---|---|---|---|
| P1-04/P1-03 | `internal/store/task.go`（`Submit`/新增 `FailDispatch`）；`internal/store/interfaces.go`；`internal/worker/worker.go`（`dispatchOne`/`requeueStalledTasks`） | `dispatchOne` 下发 CRD 失败后仅释放 Redis 限流，任务卡 Running 且 PG `concurrency_counter` 名额永久泄漏；兜底扫描不扫 Running；`Submit` 并发重复提交仍入队 | `Submit` 签名改为 `(bool, error)` 返回是否新插入；`FailDispatch` 事务内将 Pending/Running 且无 `job_name` 任务置 Failed、attempt+1、写事件，若原 Running 则同事务按 GangSize 释放 PG 名额；`dispatchOne` 失败时释放 Redis 名额并调用 `FailDispatch`；`requeueStalledTasks` 增加 Running 扫描；`Submit` 仅首次插入入队 | 消除 Running 滞留与 PG 名额泄漏；并发同 ID 提交不再重复入队；失败任务由退避重试重新入队 |
| P1-06 | `internal/store/task.go`（`submitTaskTx`/`SubmitArray`）；`internal/logic/tasklogic.go`（数组分支） | 数组提交逐条插入中途失败留下不完整数组且重试无法补齐；`Resources` 丢失；并发幂等竞态 | `SubmitArray` 改为单事务 `submitTaskTx` 原子创建/补齐全部子任务，失败整体回滚；返回全部任务与本次新建数；logic 补 `Resources`，首尾检测判断部分创建幂等补齐（跳过配额），按创建/补齐返回 201/200 | 数组作业原子一致、可补齐、资源字段完整；新增 `task_submit_phase_test.go` 等覆盖 |
| P2-02 | `internal/logic/tasklogic.go`（`Submit` 依赖校验） | 空依赖、自依赖或引用不存在上游会永久 Blocked | 拒绝空/自依赖及不存在的上游任务，返回 422 `ErrInvalidArgument` | 提交阶段暴露非法依赖；新增 `TestSubmitRejectsMissingOrSelfDependency` |
| P1-07 | `internal/logic/traininglogic.go`（`CancelTrainingJob`/`RetryTrainingJob`）；`internal/store/training.go`（`ListCancellingTrainingJobs`）；`internal/worker/worker.go`（`runTrainingReconcileLoop`/`runTrainingDispatchLoop`） | 训练取消 K8s 清理失败仍置 Cancelled，孤儿资源占 GPU；取消与派发竞态可能为已取消任务创建 CRD | 清理失败返回错误不再置 Cancelled/重置；新增 `ListCancellingTrainingJobs`，对账循环每轮先清理 `cancel_requested` 非终态任务，成功后才置 Cancelled，正常推进跳过取消中任务；派发创建 CRD 前重新读取校验 `CancelRequested/Phase/JobName` | 取消生命周期闭环，清理失败可重试，避免孤儿 CRD 与状态不一致 |
| P1-03 | `internal/scheduler/scheduler.go`；`internal/worker/worker.go`（`processCancelRequests`） | 取消请求在无 K8s 分支无人消费；`kc`/`done` nil 风险；限流释放未按 Gang 配对 | `worker.Start` 在 `K8s==nil` 时启动 `runCancelLoop` 每 5s 处理取消；`processCancelRequests` 先删 K8s 资源再 Transition，失败保留重试；`kc`/`done` 支持 nil；限流按 GangSize 与 `AcquireCount`/`ReleaseCount` 配对 | 无集群模式也可完成取消；有集群取消失败不丢状态 |

### 2.4 调度、队列、限流与无 Redis/无 K8s 容错

| 编号 | 位置（文件/函数） | 问题 | 修复方案 | 效果 |
|---|---|---|---|---|
| P1-03/P1-12 | `internal/scheduler/scheduler.go`（`listAllByPhase`/`wakeGang`/`wakeBlocked`/`wakeQueued`/`preempt`/`tick`） | 固定 `LIMIT 100` 页内排序造成高优先级任务饥饿；状态迁移后不立即入队；`Blocked→Running` 依赖 500ms 忙轮询 | 新增 `listAllByPhase` 分页拉全量（最多 1000）后全局按 priority 排序；唤醒函数接收 `Enqueuer`，Transition 成功后 `pushWake` 立即入队；`tick` 顺序调整为 wakeGang→wakeBlocked→wakeQueued→(simulate: wakePending+simulate) | 消除页内排序偏差与 500ms 忙轮询，任务状态迁移与派发信号一致 |
| P1-05/P1-08 | `internal/worker/worker.go`（`Start`/`runDBDispatchLoop`/`dispatchOne`/`requeueLater`）；`internal/bootstrap/bootstrap.go` | Redis 不可用时 dispatch 完全不启动；无 K8s 取消无人消费；Queued/Blocked 500ms 忙重入队；bootstrap 日志虚假降级 | Redis 不可用但 K8s 可用时启动 `runDBDispatchLoop`（每 2s 扫描 Pending/Queued/Running 无 `job_name` 任务直接 `dispatchOne`）；`dispatchOne` 对 Queued/Blocked 不再 500ms 忙重入队（依赖 scheduler push + 10s 兜底扫描），限流满重试改 1s；`requeueLater` q nil 安全；修正 bootstrap Redis 日志 | Redis 故障时任务仍可经 DB 扫描派发；降低队列/Redis 压力；日志与实际行为一致 |
| P2-04 | `internal/limiter/limiter.go`（`AcquireCount`/`ReleaseCount`）；`internal/queue/queue.go`（`DedupName`/Push/Pop）；`tests/redis_test.go` | 限流不支持 Gang 批量占位且 DECR 可负数；队列重复消息 | 限流改为 Lua 原子 INCRBY/DECRBY 包装，支持 Gang 按 `GangSize` 占位/释放并防负数；队列新增 `DedupName=QueueName+":members"`，Push 用 Lua `SISMEMBER/SADD/LPUSH` 去重，Pop 后 `SREM`；测试清理同步 `DEL DedupName` | 并发组配额准确、无负数泄漏、队列消息去重 |

### 2.5 异步任务容错与实验血缘

| 编号 | 位置（文件/函数） | 问题 | 修复方案 | 效果 |
|---|---|---|---|---|
| P1-09 | `internal/logic/exportlogic.go`（`Create`/`executeExport`/`saveExportState`）；`internal/logic/batchinferencelogic.go`（`runBatch`/`completeBatch`） | 后台 goroutine 无 recover，panic 终止进程；主 ctx 超时导致最终 failed 状态写不回 DB | `Create`/`runBatch` 增加 `defer recover`，panic 时落 failed 状态；新增 `saveExportState`/`completeBatch` 用 `context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)` 独立上下文回写 running/final 状态 | 后台任务 panic 不再拖垮进程；超时/异常下终态可靠落库 |
| P2-06 | `internal/logic/experimentdatalogic.go`（`Create`） | 实验数据幂等重试时关系血缘缺失；首次 `CreateExperimentLineage` 失败仅日志继续 | 已存在 ID 的幂等快速路径重新构造并写入缺失关系边，失败返回错误；首次 lineage 失败返回错误交由调用方重试补齐 | 实验血缘可修复；新增 `TestExperimentLineageRepairedOnIdempotentRetry` |

### 2.6 重复代码治理与契约同步

| 位置（文件/函数） | 问题 | 修复方案 | 效果 |
|---|---|---|---|
| `internal/gateway/gateway.go`/`internal/gateway/completions.go`（`readOpenAIRequest`/`openAIUpstreamError`/`writeUpstreamResponseHeaders`） | Chat 与 Completions handler 重复请求鉴权/读体/JSON/model 白名单校验、错误状态映射与响应头写入 | 抽取公共 helper 统一处理 | 消除 29/19/14 行三段重复，行为保持一致 |
| `internal/types/types.go`（`InferenceRequestLogResp`/`InferenceUsageResp`） | 与 `internal/model/inference.go` 字段完全镜像，易漂移 | 改为类型别名复用领域模型（`= model.InferenceRequestLog` / `= model.InferenceUsage`） | 消除 23/14 行重复，契约字段单一来源 |
| `scripts/architecture/duplicate_scan.py` | 失败分支引用 `sys.stderr` 但缺少 `import sys`，门禁自身崩溃 | 补充 `import sys` | 重复扫描门禁可运行 |
| `tests/integration/task_test.go` | `Store.Submit` 签名改为 `(bool,error)` 后集成测试编译失败 | 调用处改为 `if _, err := ...` | 集成测试包恢复编译与执行 |
| `docs/openapi.yaml` | OpenAPI 文档与实际契约漂移 | 运行 `go run ./cmd/openapi-gen` 重新生成 | `-check` 通过 |

## 3. 新增/更新测试

- 新增 `internal/util/endpoint_guard_test.go`：覆盖公网/私网/回环/链路本地/IPv6 映射/非法 URL 与安全 HTTP 客户端。
- 新增 `internal/logic/security_logic_test.go`：覆盖 `actorSubmitter`、跨用户归属校验、推理提交身份强制覆盖、SSRF endpoint 校验等。
- 更新 `internal/logic/tasklogic_test.go`：新增自依赖/不存在上游依赖拒绝测试。
- 更新 `internal/logic/experiment_helpers_test.go`/`experiment_flow_test.go`：权重路径沙箱逃逸与符号链接拒绝、实验血缘幂等修复测试；夹具补充 `MODEL_WEIGHT_ROOT`。
- 更新 `internal/store/task_test.go` 与新增 `task_submit_phase_test.go`：覆盖新 `Submit` 返回语义与数组事务状态。
- 更新 `tests/integration/task_test.go` 对齐 `Submit` 签名。

## 4. 验证结果

| 验证项 | 命令 | 结果 |
|---|---|---|
| Go 格式 | `gofmt -l cmd internal` | 通过（无未格式化文件） |
| Go 静态检查 | `go vet ./cmd/... ./internal/...` | 通过 |
| Go 单元测试 | `go test ./cmd/... ./internal/...` | 全部通过（auth/cache/config/gateway/grpcx/handler/k8s/limiter/logic/mapping/mlflow/model/ports/provider/ratelimit/store/swagger/util/worker 等） |
| Go 集成测试 | `go test ./tests/...` | 编译与执行通过；未配置 `TEST_PG_DSN` 时真实 PG 用例按设计跳过 |
| 前端类型检查 | `npm run type-check`（`vue-tsc --noEmit`） | 通过，零 TS 错误 |
| 前端单测 | `npx vitest run` | 19 个测试文件、88 项测试全部通过 |
| 前端生产构建 | `npm run build`（`vue-tsc -b && vite build`） | 通过；仅保留既有 CodeMirror 702.56 kB chunk 体积告警 |
| 训练 Python 单测 | `python3 -m unittest discover -s training/tests -v` | 16 项通过 |
| 推理 Python 单测 | `python3 -m unittest discover -s inference/tests -v` | 5 项通过 |
| 架构依赖检查 | `python3 scripts/architecture/check_architecture.py` | 通过（web 9 层，Go 33 包依赖方向无违规） |
| 重复代码门禁 | `python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2` | 通过（2 个 Go 重复块 ≤ 阈值 2；web 0 个） |
| OpenAPI 漂移检查 | `go run ./cmd/openapi-gen -check` | 通过 |
| Proto 检查 | `protoc ... proto/*/v1/*.proto && go build ./gen/...` | 通过 |
| 单二进制构建 | `CGO_ENABLED=0 go build -o /tmp/mini-ml-server ./cmd/server` | 通过 |
| 配置 YAML 语法 | Python `yaml.safe_load` 校验 `.github/workflows/ci.yml`、`deployments/docker-compose.yml`、`helm/values.yaml` | 通过 |

说明：当前 WSL 环境无 gcc，`go test -race` 因 `cgo: C compiler "gcc" not found` 无法在本机执行；Makefile/CI 已保留 `-race`，待 CI 或安装 gcc 后验证。

## 5. 剩余风险与建议后续

1. **P1-01 资源级 IDOR 尚未全量收口**：本轮仅对提交及幂等快速路径补归属校验；Task/Training/Pipeline/Inference/ModelVersion/Export/ExperimentData 的列表、详情、取消、删除等跨用户访问控制仍需系统补齐（SQL 层过滤或统一 `authorize(actor, resource)`）。
2. **P2-03 配额统计**：仍为 O(N) 全表分页扫描且存在 TOCTOU，建议事务内计数或独立配额表。
3. **P2-08 Webhook/EventBus/Outbox**：`webhook.ValidateURL`/`webhook.Send` 仍使用独立校验与客户端，未接入 `util.NewSafeHTTPClient` 的建连层 DNS rebinding 防护；事件投递可靠性/outbox 未改造。
4. **P2-05 密码找回**：devResetToken 与内存限流未改，生产需关闭返回 token 并接入持久化限流。
5. **P2-11 双 Helm 与文档漂移**：根 `helm/` 与新 `deployments/helm/mini-ml-platform/` 仍并存，需合并统一。
6. **P2-13 前端大 chunk**：CodeMirror 702.56 kB 仍超 Vite 告警阈值，建议按需异步加载编辑器。
7. **无 K8s 模式训练/流水线/推理派发**：本轮已补 scheduler simulate Pending→Running、无 K8s 取消循环与 Redis 降级 DB 派发，但训练/流水线/推理仍主要为 K8s 模式，建议抽象统一 Executor。
8. **导出/批量任务启动恢复**：已补 recover 与最终状态独立上下文落库，但进程重启后的 pending/running 恢复扫描与共享存储（对象存储/PVC）尚未实现；产物仍可能落在本地临时盘。
9. **新增 Store 行为的真实 PG 集成验证**：`FailDispatch`、`SubmitArray` 单事务、训练取消清理闭环目前以单元/编译级验证为主，需在配置 `TEST_PG_DSN` 的真实 PostgreSQL 环境补跑集成测试。
10. **依赖环检测**：当前 Task 依赖仅校验空/自依赖/上游存在，未检测多级环（依赖上游不存在或需先创建上游规避部分场景），建议提交时做 DAG 环检测。
11. **Gateway 出站客户端**：探针/外部对账/传感器已用安全客户端，但 Gateway 上游转发客户端尚未统一接入 `util.NewSafeHTTPClient`，建议后续收敛。
12. **P3 细节**：密码重置事务顺序、下载 URL 撤销、SSE 分片等低优先级项未处理。