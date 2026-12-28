# MaaS 竞品深度调研与迁移落地报告（2026-12-28 第二轮）

> 项目：Mini Compute Platform（Go + go-zero 后端 / Vue 3.5 + Vite 6 + TypeScript 5.9 + Ant Design Vue 4.2 + Pinia 3 前端）
> 仓库：`/home/<deploy-user>/goproject/src/base`（WSL Ubuntu），HEAD `e4ffe35`，工作区保留此前未提交改动，未执行 `git reset / checkout`
> 范围：阿里云百炼、火山方舟（火山引擎大模型服务平台）公开文档与产品页面深度调研；本轮前后端生产级能力迁移落地；自迭代质量审计与验证

---

## 1. 执行摘要

本轮在上一轮（模型目录元数据、模型广场、体验中心、推理服务生命周期、调用与用量改造）基础上，完成了三项实质性生产级补强：

| 方向 | 本轮落地内容 | 对标来源 | 状态 |
| --- | --- | --- | --- |
| 流式推理体验 | 新增 `POST /api/v1/inference/playground/stream`（SSE），前端体验中心改为真实逐 Token 流式输出，支持深度思考过程折叠、停止生成、首 Token 延迟 / 总延迟 / Token / 成本展示、流前 fallback 与流中错误事件 | 百炼 SSE（event:result/data/output.choices）、方舟 Chat API（stream=true、data:[DONE]、include_usage）、方舟 error.code 分类思想 | ✅ 已落地并测试 |
| 评测中心闭环 | 新增 `/evaluations` 模型评测页面，接入既有后端 `POST/GET /api/v1/inference/evaluations` 与 `GET /:id`；支持逐行 / JSON 样本解析、通过率 / 延迟门禁、运行中任务 3s 真实轮询、逐样本结果详情 | 百炼「模型评测」评测集 → 推理预测 → 标注 → 报告；方舟精调上线闭环中的评测验证环节 | ✅ 已落地并测试 |
| 模型详情页 | 新增 `/model-market/:id`，展示模型规格、路由与价格、关联 Provider 状态、OpenAI 兼容调用示例，并直达体验 / 评测 / 部署 | 百炼模型广场模型卡片 → 详情 → 体验/部署；方舟模型详情与接入点 | ✅ 已落地并测试 |
| 生产配置缺陷修复 | 修复 `viper.Unmarshal` 绕过 go-zero `rest.RestConf` 的 `json:",default=..."` 导致 `Timeout/Middlewares` 全零值的问题；显式启用请求超时（300s）、panic 恢复、最大连接数（10000）、8MB 请求体配置，SSE 路由使用 `rest.WithSSE()` 并清写超时 | 生产级网关治理基础项 | ✅ 已落地并测试 |
| 前端通用能力 | `useSSEStream` 支持 POST JSON body、自定义 headers、错误 envelope 解析；`useFormModal` 失败不再误关弹窗；新增 `parseEvalSamples`、`playgroundStream` 帧解析工具及单测 | 通用 Composables 路线图 | ✅ 已落地并测试 |

**全量验证结论**：Go `gofmt` / `go vet` / `go test -count=1 ./cmd/... ./internal/... ./tests/...` 通过；OpenAPI `openapi-gen -check` 一致；架构门禁（web 9 层 / Go 33 包）通过；重复扫描无新增重复块；前端 `vue-tsc --noEmit` 零错误；Vitest **21 个文件 / 101 项测试**全部通过；`vite build` 成功。

---

## 2. 调研方法与证据边界

- 证据来源：阿里云百炼官方帮助文档（help.aliyun.com/zh/model-studio）、阿里云百炼产品页、火山方舟官方文档（docs.volcengine.com/docs/ark）、火山方舟控制台文档页等公开页面。
- **边界说明**：百炼与方舟均为闭源商业平台，公开资料可确认的是**控制台功能模块、交互流程、API 协议、错误码、限流策略、SSE 流式语义与官方工程建议**；其内部代码实现细节不可见，本报告中的“架构与代码范式”是依据公开 API 契约与生产级 MaaS 通行工程实践所做的**工程化推导**，不冒充官方内部实现。
- 可复用的核心结论分为五类：功能点、架构设计方案、代码实现范式、UI/UX 标准、工程规范。

### 2.1 官方来源清单

**阿里云百炼**

- https://help.aliyun.com/zh/model-studio/
- https://help.aliyun.com/zh/model-studio/basic-concepts
- https://help.aliyun.com/zh/model-studio/regions
- https://help.aliyun.com/zh/model-studio/console-navigation-changes
- https://www.alibabacloud.com/help/en/model-studio/model-deployment-quick-start
- https://help.aliyun.com/zh/model-studio/create-deployment-api
- https://help.aliyun.com/zh/model-studio/error-code
- https://help.aliyun.com/zh/model-studio/rate-limit
- https://www.alibabacloud.com/help/zh/model-studio/stream
- https://help.aliyun.com/zh/dashscope/product-overview/product-introduction
- https://www.aliyun.com/product/bailian/features

**火山方舟（火山引擎）**

- https://docs.volcengine.com/docs/ark/inference-and-training?lang=zh
- https://docs.volcengine.com/docs/ark/deployment-overview?lang=zh&redirect=1
- https://ark.volcengine.com/ark/region:cn-beijing/docs/product-overview
- https://docs.volcengine.com/docs/ark/chat-api?lang=zh
- https://docs.volcengine.com/docs/ark/session-event-stream?lang=zh
- https://docs.volcengine.com/docs/ark/go-live-faq?lang=en
- https://ai.byteplus.com/ark/region:ap-southeast-1/docs/error-codes

---

## 3. 阿里云百炼深度调研

### 3.1 功能模块清单与交互流程

百炼定位为一站式大模型开发与应用平台，提供开箱即用模型（Qwen Max / Plus / Flash 及多模态、向量、领域模型）与 OpenAI 兼容 API。

| 模块 | 关键能力与交互流程 | 可复用点 |
| --- | --- | --- |
| 首页 / 工作台 | 使用流程引导、热门模型推荐、调用数据概况 | 平台首页聚合「快速上手 + 模型入口 + 用量概况」 |
| 模型广场 | 浏览模型能力、上下文、价格；进入体验 / 部署 | 模型卡片 → 详情 → 体验/部署/评测一键直达 |
| 体验中心 | 可选 1–3 个模型体验/对比；按文本/语音/视觉/全模态/向量模型分组 | 模型分组筛选、多模型对比（当前项目留作后续） |
| 模型调优 | SFT / CPT / DPO 等训练方式 | 训练任务 + 模型版本管理（既有能力对应） |
| 模型部署 | 预付费 / 后付费专属部署；通过部署 API 将模型发布为在线推理服务 | 推理服务创建、扩缩容、状态生命周期（既有能力对应） |
| 模型评测 | 评测集 → 推理预测 → 标注 → 报告 | 本轮新增前端评测中心，对接既有后端异步评测 |
| 应用组件 | 我的应用 / 应用广场 / 插件管理 | 应用与插件体系（当前项目未覆盖，后续路线图） |
| 控制台导航 | 新版顶部：模型 / 智能体 / TokenPlan / CLI / 文档；模型侧栏：模型广场、体验中心、训练及推理（模型推理、模型训练）、管理及费用（运维管理、资产中心、费用用量） | 侧栏按「模型中心 / 训练与推理 / 数据与资产 / 开发工具 / 访问治理」分组（上一轮已对齐） |

### 3.2 接口规范与流式协议（官方文档可见契约）

- **OpenAI 兼容调用**：模型服务通过兼容 OpenAI 的 HTTP API 暴露，支持 `messages` 多轮对话与 SSE 流式。
- **SSE 流式输出**：响应包含 `id`、`event:result`、`data` JSON；`data` 中含 `output.choices[].message.content`、`usage`、`request_id`。客户端按 SSE 帧解析并维护请求 ID、增量内容与最终 usage。
- **错误码体系**：401（鉴权失败）、403（无权限）、404（资源/模型不存在）、429（限流/配额）、400（参数错误）、5xx（服务端错误）分类明确。
  - 429 进一步区分 `Throttling.RateQuota`（RPS / RPM 频次限流）与 `Throttling.AllocationQuota` / `insufficient_quota`（TPM / 配额限流）。
- **限流策略**：按主账号维度合并 RAM 子账号、业务空间、API Key 的调用量；生成模型多采用同步动态限流（软限流，TPM / 并发随月消费档位调整）；超限请求通常约一分钟内自动恢复；异步模型超额进入排队。
- **工程启示**：网关必须区分「限流/配额（429）」「参数错误（4xx，不可盲目重试）」「上游故障（5xx，可熔断/降级）」，并将错误类型明确透传给前端，前端针对 429 给出降速/配额提示而不是笼统报错。

### 3.3 前端 UI / UX 与工程规范（公开页面可观察）

- 控制台采用浅色系、分组侧边导航、卡片化模型广场、三栏式体验中心（模型选择 / 对话区 / 参数与元数据）。
- 体验中心突出「即时可用」：模型列表 + 对话 + 参数面板同屏；模型广场信息密度高但以卡片分区降低认知负担。
- 平台将「模型 / 部署 / 训练 / 评测 / 调用与费用」形成闭环：每个模型条目都可继续操作到体验、部署或评测。

---

## 4. 火山方舟深度调研

### 4.1 功能模块清单与交互流程

| 模块 | 关键能力与交互流程 | 可复用点 |
| --- | --- | --- |
| 接入点（Endpoint） | 作为推理入口，区分预置 / 自定义接入点；在线推理含常规 / 低延迟 / 低优 | 模型广场 + 推理服务 + 调用配置统一模型入口 |
| 创建接入点 | 异步创建（`Scheduling → Running`）；支持 DryRun、限流、内容审核、数据投递、标签、PTU、灰度/智能路由 | 推理服务异步生命周期、发布/回滚/灰度（既有能力） |
| 模型单元 / 智能模型路由 / 批量推理 | 按性能/成本选择推理方式；批量离线任务 | 批量推理后端已存在，前端页面列为后续路线图 |
| 精调训练 | 精调训练、训练数据管理、模型仓库、上线形成闭环 | 训练作业 / 模型版本 / 推理部署闭环（既有能力） |
| 模型仓库与上线 | 精调产物入库后发布为接入点 | 模型版本 → 部署推理服务血缘（既有能力） |

### 4.2 Chat API 流式与 Session 事件流

- **Chat API 流式**：`stream=true` 时 SSE 逐块返回，以 `data: [DONE]` 结束；`stream_options` 控制是否输出 token 用量（`chunk_include_usage` / `include_usage`）。
- **Session 事件流**：文档明确 SSE 不支持断点自动续传；断线后可重新打开事件流，等待 `: ready` 后补查历史事件，再继续消费。
- **工程启示**：
  - LLM 推理流式请求是**非幂等 POST**，失败后不能像 GET 事件流一样自动重连并重放（会重复计费/重复生成）；「停止生成」必须立即 `AbortController.abort()` 释放连接。
  - 流开始前（尚未写出响应头）的错误可以 fallback 到备用路由；流开始后只能通过 SSE `error` 事件通知客户端并优雅收尾。
  - 前端需要区分「连接错误」「上游 429」「生成中断」，并提供停止 / 重试入口。

### 4.3 错误码：429 的双重语义

方舟将 429 明确拆分为两类：

1. **配额限流**：如 `ModelAccountRpmRateLimitExceeded`、`ModelAccountTpmRateLimitExceeded`、TPM/TPD 等——需要扩容 / 降速；
2. **突发流量保护**：如 `ServerOverloaded`、`RequestBurstTooFast` 等——需要控制请求斜率、排队与退避重试，扩容无效。

文档建议客户端按 `error.code` 区分并做退避。**工程启示**：网关错误映射不能把 429 一律当成同一种异常；本轮在流式端点将上游 429 映射为业务 `ErrRateLimited(429)` 并保留上游错误摘要，为后续按错误码细分配额限流 / 突发保护留出字段扩展点。

---

## 5. 竞品能力 → 本项目复用矩阵与差距

| 能力域 | 百炼 / 方舟做法 | 可复用范式 | 本项目现状（本轮后） |
| --- | --- | --- | --- |
| 模型目录 | 模型广场 + 详情 + 价格 + 分组筛选 | 卡片 + 详情页 + 一键操作 | ✅ 上轮模型广场；本轮补模型详情页 `/model-market/:id` |
| 流式体验 | SSE 增量输出、usage 统计、对比体验 | 逐帧解析、TTFT/TPOT、停止生成、错误事件 | ✅ 本轮 Playground SSE 全链路；多模型对比留待后续 |
| 模型评测 | 评测集 → 推理 → 报告 / 门禁 | 异步任务 + 状态轮询 + 逐样本明细 | ✅ 后端既有；本轮前端 `/evaluations` 完整接入 |
| 推理入口 / 部署 | 部署 API / 接入点异步生命周期 | 异步状态机、发布/回滚/灰度 | ✅ 上轮已完成前端推理服务生命周期 |
| 错误治理 | 401/403/404/429/5xx 分类，429 细分 | envelope 错误码 + 明确 HTTP 状态 + 可重试判断 | ✅ 本轮流式端点映射 422/404/429/503；既有全局错误码保持 |
| 限流与熔断 | 动态软限流、突发保护、退避 | 熔断器 + 路由 fallback + 客户端退避 | ✅ 网关既有熔断/fallback；本轮流式复用并增强非重试 4xx 立即终止 |
| 调用观测 | usage + request_id + 请求台账 | Prometheus 指标 + 模型在途数 + 成本估算 | ✅ 本轮流式写入 `llm_requests_total / llm_ttft_seconds / llm_tpot_seconds / llm_tokens_total / llm_provider_* / llm_cost_total` 及模型在途数 |
| 平台治理配置 | 请求超时 / 中间件 / 连接保护 | go-zero RestConf 默认值显式化 | ✅ 本轮 `applyRestDefaults` 修复 viper 绕过默认值 |
| 批量推理前端 | 批量推理任务管理 | 列表 + 提交 + 状态 | ⏳ 后端 API 已有，前端页面列为后续路线图 |
| 应用 / 插件 | 百炼应用组件、方舟应用 | 插件化应用管理 | ⏳ 当前项目未覆盖，不属于本轮核心 |

---

## 6. 迁移方案设计（前端 / 后端）

### 6.1 后端：Playground SSE 流式端点

**分层与调用链**：`routes.go (RoleTable + RolePermissions + rest.WithSSE)` → `handler/playgroundhandler.go` → `logic/playgroundlogic.go` → `svc.GatewayClient.PlaygroundStream` → `gateway/playground_stream.go` → `provider`（百炼 / 方舟 / OpenAI 兼容 / 本地 vLLM / Mock）。

**事件协议**（统一由平台封装，前端无需感知上游差异）：

| SSE 事件 | data JSON | 说明 |
| --- | --- | --- |
| `event: delta` | `{"content":"…","reasoning":"…","model":"…","provider":"…"}` | 增量正文与深度思考内容（`reasoning_content` 兼容） |
| `event: done` | `PlaygroundResp`（`content/model/provider/latencyMs/ttftMs/promptTokens/completionTokens/totalCost`） | 流正常结束，含首 Token 延迟与 usage 对账 |
| `event: error` | `{"message":"…","model":"…","provider":"…"}` | 流开始后的上游错误 / 中断（HTTP 200 已写出，不再写 JSON envelope） |

**关键设计**：
1. **流前错误走标准 envelope**：模型不存在 404、参数错误 422、上游 429 → 429、上游不可用 / 未就绪 → 503；尚未写 SSE 响应头前可安全返回 JSON。
2. **流前 fallback**：按路由顺序尝试 `resolveRoutes`；熔断器 `Allow`、失败记录 `RecordFailure`、成功 `RecordSuccess`；上游 5xx / 429 / 超时可降级到下一路由；**非重试 4xx（400/401/403/404）立即终止**，避免无意义轮询全部 Provider。
3. **响应头**：`Content-Type: text/event-stream; charset=utf-8`、`Cache-Control: no-cache, no-transform`、`Connection: keep-alive`、`X-Accel-Buffering: no`、`X-Model`、`X-Provider`；`rest.WithSSE()` 清理写超时并确保长流不被全局超时截断。
4. **流中容错**：用 `bufio.Reader` 逐行读取上游 `data:`，解析 `choices[0].delta.content / reasoning_content` 与 `usage`；上游 `error` 字段或读取中断写 `event: error`；客户端断开（写失败或请求 ctx 取消）状态记 499 并立即停止读取、释放上游连接。
5. **观测与计费**：流结束统一计算 TTFT、TPOT、prompt/completion/cached tokens 与成本 `computeCost`；写入 `g.stats.Finish`（刷新模型在途数）、`metrics.ObserveInferenceRequest`、`metrics.ObserveInferenceProvider`。
6. **错误摘要提取**：读取上游错误响应前 8KB，提取 OpenAI 兼容 `error.message`（截断 240 字符），不把整段 HTML 暴露给前端。
7. **网关窄接口同步**：`svc.GatewayClient` 新增 `PlaygroundStream(ctx, req, w)`，逻辑层依赖倒置不变。

### 6.2 后端：RestConf 默认值修复

**根因**：`internal/config/config.go` 内嵌 `rest.RestConf`，但通过 `viper.Unmarshal(&c)` 直接反序列化，绕过了 go-zero 的 `json:",default=..."` 标签默认值填充，导致：

- `RestConf.Timeout=0`、`Middlewares.Timeout=false`：无请求级超时；
- `Middlewares.Recover=false`：无 go-zero panic 恢复中间件；
- `Middlewares.MaxConns=false`、`MaxConns=0`：无连接数保护；
- `MaxBytes=0`、`CpuThreshold=0`。

**修复**：`applyRestDefaults(&c)` 在 `Load()` 解析 `addr` 后显式补齐：

- `Timeout=300000ms`、`MaxConns=10000`、`MaxBytes=8MB`（与 `handler.maxRequestBodyBytes` 对齐）、`CpuThreshold=900`；
- `Middlewares.Timeout=true`、`Middlewares.Recover=true`、`Middlewares.MaxConns=true`；
- 不启用 `Middlewares.MaxBytes`，避免与业务层 8MB / 批量推理 2MB 细分限制口径冲突；
- SSE 路由以 `server.AddRoutes([]rest.Route{r}, rest.WithSSE())` 注册，配合前端 `Accept: text/event-stream`，go-zero `TimeoutHandler` 自动跳过 SSE，不缓冲、不截断流式响应。

### 6.3 前端：通用层

- **`useSSEStream` 扩展**：新增 `method`（默认 GET）、`body`、`headers` 与 `open(url, newBody?)`；POST 时自动序列化 JSON 并带 `Content-Type: application/json`；非 2xx 响应支持读取 JSON envelope 的 `message`（如 `model is required`、429 限流说明）；保留 AbortController、指数退避重连（GET 默认 5 次）、`maxReconnect: 0`（LLM 非幂等流禁用自动重连）与 `onUnmounted(close)` 自动释放。
- **`useFormModal` 修复**：`withSubmit` 返回布尔值，提交失败时不再误关弹窗，保留用户输入并展示错误。
- **纯函数解析器**：
  - `parsePlaygroundDelta / parsePlaygroundDone / parsePlaygroundStreamError`：严格 JSON 帧解析，过滤非法数值/非对象帧，可单测；
  - `parseEvalSamples`：支持 JSON 数组与逐行 `输入 ||| 期望输出` 两种格式，校验必填 `input`、字段类型、64KB 单条上限、500 条上限，与后端 `CreateInferenceEvaluationReq.samples` 契约对齐。

### 6.4 前端：页面

- **体验中心 `/playground`**：切换为 `useSSEStream` POST 流式；助手气泡实时追加内容与思考过程（`<details>` 折叠，流式且正文为空时默认展开）；打字光标、流式状态提示、停止生成按钮；完成后展示 Provider、首 Token 延迟、总耗时、Token 用量、估算成本；`done` 帧全量 `content` 对账防止丢帧；失败回滚本轮用户/助手消息并恢复输入框，重试不会造成上下文重复；卸载时关闭连接并忽略迟到回调。
- **模型详情 `/model-market/:id`**：四态齐全（骨架屏 / 错误重试 / 未找到空态 / 成功）；展示模型规格、能力标签、逐路由价格与 Provider 状态（已就绪 / 未配置密钥 / 已禁用 / 本地推理服务）、灰度标记、关联 Provider（脱敏 baseUrl）、OpenAI 兼容 curl 示例与复制；操作直达体验、评测、部署。
- **模型评测 `/evaluations`**：使用 `StatCards`（任务总数 / 成功数 / 平均通过率 / 累计成本）+ `ListPage`（按模型筛选、刷新、空态引导）+ `FormModal` & `useFormModal`（模型自动补全、样本输入、Max Tokens / Temperature / 通过率门禁 / 延迟门禁）；列表渲染状态标签、通过率、平均得分、平均延迟、成本、质量门禁；运行中任务每 3s 静默刷新真实列表并在无进行中任务或卸载时清除定时器；详情弹窗展示评测元信息、失败/门禁原因、逐样本结果表（输入、期望、输出/错误、得分、延迟、Tokens、Provider）；只读用户（无 `gateway:write`）可查看但不可创建；创建成功后列表自动刷新。
- **模型广场 / 导航**：模型卡片新增「查看详情」入口；菜单新增「模型评测」（`gateway:view`，`AuditOutlined`）；路由守卫沿用既有权限校验；面包屑支持嵌套路由按首段匹配分组。

---

## 7. 本轮修改说明（文件清单 · 问题位置 · 修复方案 · 效果）

### 7.1 后端文件（15）

| 文件 | 问题 / 需求 | 修复方案 | 效果 |
| --- | --- | --- | --- |
| `internal/gateway/playground_stream.go`（新增） | Playground 仅非流式，无法对齐主流 MaaS SSE 体验 | 新增 `Gateway.PlaygroundStream`：流前 fallback、SSE delta/done/error、TTFT/TPOT/usage/成本、指标、客户端断开回收 | 真实流式推理完整闭环 |
| `internal/gateway/playground_stream_test.go`（新增） | 缺少流式回归测试 | 覆盖 delta/done 内容与 usage、流前 fallback、非重试 400 提前终止、参数/未知模型校验 | 新流式核心逻辑有自动化回归 |
| `internal/types/types.go` | `PlaygroundResp` 无首 Token 延迟字段 | 新增 `TTFTMs float64 json:"ttftMs,omitempty"` | 前端可展示 TTFT；非流式响应不受影响 |
| `internal/svc/gatewayclient.go` | 网关窄接口缺流式方法 | 新增 `PlaygroundStream(ctx, req, w http.ResponseWriter) error` | 保持 logic 依赖倒置 |
| `internal/logic/playgroundlogic.go` | 缺流式业务入口 | 新增 `InferenceLogic.PlaygroundStream` 参数校验并委托网关 | 分层职责清晰 |
| `internal/handler/playgroundhandler.go` | 新流式 handler 缺失；预流错误需正确分类 | 新增 `PlaygroundStreamHandler`；`writePlaygroundStreamError` 映射 422 / 404 / 429 / 503，默认记录日志并返回友好 503 | 对齐 429 与错误语义，避免误报 500 |
| `internal/handler/playgroundhandler_test.go`（新增） | 缺少 handler 契约测试 | 覆盖非法 JSON 422、网关缺失 503、5 类错误映射 | 防止错误码回归 |
| `internal/handler/business_routes.go` | 未注册流式路由 | 注册 `POST /api/v1/inference/playground/stream` | 路由生效 |
| `internal/handler/routes.go` | 未配置角色；SSE 路由需特殊注册 | RoleTable 增加 `{"submit"}`；对 stream 路由使用 `rest.WithSSE()` | RBAC 覆盖 + 长流不被超时/写超时截断 |
| `internal/auth/route_permissions.go` | 未配置动态权限码 | 增加 `{"playground:use"}` | 与既有 Playground 权限一致 |
| `internal/swagger/catalog.go` | OpenAPI 目录缺新接口 | 增加流式接口条目 | 契约文档与路由一致 |
| `internal/config/config.go` | go-zero RestConf 默认值因 viper 直反序列化全部丢失 | 新增 `applyRestDefaults` 显式补齐超时/连接/8MB/CPU 阈值与 timeout/recover/maxConns 中间件 | 消除无超时、无 panic 恢复的生产隐患 |
| `internal/config/rest_defaults_test.go`（新增） | 配置默认值无回归测试 | 验证默认值及显式配置不被覆盖 | 防默认值再次丢失 |
| `configs/config.yml` | 无超时配置说明 | 增加 `timeout` 注释说明（默认 300000ms，SSE 跳过） | 运维可发现可配置项 |
| `docs/openapi.yaml` | OpenAPI 文件需同步 | `go run ./cmd/openapi-gen` 重新生成，`-check` 通过 | 文档与代码一致 |

### 7.2 前端文件（20）

| 文件 | 问题 / 需求 | 修复方案 | 效果 |
| --- | --- | --- | --- |
| `web/src/shared/composables/useSSEStream.ts` (+test) | 仅支持 GET，无法承载 LLM 流式 POST；HTTP 错误只能得到 `SSE HTTP xxx` | 支持 method/body/headers、`open(url, body?)`、envelope message 解析；新增 POST 流与 400 envelope 测试 | 通用 SSE 能力可复用于 LLM 流式 |
| `web/src/shared/composables/useFormModal.ts` (+test) | 提交失败仍关闭弹窗导致输入丢失 | 检查 `withSubmit` 返回值，成功才关闭；新增失败保留弹窗/输入测试 | 修复表单体验缺陷 |
| `web/src/shared/types/index.ts` | 缺 `ttftMs` 与评测相关类型 | 新增 `ttftMs?`、`InferenceEvalSampleReq`、`CreateInferenceEvaluationReq`、`InferenceEvaluationResp`、`InferenceEvalItem/Gate/Summary` | 与 Go DTO 严格对齐，无 `any` |
| `web/src/shared/api/endpoints.ts` (+test) | 缺评测 API | 新增 `apiGet.evaluations`、`apiGet.evaluation`、`apiPost.createEvaluation`；单测覆盖路径/编码/body | 评测前端接入真实接口 |
| `web/src/shared/auth/permission.ts` (+test) | 缺模型评测菜单权限 | 新增「模型评测」`gateway:view` 菜单并更新权限测试 | 菜单/路由/守卫一致 |
| `web/src/layouts/AppNav.vue` | 新图标未映射 | 引入并注册 `AuditOutlined` | 菜单图标正常渲染 |
| `web/src/router/index.ts` | 缺详情页与评测路由 | 注册 `/model-market/:id`（`playground:view`）、`/evaluations`（`gateway:view`） | 页面可达且受权限守卫保护 |
| `web/src/shared/components/Breadcrumb.vue` | 嵌套路由无法匹配分组面包屑 | 按路径首段匹配 MENU 子项 | 详情页/评测页面包屑显示正确 |
| `web/src/shared/utils/playgroundStream.ts` (+test) | 流帧解析无独立可测单元 | 新增 delta/done/error 纯函数解析器及测试 | 核心解析逻辑覆盖，容错损坏帧 |
| `web/src/shared/utils/evalSamples.ts` (+test) | 样本输入格式解析无独立可测单元 | 新增 JSON/逐行样本解析与边界校验（空、类型、64KB、500 条）及测试 | 前后端样本契约一致，错误前置提示 |
| `web/src/views/PlaygroundView.vue` | 一次性等待非流式响应，无停止生成、无 TTFT、无思考过程展示 | 接入 POST SSE：增量渲染、思考过程折叠、打字光标、停止生成、流式元信息、错误回滚恢复输入、卸载保护 | 对齐百炼/方舟流式体验 |
| `web/src/views/ModelDetailView.vue`（新增） | 模型卡片无详情页 | 新增四态模型详情页（规格、路由价格、Provider 状态、调用示例、操作入口） | 补齐模型广场 → 详情 → 体验/评测/部署链路 |
| `web/src/views/EvaluationsView.vue`（新增） | 后端评测能力前端不可见 | 新增评测中心页面：统计卡、列表、筛选、创建弹窗、真实轮询、详情弹层与逐样本结果表 | 补齐模型评测闭环 |
| `web/src/views/ModelMarketView.vue` | 卡片仅体验/部署 | 新增「查看详情」操作与 `goDetail` | 详情页入口可达 |
| `web/src/shared/api/endpoints.test.ts` | 新端点未覆盖 | 扩展断言评测端点 URL/method/body | 防契约漂移 |
| `web/src/shared/composables/useSSEStream.test.ts` | 新能力未覆盖 | 新增 POST body/headers 与 400 envelope 测试 | 8 项 SSE 测试全通过 |
| `web/src/shared/composables/useFormModal.test.ts` | 失败路径未覆盖 | 新增失败保留弹窗测试 | 4 项测试通过 |
| `web/src/shared/auth/permission.test.ts` | 新菜单未覆盖 | 增加 evaluations 权限断言 | 防菜单越权/漏配 |

> 注：前端文件计数按「实现 + 测试」合并列出，实际工作区新增/修改文件以第 9 节清单为准。

### 7.3 消除的静态 / 玩具代码点明细

| 代码点 | 原状 | 处理 | 结果 |
| --- | --- | --- | --- |
| `PlaygroundView.vue` 推理链路 | 仅调用非流式 `apiPost.playground`，整段等待，无法逐字展示/中断 | 替换为真实 `POST /api/v1/inference/playground/stream` SSE，逐帧 delta/done/error 处理 | 非流式体验残留消除 |
| `PlaygroundView.vue` 失败重试 | 失败时把输入回填但已 push 的 user 消息仍在，重试会重复上下文（潜在上下文重复缺陷） | 失败时回滚本轮 user/assistant 消息并恢复输入 | 消除重复上下文逻辑漏洞 |
| `PlaygroundView.vue` 卸载清理 | 无流式连接清理路径 | `useSSEStream` onUnmounted 自动 abort + 组件 `disposed` 标记忽略迟到回调 | 消除连接/回调泄漏风险 |
| `playgroundhandler.go` 预流错误 | `WriteLogicError` 对上游错误统一 500 `playground stream failed` | 按 422/404/429/503 映射，未知错误日志 + 友好 503 | 消除错误码误报与敏感细节直出 |
| `config.go` RestConf | viper 反序列化导致 Timeout/Middlewares 全零值（无超时、无 recover、无连接保护） | `applyRestDefaults` 显式默认值 + SSE 路由 `WithSSE()` | 消除生产配置静默失效 |
| `useFormModal.ts` | `withSubmit` 失败后仍关闭弹窗 | 检查返回值再关闭 | 消除失败丢输入缺陷 |
| `EvaluationsView.vue` 定时器 | — | 仅当存在 `Running` 任务时启动 3s 轮询；无进行中任务立即 `clearInterval`，`onUnmounted` 兜底清理 | 非假定时器、无泄漏 |
| 新增 TS 代码 | — | 扫描 `\bany\b|TODO|FIXME|Math.random` 结果 CLEAN；无硬编码 mock 列表/指标/日志 | 符合 Anti-Toy 铁律 |
| 重复扫描 | 新增页面复用 `ListPage` / `StatCards` / `FormModal` / `useFormModal` | `duplicate_scan.py` 无新增重复块 | 架构一致 |

---

## 8. 自迭代闭环审计记录（Frontend Auditor）

### Round 1：后端流式端点 + 配置默认值 + 前端共享层与工具

- 完成后执行定向验证：`go test ./internal/gateway/... ./internal/config/... ./internal/logic/... ./internal/handler/... ./internal/auth/... ./internal/swagger/...` 全通过。
- 自审发现问题并进入 Round 2：
  1. 流式 handler 预流错误原沿用 `WriteLogicError` 会返回 500，未区分 422/404/429/503；
  2. `PlaygroundView` 失败重试未回滚已加入失败 user 消息，可能造成重试上下文重复；
  3. `PlaygroundView` 卸载时 onClose 回调可能写已卸载组件状态；
  4. `useFormModal` 提交失败仍关闭弹窗；
  5. 模板草稿里曾使用 TS 类型断言（已移除为纯函数参数类型约束）。

### Round 2：页面落地（Playground / ModelDetail / Evaluations）与共享层修复

- 修复上述 1–5 项：`writePlaygroundStreamError` 映射与单测、`finishStream` 回滚、`disposed` 守卫、`useFormModal` 成功才关闭、移除模板断言；新增 ModelDetailView / EvaluationsView / 示例工具与测试。
- 执行 `npm run type-check`、`npx vitest run`、`npm run build` 均通过。

### Round 3：全量门禁与最终验证（全部 PASS）

**工具链真实执行结果**：

| 校验项 | 命令 | 结果 |
| --- | --- | --- |
| Go 格式化 | `test -z "$(gofmt -l cmd internal tests)"` | `GOFMT_OK` |
| Go 静态检查 | `go vet ./cmd/... ./internal/... ./tests/...` | `VET_OK` |
| Go 全量测试（禁用缓存） | `go test -count=1 ./cmd/... ./internal/... ./tests/...` | 全部测试包 `ok`（auth/cache/config/gateway/grpcx/handler/k8s/limiter/logic/mapping/mlflow/model/ports/provider/ratelimit/store/swagger/util/webhook/worker/tests/integration） |
| OpenAPI 契约一致性 | `go run ./cmd/openapi-gen -check` | `docs/openapi.yaml is up to date` |
| 架构门禁 | `python3 scripts/architecture/check_architecture.py` | `架构依赖检查通过：web 9 层，Go 33 个包依赖方向无违规。` |
| 重复扫描 | `python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2` | 通过；web 无 >=14 行重复块；Go 仅保留既有 2 处重复块（阈值 fail-above 2，未超限） |
| 前端类型检查 | `npm run type-check`（`vue-tsc --noEmit`） | 零错误通过 |
| 前端单元测试 | `npx vitest run` | **21 个测试文件 / 101 项测试全部通过**（新增 playgroundStream 4、evalSamples 5、useSSEStream +2、useFormModal +1、endpoints 扩展、permission 扩展） |
| 前端生产构建 | `npm run build` | 成功（约 8.65s）；仅保留既有 CodeMirror 分包 >500kB 提示（codemirror 702.56kB，既有分包策略，不影响构建） |

**去玩具化红线检查**：

- **[CHECK-1] 静态残留：PASS**
  - 新增代码无硬编码列表/指标/日志 mock；无 `TODO/FIXME/Math.random`；
  - `setInterval` 仅存在于 `EvaluationsView` 的真实 `Running` 任务轮询，且退出条件/卸载清理完整；`useSSEStream` 的 `setTimeout` 仅用于 GET 流异常退避重连，LLM POST 流以 `maxReconnect: 0` 禁用重连。
- **[CHECK-2] 类型与状态：PASS**
  - 新增/修改 TS 文件 `\bany\b` 扫描 CLEAN；所有新 DTO 显式接口；
  - Playground（模型列表 + 对话流）、ModelDetail（骨架/错误/未找到/成功）、Evaluations（统计 + 列表四态 + 详情四态 + 空态引导按钮）四态齐全；写操作防重复提交：发送按钮 `sending` 禁用/切换为停止；创建评测 `confirmLoading=submitting`；创建成功后 `reload(50)` 自动刷新。
- **[CHECK-3] 流式与生命周期：PASS**
  - SSE 正确解析 `event/data` 帧（兼容多行 data/CRLF），POST body 流式请求携带 Bearer token；
  - `AbortController` 取消：`stopGeneration → finishStream → sse.close()` 立即 abort；`maxReconnect: 0` 避免非幂等推理自动重放；`useSSEStream` 内部 `onUnmounted(close)` + 组件 `disposed` 守卫双重释放；
  - 后端流式网关客户端断开时停止读取上游并 `finalResp.Body.Close()` / `finalCancel()` 回收上下文，状态 499 记入指标。
- **[CHECK-4] 架构与规范：PASS**
  - 复用了 `ListPage`（评测列表）、`StatCards`（评测统计）、`FormModal` + `useFormModal`（创建评测）、`useSSEStream`（体验中心流式）与 `useList`（评测列表状态机）；
  - 新样式全部引用 `--space-* / --font-size-* / --mcp-*` 设计 Token，无硬编码色值/字号/间距（仅组件 props 宽度如弹窗 720/960 属布局参数）；`provider.ModelInfo`/路由契约与后端对齐；OpenAPI、RBAC RoleTable、RoutePermissions、swagger catalog 同步更新。

---

## 9. 本轮变更文件总清单

**后端（15）**

- 新增：`internal/gateway/playground_stream.go`、`internal/gateway/playground_stream_test.go`、`internal/handler/playgroundhandler_test.go`、`internal/config/rest_defaults_test.go`
- 修改：`internal/types/types.go`、`internal/svc/gatewayclient.go`、`internal/logic/playgroundlogic.go`、`internal/handler/playgroundhandler.go`、`internal/handler/business_routes.go`、`internal/handler/routes.go`、`internal/auth/route_permissions.go`、`internal/swagger/catalog.go`、`internal/config/config.go`、`configs/config.yml`、`docs/openapi.yaml`

**前端（20）**

- 新增：`web/src/views/ModelDetailView.vue`、`web/src/views/EvaluationsView.vue`、`web/src/shared/utils/playgroundStream.ts`、`web/src/shared/utils/playgroundStream.test.ts`、`web/src/shared/utils/evalSamples.ts`、`web/src/shared/utils/evalSamples.test.ts`
- 修改：`web/src/shared/composables/useSSEStream.ts`、`web/src/shared/composables/useSSEStream.test.ts`、`web/src/shared/composables/useFormModal.ts`、`web/src/shared/composables/useFormModal.test.ts`、`web/src/shared/types/index.ts`、`web/src/shared/api/endpoints.ts`、`web/src/shared/api/endpoints.test.ts`、`web/src/shared/auth/permission.ts`、`web/src/shared/auth/permission.test.ts`、`web/src/layouts/AppNav.vue`、`web/src/router/index.ts`、`web/src/shared/components/Breadcrumb.vue`、`web/src/views/PlaygroundView.vue`、`web/src/views/ModelMarketView.vue`

**文档**

- 本报告：`docs/project-audit/MAAS_RESEARCH_AND_MIGRATION_2026-12-28.md`（会话交付副本：`MaaS竞品深度调研与迁移落地报告_2026-12-28.md`）

---

## 10. 已知边界与后续建议

1. **运行态 E2E 边界**：本地 WSL 未运行 PostgreSQL / Redis / 真实上游模型，本轮验证为单元测试、契约/架构门禁、前端构建与类型检查；发布前需在部署环境配置 `TEST_PG_DSN` 运行集成测试，并用 Playwright 走通登录 → 模型广场 → 详情 → 体验中心流式对话 → 评测创建与轮询。
2. **`go test -race`**：本地 WSL 无 gcc，`-race` 需在带 CGO 工具链的 CI/容器中补跑。
3. **上游真实 429 错误码细分**：当前流式端点已将上游 429 映射为业务 429 并保留上游错误摘要；后续可解析 `error.code`（如 `Throttling.RateQuota` / `ModelAccountTpmRateLimitExceeded` / `RequestBurstTooFast`）在 SSE `error` 事件中增加 `code/retryable` 字段，前端按类型提示「降速 / 扩容 / 退避」并做客户端退避（对齐方舟建议）。
4. **体验中心多模型对比**：百炼 1–3 模型并排对比尚未落地，可基于当前流式通道扩展多列对照布局与统一参数面板。
5. **批量推理前端**：后端 `/v1/chat/completions/batch`、`/v1/batch/:id` 已存在，前端页面列入下一轮。
6. **应用 / 插件市场**：百炼应用组件、方舟应用生态当前项目未覆盖，需按业务优先级评估。
7. **构建体积提示**：`codemirror` 独立分包 702kB 为既有警告，不影响本轮功能；如需消除可进一步懒加载 IDE 内部语言包。