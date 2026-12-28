# 优化实施路线图

> 项目：`/home/<deploy-user>/goproject/src/base`（Go 后端 + Vue 3 WebUI）  
> 编制日期：2026-12-28（周一）  
> 依据文档：《项目现状分析报告_2026-12-28.md》《问题汇总清单_2026-12-28.md》（ISS-001 ~ ISS-027）《架构迭代方案_2026-12-28.md》  
> 说明：本路线图为**建议实施计划**，涉及的所有代码改动均尚未执行（当前仅完成盘点、诊断与方案设计）。日期为计划基线，可按实际资源与节假日顺延。

---

## 1. 编制假设与总体策略

| 项 | 假设 |
|---|---|
| 计划起点 | 2026-12-28（W1 周一） |
| 资源假设 | 基准排期按 **1 名全栈（后端偏重）+ 0.5~1 名前端并行** 估算；若仅 1 人执行且并行学业/其他任务，建议整体增加 20% 缓冲（顺延至 2027-03-21） |
| 工作节奏 | 5 个阶段（Phase 0~4），共 10 周；每阶段有出口门禁，未通过不进入下一阶段 |
| 优先级原则 | 先止血（构建/部署/基线）→ 再可靠性与分层 → 再前端体验与安全 → 再 gRPC 闭环 → 最后可观测/文档/发布治理 |
| 范围约束 | 不改对外 REST 契约语义、不做破坏性数据库删改、不一次性重写；所有改动可独立回滚 |
| 停止/暂停条件 | 出现需要破坏性拆库/删核心数据/改变对外兼容契约，或阶段投入超出估算 30% 仍无进展时，暂停并上报决策 |
| 计量单位 | 人日（pd），含自测与文档，不含跨阶段等待；总工作量约 **51.0 pd**（含 20% 缓冲约 61 pd） |

### 1.1 阶段与周次总览

```mermaid
gantt
    title 优化实施路线图（2026-12-28 ~ 2027-03-07，10 周）
    dateFormat YYYY-MM-DD
    axisFormat %m-%d

    section Phase 0 交付止血
    W1 构建/部署/基线固化（M0）          :p0, 2026-12-28, 2027-01-03

    section Phase 1 可靠性与分层
    W2-W3 可靠性/端口/Outbox/门禁（M1） :p1, 2027-01-04, 2027-01-17

    section Phase 2 前端体验与安全
    W4-W5 IDE拆分/体积/安全/E2E（M2）   :p2, 2027-01-18, 2027-01-31

    section Phase 3 gRPC 闭环与工具链
    W6-W8 gRPC接入/双模式/契约治理（M3）:p3, 2027-02-01, 2027-02-21

    section Phase 4 测试与发布治理
    W9-W10 测试补齐/可观测/发布（M4）   :p4, 2027-02-22, 2027-03-07
```

### 1.2 里程碑与出口

| 里程碑 | 日期 | 阶段 | 核心成果 | 出口判定（摘要） |
|---|---|---|---|---|
| **M0** | 2027-01-03 | Phase 0 | 可复现交付基线 `v0.5.0-alpha.1` | 干净 clone `make build` 通过；CI 全绿；单 Helm Chart；无旧主机硬编码；工作区干净 |
| **M1** | 2027-01-17 | Phase 1 | 核心可靠性与分层门禁 `v0.5.0-beta.1` | 批量 panic/超时/重启恢复测试通过；断 Redis 仍限流；Outbox 不丢事件；`logic → gateway` 清零；架构检查 fail-closed |
| **M2** | 2027-01-31 | Phase 2 | 前端性能/安全/质量门禁 `v0.5.0-beta.2` | IDE 主 chunk <400 kB、无 >500 kB 告警；`IdeView` ≤500 行；Playwright 4 浏览器 + Lighthouse ≥90 入 CI；安全头/CSP 生效 |
| **M3** | 2027-02-21 | Phase 3 | gRPC 闭环与工具链治理 `v0.9.0-rc.1` | identity、modelasset 生产路径经 gRPC（可切远程）；proto breaking check 生效；Go 工具链/依赖治理一致 |
| **M4** | 2027-03-07 | Phase 4 | 可观测、测试与发布治理 `v1.0.0-rc.1` | 关键运行时包测试齐备；指标/告警/runbook 完成；`docs/README.md` 唯一索引；干净环境发布演练通过 |

> 上述 tag（`v0.5.0-alpha.1` ~ `v1.0.0-rc.1`）为建议命名，可按团队现有版本规范调整；每个里程碑必须对应一次 Git 提交/tag 与 CI 全绿记录，不能以工作区状态替代。

---

## 2. Phase 0：交付止血与基线固化（2026-12-28 ~ 2027-01-03，W1）

### 2.1 目标

让“干净环境能构建、CI 能验证、部署能指向正确环境、Helm 只有一套真源、工作区有可追溯基线”。本阶段不追求功能新增，全部围绕 **P0 + 构建/部署类 P1/P2** 止血。

**对应问题**：ISS-001（P0）、ISS-002（P0）、ISS-011（P1）、ISS-003（P1）、ISS-018、ISS-019、ISS-020（工具链部分）、ISS-025（文档索引起步）、ISS-026、ISS-027。

### 2.2 任务清单与验收

| 任务 ID | 任务内容 | 交付物 | 验收标准（可执行/可检查） | 估算 | 依赖 |
|---|---|---|---|---:|---|
| **P0-1** | 基线审计与提交：核对 136 modified + 60 untracked，按主题拆分提交（proto/gen、swagger/契约、前端对齐、测试/CI、工具脚本），清理或单独提交废弃文件；打基线 tag | 干净工作区；`v0.5.0-alpha.1` 前置提交；变更清单说明 | `git status --porcelain` 为空；`git log` 可按主题审阅；未跟踪的 `gen/`、`internal/grpcx`、`web/e2e-ui` 等已纳入版本管理（`web/e2e-ui` 最迟 Phase 2 纳入，但需在基线清单说明） | 0.5 pd | 先备份当前工作区（patch/bundle），禁止直接 reset |
| **P0-2** | 构建与流水线修复：新增统一 `make build`/`make test`（`npm ci && vite build` → `go build`）；修复 `ci.yml` 各 job 的 Go/Node 安装顺序与依赖；改造 `deployments/Dockerfile` 为 Node + Go 多阶段；`Dockerfile.runtime` 归档或改为 CI 构建产物；`.dockerignore` 允许 `web/dist` 进入构建上下文 | 新 `Makefile` 目标；修复后的 `ci.yml`、`deployments/Dockerfile`；构建说明 | 模拟干净 clone（无 `web/dist`）执行 `make build` 成功；`docker build -f deployments/Dockerfile .` 成功且容器 `/healthz`、`/web/` 可访问；CI `backend`/`frontend`/`docker` 全绿；`go test ./...` 不再因缺 `dist` 失败 | 2 pd | P0-1 |
| **P0-3** | 部署参数化与安全：`Makefile`/`ci.yml` 移除旧主机、旧密钥路径、`StrictHostKeyChecking=no`；改用 `vars`/`secrets`（`DEPLOY_HOST`、`DEPLOY_USER`、`DEPLOY_PATH`、`DEPLOY_SSH_KEY`、`KNOWN_HOSTS`）；deploy job 使用已推送镜像/产物并冒烟 `/healthz`、`/readyz`、`/web/` | 参数化部署脚本；deploy job；部署 runbook 更新 | 全仓 grep 无 `<prod-host>`、`id_ed25519xd`、`StrictHostKeyChecking=no`；在测试环境/预发环境完成一次部署与冒烟；失败时流水线告警 | 1.5 pd | P0-2 |
| **P0-4** | 单一 Helm Chart：以根 `helm/` 为唯一真源，吸收 migrations 下 Chart 必要模板（如 ingress/mlflow 经评审），旧 Chart 归档/移除；修 `values.yaml`（无默认弱口令/空 secret，支持 `existingSecret`/`required`）；探针改为 `startup/readiness/liveness` 使用 `/healthz`、`/readyz`；`Makefile helm-template` 与 `release.yml` 同源；版本由 tag 注入 | 合并后的 `helm/`；`helm/values.dev.example.yaml`；Chart README；`release.yml` 更新 | 仓库仅 1 套在用 Chart；`helm lint helm` 通过；`helm template` 正常值成功、缺 secret 时给出明确错误；探针路径断言正确；断 DB 时 readiness 变为失败（集成或单元测试） | 1.5 pd | P0-1 |
| **P0-5** | 工具链与镜像治理：`deployments/Dockerfile` 的 `golang:1.25` 统一为 `go.mod` 要求的 1.26；`go mod tidy` 并修复 `grpc`/`protobuf` 的 `indirect` 标记与必要的 vendor 包；固定 protoc/插件版本并让 CI 无 protoc 时失败或自动安装；生产 compose/values 镜像去 `:latest`，tag 用版本 sha/digest | 更新后的 `go.mod/go.sum`、Dockerfile、CI protoc 步骤、镜像版本策略 | `go mod tidy` 无 diff；Docker 构建使用 `golang:1.26`；CI protoc 检查不可被静默跳过；`deployments/docker-compose.prod.yml` 与 Helm 无 `:latest`；release 打包 Chart 的 image tag = tag | 1 pd | P0-2 |
| **P0-6** | 配置与文档收口：删除 `bootstrap.go` 过期 dev 免鉴权分支/注释，补空 secret fail-fast 启动测试；建立 `docs/README.md` 索引，给旧审计文档加归档标记；本次四份文档登记为 2026-12-28 基线 | 清理后的 `bootstrap.go` + 测试；`docs/README.md`；归档标注 | `go test ./internal/bootstrap ./internal/config` 通过；空 secret 启动失败测试通过；`docs/README.md` 能区分当前基线与历史归档 | 0.5 pd | P0-1 |

**合计**：约 **7 pd**（较 §1 估算 5.5 pd 上调，原因：P0-3 部署验证与 P0-5 工具链需要真实验证时间；若并行资源不足可顺延 2 天）。

### 2.3 阶段出口门禁（M0）

必须全部满足：

```bash
# 1) 干净克隆构建（模拟）
git clone <repo> /tmp/base-clean && cd /tmp/base-clean
make build && make test

# 2) 镜像构建与运行冒烟（本地 Docker）
docker build -f deployments/Dockerfile -t base:verify .
# 启动容器后：
curl -fsS http://localhost:8088/healthz
curl -fsS http://localhost:8088/readyz

# 3) 契约/架构门禁
go run ./cmd/openapi-gen -check
python3 scripts/architecture/check_architecture.py

# 4) 部署与 Helm
helm lint helm
helm template base helm -f helm/values.dev.example.yaml > /dev/null
# 仓库无旧主机/弱校验硬编码
! grep -rnE "10\.105\.2\.60|id_ed25519xd|StrictHostKeyChecking=no" Makefile .github deployments helm

# 5) Git 基线
git status --porcelain   # 输出为空
```

**回滚策略**：P0 改动按任务独立提交；Docker/CI/Helm 任一项阻塞可由 revert 单个提交回到原状，但需保留 P0-1 的基线快照；部署先发预发，不动生产数据。

**主要风险**：P0-1 提交过程中误操作丢失工作区改动 → 操作前先 `git diff > backup.patch` 并打包未跟踪文件/`git bundle`；CI 运行器无 Docker/Node 缓存 → 提前验证执行器镜像与网络。

---

## 3. Phase 1：核心可靠性、端口分层与事件闭环（2027-01-04 ~ 2027-01-17，W2~W3）

### 3.1 目标

解决最可能造成线上/使用事故的可靠性问题（批量 pending、Redis fail-open、事件丢失），同时把 `logic → gateway` 倒置、Store 过宽、架构门禁漏检一并收口，为后续前端/服务化改造提供安全基础。

**对应问题**：ISS-005、ISS-006、ISS-007、ISS-010、ISS-012（关键运行时起步）、ISS-016、ISS-017、ISS-023、ISS-024。

### 3.2 任务清单与验收

| 任务 ID | 任务内容 | 交付物 | 验收标准（可执行/可检查） | 估算 | 依赖 |
|---|---|---|---|---:|---|
| **P1-1** | 端口层与网关拆分：新增 `internal/ports`（`InferenceExecutor`、`QuotaChecker`、`UsageRecorder` 等）；拆分 `gateway.go` → `http.go`（≤400 行）/`service.go` + 复用 `quota`/`stats`/`semcache`；`logic` 改为依赖端口；处理 `handler` 直接调 `store`/`gateway` 的存量调用（登记并逐项收口） | 新 `ports` 包；拆分后的 `gateway` 文件；更新 `bootstrap` 注入；单元测试 | `logic` 包对 `gateway` 的 import 为 0；`gateway.go` ≤400 行；`go test ./internal/logic/... ./internal/gateway/...` 与 `go test ./...` 通过；网关缓存/配额关键分支有单测 | 2.5 pd | Phase 0 |
| **P1-2** | Store 收窄与类型治理：按消费者拆窄接口（保留一个组合 `Store` 实现，禁止新增宽接口方法）；`store/task.go` 拆文件（目标单文件 ≤600~700 行）；消除 `any`（优先具体类型/泛型，保留项逐条注释）；统一 `model/inference.go` 与 `types/types.go` 的 23 行重复结构；拆 `types.go` 或按域分文件；同步 `interfaces.go` 过期注释 | 拆分后的 `store/*.go`；收窄接口；类型去重；表驱动测试 | `store` 包无 ≥14 行重复块；`any` 从 20 降到 ≤5（余项有注释）；`go test ./internal/store/... ./internal/types/...` 通过；`go vet ./...` 通过 | 2.5 pd | P0-1 |
| **P1-3** | 批量推理持久化状态机：新增批次/子项状态与租约（`lease_until`、`attempts`、`last_error`）；`worker` 认领/心跳/超时回收；`runBatch` 顶层 `defer recover`；完成回写使用独立短超时 ctx；启动 reconcile 过期 running 项；API 支持取消/重试失败项；单测覆盖 panic、超时、重启恢复 | 迁移（expand-only）；`store` 批次表方法；`logic`/`worker` 改造；故障注入单测 | 模拟 panic：批次最终 `failed` 且错误可读；模拟主 ctx 超时：完成状态成功回写；杀掉/重启 worker：过期项被回收，不出现永久 `pending`；`go test -race ./internal/logic/... ./internal/worker/...` 通过 | 2.5 pd | P1-1 部分（可并行） |
| **P1-4** | Redis 降级与配额保护：实现降级矩阵（缓存 fail-open；API 限流/关键并发配额 fail-closed 或切本地令牌桶）；移除 `limiter`/`ratelimit` 的静默放行；`ALLOW_DIRECT_K8S_FALLBACK` 默认关闭；增加 `redis_fallback_total` 等指标；断 Redis 集成测试 | `limiter.go`/`ratelimit.go` 改造；本地兜底限流器；配置开关；指标与测试 | 断开 Redis 的集成测试中登录/API/并发配额仍受限；普通缓存读取自动回源 DB；`/readyz` 或指标反映降级状态；`go test ./internal/limiter/... ./internal/ratelimit/...` 通过 | 1.5 pd | 无（可与 P1-3 并行） |
| **P1-5** | Outbox 事件总线：新增 `outbox_events` 迁移（§6.2 方案）；业务事务内写 Outbox；relay 后台任务（`FOR UPDATE SKIP LOCKED` + 租约 + 重试/死信）；消费者幂等；`store` 不再直接 `eventbus.Publish` 作为业务事件；`eventbus` 退为在线通知；补集成测试 | 迁移；`platform/outbox`（或 `internal/outbox`）；relay 启动/关闭；消费幂等；指标 | 事务提交后模拟 Redis 短时不可用：事件留在 Outbox，恢复后送达；消费重复投递不重复生效；`outbox_pending_count`/`outbox_lag_seconds` 可查；`go test -race` 通过 | 2 pd | P1-1 |
| **P1-6** | 架构门禁升级与运行时测试：扩展 `scripts/architecture/check_architecture.py` 覆盖全部 36 个 internal 包 + 3 个 cmd，未登记包 fail-closed，禁止 `logic → gateway`、`types → mlflow`；给 `worker`/`scheduler`/`queue`/`eventbus`/`outbox` 补单测（正常/panic/超时/并发）；DB 连接池配置化（`DB_MAX_OPEN_CONNS` 等）+ `sql.DBStats` 指标，批量/后台使用独立并发上限 | 更新后的架构检查脚本及自测；新单测；配置项与指标 | 故意注入 `logic → gateway` 时脚本退出非 0；白名单与 `go list ./internal/... ./cmd/...` 包集合一致；`go test -race ./internal/...` 通过；零测试 internal 包从 16 降到 ≤8；DB 池配置可调且指标可查 | 2.5 pd | P1-1~P1-5（测试随任务补充） |

**合计**：约 **13.5 pd**（其中 P1-1/2/3/4 可部分并行；单人执行建议将本阶段顺延至 2027-01-24）。

### 3.3 阶段出口门禁（M1）

```bash
go test ./...
go test -race ./internal/...
go vet ./...
gofmt -l internal cmd gen            # 无输出
python3 scripts/architecture/check_architecture.py   # 全包覆盖；自测中注入违规必须失败
python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 0

# 关键故障注入（测试脚本/集成测试）
go test ./internal/logic -run 'TestBatch.*(Panic|Timeout|RestartRecovery)'
go test ./internal/redisdegrade -run 'TestRedisDown.*StillLimit'  # 包名以实际落地为准
go test ./internal/outbox -run 'TestOutbox.*(Retry|Idempotent|DeadLetter)'
```

**手工验证**：
1. 启动本地栈 → 触发批量推理 → 在 `runBatch` 中人为 panic（测试构造）→ 查询批次最终状态 `failed`（非 `pending`）。
2. 停 Redis 后调用受保护接口 → 仍返回 429/限流，不出现无限放行；恢复 Redis 后自动切回。

**回滚策略**：`ports` 与 gateway 拆分为纯重构，可按 commit revert；Outbox/批量状态机迁移只新增表/列，保留旧路径一个版本，通过配置开关回退；Redis fail-closed 若误伤可临时调高本地限流阈值或切 `REDIS_DEGRADE_MODE=strict|balanced`，但不得恢复静默 fail-open。

**主要风险**：批量状态机与现有前端查询字段不兼容 → 保持原 API 响应字段，只新增可选字段；Outbox relay 与现有业务重复发通知 → 消费者幂等 + 灰度启用，先双写观察。

---

## 4. Phase 2：前端性能、安全与质量门禁（2027-01-18 ~ 2027-01-31，W4~W5）

### 4.1 目标

把 WebUI 重写遗留的体验/性能/可访问性验收真正闭环到仓库和 CI，同时完成安全头、会话令牌与分布式登录限流；对外功能行为保持 100% 兼容。

**对应问题**：ISS-008、ISS-009、ISS-013、ISS-014、ISS-015、ISS-021、ISS-022。

### 4.2 任务清单与验收

| 任务 ID | 任务内容 | 交付物 | 验收标准（可执行/可检查） | 估算 | 依赖 |
|---|---|---|---|---:|---|
| **P2-1** | `IdeView` 拆分：按《架构迭代方案》§5.2 抽出 `IdeWorkspace` 容器与 `EditorPane`/`CommitPanel`/`RunPanel`/`IdeFileTree`（复用）/`AiAssistantPanel`（复用），状态进 `useIdeSession`/`useEditorTabs`/`useRunConfig`；`ReposView` 同步拆分并复用 `ListPage`/`FormModal`；`a-modal` 重复壳替换为基础弹窗组件/FormModal；迁移 IDE/仓库/工作区内联 style 至 scoped class + token | 拆分后的组件与 composables；更新后的视图；组件/交互测试 | `IdeView.vue` ≤500 行；`ReposView.vue` ≤400 行；IDE/仓库/工作区新增内联 style = 0（存量纳入清单）；`vue-tsc -b --force`、`vitest run` 通过；关键交互（打开文件/保存/提交/运行/版本回溯）E2E 冒烟通过 | 2.5 pd | Phase 0；有前端并行资源时与前序部分并行 |
| **P2-2** | CodeMirror 语言懒加载与分包：新增 `features/ide/editor/languageRegistry.ts` 按扩展名动态 `import()`；`CodeEditor.vue` 仅保留核心依赖；配置 `manualChunks`（codemirror、ant-design-vue 等 vendor 分包）；CI 记录 chunk 体积并设预算 | 语言注册表；改造后的 `CodeEditor.vue`；构建预算脚本 | `vite build` 无 >500 kB chunk 告警；最大 chunk <400 kB（gzip <150 kB），`codemirror` 相关首屏 chunk 相比 702.56 kB 下降 ≥30%；打开 python/js/json 等文件语法高亮正常；CI 体积检查失败会阻断 | 1.5 pd | P2-1 可并行 |
| **P2-3** | 工具复用与死代码清理：三处 `parseObject` 统一使用 `shared/utils/json.ts` 并加单测；确认无引用后删除 `web/legacy/`（单独提交）；清理 `web/e2e` 旧工程或明确保留用途 | 统一后的导入；删除 legacy 的提交；json 工具单测 | 全仓仅一处 `parseObject` 实现；`web/legacy` 移除；`vitest`、`vite build` 通过；无页面引用缺失 | 0.5 pd | P2-1 |
| **P2-4** | 安全头与会话安全：后端统一安全响应头中间件（CSP、`X-Frame-Options`/`frame-ancestors`、`Referrer-Policy`、`HSTS`、nosniff），导出等特殊响应复用；前端实施 CSP 合规；评估并落地 Cookie（HttpOnly/Secure/SameSite）+ CSRF 双模式（Bearer 兼容一个版本），localStorage 不再新增敏感数据；加接口测试与 CSP 回归 | 安全头中间件 + 测试；前端 API 适配；Cookie/CSRF 后端支持与开关；迁移说明 | 所有响应含安全头；CSP 在全部页面无违规；Cookie 模式登录/刷新/登出测试通过，旧 Bearer 兼容测试通过；关闭/开启开关可回滚；`go test ./internal/handler/...`、`vitest run` 通过 | 2 pd | Phase 1（P1-4 限流） |
| **P2-5** | 分布式登录限流：基于 Redis 滑动窗口/令牌桶（账号+IP+路径）替换 `authratelimit.go` 内存 map；Redis 不可用按 P1-4 降级策略本地保守限流 + 告警；记录失败/锁定指标与审计事件 | 新 `authratelimit` 实现；指标；单测/集成测试 | 双实例并发暴力破解测试全局限流生效；Redis 故障测试不 fail-open；重启计数不丢失（在窗口内）；`go test ./internal/handler/... ./internal/ratelimit/...` 通过 | 1 pd | P1-4 |
| **P2-6** | AI 联网检索适配器：抽出 `ports.SearchProvider` 与 DuckDuckGo 适配器；HTTP client 超时与 `WebSearchTimeoutSeconds` 统一（client ≥ ctx 超时+余量，不让 10s 截断 >10s 配置）；解析失败结构化错误；HTML fixture 单测；结果/耗时/失败指标与缓存/降级 | `internal/ports` 搜索接口；`adapters/search`；配置调整；fixture 测试 | 配置 15s 时请求不被 10s 截断（测试断言）；解析失败返回明确错误码与降级提示；离线单测通过；指标可查 | 1 pd | P1-1（ports） |
| **P2-7** | E2E、无障碍与 Lighthouse 入 CI：把 `web/e2e-ui` 与 `playwright.config.ts` 纳入 Git；`package.json` 增加 `test:e2e`、`test:e2e:chromium`；CI 增 `e2e` job（PR 跑 chromium，nightly 跑 firefox/webkit/edge）；引入 `@lhci/cli` 对 Login/Dashboard/Tasks/Ide/Repos 跑 Lighthouse，断言 Performance ≥90、Accessibility ≥90；修复失败项 | 纳入版本管理的 E2E 套件；CI `e2e` job；Lighthouse 配置与报告；修复记录 | CI 上 Playwright chromium 通过（a11y/responsive/smoke）；定时任务 4 浏览器通过；Lighthouse 关键页 Performance ≥90、Accessibility ≥90 可下载报告；不达标阻断 | 2 pd | P2-1~P2-5 需先完成或并行修 |

**合计**：约 **10.5 pd**（前端 2 人并行可压缩至约 1.5 周）。

### 4.3 阶段出口门禁（M2）

```bash
cd web
npx vue-tsc -b --force
npx vitest run
npx vite build                      # 无 >500 kB 告警；chunk 体积预算通过
npm run test:e2e                    # Chromium 必过；CI 四浏览器结果可下载
npx lhci autorun                    # 关键页 Performance >= 90, Accessibility >= 90

# 后端
go test ./internal/handler/... ./internal/ratelimit/... ./internal/logic/...
# 安全头检查
curl -sI http://localhost:8088/ | grep -iE 'content-security-policy|x-frame-options|referrer-policy|x-content-type-options'
# 兼容性：旧 Bearer 测试与 Cookie 测试均通过
```

**手工检查**：桌面 1920/1440/1366、平板 1024/768 下 Login/Dashboard/Tasks/Ide/Repos 无溢出/错位；键盘可完成登录→打开 IDE→编辑→提交→运行全流程；屏幕阅读器（或 axe）无严重违规。

**回滚策略**：IDE 拆分按组件粒度提交，可逐个 revert；CodeMirror 动态加载保留旧静态 import 文件直到验证通过；Cookie 模式有 `AUTH_COOKIE_ENABLED` 开关可切回 Bearer；登录限流保留本地兜底且可通过配置调节阈值；Lighthouse/E2E 若因 CI 环境波动可先设为 nightly 阻断、PR 告警，但需在 M4 前转强制。

**主要风险**：Playwright 浏览器安装耗时/CI 缓存 → Chromium 常驻缓存；Cookie/CSRF 与现有 OpenAI SDK 调用冲突 → 仅 Web 会话走 Cookie，`/v1/*` API Key 与 Bearer 保持兼容；CSP 误伤内联样式/脚本 → 先 report-only 收集，再切 enforce。

---

## 5. Phase 3：gRPC 闭环、服务可拆分与工具链治理（2027-02-01 ~ 2027-02-21，W6~W8）

### 5.1 目标

把上一版未闭环的 proto/gen/grpcx 真正接入生产路径：先在进程内适配（默认单体不变），再为 identity、modelasset 提供可选远程进程模式；同时固定 proto/Go 工具链与契约门禁。**本阶段不强制拆完 7 个服务进程。**

**对应问题**：ISS-004（P1）、ISS-020（剩余工具链/依赖部分）、ISS-010（领域事件消费延伸）、ISS-012（gRPC/适配器测试补充）。

### 5.2 任务清单与验收

| 任务 ID | 任务内容 | 交付物 | 验收标准（可执行/可检查） | 估算 | 依赖 |
|---|---|---|---|---:|---|
| **P3-1** | gRPC 生产接入（进程内模式）：在 `transport/grpc` 实现 identity、modelasset 的 gRPC service（调用对应 logic/ports）；`bootstrap` 启动进程内 gRPC server 或 local client 适配；`grpcx` 补全 server/client 拦截器（请求 ID、鉴权、日志、metrics、tracing、panic recover、超时、重试）、健康检查、错误码映射；默认 `SERVICE_MODE=monolith` 走进程内适配 | gRPC 服务实现；grpcx 增强与单测；bootstrap 装配；配置项；指标 | identity、modelasset 的 HTTP 业务路径经 gRPC service 接口完成（默认同进程）；`go test -race ./internal/grpcx/... ./internal/transport/...` 通过；REST 行为与改造前一致（契约/回归测试）；`grpc_server_handled_total` 指标可见 | 3 pd | Phase 1 ports；Phase 0 |
| **P3-2** | 可选远程服务模式：为 identity/modelasset 提供独立 `cmd/identity-server`、`cmd/modelasset-server`（或统一 `cmd/service --name=`）与最小部署清单/Compose profile；`SERVICE_MODE=hybrid` 时 BFF 经 `GRPC_TARGETS` 调用；实现 DNS/静态地址服务发现、round_robin、健康检查、重试/超时；保持单进程默认可一键运行 | 独立服务启动入口；Compose profile/Helm 可选模板；服务发现与客户端配置；smoke 脚本 | `SERVICE_MODE=monolith` 全部功能通过；`hybrid` 下 identity/modelasset 请求实际走远程 gRPC（日志/指标可证），停掉其中一个服务时 `readyz` 状态正确、错误可读；冒烟脚本在 CI 或本地通过 | 2.5 pd | P3-1 |
| **P3-3** | 契约与工具链治理：引入 `buf lint` + `buf breaking --against .git#branch=main`（固定 buf 版本）；CI 生成校验（protoc/buf 固定版本，无工具即 fail）；`go mod tidy` 清理 `indirect`；vendor 补齐或移除未用依赖；`gen/` 生成命令写入 Makefile 并在 CI 验证无 diff | buf 配置与 CI job；Makefile 生成目标；干净的 `go.mod/go.sum`/vendor；工具版本清单 | 修改 proto 不重新生成时 CI 失败；不兼容变更被 breaking check 拦截（自测）；`go mod tidy` 无 diff；离线 `go build`（vendor 模式如启用）通过；CI 日志确认 protoc/buf 真实执行非 warning 跳过 | 2 pd | P0-5 |
| **P3-4** | 事件驱动与适配器测试补齐：为 identity/modelasset 的审计/状态类事件接 Outbox 消费者（幂等）；补 gRPC 契约测试（proto 生成消息与 REST DTO 映射）、适配器测试（k8s mapping、mlflow 映射用 fake/httptest）；更新拆分文档与调用关系图 | 新消费者及幂等测试；REST↔gRPC 契约测试；更新后的 `docs/microservice-split.md`/`docs/grpc-communication-spec.md`（如与实现有差异） | 跨进程/进程内同一用例返回一致；事件重复投递不重复副作用；契约测试覆盖 identity/modelasset 全部 RPC；文档明确“已接入（进程内）/可远程（2 域）/待抽取（5 域）”边界 | 2 pd | P1-5、P3-1 |
| **P3-5** | 剩余域抽取准备与文件治理：为 task/training/inference/ide/governance 输出逐域抽取清单（依赖、数据表、事件、配置、风险）；`gateway`/`store`/`types` 拆分收尾检查（>600 行文件数量下降）；补 `mapping`/`provider`/`swagger` 等测试 | 抽取清单（更新拆分文档）；行数报告；测试补充 | 5 个域均有可执行的抽取前置条件/负责人/验收标准；≥600 行后端文件从 12 降到 ≤8；`go test ./...`、`-race` 通过；未把“已设计”写成“已上线” | 1.5 pd | P1-1/2、P3-4 |

**合计**：约 **11 pd**（3 周窗口；若单人执行且需处理春节假期，可顺延至 2027-02-28）。

### 5.3 阶段出口门禁（M3）

```bash
# 1) 契约与生成
buf lint
buf breaking --against '.git#branch=main'
make proto-gen && git diff --exit-code gen/      # 生成物无漂移
go mod tidy && git diff --exit-code go.mod go.sum

# 2) gRPC 双模式
SERVICE_MODE=monolith go test ./... && go test -race ./internal/...
SERVICE_MODE=hybrid ./scripts/smoke-hybrid.sh     # 启动 monolith + 2 个远程服务并冒烟

# 3) 行为一致性
go test ./internal/handler -run TestRoutesConsistency
go run ./cmd/openapi-gen -check
# REST 回归 + E2E smoke（复用 Phase 2 套件）

# 4) 依赖与文档检查
python3 scripts/architecture/check_architecture.py   # 全包
# 检查 docs 中 gRPC/拆分状态描述与实现一致
```

**回滚策略**：`SERVICE_MODE` 默认 `monolith`，远程模式失败只需切回配置，无需回滚数据；gRPC 服务实现保留 HTTP 旧路径并行一个版本；proto `v1` 仅增不改；buf breaking 如因历史基线问题阻塞，可先用 `--against` 当前主干生成基线并记录，不得跳过检查。

**主要风险**：进程内 gRPC 适配引入额外序列化开销 → 仅 identity/modelasset 试点并压测对比 P99，必要时直接 local 接口旁路；远程模式增加部署复杂度 → 定位为“可选 profile”，默认部署不受影响；2 月春节假期资源不足 → 优先保 P3-1/P3-3，远程服务与抽取清单可延后 1 周。

---

## 6. Phase 4：测试补全、可观测性、文档与发布治理（2027-02-22 ~ 2027-03-07，W9~W10）

### 6.1 目标

把“能工作”提升为“可运营、可回归、可发布”：补全关键零测试包，建立指标/告警/runbook，完成文档单一入口与干净环境发布演练，达到 v1.0.0-rc 门槛。

**对应问题**：ISS-012（收尾）、ISS-025、ISS-026（收尾）、ISS-006/010/023 的监控告警闭环、ISS-024 门禁常态化。

### 6.2 任务清单与验收

| 任务 ID | 任务内容 | 交付物 | 验收标准（可执行/可检查） | 估算 | 依赖 |
|---|---|---|---|---:|---|
| **P4-1** | 测试补齐：为剩余零测试包 `bootstrap`、`cron`、`mlflow`、`metrics`、`migration`、`redisx`、`svc`、`tracing`、`types`、`webhook`（`constants`/`errcode` 可并入相关测试）补单测；`migration` 用临时 PG 测试升降级；`mlflow` 用 httptest；`bootstrap` 测配置校验/关闭顺序 | 新增 `*_test.go`；迁移测试脚本；测试数据 fixture | 零测试 internal 包从 Phase 1 的 ≤8 降到 ≤2（仅纯常量/错误码类可接受）；`go test ./...` 与 `go test -race ./internal/...` 全绿；CI 设关键包覆盖率门槛（新增代码 ≥70%，启动时关键包行覆盖 ≥50%） | 2.5 pd | Phase 1~3 |
| **P4-2** | 可观测性与告警：补齐 `sql.DBStats`、Redis 降级、批量 pending 时长、Outbox lag、队列深度、gRPC 服务端/客户端、HTTP 延迟/错误率指标；关键路径接入 tracing span；提供 Prometheus 告警规则示例（5xx、readyz、DB 等待、Outbox lag、batch pending、Redis 降级、登录限流激增）与 Grafana 面板说明/runbook | 指标代码与测试；`deployments/monitoring/`（告警规则/面板 JSON 或说明）；运维 runbook | 本地/测试环境 `/metrics` 可查到全部新指标；模拟故障触发对应告警表达式为 true（可用 `promtool test rules`）；runbook 包含故障定位与回滚步骤；tracing 可串起 HTTP→gRPC/DB/Redis | 2 pd | Phase 1~3 功能落地 |
| **P4-3** | 文档治理：`docs/README.md` 完整索引（当前基线/设计规范/历史归档）；旧审计文档归档声明；补充/校验部署 runbook、发布手册、架构 ADR 目录、本路线图执行记录；清理文档中过时数字（或标注以新基线为准） | `docs/README.md`；归档标注；ADR 模板与首批 ADR；发布/部署 runbook | 从 `docs/README.md` 可 3 步内找到当前架构、接口、部署、路线图；无未标注的过时“现状”文档；ADR 目录含 ADR-01~08 | 1.5 pd | Phase 0~3 |
| **P4-4** | 发布演练：从干净 clone 走 `make ci` → 构建多架构镜像 → 推送不可变 tag → 打包唯一 Helm Chart（appVersion=tag、image.tag=tag）→ 测试环境部署 → 冒烟；验证 tag 与镜像 digest 对应；生产 compose/Helm 无 `:latest` | 一次完整 release dry-run 记录；修复的流水线问题；`v1.0.0-rc.1` 候选发布包 | 干净 clone 到部署冒烟全程无手工步骤（除 secrets 配置）；镜像与 Chart 版本可追溯；回滚一次上一版本成功；`git status` 干净 | 1.5 pd | Phase 0~3 |
| **P4-5** | 终验回归与结项：全量测试矩阵（Go/race/vet/gofmt、vue-tsc/vitest/vite build、Playwright 4 浏览器、Lighthouse 关键页、OpenAPI/proto 契约、架构/重复扫描、Helm lint/template、故障注入）；对照 27 项台账逐项标记状态（`FIXED` 需附证据） | 回归报告；更新后的《问题汇总清单》（含关闭证据）；`v1.0.0-rc.1` tag | 所有 P0/P1 已关闭或明确剩余风险；P2 关闭 ≥80% 或有计划；阶段 KPI 对照达标；CI 全绿记录可查 | 1.5 pd | P4-1~P4-4 |

**合计**：约 **9 pd**。

### 6.3 阶段出口门禁（M4）

- 全量命令与 Phase 2/3 相同并增加：`go test ./...`（含所有新增测试）、`promtool test rules`（如使用）、`npm run test:e2e`（4 浏览器 nightly/本次回归）、`npx lhci autorun`。
- 发布演练成功：从 tag 触发的 `release.yml` 产出镜像 + 唯一 Chart，并在测试环境完成部署冒烟与一次 `helm rollback`。
- 文档验收：`docs/README.md` 索引完整，旧文档有归档标记；问题台账关闭项都附 commit/测试证据。
- 标签：`v1.0.0-rc.1`。

---

## 7. 工作量与人员分工建议

| 阶段 | 日历窗口 | 估算（pd） | 主要角色 | 可并行性说明 |
|---|---|---:|---|---|
| Phase 0 | 2026-12-28 ~ 2027-01-03 | 7.0 | 全栈/运维（1 人） | 基线提交需先做；CI/Docker 与 Helm 可部分并行（第 2 人） |
| Phase 1 | 2027-01-04 ~ 2027-01-17 | 13.5 | 后端（1 人）+ QA/测试（0.3） | 端口/Store、批量状态机、Redis 降级、Outbox 可并行但接口需先定；单人建议顺延到 01-24 |
| Phase 2 | 2027-01-18 ~ 2027-01-31 | 10.5 | 前端（1 人）+ 后端（安全/限流 1 人） | IDE 拆分/CodeMirror 懒加载/E2E 与后端安全头/限流并行 |
| Phase 3 | 2027-02-01 ~ 2027-02-21 | 11.0 | 后端（1 人） | 3 周窗口含缓冲；P3-3 工具链可与 P3-1 并行 |
| Phase 4 | 2027-02-22 ~ 2027-03-07 | 9.0 | 后端 + 前端 + QA/运维 | 测试补齐、监控、文档、发布演练可并行 |
| **合计** | 10 周 | **51.0 pd** | 建议 1 全栈 + 0.5 前端 | 含 20% 缓冲约 61 pd；单人执行建议延长至 12 周（2027-03-21） |

> 说明：若只有 1 名全栈且需兼顾课程/论文/其他任务，建议按“每阶段延长 2~5 天、先保 P0/P1 与 Phase 2 安全项”执行；P2 低价值优化（如 P3 卫生项）可后置。

---

## 8. 量化 KPI：基线 vs 目标

| KPI | 当前基线（2026-12-28） | M0 | M1 | M2 | M3 | M4（目标） |
|---|---|---|---|---|---|---|
| 干净 clone `make build` | ❌ 不可用（缺 `web/dist` 等） | ✅ 通过 | ✅ | ✅ | ✅ | ✅ |
| Git 未提交/未跟踪路径 | 136 + 60 = 196 | 0 | 0（每阶段末） | 0 | 0 | 0 |
| 部署脚本硬编码旧主机/密钥/关闭 host key 校验 | 存在（Makefile/ci.yml） | 0 处 | 0 | 0 | 0 | 0 |
| 在用 Helm Chart 数量 | 2 套 | 1 套 | 1 | 1 | 1 | 1 |
| Helm 默认弱口令/空 secret | 存在 | 移除（required/existingSecret） | 保持 | 保持 | 保持 | 保持 |
| 生产镜像可变 `:latest` tag | 存在 | 0 处 | 0 | 0 | 0 | 0 |
| `logic → gateway` import 边 | 2 条 | 2 | **0** | 0 | 0 | 0 |
| 架构检查覆盖 Go 包 | 旧包约 10 个，新包漏检 | 同基线 | **全部 36 internal + 3 cmd** | 保持 | 保持 | 保持 |
| 后端 ≥600 行文件数 | 12 个 | 12 | ≤9 | ≤9 | ≤8 | ≤6 |
| `Store` 接口方法数 / `any` 数 | 158 / 20 | 158 / 20 | 窄接口、`any` ≤5 | 保持 | 保持 | `any` 0~2（有注释豁免） |
| 零测试 internal 顶层包 | 16 / 32 | 16 | ≤8 | ≤8 | ≤6 | ≤2 |
| 批量推理故障后卡 `pending` | 存在风险 | 未变 | **panic/超时/重启恢复测试通过** | 保持 | 保持 | 保持 |
| 断 Redis 时限流/配额 | fail-open | 未变 | **fail-closed/本地兜底通过** | 保持 | 保持 | 保持 |
| Outbox 事件丢失 | 无 Outbox（best-effort） | 未变 | **故障注入不丢事件、可重放** | 保持 | 领域消费者接入 | 保持 |
| 最大前端 chunk | 702.56 kB（gzip 246.86 kB），>500 警告 | 同基线 | 同基线 | **<400 kB（gzip <150 kB），无 >500 警告** | 保持 | 保持 |
| `IdeView.vue` / `ReposView.vue` 行数 | 1,904 / 830 | 同基线 | 同基线 | **≤500 / ≤400** | 保持 | 保持 |
| 前端重复 `parseObject` 实现 / `web/legacy` | 3 处 / 7 文件 | 同基线 | 同基线 | **1 处 / 删除** | 保持 | 保持 |
| Playwright E2E 入 CI 浏览器数 | 0（未跟踪） | 0 | 0 | **4（chromium PR + 其余 nightly）** | 保持 | 保持 |
| Lighthouse Perf / A11y | 未执行 | 未执行 | 未执行 | **≥90 / ≥90（关键页）** | 保持 | 保持 |
| 全局安全头/CSP | 无（仅导出 nosniff） | 无 | 无 | **全部响应启用、CSP 无违规** | 保持 | 保持 |
| Web 会话令牌存 `localStorage` | 是 | 是 | 是 | **Cookie+CSRF（或短 TTL+Bearer 双模式过渡）** | 保持 | 保持 |
| 认证限流多副本/断 Redis | 单进程内存、可绕过 | 未变 | 本地兜底 | **Redis 分布式 + 兜底测试通过** | 保持 | 保持 |
| gRPC 生产接入域数 | 0 / 7 | 0 | 0 | 0 | **2（identity、modelasset，可切远程）** | 保持并输出其余 5 域抽取清单 |
| proto breaking/lint 门禁 | 无（protoc 可跳过） | 工具链初步固定 | 同基线 | 同基线 | **buf lint + breaking + 生成校验强制** | 保持 |
| 文档唯一入口 | 无（23 份新旧混杂） | `docs/README.md` + 归档标注 | 保持 | 保持 | 保持 | 完整索引 + ADR/runbook |
| 发布可追溯（tag ↔ Chart ↔ 镜像 digest） | 不一致/可变 tag | 初步统一版本注入 | 保持 | 保持 | 保持 | **干净环境 dry-run 可复现、可回滚** |

---

## 9. 风险登记与应对

| 风险 | 概率 | 影响 | 应对措施 | 触发阈值/升级条件 |
|---|---|---|---|---|
| 单人/学业并行导致排期溢出 | 高 | 中 | 严格按 P0→P1→P2 优先级；P3 卫生项与 Phase 3 远程服务可后置；预留 20% 缓冲（顺延至 2027-03-21） | 阶段实际投入 > 估算 130% 时暂停并裁剪 P3/P2 低优项 |
| 基线提交误丢工作区成果（ISS-011） | 中 | 高 | 先备份 `git bundle`/patch/未跟踪文件清单；按主题分批审查；不执行 `git reset --hard`/`clean -fd`；重要改动先建临时分支 | 发现非预期改动即刻停止，从备份恢复 |
| 构建/CI 修复影响现有开发流程 | 中 | 中 | 保留旧入口一个 sprint；新 `make build` 与 CI 并行验证；Dockerfile 改造先在本地/预发验证 | 连续 2 次构建失败即回退到上一版流水线 |
| Helm 双 Chart 合并漏模板/行为变化 | 中 | 中 | 合并前 diff 两套模板与 values；`helm template` 快照对比；旧 Chart 暂存 archive 不立即物理删除 Git 历史 | 发现关键资源（CRD/Job/Ingress/ServiceMonitor）丢失则暂停合并 |
| 批量状态机/迁移与现有 API 不兼容 | 中 | 高 | 仅新增表和可选响应字段；旧字段语义不变；迁移只做 expand；保留旧路径一个版本；故障注入测试覆盖 | 接口契约测试失败或旧客户端报错立即回滚该发布 |
| Redis fail-closed 误伤正常流量 | 中 | 中 | 本地令牌桶阈值按副本数配置；先观察模式（记录将拒绝请求）再强制；高成本入口单独限流；提供配置开关 | 正常流量 429 率 >5% 持续 5 分钟则调阈值/切观察 |
| Outbox 引入写放大/延迟 | 低 | 中 | 批量 relay（SKIP LOCKED）、索引 `(status, available_at)`、监控 lag；不把非业务通知塞 Outbox | Outbox lag >60s 持续 5 分钟告警并扩容 relay |
| Cookie/CSRF 迁移破坏 Web 或脚本调用 | 中 | 高 | 仅浏览器会话切 Cookie；`/v1/*`、API Key、Bearer 兼容；开关可切回；先 staging 验证 | 登录/刷新失败率 >1% 立即切回 Bearer 并修复 |
| CSP 误伤页面资源 | 中 | 中 | 先 `Content-Security-Policy-Report-Only` 收集，再 enforce；不使用 `unsafe-eval`；静态资源清单化 | enforce 后页面报错即回退 report-only |
| gRPC 接入引入性能回归/复杂度 | 中 | 中 | 仅 2 个低耦合域试点；默认进程内适配；压测对比 P99；远程模式可选不默认；保留旧 HTTP 路径并行 | P99 恶化 >20% 或错误率上升则回退直调 |
| Playwright/Lighthouse CI 环境不稳定 | 中 | 低 | Chromium 缓存；Nightly 跑四浏览器；Lighthouse 用一致构建与阈值；不稳定用例隔离重试 | 非代码原因连续 3 次失败则先降级为 nightly 阻断并修环境 |
| 春节假期/不可用时间（2 月初） | 中 | 中 | Phase 3 预留 3 周窗口；关键路径 P3-1/P3-3 优先；远程服务/抽取清单可顺延 | 资源不足时 M3 顺延 1 周，M4 相应顺延 |
| 历史文档/旧审计与新文档冲突 | 高 | 低 | Phase 0 建索引并加归档标记；PR 模板要求同步文档；`docs/README.md` 唯一真源 | 发现两处对同一指标/路由数矛盾即开 issue 清理 |

---

## 10. 首 72 小时行动清单（2026-12-28 ~ 2026-12-30）

> 目标：在不动核心业务代码的前提下，先把“基线保住、构建修通、部署止血”。

### Day 1（2026-12-28，周一）

1. **备份工作区**：在仓库外生成 `git bundle create ../base-worktree-20261228.bundle --all` 与 `git diff > ../worktree-20261228.patch`（未跟踪目录另打包），记录 `git status --porcelain` 清单。
2. **梳理待提交分组**：按“proto/gen/grpcx”“swagger/openapi/路由契约”“前端 endpoints 调整”“测试/架构脚本/CI”“文档”分组核对；把本轮四份文档放入交付目录并计划同步 `docs/`。
3. **创建 Phase 0 分支**（如 `chore/phase0-delivery-baseline`），先提交基线快照（含未跟踪的现状成果），保证后续任何改动可回退。
4. **确认外部前提**：GitHub 仓库 `DEPLOY_*` variables/secrets 是否可配；测试环境地址；镜像仓库；CI runner 是否有 Docker/Node；确认 `web/e2e-ui` 是否随 Phase 2 纳入（先写进待办）。

### Day 2（2026-12-29，周二）

1. 新增根 `Makefile` 目标：`web-build`（`cd web && npm ci && npx vite build`）、`build`（依赖 `web-build` 后 `go build -trimpath -o bin/server ./cmd/server`）、`test`（至少 `go test ./...`，可选前端）、`ci`。
2. 改造 `deployments/Dockerfile` 为 `node:24` + `golang:1.26` 多阶段，验证本地 `docker build` 与容器启动 `/healthz`。
3. 修复 `.github/workflows/ci.yml`：`backend` job 增加 `setup-node` + `npm ci` + `vite build`（或调用 `make build`）；`docker` job 不再依赖预构建 `bin/server`；删除 deploy job 中错误的构建顺序。
4. 用临时干净目录（无 `web/dist`、无 `bin/`）验证 `make build` 成功；记录命令输出作为 M0 证据。

### Day 3（2026-12-30，周三）

1. 部署脚本/CI 参数化：改 `Makefile` 与 `ci.yml` 使用 `DEPLOY_HOST`/`DEPLOY_USER`/`DEPLOY_PATH`/`DEPLOY_SSH_KEY`/`KNOWN_HOSTS`；删除 `StrictHostKeyChecking=no`；确认 `grep` 无旧主机/旧密钥路径。
2. Helm 决策与落地：把 `deployments/helm/mini-ml-platform/` 与 `helm/` 做模板 diff，确定根 `helm/` 为唯一 Chart；先完成 values 安全默认值、`existingSecret`/`required`、探针 `/healthz` `/readyz`、`startupProbe`；跑 `helm lint` + `helm template`。
3. 更新 `docs/README.md` 初版与归档声明；把本轮四份文档加入索引；提交并记录，执行 M0 中间检查（预期尚有 P0-5/P0-6 待周四~周日完成）。

---

## 11. 变更控制与汇报节奏

| 节奏 | 内容 | 产出 |
|---|---|---|
| 每日站会/日志（个人执行可用文字记录） | 昨日完成、今日计划、阻塞项 | `ITERATION_LOG.md` 追加当日记录（沿用项目现有日志习惯） |
| 每阶段结束（周五/周日） | 对照阶段出口门禁逐项验收；更新问题台账状态（仅证据充分才标 `FIXED`）；生成阶段报告 | 阶段验收记录 + 更新后的台账 + Git tag/CI 链接 |
| 每两周（Phase 2/3 中间） | 风险复盘：排期、范围、资源；必要时调整后续阶段 | 路线图修订说明（保留版本） |
| 触发式上报 | 需要破坏性改架构/删核心数据/改对外兼容契约；阶段超期 >30%；关键路径阻塞 >2 天 | 暂停相关改动并上报决策，不擅自变更范围 |

**总体验收口径**：路线图完成不等于“所有 P2/P3 清零”，而是 **P0/P1 全部关闭、P2 关闭 ≥80% 或有明确遗留计划、P3 纳入治理机制不复发**；所有“已关闭”必须能在仓库提交、CI 结果或测试输出中找到证据，禁止将方案/设计文档当作已实现能力对外表述。