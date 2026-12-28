# 阿里云百炼模型广场对标调试报告

> 日期：2026-12-28  
> 视角：模型平台产品经理 + 源码级逐项调试  
> 项目：`mini-ml-platform`（Go + go-zero 后端 / Vue 3.5 + Ant Design Vue 4.2 前端）  
> 仓库：`/home/<deploy-user>/goproject/src/base`  
> 任务性质：只读源码调试，**本轮未修改任何代码、未执行构建或提交**  
> 证据边界：百炼侧依据公开产品能力与既有调研 `docs/project-audit/MAAS_RESEARCH_AND_MIGRATION_2026-12-28.md`、`BAILIAN_GAP_MAP_2026-12-28.md`；本项目侧全部结论以当前工作区源码为准，精确到 `文件:行号`。

---

## 1. 执行摘要

**核心结论：模型广场的“展示骨架”已经成型（卡片、详情、在线体验、SSE 流式都有），但距离百炼模型广场的产品闭环仍缺三块关键拼图：统一可信的模型目录、模型对比、目录层版本管理。** 5 项核心能力中，0 项完全对齐、3 项部分对齐（模型卡片 / 模型筛选 / 在线试用）、2 项缺失（模型对比 / 版本管理）。

| 能力项 | 当前状态 | 已有基础 | 关键差距 | 最高优先级 |
| --- | --- | --- | --- | --- |
| 1. 模型卡片 | 部分对齐 | 卡片展示 ID/描述/能力标签/上下文/价格/路由/本地与灰度徽标；详情页有规格、路由表、curl 示例 | 缺厂商/模态/最大输出/限流 QPS/版本/变更日志；价格取最小值可跨路由拼接；币种前后端不一致；动态部署模型与本地可用性口径不统一 | **P0** |
| 2. 模型筛选 | 部分对齐 | 前端关键词搜索 + 能力单选 chip | 无厂商/价格/上下文/模态筛选与排序；筛选不持久化到 URL；无服务端查询参数；能力标签非标准枚举 | **P1** |
| 3. 模型对比 | 缺失 | 仅单模型卡片/详情；MLflow 版本对比 API 与本地模型资产消融对比是相邻但无关能力 | 模型广场无多模型并排对比（价格/延迟/能力/上下文）；无对比 API；运行指标未接入目录；已有版本对比 API 的 tokens/cost 字段恒为零 | **P1** |
| 4. 版本管理 | 缺失（目录层） | 本地服务 `InferenceService.ModelVersion`、网关 YAML `weight/canary`、MLflow 模型注册表后端 API、本地 `ModelVersion` 模型资产表 | 模型目录无版本号/变更日志/版本切换/回滚；四处版本信息割裂；MLflow 版本管理与 stage 后端能力前端不可达；`ModelVersionsView` 是“模型资产”不是模型广场版本 | **P1** |
| 5. 在线试用 | 部分对齐（完成度最高） | 模型选择联动后端目录、`?model=` 深链、SSE 流式、停止/重试、TTFT/耗时/tokens/成本、temperature/maxTokens/systemPrompt | 缺 `top_p` 等采样参数；请求校验仅查 model/messages 非空；maxTokens 固定 32768 不按模型上下文/最大输出约束；模型列表仅按 id/描述搜索 | **P1** |

**优先级口径：**
- **P0**：数据正确性/误导性缺陷，改动小且应立即修复（不一定会阻塞全站可用，但会让用户看到错误信息）。
- **P1**：百炼模型广场核心能力缺口或核心体验不完整，应在下一迭代完成 MVP。
- **P2**：重要增强/可扩展性/治理项，排在 P0/P1 之后。
- **P3**：长期能力或锦上添花。

**本次调试确认的 Top 缺陷（按严重度）：**
1. **P0｜价格聚合串路 + 币种不一致**：市场卡片分别取所有云路由的最低价拼成一组价格，可能输入价来自 Provider A、输出价来自 Provider B；后端 `TotalCost` 注释为 USD，前端三处统一用 `¥` 展示。
2. **P1｜模型目录双轨与本地路由“假可用”**：`/api/v1/llm/models` 只读 YAML 目录，`/v1/models` 另合并动态 InferenceService；`Lookup` 只要 YAML 存在 `local` 绑定就判定 `hasLocal` 并生成路由，实际请求时才检查 Running/Endpoint，导致模型广场/Playground 可点但发送报 `inference service not ready`。
3. **P1｜目录字段缺 6 类关键信息**：无厂商、无模态/模型类型、无最大输出、无限流 QPS、无版本与变更日志、无统一币种字段，无法支撑百炼式卡片/筛选/对比。
4. **P1｜模型对比与目录版本管理基本空白**：市场无对比功能；目录无版本管理；MLflow 版本/阶段接口虽在后端存在，但前端无封装、无页面入口。
5. **P1｜已有 `CompareVersions` 返回恒零字段**：响应类型定义了 promptTokens/completionTokens/requestCount/totalCost（`types.go:842-859`），但 `modellogic.go:41-71` 从未赋值，一旦前端接入会展示错误数据。
6. **P1｜Playground 缺 `top_p` 且校验过松**：请求结构体与网关 payload 均无 `top_p`；temperature/maxTokens/role/content 基本不校验，上游 400 直接透出；maxTokens 不受模型上下文限制。

---

## 2. 调试范围与源码基线

| 层 | 关键文件 | 核查结论概要 |
| --- | --- | --- |
| 配置 | `internal/config/config.go`、`configs/config.yml` | `ModelConfig` 仅 alias/description/capabilities/contextWindow/bindings；无版本/厂商/最大输出/QPS/币种；示例配置仅 chat/completion/reasoning |
| Provider 目录 | `internal/provider/registry.go` | `Price` 无币种；`Route` 含 modelVersion/weight/canary/serviceId，但 `ModelRouteInfo`/`ModelInfo` 未暴露版本与健康状态；`Lookup` 本地绑定无条件生成路由；`ProviderInfo.configured` 只是凭据可用+未禁用 |
| 网关与 Playground | `internal/gateway/gateway.go`、`playground_stream.go`、`internal/logic/playgroundlogic.go` | `/v1/models` 合并本地服务与 YAML 目录，但 `/api/v1/llm/models` 未合并；Playground 请求只转发 model/messages/stream/temperature/max_tokens；校验只查 model/messages 非空 |
| 逻辑与 API | `internal/logic/governance_logic.go`、`modellogic.go`、`traininglogic.go`、`internal/handler/business_routes.go`、`governancehandler.go`、`traininghandler.go`、`modelcomparehandler.go` | 模型目录 API 仅 list/providers；无 `GET /llm/models/:id`；无模型对比 API；MLflow 注册表版本/阶段/对比 API 后端已存在但 `CompareVersions` 数据不完整 |
| 前端 | `web/src/views/ModelMarketView.vue`、`ModelDetailView.vue`、`PlaygroundView.vue`、`ModelVersionsView.vue`、`web/src/shared/api/endpoints.ts`、`web/src/shared/types/index.ts` | 市场仅搜索+能力单选；详情无版本区、靠全量列表客户端查找；Playground 缺 `top_p`；`ModelVersionsView` 是本地模型资产页；MLflow 接口无前端封装 |
| 测试 | `internal/provider/provider_test.go`、`internal/gateway/gateway_test.go`、`playground_stream_test.go`、`web/src/shared/utils/playgroundStream.test.ts` | 后端只覆盖基础目录/流式；无模型广场/详情/Playground 组件测试；无模型对比/版本对比测试；无价格币种/筛选/参数校验测试 |

---

## 3. 逐项调试矩阵（7 列）

### 3.1 模型卡片

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 卡片元数据完整性 | 卡片展示名称/厂商/能力类型（文本生成、多模态、Embedding、图像等）/上下文窗口/最大输出/价格/限流 QPS，支持按能力快速识别 | `ModelInfo` 返回 id(alias)、description、capabilities、contextWindow、providers、hasLocal、routes（provider/providerType/upstreamModel/weight/canary/local/price）；市场卡片展示名称/描述/能力标签/上下文/调用价格/路由通道/本地与灰度徽标；详情页展示规格、路由表、curl 示例 | 缺厂商、displayName、modality/modelType、maxOutput、限流 QPS、版本号、releaseNotes、模型文档/示例；`capabilities` 为自由字符串，非标准能力枚举；示例配置仅 `chat/completion/reasoning`；模型级限流配置缺失（现有为 API Key RPM/TPM/TokenBudget 与网关并发，不在卡片上）；卡片无真实健康/最近延迟信息 | `internal/config/config.go:138-145`；`internal/provider/registry.go:51-71`；`configs/config.yml:103-169`；`web/src/views/ModelMarketView.vue:222-268`；`web/src/views/ModelDetailView.vue:304-325`；`web/src/shared/types/index.ts:194-231` | 扩展 `ModelConfig`/`ModelInfo`/`ModelRouteInfo`/`LLMModel`：`vendor`、`displayName`、`modality`、`maxOutput`、`rateLimitQPS`（或 `maxConcurrency`+`rpm`/`tpm`）、`version`、`releaseNotes`、`currency`、`cachedPrice`、`health/lastProbeAt`；YAML 字段全部可选、设默认值兼容旧配置；后端加载时校验/归一化 capability；卡片与详情页展示新增字段，缺省显示“未声明” | **P1** |
| 价格透明与币种一致性 | 标价清晰透明：统一币种与单位（每百万 tokens），区分输入/输出/缓存价，卡片/详情/试用估算口径一致 | `Price` 只有三个数值字段，注释“美元/元由部署方统一定义”，无币种字段；`PlaygroundResp.TotalCost` 注释 USD；市场 `pricingInfo` 在所有云路由中分别取最小输入价与最小输出价并拼成 `¥x / ¥y 每百万 tokens`；详情页按路由展示但 `formatPrice` 固定 `¥`；Playground 成本固定 `¥`；缓存价字段未展示 | (1) `minIn`/`minOut` 可来自不同 provider，卡片展示的价格对可能不存在于任一真实路由；(2) 后端 USD 与前端 CNY 口径冲突，成本估算误导用户；(3) 无 cached 价格、无价格生效时间/来源说明；(4) 缺测试覆盖 | `internal/provider/registry.go:13-18`；`internal/types/types.go:641-650`；`web/src/views/ModelMarketView.vue:91-99`；`web/src/views/ModelDetailView.vue:46-49,313-323`；`web/src/views/PlaygroundView.vue:98-101,560,573`；`web/src/shared/types/index.ts:194-198` | 后端 `Price`/`PlaygroundResp` 增加必填 `currency`（按路由配置，兼容百炼/方舟 CNY 与 OpenAI USD，必要时再引入统一展示币种换算，禁止前端硬编码）；`pricingInfo` 改为按路由展示（同一路由的输入/输出成对展示，或展示“起价”并标注 provider）并显示缓存价；前端 `formatCost(cost, currency)` 读取后端币种；同步更新 OpenAPI 与测试 | **P0** |
| 目录口径与本地服务可用性 | 统一模型目录；只有已就绪的服务才可在线体验/调用；运行状态、版本、规格与目录一致 | `/api/v1/llm/models` 仅返回 YAML `registry.ModelInfos()`；`/v1/models` 另行合并 `ListActiveInferenceServices` 与 YAML 目录，本地项返回 version/engine/phase/source=local，但 `contextWindow` 固定 0；`Lookup` 对 `provider=local/local_vllm` 的绑定无条件写入 `HasLocal=true` 并追加本地 route；真实请求 `resolveRoutes` 才检查 InferenceService 是否 Running 且 Endpoint 非空；市场 `canTry`、Playground `canTrySelected` 只判断 `routes.length > 0` | 训练/部署后的动态本地模型若未写入 YAML，模型广场/Playground 看不到；若 YAML 有 local 绑定但服务未运行，卡片显示可在线体验，发送后报 `inference service not ready`；`/v1/models` 与 `/api/v1/llm/models` 的规格/来源/版本不一致；Provider `configured` 实为 `usable && !Disabled`（凭据+开关），不是健康检查；详情页“已禁用/未配置密钥”状态分支因 Lookup 过滤而基本不可达 | `internal/handler/governancehandler.go:34-40`；`internal/logic/governance_logic.go:49-55`；`internal/gateway/gateway.go:127-130,170-239,437-480`；`internal/provider/registry.go:166-183,226-240`；`web/src/views/ModelMarketView.vue:65-71,106-108`；`web/src/views/PlaygroundView.vue:67,206-213`；`web/src/views/ModelDetailView.vue:57-92` | 新增统一 `ModelCatalogService`（或扩展 `Gateway.ModelCatalog`）：以 YAML 模型为基底，按 `modelName` 合并 active InferenceService，补充 `serviceId/phase/version/endpoint/engine/contextWindow`；本地 route 的 `ready` 由 `phase=Running && endpoint!="" && 最近探测健康` 决定，未就绪仅展示不启用体验/调用；`/api/v1/llm/models`、`/v1/models`、Playground 共用同一聚合结果，本地 `contextWindow` 取模型配置或服务规格；`ProviderInfo` 拆为 `credentialReady` 与 `healthStatus`+`lastCheckedAt`；更新前端按钮禁用逻辑与状态文案 | **P1** |
| 模型详情 API 与详情页规格 | 模型详情由独立数据接口提供，聚合规格、能力、价格、版本、可用性；详情页不依赖全量目录 | 无 `GET /api/v1/llm/models/:id`；详情页 `load()` 调用 `llmModels()+llmProviders()` 后在前端 `find(m => m.id === modelId)`；页面已有上下文、路由数、本地部署、能力、参考价格、路由表和 curl 示例，无最大输出/QPS/版本/变更日志/最近调用指标 | 详情页无独立接口，模型多时拉全量列表浪费带宽，深链刷新依赖列表；规格字段不完整；无版本与运行指标区块 | `internal/handler/business_routes.go:111-112`；`web/src/views/ModelDetailView.vue:107-115,304-325`；`web/src/shared/api/endpoints.ts:36-37` | 新增 `GET /api/v1/llm/models/:id`（聚合模型详情 + 路由状态 + 价格 + 版本 + 近 24h 指标），前端详情页改单接口加载；权限映射加入 `playground:view/gateway:view/models:view`；详情页增加厂商/最大输出/QPS/当前版本/变更日志区块 | **P2** |

### 3.2 模型筛选

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 多维筛选、排序与 URL 同步 | 按能力类型、厂商、价格、上下文窗口等筛选，支持搜索、排序，筛选状态可保留/分享 | 市场仅 `search`（匹配 id/description/capabilities）+ `activeCap` 单选 chip；`capabilityOptions` 由返回模型动态归集；无厂商/价格/上下文/模态筛选与排序/分页；无后端查询参数；前端 computed 内存过滤；Playground 模型列表仅按 id/description 搜索 | 不满足百炼多维筛选；能力依赖自由标签导致筛选项不稳定；模型多时全量加载+客户端过滤不可扩展；筛选不进 URL query，刷新/回退即丢失；无价格排序、上下文下限等选型常用能力 | `web/src/views/ModelMarketView.vue:27-63,175-196`；`web/src/views/PlaygroundView.vue:69-75,374-416`；`internal/handler/business_routes.go:112`；`internal/logic/governance_logic.go:49-55` | **P1 前端 MVP**：增加厂商下拉、能力多选/单选、上下文范围、价格区间、排序（上下文/价格/名称）、清空筛选；筛选状态同步 `route.query`；Playground 复用同一筛选组件。**P2 后端**：`GET /api/v1/llm/models?q=&vendor=&capability=&modality=&minContext=&maxInputPrice=&sort=&page=&pageSize=`，返回 `items`+`facets`；旧无参调用保持兼容（或新增 `/search` 端点） | **P1** |
| 能力标签标准化与数据校验 | 使用固定能力分类（文本生成/多模态/Embedding/图像等），卡片、筛选、对比、评测展示一致 | `ModelConfig.Capabilities` 为 `[]string` 无校验；`config.yml` 仅配置 chat/completion/reasoning；前端两处各自维护 `CAP_LABELS`（7 项，含 embedding/vision/code/tools）；`LLMModel.capabilities` 直接透传 | 拼写/大小写差异可导致筛选遗漏；未声明能力的模型无兜底分类；前端标签映射重复维护且随页面漂移；`embedding` 等能力没有对应的网关推理 API（目录可标注但需避免暗示可试用） | `internal/config/config.go:142`；`configs/config.yml:103-169`；`web/src/views/ModelMarketView.vue:30-50`；`web/src/views/PlaygroundView.vue:77-85`；`web/src/views/ModelDetailView.vue:23-25` | 定义后端 `internal/provider/capabilities.go` 常量集合与校验（加载时 warn+归一化，未知标签保留或标记 `unknown`）；新增 `modality` 字段表达“文本/多模态/Embedding/图像”大类；前端提取共享 `capabilities.ts` 映射；与百炼分类对齐，不支持的模态只展示、不显示“在线体验” | **P2** |

### 3.3 模型对比

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 模型广场多模型并排对比 | 模型广场支持多模型并排对比（价格/延迟/能力/上下文/限流），辅助选型并可直接跳转体验 | 模型广场无对比入口、勾选、对比页或 API，仅单模型卡片/详情/在线体验。相邻能力：`ModelVersionsView.vue` 的“消融对比”是本地模型资产消融组对比（`/model-versions/compare`）；MLflow 版本对比 API `GET /api/v1/models/:name/versions/compare` 后端存在但前端未接入 | 跨模型无法并排比较；缺对比 API 与运行指标聚合；卡片无勾选状态；无“最佳值高亮/差异说明”；无法把“对比结果”转化为体验/评测动作 | `web/src/views/ModelMarketView.vue:222-268`；`web/src/views/ModelVersionsView.vue:70-99,278-302`；`web/src/shared/api/endpoints.ts:36-47`；`internal/handler/business_routes.go:75-78` | 后端新增 `GET /api/v1/llm/models/compare?ids=a,b,c`（限制 3–4 个），返回静态字段（厂商/模态/上下文/最大输出/能力/按路由价格与币种/限流）与运行指标（近 24h/7d 请求数、错误率、P95 延迟、平均 TTFT/TPOT、tokens/成本）；前端卡片增加“加入对比”多选，底部对比栏打开 Drawer 或独立页，矩阵展示并高亮最优值，提供“去体验/查看详情/发起评测”；历史趋势后续接用量台账 | **P1** |
| 对比数据源与既有 `CompareVersions` 契约缺陷 | 对比数据完整、口径明确（价格、延迟、成功率、用量、成本） | `CompareVersions` 仅从 MLflow Run Metrics 读取 `avg_score`/`pass_rate`/`avg_latency_ms`；`ModelVersionCompareItem` 已定义 `promptTokens/completionTokens/requestCount/totalCost`，但代码从未赋值，响应恒为零值；`/api/v1/inference/stats` 后端返回每模型 `model/inflight/queueDepth/p95LatencyMs/avgTtftMs/avgTpotMs/requests/errors/tokens/lastRequestAt`，但前端 `InferenceModelSnapshot` 只声明 `alias/capabilities/contextWindow/price*/requests/errors/tokens`，缺延迟/在途/队列等字段 | 已有版本对比 API 输出“假零值”字段，前端一旦接入会展示 0 tokens/0 成本，误导版本决策；前后端 stats 契约漂移（TS 类型不完整），阻碍模型对比/监控复用；无按模型/版本聚合成本与 token 的逻辑 | `internal/logic/modellogic.go:24-72`；`internal/types/types.go:842-859`；`internal/ports/inference.go:111-123`；`internal/gateway/stats/stats.go:148-188`；`internal/logic/inferencelogic.go:482-493`；`web/src/shared/types/index.ts:522-532` | (a) `CompareVersions` 补齐：按 RunID/模型名聚合 `inference_request_logs` 的 tokens、requestCount、TotalCost（带 currency），或直接删除未实现字段并在 OpenAPI 标记废弃，禁止返回恒零，补单测；(b) 对齐 `InferenceModelSnapshot` 与 `ports.StatsSnapshot`（补 `model`、`inflight`、`queueDepth`、`p95LatencyMs`、`avgTtftMs`、`avgTpotMs`、`lastRequestAt`），并注明 stats 是网关进程内滑动窗口（重启清零）；(c) 模型对比接口复用 `/inference/stats` + 请求台账，合并静态指标与运行指标 | **P1** |

### 3.4 版本管理

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 模型目录版本号、变更日志与版本切换 | 模型有版本号与变更日志，支持版本切换、灰度与回滚，模型广场/详情可见当前版本 | `ModelConfig`/`ModelInfo` 无版本号/变更日志；本地 `Route.ModelVersion` 仅由 Running 本地服务带入（`/v1/models` 返回 version），`ModelRouteInfo` 不含 version；网关灰度靠 YAML binding `weight/canary`；MLflow 注册表后端有 register/list/versions/compare/stage/deploy 接口，但模型广场/详情未接入；本地 `ModelVersion` 是模型资产（权重/消融/实验），与模型目录无关联 | 模型目录层完全无版本管理；版本元数据分散在 YAML、InferenceService、MLflow、本地 ModelVersion 四处，无单一真相源；无变更日志/版本切换/回滚页面与 API；灰度切换只能改配置；本地 `ModelVersionsView`（路由 meta“模型版本”，菜单名“模型资产”）与百炼模型版本语义易混淆 | `internal/config/config.go:138-145`；`internal/provider/registry.go:20-37,51-71`；`internal/gateway/gateway.go:197-207,482-560`；`internal/handler/business_routes.go:73-78,125,133-138`；`internal/logic/traininglogic.go:451-509`；`web/src/router/index.ts:64`；`web/src/views/ModelVersionsView.vue:22-99`；`web/src/shared/api/endpoints.ts:42-47` | **MVP**：新增模型目录版本读模型与 API：`GET /api/v1/llm/models/:id/versions`（聚合 MLflow Registered Model 版本 + 本地 InferenceService 部署版本 + 当前网关绑定权重/canary，返回 version、runId、stage、changelog、deployedServices、active、createdAt）；`POST /api/v1/llm/models/:id/versions/:version/promote`（切换 active 绑定权重/灰度比例，校验模型存在、版本已注册、服务 Running，写审计）与 `POST .../rollback`；`ModelInfo` 增 `currentVersion/releaseNotes/updatedAt`；模型详情页新增“版本记录”区块，管理端提供切换/回滚按钮（`models:admin`）；YAML 先加可选 `version/releaseNotes` 过渡。DB 化（`model_catalog_version` 表）放 P2 | **P1** |
| MLflow 版本能力前端接入与版本对比修复 | 在控制台内查看版本历史、对比版本指标、调整阶段并部署 | 后端已有 `POST /api/v1/models/register`、`GET /api/v1/models`、`GET /api/v1/models/:name/versions`、`GET .../versions/compare`、`POST .../versions/:version/stage`、`POST .../versions/:version/deploy`（对应权限 `models:write/view/admin`）；`web/src/shared/api/endpoints.ts` 未封装这些接口；`ModelVersionsView.vue` 仅有本地 `/model-versions` 资产列表/消融组对比/导出/归档；详情页无版本 Tab；`CompareVersions` 的 tokens/cost 未填充（见 3.3） | “后端有能力、前端不可达”；MLflow 的模型注册与版本阶段流转对产品用户不可见；与百炼“同一控制台完成版本管理”差距大；版本对比指标不完整 | `internal/handler/business_routes.go:73-78,125`；`internal/handler/traininghandler.go:232-300`；`internal/handler/modelcomparehandler.go:15-32`；`internal/logic/modellogic.go:24-72`；`internal/auth/route_permissions.go:53-58`；`web/src/shared/api/endpoints.ts:36-47`；`web/src/views/ModelVersionsView.vue:22-99` | 在 `endpoints.ts` 增加 MLflow 封装：`registeredModels()`、`modelVersions(name)`、`compareModelVersions(name, v1, v2)`、`transitionModelStage(name, version, stage)`、`deployModelVersion(name, version)`；模型详情页新增“版本/部署”Tab，或在 `/model-versions` 增加“注册表版本”页签并与本地资产分隔；按钮按权限显隐并记录审计；接入前先修复 `CompareVersions` 数据字段（3.3 P1）并补 handler/logic 测试 | **P2** |

### 3.5 在线试用

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 采样参数完整性（`top_p` 等） | Playground 支持 temperature、top_p、max_tokens 等参数调节并透传到推理 | `PlaygroundReq` 只有 Model/Messages/Temperature/MaxTokens；`PlaygroundStream` payload 只写 model/messages/stream/temperature/max_tokens；`PlaygroundCall` 同样只转发这些字段；前端参数区只有 temperature（0–2 slider）、maxTokens（1–32768）、systemPrompt；`endpoints.ts` 的 `playground()` 也只有 temperature/maxTokens | 缺 `top_p`（百炼 5 项核心明确要求），也缺 `top_k`/`presence_penalty`/`frequency_penalty`/`stop`/`seed` 等常见采样参数；网关 `semcache` 缓存键已支持 `top_p`，但 Playground 无法发送，说明参数链路不完整 | `internal/types/types.go:626-638`；`internal/logic/playgroundlogic.go:11-40`；`internal/gateway/playground_stream.go:26-44`；`internal/gateway/gateway.go:1222-1310`；`internal/gateway/semcache/cache.go:16,51,71-76`；`web/src/views/PlaygroundView.vue:37-38,60-64,298-306,534-545`；`web/src/shared/api/endpoints.ts:106` | `PlaygroundReq` 增 `*float64 topP`（JSON `top_p` 可选）；`PlaygroundCall`/`PlaygroundStream` 在非 nil 时写入 `payload["top_p"]`；前端参数区新增 top_p slider（0–1），发送 body 携带 `top_p`；随后按同样方式支持 `presence_penalty/frequency_penalty/stop/seed`（按 provider 兼容性透传）；补测试断言 payload 包含 top_p、semcache 键区分不同 top_p | **P1** |
| 参数校验与上下文/输出上限 | 请求进入推理前校验参数范围、消息结构与上下文长度，超限给出明确错误，并限制 max_tokens 不超过模型输出上限 | `InferenceLogic.Playground/PlaygroundStream` 与 `Gateway.PlaygroundStream` 仅校验 `model` 非空与 `messages` 非空；不校验 temperature 范围、maxTokens 正数/上限、top_p、消息 role/content；前端发前只检查输入非空、权限 `playground:use`、模型已选、`canTrySelected`；maxTokens 固定上限 32768，不按模型 contextWindow/maxOutput 校验；上游 400（如 invalid temperature）直接作为错误消息透出 | 无效参数被送到上游才报错，浪费配额且不同 provider 错误文案不一致；max_tokens 可超过模型输出/上下文限制；API 调用方仍可绕过 UI 约束；缺 token 预估导致 prompt 超上下文窗口；role 非法/空 content 会触发上游 400 | `internal/logic/playgroundlogic.go:11-40`；`internal/gateway/playground_stream.go:26-44`；`internal/gateway/gateway.go:1222-1310`；`internal/gateway/playground_stream_test.go:168-199`；`web/src/views/PlaygroundView.vue:256-274,534-545` | 抽出共享校验函数（logic 层入口 + gateway 兜底，流式/非流式一致）：temperature ∈ [0,2]、top_p ∈ (0,1]、maxTokens ∈ [1, model.maxOutput 或 min(32768, contextWindow)]、messages 1..N 且 role ∈ {system,user,assistant,tool}、content 非空、粗略估算输入 tokens < contextWindow；非法返回统一 422/ErrInvalidRequest 文案并指明字段；前端同步校验并让 maxTokens 上限随所选模型 `maxOutput/contextWindow` 联动（模型字段缺失时显示“未声明”并给保守默认值如 4096）；补表驱动单测与前端组件测试 | **P1** |
| 多模型并排试用与模型选择增强 | 体验中心支持 1–3 个模型同屏对比输出、用量与成本，可保存/分享对话；模型可按能力筛选 | 已实现单模型完整链路：模型选择联动 `llmModels()`、过滤 routes>0、`?model=` 深链与监听、切换模型清空会话；SSE 流式、停止、重试、深度思考折叠、TTFT/耗时/tokens/成本/Provider 元数据展示。模型选择仅按 id/description 搜索，无能力筛选；无多模型并排、无会话保存/分享 | 模型选型时无法同屏对比回答；模型列表筛选弱；会话不可沉淀复用（百炼体验中心的核心增强项，但不影响当前单模型试用主链路） | `web/src/views/PlaygroundView.vue:69-75,206-241,459-486,566-575`；`web/src/shared/api/endpoints.ts:106` | **P2**：Playground 增加“添加对比模型（最多 3 个）”，同一 prompt 并行/分栏调用现有流式接口，展示各自输出/延迟/成本；增加会话本地草稿/分享链接（初期 localStorage 或 URL 编码）；复用模型筛选组件。**P3** 再做提示词模板与服务端会话历史 | **P2** |

---

## 4. 横向问题：契约、权限与测试

### 4.1 前后端契约漂移（修复时必须同步）
- `LLMModel` 仅声明 `id/description/capabilities/contextWindow/providers/hasLocal/routes`，缺新增的 `vendor/displayName/modality/maxOutput/rateLimitQPS/version/releaseNotes/currency` 等字段（`web/src/shared/types/index.ts:210-231`）。
- `LLMModelRoute` 缺 `serviceId/modelVersion/engine/ready` 等路由运行态字段（`web/src/shared/types/index.ts:200-208`）。
- `InferenceModelSnapshot` 未包含后端 `ports.StatsSnapshot` 的 `model/inflight/queueDepth/p95LatencyMs/avgTtftMs/avgTpotMs/lastRequestAt`（`web/src/shared/types/index.ts:522-532` vs `internal/ports/inference.go:111-123`）。
- `ModelVersionCompareItem` 的 `promptTokens/completionTokens/requestCount/totalCost` 有类型定义无赋值来源（`internal/types/types.go:842-859` vs `internal/logic/modellogic.go:41-71`）。
- `docs/openapi.yaml` 已有 `/api/v1/models/{name}/versions/compare` 等契约，新增 `llm/models/:id`、`llm/models/compare`、`llm/models/:id/versions` 后需一并更新，避免再次出现“文档有、前端无、字段不一致”。

### 4.2 权限与路由映射
- 现有模型目录读取 `GET /api/v1/llm/models` 映射给 `gateway:view/inference:view/playground:view/dashboard:view`（`internal/auth/route_permissions.go:78`）；模型广场/详情/体验中心路由页均要求 `playground:view`（`web/src/router/index.ts:55-56,63`）；本地模型资产页 `/model-versions` 要求 `models:view`（`web/src/router/index.ts:64`）；MLflow stage 流转要求 `models:admin`（`route_permissions.go:57`）。
- 新增接口建议：
  - 读：模型详情/对比/版本列表 → `gateway:view`、`playground:view`、`models:view`（按场景取并集）；
  - 写：版本注册/部署 `models:write`；版本 promote/rollback/stage `models:admin`；
  - 新路由需同步加入 `internal/auth/route_permissions.go`、`internal/swagger/catalog.go`、`docs/openapi.yaml`，并在前端按钮上按权限显隐，避免出现“鉴权 403 但页面无提示”或“有权限但无入口”。

### 4.3 测试覆盖与缺口
| 范围 | 已有测试 | 缺口（本轮未发现对应测试） |
| --- | --- | --- |
| Provider 目录 | `internal/provider/provider_test.go:15-100` 覆盖本地/云 Lookup、禁用 Provider 不健康、目录返回 | 本地绑定无 Running 服务时的 `Lookup/ModelInfos` 语义；价格/币种字段；新增元数据字段；能力枚举归一化 |
| 网关目录与 `/v1/models` | `internal/gateway/gateway_test.go:368-436` 覆盖 `/v1/models` 合并本地与云模型、`ModelCatalog` 数量、Evaluate 成本 | 字段级 JSON 契约（contextWindow/version/source）；本地动态服务未写入 YAML 时的模型广场一致性；`/api/v1/llm/models` 与 `/v1/models` 共用聚合；价格取最小值串路；详情接口 |
| Playground 流式 | `internal/gateway/playground_stream_test.go:62-199` 覆盖 delta/done/usage、首字节前 fallback、400 透传、messages 必填/未知模型 | temperature/top_p/maxTokens/role/content 校验；maxTokens/contextWindow 限额；`top_p` 透传 payload 断言；非流式同步校验；组件级前端测试 |
| 模型版本 | `internal/logic/modellogic.go` 的实现未见对应单测（本轮检索未发现 `CompareVersions`/stage transition 测试） | `CompareVersions` 的字段赋值（尤其是 tokens/cost）、版本不存在、MLflow 不可用；stage 流转校验；版本列表聚合；promote/rollback |
| 前端视图 | `web/src/shared/utils/playgroundStream.test.ts` 仅覆盖流式解析工具；`web/src/shared/api/endpoints.test.ts` 覆盖本地 model-versions 封装 | `ModelMarketView` 价格展示/筛选；`ModelDetailView` 规格与路由状态；`PlaygroundView` 参数校验与 payload；`ModelVersionsView` 与 MLflow 版本页签；无前端组件测试 |

---

## 5. 改造路线图

### P0（当前迭代立即修复）
1. **计价口径与币种统一**
   - `internal/provider/registry.go`：`Price` 增 `Currency string`（`json:"currency,omitempty"`）；配置 `ModelProviderBinding` 增 `Currency` 可选字段；默认从 provider 类型推断（bailian/volcengine_ark → CNY，openai_compatible → 需显式配置，避免猜错）。
   - `internal/types/types.go`：`PlaygroundResp` 增 `Currency string`；`TotalCost` 注释改为跟随路由币种，不再写死 USD。
   - 前端：`ModelMarketView.vue:91-99` 不再分别取 `minIn`/`minOut`，改为按路由成对展示（或取同一路由起价并标注 provider）；`ModelDetailView.vue:46-49,313-323`、`PlaygroundView.vue:98-101,560,573` 统一 `formatCost(value, currency)`。
   - 补测试：同模型多 provider 价格不同时，卡片不得拼出不存在的最低价；`currency` 字段序列化/前端格式化断言。

### P1（下一迭代 MVP，按依赖顺序）
1. **P1-1 统一模型目录与字段扩展**（依赖基础）
   - 扩展 `ModelConfig`/`ModelInfo`/`ModelRouteInfo`/`LLMModel` 字段：`vendor/displayName/modality/maxOutput/rateLimitQPS/currentVersion/releaseNotes/cachedPrice/currency`，并增加统一目录聚合（YAML + Running `InferenceService`）。
   - 新增/调整接口：`GET /api/v1/llm/models`（统一 DTO）、`GET /api/v1/llm/models/:id`；明确本地 route `ready` 语义；Provider 状态拆分 `credentialReady` 与 `healthStatus`。
   - 新增测试覆盖“YAML 有 local 绑定但服务未 Running 时不可体验”“动态部署模型出现在广场”“本地 contextWindow 不再为 0”。
2. **P1-2 筛选 MVP（前端 + 能力规范化）**
   - 市场与 Playground 复用同一筛选组件：关键词、厂商、能力、上下文范围、价格区间、排序、清空；同步 URL query；能力标签归一化校验。
   - 后端查询参数与分页作为同迭代可选项；若模型目录仍小规模（<100），可先做前端过滤 + 后端分页留到 P2，但 API 入参设计一次到位。
3. **P1-3 模型对比 MVP**
   - 新增 `GET /api/v1/llm/models/compare?ids=...`，静态字段 + `/api/v1/inference/stats` 运行指标（注意标注为进程内滑动窗口）；前端卡片多选（≤3 或 ≤4）+ 对比 Drawer/页面 + 最优值高亮 + 跳转动作。
   - 同步修复 `InferenceModelSnapshot` 类型漂移与 `CompareVersions` 零值字段。
4. **P1-4 版本管理 MVP**
   - 新增 `GET /api/v1/llm/models/:id/versions`、`POST .../:version/promote`、`POST .../rollback`；以 MLflow 现有注册表 + InferenceService 版本 + 网关 YAML 绑定为聚合数据源，先不新建 DB 表。
   - `ModelInfo` 增 `currentVersion/releaseNotes`；详情页新增“版本记录”区块；管理端接入版本对比/切换/回滚；`/model-versions` 页面命名明确为“模型资产”。
5. **P1-5 Playground 参数与校验**
   - 增加 `top_p` 全链路（types → logic → gateway payload → 前端 UI/endpoint）；再把 `presence_penalty/frequency_penalty/stop/seed` 作为可选参数按 provider 透传。
   - 统一校验函数覆盖 temperature/top_p/maxTokens/messages/role/content/上下文估算；前端 maxTokens 上限联动模型 `maxOutput/contextWindow`；补表驱动单测和前端组件测试。

### P2（重要增强）
- 服务端筛选分页与 `facets`；模型目录管理后台（DB `model_catalog`/`model_catalog_version` 表、价格/限流/上下架热更新、审计）。
- 模型版本对比接入完整指标（Run 指标 + 请求台账 tokens/成本），MLflow 版本/阶段/部署 API 全量前端化。
- Playground 多模型并排试用（1–3 个）、会话保存/分享、提示词模板。
- 版本灰度/审批/自动回滚；模型详情聚合历史 P95/P99/TTFT/错误率趋势；模型卡片健康度展示与最近探测时间。
- 模型文档/示例/评测报告聚合到详情页；模型能力分类与 `embedding`/`vision` 等 API 能力联动。

### P3（后续）
- 多模态/Embedding/图像模型试用面板；租户/项目级模型可见性与配额；模型弃用/下线生命周期；模型广场推荐与运营位；与评测门禁联动的版本发布审批流。

---

## 6. 验收标准与部署建议

### 6.1 建议实施顺序
1. **P0 价格/币种** → 2. **P1-1 目录聚合与契约扩展** → 3. **P1-5 Playground 参数/校验** → 4. **P1-3 模型对比**（依赖统一目录 + stats 类型） → 5. **P1-4 版本管理 MVP**（依赖目录 + MLflow 现有 API） → 6. **P1-2 筛选 MVP**（可与 1-5 并行，最终复用目录字段）。

### 6.2 兼容性与发布注意
- 本轮只读，**工作区无改动**；以下改动全部为增量式：
  - JSON/TS 字段只增不删；`/v1/models` 保持 OpenAI 兼容结构，新增字段可选；
  - YAML 新字段全部可选，旧配置可不改；`currency` 按 provider 推断 + 显式配置覆盖，避免把人民币/美元统一硬编码；
  - 新增 API 同步 `internal/auth/route_permissions.go`、`internal/swagger/catalog.go`、`docs/openapi.yaml`；版本切换/回滚接口写审计日志；
  - 若要新增 `model_catalog_version` 表，应在迁移目录追加下一编号迁移文件，禁止修改历史迁移；MVP 阶段优先复用 MLflow + inference_services + YAML，不引入 DB 迁移。
- 验证命令（WSL）：后端 `gofmt -w`、`go build ./...`、`go vet ./...`、`go test ./...`；前端 `npm test`、`npm run build`（涉及组件测试时运行对应 vitest 用例）。改动文件均需补对应单测/组件测试，测试通过后再交付。

### 6.3 P1 验收清单（DoD）
- [ ] 模型卡片/详情同时展示：厂商、模态/能力标签、上下文窗口、最大输出、按路由价格（含币种/单位）、缓存价、限流 QPS、当前版本；缺省字段显示“未声明”而非空白/错误。
- [ ] 动态部署的本地模型在模型广场可见；本地服务未 Running 时禁止“在线体验/调用”并提示原因；`/api/v1/llm/models` 与 `/v1/models` 对同一模型的规格字段一致。
- [ ] 模型筛选支持厂商/能力/上下文/价格/排序，筛选状态可刷新保留；能力标签经过枚举校验。
- [ ] 模型对比支持 ≥2 个模型并排，展示静态规格与运行指标（请求数/错误率/P95 延迟/平均 TTFT/TPOT/tokens/成本），可从对比页进入体验与详情。
- [ ] 模型详情可查看版本列表与变更日志；管理员可执行版本切换/回滚并产生审计记录；MLflow 版本列表/对比/阶段操作有前端入口且 `CompareVersions` 不再返回恒零字段。
- [ ] Playground 支持 `top_p` 调节并正确透传到 gateway payload；非法 temperature/top_p/maxTokens/messages 在入口返回明确校验错误；maxTokens 上限随模型配置联动；相关单测与前端测试通过。