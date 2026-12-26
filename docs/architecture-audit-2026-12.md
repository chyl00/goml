# 项目架构审计与优化方案（2026-12）

> 审计范围：`cmd/`、`internal/`（27 包）、`deployments/web/src`（29 文件 / 1937 行）
> 审计方法：静态结构分析 + 依赖图遍历 + 重复模式扫描；`go vet ./internal/...` 通过（import 图无环）

---

## 一、现状诊断

### 1.1 后端问题清单

| # | 问题 | 证据 | 影响 |
|---|------|------|------|
| B1 | **store/task.go 上帝文件** | 1282 行，单文件承载 12+ 聚合的持久化（task/cron/template/audit/cluster/training/pipeline/inference/apikey/project/dashboard/ide…） | 可维护性差，合并冲突高频 |
| B2 | **Store 接口上帝化** | `Store` 接口约 120 个方法（task.go:34-224），且含 `any` 返回（`GetCronJob(...) any`、`CreateTemplate(ctx, t any)`） | 类型安全失效；任何聚合改动牵动全部实现 |
| B3 | **main.go 承载业务逻辑** | 1100 行：组合根 + 8 个后台循环 + `drivePipeline`（190 行状态机）+ `dispatchOne` + `reconcileOne` + 外部推理探测 | main 包不可测；业务散落在组合根 |
| B4 | **gateway.go 537 行 handler 绕过分层** | `ChatCompletionsHandler`（gateway.go:628-1164）直接实现 `http.HandlerFunc`，绕过 handler/logic 层 | 网关逻辑无法被 logic 层复用/测试 |
| B5 | **logic → gateway 依赖倒置** | governance_logic.go:67 调 `gateway.GenerateAPIKey`，import gateway 类型 | logic 层依赖传输邻近包，违背分层 |
| B6 | **Store 接口双抽象** | `gateway.Store`（5 方法）与 `store.Store`（120 方法）并行 | 两套抽象漂移风险 |
| B7 | **重复逻辑三处化** | 指数退避 3 处（scheduler.go:415、main.go:347/476）；`HealthPath` 3 层重复（types/model/k8s）；`mapJobPhase` 与 k8s controller 重复；裸 `json.Marshal` 28 处绕过 `util.MarshalJSON` | 修改需多点同步，易漏 |
| B8 | **handler 越层直读 store** | governancehandler.go:271 类型断言 `svcCtx.Store.(interface{ Ping(...) })` | 分层被击穿 |

### 1.2 前端问题清单

| # | 问题 | 证据 | 影响 |
|---|------|------|------|
| F1 | **CRUD 脚手架 13 视图复制粘贴** | `.toolbar` scoped 样式逐字复制 13 次；`openModal→Object.assign→submit→onMounted` 序列 11 次；`phaseColor` 映射 5-6 处 | 改一处漏多处 |
| F2 | **API 层类型全 any** | endpoints.ts 58 个端点仅 `login` 有类型，43 处 `any`/`any[]`；视图 12 处 `ref<any>` | 类型检查在边界失效 |
| F3 | **裸 JSON.parse 无防护** | 7 处（Workspaces/Repos/Inference/ModelVersions/ExperimentData）表单 env/metrics 直接 `JSON.parse`，无 try/catch | 用户输入非法 JSON 直接崩溃提交 |
| F4 | **路由无鉴权守卫** | 无 `beforeEach`、无 `/login` 路由；App.vue onMounted 检查形同虚设；无 404 兜底 | 直链绕过；未知路径白屏 |
| F5 | **零测试** | vitest 已声明但无测试文件、无 jsdom | 重构无安全网 |
| F6 | **魔法值未 token 化** | MainLayout `#fff`×3、`#94a3b8`、`#64748b`、`rgba(0,0,0,0.4)`、z-index 999/1000；视图内联 style 10+ 处 | 视觉一致性漂移 |
| F7 | **TasksView SSE 绕过 client** | TasksView.vue:49 直连 fetch + 硬编码 `mcp_token` | token 改名即漂移 |
| F8 | **useCrud 半成品** | `error` ref 赋值后模板从不读取（死状态）；无 `useFormModal`；ReposView 绕过 useList 手写加载 | 复用面窄 |

### 1.3 目标态差距（对标大厂规范）

| 维度 | 现状 | 目标（阿里/字节中后台 + 云原生后端规范） |
|------|------|------|
| 后端分层 | handler/logic/store 骨架合规，但 main/gateway 越层 | 组合根只接线；业务全部落 logic/scheduler；网关 handler 进 handler 层 |
| 仓储 | 单接口 120 方法 | 按聚合拆分接口（TaskStore/TrainingStore/…），编译期隔离 |
| 前端复用 | 页面自绘一切 | 通用 UI 抽组件（ListPage/StatCards/FormModal），页面只剩业务编排 |
| 类型 | 边界 any | 共享 types 模块，端到端类型 |
| 测试 | 0 | composables/api 100% 覆盖起步，views 关键交互覆盖 |

---

## 二、架构优化方案

### 2.1 目标分层与数据流

```
浏览器 ──/web/──▶ Vue SPA ──/api/v1/*──▶ rest.Server
                                          │
                     ┌────────────────────┼─────────────────────┐
                     ▼                    ▼                     ▼
                 middleware          handler(薄)            静态(WithFileServer)
               ratelimit→auth→metrics   bind→logic→errcode
                                          │
                                          ▼
                     logic(业务编排) ──▶ store(按聚合仓储) ──▶ PG
                        │   │              │
                        │   └─▶ k8s(唯一 client-go 出口)   Redis(queue/limiter/cache/eventbus)
                        └─▶ gateway(纯领域服务:路由/熔断/计费) ◀── handler/gatewayhandler(HTTP 适配)
                                          ▲
               scheduler(准入/重试/对账循环) ──┘  事件: eventbus ──▶ webhook
```

**关键决策：**
1. **依赖方向收敛**：`handler → logic → store → model`；`gateway` 降为纯领域服务（去 HTTP handler），HTTP 适配移到 `handler/gatewayhandler.go`；logic 不再 import gateway（API Key 生成改为 store 能力或 logic 直接调 store/crypto）。
2. **store 按聚合拆分**（不改包名，内部多文件 + 多接口）：`TaskStore`、`TrainingStore`、`InferenceStore`、`IdeStore`、`GovernanceStore`…`store.Store` 组合它们，svc 只依赖组合接口。
3. **main.go 瘦身**：8 个循环迁入 `internal/scheduler`（task/training/inference/metrics/drift 子模块），main 只保留接线。
4. **前端三件套**：`components/`（通用 UI）+ `types/`（API 契约）+ `composables/`（useFormModal 补全）。

### 2.2 后端模块拆分方案

| 现文件 | 拆分动作 | 目标 |
|--------|----------|------|
| store/task.go (1282) | 按聚合拆为 `task.go`(任务+cron+template)、`training.go`、`pipeline.go`、`inference.go`、`governance.go`(project/apikey/dashboard/favorite/batch/webhook-template)、`ide.go`(workspace/repo/file/commit/run)、`experiment.go`(model-version/experiment-data/export)；接口拆为 7 个聚合 Store | 单文件 ≤400 行；接口按聚合 |
| main.go (1100) | `drivePipeline`→`internal/pipeline`；`dispatchOne/reconcileOne`→`internal/scheduler`；`runInferenceExternalLoop`→`internal/scheduler/external.go`；`mapJobPhase`→`internal/model` 导出 `MapJobPhase`；8 循环→scheduler 子模块 | main ≤250 行纯接线 |
| gateway.go (1316) | `ChatCompletionsHandler`→`handler/gatewayhandler.go`（薄适配：解析→调 `gw.Dispatch`）；gateway 包保留路由/熔断/计费/keys 纯领域 | handler ≤120 行 |
| handler/taskhandler.go (414, 6 资源) | 拆 `cronhandler.go`、`templatehandler.go`、`audithandler.go`、`clusterhandler.go` | 单 handler ≤200 行 |
| types/types.go (1149) | 按聚合拆 `types/task.go`、`types/ml.go`、`types/ide.go`、`types/gateway.go` | 单文件 ≤300 行 |
| 重复逻辑 | 退避→`util.Backoff(attempt)`；HealthPath→types 单一来源 + model/k8s 引用；裸 json.Marshal→`util.MarshalJSON` | 单一事实源 |

### 2.3 前端模块拆分方案

| 新增 | 内容 | 消重 |
|------|------|------|
| `src/types/index.ts` | Task/TrainingJob/Pipeline/InferenceService/Workspace/Repo/Project/ApiKey/AuditEntry 等接口 | endpoints.ts 43 处 any → 泛型化 |
| `src/components/ListPage.vue` | toolbar(插槽) + a-table + loading + empty + 分页 props | 13 视图脚手架 |
| `src/components/StatCards.vue` | `cards: {title,value}[]` + gutter 响应式 | Dashboard/Gateway |
| `src/components/FormModal.vue` | open/reset/submit/loading props + 表单插槽 | 11 视图 modal 序列 |
| `src/composables/useFormModal.ts` | form reactive + modalOpen + submit 包装（内部用 withSubmit） | 同上（逻辑侧） |
| `src/composables/useStatusColor.ts` | `usePhaseColor()` 返回 Record | 6 处 phaseColor |
| `src/composables/useJsonField.ts` | 受控 JSON 文本字段（parse 失败 message.warning 不抛） | 7 处裸 parse |
| `src/api/sse.ts` | `openLogs(id, onEvent)` 复用 TOKEN_KEY | TasksView 绕过 |
| global.css 补 token | `--mcp-white`、`--mcp-text-muted`、`--space-1..6`、`--z-drawer/--z-scrim`、`--shadow-1` | 魔法值 |

---

## 三、组件编码规范

### 3.1 目录与命名

```
src/
├── api/          endpoints.ts(泛型) client.ts sse.ts
├── components/   ListPage.vue StatCards.vue FormModal.vue XxxModal.vue（PascalCase，≤200 行）
├── composables/  useCrud.ts useFormModal.ts useStatusColor.ts useJsonField.ts（use 前缀，纯函数组合）
├── layouts/      MainLayout.vue（唯一布局）
├── router/       index.ts（MENU 与 routes 同源，禁止手写第二份路径表）
├── stores/       auth.ts（Pinia）
├── styles/       global.css（唯一 token 源）
├── types/        index.ts（API 契约，禁 any）
└── views/        XxxView.vue（只编排：组合 composable + 组件 + 业务分支）
```

### 3.2 硬性规则

1. **视图零脚手架**：`views/` 禁止出现 `.toolbar` scoped 样式、裸 `a-table` + 列定义（改用 ListPage）、`openModal/Object.assign` 序列（改用 useFormModal）。
2. **类型边界**：`endpoints.ts` 一律 `<T = XxxResponse>` 泛型；`views/` 禁 `any`（`unknown` + 收窄除外）。
3. **样式**：颜色/间距/z-index 只许用 `--mcp-*` token；布局样式走组件 props；内联 style 仅限动态值。
4. **反馈三件套**：异步=局部 loading + toast；高危=useConfirm；表单=useFormModal + useJsonField。
5. **复用优先级**：composable（逻辑）→ component（UI）→ view（编排）。同一模式第 3 次出现必须上提。
6. **可测性**：composable/api/纯函数 100% vitest 覆盖起步；组件用 happy-dom 测插槽与 props。
7. **后端对齐**：handler ≤120 行（bind→logic）；logic 不 import handler/gateway；store 接口按聚合、方法禁 `any` 返回。

---

## 四、分阶段落地实施计划

| 阶段 | 内容 | 验收标准 |
|------|------|----------|
| **P0 类型与安全（1 步）** | types/index.ts 契约化 endpoints.ts；useJsonField 替换 7 处裸 parse；router beforeEach + 404 | vue-tsc 0 error；非法 JSON 提交给 warning 不崩；直链受守卫 |
| **P1 前端组件化（2 步）** | ListPage/StatCards/FormModal + useFormModal/useStatusColor；13 视图改造；global.css 补 token；TasksView 走 sse.ts | views 平均行数 -40%；grep 无 `.toolbar` scoped、无裸 JSON.parse |
| **P2 前端测试（1 步）** | vitest + happy-dom；client/useCrud/useJsonField/ListPage 测试 | `npm test` 通过，composable 覆盖 ≥80% |
| **P3 后端仓储拆分（2 步）** | store 按聚合拆文件+接口；util.Backoff/MapJobPhase 收敛；裸 json.Marshal→util | 单文件 ≤400 行；`go build`+`go vet` 通过；集成测试通过 |
| **P4 后端分层收敛（2 步）** | gateway handler→handler 层；logic 去 gateway 依赖；main 循环迁 scheduler；taskhandler 拆分 | main ≤250 行；logic 不 import gateway；集成测试通过 |
| **P5 回归验证（1 步）** | 全量 curl 冒烟（/web + 12 端点）+ 构建产物检查 + Lighthouse（在具备 Chrome 环境） | 性能/可访问性 ≥90；业务 100% 可用 |

**风险控制**：每阶段独立 commit + push；后端拆分按"接口先拆、实现后迁"保证任意中间态可编译；前端组件先落地新页面验证再批量迁移旧页面。

---

## 五、遗留说明

- Lighthouse/跨浏览器实测受本机环境限制（无 Chromium、无 sudo），以构建产物指标 + 接口冒烟替代，脚本已预置（`npm run lighthouse`）。
- 审计未发现循环依赖与 TODO 债务（2 处匹配均为注释/字符串误报），分层骨架（types/svc/handler/logic/store）符合 go-zero 约定，优化重点在"上帝接口/文件"与"复用缺失"两类结构性问题。
