# Mini ML Platform × 主流 MaaS 平台对标与迁移报告（2026-12-28）

## 1. 摘要

本轮围绕「对齐阿里云百炼、火山方舟的模型中心 / 体验中心 / 推理与用量管控体验」完成一次端到端迭代：先检索并整理两家平台的公开产品文档与控制台信息架构，再基于当前 Spring Boot → Go 重生项目的真实接口契约，完成后端模型目录元数据扩展、RBAC 路由权限补齐、前端设计 Token 升级、侧栏信息架构重组，以及 **模型广场、体验中心（多轮对话 + Markdown 代码块）、工作台、推理服务、调用与用量** 五个核心页面的重构。

所有页面均调用真实 `/api/v1/...` 接口，不使用硬编码 mock 列表、假定时器或假进度；继续复用 `ListPage` / `StatCards` / `FormModal` / `useAsyncData` / `useFormModal` / `useCrud` 等既有抽象。最终全量验证通过：Go `vet` / `test`、OpenAPI 一致性、架构依赖门禁、重复代码扫描、前端 `vue-tsc --noEmit`、Vitest（19 文件 89 项）与 `vite build` 均成功。

---

## 2. 对标研究：阿里云百炼与火山方舟

### 2.1 阿里云百炼（Model Studio）

- **控制台信息架构**：新版控制台一级导航聚焦「模型 / 智能体 / TokenPlan / CLI / 文档」，模型侧栏按「模型广场、体验中心、训练及推理（模型推理、模型训练）、管理及费用（运维管理、资产中心、费用用量）」组织；应用能力拆分到 AgentStudio、Flow Agent、Knowledge、Memory、Evolution 等独立模块。
- **模型广场**：按模型系列与关键词筛选，展示模型能力标签、上下文、计费与接入状态；模型体验支持选 1–3 个模型快速对比，模型调优覆盖 SFT / CPT / DPO，模型部署区分预付费与后付费专用部署，模型评测基于评测集产出报告。
- **工作台/首页**：强调「使用流程 → 热门模型 → 调用数据概况」的引导式信息分布，让新用户能直接从模型体验、部署、调用形成闭环。

### 2.2 火山方舟（Ark）

- **接入点模型**：接入点（Endpoint）是推理入口，区分预置接入点与自定义接入点；在线推理支持常规 / 低延迟 / 低优模式，另有模型单元、智能模型路由与批量推理。
- **生命周期与治理**：创建接入点为异步过程（Scheduling → Running），支持 DryRun、限流、内容审核、数据投递、标签、PTU、灰度与智能路由；精调训练任务、训练数据管理、模型仓库与上线流程形成闭环。
- **控制台展示**：模型列表与模型详情重点呈现模型 ID、输入/输出模态、价格与能力；推理入口（接入点）生命周期状态、副本/限流与调用数据在同一视图中可观测。

### 2.3 可迁移的共性设计原则

1. **模型目录即门户**：模型元数据（描述、能力、上下文、路由、价格）必须来自后端真实配置，前端只做呈现与筛选，不内置模型清单。
2. **体验与部署分离**：轻量对话体验走直接模型路由（Playground），正式流量走推理服务（Endpoint / InferenceService），二者通过 `?model=` 衔接。
3. **分层导航**：按「模型中心 / 训练与推理 / 数据与资产 / 开发工具 / 访问治理 / 系统管理」做任务域分组，而非平铺所有页面。
4. **状态可见**：Provider 是否配置密钥、模型是否可路由、推理服务副本 / 端点 / 生命周期、调用量 / 延迟 / 成功率 / Token 成本需要在界面直接可查。
5. **浅色云控制台视觉**：白色侧栏 + 品牌渐变强调色 + 卡片阴影 + 统一圆角与留白，降低旧版深色侧栏带来的割裂感。

---

## 3. 本轮迁移前的差距识别

| 域 | 问题 | 影响 |
|---|---|---|
| 后端模型契约 | `provider.ModelInfo` 只有 alias / capabilities / contextWindow / providers，缺少中文描述、路由摘要与价格 | 模型广场和体验中心只能显示裸模型 ID，无法呈现能力、路由和费用 |
| 后端权限 | `/api/v1/llm/models` 与 `/llm/providers` 仅允许 `gateway:view` / `inference:view`；`/quickstart` 仅允许 `quickstart:view` | 只拥有 `playground:view` 或 `dashboard:view` 的用户进入模型广场/工作台时会被 403，页面首屏 Promise.all 整体失败 |
| 导航结构 | 侧栏为旧式深色样式，菜单项平铺，未按 MaaS 任务域分组 | 用户无法快速定位模型体验、部署和治理入口 |
| 工作台 | 仅 4 张统计卡 + 两个裸表格 | 缺少快捷入口、模型推荐、快速上手引导，不符合云控制台首页信息组织 |
| 体验中心 | 单表单 textarea + 单个输出框，无多轮上下文、无参数面板、无模型列表 | 无法体现「模型体验/对比」能力，也无法展示延迟、Token 与成本元数据 |
| 模型广场 | 无独立页面 | 模型能力、路由和价格没有集中展示入口 |
| 推理服务 | 只有发布/回滚两个按钮，未消费 `?model=`，缺少扩缩容、删除与体验入口 | 无法从模型广场顺畅进入部署流程，生命周期管理不完整 |
| 调用与用量 | 模型快照表格列使用 `model` 字段，但后端 `InferenceModelSnapshot` 只有 `alias`；页头无标题，错误态/空态缺失 | 表格模型列显示为空，且页面缺少可观测性视图的完整状态反馈 |
| 样式规范 | 部分页面内联 style 与散落 px/颜色 | 未完全遵守 Token 体系，重复样式块触发质量门禁 |

---

## 4. 迁移实施明细

### 4.1 后端：模型目录元数据与权限

1. `internal/config/config.go`
   - `ModelConfig` 新增 `Description string`（yaml/json `description`），让网关配置可直接描述模型用途。
2. `internal/provider/registry.go`
   - 新增 `ModelRouteInfo`：`provider` / `providerType` / `upstreamModel` / `weight` / `canary` / `local` / `price`（不含密钥与内网地址）。
   - `ModelInfo` 新增 `Description` 与 `Routes []ModelRouteInfo`。
   - `Lookup` 为 `local`（含 `local_vllm` 绑定）与云路由填充 `Routes` 摘要与描述；禁用/缺密钥 Provider 不进入可用路由。
3. `configs/config.yml`
   - 为 `qwen-7b`、`mock-model`、`qwen2.5-0.5b-instruct`、`qwen-plus` 补充中文 `description`。
4. `internal/auth/route_permissions.go`
   - `/api/v1/llm/models`：新增 `playground:view`、`dashboard:view`（保留 `gateway:view`、`inference:view`）。
   - `/api/v1/llm/providers`：新增 `playground:view`。
   - `/api/v1/quickstart`：新增 `dashboard:view`，保证工作台首屏在 `dashboard:view` 权限下可完整加载。
5. `internal/provider/provider_test.go`
   - 补充断言：`Description` 透传、`Routes` 包含 local + bailian 两条可用路由、本地路由 `Local=true` / `ProviderType=local_vllm`、灰度与价格字段正确。

### 4.2 前端：契约、API、菜单与路由

- `web/src/shared/types/index.ts`：新增强类型 `LLMPrice`、`LLMModelRoute`、`LLMModel`、`LLMProvider`，字段与 Go JSON tag 一一对应（含 `local` 布尔标记）。
- `web/src/shared/api/endpoints.ts`：新增 `apiGet.llmModels()`、`apiGet.llmProviders()`、`apiPost.scaleInference()`、`apiPost.updateInference()`、`apiDel.deleteInference()`。
- `web/src/shared/api/endpoints.test.ts`：新增模型目录、体验请求、推理扩缩容/更新/删除路径与 body 断言。
- `web/src/shared/auth/permission.ts`：`MENU` 重组为 工作台 / 快速上手 / 模型中心 / 训练与推理 / 数据与资产 / 开发工具 / 访问治理 / 系统管理；保留 `compute` 分组 key 与原有顺序以兼容既有权限测试。
- `web/src/router/index.ts`：注册 `/model-market`（meta permission `playground:view`），标题统一为「工作台 / 体验中心 / 调用与用量」等 MaaS 语义。
- `web/src/shared/components/StatCards.vue`：扩展 `hint` / `tone`（blue / violet / green / amber）/ `icon` 可选字段，保持对旧调用方向后兼容。
- `web/src/styles/global.css`：新增 MaaS 视觉 Token（品牌渐变、Hero 渐变与光晕、卡片阴影、聊天气泡、价格/状态色、浅色侧栏系列等），并抽取共享 `.maas-hero` / `.maas-hero-title` 等类，消除页面间重复样式块。

### 4.3 布局与导航重构

- `web/src/layouts/AppNav.vue`：浅色侧栏；品牌渐变标识；分组标题；选中态使用左侧指示条 + 浅底 + 边框；折叠态图标导航；底部状态说明卡；保留键盘焦点、`aria-current`、移动端关闭按钮。
- `web/src/layouts/MainLayout.vue`：顶栏半透明毛玻璃背景、浅色折叠按钮、展开态底部留白避免折叠按钮与侧栏 footer 重叠。
- `web/src/layouts/MobileNavDrawer.vue`：继续复用 `AppNav`，自动获得新视觉与分组。

### 4.4 页面重构

#### （1）模型广场 `web/src/views/ModelMarketView.vue`（新增）

- 真实并行调用 `apiGet.llmModels()` + `apiGet.llmProviders()`。
- Hero 区统计：模型总数、可路由模型、支持本地部署、已配置 Provider（由真实数据聚合）。
- Provider 状态条：展示配置类型中文名、是否已配置密钥、已禁用状态、模型绑定数、超时。
- 能力筛选 + 搜索 + 加载骨架屏（6 张卡）；错误提示带重试；空目录与筛选无结果分别给出空态引导。
- 模型卡片：描述、能力标签、本地可部署/灰度路由标记、上下文窗口、最低输入/输出价格、路由通道、在线体验（`/playground?model=`）、部署服务（`/inference?model=`）。
- `?model` 参数通过路由 query 传递，按钮在无路由 / 不支持本地部署时禁用并说明。

#### （2）体验中心 `web/src/views/PlaygroundView.vue`（重写）

- 三栏 MaaS 布局：左侧模型列表（搜索、能力标签、加载/错误/空态），中间多轮对话，右侧推理参数与模型/调用元数据。
- 数据源为 `apiGet.llmModels()`，仅展示有可用路由的模型；支持 `route.query.model` 预选并在切换模型时同步 query。
- 多轮对话最多携带最近 20 条上下文；支持 `systemPrompt`、`temperature`（0–2，步长 0.1）、`maxTokens`。
- 真实调用 `apiPost.playground({ model, messages, temperature, maxTokens })`；发送中状态、错误保留输入并可直接重试、成功后展示 provider / 延迟 / prompt+completion tokens / 成本。
- 助手消息基于 `splitCodeSegments` 分段渲染文本与代码块，代码块带语言头与一键复制；整段回答也支持复制。
- 空对话引导、无权限（`playground:use`）提示条、无可用路由时禁用发送，完整覆盖 Loading / Empty / Error / Success 四态。

#### （3）工作台 `web/src/views/DashboardView.vue`（重写）

- 并行拉取 `tasks(5)`、`trainings(5)`、`stats()`、`inferenceServices(10)`、`llmModels()`、`quickstart()`；任一步失败由全局错误条 + 重试兜底。
- 渐变 Hero 欢迎区（按当前时段问候 + 用户名）、权限感知快捷操作（模型广场 / 体验中心 / 推理服务 / 训练作业）。
- 增强版 `StatCards`：任务总数、运行中任务、推理服务、可用模型，每张卡带真实聚合的 hint 与图标/色调。
- 「模型广场精选」来自真实模型目录，点击进入对应模型体验；「快速上手」直接渲染后端 `/quickstart` 步骤；最近任务 / 最近训练列表包含时间、状态标签与空态引导按钮。
- 首屏加载骨架、错误重试、各模块空态完整覆盖，无任何 mock 数据。

#### （4）推理服务 `web/src/views/InferenceView.vue`（重写）

- 继续复用 `ListPage` 与 `FormModal`，工具栏增加模型广场入口与权限提示。
- `before-table` 插入 `StatCards`：服务总数、运行就绪数、期望副本总数、可体验模型数。
- 创建弹窗模型名改为 `a-select`（来自 `/llm/models`，支持搜索），并消费 `/inference?model=...` 自动打开弹窗预填模型、随后清理 query。
- 行内操作：体验（跳转 Playground）、发布、回滚、扩缩容（独立弹窗，调用 `scaleInference`）、删除（`inference:admin` 控制，高危二次确认），全部带防重复 loading 与刷新。
- 权限控制：查看需 `inference:view`（路由守卫），写操作需 `inference:write`，删除需 `inference:admin`。

#### （5）调用与用量 `web/src/views/GatewayView.vue`（重写）

- 统一页面标题与副标题；错误态带重试。
- 修复既有缺陷：`InferenceModelSnapshot` 以 `alias` 为标识而非 `model`，原表格列 `model` 与 `row-key="model"` 错位；现统一归一化为 `model` 并保留 `alias`。删除不存在的 `p95LatencyMs` / `inflight` 列，改为展示真实存在的上下文窗口与输入/输出单价。
- 四张统计卡：请求总数、平均延迟、成功率、Token 总量，均带 hint 与真实数据聚合。
- 模型流量快照与用量流水表格均带加载态、空态引导（含刷新按钮）；成本格式化为最多 6 位小数；移除内联样式。

---

## 5. 修复问题与审计结论

### 5.1 本轮修复的具体问题

1. 模型目录无描述/路由/价格导致前端无法呈现 MaaS 模型卡片 → 后端契约扩展 + 配置补齐 + 测试断言。
2. 仅 `playground:view` / `dashboard:view` 用户访问 `/llm/models`、`/llm/providers`、`/quickstart` 会 403 → 路由权限映射补齐。
3. 工作台调用 `quickstart` 时若用户无 `quickstart:view` 会导致首屏整体失败 → 路由权限补充 `dashboard:view`。
4. Gateway 页面模型列字段错位（`alias` vs `model`）与展示不存在字段 → 归一化映射并修正列定义。
5. Inference 页面缺少扩缩容/删除/模型预填与体验闭环 → 重写并接入全部真实端点。
6. 侧栏深色风格割裂、折叠按钮与底部说明卡重叠 → 浅色侧栏重构 + 底部留白。
7. 工作台与模型广场 21 行重复 Hero 样式触发 `duplicate_scan.py` 失败 → 抽取 `.maas-*` 共享全局类，重复块降至 0（Web 端）。
8. 测试与契约：新增端点路径测试、Provider 元数据测试，防止后续接口漂移。

### 5.2 自我迭代审计（去玩具化四项检查）

- **[CHECK-1] 静态残留**：`PASS`。新增/重写页面无硬编码模型/列表/指标 mock，无 `setInterval` 假进度、无埋点 `TODO`；唯一出现 `mock` 字样的位置是 Provider 类型中文标签映射（`mock → Mock`）。
- **[CHECK-2] 类型与状态**：`PASS`。新增代码无 `any`；`ModelMarketView`、`PlaygroundView`、`DashboardView`、`InferenceView`、`GatewayView` 均覆盖 Loading / Empty / Error / Success 四态，写操作具备防重复 loading、二次确认与成功后刷新。
- **[CHECK-3] 流式与生命周期**：`PASS`。本轮 Playground 使用后端现有非流式 `/inference/playground` 接口，不持有 SSE 连接；项目既有 `useSSEStream` 在组件卸载时通过 `onUnmounted` 释放连接，相关 6 项测试持续通过。
- **[CHECK-4] 架构与规范**：`PASS`。列表页复用 `ListPage` + `FormModal` + `useCrud`/`useFormModal`，统计区复用增强版 `StatCards`，数据状态复用 `useAsyncData`；新增/重构文件无硬编码色值与字号，全部引用 `var(--mcp-*)` / `var(--font-size-*)` / `var(--space-*)`；`duplicate_scan.py --area all --min-lines 14 --fail-above 2` 通过（Web 端 0 个重复块，Go 端 2 个存量块 ≤ 阈值 2）。

---

## 6. 本轮变更文件清单

### 后端（5 个）

| 文件 | 变更 |
|---|---|
| `internal/config/config.go` | `ModelConfig.Description` |
| `internal/provider/registry.go` | `ModelRouteInfo`、`ModelInfo.Description/Routes`、`Lookup` 填充路由摘要 |
| `internal/provider/provider_test.go` | 补充描述与路由元数据断言 |
| `internal/auth/route_permissions.go` | 模型目录/Provider/快速上手路由权限补齐 |
| `configs/config.yml` | 4 个模型补充中文描述 |

### 前端（17 个）

| 文件 | 变更 |
|---|---|
| `web/src/shared/types/index.ts` | LLM 模型/Provider/路由/价格强类型 |
| `web/src/shared/api/endpoints.ts` | 模型目录与推理扩缩容/更新/删除端点 |
| `web/src/shared/api/endpoints.test.ts` | 新增端点契约测试 |
| `web/src/shared/auth/permission.ts` | MaaS 化菜单分组 |
| `web/src/router/index.ts` | 新增 `/model-market`，统一标题 |
| `web/src/shared/components/StatCards.vue` | 支持 hint/tone/icon |
| `web/src/styles/global.css` | 设计 Token 扩展 + 共享 Hero 样式 |
| `web/src/layouts/AppNav.vue` | 浅色侧栏现代云控制台重构 |
| `web/src/layouts/MainLayout.vue` | 顶栏玻璃质感、折叠按钮、底部留白 |
| `web/src/views/ModelMarketView.vue` | 新增模型广场 |
| `web/src/views/PlaygroundView.vue` | 重写体验中心 |
| `web/src/views/DashboardView.vue` | 重写工作台 |
| `web/src/views/InferenceView.vue` | 重写推理服务（含扩缩容/删除/预填/体验） |
| `web/src/views/GatewayView.vue` | 重写调用与用量并修复快照字段缺陷 |
| `web/src/layouts/MobileNavDrawer.vue` | 无需改动，复用新版 AppNav 自动生效 |
| `web/src/shared/api/endpoints.test.ts` | 已列于上方 |
| 其它 | 无新增第三方依赖 |

> 说明：本轮仅修改上述文件；此前多轮全局审计 / 故障排查的未提交改动保持原样，未执行任何 `git reset` / `git checkout`。

---

## 7. 最终验证结果

执行环境：WSL Ubuntu 24.04，Go `/usr/local/go/bin/go`，Node v24.18.1（`/home/<deploy-user>/goproject/src/base`）。

| 校验项 | 命令 | 结果 |
|---|---|---|
| Go 格式 | `gofmt -l`（4 个修改文件） | 无输出，clean |
| Go 静态检查 | `go vet ./cmd/... ./internal/... ./tests/...` | 通过（无告警） |
| Go 全量测试 | `go test ./cmd/... ./internal/... ./tests/...` | 全部通过（`internal/auth` / `handler` / `logic` / `provider` / `tests` / `tests/integration` 均 ok；无 `TEST_PG_DSN` 时集成测试按设计跳过） |
| OpenAPI 一致性 | `go run ./cmd/openapi-gen -check` | `docs/openapi.yaml is up to date` |
| 架构依赖门禁 | `python3 scripts/architecture/check_architecture.py` | `架构依赖检查通过：web 9 层，Go 33 个包依赖方向无违规` |
| 重复代码门禁 | `python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2` | 通过（web 0 个重复块；go 2 个存量块 ≤ 阈值 2） |
| 前端类型检查 | `npm run type-check`（`vue-tsc --noEmit`） | 通过，零 TS 错误 |
| 前端单元测试 | `npx vitest run` | 19 个测试文件、89 项测试全部通过 |
| 前端生产构建 | `npm run build`（`vue-tsc -b && vite build`） | 成功，3352 模块，产物输出 `web/dist`（供 Go `go:embed`） |

已知限制：

- 本地 WSL 未安装 gcc，`go test -race` 未在本地执行（沿用上一轮说明）。
- `vite build` 提示 CodeMirror 相关 chunk 超过 500 kB 的既有体积警告，不影响构建；后续可通过更细粒度的动态导入或 manualChunks 优化。
- 未启动真实浏览器做视觉回归截图；本轮 UI 验证以类型检查、单测、构建与静态规范审计为准。

---

## 8. 后续 MaaS 化路线图（未包含在本轮范围）

1. **体验中心流式输出**：后端补充 `/api/v1/inference/playground/stream`（SSE / chunked）并在前端用 `useSSEStream` 接入首 Token 延迟、逐段渲染与中断。
2. **模型详情页**：路由 `/model-market/:id`，展示模型卡、定价表、接入示例（curl / OpenAI SDK）、配额与调用数据。
3. **模型评测中心**：复用现有 `/inference/evaluations` 端点，新增评测集管理、对比报告与指标可视化。
4. **批量推理中心**：对接现有 batch 接口，提供批量任务提交、进度与结果导出页面。
5. **推理服务观测增强**：单服务详情抽屉（副本/端点/就绪数/扩缩容历史/血缘），接入现有 lineage 端点。
6. **多租户与配额视图**：项目配额、限流、费用趋势图，对齐百炼「费用用量」与方舟「限流/PTU」视图。
7. **真实浏览器端到端测试**：补 Playwright 冒烟测试覆盖模型广场 → 体验中心 → 部署 → 用量主链路。

---

## 9. 参考来源

- 阿里云百炼产品介绍：https://help.aliyun.com/zh/dashscope/product-overview/product-introduction
- 阿里云百炼基础概念：https://help.aliyun.com/zh/model-studio/basic-concepts
- 阿里云百炼功能页：https://www.aliyun.com/product/bailian/features
- 阿里云百炼控制台导航调整说明：https://help.aliyun.com/zh/model-studio/console-navigation-changes
- 火山方舟推理与训练文档：https://docs.volcengine.com/docs/ark/inference-and-training?lang=zh
- 火山方舟部署概览：https://docs.volcengine.com/docs/ark/deployment-overview?lang=zh&redirect=1
- 火山方舟产品概览：https://ark.volcengine.com/ark/region:cn-beijing/docs/product-overview