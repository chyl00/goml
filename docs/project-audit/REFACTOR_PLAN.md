# 技术债务分析与整改规划（REFACTOR_PLAN）

- 项目：`/home/<deploy-user>/goproject/src/base`（Go 后端 + Vue 3 WebUI），`HEAD e4ffe35`
- 编制日期：2026-12-28
- 输入依据：已读取 `docs/project-audit/` 下全部文档：
  - 本轮审计（2026-12-28）：`PROJECT_OVERVIEW.md`、`MODULE_INVENTORY.md`、`DEPENDENCY_MAP.md`、`CODE_QUALITY_AUDIT.md`、`FUNCTION_AUDIT.md`、`RISK_REGISTER.md`
  - 历史留存（2026-12-26）：`BUG_REPORT.md`、`REGRESSION_REPORT.md`、`fixes/test-safety-net.md`
- 问题编号沿用 `RISK_REGISTER.md` 的 **P0-01 ~ P3-03（33 项）**；本文的任务是对已发现问题做依赖关系分析和整改优先级规划，**不重复审计，不修改业务代码、配置或依赖**。本轮仅生成本文件。
- 约束：不整体重写；不同时大规模改多个无关模块；无测试保障不改核心接口；不随意删除旧功能；不为架构先进性引入不必要设计模式；优先现有技术栈（Go/go-zero/PostgreSQL/Redis/K8s/Vue 3/Vitest）。

---

## 一、问题分析

### 1.1 哪些问题是根本原因

33 项问题中，真正驱动大量缺陷的根因是以下 8 类（其余多数是表现或次生问题）：

| 根因编号 | 根因描述 | 直接暴露的问题 | 由它派生/放大的问题 | 判断依据 |
|---|---|---|---|---|
| **R1** | **构建、部署、配置的“真相源”分裂，且没有可执行校验**：构建顺序散落在 Makefile/CI/Dockerfile，Helm 双 Chart，`config.yml` 注释/默认值与 `config.Load` 校验矛盾，文档与模板不在 CI 中验证 | P0-01（embed 构建）、P0-02（镜像/发布链）、P0-03（Compose/Helm 启动校验）、P1-11（Helm simulate=true）、P2-11（配置/文档漂移） | P3-01（仓库/文档混乱的一部分）、部署事故掩盖其他问题 | 同一条事实（前端产物/配置项/密钥/运行模式）存在多份定义，没有任何一处校验能保证一致；改动任一处都会破坏另一处 |
| **R2** | **身份与授权边界未统一**：业务数据把 `submitter/creator` 当作客户端字段，服务端没有统一 actor 上下文与资源归属校验；仅 workspace/repo/project/governance 用了 `authz.go` | P1-02（submitter 可伪造/配额绕过）、P1-01（核心资源无归属过滤/IDOR）、P2-05（devResetToken/限流进程内）、P2-14 中网关 Key/模型列表子项、P2-11 中默认开发 Key | P2-03 配额失效；P0-04/P1-10 被放大（越权枚举目标 ID 更容易）；审计/所有权数据失真 | P1-01 与 P1-02 是同一根因的“决策层（授权）”和“数据层（身份来源）”两面；必须先收口身份来源，再统一授权决策 |
| **R3** | **外部输入资源（文件路径、URL、请求体）没有统一沙箱/校验边界**：路径直接进 `os.Open/Stat/Copy`，URL 只判 http(s) 前缀，handler 各写解析/错误映射 | P0-04（任意本地文件读取）、P1-10（外部推理 SSRF）、P2-07（Update 校验弱）、P2-08 的 DNS rebinding 子项、P2-14 部分（解析不一致/`err.Error()` 泄漏） | 导出/归档/健康探测/Gateway 转发多个出口重复出现同一类安全缺陷；每增加一个文件/URL功能就可能复制一份漏洞 | 多个模块重复手写“看起来像路径/URL 就信任”的代码；修复一个入口不解决同根因的其它出口 |
| **R4** | **任务/资源生命周期没有单一状态机与事务协调点**：状态、队列、并发名额、外部资源（K8s/MLflow/文件）、事件/回调由 store、scheduler、worker、logic 多处各自修改，DB 与 Redis/外部副作用非原子 | P1-03（依赖/Blocked 推进不推队列）、P1-04（CRD 失败漏 PG 名额）、P1-06（数组部分失败/丢 Resources/幂等竞态）、P1-07（训练取消不闭环）、P1-12（LIMIT 100 + 倒序饥饿）、P2-02（缺失上游永久 Blocked）、P2-03（配额非原子/O(N)）、P2-04（无原子认领重复派发）、P2-06（血缘多写非事务） | P1-03 的权宜 `requeueLater` 派生出 P2-04；P1-04/P1-12 导致名额泄漏与队列饥饿；P1-05/P1-08 的“修不了就加分支/模拟”进一步复杂化 | `WakeDependents` 与 `wakeBlocked` 重复实现；PG 并发名额与 Redis limiter 双轨；任务状态分散三处是源码可见事实 |
| **R5** | **后台可靠执行模型缺失**：用“请求内 goroutine/每副本独立 while 循环 + 进程内存状态”实现异步任务，没有持久化任务、租约、恢复、主从协调、执行器抽象 | P1-09（导出/批量无 recover、无恢复、超时状态写不回、本地 `/tmp` 不共享）、P1-05（Redis 不可用不启动 dispatch、限流 fail-open）、P1-08（无 K8s 模式核心功能残缺）、P2-01（多副本重复触发 Cron/Sensor/Pipeline）、P2-05 的进程内登录限流 | P1-11 的 simulate 与 K8s 双写、P1-07 的取消无对账、P2-04 队列无 ack | `worker.Start` 多分支条件、`go func` 无恢复、循环仅按 K8s 条件启动、无 leader 机制 |
| **R6** | **分层与接口边界被侵蚀**：Store 超级接口依赖 HTTP DTO 并做运行时断言；logic 反向依赖 gateway；gateway 依赖具体 store；types 依赖 mlflow 类型 | P2-12（架构耦合）、P3-03（model/types 重复、parseObject 等重复基线）、P2-14 的接口/契约分散 | P2-10（测试难以编写/替身巨大）、P2-09（半成品难以收口）、P2-13（前端大组件/接口重复的部分背景） | `go list` 依赖边与源码 import 直接可见；每次新增功能继续往大接口/大文件加方法 |
| **R7** | **测试与工程门禁不足（过程根因）**：16 个包零测试、CI 漏跑已存在测试包、E2E/Lighthouse/protoc 未入 CI、200 条未提交变更、旧文档和旧资产混杂 | P2-10（测试/CI 缺口）、P3-01（仓库清理）、P3-03（重复代码基线）、P2-13 中缺少回归门禁 | 使得 R1–R6 的缺陷长期存在；任何重构缺乏安全网，容易“越修越坏” | `ci.yml`/Makefile 包列表、零测试目录扫描、git status |
| **R8** | **功能边界与“完成定义”失焦**：为对标大厂先铺概念/界面/字段，缺少端到端接线与验收就进入仓库 | P2-08（Webhook 未接线、EventBus 无消费者）、P2-09（Clusters 仅 CRUD、Queues/Sensors 无 API、gRPC/proto 零引用）、P2-05（找回密码无投递通道）、P1-08（无 K8s 模式定位不清） | 文档/UI 宣称与实现不一致（P2-11 部分）、后续开发者重复造未完成能力、评审噪音 | grep/路由表/生产引用核对均确认“只有壳或未接线” |

> 结论：**优先处理的不是 33 个独立缺陷，而是 R1（让系统能运行）→ R3/R2（安全边界）→ R4/R5（状态机与执行模型）→ R7（安全网，作为前置）→ R6/R8（结构收口与清理）**。

### 1.2 哪些问题是其他问题引起的次生问题

| 次生问题 | 直接上游根因/问题 | 关系说明 | 处理含义 |
|---|---|---|---|
| P2-04 队列重复消息/派发无原子认领 | P1-03 的 `requeueLater(500ms)` 权宜链 + P1-05 队列/Redis 弱可靠性 + R4 | 为弥补“Blocked→Running 不推队列”而反复重入队，重复消息迫使消费者靠判断兜底，但判断本身无锁 | 单独给 `dispatchOne` 加锁只是局部补丁；必须先统一状态机与队列出口（S6→S7） |
| P1-05 Redis 故障派发停摆/fail-open | R4（队列与名额分离）+ R5（循环启动条件）+ 缺少运行模式定义 | Redis 被同时当队列、限流、缓存、事件总线，故障后没有降级执行器；日志声称 direct-k8s 但无实现 | 在状态机与执行模式明确后统一处理（S8），不要只在日志/单个 limiter 上打补丁 |
| P1-08 无 K8s 模式功能残缺 | R4 + R5 + R8（模式定位未定义） | `worker.Start` 条件分支导致取消、任务、训练、流水线、推理循环缺失或依赖 simulate | 先做产品模式决策（是否支持无 K8s），再实现统一执行器或明确拒绝（S8） |
| P1-11 Helm 默认 simulate=true | R1（Helm values 与生产默认漂移）+ R5（simulate 与真实 K8s 双写） | 默认配置把教学模式带入生产；即使 Helm 能启动也会随机误完成真实任务 | 随 S0 启动基线先关默认值并加校验；长期靠模式互斥 |
| P2-02 CheckDeps 缺失上游永久 Blocked | R4 | 依赖状态检查只分“满足/未满足”，未把“上游不存在”建模为错误 | 随 S6 提交/依赖契约一起修 |
| P2-03 配额 O(N) 扫描/TOCTOU/只计 Running | R4（提交与配额非原子）+ R2（submitter 可伪造） | 预检在 logic、插入在 store；既慢又存在竞态，且配额键来自请求体 | 先修身份来源（S4），再随 S6 用 SQL/事务原子化 |
| P2-06 实验数据血缘漏边且重试不补齐 | R4（多写非事务 + 早退幂等） | 数据与关系边非事务；同 ID 重试直接返回旧记录不补边 | S11 与接口一致性一起改为事务/幂等 upsert |
| P2-07 推理 Update 校验弱/缓存旧模型 | R3（校验未抽取共享）+ R4（状态/缓存副作用无统一出口） | Submit/Update/Scale 三套手写校验；模型名变更只清一边缓存 | S2 与 SSRF 同模块一起修，避免二次触碰 |
| P1-01 资源 IDOR 放大 P0-04/P1-10 | R2（无归属校验）+ R3（路径/URL 边界） | P0-04/P1-10 本身允许任何 submit 用户触发；IDOR 又让 viewer 可枚举/下载他人导出与日志，扩大泄漏面 | 安全止血和归属隔离分阶段，但 S5 验收必须覆盖这两类资源的越权组合 |
| P2-14 请求解析/错误/网关鉴权细节不一致 | R6（接口边界分散）+ R3（输入校验无统一层）+ 部分 R2（Key 身份/模型过滤） | 每个 handler 自行解析和映射错误；网关 ModelsHandler 丢弃 Identity；DB 错误统一成 401 | S11 统一契约；网关 Key 子项也可在 S4 后随身份收口处理 |
| P2-13 前端大组件/chunk/请求无超时 | R7（缺前端规范/测试门禁）+ 快速迭代替换成本低 | 组件规模膨胀、内联样式、API 客户端细节不统一；E2E/Lighthouse 未入门禁，回归不可见 | 明确延后到 S15，不占用核心链路工期 |
| P2-11 配置/文档漂移与 P3-01/P3-03 | R1/R7（无自动校验/清理机制） | 双 Chart、旧 README、旧审计文档、200 条工作区变更都是过程缺口的沉积 | S0 先修阻断启动/构建的最小部分；完整清理放 S14 |
| P2-05 找回密码无投递/开发后门/内存限流 | R8（功能未完成）+ R5（进程内限流）+ R2（安全默认） | 只实现了接口无通知通道；devResetToken 可被滥用；限流不能多副本共享 | 先加安全默认约束，完整方案留 S13（需产品决策） |
| P2-08 Webhook 未接线/EventBus 无消费者 | R8（完成定义缺失）+ R3（URL 校验 DNS rebinding） | 字段/包/CRD 字段都建了但无调用链；URL 校验只在校验时解析 | 先确保不可达窗口内不出事；待状态机具备 outbox 后在 S13 决定接线或明确冻结 |
| P2-09 Clusters/Queues/Sensors/gRPC 表面实现 | R8（过度对标）+ R6/R7（测试与完成定义缺失） | 只有 CRUD/生成代码/未暴露 API，无真实执行链路 | 先冻结扩展（本计划生效即不再加新能力），S13 做去留决策，不随意删除 |

### 1.3 哪些问题属于同一个根因（归组）

| 根因组 | 问题集合 | 核心共同点 | 建议处理方式 |
|---|---|---|---|
| **G1 构建/部署/配置真相源**（R1） | P0-01, P0-02, P0-03, P1-11, P2-11（部分 P3-01） | 多份手工维护的构建/部署/配置定义没有 CI 校验 | 统一入口 + 模板测试 + 单一 Chart；作为 S0 |
| **G2 身份与授权边界**（R2） | P1-01, P1-02；P2-05 的安全默认/限流；P2-14 的网关 Key/模型列表子项；P2-11 的默认开发 Key | 信任客户端身份字段/默认凭证；没有统一 actor→resource 授权决策 | 先强制 JWT 身份（S4）→ 资源归属隔离（S5）→ 剩余凭证规则随 S2/S11/S13 |
| **G3 外部输入安全边界**（R3） | P0-04, P1-10, P2-07, P2-08（URL 校验），P2-14 的解析/错误信息部分 | 文件/URL/请求体入口校验散落、宽松 | 权重沙箱（S1）与外部端点安全（S2）先行；通用解析/错误在 S11 收口；Webhook 校验随 S13 |
| **G4 任务/资源状态机**（R4） | P1-03, P1-04, P1-06, P1-07, P1-12, P2-02, P2-03, P2-04, P2-06 | 状态/队列/名额/外部副作用多处修改、无单一事务边界 | S6（提交/数组/配额/依赖）→ S7（调度/派发/名额）→ S9（训练取消/导出/批量）→ S11（血缘事务） |
| **G5 后台执行/多模式模型**（R5） | P1-05, P1-08, P1-09, P2-01, P1-11（simulate 双写）, P2-05（内存限流） | 进程内 loop/goroutine、无持久化/租约/主从、Redis/K8s 假设永远健康 | S8（模式与降级）→ S9（异步持久化/对账）→ S10（多副本协调） |
| **G6 分层/接口边界**（R6） | P2-12, P3-03, P2-14 的解析/错误/死代码部分 | 大接口、跨层依赖、DTO/模型重复、请求契约不统一 | 先冻结新增跨层依赖；S11 统一契约；S12 做增量拆接口 |
| **G7 测试与仓库门禁**（R7） | P2-10, P3-01, P3-03 的重复扫描/基线 | 测试/CI/仓库卫生缺门禁 | S3 建后端安全网；前端门禁随 S15；仓库/文档清理在 S14 |
| **G8 功能完成定义**（R8） | P2-08, P2-09, P2-05, P1-08（模式定位） | 先铺概念/接口未做端到端验收 | 立即冻结新增；S8 定模式；S13 逐项完成/隐藏/废弃 |

### 1.4 哪些模块存在重复职责

| 职责 | 重复/分散位置 | 证据后果（问题编号） | 收口方向 |
|---|---|---|---|
| 任务状态迁移与入队 | `store/task.go`（Submit 初始 phase、Complete→WakeDependents、Transition）、`scheduler.go`（wakeQueued/wakeGang/wakeBlocked/preempt/simulate）、`worker.go`（dispatchOne/reconcileOne/processCancelRequests/requeueStalledTasks）、`logic/tasklogic.go`（提交编排/数组幂等/入队） | P1-03, P1-04, P1-06, P1-12, P2-02, P2-04 | S6/S7 建立唯一状态迁移 + 入队/名额协调入口；删除重复实现而非新建大框架 |
| 依赖满足判断 | `store.WakeDependents` 与 `scheduler.wakeBlocked` 各自实现“Blocked→Running” | P1-03, P2-02 | 合并为一个状态迁移调用点 |
| 任务重投递/兜底 | `worker.requeueLater(500ms)`、`worker.requeueStalledTasks(10s)`、重复提交 `Queue.Push` | P2-04（及 P1-03 的忙轮询） | S7 统一为带认领/退避的兜底机制；队列消息幂等 |
| 并发组限额 | scheduler 的 PG `concurrency_counter`（AcquireSlot/ReleaseSlot）与 worker 的 Redis `limiter` 两套 | P1-04（失败只释放一边）、容量/计数不一致 | S7 统一真相源（PG 为名额真相，Redis 降级/移除或严格镜像） |
| 训练资源清理/取消 | `traininglogic.CancelTrainingJob/RetryTrainingJob` 直接删资源，`worker` 负责派发与对账，二者都可改状态；没有清理对账拥有者 | P1-07（删除失败仍置终态、竞态孤儿） | S9 明确“worker 对账为资源清理唯一拥有者”，logic 只登记意图 |
| 推理服务校验/探测/缓存 | `inferencelogic` 的 Submit/Update/Scale 校验、`k8s/inference_controller` 健康探测、`gateway` 路由缓存失效 | P1-10, P2-07 | S2 抽取共享校验函数与统一安全 Transport/缓存失效；不新建服务 |
| 权重/导出文件复制 | `modelversionlogic`、`experiment_helpers`、`experimentdatalogic`、`exportlogic` 各自处理本地路径与复制 | P0-04 | S1 收口为同包内一个路径校验+归档辅助（避免过度抽象） |
| 请求解析/错误映射 | 各 handler 混用 `httpx.Parse`/`decodeJSONBody`/手写 switch；`errorx`、`errcode`、handler 映射多处；OpenAI 独立错误壳 | P2-14 | S11 统一 `/api/v1` 入口工具与错误码表；`/v1` 保留 OpenAI 契约但显式映射 |
| 终态通知/事件 | `store.Complete` 发布 EventBus、`TaskLogic.FireWebhook`（未调用）、CRD `WebhookURL` 字段、worker 对账 | P2-08 | S13 先决定去留；若实现，统一由 `task_event`/outbox + 单 worker 投递；在此之前冻结 |
| 认证/权限判断 | 路由 `RoleTable`、中间件、`logic/authz.go`、各 logic 手写 owner 判断 | P1-01, P1-02, P2-14 | S4 统一 actor 上下文，S5 统一资源授权函数；RoleTable 继续保留角色层 |
| 路由/接口契约 | `handler.RoleTable`、`business_routes.go`、`swagger.Catalog`、`proto/gen`（未用） | P2-09, P2-14, P3-03 | 保留现有 OpenAPI/路由一致性测试；proto/gen 在 S13 决定处置 |

### 1.5 哪些模块存在不合理依赖

| 依赖边 | 为什么不合理 | 证据/影响（问题编号） | 目标边界（不引入新框架） |
|---|---|---|---|
| `internal/logic` → `internal/gateway`（具体实现包） | 业务层反向依赖传输/编排包；gateway 里含 HTTP handler、Provider 路由、缓存/配额 | `batchinferencelogic.go`、`aiassistlogic.go`、`playgroundlogic.go` 直接调 `svcCtx.Gateway.PlaygroundCall*`；无法替换、测试替身重（P2-12） | S12：在 logic 侧定义最小 `InferenceCaller` 接口（或中立包），gateway 实现；避免新增 DI 框架 |
| `internal/store` → `internal/types` | 存储层依赖 HTTP DTO，且 `CreateTemplate` 对 `*types.TemplateReq` 做运行时断言 | `store/interfaces.go`、`store/task.go`；编译期安全失败、类型耦合（P2-12） | S12：store 只接收 `model`/领域命令结构；渐进去掉 `types` import |
| `internal/gateway` → `internal/store`（具体 sentinel/接口） | 网关只需要错误语义/少量查询却 import 具体存储包 | `gateway/security.go:95` 使用 `store.ErrNotFound`；`gateway.go` 使用 store.Store（P2-12） | S12：抽取中立 `ErrNotFound`/领域查询接口；或 gateway 内定义最小接口 |
| `internal/types` → `internal/mlflow` | API 契约层引用外部客户端模型类型，MLflow 模型变更会穿透到 HTTP 契约 | `types/types.go` 使用 mlflow 类型（P2-12） | S12：types 改本地 DTO，映射放在 mlflow 适配层 |
| `exportlogic` / `modelversionlogic` → 本地文件系统（直接 `os.Open/Stat/Copy`） | 无存储抽象/路径边界；多副本/容器重启不可共享且可读任意文件 | P0-04, P1-09 | S1 先加固路径校验；S9 统一共享存储/对象存储配置（决策后） |
| `worker.Start` 内部混合启动 scheduler、训练/推理/流水线/Cron/Sensor/取消循环 | 依赖 K8s/Redis 存在性与单实例假设；生命周期不可独立测试/协调 | P1-05, P1-08, P1-09, P2-01 | S8/S9/S10：先明确模式与循环所有权，再抽象最小执行器/租约辅助；不做微服务化 |
| `bootstrap` / `svc.ServiceContext` 全量装配与暴露 | 构造一个 handler/logic 需持有全部基础设施；测试困难、循环/耦合增加 | P2-12, P2-10 | S12 随 Store 领域接口拆分收窄；保持现有构造函数兼容包装 |
| `scheduler`/`worker` 直接读/改 `task` 表与 store 状态 | 状态逻辑跨包复制，无法单测完整状态机 | P1-03/P1-04/P1-12/P2-04 | S6/S7 先在 store 层收口状态迁移事务方法，再让 scheduler/worker 调用 |
| 前端 `IdeView`/`ReposView` 单体直连多个 API 模块 | 视图+状态+表单+API 调用混在一起；无统一请求超时/错误契约；86 处内联样式 | P2-13 | S15 拆分容器/子组件/composable，统一 API client；不换框架 |

### 1.6 哪些接口和数据结构需要统一

| 契约/数据结构 | 当前分裂状态 | 统一目标 | 关联问题/阶段 |
|---|---|---|---|
| **认证主体（Actor）** | JWT claims 只在少数 logic 使用；submitter/creator 从请求体取；`authz.go` 仅 4 类资源调用 | `context` 注入不可伪造 actor（userID/role/project scopes）；所有资源写入/审计/配额只取 actor | P1-02（S4）、P1-01（S5） |
| **资源归属（Project/Owner）** | `projects` 表仅覆盖 governance/API key；核心资源表无 `project_id/owner`，列表无过滤 | 核心资源统一 `project_id` + 查询过滤契约；历史数据使用默认项目回填；管理员全局视角显式化 | P1-01（S5） |
| **任务提交契约** | `types.SubmitReq`、数组分支、单任务分支、store `Submit/SubmitArray`、CRD mapping 各自构造 Task；数组漏 `Resources`、幂等语义不一致 | 单一任务构造/校验函数；`Submit` 返回插入结果供幂等入队；数组全量幂等/事务批量；缺失依赖策略统一（提交拒绝或超时失败二选一） | P1-06/P2-02（S6） |
| **任务状态迁移/并发名额/队列信号** | store/scheduler/worker 多处 `UPDATE phase`；PG `concurrency_counter` 与 Redis limiter 双轨；队列消息仅 taskID、无 ack/版本 | 状态迁移统一由 store 层方法（CAS）完成，并同步处理名额/入队（或 outbox）；名额真相源统一为 PG；队列消息带幂等键/尝试次数或由 DB 认领保证幂等 | P1-03/P1-04/P1-12/P2-04（S7） |
| **配额口径** | logic 分页扫描 Running 按 submitter 内存计数；预检与插入非原子；submitter 可伪造 | SQL 计数 + 索引；提交事务内原子校验/预留；配额键为 actor；口径明确（先保持“Running 上限”，是否计 Queued 由决策确认） | P2-03（S6） |
| **外部资源 URL / 权重路径（artifact contract）** | 权重 `WeightPath` 可为任意本地路径/`file://`/URI；导出直接复制；external endpoint 任意 http(s)；Webhook URL 仅校验时解析 | 统一安全路径解析（允许根目录+后缀+大小+非 symlink 逃逸）；统一安全 URL/Dialer（禁私网/回环/元数据、绑定解析 IP、禁重定向）；artifact 外部 URI 仅作为引用不读取 | P0-04（S1）、P1-10/P2-07（S2）、P2-08（S13） |
| **实验数据 + 血缘关系** | create 先写数据再写边，边失败仅日志；重试早退不补边 | ExperimentData 与 lineage edges 同事务（或幂等 upsert + 可重试） | P2-06（S11） |
| **`/api/v1` 请求解析与错误响应** | `httpx.Parse` 与 `decodeJSONBody` 混用；部分忽略解析错误；400/422/500 语义不一致；500 暴露 `err.Error()`；`matchLabels` 死代码/畸形过滤退化全量 | 统一解析 helper + 严格查询校验；错误码表（校验=422/显式 400、未找到=404、冲突=409、限流=429、内部=500 固定文案+日志 ID）；删除死代码并修正过滤语义 | P2-14（S11） |
| **网关 API Key 身份/模型列表** | `ModelsHandler` 丢弃 Identity；DB 非 NotFound 错映射 401；Key 缓存多副本 5s 失效延迟 | 统一 Identity 使用（AllowedModels 过滤）；DB 错误 503；吊销缓存用现有 Redis Pub/Sub 或可接受 TTL 并文档说明；默认开发 Key 不进生产 | P2-14 子项（S11，必要时 S4 协助） |
| **Store 接口 / DTO 映射** | `Store` 158 方法/20 `any`；store 依赖 `types`；model/types 重复 23 行；types 依赖 mlflow | 按领域拆小接口；领域输入结构；`types` 只做 HTTP DTO，MLflow 类型在适配层映射；建立架构门禁 | P2-12/P3-03（S12） |
| **后台异步任务状态/存储契约** | 导出/批量/训练取消各自用内存/局部字段；状态名/恢复语义不统一；产物落 `/tmp` | 持久化任务记录（状态、attempt、租约/心跳、错误、产物位置）；统一领取/恢复/终态写回（独立 ctx）；共享存储或对象存储契约（决策） | P1-07/P1-09（S9） |
| **配置 schema / Helm values / 文档** | config.yml、Helm values、Compose env、README、bootstrap 注释矛盾；双 Chart | 单一配置契约：必填项/默认值/环境变量映射有测试；Helm/Compose 渲染产物用同一校验器验证；唯一 Chart | P0-03/P1-11（S0）、P2-11（S14） |

### 1.7 哪些问题不解决会持续产生新的技术债务

1. **R1 构建/部署/配置真相源分裂（P0-01/02/03/P1-11/P2-11）**：每新增一个环境变量/部署选项都要改 config、Compose、values、configmap、README；漏改一处就再次“不可启动/不可发布”。
2. **R7 测试与 CI 门禁不足（P2-10/P3-01）**：无核心状态机/队列/worker 测试，后续任何修 Bug 都可能回归；16 个零测试包 + CI 漏跑让新代码继续在没有保护的情况下进入主干。
3. **R4 状态机分散（P1-03/04/06/12/P2-02/03/04）**：每新增一种任务类型/错误路径，就要在 store/scheduler/worker/logic 各补一次判断，复制出更多卡死/漏名额/幂等分支。
4. **R5 后台执行模型缺失（P1-05/07/08/09/P2-01）**：每新增一个异步功能（导出/批量/评估/Webhook/后续流水线任务）都会再写一个 `go func`/独立 loop/内存状态，继续产生重启丢失、多副本重复、无恢复任务。
5. **R2/R3 安全边界未统一（P0-04/P1-01/02/10/P2-08）**：每新增资源 API/文件导出/外部 URL/回调字段都要重新发明校验；只要漏一处就是新的越权/SSRF/文件读取。
6. **R6 分层边界侵蚀（P2-12/P2-14/P3-03）**：继续往 158 方法 Store 和 1401 行 Gateway 加逻辑、继续让 handler 各写解析，后续拆分会越来越贵，clone 的 DTO/工具函数继续扩散。
7. **R8 未收口功能（P2-08/P2-09/P2-05）**：未接线的 Webhook/EventBus、无 API 的 Queues/Sensors、零引用 gRPC/proto 继续被文档/评审当作已完成，误导后续开发在其上叠加。
8. **P2-13 前端无组件/测试约束**：继续在 `IdeView.vue`（1904 行）叠加功能，组件更臃肿、chunk 更大、E2E 无法覆盖。

### 1.8 哪些问题可以暂时保留、不值得现在重构

| 项目 | 暂缓理由 | 当前止损/约束 | 何时再处理 |
|---|---|---|---|
| P2-12 完整 Store 接口拆分/网关解耦 | 不直接造成当前运行/安全故障，但改动面跨整个 codebase；在身份/归属/状态机接口未稳定、测试网未建立前做会高返工、高回归风险 | 立即执行“冻结新增跨层依赖”：新代码不得新增 `store→types`、新增 `any`、`logic→gateway`；S3 测试网建立 | 核心 P0/P1 与 S11 契约统一完成后，S12 增量拆（按领域小 PR） |
| P2-13 前端巨型组件拆分、chunk 优化、无障碍全面整改 | 属可维护性/体验优化，非核心业务/数据安全；UI 改动回归成本高 | 新增功能暂缓叠加到 IdeView/ReposView；先保留现有功能，确保 API 契约不再变 | 后端契约稳定、清理阶段后，S15 专项做；不在本阶段大改 UI |
| P2-09 Clusters/Queues/Sensors/gRPC/proto 清理或补全 | 需要产品决策：补全成本高、删除有外部引用风险（违反不随意删旧功能） | **冻结**：不再新增功能/接口/文档宣称其可用；UI/文档标注实验性/未启用 | S13 经用户确认后逐项“补全/隐藏/废弃”；之前不动核心代码 |
| P2-08 Webhook/EventBus 完整接线或删除 | Webhook 目前全仓无调用方，不可达；EventBus 无消费者；真正接线需要状态机 outbox/安全 URL/签名重试体系 | 保持 `callbackUrl` 不宣称可用；不新增消费者；先不接线；DNS rebinding 只记录为待修（不可达） | S7 状态机稳定、S2 安全传输可复用后，S13 决策实现或冻结 |
| P2-05 找回密码邮件通道/多副本登录限流 | 当前生产默认 `devResetToken=false` 时功能不可用但无接管风险；接邮件/SSO 需产品与基础设施决策 | 运维/配置禁止生产开启 `devResetToken=true`；保留现有接口不做新扩展 | S13 按决策接入通知通道或明确下线/隐藏；限流共享在 Redis 运行模式确定后补 |
| P2-11 双 Chart/旧文档/探针/标签/README 全面清理 | S0 只修阻断启动/构建的最小部分即可恢复运行；其余文档/Chart 清理不阻塞功能 | S0 后旧 Chart 标注弃用；不再新增新模板；发布只走已修复 Chart | S14 集中清理（与仓库工作区整理一起） |
| P3-01 200 条未提交变更、web/legacy、根旧二进制 | 需先与用户确认变更归属，不能盲目清理/丢弃用户工作；不阻塞安全/核心修复 | 整改开始前先冻结基线/备份；每个阶段单独分支/提交；不混入无关改动 | S14 逐项确认后归档/提交/清理 |
| P3-02 下载 URL revoke 时机、SSE 分片、密码重置 token 顺序等小边界 | 影响小、局部、非核心链路 | 记录待办；密码重置 token 顺序随 S13 P2-05 顺带修；前端项随 S15 | S15 / S13 |
| P3-03 重复代码/parseObject/DTO 重复清理 | 需先完成 S12 的 DTO/边界统一，否则清了又长 | 架构门禁允许现有基线但禁止新增重复块 | S12 一并收尾（后端 DTO/重复 + 前端 `parseObject` 统一） |
| 性能优化（DB 池 20/5 硬编码调参、前端 Lighthouse 提速、AI 搜索超时调优等） | 当前优先正确性/安全/可运行；性能问题多在负载/体验层 | 只有和正确性直接相关的性能问题（P2-03 配额 O(N)）随功能阶段一起修 | S6 修配额；其他性能调优留到 S15 或运行出现瓶颈后按数据驱动 |
| 任何“整体重写/推倒重构/引入消息队列/微服务/gRPC 落地”提议 | 违反约束，且当前没有测试与契约保护；成本远超收益 | 明确不采纳；S13 对 gRPC 只做去留决策，不启动微服务化 | 待业务规模/团队需求变化另行立项 |

---

## 二、建立问题依赖关系

### 2.1 总体依赖图（根因 → 直接问题 → 次生症状）

```mermaid
flowchart TD
  R1["R1 构建/部署/配置真相源分裂"] --> P001[P0-01 embed构建]
  R1 --> P002[P0-02 镜像/发布链]
  R1 --> P003[P0-03 默认启动失败]
  R1 --> P111[P1-11 Helm simulate=true]
  R1 --> P211[P2-11 配置/文档漂移]

  R2["R2 身份与授权边界缺失"] --> P102[P1-02 submitter伪造]
  R2 --> P101[P1-01 资源越权IDOR]
  R2 --> P205[P2-05 找回密码/内存限流]
  R2 --> P214A[P2-14 网关Key/模型列表子项]
  P102 --> P101
  P102 --> P203[P2-03 配额失真/绕过]

  R3["R3 文件/URL/输入沙箱缺失"] --> P004[P0-04 任意文件读取]
  R3 --> P110[P1-10 外部推理SSRF]
  R3 --> P207[P2-07 推理Update校验/缓存]
  R3 --> P208A[P2-08 URL校验DNS rebinding]
  R3 --> P214B[P2-14 解析/错误不一致]
  P101 --> P004放大[放大P0-04/P1-10泄漏面]
  P110 --> P101

  R4["R4 任务/资源生命周期无单一状态机"] --> P103[P1-03 依赖推进不推队列]
  R4 --> P104[P1-04 CRD失败漏名额]
  R4 --> P106[P1-06 数组部分失败/丢Resources]
  R4 --> P107[P1-07 训练取消不闭环]
  R4 --> P112[P1-12 调度饥饿]
  R4 --> P202[P2-02 缺失依赖永久Blocked]
  R4 --> P203
  R4 --> P204[P2-04 重复派发]
  R4 --> P206[P2-06 血缘漏边]
  P103 --> P204
  P104 --> P103
  P203 --> P102

  R5["R5 后台执行模型缺失"] --> P105[P1-05 Redis降级/限流fail-open]
  R5 --> P108[P1-08 无K8s模式残缺]
  R5 --> P109[P1-09 导出/批量异步无恢复]
  R5 --> P111
  R5 --> P201[P2-01 多副本重复触发]
  R4 --> P105
  R4 --> P108
  R5 --> P107

  R6["R6 分层与接口边界侵蚀"] --> P212[P2-12 Store/Gateway/Logic耦合]
  R6 --> P303[P3-03 重复DTO/工具]
  R6 --> P214B
  R6 --> P210[P2-10 测试困难]

  R7["R7 测试/CI/仓库门禁不足"] --> P210
  R7 --> P301[P3-01 200变更/legacy/旧文档]
  R7 --> P213[P2-13 前端大组件/无门禁]
  R7 --> P303

  R8["R8 功能完成定义失焦"] --> P208[P2-08 Webhook未接线/EventBus无消费者]
  R8 --> P209[P2-09 Clusters/Queues/Sensors/gRPC表面实现]
  R8 --> P205
  R8 --> P108
```

### 2.2 关键依赖链/先后约束（不能当独立任务处理）

| 前置问题/动作 | 后续问题 | 关系类型 | 为什么不能颠倒/单独修 |
|---|---|---|---|
| S0（P0-01/02/03/P1-11） | 所有阶段 | **运行前提** | 不可构建/不可启动时无法部署验证任何修复；Helm 默认 simulate=true 会造成“修完就误完成真实任务”的次生事故 |
| S1（P0-04）+ S2（P1-10/P2-07） | S4-S12 | **安全止血优先** | P0-04 是可直接利用的任意文件读取；P1-10 可被任意 submit 触发。它们与业务状态机相对解耦，且有各自模块测试保护，可先于全局测试网完成 |
| S3（P2-10 后端测试/CI） | S4/S5/S6/S7/S8/S9/S11/S12 | **硬前置（约束3）** | 后续均涉及身份上下文、Store 提交接口、状态迁移、队列/名额、后台任务、接口契约等核心接口；没有回归测试与 CI 门禁不得修改 |
| P1-02（S4 身份注入） | P1-01（S5 归属隔离）、P2-03（S6 配额原子化） | **数据前提** | 归属过滤与配额键必须先有可信 actor；否则是在可伪造的 submitter 上建授权/配额，全部白做 |
| P1-01（S5 资源归属） | P0-04/P1-10 暴露面收窄；P2-03 配额范围；导出/日志/训练/推理列表 | **权限前提** | 在归属隔离前，viewer 仍可枚举他人创建的资源 ID/导出/日志，安全止血不完整；但 P0-04 本身必须先在 S1 关闭 |
| P1-06 + P2-02 + P2-03（S6 提交契约） | P1-03/P1-04/P1-12/P2-04（S7 调度派发） | **接口/数据前提** | S7 的原子状态机/名额/认领依赖“提交返回 inserted、数组全量幂等、依赖错误语义、配额原子”稳定；先改调度会在不稳定提交契约上叠补丁 |
| S7（任务状态机/队列/名额） | S8（Redis/无K8s模式）、S9（异步后台任务）、S10（多副本协调） | **执行模型前提** | P1-05/P1-08 的降级和模式分叉、P1-09 的恢复循环、P2-01 的租约都要挂在已收口的状态迁移/队列语义上；否则会复制新分支 |
| S9（异步持久化/取消对账） | S10（多副本协调）、S13 Webhook if enabled | **机制前提** | 异步任务没有持久化任务/领取/恢复前，多副本 leader 选举只能防循环重复、防不了任务重复；Webhook 若接线需可靠的终态事件/outbox |
| S4+S5+S6+S7+S9 | S11（接口/数据一致性）、S12（架构边界） | **契约稳定前提** | 统一解析/错误/血缘事务要改 handler/store 接口；Store 接口拆分必须等核心资源/状态接口稳定，否则返工 |
| S11（契约统一）+ S3（测试） | S12（Store 拆分/去耦合） | **安全重构前提** | 无统一错误/解析/DTO 契约与测试保障下拆接口会改变外部行为；S12 仅做等价重构 |
| S12（DTO/重复清理） | P3-03 关闭 | **收口前提** | `model/types` 重复与 `parseObject` 清理依赖 S12 的 DTO 映射边界；提前删会破坏引用 |
| S1/S2（安全校验工具）+ S7/S9（状态/outbox） | S13 Webhook/EventBus 接线 | **功能前提** | Webhook 接线前必须有安全 URL/Dialer、可靠终态事件与重试；否则接入即引入 SSRF/丢失/重复 |
| 用户/产品决策（见第 6 节） | S0/S5/S8/S9/S13/S14 | **决策前置** | 目标主机/单 Chart、租户模型、无 K8s 模式、存储方案、功能去留未确认前贸然实施会造成返工或违规（删旧功能） |

### 2.3 正面依赖/可复用关系（按现有代码做增量，不重造）

- 已有 `internal/util`（列表规范化、退避 `Backoff`）、`internal/webhook.ValidateURL` 的私网判断思路、`store.Transition` 乐观锁 + 同事务事件、`Store.Complete` 同事务释放名额、`auth` JWT/TokenVersion、`handler/errorx` 统一错误雏形、`useLogStream/useSSEStream` 前端复用、`scripts/architecture` 门禁脚本、OpenAPI 一致性测试——**整改应复用并强化这些现有组件**，不引入新的配置框架/消息中间件/依赖注入框架。
- 旧 `BUG_REPORT.md` 的修复方向与当前问题可对接（见第 7 节），但旧记录行号/实现已过时，以本轮审计为准。

---

## 三、制定整改优先级

严格按用户给出的六层优先级安排：

| 优先级 | 目标 | 对应阶段 | 说明 |
|---|---|---|---|
| **第一：保证项目能够正常运行** | 干净构建、镜像、CI 发布、默认 Compose/Helm 可启动且不会一上线就误完成真实任务 | **S0** | 先修 P0-01/P0-02/P0-03/P1-11；这是其它一切验证的入口 |
| **第二：修复核心功能缺陷和数据安全问题** | 先堵可直接利用的安全漏洞，再修核心状态机/数据一致与可靠性 | **S1、S2、S4、S5、S6、S7、S8、S9、S10** | 其中 S3 是约束 3 的前置测试安全网（非新功能）；安全止血 S1/S2 先于核心接口改造；身份/归属在提交/调度/导出之前；异步与多副本在状态机之后 |
| **第三：修复跨模块接口及数据一致性问题** | 统一请求解析/错误/鉴权细节，修血缘事务，消除调用不一致 | **S11** | 依赖 S4/S5/S6/S7 的稳定身份与资源接口；先契约统一再拆架构 |
| **第四：明确模块职责，降低关键路径耦合** | Store 领域接口拆分、消除跨层依赖/类型断言/循环依赖 | **S12** | 必须有 S3 测试网与 S4-S11 稳定接口才做；**不是第一阶段** |
| **第五：清理重复代码和历史兼容逻辑** | 功能收口（Webhook/EventBus/gRPC/Clusters/Queues/Sensors/找回密码）、配置/文档/仓库清理、重复代码清理 | **S13、S14**（P3-03 重复代码随 S12 的 DTO 边界统一一并清理） | 需用户确认去留；不随意删旧功能；先冻结新增 |
| **第六：改善代码可读性和性能** | 前端巨型组件拆分、chunk/请求健壮性/可访问性/E2E/Lighthouse 门禁、小边界体验 | **S15**（局部性能如 P2-03 配额扫描已在 S6 随正确性修复） | 最后做；不因为前端代码乱就先重构 |

**为什么不按“哪个模块很乱就先重构”排序：**
- `IdeView.vue`（1904 行）、`gateway.go`（1401 行）、`Store`（158 方法）确实很乱，但它们是**可维护性/耦合问题**（P2），当前系统首先要能运行、不能泄密、不能卡死；且在这些核心接口/数据契约未稳定前做架构大改会反复返工。
- P2-10（测试/CI）虽然不是业务缺陷，但它是约束 3 的硬前提，所以放在 S3（在 S0/S1/S2 后、所有核心接口改造前），而不是最后和文档清理一起做。
- `gRPC/proto`、`Clusters`、`Queues`、`Sensors`、`Webhook/EventBus` 等不先补全：它们当前不影响主链路，且补全成本/收益不明，先冻结防止继续产生债务，S13 由产品决策去留。

---

## 四、整改计划（阶段划分）

> 通用执行约束（适用于全部阶段）：
> 1. 每阶段独立分支、一个/多个可审查小 PR，禁止混入无关改动；本阶段（本次任务）不实施任何阶段，仅输出本计划。
> 2. 每个阶段必须“测试先于或伴随代码”，核心接口（Store、任务状态、队列、认证上下文）修改前必须有 S3 测试安全网覆盖并在 PR 中新增回归测试。
> 3. 不删除旧功能：需隐藏/废弃/替换的能力必须先经用户确认并提供弃用过渡（路由/字段保留或明确下线），不直接删除。
> 4. 迁移 SQL 仅做向后兼容的增量变更，必须提供回滚/兼容读取方案；涉及数据回填前先备份。
> 5. 使用现有技术栈与已有工具（make/scripts/Vitest/K8s/Postgres/Redis），不引入消息中间件/微服务框架/重型依赖，除非用户另行批准。
> 6. 每阶段结束由 `make` 现有命令 + 新增测试/CI 门禁验收；验收不通过不得进入下一阶段（除非明确记录风险并获用户同意）。

### S0：恢复可构建、可部署、可启动基线

- **阶段目标**：干净检出能够构建前后端；CI 能产出可用镜像并按正确目标部署；默认 Compose/Helm（配好密钥后）可以通过 `config.Load` 并启动；默认 Helm 不再启用 `scheduler.simulate` 误完成真实任务。
- **要解决的问题编号**：P0-01、P0-02、P0-03、P1-11。（随动最小默认安全项：清除阻断启动/默认弱口令与 README 启动必需环境变量；不关闭 P2-11/P2-05，完整处置见 S13（P2-05）/S14（P2-11）。）
- **涉及模块**：构建与 CI（Makefile/CI/Docker）、Compose、Helm、配置加载、`web/embed.go` 的使用方式（不删除嵌入机制）、README 启动说明。
- **涉及文件**：
  - `Makefile`、`.github/workflows/ci.yml`、`.github/workflows/release.yml`（如适用）、`deployments/Dockerfile`、`deployments/Dockerfile.runtime`、`.dockerignore`、`deployments/docker-compose.yml`、`deployments/docker-compose.prod.yml`
  - `helm/values.yaml`、`helm/templates/configmap.yaml`、`helm/templates/server-deployment.yaml`、`helm/templates/secret.yaml`（以及与用户选定的唯一 Chart 相关文件）
  - `configs/config.yml`、`internal/config/config.go`、`internal/config/config_test.go`、`internal/bootstrap/bootstrap.go`（仅移除不可达分支/日志一致）、`README.md`（启动环境变量/路径修正）
- **预计修改范围**：小-中（约 10-15 个工程/部署文件 + 1 个配置测试文件；不改业务 handler/logic/store 逻辑）。内容包括：前端构建前置/共享 artifact、Docker 多阶段与 Go 版本对齐、CI 部署参数化（主机 `<dev-host>`/secrets/known_hosts/健康检查）、Helm/Compose 注入 `AUTH_SECRET`/`GATEWAY_API_KEYS`/渲染 `extraEnv`、`simulate` 默认 false 与 K8s 互斥校验、最小默认配置清理、部署模板 CI 校验步骤。
- **前置条件**：
  - 用户确认部署目标主机（新主机 `<dev-host>`）、SSH 用户/端口/密钥、生产 Compose/Helm 路径与健康检查地址；
  - 用户确认保留的唯一 Helm Chart（本阶段先修选定 Chart；另一套在 S14 处置）；
  - CI 具备 Docker/Node/Go 环境或可添加 setup 步骤；不触碰旧主机 `<prod-host>`。
- **可能影响**：CI 时长/构建上下文变化；镜像构建方式变化（不再依赖本地 `bin/server`）；部署不再接受默认弱配置；Helm 默认关闭模拟模式（演示需显式开启）；无业务 API 行为变化。
- **回归测试要求**：
  - 现有后端 `go test ./...`、`go vet ./...`、前端 `vue-tsc -b --force`、`vitest run`、`vite build`；
  - 新增/接入 CI：干净 clone 构建步骤、两种 Dockerfile 构建、`docker compose config`、`helm template` + 用 `config.Load` 校验渲染配置、断言默认 `simulate=false`、CI deploy 参数化检查；
  - 启动冒烟（如环境可用）：`server -migrate` 与 server 启动、`/healthz`、`/web/` 可达。
- **验收标准**：
  - 干净 clone 下 `npm ci && npm run build && go build ./cmd/server`、`docker build -f deployments/Dockerfile .`、`docker build -f deployments/Dockerfile.runtime .` 全部成功；
  - CI `backend-lint`、`backend-test`、`frontend-lint`、`docker-build` 全绿；deploy 脚本不再含硬编码旧主机/私钥/`StrictHostKeyChecking=no`，且通过参数化变量指向新主机；
  - Compose/Helm 渲染配置通过 `config.Load` 并在提供密钥后成功启动；默认 Helm `simulate=false`，K8s 模式与 simulate 同时启用会被拒绝/启动失败并有测试；
  - P0-01/P0-02/P0-03/P1-11 回归用例/验证记录归档。
- **回滚方式**：各改动独立 PR 可 `git revert`；镜像发布使用不可变 tag，可回退到上一可用镜像/Helm revision；由于现状默认部署本身不可用，回滚只作为应急恢复旧镜像不重新暴露漏洞；密钥/主机参数放环境/secrets，回滚不需改代码。迁移无数据库结构变更。

### S1：权重/导出路径沙箱止血（P0-04）

- **阶段目标**：彻底关闭认证用户通过模型版本/实验数据/导出接口读取任意本地文件的能力；保留合法权重归档、外部 URI 引用与导出功能（行为不变的前提是不越界）。
- **要解决的问题编号**：P0-04。
- **涉及模块**：logic 的模型版本/实验数据/导出与路径辅助、config、既有测试/文档。
- **涉及文件**：
  - `internal/config/config.go`、`configs/config.yml`（权重根目录/允许根配置说明；环境变量）
  - `internal/logic/experiment_helpers.go`、`internal/logic/modelversionlogic.go`、`internal/logic/experimentdatalogic.go`、`internal/logic/exportlogic.go`
  - 同包新增小型路径校验辅助（如 `internal/logic/weight_path.go`，不引入新框架）
  - 测试：`internal/logic/experiment_flow_test.go`、新增 `weight_path_test.go`、导出相关测试（如现有测试不足则补 `exportlogic_test.go`）
- **预计修改范围**：中（约 6-8 个文件 + 测试）。在 `archiveModelWeight`、`ExperimentData` 创建校验、导出复制权重前统一调用路径沙箱：解析真实路径、限定在配置的允许根目录内、拒绝 `file://`/绝对路径/`..`/符号链接逃逸/目录/特殊文件/超限/非白名单扩展名；外部 URI 仍只记录不读取；导出元数据对不可读/越界路径标记排除原因，不复制内容。
- **前置条件**：S0 的 CI/构建可用；明确允许的权重根目录配置（默认归档目录 + 可配置 `WEIGHT_ROOT`/env，兼容测试临时目录的方案）；确认“已有的合法本地路径”如何纳入允许根（通过配置根而不是放宽校验）；完成 S0 测试基线。
- **可能影响**：任何向模型版本/实验数据传入允许根之外本地路径的调用将失败（这是确认的安全修复）；已落库的越界路径在导出时从“复制文件”变为“标记 missing/拒绝”，不会泄漏文件；合法根内文件流程/外部 URI 引用保持不变；API 错误信息更明确。
- **回归测试要求**：
  - 现有 `internal/logic/...`（含 `experiment_flow_test.go`）全部通过；
  - 新增安全用例：绝对路径 `/etc/passwd`、`file:///etc/passwd`、`../../`、符号链接指向根外、目录、不存在文件、超大/非法后缀、根目录内合法文件、外部 `s3://`/`http(s)://` 引用；
  - 导出 zip 检查不包含根外文件；`go test -race ./internal/logic/...`；代码静态检索 `os.Open/os.Stat/io.Copy` 在 logic 中路径读取点全部经过新校验。
- **验收标准**：非法路径全部不可读、不进入归档/导出；合法根内路径归档、SHA/大小计算、导出/下载、外部 URI 元数据引用正常；原 API 结构与业务行为除越界拒绝外无变化；测试与安全用例归档；P0-04 关闭。
- **回滚方式**：改动为独立 PR 可 `git revert`；若上线后出现误拦合法文件，优先通过增加/修正允许根配置解决，不回退到任意路径读取；紧急情况下临时禁用导出/版本创建入口（返回 503）止血，不经 `git revert` 重新暴露漏洞；无破坏性数据迁移。

### S2：推理服务外部端点安全与输入一致性（P1-10、P2-07）

- **阶段目标**：关闭 `backend=external` 外部推理端点的 SSRF；统一推理服务 Submit/Update/Scale 的校验规则，修复模型名变化时缓存失效不一致。
- **要解决的问题编号**：P1-10、P2-07。
- **涉及模块**：logic/inferencelogic、k8s/inference_controller（外部探测）、gateway（路由缓存失效）、handler/inference、config（allowlist/外联策略）、测试。
- **涉及文件**：
  - `internal/logic/inferencelogic.go`、`internal/k8s/inference_controller.go`、`internal/gateway/gateway.go`（缓存失效/转发入口）、`internal/config/config.go`
  - `internal/handler/inferencehandler.go`（如仅权限/校验需要）
  - 测试：`internal/logic/inferencelogic_test.go`（新增/扩展）、`internal/k8s/inference_controller_test.go`、`internal/gateway/gateway_test.go`
- **预计修改范围**：中（约 6-8 个文件 + 测试）。统一 `validateInferenceSpec` 供 Submit/Update/Scale 使用（副本上限、NodePort 范围、ServiceType、external endpoint 必填等）；external 后端按决策限制为管理员可配或配置 allowlist；统一安全 HTTP Transport/Dialer：仅 http(s)、拒绝回环/私网/链路本地/未指定/多播/云元数据地址、DNS 解析绑定到拨号 IP、禁重定向（复用现有 `webhook.ValidateURL` 思路，不引入新库）；模型名变更同时失效旧/新模型缓存；敏感字段/错误不泄漏。
- **前置条件**：S0 完成；用户/产品决策：external 后端是“仅 admin 可创建/修改”还是“管理员维护的域名/IP allowlist”（影响合法本地 vLLM 场景）；明确允许的测试外部端点；确认不改动现有 public k8s 后端行为。
- **可能影响**：普通 submit 用户不能再随意创建 external 服务；指向内网/本地的既有 external 服务会变为不可用/报错（需迁移到 allowlist）；Update 非法参数将返回校验错误而非落库后异步失败；网关/控制器健康探测使用安全 Transport；合法公网/已 allowlist 端点行为保持。
- **回归测试要求**：
  - 现有 `internal/logic`、`internal/k8s`、`internal/gateway` 测试全部通过；
  - 新增 SSRF 矩阵：`127.0.0.1`、`localhost`、`::1`、`10/172/192.168` 私网、`169.254.169.254`、IPv6 本地、重定向 302 到内网、DNS 解析到内网/模拟 rebinding，全部拒绝；公网/allowlist 正常；
  - Update/Scale 校验表驱动用例与 Submit 等价；模型名变更路由缓存用例；`go test -race` 相关包。
- **验收标准**：SSRF 用例全部拦截，合法端点/管理员 allowlist 行为符合决策；Submit/Update/Scale 校验一致且错误清晰；改名后旧/新模型路由正确；P1-10、P2-07 关闭；测试归档。
- **回滚方式**：独立 PR `git revert`；如新校验误拦合法业务端点，通过配置 allowlist/管理员权限放行而非关闭私网拦截；紧急情况下可将 external 后端入口临时关闭（submit/update external 返回 403/503）保证安全；无破坏性数据迁移。

### S3：核心链路测试安全网与 CI 门禁（后端）

- **阶段目标**：在改动任何核心接口之前，为调度器、worker、队列、事件、Webhook、Cron、Store/任务逻辑建立可重复、可注入故障的回归测试网；CI 运行全部已存在测试包并接入架构/契约检查。
- **要解决的问题编号**：P2-10（后端测试与 CI 门禁子项；前端 E2E/Lighthouse 子项在 S15 关闭）。
- **涉及模块**：仅测试与 CI/Makefile（必要时做不改变行为的极小可测试性提取，需单独审查）。
- **涉及文件**：
  - `.github/workflows/ci.yml`、`Makefile`
  - 新增/扩展测试：`internal/scheduler/*_test.go`、`internal/worker/*_test.go`、`internal/queue/*_test.go`、`internal/eventbus/*_test.go`、`internal/webhook/*_test.go`、`internal/cron/*_test.go`、`internal/errcode/*_test.go`、`internal/mlflow/*_test.go`（最小可用测试）
  - `internal/logic/tasklogic_test.go`、`internal/store/*_test.go` 扩展、`internal/k8s/*_test.go` 扩展
  - 测试辅助（fake store/queue/K8s/clock，放在 `_test.go` 或 `internal/testutil` 仅测试目录）
- **预计修改范围**：中（新增测试代码为主，不改变生产行为；约 8-15 个测试文件 + CI/Makefile）。CI 改为接近 `go test -race ./...` 全量覆盖（确认 store testcontainers 运行条件/显式 Docker 检查），加入 `go vet ./...`、`arch-check`、`proto-check`（安装 protoc）、OpenAPI `-check`、duplicate_scan 基线；修复 Makefile test-unit 漏包/含无测试包的问题。
- **前置条件**：S0 构建/CI 可运行；Docker 可用于 store 集成测试（或明确 skip 条件不得掩盖失败）；不改变业务代码；如测试发现现有逻辑问题，只登记到对应后续阶段，不在本阶段顺手修复（避免范围膨胀），除非它是测试无法建立的自测缺陷且经确认。
- **可能影响**：CI 时长增加、需要 Docker/protoc 环境；不改变生产运行行为；测试可能暴露既有缺陷（预期，转后续阶段处理）。
- **回归测试要求**：本地与 CI 全量 `go test -race ./...` 通过；所有新增测试确定性（无固定 sleep 依赖/使用 fake clock）、可并行；CI 对失败不静默 skip（除明确环境限制且必须报错/标记）；`git diff` 确认生产代码无业务行为变化（如有极小提取需单独 commit + 完整测试）。
- **验收标准**：CI 覆盖全部 Go 包（不再漏 `cache/gateway/limiter/provider/ratelimit`）；scheduler/worker/queue/eventbus/webhook/cron 至少具备核心路径与失败路径测试（零测试包数量显著下降，覆盖关键 6 包）；测试通过 `-race`；CI 中 protoc/架构/OpenAPI 门禁实际执行；S3 验收报告归档。
- **回滚方式**：测试/CI 改动无生产影响，可直接 revert 对应 PR；若新测试暴露既有 Bug，保留失败用例并标注关联问题编号待后续修复，不通过删除测试绕过。

### S4：认证身份强制注入（P1-02）

- **阶段目标**：所有业务身份字段（submitter/creator/operator等）只信任 JWT 认证主体，客户端提交的归属字段被服务端覆盖/忽略；审计、配额、后续资源归属都基于真实 actor。
- **要解决的问题编号**：P1-02。
- **涉及模块**：auth 中间件/context、handler 入口、logic 任务/训练/流水线/推理、types 字段说明。
- **涉及文件**：
  - `internal/auth/auth.go`、`internal/handler/routes.go`（或中间件文件）、`internal/logic/authz.go`（新增取 actor 辅助或复用 claims）
  - `internal/logic/{tasklogic,traininglogic,pipelinelogic,inferencelogic}.go`
  - `internal/types/types.go`（submitter/creator 字段标注废弃/兼容注释）
  - 测试：auth/middleware、对应 handler/logic 测试（`tasklogic_test.go`、`training_defaults_test.go` 或新增 handler 测试、inference/pipeline 测试）
- **预计修改范围**：中（约 8-10 个文件 + 测试；无数据库结构变更）。中间件把 claims 写入 request context；logic 统一使用 ctx 中的 actor；保留原请求字段兼容（不因旧客户端传值报错，但服务端强制使用 JWT 身份并在响应显示真实值）；配额/审计键切换为 actor；明确 dev 模式（若允许关闭鉴权）行为边界。
- **前置条件**：S3 测试安全网完成（涉及 task/training/inference/pipeline 接口）；S0 配置确保生产必须配置 auth secret；确认 dev/无鉴权模式的允许范围（不得在生产匿名提交）；确认前端/调用方是否仍发送 submitter（兼容忽略）。
- **可能影响**：客户端传入的 submitter/creator 不再生效（修复安全缺陷）；配额归属变成真实账号；审计日志/任务响应显示真实提交人；旧客户端不会报错（若选择忽略而非拒绝）但若有依赖伪造字段的脚本需调整；不需要 DB 迁移，历史记录保持不变。
- **回归测试要求**：
  - 新增：登录用户 A 提交 body 指定 B/空值，落库/响应/配额/审计均为 A；无 token 提交仍 401；dev 模式按约定工作；
  - 任务/训练/流水线/推理提交与配额相关测试全部通过；`go test -race` 相关包；契约测试/前端构建无回归；接口文档更新。
- **验收标准**：所有资源创建入口的身份字段来自 JWT 且不可伪造；配额计数按真实 actor 生效；审计 actor 一致；旧兼容行为/400/401 规则测试覆盖；P1-02 关闭。
- **回滚方式**：无 schema 变更，单独 PR `git revert` 即可；历史记录不受回滚影响；若旧客户端兼容问题，优先服务端兼容忽略策略而非回滚整个阶段。

### S5：资源归属与项目隔离（P1-01）

- **阶段目标**：让核心业务资源的读/写/删除/日志/导出按项目/owner 隔离，消除跨用户 IDOR；保留管理员全局视角与现有默认项目的平滑迁移。
- **要解决的问题编号**：P1-01。
- **涉及模块**：migrations、store（核心资源表与查询）、logic 全部资源域、handler 路由/参数、authz、types；前端最小适配（项目选择/默认项目，不在此阶段做 UI 重构）。
- **涉及文件**：
  - 新增迁移 `migrations/041_*`（按实际最新编号顺延）：为核心资源表增加 `project_id`（及必要 owner/created_by）字段/索引、默认项目回填；**仅增量、可重复执行**；
  - `internal/store/interfaces.go` 及各资源 store：`task.go, training.go, inference.go, experiment.go, governance.go, project.go, pipeline.go, ide.go` 等新增 project 过滤/归属字段读写；
  - `internal/logic/authz.go`、`tasklogic.go, traininglogic.go, inferencelogic.go, modelversionlogic.go, experimentdatalogic.go, exportlogic.go, pipelinelogic.go, dashboardlogic.go, 相关 admin/audit/favorite 等`；
  - `internal/handler/{routes.go, business_routes.go, ...}`、`internal/types/types.go`、前端 `web/src/shared/api/*`（按需带上 project 上下文；默认项目兼容）
  - 测试：新增跨项目/跨用户授权矩阵、迁移回滚/重复执行测试、store 查询过滤测试、logic/handler 测试
- **预计修改范围**：**大**（约 20-30 个文件 + migration + 测试），但主题单一：全资源域统一的 project/owner 隔离。必须分小 PR 按资源族推进（先任务/训练/推理，再模型/实验/导出，再其他），每一步保持可运行；引入临时开关（如 `AUTHZ_PROJECT_ENFORCE`，默认先观测/只记录不拒绝→灰度启用）以便回滚。
- **前置条件**：
  - S4 身份强制注入已完成，actor 可信；
  - 用户/产品决策租户模型：项目级隔离 vs 单团队共享（若选单团队共享，需明确“viewer 可读全部、submit 仅可管理自己/项目资源”的边界；仍保留 owner 记录与变更保护；若选项目隔离，需确认默认项目/成员回填策略）；
  - S3 测试网与 S0 构建完成；迁移在测试库演练；确认现有 200 条未提交变更不会冲突（先与用户协调基线）；
  - 明确前端/API 如何传 project_id（默认项目时无需改动旧客户端即可保持兼容）。
- **可能影响**：数据库新增字段/索引与回填；越权访问被拒绝（预期）；列表/导出/日志/统计可见范围变化；管理员/默认项目兼容；性能需验证新索引；导出/模型版本跨项目引用规则需明确（同项目内/管理员例外）；API 错误码（403/404）语义变化需前端/文档配合。
- **回归测试要求**：
  - 跨账号/跨项目权限矩阵：viewer/submit/admin × 任务、训练、流水线、推理、模型版本、实验数据、导出、日志/SSE、统计、审计（至少覆盖关键 8 类）；
  - 旧单团队/默认项目流程回归（原有用户仍能访问历史数据）；迁移幂等/回滚测试；
  - 列表 SQL 过滤、分页/计数正确；性能基准（列表/提交/导出）无明显退化；`go test -race ./...` + 前端构建/关键 E2E 冒烟。
- **验收标准**：权限矩阵全部符合约定；任何跨项目/非 owner 的访问/修改/下载/日志读取被拒绝（返回不泄漏存在性的错误）；管理员与默认项目用户历史数据可访问；迁移可回滚/可重复执行；开关关闭时仅记录不影响旧行为，启用后安全生效；P1-01 关闭。
- **回滚方式**：增量字段/迁移保留（不回滚 DDL，避免数据丢失）；将 `AUTHZ_PROJECT_ENFORCE` 切回 shadow/关闭状态可立即恢复旧访问行为（需审批，仅作应急）；代码 PR 可 revert 到旧查询但保留新增可空字段；回填前数据库备份，迁移脚本提供只读验证与回退说明。

### S6：任务提交契约一致性（P1-06、P2-02、P2-03）

- **阶段目标**：提交/数组幂等、字段（含 `Resources`）完整、依赖缺失处理明确、配额原子且可扩展；在不动调度器主体的前提下先让“写入侧”契约可靠。
- **要解决的问题编号**：P1-06、P2-02、P2-03。
- **涉及模块**：logic/tasklogic、store/task 与接口、model/task、types、migrations 索引、queue 接口调用（仅入队时机契约）、handler 提交。
- **涉及文件**：
  - `internal/logic/tasklogic.go`、`internal/store/task.go`、`internal/store/interfaces.go`、`internal/model/task.go`、`internal/types/types.go`
  - `migrations/042_*`（调度/配额索引：`task(submitter, phase)`、`task(phase, priority, created_at)` 等）
  - 测试：`internal/logic/tasklogic_test.go`、`internal/store/task_test.go`、`internal/store/task_submit_phase_test.go` 扩展，handler 提交契约测试
- **预计修改范围**：中（约 7-9 个文件 + 迁移 + 测试）。`Submit` 返回是否首次插入（或等价结果）；数组分支单事务批量插入、全量幂等补建缺失索引、继承单任务构造补齐 `Resources`；缺失依赖按决策在提交时校验拒绝/或可配置超时失败；配额改 SQL 计数 + 事务/锁内原子校验（保留明确口径），提交与入队仅首次成功执行；保持单任务正常响应与既有 phase 规则不变。
- **前置条件**：S3 测试网；S4 actor 已完成（配额键）；用户决策：缺失依赖策略（建议提交时拒绝不存在的依赖 ID，并明确未来依赖不允许）、配额口径（先保持只统计 Running 还是计入 Queued/Pending，默认保持 Running 但需确认）；Store 提交接口变更需有回归测试保障。
- **可能影响**：Store 核心接口签名变化（所有调用方更新）；数组重复提交返回行为更一致（幂等）；数组任务开始保留资源字段（CRD/调度资源限额生效）；提交依赖不存在会立即报错而非永久 Blocked；配额从扫描改为 SQL/事务，性能提升，极少数并发提交时可能更严格；DB 索引新增。
- **回归测试要求**：
  - 数组：模拟第 N 条写入失败事务回滚/重试后全部补齐；同 ID 并发提交只插入一次、只入队一次、均返回一致结果；`Resources` 在 DB 与 `mapping` 到 CRD 均保留；
  - 依赖：缺失 ID 按决策返回明确错误或超时状态，不再永久 Blocked；正常依赖/DAG 流程回归；
  - 配额：10k Running 计数性能基准、并发提交不超额、伪造/空 submitter 已由 S4 覆盖；
  - 现有 tasklogic/store/handler 测试 + `-race`；前端提交冒烟。
- **验收标准**：数组无部分失败/丢字段/幂等竞态；提交幂等且入队次数正确；缺失依赖处理符合约定；配额无 O(N) 扫描且并发不超额；P1-06/P2-02/P2-03 关闭；相关测试归档。
- **回滚方式**：索引为增量迁移（保留）；代码 PR 可 revert；若 Store 接口变动需同步 revert 调用方（同一 PR 发布）；新行为有回归测试，回滚前先停止新提交或容忍旧行为；不引入破坏性 schema 迁移。

### S7：调度、派发与并发名额一致性（P1-03、P1-04、P1-12、P2-04）

- **阶段目标**：统一任务状态迁移、队列信号、并发名额与派发认领；消除依赖/Blocked 卡 Running、CRD 失败漏名额、重复派发与调度饥饿。
- **要解决的问题编号**：P1-03、P1-04、P1-12、P2-04。
- **涉及模块**：store/task、scheduler、worker（任务派发/对账/取消部分）、queue、limiter、k8s client、model、migrations 索引；测试。
- **涉及文件**：
  - `internal/store/task.go`（状态迁移/名额/原子认领/依赖）、`internal/scheduler/scheduler.go`、`internal/worker/worker.go`（dispatch/reconcile/requeue/cancel 消费）、`internal/queue/queue.go`、`internal/limiter/limiter.go`、`internal/k8s/client.go`（SubmitCRD 幂等 AlreadyExists 处理）、`internal/mapping/task.go`（如资源字段已由 S6 保留）
  - `migrations/043_*`（dispatch lease/claim 字段或索引，按需）
  - 测试：scheduler/worker/queue/store 测试（S3 基础上扩展故障注入）
- **预计修改范围**：**大**（约 8-12 个核心文件 + 迁移 + 大量测试）。核心动作：所有 Blocked/Queued→Running 统一经 store 状态方法完成并同时产生队列信号/名额占用（或 outbox），删除 `WakeDependents`/`wakeBlocked` 的静默直改；移除 `requeueLater(500ms)` 忙轮询；`dispatchOne` 以 DB CAS/租约原子认领，CRD 失败按任务状态释放 PG 名额并重新入队/回退 Queued；统一 PG 并发计数为名额真相源（Redis limiter 用于限速则同步释放或从任务并发移除）；调度查询按 `priority DESC, created_at ASC` 分页/公平遍历并加索引，不再 LIMIT 100 截断；扩展 stalled 扫描覆盖 Running/Blocked 空 job；队列消息幂等/ack 或依赖 DB 认领防重。
- **前置条件**：S3 测试网 + S6 提交契约完成；Redis/PG/K8s 测试环境或 fake 可注入；用户确认迁移期间允许的停机/队列排空窗口（建议低峰/暂停提交）；明确 PG 作为并发名额真相源是否接受（不接受则设计双轨严格账本但风险更高）；保留现有队列 Redis List 技术选型（不引入新消息中间件）。
- **可能影响**：任务状态迁移时序变化（任务可能更早可见/不再有 500ms 轮询）；K8s 下发失败会显式补偿，可能看到 Queued/Pending 状态重试而非永久 Running；并发名额更准确（可能暂时降低并发直到账本一致）；调度公平性改变（旧任务优先于新任务）；队列消息格式/重投递；goroutine/定时器行为变化；需重点回归 K8s 与无 K8s（若保留）路径。
- **回归测试要求**：
  - 故障注入：SubmitCRD 失败（fake K8s 返回错/AlreadyExists/SetJobName 失败）后任务状态与 PG 名额/Redis 计数一致；Redis 消息丢失或重复消费无卡死/只派发一次；worker 重启后 Running/Blocked 空 job 任务被兜底；依赖任务链 Wake 后必入队并被下发；
  - 并发测试：同任务多消息并发、多 worker（多副本）同时消费只创建一个 Job；1000 任务跨多并发组（含 101+）公平调度无饥饿；
  - 现有 DAG/并发组/取消/重试/整体 `go test -race ./...` + store 集成（testcontainers）+ 冒烟提交→成功/失败链路。
- **验收标准**：所有故障注入用例任务最终到达预期终态，无永久 Running/Blocked、无 PG 名额泄漏、无重复 CRD 创建；101+ 任务多组调度无饥饿；`requeueLater` 忙轮询移除；PG/Redis 计数一致；P1-03/P1-04/P1-12/P2-04 关闭；测试归档。
- **回滚方式**：增量索引/字段保留；代码按 PR 可 revert；建议以临时配置开关选择任务调度器新旧实现（`task.scheduler_mode=legacy|unified`，仅过渡一个发布周期），异常时切回旧路径并暂停新提交；队列消息保持向后兼容（新增字段可选）；回滚前确认无半完成迁移任务，必要时人工修复 Running 空 job 状态的工具脚本（先备份）。

### S8：运行模式与 Redis 降级策略（P1-05、P1-08）

- **阶段目标**：对“生产 Redis 故障/不可用”和“无 K8s 集群模式”给出明确、可执行且可验证的产品行为；消除 fail-open、虚假 direct-k8s 日志、无 K8s 模式静默卡死。
- **要解决的问题编号**：P1-05、P1-08。
- **涉及模块**：config、bootstrap、worker、scheduler、limiter、ratelimit、tasklogic（取消路径）、queue（若涉及启动条件）、Compose/README、测试。
- **涉及文件**：
  - `internal/config/config.go`、`internal/bootstrap/bootstrap.go`、`internal/worker/worker.go`、`internal/scheduler/scheduler.go`、`internal/limiter/limiter.go`、`internal/ratelimit/ratelimit.go`、`internal/logic/tasklogic.go`（无 K8s 时取消终态化）、`internal/queue/queue.go`（如需）
  - `deployments/docker-compose.yml`、`README.md`（运行模式说明）
  - 测试：limiter/ratelimit、bootstrap/config、worker/scheduler 模式开关、集成模拟 Redis 宕机
- **预计修改范围**：中（约 7-10 个文件 + 测试）。实现/决策：① 生产 Redis 故障策略：明确 fail-fast（推荐，配置校验/启动 Ping 失败拒绝启动）或真实降级（若选降级，用 PG/DB 任务表执行队列，不用新组件），修正 bootstrap 日志；② limiter/ratelimit 默认 fail-closed（或显式可配置并告警，但默认安全）；③ 无 K8s 模式：按决策补全（执行器抽象最小化，使 simulate 覆盖 Pending/Queued/Blocked/Running/取消/训练/流水线/推理 external 探测，或明确在启动/配置拒绝无 K8s 模式并同步 Compose/README）；取消请求消费移出 K8s 分支；④ simulate 与 K8s 互斥校验补齐（若 S0 只关默认值，这里加硬约束/告警）。
- **前置条件**：S0 配置/CI；S7 状态机与名额一致；用户/产品决策：无 K8s 模式是“支持开发演示”还是“只支持 K8s，管理面可无集群启动但拒绝任务执行”；Redis 故障策略选择；确认不新增消息队列/服务发现组件；S3 测试网。
- **可能影响**：生产启动在 Redis 不可用时可能直接失败（需运维接受/告警）；限流失败从放行变为拒绝，故障时用户体验变化（安全提升）；无 K8s 模式按决策可能禁用/补全演示路径；Compose/README/部署配置更新；simulate/K8s 互斥避免数据误完成。
- **回归测试要求**：
  - Redis nil/断开：limiter/ratelimit 返回拒绝而非放行（测试）；启动时 Redis 不可用按策略行为测试；Redis 恢复后派发/限流行为；
  - 无 K8s 模式（若支持）：任务提交→Pending/Queued→Running→终态、取消、训练/流水线/推理 external 生命周期测试；启动/配置拒绝模式测试；simulate 与 K8s 互斥测试；
  - 现有 K8s 模式任务/训练/推理回归；`go test -race` 相关包；CI 冒烟。
- **验收标准**：两种故障/模式行为与文档一致且可自动验证；不存在误导性 direct-k8s 日志；不会出现 fail-open 绕过限流；无 K8s 模式不再静默卡死或已明确拒绝；P1-05/P1-08 关闭。
- **回滚方式**：新行为通过配置项（`runtime.redis_required`/`execution.mode` 等）控制，可切回旧配置但不建议重新启用 fail-open（安全例外需审批）；独立 PR revert；部署配置可回退；无 schema 变更（若降级方案引入 PG 表则另做增量迁移并保留）。回滚前通知用户故障模式变化。

### S9：异步任务持久化与取消对账（P1-07、P1-09）

- **阶段目标**：训练取消、导出、批量推理从“请求内 goroutine/一次性删除”升级为可恢复、可对账、panic 隔离、超时状态可落库、产物共享存储的持久化后台任务。
- **要解决的问题编号**：P1-07、P1-09。
- **涉及模块**：traininglogic、exportlogic、batchinferencelogic、store（training/export/batch 记录）、worker（后台任务领取/恢复）、k8s（训练清理）、config、Helm/Compose 存储配置、测试。
- **涉及文件**：
  - `internal/logic/traininglogic.go`、`internal/logic/exportlogic.go`、`internal/logic/batchinferencelogic.go`
  - `internal/store/training.go`、`internal/store/experiment.go`（Export/Batch 存储实现）、`internal/store/interfaces.go` 同步定义
  - `internal/worker/worker.go`（新增/调整后台任务领取循环）、`internal/config/config.go`
  - `helm/templates/*`、`deployments/docker-compose*.yml`（共享 PVC 或对象存储环境配置，按决策）
  - 迁移 `migrations/044_*`（清理/租约/尝试次数字段，按需）；测试新增/扩展
- **预计修改范围**：中-大（约 10-14 个文件 + 迁移 + 测试/配置）。内容：训练取消引入 pending cleanup 状态/标记与独立对账循环（删除失败不置 Cancelled，重试直到资源释放；dispatch 与取消竞态检查）；导出/批量改为持久化任务 + worker 租约领取/启动恢复/重试，所有 goroutine 加 recover，状态写入使用独立短 ctx；批量推理并发池与单条超时；导出/归档路径改为共享 PVC 或对象存储（与 S2 安全路径校验兼容）；不改变正常成功路径的用户可见结果/API 字段结构（新增状态需前端兼容说明）。
- **前置条件**：S3 测试网；S7 状态机/worker 模式；S1 路径沙箱；S5 归属校验（导出权限）；用户决策：存储方案（共享 PVC vs 现有 MinIO/对象存储）、训练取消状态展示（新增 Cancelling 状态前端是否可接受）、批量推理超时/分片策略；部署环境可提供持久卷/对象存储。
- **可能影响**：训练取消在资源真正删除前状态显示为取消中/清理中（行为更准确，前端提示需配合）；导出/批量在重启后可恢复/失败重试，耗时会变；产物在多副本可下载；DB 新增字段/后台循环负载；Helm/Compose 需卷配置；API 响应字段/状态值变化需兼容。
- **回归测试要求**：
  - 训练：fake K8s Delete 失败→任务不显示 Cancelled、持续重试、最终清理成功；取消/派发并发不产生孤儿 CRD；Retry 清理失败不错置状态；
  - 导出/批量：进程重启恢复 pending/running；10min 超时后状态写为失败（独立 ctx）；panic 被 recover 且任务失败/可重试；批量大输入超时不卡死；多副本/不同 Pod 下载导出成功；
  - 现有训练/流水线/导出/批量/权限/接口测试 + `-race` + 前端相关提示冒烟。
- **验收标准**：训练取消失败不出现“终态但资源残留”；导出/批量无未捕获 panic 导致进程退出，重启/超时后状态正确，产物跨副本可读；原有成功路径结果保持一致（除新增中间状态/明确失败）；测试归档；P1-07/P1-09 关闭。
- **回滚方式**：迁移字段增量保留；新后台任务循环可通过配置开关关闭（关闭时回退旧同步/goroutine 路径仅作应急，需记录安全/数据风险）；按 PR revert；共享存储配置可回退本地目录但会降低多副本可用性；回滚不删除新增字段/历史任务记录。

### S10：后台循环多副本协调（P2-01）

- **阶段目标**：保证 server 水平扩容后，调度/Cron/Sensor/Pipeline/训练/推理等后台循环不重复触发或重复推进；单副本故障可自动接管。
- **要解决的问题编号**：P2-01。
- **涉及模块**：bootstrap、worker、scheduler、store（租约/锁）、config、Helm 副本/HPA 文档、测试。
- **涉及文件**：
  - `internal/bootstrap/bootstrap.go`、`internal/worker/worker.go`、`internal/scheduler/scheduler.go`
  - 新增最小租约辅助（沿用 store/PG advisory lock 或 PG 租约表；不引入新协调组件）及迁移（如选表）
  - `helm/values.yaml`（副本/HPA 说明）、`README.md`/运维文档
  - 测试：worker/scheduler 多实例集成测试（PG/Redis 可复用已有 testcontainers）
- **预计修改范围**：中（约 6-8 个文件 + 测试/文档）。将单实例后台循环（Cron、Sensor、Pipeline 驱动、训练/推理派发、调度器/清理等）纳入单一 leader 或 DB 租约领取（按功能可先在 S9 异步任务领取之上统一）；leader 失效租约到期自动接管；无 K8s 模式用 PG 锁/租约；明确单副本模式无需锁的配置或始终加锁；更新 Helm HPA 限制/文档。
- **前置条件**：S9 异步任务持久化与领取机制完成；S7 调度状态机稳定；S8 运行模式明确；用户决策是否启用多副本/HPA 或仅单副本；PostgreSQL 可用作协调存储；S3 测试网。
- **可能影响**：多副本下仅一个实例执行周期循环（其他待命/处理 HTTP），故障切换有短暂停顿（可配置租约 TTL）；需要 PG 连接稳定；单副本行为不变或仅有轻微锁开销；运维文档/HPA 策略更新；不改变业务 API。
- **回归测试要求**：
  - 两实例并发运行集成测试：Cron 同一触发窗口只创建一次、Sensor 只触发一次、Pipeline 只有一个推进者、Training/Inference 派发不重复、任务兜底不重复；杀掉 leader 后租约到期另一实例接管；单实例所有既有测试通过；`go test -race`。
- **验收标准**：两副本并发测试无重复创建/推进；leader 故障自动切换时间符合配置；单副本测试无回归；运维文档说明副本/HPA 前提；P2-01 关闭。
- **回滚方式**：配置开关 `worker.leader_election=false` 可退回旧多副本并行行为（同时文档强制单副本限制，仅作应急）；租约表/字段增量保留；代码 PR 可 revert；不破坏已有任务数据。

### S11：跨模块接口与数据一致性收口（P2-14、P2-06）

- **阶段目标**：统一 `/api/v1` 请求解析/错误响应/鉴权细节与死代码清理；修复实验数据与血缘关系非事务问题；确保前后端/网关接口契约一致。
- **要解决的问题编号**：P2-14、P2-06。
- **涉及模块**：handler（解析/错误/routes/各 handler）、errcode、auth、gateway（API Key/模型列表/错误）、logic+store（experiment lineage）、tasklogic（标签过滤死代码）、types、测试。
- **涉及文件**：
  - `internal/handler/jsonbody.go`、`errorx.go`、`routes.go`、`templategalleryhandler.go`、`quickstarthandler.go` 及其余存在解析/错误不一致的 handler
  - `internal/errcode/errcode.go`、`internal/auth/auth.go`、`internal/gateway/gateway.go`、`internal/gateway/security.go`
  - `internal/logic/tasklogic.go`（`parseLabelFilter`/`matchLabels`）、`internal/logic/tasklogic_test.go`
  - `internal/logic/experimentdatalogic.go`、`internal/store/experiment.go`（事务写数据+血缘）
  - 测试：handler 契约表驱动测试、gateway 测试、experiment flow 测试
- **预计修改范围**：中（约 12-18 个文件，多数小改 + 测试；无大规模接口重设计）。统一解析 helper 与严格错误码（禁止忽略解析错误、500 不回显内部错误、畸形过滤返回 422），删除 `matchLabels` 死代码并修正 label filter 行为；网关 ModelsHandler 按 Identity AllowedModels 过滤、API Key DB 错误返回 503、吊销缓存同步（现有 Redis Pub/Sub 或明确 TTL 策略）；`auth.Parse` 固定 HS256；实验数据+血缘同事务/幂等补齐。
- **前置条件**：S3 测试网；S4/S5 身份与归属完成；S2 安全工具完成；S6/S7 任务提交/状态契约稳定；用户确认错误码语义（特别是 400 vs 422、畸形过滤严格拒绝）与前端调整安排；需改 store 事务接口时有测试保护。
- **可能影响**：更严格的解析可能拒绝此前被静默接受的畸形请求/未知字段（需前端/脚本回归）；错误 HTTP 状态/结构更一致（前端错误提示调整）；500 不再暴露 SQL/内部信息；网关模型列表按 Key 过滤后可见项减少；API Key 吊销跨副本延迟改善；实验血缘重试补齐可能补写历史缺失边；认证 HS384 token 失效（若存在）。不改变正常请求成功路径结果。
- **回归测试要求**：
  - 契约测试覆盖各 handler 正常/畸形 JSON/未知字段/缺字段/非 JSON/超过大小/查询参数错误/500 不泄漏；OpenAPI/路由一致性测试；
  - 网关测试：AllowedModels 过滤、API Key DB 错误 503、禁用/过期/吊销跨缓存、JWT 仅接受 HS256；
  - 实验数据：血缘边写入失败回滚/重试幂等补齐/读反查正确；
  - 现有全部测试 + `-race`；前端 API client/关键页面冒烟（错误提示/登录/任务过滤）。
- **验收标准**：所有 `/api/v1` 入口走统一解析与错误契约且无忽略错误；500 固定文案不泄漏；死代码 `matchLabels` 清理、畸形标签过滤不再返回全量；网关 Key 过滤/503/吊销/JWT 算法要求满足；实验数据与血缘一致且可修复；P2-14/P2-06 关闭；契约测试/文档归档。
- **回滚方式**：各 handler/网关/实验可按小 PR 独立 revert；严格解析若造成旧客户端兼容问题可先按路由族灰度并保留宽松兼容开关（短期限），但 500 泄漏/越权过滤等安全修复不回滚；实验数据事务若异常可 revert 代码（已补血缘数据保留，可幂等重跑）；无破坏性迁移。

### S12：模块职责与依赖边界治理（P2-12、P3-03）

- **阶段目标**：在不改变外部业务行为的前提下，拆分 Store 领域接口、消除不合理跨层依赖与运行时类型断言、统一 DTO/映射边界、清理重复代码；把架构门禁落到 CI。
- **要解决的问题编号**：P2-12、P3-03。
- **涉及模块**：store（接口及实现）、svc、logic（依赖 gateway 的模块）、gateway、types、model、mlflow、scripts/architecture、测试。
- **涉及文件**：
  - `internal/store/interfaces.go` 及 `internal/store/*.go`（按领域拆接口，保留兼容组合接口过渡）
  - `internal/svc/servicecontext.go`
  - `internal/logic/{aiassistlogic,batchinferencelogic,playgroundlogic,...}.go`
  - `internal/gateway/gateway.go`、`internal/gateway/security.go`
  - `internal/types/types.go`（移除 mlflow 类型引用）、`internal/model/inference.go`（与 types 重复结构）
  - `internal/mlflow/*`（DTO 映射）
  - 前端 `web/src/shared/utils/json.ts`（如确认 `parseObject` 重复，做等价抽取；不在此阶段改视图结构）
  - `scripts/architecture/check_architecture.py`、`duplicate_scan.py`、CI 调用
- **预计修改范围**：**大**（可能 20-30 个文件，但均为编译期等价重构，无数据库/业务行为变化）。按小 PR 顺序：① 禁止新增违规依赖的门禁先行（白名单只减不增）；② 拆 Store 接口（Task/Training/Inference/Experiment/Export/IDE 等，ServiceContext 组合/按需传递，保留旧组合接口包装过渡）；③ 移除 store→types 与 `*types.TemplateReq` 断言，改领域输入结构；④ 给 logic 定义最小推理调用接口/调整包边界，移除 logic→gateway 具体依赖；⑤ 移除 gateway→store sentinel 耦合（中立错误/最小接口）；⑥ types 去除 mlflow 类型，映射放适配层；⑦ 清理重复结构/parseObject；收紧重复扫描阈值；每步运行完整测试。
- **前置条件**：S3 测试网完善；S4-S11 核心接口与契约已稳定；**不能与 S4-S11 并行改同一批文件**；用户确认可接受“无行为变化的大范围编译重构”投入；架构脚本可运行；不引入依赖注入框架或新分层框架。
- **可能影响**：大量编译期签名与 import 变化，运行时行为应保持完全一致；测试替身/调用方需要同步修改；可能影响 IDE 导航/包结构但外部 HTTP API、DB、配置不变；门禁变严可能阻止未来违规 import；需严格 review 避免带入行为变化。
- **回归测试要求**：
  - 每个小 PR 运行 `go test ./...`、`go test -race ./internal/...`、`go vet ./...`、OpenAPI/路由一致性测试、前端 vitest/vue-tsc/vite build；
  - 架构检查：确认无 `store→types`、`types→mlflow`、`logic→gateway` 具体依赖、`gateway→store`；`Store` 领域接口拆分后所有调用点编译通过；重复扫描无新增、已清理项通过门禁；
  - 对关键 API 做请求/响应契约快照测试（成功/错误路径）确保行为不变。
- **验收标准**：上述违规依赖全部消除；Store 接口按领域可单独使用/替身，不再有运行时 Template 类型断言；前端 `parseObject` 重复消除/保留唯一工具；架构门禁在 CI 执行且白名单缩减；重复扫描基线下降；所有测试通过、API/DB 行为无变化；P2-12/P3-03 关闭。
- **回滚方式**：按模块小 PR 独立 revert（接口移动类提交可逆）；过渡期保留旧接口包装方法，回滚单个调用方 PR 不影响其他模块；无数据/配置迁移；若某步引入回归，revert 该 PR 并保持旧包装，不回退已完成且通过测试的其他步骤。

### S13：功能收口与未接线能力处置（P2-05、P2-08、P2-09）

- **阶段目标**：对未接线/半成品功能做明确“完成或冻结/隐藏/废弃”，消除死代码与文档误导；补全密码找回安全闭环（或明确关闭）；Webhook/EventBus/Clusters/Queues/Sensors/gRPC 按产品决策处理，不随意删除旧功能。
- **要解决的问题编号**：P2-05、P2-08、P2-09。
- **涉及模块**：auth/userlogic/authratelimit、webhook、eventbus、task 终态通知、Clusters/Queues/Sensors、proto/gen/grpcx 资产、routes、docs/前端菜单/说明。
- **涉及文件**：
  - `internal/logic/userlogic.go`、`internal/handler/authhandler.go`、`internal/handler/authratelimit.go`、`internal/auth/*`（密码重置/限流）
  - `internal/webhook/webhook.go`、`internal/eventbus/eventbus.go`、`internal/logic/tasklogic.go`/`internal/worker/worker.go`/`internal/store/task.go`（若 webhook 接线）
  - Clusters/Queues/Sensors 相关 logic/store/handler/scheduler 文件；`proto/**`、`gen/**`、`internal/grpcx/**`；`handler/routes.go`、`business_routes.go`；前端相关菜单/页面/文档
- **预计修改范围**：中（按决策逐项独立 PR，不一次性大改各模块）。每个能力需先输出处置决策并记录：
  - **P2-05 密码找回**：接入现有通知渠道（若公司有）或明确冻结入口（生产返回明确 disabled/501，不返回 token）；生产启动拒绝 `devResetToken=true`；reset token 消费与改密同事务；登录/找回限流使用共享 Redis（复用 S8 限流基础设施）；若决定暂不提供邮件，则隐藏/禁用找回入口并文档说明，不保留明文 token 路径。
  - **P2-08 Webhook/EventBus**：若保留 Webhook，复用 S2 安全 Transport + 基于 `task_event`/outbox 的可靠投递（重试/超时/签名，不新建消息中间件）；若不保留，明确废弃/隐藏 `callbackUrl` 文档/UI并移除误导字段（是否删代码须用户确认）；EventBus 保留仅当有真实消费者，否则移除发布依赖或明确标为内部预留并停止扩展（不删除对外功能）。
  - **P2-09 表面能力**：Clusters/Queues/Sensors/gRPC 逐项决策“补全最小端到端 / 隐藏（UI+文档标明未启用）/ 标记实验性冻结 / 删除（仅用户确认且无引用）”；不得继续新增未接线接口；gRPC/proto/gen 若不做微服务化则冻结并停止生成扩展；隐藏必须同步前端菜单/API 文档/README。
- **前置条件**：**强前置：用户/产品对每个功能去留的明确决策**（未确认不得删/改对外入口）；S2 安全 Transport、S7/S9 状态/异步任务机制稳定（若 webhook 接线）；S11 认证契约/限流；S8 Redis 限流策略；发布/弃用过渡方案确认（不随意删旧功能）。
- **可能影响**：部分 UI/API 入口被隐藏/禁用或行为变化（按决策）；密码找回安全加固/可能暂时不可用；Webhook 如果启用会真实发起外呼（必须已通过安全校验/允许列表）；限流迁移到共享存储后多副本一致；Clusters/Queues/Sensors/gRPC 文档与实际一致；无破坏性数据删除（除用户批准的归档）。
- **回归测试要求**：
  - 密码重置：生产禁止 devResetToken、token 一次性/事务、无明文 token 返回、限流多副本共享；正常/失败/过期用例；
  - Webhook（若启用）：outbox/重试/签名/超时/SSRF 拒绝/DNS rebinding/禁用回调；未启用则回归“不发起外呼/文档一致”；
  - 功能隐藏/废弃：路由/OpenAPI/前端菜单一致性测试，旧路径弃用返回明确错误；`go test ./...`、前端构建/单测、proto/gen 若保留可编译；无死引用。
- **验收标准**：清单每一项有明确决策与落地结果（可用且测试覆盖，或已隐藏/禁用/标记废弃并在文档说明）；不存在“文档/UI 宣称可用但无实现/无调用”的能力；没有明文 reset token/未授权外呼风险；P2-05/P2-08/P2-09 关闭或经用户签字确认转入延期清单（带负责人/日期）。
- **回滚方式**：每个能力独立 PR / 功能开关（如配置启用/隐藏入口），可单独回退；弃用/隐藏保留旧代码/路由一个过渡周期（用户确认后再清）；不删除数据；Webhook 接线可配置关闭外部投递；限流共享可临时回退配置但需保留防绕过告警。

### S14：配置、文档与仓库清理（P2-11、P3-01）

- **阶段目标**：统一配置/部署/文档事实源，清理双 Helm Chart、旧文档/遗留前端/临时文件与 200 条未提交变更，建立干净可复现的仓库基线。
- **要解决的问题编号**：P2-11、P3-01。
- **涉及模块**：configs、helm/deployments、README/docs、web/legacy、根目录旧二进制/临时文件、git 工作区、ITERATION_LOG。
- **涉及文件**：
  - `configs/config.yml`（移除默认开发密钥/弱口令，改占位+环境变量说明）、`helm/values.yaml`、`helm/templates/*`（探针 `/healthz`、Chart version/AppVersion 与镜像 tag 对齐）、`deployments/helm/mini-ml-platform/`（确认后归档/移除旧 Chart）
  - `README.md`、`CHANGELOG.md`、`ITERATION_LOG.md`、`docs/**`（建立索引/标记历史文档；`docs/project-audit` 保留本轮 7 份为当前基线，旧 BUG/REGRESSION 标明历史）
  - `web/legacy/`（确认无引用后归档/移除）、`.gitignore`、根目录 `server` 二进制/临时文件（确认非跟踪后处理）
  - 前端/文档相应入口、Makefile/部署说明
- **预计修改范围**：中（约 10-20 个文档/配置/删除/归档文件 + git 分批提交；不改运行业务代码，除非部署探针/配置默认值属运维修正）。清除默认弱口令（Postgres/minio/已知网关 Key），Helm 用 required/环境 secret；统一单 Chart、探针、版本/tag；README 快速开始按实际命令与环境变量验证；清理 `web/legacy` 与旧二进制前 grep 构建/路由/导入引用并留档；将 200 条工作区变更逐项与用户确认，按功能分批提交/归档，避免误删用户正在做的改动。
- **前置条件**：S0-S13 完成（配置/API/文档已收敛）；**用户确认**删除/归档旧 Chart、`web/legacy`、临时二进制及处理 200 条未提交变更的归属；旧功能弃用过渡结束；生产发布已使用选定 Chart；维护好历史备份（git 分支/归档目录）。
- **可能影响**：仅运维/文档/仓库结构（除配置默认密钥与探针之外无运行时行为）；旧 Chart/legacy 链接/脚本若仍被外部使用会失效（需确认）；Git 历史/工作区变更整理风险需用户协同；README 步骤更新可能让旧脚本不再匹配。
- **回归测试要求**：`helm template`/lint + config 校验通过；构建/部署冒烟；`go test ./...` + 前端 vitest/vue-tsc/vite build；架构/重复扫描/OpenAPI 检查；grep 确认无旧路径/旧主机/默认密钥残留（除历史文档）；文档链接/命令实测；分阶段提交后 git status 可控。
- **验收标准**：单 Chart、版本/镜像 tag/探针一致，默认配置无弱口令、通过 `config.Load`；README 快速开始可按步骤启动；`web/legacy`/旧二进制/旧 Chart 已归档或删除且无引用；200 条变更已分批审查提交，工作区干净可复现；文档索引清晰、旧审计标注历史；P2-11/P3-01 关闭。
- **回滚方式**：文档/配置/Chart 变更可 revert；删除/归档文件可从 Git 历史或专门归档目录恢复；Git 拆分提交前创建备份分支/tag；生产 Helm 使用 release revision 回滚；配置密钥变更同步 secret 管理，回滚需同步恢复 secret（避免启动失败）。

### S15：前端组件化、体验与低风险修复（P2-13、P3-02、P2-10 前端子项）

- **阶段目标**：降低前端巨型组件复杂度、优化构建体积与请求健壮性、补齐前端 E2E/Lighthouse/可访问性门禁，修复低风险边界问题；不改变后端业务接口。
- **要解决的问题编号**：P2-13、P3-02、P2-10（前端 E2E/Lighthouse 子项；密码重置顺序小项随 S13 P2-05 处理）。
- **涉及模块**：web views/components/shared/api/stores/vite config、web/e2e-ui、CI 前端门禁；后端 `taskhandler.go`（SSE 行缓冲小修）。
- **涉及文件**：
  - `web/src/views/IdeView.vue`、`ReposView.vue`、其他相关视图；拆出的子组件/composable（`web/src/shared/components/ide/*`、`web/src/shared/composables/*`）
  - `web/src/shared/components/ide/CodeEditor.vue`、`web/vite.config.ts`（CodeMirror 动态导入/分 chunk）
  - `web/src/shared/api/client.ts`（超时/Abort/非 JSON 错误/下载 revoke 延迟）、`web/src/stores/auth.ts`（fetchMe 失败处理）
  - `internal/handler/taskhandler.go`（SSE 跨 chunk 行缓冲）
  - `web/e2e-ui/*`、`.github/workflows/ci.yml`（Playwright/Lighthouse/axe 或既有脚本接入）
  - 测试：新增组件/composable/API 测试、E2E 核心流程、可访问性/性能验收记录
- **预计修改范围**：中-大（前端结构改动为主，按视图/功能拆小 PR；不改后端 API）。拆分 `IdeView`（1904 行）/`ReposView`（830 行）为容器 + 文件树/编辑器/版本管理/实验运行/AI 等子组件，清理 86 处内联样式到类/设计 token；CodeMirror 语言包/功能动态加载降低 chunk；API client 增加超时/AbortController 与统一错误提示；`URL.revokeObjectURL` 延迟；路由守卫网络错误友好提示；SSE 服务端按行缓冲；现有 Playwright/Lighthouse 脚本接入 CI（阈值性能/可访问性≥90，键盘/屏幕阅读器核心路径检查）；仅在用户批准时补必要测试依赖（优先现有工具）。
- **前置条件**：S3/S11 API 契约稳定；S13/S14 功能与清理完成；前端现有 E2E/构建基线可用；用户确认 UI 重构范围与可接受的视觉/交互差异（保持功能不变）；不引入新前端框架，不新增不必要重型依赖。
- **可能影响**：前端代码结构/加载性能/错误体验提升，可能出现局部交互/样式回归；CI 时长增加；SSE 日志跨 chunk 显示更准确；API 超时/失败提示变化；后端仅 SSE 小修不影响业务 API；需要跨浏览器/E2E/人工验收。
- **回归测试要求**：
  - 现有 Vitest/vue-tsc/vite build 全部通过；新增拆分组件/API client/SSE 行缓冲单测；
  - Playwright 核心流程（登录、任务提交/列表、IDE 打开/编辑/提交、实验运行、版本/导出、AI 辅助基本路径）通过；跨浏览器（Chrome/Firefox/Safari/Edge 中可执行组合）关键路径冒烟；
  - Lighthouse（性能/可访问性≥90）与 axe/键盘操作/屏幕阅读器抽查；非 JSON 错误/超时/下载/断网 UI 用例；
  - 构建产物体积检查（取消/达标 >500kB 告警）；`go test ./...` 后端回归。
- **验收标准**：`IdeView`/`ReposView` 拆分后单文件规模和职责显著下降（建议各 ≤600 行或明确子组件边界）；内联样式清理；CodeMirror 大 chunk 警告消除或达到批准阈值；API client 超时/Abort/下载/SSE 修复测试通过；Lighthouse 性能/可访问性≥90；E2E/无障碍/跨浏览器门禁纳入 CI；P2-13/P3-02/P2-10（前端子项）关闭。
- **回滚方式**：前端按视图/功能拆小 PR，可单独 revert；由于前端嵌入 Go 二进制，生产回滚通过回退镜像/部署版本实现；SSE 服务端小修可单独 revert 不影响其它功能；不涉及数据/DB 迁移；CI 门禁可按阶段启用（先在非阻塞 warning 后转阻塞，需团队确认）。

---

## 五、整改阶段列表（汇总）

| 阶段 | 主题 | 关闭的问题编号 | 前置阶段/决策 | 独立验收关键 |
|---|---|---|---|---|
| **S0** | 恢复可构建/可部署/可启动基线 | P0-01, P0-02, P0-03, P1-11 | 用户确认目标主机/密钥/唯一 Chart | 干净构建/镜像/CI 部署通过；Compose/Helm 启动成功；默认 simulate=false |
| **S1** | 权重/导出路径沙箱止血 | P0-04 | S0；确定权重允许根目录 | 任意路径/`file://`/symlink 逃逸全部拒绝；合法归档/导出正常 |
| **S2** | 推理外部端点安全与输入一致 | P1-10, P2-07 | S0；决定 external 后端限制策略 | SSRF 矩阵全部拦截；Submit/Update/Scale 校验一致；缓存失效正确 |
| **S3** | 核心链路测试安全网与 CI（后端） | P2-10（后端/CI 子项） | S0；Docker 可用 | 全量 `go test -race ./...` 在 CI 执行；核心 6 包有失败路径测试 |
| **S4** | 认证身份强制注入 | P1-02 | S3；确认 dev 模式边界 | 请求体伪造 submitter 无效；配额/审计绑定 JWT actor |
| **S5** | 资源归属与项目隔离 | P1-01 | S4；确认租户模型；S3 测试网 | 跨账号/项目权限矩阵全拒绝；旧默认项目兼容；开关可回退 |
| **S6** | 任务提交契约一致性 | P1-06, P2-02, P2-03 | S3/S4；确认依赖与配额口径 | 数组事务/补建、Resources、幂等入队、依赖错误、配额 SQL 原子 |
| **S7** | 调度/派发/名额与公平性 | P1-03, P1-04, P1-12, P2-04 | S3/S6；暂停/低峰窗口 | 故障注入无卡死/名额泄漏/重复派发；101+ 任务无饥饿 |
| **S8** | 运行模式与 Redis 降级策略 | P1-05, P1-08 | S3/S7；决定无K8s与Redis策略 | Redis 故障/无K8s 行为确定且测试；限流 fail-closed；无虚假降级日志 |
| **S9** | 异步任务持久化与取消对账 | P1-07, P1-09 | S1/S3/S5/S7；决定共享存储 | 取消清理可对账；导出/批量重启/超时/panic/多副本正常 |
| **S10** | 后台循环多副本协调 | P2-01 | S7/S9；确认副本/HPA 策略 | 两副本无重复触发/推进；leader 故障自动接管 |
| **S11** | 跨模块接口与数据一致性收口 | P2-14, P2-06 | S2/S4/S5/S6/S7；确认错误码语义 | 统一解析/错误契约、网关 Key 安全、血缘事务一致 |
| **S12** | 模块职责与依赖边界治理 | P2-12, P3-03 | S3 + S4-S11 完成；无并行大改 | 违规 import 清零、Store 领域拆分、DTO/重复清理、门禁通过 |
| **S13** | 功能收口与未接线能力处置 | P2-05, P2-08, P2-09 | 用户逐项功能决策；S2/S7/S9/S11 | 每个未接线能力有明确落实/冻结/隐藏；密码重置安全；无误导可用声明 |
| **S14** | 配置、文档与仓库清理 | P2-11, P3-01 | S0-S13；用户确认遗留文件/200变更归属 | 单 Chart/版本对齐/探针正确；无默认弱口令；README 实测；仓库干净 |
| **S15** | 前端组件化、体验与低风险修复 | P2-13, P3-02, P2-10（前端子项） | S11 契约稳定；S13/S14 清理 | 视图拆分、chunk/超时/SSE 修复、E2E/无障碍/Lighthouse≥90 入 CI |

---

## 六、需要用户/产品先行决策的事项（阻断对应阶段）

| 决策项 | 可选方案 | 阻断阶段 | 不决策的影响 |
|---|---|---|---|
| 部署目标/唯一 Helm Chart | 确认新主机 `<dev-host>` SSH/Compose/健康检查参数；选 `helm/` 还是旧 Chart | S0 | 无法参数化发布、双 Chart 二义 |
| external 推理端点策略 | 仅 admin 可配 external / 管理员 allowlist 域名/IP | S2 | 无法兼顾合法本地 vLLM 与 SSRF 防护 |
| 无 K8s 模式定位 | A. 补全完整演示模拟执行器；B. 明确仅 K8s，Compose 只启动管理面并拒绝任务 | S8 | 取消/任务/训练/流水线仍静默卡死 |
| Redis 故障策略 | 生产 fail-fast 启动失败 / PG 降级队列（不引入新组件） | S8 | 限流 fail-open/派发停摆无法收口 |
| 租户隔离模型 | 项目级隔离（默认项目回填） / 单团队共享但管住写操作与 owner | S5 | 无法设计 DB 迁移与列表过滤契约 |
| 权重/导出共享存储 | MinIO 对象存储 / 共享 PVC | S9 | 多副本/重启产物不可用、无法验收 |
| 缺失依赖与配额口径 | 提交时拒绝不存在的依赖（或宽限超时）；配额是否计入 Queued/Pending | S6 | 行为兼容与测试预期不明确 |
| Webhook/EventBus/Clusters/Queues/Sensors/gRPC 去留 | 每项选“补全最小可用 / 隐藏并标实验性 / 用户批准删除/归档” | S13 | 继续背负死代码/文档误导；不能随意删除旧功能 |
| 密码找回通道 | 接入现有邮件/通知通道 / 明确关闭该功能入口 | S13 | 只能保留不可用功能或保留开发后门风险 |
| 旧 Chart/web/legacy/200 条未提交变更处置 | 逐项确认归属、归档/保留/提交 | S14 | 清理可能误删用户工作或覆盖未提交改动 |

---

## 七、与历史 `BUG_REPORT.md` 的映射（说明本轮未忽略旧记录）

| 旧编号 | 旧问题 | 本轮对应/说明 |
|---|---|---|
| BUG-1 | 数组作业幂等不一致 + 部分成功 500 | → **P1-06**（当前仍存在，且补充发现数组丢 `Resources`，列入 S6） |
| BUG-2 | `WakeDependents` 直改 phase 绕过派发，simulator 假完成 | → **P1-03**（依赖推进与派发脱节，S7）+ **P1-11**（simulate 默认开启，S0） |
| BUG-3 | `CheckDeps` 上游缺失永久 Blocked | → **P2-02**（S6） |
| BUG-4 | 并发同 id 提交重复入队/派发 | → **P1-06** + **P2-04**（S6/S7） |
| BUG-5 | CancelTask 忽略回读错误 | 当前代码已返回错误（`tasklogic.go:263-266`），本轮不再列问题；无 K8s 取消无效为 **P1-08**（S8） |
| BUG-6 | 配额被 List 200 上限截断绕过 | 截断已改为分页扫描，但转化为 **P2-03**（O(N) 扫描/TOCTOU/只计 Running，S6） |
| BUG-7 | `matchLabels` 畸形过滤匹配全部 | 生产改用 `parseLabelFilter` 后语义仍有风险且 `matchLabels` 仅测试引用，归 **P2-14/P3-03**（S11/S12） |
| BUG-8/9/10 | 理论风险 | 按本轮源码实际核验结果归入对应风险项或未确认项（见 RISK_REGISTER 待验证清单），不重复登记为新缺陷 |

---

## 八、执行纪律（再次声明）

- 本次只生成 `docs/project-audit/REFACTOR_PLAN.md`，**未修改任何业务代码、配置或依赖**。
- 后续任何阶段进入实施前，必须先确认该阶段“前置条件”和用户决策；每阶段结束后更新整改验收记录，按独立验收标准关闭；未通过验收不得开始下一阶段的关联改动。
- 阶段之间若因业务需求紧急插入新问题，遵守同一原则：先归因到 R1-R8/问题编号，纳入对应阶段或经用户确认调整优先级，不绕过测试与回滚要求。