# Mini ML Platform 系统化问题排查与修复报告（2026-12-28）

## 1. 已知异常现象与影响范围

### 1.1 本轮排查输入（已知问题与回归线索）

| 编号 | 现象/线索 | 复现路径 | 影响模块 | 严重等级 |
|---|---|---|---|---|
| S-01 | 普通用户可访问、取消、重试或读取他人资源（跨用户 IDOR） | 登录 `submit` 角色用户，调用任务/训练/流水线/推理详情、列表、取消、重试、扩缩容、删除、日志流接口，传入他人资源 ID | Task、Training、Pipeline、Inference、日志流 | P1 高危 |
| S-02 | 推理请求日志接口按模型名返回全部项目日志，非 admin 可看到其他项目/API Key 的请求记录 | `GET /api/v1/inference/requests?model=...` | 网关治理/推理日志 | P1 高危 |
| S-03 | Webhook 出站校验与发送客户端独立实现，未在建连层校验实际 IP，存在 DNS rebinding 绕过风险；且未拒绝 CGNAT 共享地址段 | 配置指向 `127.0.0.1`/内网/CGNAT 域名回调 URL，或 DNS 首次解析为公网、建连时解析为内网 | Webhook 通知 | P1 安全 |
| S-04 | 密码重置先消费一次性 token 再做 bcrypt 哈希；哈希失败会白白消耗有效 token，用户无法用同一链接重试 | 调用 `ResetPassword` 时 bcrypt 返回错误（如密码超长/内部错误） | 认证/密码找回 | P3 中低 |
| S-05 | 异步推理评测 goroutine 缺少 panic recover；最终状态回写使用评测主 ctx，主 ctx 超时后无法写回 `Failed`，评测记录永久停留在 `Running` | 触发评测后网关评测超时，或评测过程中发生 panic | 推理评测 | P1 稳定性 |
| S-06 | 任务日志流接口对新增的归属校验 `ErrForbidden` 没有专门分支，会落到默认 `500 internal error` | 非本人请求 `GET /api/v1/tasks/:id/logs`（SSE/日志入口） | 任务日志接口 | P2 接口契约 |
| S-07 | 本地 `go test -race` 无法执行（环境缺 gcc），真实 PG 集成测试在未配置 `TEST_PG_DSN` 时跳过 | 本地 WSL 执行 `CGO_ENABLED=1 go test -race` 报 `cgo: C compiler "gcc" not found` | 验证链路（环境问题） | 验证限制 |
| S-08 | 架构门禁拦截 `webhook -> util` 依赖（修复 S-03 过程中暴露） | 在 `internal/webhook` 引入 `internal/util` 后运行 `check_architecture.py` 失败 | 架构合规 | 构建门禁 |

### 1.2 影响范围判断

- **入口层**：HTTP 路由已由 `RoleTable` 完成功能级 RBAC（角色是否允许访问某类接口），但未做资源级归属校验（同一角色内“A 用户能否操作 B 用户的资源 ID”）。
- **业务层**：任务、训练、流水线、推理服务模型均已有 `Submitter` 字段；实际资源归属信息已落库，但 `Get/List/Cancel/Retry/Update/Scale/Delete/日志` 等路径未统一校验。
- **网关/治理层**：API Key 与 Usage 已按项目归属过滤（历史审计 P1-9），但 `Requests` 日志列表漏掉同等过滤；异步评测 goroutine 未纳入此前导出/批量任务的容错修复范围。
- **Webhook 包**：作为架构叶子包（只允许依赖自身），无法复用 `internal/util.NewSafeHTTPClient`，需在包内自包含实现同等建连层防护。

## 2. 自入口点逐层排查过程

### 2.1 核心依赖与启动/门禁基线

1. **配置/门禁基线**：运行 `check_architecture.py`、`duplicate_scan.py`、`gofmt`、`go vet`，确认当前工作区基线仍通过；记录 33 个 Go 包、web 9 层依赖矩阵，明确 `webhook` 与 `util` 同为叶子包禁止互相依赖。
2. **路由入口**：检查 `internal/handler/routes.go` 的 `RoleTable` 与 `authSvc.AuthMiddlewareWithPermission`，确认角色级鉴权正常、未登记路由 fail-closed；继续向下追踪每个资源 handler 到 logic。
3. **核心调用链**：
   - 任务：`TaskHandler -> TaskLogic.GetTask/ListTasks/CancelTask/GetDAG/ResolveLogJob -> TaskStore.Get/List`。发现 `Submit` 已做身份强制与幂等归属校验，但读取/取消/DAG/日志均未校验 `Submitter`。
   - 训练：`TrainingHandler -> TrainingLogic.Get/List/Cancel/Retry/ResolveWorkerLogJob -> TrainingStore`。同样缺失统一归属校验。
   - 流水线：`PipelineHandler -> PipelineLogic.Get/List/Retry -> PipelineStore`。缺失归属校验，且 `RetryPipeline` 先执行 Store 重试再查主记录，未在写前校验归属。
   - 推理：`InferenceHandler -> InferenceLogic.Get/List/Update/Scale/Delete/Rollback/Lineage`。`Submit`/幂等路径已有校验，但既有资源管理接口缺失；`Requests` 未按项目过滤。
   - 治理评测：`CreateEvaluation` 启动的 goroutine 无 `recover`，且失败/成功写回直接用评测主 ctx。
   - Webhook：`logic -> webhook.Send`。`webhook.go` 自带 `http.Client`（仅超时+禁重定向），`ValidateURL` 独立实现地址校验，未校验建连实际 IP，且缺少 CGNAT 拒绝。
   - 密码找回：`ForgotPassword -> ResetPassword`。`ConsumeResetToken` 位于 bcrypt 之前。

### 2.2 定位问题最先出现的代码位置

- **S-01 根因位置**：缺失统一资源归属策略在 logic 层各读写入口；最早出现在 `TaskLogic.GetTask/ListTasks/CancelTask/GetDAG`、`TrainingLogic.GetTrainingJob/ListTrainingJobs/CancelTrainingJob/RetryTrainingJob`、`PipelineLogic.GetPipeline/ListPipelines/RetryPipeline`、`InferenceLogic.Get/List/Update/Scale/Delete/Rollback/Lineage` 及日志解析 `ResolveLogJob/ResolveWorkerLogJob`。
- **S-02 根因位置**：`internal/logic/inferencelogic.go` 的 `Requests` 直接把 `ListInferenceRequestLogs` 结果转换为响应，无 `ownedProjectNames` 过滤。
- **S-03 根因位置**：`internal/webhook/webhook.go` 的 `Send` 自建 `http.Client` 未配置 DialControl IP 复核；`checkPublicAddr` 缺少 CGNAT 网段判断。
- **S-04 根因位置**：`internal/logic/userlogic.go` 的 `ResetPassword` 先调用 `ConsumeResetToken` 后调用 `bcrypt.GenerateFromPassword`。
- **S-05 根因位置**：`internal/logic/governance_logic.go` 的 `CreateEvaluation` 内 `go func`；复用 `ctx` 写最终状态且无 `defer recover`。
- **S-06 根因位置**：`internal/handler/taskhandler.go` 日志流错误分类 switch 未包含 `logic.ErrForbidden`。

### 2.3 隔离验证与二分结论

| 验证手段 | 隔离对象 | 结论 |
|---|---|---|
| `go test ./internal/logic/...` 基线通过后再逐模块加测试 | logic 层资源访问 | 确认问题不是路由鉴权或编译环境，而是 logic 层缺失资源级归属校验；用 fake store 构造 alice/bob 双用户上下文即可独立复现，无需真实 DB |
| 阅读 `webhook.ValidateURL/Send` 并用表驱动测试验证地址黑名单 | webhook 独立包 | 复现 loopback/private/link-local/多播/CGNAT 未拒绝；确认是包内实现缺口而非依赖配置问题 |
| 首次引入 `internal/util` 后运行架构门禁 | 依赖冲突验证 | `check_architecture.py` 失败：`webhook (webhook) 禁止导入 internal/util (util)`；确认属于分层约束冲突（架构问题），改为 webhook 包内自包含安全客户端后通过 |
| 单独运行 `go test ./internal/webhook/...`、`go test ./internal/logic/...` | 修复后隔离验证 | 新增归属测试、Webhook 测试均通过；其余 logic 既有测试无回归 |
| 全量 `go test ./cmd/... ./internal/... ./tests/...`、前端 Vitest/build | 全场景回归 | 全部通过，见第 4 节 |

## 3. 修复方案与效果

| 编号 | 修复位置（函数/行号） | 修复内容 | 优化效果 |
|---|---|---|---|
| S-01 | `internal/logic/authz.go:60` 新增 `requireOwnerAccess`；`tasklogic.go:230/242/301/528`、`logstream.go:19`、`traininglogic.go:180/267/289/323`、`pipelinelogic.go:93/105/137`、`inferencelogic.go:220/231/255/420/463`、`governance_logic.go:504/633` | 统一归属策略：无 JWT claims 的内部调用放行；admin 放行；普通用户仅可访问 `owner == subject` 的资源。读取/列表过滤、取消/重试/更新/扩缩容/删除/回滚/血缘前强制校验；`TaskLogic.Submit` 依赖校验新增“上游任务必须可见”，拒绝跨用户依赖；`GetDAG` 过滤不可见下游任务；任务/训练日志解析同样校验归属 | 阻断普通用户读/写/操作他人 Task、TrainingJob、Pipeline、InferenceService 与日志；跨用户依赖与 DAG 信息泄露一并封堵 |
| S-02 | `internal/logic/inferencelogic.go:496`（`Requests`） | 非 admin 先通过 `ownedProjectNames` 获取可访问项目集合，仅返回属于这些项目的请求日志；admin 行为不变 | 防止非 admin 通过模型名读取其他项目请求日志、API Key 前缀/ID、ClientIP 等信息 |
| S-03 | `internal/webhook/webhook.go:75/101/139` | `checkPublicAddr` 增加 CGNAT `100.64.0.0/10` 拒绝并 `Unmap()` 规范化 IPv4-mapped IPv6；新增包内 `newSafeWebhookClient`：`Proxy:nil`、DialControl 建连时再次校验实际 IP 防 DNS rebinding、禁重定向、Dial/TLS/总超时；`Send` 改用该客户端 | Webhook 出站满足 SSRF 防护要求，又不破坏 webhook 叶子包架构边界 |
| S-04 | `internal/logic/userlogic.go:399`（`ResetPassword`） | 调整顺序：先计算 bcrypt 哈希（失败不消耗 token），成功后再消费一次性 token 并更新密码 | 哈希异常时用户可使用原重置链接重试，避免无效锁死 |
| S-05 | `internal/logic/governance_logic.go:385` 异步评测 goroutine | 增加 `defer recover`，panic 时置 `Failed` 并写错误；新增 `persist` 使用 `context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Second)` 独立短上下文回写终态；网关未启用/评测失败/成功分支均走 `persist` | 评测 goroutine panic 不再拖垮进程；主 ctx 超时后仍能落库 `Failed`/`Succeeded`，不残留 `Running` |
| S-06 | `internal/handler/taskhandler.go` 日志流错误映射 | 在错误 switch 中显式映射 `errors.Is(err, logic.ErrForbidden)` 为 `errcode.ErrForbidden`（403） | 越权访问日志返回正确 403，不再误报 500 |
| S-07 | 验证流程说明 | 本机无 gcc 导致 `-race` 无法执行；保留 Makefile/CI 的 `-race` 配置，记录为环境限制，CI 环境需安装 gcc | 不掩盖验证缺口，CI 负责 race 验证 |
| S-08 | `internal/webhook/webhook.go` | 移除对 `internal/util` 的导入，改为 webhook 包内自包含安全 HTTP 客户端 | 架构门禁重新通过 |

### 新增/调整测试

- 新增 `internal/logic/ownership_access_test.go`：
  - `TestTaskOwnershipIsolation`：owner 可读、非 owner Get/Cancel 返回 `ErrForbidden`、List 过滤、跨用户依赖返回 422、非 owner 日志解析被拒。
  - `TestTrainingOwnershipIsolation`：Get/Cancel/Retry/List/日志解析隔离。
  - `TestPipelineOwnershipIsolation`：Get/Retry/List 隔离。
  - `TestInferenceOwnershipIsolation`：Get/Update/Scale/Delete 越权阻断。
- 新增 `internal/webhook/webhook_test.go`：`TestValidateURLRejectsSSRFTargets` 覆盖空 URL、非 http scheme、userinfo、loopback、私网、link-local、CGNAT、IPv6 loopback、多播与合法公网 URL。

### 行为变更提示

- 普通用户访问**历史遗留无 `Submitter` 的资源**将被拒绝（仅 admin/无 claims 内部调用可访问），这是防止历史空归属数据泄露的保守策略；若需开放需通过数据迁移回填归属。
- 列表接口当前在 logic 层对 Store 返回页做归属过滤，安全上不泄露数据，但非 admin 单页条数可能少于请求 limit；后续建议把 owner 过滤下推到 Store SQL 以保持分页精确。

## 4. 全场景回归测试结果

| 验证项 | 命令 | 结果 |
|---|---|---|
| Go 格式 | `gofmt -l cmd internal tests` | 通过（无输出） |
| Go 静态检查 | `go vet ./cmd/... ./internal/...` | 通过 |
| Go 全量测试 | `go test ./cmd/... ./internal/... ./tests/...` | 全部通过（含新增 logic 12+ 项、webhook 测试；`tests/integration` 未配置 `TEST_PG_DSN` 按设计跳过） |
| OpenAPI 漂移 | `go run ./cmd/openapi-gen -check` | 通过（`docs/openapi.yaml is up to date`） |
| 架构依赖门禁 | `python3 scripts/architecture/check_architecture.py` | 通过（web 9 层，Go 33 包无违规） |
| 重复代码门禁 | `python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2` | 通过（2 个 Go 重复块 ≤ 阈值 2） |
| 前端类型检查 | `npm run type-check` | 通过 |
| 前端单测 | `npx vitest run` | 19 文件 / 88 项全部通过 |
| 前端构建 | `npm run build` | 通过（仅既有 CodeMirror 702.56 kB chunk 告警） |
| Go race | `go test -race ...` | 未执行：本地 WSL 缺 gcc（环境限制，CI 配置保留 `-race`） |

## 5. 后续代码质量优化建议（防复发）

1. **资源归属过滤下推到 Store**：当前列表在 logic 层过滤返回页，建议 Store 查询增加 `owner`/`project` 条件，同时保证分页 total/limit 精确；并将 `requireOwnerAccess` 扩展为统一资源授权策略（可抽成 `authz.Authorize(actor, resource)` 供 handler/logic 复用）。
2. **补齐无归属资源的 owner 字段**：`ExportJob`、`ModelVersion`、`ExperimentData`、`InferenceEvaluation`、`BatchInference` 等尚缺可靠 `Owner`/`CreatedBy` 字段或未做归属校验，建议增加迁移列并在创建时绑定 `actorSubmitter`，导出/评测/日志按 owner 过滤。当前 `BatchInference.Owner` 是 API Key ID（空=历史不限读取），建议尽快迁移为创建者 subject。
3. **后台 goroutine 统一包装器**：新增 `util.Go(name, fn)`/`async.Run` 统一处理 `recover`、panic 栈日志与独立落库上下文，避免各 logic 自行手写遗漏（本轮评测 goroutine 即为反例）。
4. **Webhook 安全策略去重**：目前 `util` 与 `webhook` 各自维护安全 IP 校验/安全客户端；可考虑将端点安全工具下沉为不依赖业务层的公共叶子包（如 `internal/netguard`），同时更新架构矩阵允许 `util`/`webhook` 引用，消除实现漂移。
5. **CI 阶段门禁补齐**：CI 已保留 `-race` 与前端构建，但真实 PG 集成测试当前默认跳过；建议 CI 启动 PostgreSQL service 并设置 `TEST_PG_DSN`，覆盖落库事务/取消清理等场景；同时将 `check_architecture.py`、`duplicate_scan.py`、`go run ./cmd/openapi-gen -check` 作为强制步骤。
6. **依赖与配置校验**：任务依赖目前只校存在性与可见性；由于上游必须先创建，理论无环，但若未来支持任务更新/批量导入应增加 DAG 环检测。`gateway.allowPrivateEndpoints` 与 `devResetToken` 等开发开关应在生产配置校验中显式禁止或给出强警告。
7. **接口契约测试**：为敏感接口补 handler 级测试（403/404/200、列表过滤、日志 SSE 错误码），并将本次发现的“新增错误语义未映射 handler switch”纳入模板化 `WriteLogicError` 统一出口，减少自定义 switch 漏分支。