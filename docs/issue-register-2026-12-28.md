# 项目问题汇总清单（问题台账）

> 项目：`/home/<deploy-user>/goproject/src/base`  
> 台账日期：2026-12-28  
> 代码基线：`main@e4ffe35` + 工作区 136 modified / 60 untracked（以下问题均以当前工作区源码为准）  
> 配套文档：《项目现状分析报告_2026-12-28.md》《架构迭代方案_2026-12-28.md》《优化实施路线图_2026-12-28.md》

---

## 1. 等级与状态定义

| 等级 | 判定标准 | 响应要求 |
|---|---|---|
| **P0** | 阻断构建/发布、导致核心交付不可复现，或存在明确的安全/数据高风险 | 立即处理，作为路线图 Phase 0 阻塞项 |
| **P1** | 核心功能可靠性缺陷、架构目标未闭环、明显安全或扩展性风险 | Phase 0~1 优先闭环，进入迭代验收门禁 |
| **P2** | 性能瓶颈、边界/兼容问题、明显可维护性/体验债务 | Phase 1~3 分批处理 |
| **P3** | 规范、冗余、文档与卫生问题，短期不影响功能 | 随迭代顺手清理或 Phase 4 收口 |

**状态字段**：`OPEN` 待处理 / `WATCH` 需持续观察 / `FIXED` 已核验闭环。本台账 27 项均为 **OPEN**（见第 5 节“已核验闭环，不计入台账”的独立清单）。

---

## 2. 台账统计总览

| 严重等级 | 数量 | 占比 | 问题 ID |
|---|---:|---:|---|
| **P0** | 2 | 7.4% | ISS-001, ISS-002 |
| **P1** | 10 | 37.0% | ISS-003 ~ ISS-012 |
| **P2** | 12 | 44.4% | ISS-013 ~ ISS-024 |
| **P3** | 3 | 11.1% | ISS-025 ~ ISS-027 |
| **合计** | **27** | **100%** | — |

### 2.1 按问题类型分布

| 类型 | 数量 | 问题 ID |
|---|---:|---|
| 构建/发布/部署 | 4 | ISS-001, ISS-002, ISS-003, ISS-026 |
| 架构分层/未闭环 | 3 | ISS-004, ISS-007, ISS-024 |
| 可靠性/一致性/边界 | 4 | ISS-005, ISS-006, ISS-010, ISS-022 |
| 安全 | 3 | ISS-008, ISS-009, ISS-018 |
| 兼容性/运维/工具链 | 4 | ISS-019, ISS-020, ISS-023, ISS-027 |
| 性能/前端体验 | 2 | ISS-013, ISS-021 |
| 可维护性/冗余 | 4 | ISS-014, ISS-015, ISS-016, ISS-017 |
| 测试质量 | 1 | ISS-012 |
| 交付/文档治理 | 2 | ISS-011, ISS-025 |

### 2.2 按影响模块分布

| 模块/子系统 | 数量 | 问题 ID |
|---|---:|---|
| 构建、CI/CD、部署与 Helm | 7 | ISS-001, ISS-002, ISS-003, ISS-011, ISS-018, ISS-019, ISS-026 |
| 后端架构与公共层 | 5 | ISS-004, ISS-007, ISS-016, ISS-017, ISS-024 |
| 后端运行时可靠性 | 4 | ISS-005, ISS-006, ISS-010, ISS-023 |
| 安全与认证 | 3 | ISS-008, ISS-009, ISS-027 |
| 前端与 IDE | 5 | ISS-013, ISS-014, ISS-015, ISS-021, ISS-022 |
| 测试与质量门禁 | 2 | ISS-012, ISS-020 |
| 文档治理 | 1 | ISS-025 |

---

## 3. 问题台账明细

### 3.1 P0 — 阻断级（立即处理）

| ID | 类型 / 模块 | 问题描述与影响范围 | 严重等级 | 根因 | 源码证据 | 建议动作（路线图阶段） |
|---|---|---|---|---|---|---|
| **ISS-001** | 构建发布 / CI、Docker、Web 嵌入 | **干净环境无法完成 Go 构建与镜像发布。** `web/embed.go` 以 `//go:embed all:dist` 嵌入前端，但 `web/dist/` 被 Git 忽略且在 `.dockerignore` 中被排除；CI `backend-lint` 直接 `go build` 未先构建前端；`docker-build` job 直接构建 `Dockerfile.runtime`，该文件 `COPY bin/server` 但 job 未先生成二进制；`deploy` job 缺失 `setup-go`/`setup-node`/`npm ci`，且 `go build` 早于 `vite build`；`deployments/Dockerfile` 多阶段构建也无前端构建步骤。影响：新克隆仓库、CI、release 镜像均无法稳定产出可运行产物，所有发布结论不可信。 | **P0** | 构建步骤未收敛为单一可复现流水线；前端产物由宿主机构建后隐式嵌入 Go 二进制，Dockerfile 之间契约不一致（一个依赖预构建二进制，一个依赖被忽略的 `dist`）。 | `web/embed.go:11`；`.gitignore`（`web/dist/`）；`.dockerignore`；`.github/workflows/ci.yml:37,87-101,107-143`；`deployments/Dockerfile:3-13`；`deployments/Dockerfile.runtime:7` | **Phase 0**：统一 `make build`（`npm ci && vite build` → `go build`）；CI 所有 job 显式构建前端；Dockerfile 改多阶段（Node build + Go build），`.dockerignore` 允许 `web/dist` 或不依赖宿主 dist；删除/改造 `Dockerfile.runtime` 为拉取 CI 产物。验收：模拟干净 clone 一条命令产出二进制与镜像。 |
| **ISS-002** | 部署运维 / 安全 | **部署目标硬编码旧服务器且关闭 SSH 主机密钥校验。** `Makefile` 与 `ci.yml` 写死 `<deploy-user>@<prod-host>`、`~/.ssh/<deploy-key>`、`/home/<deploy-user>/goproject/`；CI 使用 `ssh-keyscan -H <prod-host>` 与 `StrictHostKeyChecking=no`；当前新服务器为 `<dev-host>`，旧机 `<prod-host>` 已送修。影响：main 分支推送会部署失败或打到错误主机；关闭主机密钥校验存在中间人风险；部署脚本无法按环境切换。 | **P0** | 部署地址、路径、密钥路径写死在脚本与 CI 中，未参数化为仓库变量/Secrets；旧环境配置未清理。 | `Makefile:59-63`；`.github/workflows/ci.yml:122-143` | **Phase 0**：部署主机/用户/路径/端口改为 `vars`/`secrets`（如 `DEPLOY_HOST`、`DEPLOY_USER`、`DEPLOY_PATH`、`DEPLOY_SSH_KEY`）；`known_hosts` 使用受信 Secrets 或固定指纹，删除 `StrictHostKeyChecking=no`；部署 job 先完成构建与镜像推送，再远端拉取；更新 runbook。验收：仓库全文 grep 无 `<prod-host>`、`id_ed25519xd`、`StrictHostKeyChecking=no`。 |

### 3.2 P1 — 高优先级（核心闭环）

| ID | 类型 / 模块 | 问题描述与影响范围 | 严重等级 | 根因 | 源码证据 | 建议动作（路线图阶段） |
|---|---|---|---|---|---|---|
| **ISS-003** | 部署架构 / Helm | **两套 Helm Chart 并存且内容、版本、发布入口不一致。** 根目录 `helm/` 包名 `mini-compute-platform` v0.4.0（含 CRD、migrate、rbac、告警等模板，`release.yml` 打包它）；`deployments/helm/mini-ml-platform/` 为 `mini-ml-platform` v1.0.0（`Makefile helm-template` 使用它，含 ingress/mlflow 等模板）。影响：修复与配置改动落在错误 Chart，发布包与实际安装模板漂移，现场行为不可预期。 | **P1** | 架构迭代过程中新建 Chart 但未下线旧 Chart；无单一发布真源与 chart 契约测试。 | `helm/Chart.yaml`；`deployments/helm/mini-ml-platform/Chart.yaml`；`.github/workflows/release.yml`；`Makefile`（`helm-template`） | **Phase 0**：选定根 `helm/` 为唯一真源，合并 deployments Chart 的必要模板并归档旧 Chart；统一 `helm lint`/`helm template` 到 CI；版本号由 release tag 注入。验收：仓库仅保留 1 套 Chart，`make helm-template` 与 `release.yml` 同源。 |
| **ISS-004** | 架构闭环 / gRPC 与微服务 | **微服务/gRPC 仅完成契约与基础包，未接入任何生产链路。** `proto/` 8 个 proto 文件、7 个服务域、8 个 gRPC service、136 个 RPC，`gen/` 15 个生成文件、`internal/grpcx` 含 5 组单测，但生产代码 `internal`、`cmd` 无一处引用 `base/gen/*` 或 `base/internal/grpcx`；仍为单进程 `cmd/server`，无 BFF gRPC 调用、无独立服务进程、无服务注册发现。影响：上一版“微服务拆分 + gRPC 通信”目标未闭环；无法独立扩缩容/隔离故障，文档与宣传若按“已拆分”理解将失真。 | **P1** | 契约先行、接入滞后；缺 BFF→gRPC 适配层与进程外部署清单；模块间仍直接函数调用。 | 全仓 `grep -rn "base/gen/\|base/internal/grpcx" internal cmd --include="*.go"` 无生产命中；`cmd/server/main.go`；`proto/**`；`gen/**`；`internal/grpcx/` | **Phase 3**：先做“进程内 gRPC 适配层”（logic 走 gRPC server/client 接口，默认同进程或 feature flag 远程），优先 identity、modelasset 两个域；补齐 grpcx 服务端鉴权/日志/指标拦截器与健康检查；再按拆分文档逐个抽出进程。验收：至少 2 个域的生产路径真正经 gRPC 调用；`proto`/`gen` 在 `go test` 与 CI 中可复现；单体部署仍一键可运行。 |
| **ISS-005** | 可靠性与边界 / 批量推理 | **批量推理任务存在永久 `pending` 风险。** `BatchInference` 直接 `go l.runBatch(...)`；`runBatch` 无 `recover()`、无逐项 panic 兜底、无持久化任务租约/重启恢复；`ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Minute)` 在循环结束后被复用于 `CompleteBatchInference(ctx, ...)`，一旦超时或 panic，最终状态写不回；进程重启后无 reconciler 接续。影响：用户看到批次长期 `pending`、结果与配额状态不一致，且无法从 API 恢复。 | **P1** | 批量执行依赖进程内 goroutine 生命周期，未建模任务状态机与租约；错误处理与超时上下文混用；无后台恢复任务。 | `internal/logic/batchinferencelogic.go`（`BatchInference`、`runBatch`、`ProcessBatchInferenceItem`、`GetBatchInferenceStatus`、`summarizeBatchResults`，约 78-127 行） | **Phase 1**：改为持久化批次/子项状态机（pending/running/succeeded/failed/cancelled），由 `worker` 认领租约（lease + heartbeat + 超时回收）；`runBatch` 顶层 defer `recover` 写失败；完成状态用独立 `context.WithTimeout(context.Background(), ...)` 或至少 `WithTimeout(context.WithoutCancel(...))` 新开短超时；启动时 reconcile 过期 running 项。验收：单元测试覆盖 panic、超时、进程重启后恢复；故障注入不产生永久 pending。 |
| **ISS-006** | 可靠性/降级 / Redis 限流与配额 | **Redis 故障时全局限流与并发配额 fail-open。** `limiter.Acquire` 在 Redis 客户端为 `nil` 时直接返回 true；`ratelimit` 在 `cli == nil` 或 Redis 调用出错时均放行；`bootstrap` 在 Redis 连接失败时仅告警并继续启动，任务提交降级为直连 K8s。影响：Redis 抖动/宕机时并发分组上限与 API 限流同时失效，可能打爆数据库连接、K8s 配额与推理后端。 | **P1** | 以可用性优先的降级策略未区分“可绕过缓存”和“必须保护的配额”；缺少本地兜底限流器、熔断与降级指标。 | `internal/limiter/limiter.go:42-44`；`internal/ratelimit/ratelimit.go:113-123`；`internal/bootstrap/bootstrap.go:109-113,122-130` | **Phase 1**：定义降级矩阵——缓存读 fail-open，API 限流与关键并发配额 fail-closed 或切换进程内令牌桶（按副本数折算）；Redis 恢复自动探测；增加 `redis_fallback_total` 等指标与告警；降级期间限制高成本入口（训练/批量推理）为保守并发。验收：断开 Redis 的集成测试中限流仍生效、无超卖；指标可见。 |
| **ISS-007** | 架构分层 / 业务层与网关 | **业务编排层反向依赖网关实现层，分层倒置。** `internal/logic/batchinferencelogic.go:13` 与 `internal/logic/governance_logic.go:17` 直接 import `base/internal/gateway`；而 `gateway` 又 import `store`、`provider`、`model`、`types`、`metrics`、`util`、`config` 等，并直接访问仓储。影响：领域用例无法脱离 HTTP/网关层单测与复用；拆微服务时 `logic` 与 `gateway` 强耦合；网关层混合接入、业务、计费、审计多职责。 | **P1** | 未定义用例层依赖的端口接口（如 `InferenceExecutor`、`QuotaChecker`），业务直接调用具体网关；分层规则允许 `logic → gateway`。 | `internal/logic/batchinferencelogic.go:13`；`internal/logic/governance_logic.go:17`；`internal/gateway/gateway.go:26`；`internal/gateway/security.go:12`；依赖图 `logic → gateway` | **Phase 1**：在 `internal/ports`（或 `logic` 侧接口）定义网关能力接口，由 `gateway` 实现并注入 `logic`；`gateway` 内部拆为 HTTP 适配、配额/计费服务、缓存策略与仓储端口；扩展架构检查禁止 `logic` 直接 import `gateway`。验收：`logic` 不 import `gateway` 仍通过全部单测；`gateway.go` 行数下降≥40%。 |
| **ISS-008** | 安全 / 前端认证与 HTTP 响应头 | **JWT 长期存 `localStorage` 且缺少全局安全响应头。** `web/src/shared/api/client.ts` 使用 `TOKEN_KEY='mcp_token'` 存于 `localStorage`，任何 XSS 即可窃取长期会话令牌；后端仅导出响应在 `exporthandler.go:91` 设置 `X-Content-Type-Options: nosniff`，全站无 CSP、`X-Frame-Options`/`frame-ancestors`、`Referrer-Policy`、HSTS 等基线响应头。影响：全部 Web 用户会话安全边界不足，点击劫持/注入外联风险。 | **P1** | SPA 认证采用简单 Bearer localStorage 方案；HTTP 中间件未统一注入安全头，导出 handler 特例化处理。 | `web/src/shared/api/client.ts:3,13-24`；`internal/handler/exporthandler.go:91`；后端路由中间件未见安全头设置 | **Phase 2**：全局安全头中间件（CSP、`X-Frame-Options: DENY`/`frame-ancestors 'none'`、`Referrer-Policy`、`X-Content-Type-Options`，HTTPS 下 HSTS）；评估迁移至 `HttpOnly; Secure; SameSite=Lax/Strict` Cookie 会话 + CSRF 防护，或短期保留 token 但缩短有效期并配合 CSP nonce；导出 handler 复用统一头。验收：安全头测试通过；CSP 在无违规情况下覆盖全部页面；Lighthouse 安全项无高危。 |
| **ISS-009** | 安全/扩展性 / 登录限流 | **认证限流为单进程内存 map，多副本可绕过。** `internal/handler/authratelimit.go` 使用进程内 map + 固定窗口（代码注释已承认“多副本各自计数”）；部署多副本或重启后计数重置，暴力破解与撞库防护失效；也无全局限流/封禁审计指标。 | **P1** | 单实例假设下的内存实现；未接入 Redis 分布式限流或网关/WAF 层。 | `internal/handler/authratelimit.go:22-28`；`internal/ratelimit/` 已有 Redis 实现但未用于认证入口 | **Phase 2**：基于 Redis 的滑动窗口/令牌桶（按账号+IP+路径维度）替换内存 map；Redis 不可用时按 ISS-006 降级策略执行保守限流并告警；记录失败次数指标与锁定事件审计。验收：双实例并发暴力破解测试全局限流生效；Redis 故障测试不 fail-open。 |
| **ISS-010** | 事件一致性 / 事件总线 | **事件总线为 Redis Pub/Sub best-effort，无 Outbox、无重试/重放。** `internal/eventbus` 直接 Redis Publish，Redis 出错时静默丢弃，无订阅者即丢事件；`store` 直接调用 Publish（与数据库写入不在同一事务）。影响：审计、仪表盘、通知、训练→模型登记等依赖事件的下游可能漏事件；未来拆微服务后无法保证最终一致，也无法审计补偿。 | **P1** | 将实时通知总线当作业务事件总线使用；无事务 Outbox 表、无消费者位点/重试/死信。 | `internal/eventbus/eventbus.go:35-55`；`internal/store/*.go` 中直接 `Publish` 调用 | **Phase 1**：在 PostgreSQL 增加 `outbox_events`（聚合类型/ID、事件类型、payload、状态、重试次数、可用时间），业务写库同事务写 Outbox；后台 relay 投递 Redis Streams/队列并标记；消费方幂等 + 重试/死信；保留 Pub/Sub 仅作前端实时提示。验收：故障注入下业务事件至少一次送达；Outbox 积压指标与重试日志可观测；异步落库不丢事件。 |
| **ISS-011** | 交付治理 / Git 基线 | **当前核心交付物大量未提交，Git/CI 不代表真实代码。** HEAD `e4ffe35` 之外，工作区有 136 个已修改路径、60 个未跟踪路径，其中包括 `gen/`、`internal/grpcx`、`cmd/openapi-gen`、`web/e2e-ui`、`internal/swagger/`、proto 文件与上一轮接口对齐修改。影响：若误清理/回滚将丢失多轮成果；CI 与 release 基于 Git 提交，无法验证当前真实代码；协作、评审、回溯基线缺失。 | **P1** | 多轮迭代连续在工作区叠加修改，未按阶段提交；缺少“每轮验收后提交/打 tag”的纪律。 | `git status --porcelain`（136 M / 60 ??）；`git log -1` = `e4ffe35` | **Phase 0**：先做一次“基线快照”审计（确认哪些属于本轮/前几轮成果），按主题拆分为可审阅提交（契约/swagger、grpc/proto/gen、前端对齐、测试与 CI 配置等）；无关/废弃文件（如旧 `web/legacy`）单独清理；打基线 tag（如 `v0.5.0-alpha.1`）；后续每阶段完成即提交。验收：`git status --porcelain` 为空；tag 对应 CI 全绿。 |
| **ISS-012** | 测试质量 / 后端关键运行时 | **16/32 个内部顶层包无任何单测，关键可靠性路径缺回归网。** 无测试包包括 `bootstrap`、`constants`、`cron`、`errcode`、`eventbus`、`metrics`、`migration`、`mlflow`、`queue`、`redisx`、`scheduler`、`svc`、`tracing`、`types`、`webhook`、`worker`。其中 `worker`（1,056 行）、`scheduler`（538 行）、`mlflow`（540 行）、`queue`、`eventbus`、`migration` 直接关系任务执行、调度、状态回写与数据迁移；现有测试集中在 `logic`/`store`/`handler`/`gateway`，并发、重启恢复、降级路径无覆盖。 | **P1** | 测试投入跟随功能交付而非风险分层；新包加入时未同步要求单测与覆盖率门禁；`go test ./...` 通过给人“整体有测试”的错觉。 | `find internal -name '*_test.go'` 分布；`internal/worker/worker.go` 1,056 行无测试；`internal/scheduler/scheduler.go` 538 行无测试；测试基线：`go test ./...` 通过 | **Phase 1~4**：按风险优先补测——`worker`/`scheduler`/`queue`/`eventbus`/`outbox`/`limiter`/`ratelimit` 至少覆盖正常、panic、超时、Redis 故障、并发竞争；`migration` 用测试容器/临时库验证可升可回滚；`mlflow`/`k8s` 用 httptest/fake client；CI 设覆盖率门槛（新增代码≥70%，关键包行覆盖≥50% 起步）。验收：关键运行时包全部有稳定单测，`go test -race ./...` 时长可控。 |

### 3.3 P2 — 中优先级（性能、边界、兼容、可维护性）

| ID | 类型 / 模块 | 问题描述与影响范围 | 严重等级 | 根因 | 源码证据 | 建议动作（路线图阶段） |
|---|---|---|---|---|---|---|
| **ISS-013** | 性能/前端 / IDE 构建体积 | **CodeMirror 全量语言包进入首屏 chunk，体积触发 Vite 告警。** `CodeEditor.vue` 静态 import 9 个语言扩展（python/javascript/json/html/css/markdown/yaml/sql 等），Vite 产物 `codemirror-lUPzv6NK.js` 702.56 kB（gzip 246.86 kB）超过 500 kB 阈值；`IdeView` 入口 chunk 95.26 kB（gzip 30.95 kB）。影响：IDE/仓库页首开下载解析时间偏长，弱网/移动设备体验差。 | **P2** | 语言包顶层静态导入，未按仓库/文件语言动态 import；缺少构建体积预算门禁。 | `web/src/shared/components/ide/CodeEditor.vue:11-19`；`npx vite build` 输出（`codemirror-lUPzv6NK.js` 702.56 kB / gzip 246.86 kB） | **Phase 2**：抽出 `codemirrorLanguages.ts` 注册表，按当前文件扩展名 `import()` 懒加载；基础语言（python/markdown/json/yaml）可按路由预取；配置 `manualChunks`/`build.chunkSizeWarningLimit`（仅告警阈值，不掩盖体积）；在 CI 记录 chunk 体积预算。验收：首开 IDE 不再加载全部 9 个语言；最大 chunk < 400 kB（gzip < 150 kB），无 >500 kB 告警。 |
| **ISS-014** | 可维护性/前端 / 大视图与模板重复 | **核心视图过大，页面交互模板重复、内联样式多。** `IdeView.vue` 1,904 行、`ReposView.vue` 830 行、`WorkspacesView.vue` 314 行；全站共 16 处 `a-modal`（`IdeView` 6、`ReposView` 2、`UsersView` 2、其余分散），81 处内联 `style="..."`；12 个视图已使用 `ListPage`/`FormModal`/`StatCards`，但 IDE/仓库模块仍未拆成子组件，状态、弹窗、表单校验在一个文件中。影响：修改回归风险高、视觉/交互规范漂移、难以并行开发。 | **P2** | 业务页面按“单文件快速迭代”堆叠，未按容器/展示/编辑器/运行面板拆分；共享组件覆盖不完整。 | `web/src/views/IdeView.vue`；`ReposView.vue`；`WorkspacesView.vue`；`duplicate_scan.py`（`a-modal` 16 处）；`web/src` 内联 style 统计 81 处 | **Phase 2**：`IdeView` 拆为 `IdeWorkspace` 外壳 + `IdeFileTree`/`EditorPane`/`CommitPanel`/`RunPanel`/`AiAssistantPanel` 等子组件与 3~5 个 composable（会话、标签页、运行配置）；弹窗统一用 `FormModal`；样式迁移至 scoped token/主题变量，清零新增内联 style。验收：`IdeView.vue` ≤ 500 行、`ReposView.vue` ≤ 400 行；新增重复块扫描为 0。 |
| **ISS-015** | 冗余/前端 / 工具函数与旧代码 | **已有公共 `parseObject` 却在 3 个视图重复实现；`web/legacy/` 7 个已跟踪文件无引用。** 视图重复解析 JSON 逻辑不一致且未统一错误处理；旧前端文件 112 KB 仍在版本库中被维护/误导。影响：修复需多处同步、增加包体与认知负担。 | **P2** | 公共工具抽离后未强制替换旧实现；旧前端下线未清理 Git 跟踪。 | `web/src/shared/utils/json.ts`；`IdeView.vue`/`WorkspacesView.vue`/`ReposView.vue` 中重复 `parseObject`；`git ls-files web/legacy`（7 个文件） | **Phase 2**：三处统一改为 `shared/utils/json.ts` 的 `parseObject` 并加单测；确认无引用后删除 `web/legacy/`（单独提交便于回溯）。验收：全仓仅一处 `parseObject` 实现；legacy 目录移除且构建/测试通过。 |
| **ISS-016** | 可维护性/后端 / Store 与类型 | **Store 接口过宽、`any` 较多，类型与模型存在重复定义。** `internal/store/interfaces.go` 274 行按领域组合了约 158 个方法（文件头注释仍写“138 方法”，文档已过期），含约 20 处 `any`（Cron/Template/Queue 等）；`store/task.go` 1,172 行；`types/types.go` 1,327 行且无单测；`internal/model/inference.go:118` 与 `types/types.go:598` 存在 23 行重复结构定义。影响：接口实现/替换成本高、类型安全弱、字段漂移难发现。 | **P2** | 历史 God interface 拆分只完成“组合”，未做方法级收窄与 DTO 收敛；类型定义在 model/types 双轨演进。 | `internal/store/interfaces.go`（头部注释 138 与实测 158 方法不一致；`any` 约 20 处）；`internal/store/task.go`；`internal/types/types.go`；`duplicate_scan.py` Go 23 行重复块 | **Phase 1**：按消费者接口隔离（handler/logic 各自声明所需窄接口，`Store` 结构实现），优先消除 `any` 为具体类型/泛型；拆分 `store/task.go` 为任务/队列/模板等子文件；统一 model/types 的推理 DTO（单一真源 + 兼容别名）；同步注释与接口清单测试。验收：`any` 数量显著下降（≤5 或全部说明原因）；无 ≥14 行重复块；`store` 包文件行数均 < 700。 |
| **ISS-017** | 可维护性/后端 / 推理网关 | **`gateway.go` 1,401 行混合接入、路由、缓存、配额、计费、审计职责。** 同时 `handler`/`logic` 也直接依赖 `gateway` 与 `store`，导致同一业务能力存在多条调用路径；网关相关 bug 修复影响面大，无法单独测试配额/缓存策略。 | **P2** | 推理网关作为独立“垂直切片”演进而未按 ports/adapters 拆分；缺少文件级行数/职责门禁。 | `internal/gateway/gateway.go`（1,401 行）；`internal/gateway/{auth,quota,semcache,stats}`；`internal/handler` 对 `gateway`/`store` 的导入 | **Phase 1~3**：按职责拆为 `gateway/http.go`（HTTP/SSE 适配）、`gateway/service.go`（用例编排）、`quota`/`stats`/`semcache` 子包与接口；HTTP 入口统一收口到 `handler` 或明确 `gateway` 为独立 transport；为配额/缓存键/计费写单测与基准。验收：`gateway.go` ≤ 400 行；无 >700 行后端文件（逐步）；缓存/配额单测覆盖关键分支。 |
| **ISS-018** | 部署安全 / Helm 默认值 | **Helm 默认值包含弱口令与空密钥，默认安装不可用或弱安全。** 根 `helm/values.yaml` 默认 `DB_PASSWORD: postgres`、`extraEnv.AUTH_SECRET: ""`（而后端 `config.Load` 已 fail-fast 拒绝空/占位 secret，默认安装会直接失败；若被改成弱口令则更危险）；Chart 未用 `existingSecret`/`required` 约束，部署者需手改 values 才能启动。 | **P2** | 开发默认值被带入生产 Chart；密钥注入方式没有收敛到 Secret/外部密钥管理。 | `helm/values.yaml`（`DB_PASSWORD: postgres`、`extraEnv.AUTH_SECRET: ""`）；`internal/config/config.go:485-487` | **Phase 0**：`values.yaml` 移除默认密码/空密钥，改为 `existingSecret` 或 Helm `required` 提示；提供 `values.dev.example.yaml` 仅用于本地；`helm template` 在缺失 secret 时明确报错；补充 Chart README。验收：默认 `helm install` 给出可操作错误提示而非静默弱配置；CI template 校验通过。 |
| **ISS-019** | 兼容性/运维 / Helm 探针 | **Helm 探针全部指向 `/metrics`，未使用已有的 `/healthz`、`/readyz`。** `server-deployment.yaml` 的 readiness/liveness 都用 `/metrics`；`/metrics` 暴露指标端点，既不是专用健康语义，也不校验 DB/Redis 依赖，实例未就绪仍可能接流量；同时无 `startupProbe`。 | **P2** | 探针路径选择早于健康端点实现，未随 `/healthz`/`/readyz` 落地更新 Chart。 | `helm/templates/server-deployment.yaml:64-73`（探针 `/metrics`）；`internal/handler/routes.go:249-258`（已有 `/healthz`、`/readyz`） | **Phase 0**：readiness → `/readyz`（检查 DB/Redis/迁移状态，失败返回 503），liveness → `/healthz`（仅进程存活，避免依赖抖动导致重启风暴），加 `startupProbe`；同步 deployment Chart 与根 Chart。验收：断 DB 时 Pod 变为 NotReady 但不被重启；`kubectl`/测试断言探针路径正确。 |
| **ISS-020** | 兼容性/工具链 / Go 与依赖 | **工具链版本不一致与依赖治理缺口。** `deployments/Dockerfile` 使用 `golang:1.25`，而 `go.mod` 要求 `go 1.26.0`（依赖 Go 自动下载 toolchain，离线/受限网络构建失败）；`go.mod` 中 `google.golang.org/grpc`、`protobuf` 仍标 `// indirect` 但重构后已有直接使用场景；`vendor` 下缺少直接使用的 `emptypb/health` 服务端包，此前以手写辅助规避；CI protoc 校验在无 `protoc` 时仅 warning 跳过，生成代码可能过期未被拦截。 | **P2** | 依赖升级与 Docker 基础镜像未联动；proto 代码生成工具未固定版本/容器化；`go mod tidy` 未纳入校验。 | `go.mod`（`go 1.26.0`；grpc/protobuf `// indirect`）；`deployments/Dockerfile:3`；`.github/workflows/ci.yml` protoc 条件步骤 | **Phase 0~3**：Dockerfile 统一 `golang:1.26`（或项目实际最低支持版本并同步 go.mod）；CI 执行 `go mod tidy` 差异检查；固定 `protoc`/插件版本并用容器或 `go run` 固定工具生成校验；需要时启用 vendor 并补齐 `google.golang.org/protobuf/types/known/emptypb`、`grpc_health_v1` 或移除未用 vendor 依赖。验收：离线 `go build`（vendor 模式）通过；proto 未重新生成时 CI 失败。 |
| **ISS-021** | 前端 QA / 多浏览器与可访问性 | **E2E/可访问性套件未纳入版本管理与 CI，Lighthouse 未执行。** `web/e2e-ui/{a11y,responsive,smoke}.spec.ts` 与 `web/playwright.config.ts`（chromium/firefox/webkit/edge）存在但 `git ls-files web/e2e-ui` 为 0；`web/package.json` 无 `test:e2e` 脚本；CI 不跑 Playwright/Lighthouse；`docs/web-ui-rewrite.md` 自述本机无 Chromium 未执行 Lighthouse。影响：WebUI 重写后的“响应式 + 可访问性 + 跨浏览器 + 性能≥90”验收无法复现，回归无门禁。 | **P2** | 上一轮 WebUI 重构验收未收口到仓库与流水线；Playwright 浏览器体积/CI 成本未规划。 | `web/e2e-ui/`（未跟踪）；`web/playwright.config.ts`；`web/package.json`；`.github/workflows/ci.yml`；`docs/web-ui-rewrite.md` | **Phase 2**：将 `web/e2e-ui` 与配置纳入 Git；`package.json` 增加 `test:e2e`、`test:e2e:ui`；CI 增加 Playwright job（chromium 必选，firefox/webkit/edge 定时或 matrix）；引入 `@lhci/cli` 对关键页（Login/Dashboard/Tasks/Ide/Repos）跑 Lighthouse，断言 Performance ≥ 90、Accessibility ≥ 90。验收：CI 上四项结果可下载；任一门槛不达标阻断合并。 |
| **ISS-022** | 外部依赖/边界 / AI 联网检索 | **AI 联网检索依赖 DuckDuckGo HTML 抓取且超时口径不一致。** `internal/logic/ai_websearch.go` 使用固定 `http.Client{Timeout: 10*time.Second}` 解析 DuckDuckGo HTML；而 `aiassistlogic.go` 用配置 `WebSearchTimeoutSeconds`（默认 8s）构造 context；若配置 >10s 会被 client 提前截断，且外部 HTML 结构/限流变化时无适配器抽象、健康探测、熔断或降级到缓存/本地知识；解析失败会返回空结果或模糊错误。影响：AI 助手联网能力不稳定且不可观测，测试脆弱。 | **P2** | 轻量实现未封装 provider 接口；超时配置双源；无降级/指标。 | `internal/logic/ai_websearch.go:18-63`；`internal/logic/aiassistlogic.go:144-149`；`internal/config/config.go`（`WebSearchTimeoutSeconds`） | **Phase 2**：定义 `SearchProvider` 接口与 DuckDuckGo/Bing/自建搜索适配器；统一超时取配置并给 HTTP client 留余量（ctx 内完成）；解析失败返回结构化错误码；增加结果数/耗时/失败率指标与缓存；为解析器写 HTML fixture 单测；对外部抓取加 User-Agent/退避与熔断。验收：配置 15s 场景不被 10s 截断；解析单测离线通过；外部失败可降级并记录指标。 |
| **ISS-023** | 性能/配置 / 数据库连接池 | **数据库连接池大小硬编码且无饱和度观测。** `bootstrap.go` 对 `sql.DB` 固定 `SetMaxOpenConns(20)`、`SetMaxIdleConns(5)`，不随环境/实例规格/副本数可配；worker、scheduler、gateway、批量推理与 HTTP 请求共享同一池；高并发批量推理或网关请求可能占满连接导致普通 API 超时，且无池等待时长/使用率指标。 | **P2** | 单实例规模假设下写死默认值；配置项未暴露；无 DB 池指标。 | `internal/bootstrap/bootstrap.go:84-85`；`internal/metrics/metrics.go`（未见 sql.DBStats 采集） | **Phase 1**：新增 `DB_MAX_OPEN_CONNS`/`DB_MAX_IDLE_CONNS`/`DB_CONN_MAX_LIFETIME` 配置与默认值；接入 `sql.DBStats` 指标（使用中/空闲/等待数/等待时长）；批量/后台任务使用独立工作池或并发上限，避免与在线请求争抢；压测确定默认值。验收：配置可调且文档说明；指标可查询；压测下在线 API P99 不因后台批量任务显著劣化。 |
| **ISS-024** | 架构门禁 / 检查脚本 | **分层检查脚本白名单未覆盖新包，且显式放行 `logic → gateway`。** `scripts/architecture/check_architecture.py` 的 `GO_ALLOWED` 只列了旧包（model/types/store/handler/logic/worker 等），未纳入 `grpcx`、`bootstrap`、`svc`、`swagger`、`mapping`、`queue`、`gateway/auth`、`gateway/quota`、`gateway/semcache`、`gateway/stats` 等；对白名单外源包直接跳过（不报错）。因此脚本“通过”不代表 46 个包全受约束，ISS-007 的倒置依赖也被放行。 | **P2** | 架构规则是增量补丁而非全量清单；新包加入时无“必须登记规则”检查。 | `scripts/architecture/check_architecture.py`（`GO_ALLOWED` 表与跳过逻辑）；`python3 scripts/architecture/check_architecture.py` 通过但 `logic→gateway` 存在 | **Phase 1**：把全部 36 个内部包与 3 类 command 纳入规则（按层生成允许矩阵），对未登记包 fail-closed；禁止 `logic → gateway`、`types → mlflow` 等反向边；CI 运行并用单测覆盖每条禁止规则。验收：故意新增一条 `logic → gateway` 导入时脚本退出非 0；白名单与 `go list ./...` 包集合一致。 |

### 3.4 P3 — 低优先级（规范、卫生、文档）

| ID | 类型 / 模块 | 问题描述与影响范围 | 严重等级 | 根因 | 源码证据 | 建议动作（路线图阶段） |
|---|---|---|---|---|---|---|
| **ISS-025** | 文档治理 / `docs/` | **多份历史审计/现状文档与当前代码不一致，无索引与归档标记。** `docs/` 共 23 份文档，其中 `docs/project-status-analysis-2026-12.md` 仍写 18 视图 / 58 端点 / 旧拆分方案，`docs/code-audit-2026-12.md` 记录旧 1 P0 + 18 P1 + 44 P2 结论，`docs/architecture-audit-2026-12.md`、`docs/project-audit-report.md` 数字亦过时；与 2026-12-28 新文档并存，读者无法判断哪份是当前基线。 | **P3** | 文档随迭代新增但未更新/标记旧版；缺 `docs/README.md` 单一入口与版本状态。 | `docs/` 23 份；`docs/project-status-analysis-2026-12.md`；`docs/code-audit-2026-12.md`；`docs/architecture-audit-2026-12.md` | **Phase 0/4**：建立 `docs/README.md` 索引（当前基线 / 设计文档 / 历史归档），给过时文档顶部加 `> 已归档（以 docs/README.md 为准）`；把每份文档对应的 commit/日期写入元数据；静态检查文档中的关键计数（路由/视图/表）可选项。验收：新成员从 `docs/README.md` 5 分钟内找到唯一现状基线。 |
| **ISS-026** | 依赖/交付复现 / 镜像与版本 | **部分镜像使用可变 `latest` tag，Chart appVersion/image tag 与 Chart 版本不一致。** `deployments/docker-compose.prod.yml` 使用 `pgsty/minio:latest`、`mini-mlflow:latest` 等可变 tag；根 Helm `values.yaml` 默认 image tag `0.1.0` 而 Chart `version: 0.4.0`，release 打包产物与默认镜像版本不可追溯；再部署可能拉到不同镜像。 | **P3** | 依赖版本策略未统一（开发方便优先）；Chart 版本与镜像 tag 无联动机制。 | `deployments/docker-compose.prod.yml`；`helm/values.yaml`（image tag 0.1.0）；`helm/Chart.yaml`（0.4.0）；`.github/workflows/release.yml` | **Phase 0/4**：所有生产镜像固定精确版本或 digest（如 `minio/minio:RELEASE.2026-xx-xx`）；发布流程用 git tag 生成不可变镜像 tag 并同步写入 Chart `appVersion`/image tag（`--set image.tag=$GIT_TAG` 或 CI sed）；Compose 与 Helm 统一版本变量。验收：生产编排无 `:latest`；同一 release 的 Chart 与镜像 digest 一一对应。 |
| **ISS-027** | 代码卫生 / 配置启动路径 | **`bootstrap` 中“secret 为空 = dev 模式免鉴权”的注释/告警分支已与配置校验冲突（不可达）。** `config.Load` 已对空或占位 `AUTH_SECRET` fail-fast，但 `bootstrap.go` 顶部仍写“secret 为空则进入 dev 模式（免鉴权）”，并保留 `if cfg.Auth.Secret == ""` 的告警分支；实际永远到不了，却会误导运维认为存在不安全的 dev 模式，且掩盖“缺失 secret 应直接失败”的预期。 | **P3** | 安全加固（禁止默认 secret）完成后未清理旧 dev 分支与注释；缺少配置注释过期检查。 | `internal/bootstrap/bootstrap.go` 顶部注释及 secret 空值分支；`internal/config/config.go:485-487` | **Phase 0**：删除不可达 dev 分支与误导注释，统一说明“缺失/占位 secret 由 config.Load 拒绝启动”；补充配置启动单测（空 secret 启动失败）。验收：`bootstrap.go` 无 dev 免鉴权描述；启动测试覆盖。 |

---

## 4. 关闭标准（Definition of Done）

每个问题标记 `FIXED` 前必须同时满足：

1. **代码与配置**：有明确提交（不再依赖未提交工作区），提交信息引用问题 ID（如 `fix(batch): ISS-005 ...`）。
2. **自动化验证**：新增/更新对应单元或集成测试；CI 对应门禁由红转绿或有新的断言证明修复。
3. **回归范围**：列出受影响的接口/页面/部署清单并跑通关联测试（至少 `go test ./...`、`go test -race ./internal/...`、`go vet ./...`、`vue-tsc`、`vitest run`、`vite build`、架构/重复扫描）。
4. **文档同步**：更新 OpenAPI/Swagger、README/runbook/Chart README 与 `docs/README.md` 索引；不把“设计完成”写成“已上线”。
5. **证据留档**：在对应路线图阶段验收记录中附命令输出摘要或截图/指标截图（敏感信息脱敏）。

---

## 5. 已核验闭环（历史问题复核，不计入当前 OPEN 台账）

| 历史问题 | 复核结论 | 证据 |
|---|---|---|
| Helm migrate hook 注解过旧 | ✅ 已修复（`post-install,post-upgrade` 兼容） | `helm/templates/migrate-job.yaml:13` |
| Helm 缺 Task/TrainingJob/InferenceService CRD | ✅ 已具备 | `helm/templates/crd.yaml` |
| Helm ConfigMap/DB、Redis 地址未模板化 | ✅ 已模板化默认值 | `helm/templates/server-deployment.yaml` |
| RBAC 模板缺失 | ✅ 已存在 | `helm/templates/rbac.yaml` |
| 空/默认 `AUTH_SECRET` 被接受 | ✅ `config.Load` fail-fast | `internal/config/config.go:485-487` |
| 审计 actor 可伪造 | ✅ 从 JWT claims 获取 | `internal/handler/routes.go:309-311` |
| 语义缓存未校验 temperature/参数 | ✅ `temperature==0` 守卫 + 缓存键覆盖 `top_p`/`max_tokens` 等 | `internal/gateway/semcache/cache.go:16,134-138` |
| Pipeline/Training 重试无 `RowsAffected` 校验 | ✅ 已校验 | `internal/store/pipeline.go:149`、`internal/store/training.go:173,225` |
| Helm PDB 单副本 `maxUnavailable: 0` 不可用 | ✅ 已改 `maxUnavailable: 1` | `helm/templates/pdb.yaml` |
| 生产 compose 弱默认密码 | ✅ 关键变量 `${VAR:?...}` 强制注入 | `deployments/docker-compose.prod.yml` |
| `cmd/server/main.go` 过重 | ✅ 29 行，装配迁至 `bootstrap` | `cmd/server/main.go`、`internal/bootstrap/bootstrap.go` |
| `Store` 单一 God interface | ⚠️ 部分完成：拆为 20 个子接口组合，但方法总数为 158 且含 `any`（见 ISS-016） | `internal/store/interfaces.go` |
| 前端 `any` 滥用 | ✅ 非测试代码约 7 处 | `web/src` 扫描 |
| 前后端接口契约不一致 | ✅ 129 业务路由 / 137 Catalog 操作 / 102 OpenAPI path 已通过一致性测试（上一轮交付） | `internal/handler/routes_consistency_test.go`、`internal/swagger/swagger_test.go`、`docs/api-alignment-report.md` |

---

## 6. 建议处理顺序（Top 10 优先级队列）

| 顺序 | 问题 ID | 理由 | 目标阶段 |
|---:|---|---|---|
| 1 | ISS-001 | 构建/镜像/发布不可复现，阻断一切验收 | Phase 0（W1） |
| 2 | ISS-002 | 部署打到旧机 + SSH 校验关闭，发布即风险 | Phase 0（W1） |
| 3 | ISS-011 | 196 个未提交路径，先固化基线避免丢失成果 | Phase 0（W1） |
| 4 | ISS-003 | 双 Helm Chart 导致部署配置漂移 | Phase 0（W1） |
| 5 | ISS-018 / ISS-019 / ISS-027 | Helm 默认弱配置/探针错位/启动注释误导，均在 Phase 0 顺手修复 | Phase 0（W1） |
| 6 | ISS-005 | 批量推理可能永久 pending，直接损伤用户信任 | Phase 1（W2~W3） |
| 7 | ISS-006 | Redis 故障导致限流/配额失守，影响集群稳定 | Phase 1（W2~W3） |
| 8 | ISS-007 / ISS-016 / ISS-024 | 分层倒置 + Store 过宽 + 门禁漏检，决定后续重构成本 | Phase 1（W2~W3） |
| 9 | ISS-010 / ISS-012 | 事件一致性与关键运行时测试网，支撑服务化 | Phase 1（W2~W3） |
| 10 | ISS-008 / ISS-009 / ISS-013 / ISS-014 / ISS-021 | 安全加固 + IDE 性能/可维护性 + E2E 门禁 | Phase 2（W4~W5） |

> 完整阶段排期、交付物与验收标准见《优化实施路线图_2026-12-28.md》；架构改造目标与依赖规则见《架构迭代方案_2026-12-28.md》。