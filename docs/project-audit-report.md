# Mini Platform 全项目架构与流程梳理报告

> 审计日期：2026-12-23 ｜ 基线：工作区当前代码（阶段 A/B/C 全部落地）
> 方法：四路并行只读审计（API 层 / 数据与逻辑层 / 网关与 K8s 控制面 / 全项目编码规范）+ 关键结论人工复核。
> 标注约定：✅ = 已人工复核确认；📄 = 代理审计证据（file:line 精确，行号以当前文件为准）；所有问题均给出位置与影响。

---

## 总览

| 维度 | 严重问题 | 一般问题 | 结论 |
|---|---:|---:|---|
| 1. 业务流程链路 | 4 | 5 | 状态机核心路径存在防御缺口；训练取消链路有脏数据风险 |
| 2. 接口/数据结构一致性 | 3 | 6 | 存在 1 个 P0 鉴权绕过 + 字段全链路丢失 + 状态码自相矛盾 |
| 3. 模块依赖/调用逻辑 | 2 | 4 | 错误映射三处重复、PG↔K8s 分裂无补偿 |
| 4. 命名/编码风格 | 0 | 7 | 无严重问题，风格统一性可提升 |
| 5. 边界/异常处理 | 3 | 6 | 幂等判断把 DB 错误当"不存在"是最大隐患 |

**最优先修复（P0，共 4 项）**：RBAC 鉴权整体失效、errcode 422/400 自相矛盾、Transition 状态机闸门缺失、Training 取消链路吞错。

---

## 维度一：业务流程链路断点

### P0-1 训练 Controller reconcile 不幂等：AlreadyExists 当错误 → Gang 永久卡死 ✅
- 位置：`internal/k8s/training_controller.go` `ensureTrainingWorkerService` / `ensureTrainingWorkerJob` / ConfigMap 创建（全文件无 `AlreadyExists` 分支）
- 链路：TrainingJob Pending → reconcile 创建 N×worker Job → 任一 Create 返回 AlreadyExists（上一次 reconcile 半途中断残留）→ 整轮失败 → 5s 后重试仍失败 → workers 永远建不齐，Gang all-or-nothing 卡死 Pending，且半创建资源泄漏
- 影响：训练任务不可自愈恢复，违背 level-triggered controller 设计原则
- 整改：Create 错误按 `apierrors.IsAlreadyExists` 视为幂等成功继续；建议 Create 前 Get 存在性检查

### P0-2 Training 取消链路吞错 → cancel_requested 脏数据 ✅
- 位置：`internal/logic/traininglogic.go:189` `_ = l.svcCtx.Store.RequestCancelTrainingJob(...)`，随后 :190 无条件 `UpdateTrainingJobStatus(Cancelled)`
- 链路：用户取消 → RequestCancel 失败被吞 → 状态已置 Cancelled 但 `cancel_requested` 标志未落库 → 对账循环（main.go）按 cancel_requested 扫不到该任务 → K8s 资源清理与并发名额释放丢失
- 影响：取消后产生"终态但未标记取消"的脏数据，资源泄漏
- 整改：RequestCancel 失败必须传播错误或重试；两条 UPDATE 合并进单事务

### P0-3 任务状态机闸门缺失：Transition 可复活终态任务 ✅
- 位置：`internal/store/task.go:283` `Transition` 仅靠 `WHERE phase=$4` 乐观锁，**未调用** `model.IsValidTransition`（对比 `Complete` :475 有完整守卫）
- 链路：任何调用方传 `from=Succeeded` 即可把终态任务改回 Pending；转移表禁止的路径（如 Blocked→Succeeded）只要当前 phase 匹配即通过
- 影响：终态守卫形同虚设，当前仅因调用方（scheduler）传参规范而未爆雷，属防御缺口
- 整改：UPDATE 前补 `IsValidTransition(from,to)` + `from.IsTerminal()` 短路返回 `ErrIllegalTransition`

### P1-1 Complete 忽略 WakeDependents 错误 → 下游永久 Blocked 📄
- 位置：`internal/store/task.go:526` `_ = s.WakeDependents(ctx, id)`
- 影响：终态写入后 DAG 下游唤醒瞬时失败无重试路径，下游任务永久卡 Blocked
- 整改：失败记日志 + 交由对账循环补偿（或并入 Complete 事务）

### P1-2 幂等判断把 DB 错误当"记录不存在" ✅
- 位置：`internal/logic/inferencelogic.go:93`、`internal/logic/pipelinelogic.go:65` `if existing, err := Store.Get(...); err == nil`；对照组 `tasklogic.go:87`、`traininglogic.go:83` 正确使用 `errors.Is(err, store.ErrNotFound)`
- 链路：DB 抖动/超时时 err 非 nil → 判定"不存在" → 继续 INSERT → 误报 500 或重复创建
- 影响：幂等语义在故障场景下反转；同项目两种写法并存
- 整改：统一为 `errors.Is(err, store.ErrNotFound)` 才走幂等快速路径，其余 err 向上传播

### P1-3 推理/流水线 Update/Rollback/Scale：PG 先提交、K8s 后操作，失败无补偿 📄
- 位置：`internal/logic/inferencelogic.go` Update/Rollback/Scale 区段；`traininglogic.go:180-197` CancelTrainingJob（K8s 删除仅记日志 → RequestCancel → UpdateStatus，三步无事务）
- 影响：K8s 失败时 PG 已提交，两侧长期分歧无回滚无告警
- 整改：K8s 先行（幂等 Create/Update 模式已具备），或失败时回写 PG 错误态

### P1-4 Pipeline 阶段推进非原子 📄
- 位置：`internal/logic/pipelinelogic.go:176-186` UpdatePipelinePhase 与 AddPipelineStep 两条独立语句；FinalizePipeline 中 MLflow 注册成功但状态更新失败 → 流水线卡 Running 且模型已注册
- 整改：阶段推进包进单事务；Finalize 失败重试由对账循环兜底

### P2 其余链路问题
- `store/task.go:677` 数组任务 SetInitialPhase 失败被吞（子任务静默停 Pending）；`store/task.go:431` AcquireSlot INSERT 忽略（靠 ON CONFLICT 兜底，可接受但应注释）
- `governance_logic.go` 评测异步 goroutine 内 `UpdateInferenceEvaluation` 全部 `_ =`（:215/:222/:261）——best-effort 有注释，但评测失败原因可能永久丢失
- `store/task.go:575-580` WakeDependents 内部逐条 UPDATE `_, _ =`，部分失败无汇总

---

## 维度二：接口定义与数据结构不一致

### P0-4 RBAC 鉴权在生产模式下整体失效 ✅（本次审计最严重）
- 位置：`internal/handler/routes.go:27+` RoleTable 键为**对齐填充多空格**（`"POST   /api/v1/tasks"`）；`internal/auth/auth.go:129` 中间件拼 `pattern := r.Method + " " + r.URL.Path`（单空格 + **具体请求路径**）；`auth.go:140-143` 查不到即**放行**
- 双重失效：① 空格数不匹配，所有非参数化路由永不命中；② 参数化路由（`:id/:name/:version`）用具体路径拼接，天然不等
- 链路：生产模式（auth.secret 非空）下所有业务路由角色校验被跳过，仅剩 token 存在性校验，submitter/viewer/infra 角色形同虚设
- 整改：RoleTable 键统一单空格；中间件改为按注册路由模式匹配（go-zero 路由引擎可拿 pattern），查不到默认拒绝（fail-closed）+ 启动期校验 RoleTable 覆盖全部注册路由

### P0-5 errcode 信封码与 HTTP 状态码自相矛盾 ✅
- 位置：`internal/errcode/errcode.go:19` `ErrInvalidRequest ErrCode = 422` vs `:39-40` `httpStatus()` 返回 `http.StatusBadRequest`(400)
- 链路：logic 返回 422 → handler `mapHTTPStatusToErrCode` → `WriteError` 写出 HTTP 400 + body code 422，语义矛盾
- 整改：统一为 422（或明确以 HTTP 状态为准并同步文档）

### P1-5 mapHTTPStatusToErrCode 漏 429 → 配额超限降级为 500 📄
- 位置：`internal/handler/taskhandler.go:274-283`（仅处理 400/422/404/409/503）；logic 配额超限返回 429（`tasklogic.go:106`）
- 影响：客户端无法区分"限流"与"内部错误"，无法按 Retry-After 重试
- 整改：补 `429 → ErrRateLimited`

### P1-6 提交字段全链路丢失：Resources / Template / CancelRequested 📄
- 位置：`types.go:66-67` SubmitReq 有 `Resources`/`Template`；`tasklogic.go:88-104` 构造 model.Task 未写入；`convertTask`(:166-189) 未映射 → TaskResp 永远不返回 resources；`TrainingJobResp` 缺 `CancelRequested`（model 有、convert 丢）
- 影响：客户端提交 resources/template 被静默丢弃；训练取消状态不可见
- 整改：补齐 model→DTO 映射；template 无 model 字段则从 DTO 删除或落库

### P2 其余结构不一致
- 死类型：`types.go ListReq`、`InferenceStatsResp`、`model.SubmitRequest` 声明后无人使用（handler 直读 `r.URL.Query()` / 返回裸 map）
- 创建接口响应形状不统一：多数返回完整对象，Cron/Template/Cluster 仅返回 `{"id":...}`
- 流水线 List（steps=nil）vs Get（steps 有）字段集不一致（omitempty 缓解但契约不统一）
- 鉴权失败信封（`auth.go:195` 裸 map）与业务错误信封（`types.Envelope`）形状不同
- `governancehandler.go:268` `status==0` 死分支（handler 已先判 req==nil）
- DTO 校验缺失：Cron/Template/Cluster 创建无必填校验（可创建空 expression/image）；TimeoutSeconds/Priority/MaxTokens 无边界校验；无 `validate` tag 统一收敛点

---

## 维度三：模块依赖与调用逻辑

### P1-7 错误映射三处重复且行为不一致 📄
- 位置：`taskhandler.go:274-283` mapHTTPStatusToErrCode、`traininghandler.go:31-43` writeMLPlatformError、`governancehandler.go` 多处内联 switch
- 影响：同一映射散落三处，P0-5/P1-5 两类不一致即由此产生且难统一修复
- 整改：收敛为单一 `mapStatusToErrCode` 助手

### P1-8 网关流式断连被熔断器记成功 📄
- 位置：`internal/gateway/gateway.go` 流式分支：写客户端失败跳出循环后 `sendErr==nil && finalStatus==200` 走 RecordSuccess
- 影响：上游中断被记成功，掩盖上游劣化，熔断阈值失真
- 整改：流式写失败显式 `RecordFailure`（或按中断标记状态）

### P2 其余依赖/调用问题
- 默认值双源硬编码：`traininglogic.go:63-84` 与 `pipelinelogic.go:30-62` 独立硬编码同一组训练镜像/实验名/超时/重试（config.Training 已存在却只被部分读取）→ 收敛到 config 一处
- 四个列表默认值四套（governance 100/200、100/500、50/200；inference 50/200）→ 统一常量
- InferenceService Deployment 未打 managed 标签 + `getDeploy` 无 label selector（`inference_controller.go:334/403`）→ label 批量删除形同虚设，且每 CRD 每 5s 全命名空间拉列表（API 放大）
- ConfigMap 只建不更（`training_controller.go:182-195`）：TrainingJob config 修改后训练跑旧配置，reconcile 对期望漂移不收敛

---

## 维度四：命名规范与编码风格

- `taskID`（参数）vs `TaskID`（字段）、`jobID` vs `JobID` 混用（k8s/job.go、eventbus、webhook、queue、training_crd）→ 统一导出字段大写、参数小写已大体成立，残留少量不一致
- 全项目 `log.Printf` 无结构化日志；错误上下文（requestID/taskID）缺失 → 建议统一 `log.Printf("[%s] ...", id, ...)` 或引入 slog
- `context.Background()` + 硬编码超时散布：`gateway.go:706`（3s 日志写）、`main.go`、`redisx/client.go:25` → 提取常量/配置
- `convertCronJob`/`convertTemplate`（`tasklogic.go:309/329`）签名 `func(j any)`，断言失败静默返回 nil → 改具体类型 + 失败返回错误
- metrics 命名体系不统一：网关 API 面为 `/api/v1/llm/*` 但指标全叫 `inference_*`，与 `tasks_*`/`training_jobs_*`/`queue_*` 前缀体系混用 → 统一 `llm_*` 或文档化映射
- `config.go:176` 注释"默认 60s" vs 实际默认 1s（`config.go:215` + yml 1000）→ 注释与代码矛盾
- `config.go:149` `MaxConcurrencyPerModel` 无 SetDefault 且 yml 缺失 → 恒 0，单模型并发上限**静默失效**
- 正面确认：中文注释风格全项目统一；无 TODO/FIXME/HACK 遗留；无 panic 用于生产路径；model↔migration 列对齐良好；convert* 九个函数字段映射完整；store SQL 全参数化无注入面

---

## 维度五：边界条件与异常捕获

### P1-9 store 层 4 个 List 无 limit/offset clamp 📄
- 位置：`store/task.go:255-264`、`store/inference.go:108-115`、`store/training.go:60-83`、`store/pipeline.go:53-60` 直接把 limit/offset 拼进 SQL；对照 `governance.go:69-71` 已在 store 内 clamp（正确范式）
- 边界：PostgreSQL 中 `LIMIT -1` 语义为**无限制**（全表扫描 + OOM 风险），负 offset 直接语法错误；当前仅 logic 层 clamp 兜底，属潜伏缺陷
- 整改：store 入口统一 clamp（0→默认、负→0、超上限→截断）并改 `$N` 参数化

### P1-10 metrics 观测缺口与基数风险 📄
- 位置：`metrics.go:174-183` `ObserveInferenceProvider` 收 `ttftSec/tpotSec` 却 `_ =` —— per-provider TTFT/TPOT 从未记录（调用方已算好白算）；`inferenceProviderRequestsTotal` 的 `version` label 随每次发版无限增长
- 整改：接上 TTFT/TPOT 或删参数；version 改主版本分组或去除

### P2 其余边界问题
- `gateway.go` `estimatePromptTokens` json.Unmarshal 错误忽略按 0 计 → 畸形上游 usage 时成本系统性低估
- `provider/registry.go:107-117` 非 required 且 key 为空时仍发空 Bearer → 空 key 且非 mock 应跳过该 provider
- `provider/mock.go` 忽略 model 名、不校验鉴权 → mock 上线后路由/权限链路假阳性
- `store/governance.go:148-151`、`store/inference.go` scan：017 migration 中 nullable 列直接扫进 string/bool/float64 → 一旦写入 NULL 整个列表接口报错（低概率埋雷）
- `breaker.go` half-open 探测：探测请求若因客户端断连退出未 Record，`probeInFlight` 永久占用 → 该 provider 熔断失效到重启（`gateway.go` attemptLoop 的 ctx.Done 分支需保证 Record）
- 启动期无交叉校验：models 引用不存在 provider → 静默零路由直到 404 排障；auth.secret 为空=dev 免鉴权无告警 → New 期校验 + 启动日志
- `main.go` 信号处理无流式请求排空（drain）→ 长流被截断（低危，可加 shutdown timeout）

---

## 整改清单（按优先级）

| # | 优先级 | 问题 | 位置 | 整改动作 | 成本 | 状态 |
|---|---|---|---|---|---|---|
| 1 | P0 | RBAC 整体失效 | auth.go:129 / routes.go:27 | 键统一单空格；改 per-route 中间件；fail-closed | S | ✅ 已修复 |
| 2 | P0 | errcode 422/400 矛盾 | errcode.go:19/39 | 统一 422 | S | ✅ 已修复 |
| 3 | P0 | Transition 状态机闸门缺失 | store/task.go:283 | 补 IsValidTransition + 终态守卫 | S | ✅ 已修复 |
| 4 | P0 | Training 取消吞错 | traininglogic.go:189 | 错误传播；两 UPDATE 合并事务 | S | ✅ 已修复 |
| 5 | P0 | reconcile AlreadyExists | training_controller.go | IsAlreadyExists 视为幂等成功 | S | ✅ 已修复 |
| 6 | P1 | 幂等 err==nil | inferencelogic.go:93 / pipelinelogic.go:65 | 改 errors.Is(ErrNotFound) | S |
| 7 | P1 | 429 映射缺失 | taskhandler.go:274 | 补 429→ErrRateLimited | S |
| 8 | P1 | Resources/Template/CancelRequested 丢失 | tasklogic/traininglogic convert | 补映射或删字段 | S |
| 9 | P1 | Complete 忽略 WakeDependents | store/task.go:526 | 日志 + 对账补偿 | S |
| 10 | P1 | store List 无 clamp | task/inference/training/pipeline store | 入口 clamp + $N 参数化 | S |
| 11 | P1 | 流式断连记成功 | gateway.go 流式分支 | 写失败 RecordFailure | S |
| 12 | P1 | 错误映射三处重复 | 3 个 handler | 收敛单一助手 | S |
| 13 | P1 | PG↔K8s 分裂无补偿 | inferencelogic Update/Rollback/Scale | K8s 先行或回写 PG | M |
| 14 | P1 | metrics TTFT/TPOT 死参数 + version 基数 | metrics.go:164-183 | 接上或删参；version 分组 | S |
| 15 | P2 | 默认值双源硬编码 | traininglogic/pipelinelogic | 收敛 config 一处 | S |
| 16 | P2 | 死类型/响应形状/校验缺失 | types.go + 3 个 handler | 清理 + 补 required 校验 | M |
| 17 | P2 | ConfigMap 只建不更 | training_controller.go:182 | 加 Update 分支 | S |
| 18 | P2 | Deployment 无 managed label | inference_controller.go:334 | 补 label + selector | S |
| 19 | P2 | 空 key 发空 Bearer / mock 边界 | registry.go:107 / mock.go | 空 key 跳过；mock 校验 model | S |
| 20 | P2 | 注释矛盾/默认值静默关闭 | config.go:176/149 | 改注释；补 SetDefault | S |

**验证方式**：修复后 `gofmt -l`、`go vet ./...`、`go test -race ./...`；P0-1/P0-3/P1-6 补 fake-client/httptest 单测；P0-4 补鉴权矩阵测试（参数化路由 × 角色 × 命中/未命中）。

**正面确认（无需整改）**：store SQL 全参数化无注入；model↔migration 列对齐；convert* 映射完整；核心事务（Transition/Complete/Retry/RequestCancel）规范；gateway stats/quota/canary 锁正确、breaker.State 已加锁、http.Client 无整体 Timeout（流式安全）、body/goroutine 无泄漏；routes 与 handler 一一对应；governance store clamp 为正确范式。
