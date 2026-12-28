# 应用编排层对标百炼应用编排调试报告

> 日期：2026-12-28  
> 视角：AI 应用编排工程师 + 源码级逐项调试  
> 项目：`mini-ml-platform`（Go + go-zero 后端 / Vue 3.5 + Ant Design Vue 4.2 前端）  
> 仓库：`/home/<deploy-user>/goproject/src/base`  
> 任务性质：只读源码核查与对标调试，**本轮未修改任何代码、未执行构建/测试、未连接运行环境**  
> 证据边界：百炼能力依据公开产品能力及仓库既有调研 `docs/project-audit/BAILIAN_GAP_MAP_2026-12-28.md`、`stage-b-optimization-plan.md`；本项目结论全部来自当前工作区源码，精确到 `文件:行号`。

---

## 1. 执行摘要

**核心结论：当前项目没有百炼式的“应用编排层”。** 4 项核心功能均为**缺失**：无 RAG 应用、无 Agent 应用、无 LLM 工作流引擎、无知识库/向量检索；项目中只有若干“相邻基础能力”可以被复用：

- **OpenAI 兼容网关协议透传**：`/v1/chat/completions` 把请求 JSON 解析为 `map[string]any` 后原样克隆转发，只替换 `model` 并注入 `stream_options`，因此 `tools`/`tool_choice`/`tool` 消息等字段在原始 API 层可透传到上游，上游返回也透传；但**没有工具注册、执行循环、会话存储，Playground 路径还会丢弃 `tools` 与 `tool_calls`**。
- **Playground 多轮对话**：前端在内存中维护最近 20 条消息发送给网关，支持单模型流式 SSE 对话；**无服务端会话/消息表、无持久化、无记忆摘要/长期记忆、无工具调用**。
- **AI 助手（IDE 代码辅助）**：支持 `complete/fix/generate/explain/chat/review/search`，其中 `search`/`webSearch` 调用 DuckDuckGo HTML 搜索并将前 5 条标题+摘要注入 system prompt、返回 `sources` 并编号引用；这是**联网检索增强（Web RAG-lite）**，不是本地知识库 RAG（无文档上传、解析、切片、Embedding、向量索引、重排序）。
- **训练任务依赖 DAG 与线性训练流水线**：`task.depends_on` 支持任务级依赖阻塞/唤醒与 `GET /api/v1/tasks/:id/dag` 查询；`training_pipeline` 是固定的 `data_prepare → train → evaluate → register` 四步顺序流水线。二者均**不是百炼式 LLM 节点工作流**（无 LLM 节点、条件分支、循环、并行汇聚、节点数据传递、画布编排）。
- **对象存储**：MinIO 仅用于训练数据准备/产物（`prepare_dataset.py`、训练产物），未产品化为知识库文档存储。

| 能力项 | 当前状态 | 已有相邻基础 | 关键差距 | 优先级 |
| --- | --- | --- | --- | --- |
| 0. 应用编排基础层（App 实体/发布/会话/版本/权限） | **缺失** | 网关 Chat/Stream、Playground、API Key/配额/用量 | 无 `application` 表/领域/路由/页面/权限；无 App 草稿/版本/发布 API；无服务端会话 | **P1**（建议最先补） |
| 1. RAG 应用 | **缺失** | AI 助手联网检索注入摘要 + `[n]` 引用；网关 Chat | 无“上传文档→解析→切片→向量化→检索→重排→生成回答”任一环节；无 Embedding/Rerank API；无 RAG 编排 | **P2**（前置 P1：Embedding/Rerank API） |
| 2. Agent 应用 | **缺失**（仅协议透传） | `/v1/chat/completions` 原始透传 `tools` 等字段；Playground 前端内存多轮 | 无工具注册/插件表、无 Schema 校验、无工具执行循环、无工具调用审计/SSRF 防护；Playground 丢弃 tools/tool_calls；无服务端会话与记忆 | **P2** |
| 3. 工作流 | **缺失**（仅有任务 DAG/线性训练流水线） | `task.depends_on` + CheckDeps/WakeDependents + `/tasks/:id/dag`；固定四步 `training_pipeline` | 无工作流定义/版本/节点/边/运行表；无 LLM/条件/循环/并行节点与节点数据传递；无画布编辑/调试 UI；任务 DAG 无环检测且无条件/循环/数据流语义 | **P2** |
| 4. 知识库 | **缺失** | MinIO 对象存储（训练用）；模型目录能力标签含 `embedding`/`tools` 文案 | 无知识库/文档/切片表；无 pgvector/Qdrant/Milvus；无文档上传/解析/切片策略/向量索引/混合检索/重排/权限/版本；无前端页面/菜单/权限码 | **P2** |

**最优先建议：**
1. **P1-0 应用基础 MVP**：新增 `application`/`app_session`/`app_message`/`app_version` 数据模型与 CRUD/发布/调试 API，前端“应用中心”，复用现有网关与配额/用量体系，先把“Prompt 应用 + 多轮会话”闭环跑通。
2. **P1-1 RAG/知识库共同前置**：新增 `/v1/embeddings` 与 `/v1/rerank`（或先 Embedding），补齐 Provider 适配、模型目录 `modality=embedding/rerank` 与计费；否则 RAG 与知识库无法开工。
3. **P2 按依赖推进**：知识库 ingestion + pgvector 混合检索 → RAG 应用（绑定 KB + 引用溯源）→ Agent runtime（工具注册 + 执行循环 + 会话记忆）→ 工作流引擎（DAG 定义/节点/运行/画布）。

---

## 2. 检查范围与源码基线

| 检查维度 | 检查位置 | 核查结果 |
| --- | --- | --- |
| 后端领域/逻辑 | `internal/model/`、`internal/logic/`、`internal/types/types.go` | 无 `application`/`knowledge`/`document`/`chunk`/`agent`/`workflow`/`tool` 模型；逻辑文件 40 个，仅 `aiassistlogic.go`/`ai_websearch.go`/`playgroundlogic.go`/`pipelinelogic.go`/`tasklogic.go` 与“应用/检索/流程”相邻 |
| API 路由 | `internal/handler/routes.go:253-325`、`internal/handler/business_routes.go`、`internal/swagger/catalog.go` | OpenAI 路由仅 `/v1/chat/completions`、`/v1/completions`、`/v1/models`、Triton `/v2/*`、批量推理；无 `/v1/embeddings`、`/v1/rerank`、`/api/v1/apps*`、`/api/v1/knowledge*`、`/api/v1/workflows*`；业务路由无应用编排分组 |
| 数据库迁移 | `migrations/001_init.sql`–`042_security_p0_multitenant.sql` | 全部 `CREATE TABLE` 列表无 `application`/`knowledge_base`/`knowledge_document`/`knowledge_chunk`/`agent_*`/`tool_*`/`workflow_*` 表；`002_extensions.sql:1-9` 实为 `task.priority`/`task.depends_on`，不含 `CREATE EXTENSION vector` |
| 向量/LLM 依赖 | `go.mod`、`internal/provider/`、`configs/config.yml:123-177` | `go.mod` 无 pgvector/Qdrant/Milvus/Weaviate/Chroma/LangChain 等依赖；`internal/provider/` 仅 `registry.go`/`breaker.go`/`mock.go`，无 Embedding/Rerank Provider 接口；默认模型仅 `chat/completion/reasoning` 能力配置 |
| 网关协议 | `internal/gateway/gateway.go`、`completions.go`、`playground_stream.go`、`semcache/cache.go` | Chat 原始请求用 `map[string]any` 透传，`tools` 等字段可到上游；Playground 仅 model/messages/temperature/maxTokens，SSE 解析只保留 content/reasoning；`semcache` 是 exact SHA256 缓存而非向量语义缓存 |
| 前端 | `web/src/router/index.ts:53-75`、`web/src/views/`（29 个视图文件）、`web/src/shared/api/endpoints.ts` | 无应用/知识库/Agent/工作流视图与路由/菜单；Playground 为单模型聊天（内存 messages，最多 20 条）；AiAssistView 为代码辅助单次调用；PipelinesView 仅列表+重试 |
| 权限体系 | `internal/auth/permissions.go:16-69`、`internal/auth/route_permissions.go` | 有 tasks/training/pipelines/inference/playground/models/experiments/IDE/projects/apikeys/audit/users/roles/clusters 权限；无 `apps:*`、`knowledge:*`、`agents:*`、`workflows:*` |
| 对象存储/外部 | `internal/worker/worker.go:371,626-627`、`training/prepare_dataset.py`、`deployments/` | MinIO 注入训练 Pod 用于数据集准备/产物；无知识库文档上传/解析用对象存储路径；compose/helm 无 Qdrant/Milvus 服务 |

---

## 3. 逐项调试报告（7 列矩阵）

> 状态口径：**已实现** = 端到端可用；**部分** = 有相邻底层能力但缺完整业务闭环；**缺失** = 无对应实体/API/页面/存储。  
> 列固定为：功能项 / 百炼行为 / 当前实现 / 差距 / 代码位置 / 修复方案 / 优先级。

### 3.1 应用编排基础层（总览）

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 0.1 应用实体与发布（Answer/App 中心） | 我的应用/应用广场：以 Prompt + 模型 + 参数 + 知识/工具编排应用，保存草稿、版本发布、独立 API/Web 访问与调试 | 无 `application` 领域/表/CRUD/发布 API；全仓库路由、迁移、权限、前端菜单均无应用入口；Playground 只是单模型调试页，不能保存/发布 | 没有应用容器承载 Prompt、模型配置、知识库/工具绑定；无法区分草稿/已发布版本；无应用独立调用入口与用量归属 | 路由清单 `internal/handler/business_routes.go`（无 `/apps`）；`internal/swagger/catalog.go:21-142`；`web/src/router/index.ts:53-75`；`web/src/views/` 无 App 视图；权限 `internal/auth/permissions.go:16-69` | 新增 `application` 表（id/name/project_id/type=prompt\|rag\|agent\|workflow/config JSONB/status=draft\|published/version/created_by/created_at/updated_at）及 `app_version` 快照表；新增 `/api/v1/apps` CRUD、`/api/v1/apps/:id/chat`（复用网关）、发布/回滚接口；新增 `apps:view/write/admin` 权限与菜单，前端新增“应用中心/应用编辑/调试聊天”页面；应用级用量关联 `app_id/project_id` 写 `inference_usage` | P1 |
| 0.2 应用运行时会话与多轮记忆 | 保存会话与消息历史，支持继续对话、会话列表、上下文窗口管理与记忆 | Playground 只在 Vue 组件内存 `messages` 保存当前页面会话，切换模型清空、刷新丢失；发送时取最近 20 条；`ChatMessage` 仅 `role+content` 字符串；AI 助手每次调用由客户端传可选 `history`（最多 12 条/32KB，仅 user/assistant） | 无服务端 `session`/`message` 存储与查询 API；无法跨端继续会话；无 token 预算裁剪/摘要记忆/长期记忆；无工具消息/多模态内容结构 | `web/src/views/PlaygroundView.vue:19-27,53,234-247,276-306,512`；`internal/types/types.go:627-638`；`internal/logic/aiassistlogic.go:13-19,207-232`；`internal/logic/playgroundlogic.go:11-40` | 新增 `app_session`（app_id/user/project/title/status/meta）与 `app_message`（session_id/role/content JSONB/token/cost/created_at）；会话 CRUD/历史查询 API；服务端保存消息并做滑动窗口/摘要；将 `Playground` 保存会话与消息；支持 `role=tool`、tool_calls/tool_call_id 与多模态 content parts（JSONB） | P1 |
| 0.3 应用级权限/多租户/审计/用量 | 应用作为独立资源，项目/空间隔离，绑定 API Key，配额与审计可查 | 现有权限与多租户覆盖任务/训练/推理/API Key/项目，但无应用相关权限；网关 API Key/usage 可按 `Project`、`APIKeyID` 归集，无 `app_id` 维度；AI 助手只有 `ai:view/use` | 无应用资源级 AC→RBAC 与项目隔离；无应用发布/调试审计；无应用维度用量/成本统计 | `internal/auth/permissions.go:16-69`；`internal/auth/route_permissions.go`；`internal/model/inference.go` 的 `InferenceRequestLog/Usage`（无 AppID）；`internal/logic/aiassistlogic.go:82-205` | 应用表带 `project_id` 并复用 `requireProjectAccess`；权限码 `apps:view/write/admin`；审计 `application.create/update/publish/delete/debug`；`inference_request_log`/`inference_usage` 增 `app_id`、`session_id`；应用绑定平台 API Key 或发布专属 Key，沿用网关配额/预算/限流 | P1/P2 |

### 3.2 RAG 应用

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 1.1 文档上传与解析切片 | 应用绑定知识库，上传 PDF/Markdown/HTML/TXT/Word 等文档，自动解析、按策略切片并保留元数据/页码 | 无任何文档上传 API/表单/数据表（`internal` 仅训练脚本参数含 `--upload`，非文档上传）；无解析器、切片器、文档状态机；MinIO 仅训练数据/产物使用 | 无“上传文档→解析→切片”链路；无切片策略（固定长度+重叠/标题层级/语义切片）、无文档版本/sha256/任务状态、无原文件存储路径 | `internal/worker/worker.go:371,626-627`（MinIO 仅训练）；`training/prepare_dataset.py`；`migrations/` 无 document/chunk 表；`internal/handler/business_routes.go` 无上传路由 | 新增 `knowledge_base`/`knowledge_document`/`knowledge_chunk` 表；MinIO 存原件，文档记录 format/sha256/size/status(Pending→Parsing→Indexing→Ready/Failed)/project_id；异步 ingestion worker：MIME/大小校验→解析文本（PDF/Word/MD/HTML/TXT）→切片（配置策略：chunk_size/overlap/标题/语义）→写 chunk；失败重试与幂等；上传/删除/重建索引 API 与 UI | P2（前置 P1：解析/存储基础） |
| 1.2 向量化（Embedding） | 调用 Embedding 模型向量化文档切片与用户问题，支持维度/批处理/成本计量 | 无 `/v1/embeddings` 路由；`internal/provider` 无 Embedding 接口；`configs/config.yml:123-169` 模型仅 `chat/completion/reasoning`；仅前端能力标签映射包含 `embedding: '向量'`（纯展示，无后端能力）；`semcache` 是 sha256 精确匹配不是向量计算 | 无 Embedding Provider 适配（百炼 DashScope/OpenAI/vLLM 等）、无模型目录 `embedding` 类型与上下文/价格、无批量 embedding、无 token 计费/缓存/限流 | `internal/handler/routes.go:265-325`；`internal/provider/registry.go:89-132`；`configs/config.yml:123-177`；`web/src/views/ModelMarketView.vue:34`、`PlaygroundView.vue:81`；`internal/gateway/gateway.go:386-418`（仅 chat URL） | 优先新增 `POST /v1/embeddings`（兼容 OpenAI input/encoding_format，支持批量与超长截断策略，复用鉴权/配额/成本/请求日志）；`provider` 增加 Embeddings 适配与模型能力 `embedding`；配置 Embedding 模型与维度；为 ingestion 提供内部批量调用与失败重试；补契约测试 | **P1（RAG/知识库共同前置）** |
| 1.3 检索、重排序与生成回答 | 检索策略可配（向量/关键词混合、TopK、阈值、MMR），经重排模型排序后拼接上下文生成回答并返回引用/页码 | 无检索器/重排器/上下文组装/引用返回；无 `/v1/rerank` 或 Rerank Provider；无检索评测。最接近能力是 AI 助手 `search`/`webSearch`：DuckDuckGo HTML 解析 Top5 摘要，注入 system prompt 要求 `[n]` 引用，返回 `AISource`；仅联网公开搜索，无用户文档与向量检索 | 无本地知识库检索与重排；无查询改写、混合检索（向量+FTS/BM25）、阈值过滤、去重/MMR、上下文 token 预算；无引用片段溯源与检索质量评测；联网搜索结果依赖第三方 HTML 结构且短摘要（≤400 rune） | `internal/logic/aiassistlogic.go:131-205,254-265`；`internal/logic/ai_websearch.go:17-20,33-97,132-145`；`internal/gateway/semcache/cache.go:14-18,43-111,134-141`；`internal/types/types.go:1244-1263` | 实现 `internal/knowledge` 检索服务：pgvector 向量检索 + PostgreSQL `tsvector` 关键词检索（RRF 融合）+ TopK/相似度阈值/MMR；可选调用 Rerank API（百炼/本地 bge-reranker）；按 token 预算组装带编号引用上下文；响应返回 `citations[{doc_id,chunk_id,title,page/offset,score}]`；补充检索日志/召回评测；AIAssist 的 WebSearch 可作为独立“联网检索工具”保留并复用 | P2 |
| 1.4 RAG 应用编排与引用展示 | 创建 RAG 应用：选模型、绑定知识库、配置检索参数/Prompt 模板、调试与发布，回答带引用 | 无应用实体/KB 绑定/检索编排/调试页面/发布 API；Playground 无知识库选择与文件上传；无引用卡片/溯源跳转 | 无法将“检索结果→Prompt→模型回答→引用展示”产品化；无应用级知识库权限/多 KB 选择/检索参数配置/评测 | `web/src/router/index.ts:53-75`；`web/src/views/PlaygroundView.vue:34-39,276-306`；`internal/handler/business_routes.go`；`internal/logic/playgroundlogic.go:11-40` | 在 App 模型中绑定 `knowledge_base_ids`/retrieval 参数（top_k、threshold、rerank、prompt template 支持 `{{context}}` 与变量）；`/apps/:id/chat`：query embedding→retrieve→rerank→组装 prompt→网关生成→返回 citations；前端 App 调试页展示知识库选择、引用片段卡片与跳转原文；建评测集与回归（引用准确率/召回率/人工抽检） | P2 |

### 3.3 Agent 应用

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 2.1 工具注册与插件管理 | 插件市场/自定义工具注册：声明名称、描述、JSON Schema、鉴权、超时/重试、可绑定到应用 | 无工具/插件表、注册 API、管理页面、权限与密钥管理；模型目录仅有 `tools` 能力标签文案（`ModelMarketView.vue:37`/`PlaygroundView.vue:84`），无任何后端工具实体 | 无工具定义/版本/启用状态/项目隔离；无 JSON Schema 校验与工具权限；无 HTTP Tool/内置工具（知识库检索、代码执行等）分类；无密钥托管/SSRF 允许列表 | `internal/model/`、`internal/logic/` 无 tool/plugin 文件；`internal/types/types.go` 无 Tool 定义；`web/src/views/` 无工具页；`internal/auth/permissions.go:16-69` | 新增 `tool_definition`（id/name/project_id/type=http\|function\|builtin_kb_search/description/input_schema JSONB/output_schema/config JSONB/secrets_ref/enabled/timeout/retry/allowed_domains/created_by）；`app_tool` 绑定表；CRUD/校验 API 与前端工具管理页；校验 JSON Schema；HTTP Tool 复用 `util.ValidateEndpointURL`/`NewSafeHTTPClient` 做 SSRF 防护；记录工具调用审计 | P2 |
| 2.2 Function Calling 工具执行循环 | 模型自主返回 `tool_calls` → 平台执行工具 → 结果以 `role=tool` 回填 → 继续推理直到最终回答，支持多工具并行与最大步数/超时保护 | **仅有协议透传**：`/v1/chat/completions` 将 body 解码为 `map[string]any`，`sendUpstream` 克隆后只改 `model`/补 `stream_options`，所以 `tools`/`tool_choice` 等字段与上游 `tool_calls` 响应可透传给外部客户端；非流式写原始 body，流式写原始 SSE 行。**但没有**内部工具执行循环、工具调用解析/调度/回填/审计；Playground 请求体不含 tools，SSE 解析只取 `delta.content/reasoning_content`，丢弃 `tool_calls`；`ChatMessage` 只有 `role+content string`，无 tool_calls/tool_call_id | 平台不是 Agent Runtime，只是“允许外部调用方自行做函数调用的 OpenAI 代理”；无工具执行器、无最大循环步数/超时/取消、无工具结果注入、无工具错误重试与降级、无调用轨迹；Playground/控制台无法测试 Function Calling；流式计量仅统计 content，tool_calls-only 流可能缺 TTFT/估算 completion tokens；缓存 key 含 `tools` 但未含 `tool_choice` 等所有参数 | `internal/gateway/gateway.go:386-418,648-692,1040-1111,1134-1158`；`internal/gateway/playground_stream.go:34-44,170-218`；`internal/types/types.go:627-638`；`internal/gateway/semcache/cache.go:46-111`；`web/src/views/PlaygroundView.vue:34-39,276-306` | 新增 `internal/agent`（或 `logic/agentlogic.go`）运行时：请求网关（透传 tools 定义）→解析 `tool_calls`→按 JSON Schema 校验参数→按白名单/SSRF/超时/重试执行工具（并行度受限）→追加 assistant(tool_calls) + tool 消息→循环直至无 tool_calls 或达到 max_steps/token 预算；全程写 `agent_run`/`agent_step` 轨迹、审计、计量；SSE 向调用方输出 `tool_call/tool_result/delta/done`；Playground/应用调试页支持 tools 与工具调用展示；补 tool_calls 流式/非流式契约测试 | P2 |
| 2.3 多轮对话与会话/记忆管理 | 应用会话持久化、上下文窗口/摘要记忆、用户偏好/长期记忆管理，支持继续历史会话 | Playground 在浏览器内存保存 `messages`，最多带最近 20 条，切换模型/刷新清空；AI 助手支持客户端传入 `history`（12 条/32KB，角色仅 user/assistant，拒绝 system/tool），每次调用单轮返回；无服务端会话表、会话列表/恢复/删除 API、无记忆摘要/向量长期记忆 | 无 session/message 持久化与多租户隔离；无上下文 token 预算/摘要/滑窗策略；无用户偏好/长期记忆；无 Agent 多轮中工具消息（tool_calls/tool/tool_call_id）支持；无会话分享/导出 | `web/src/views/PlaygroundView.vue:23-27,53,234-247,276-306,512`；`internal/logic/aiassistlogic.go:13-20,119-122,207-232`；`internal/types/types.go:635-638,1230-1262`；`migrations/` 无 session/message 表 | 新增 `agent_session`/`agent_message`（content JSONB 保存 parts/tool_calls/tool 结果，记录 token/cost/status/model/provider/trace_id）；会话 CRUD/历史分页/继续对话 API；服务端上下文管理器（保留最近 N 轮 + token 预算 + 可选摘要 + 长期记忆表 `agent_memory` 按 project/user 隔离）；Playground 与 App 调试统一走服务端会话；返回引用/工具轨迹 | P2 |
| 2.4 Agent 可观测性、配额与安全 | 工具调用轨迹、每步延迟/Token/成本、工具错误与限流；工具鉴权与内容安全 | 网关有 `inference_request_log`/`inference_usage`/Prometheus `llm_*` 记录模型调用（`model/status/latency/ttft/tpot/tokens/cost`），但无 `agent_run`/`agent_step` 表，无 App/Session/Tool 维度；工具执行无审计/超时/重试/SSRF 防护（因为无执行器） | 无法定位 Agent 哪一步调用哪个工具、参数/结果、耗时/错误；无法按应用/会话/工具统计成本与成功率；工具调用无权限边界、提示词注入防护、内容安全/敏感信息脱敏 | `internal/model/inference.go`（InferenceRequestLog/Usage 无 app/session/tool 字段）；`internal/metrics/metrics.go:124-250`；`internal/logic/auditlogic.go`；`internal/logic/aiassistlogic.go:131-205`；`internal/util/endpoint_guard.go` | 新增 `agent_run`（app_id/session_id/status/token/cost/error/max_steps）、`agent_step`（run_id/seq/type=llm\|tool/request/response/latency/error）；Prometheus 增加 `agent_runs_total`、`agent_tool_calls_total{tool,status}`、`agent_tool_latency_seconds`；工具执行统一超时/重试/限流/SSRF/密钥 SecretRef/审计，增加 prompt injection 与输出敏感信息过滤（可选 hook）；应用/会话级预算与配额复用网关 | P2 |

### 3.4 工作流

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 3.1 工作流定义、版本与 DAG 编排 | 可视化画布定义工作流：节点+连线 DAG，支持变量/版本/发布/模板，校验环与必填输入 | 无 workflow 定义/版本/节点/边数据模型、CRUD API、校验器、画布页面；`task` 只有 `depends_on []string`，`training_pipeline` 只有固定四步骤，均不是用户可编排的 LLM 工作流 | 无节点类型/端口/连线/变量 schema；无工作流版本与发布态；无并行分支/汇聚表达；无沙盒调试与单节点试运行 | `migrations/` 表清单无 workflow 表；`internal/model/pipeline.go:6-15` 仅四步常量；`web/src/router/index.ts:53-75`；`web/src/views/PipelinesView.vue:1-50` 仅列表/重试 | 新增 `workflow_definition`（id/name/project_id/draft_spec JSONB/version/status）、`workflow_run`、`workflow_node_run`；定义 JSON：`nodes[{id,type,config,inputs,outputs,retry,timeout,position}] + edges[{from,to,condition?}]`；服务端校验节点唯一、边端点存在、必填配置、拓扑排序检测环；发布版本快照；前端新增可视化画布（可用轻量 SVG/Canvas 或项目已有 CodeMirror/依赖范围内的流程图组件，不引入未授权大依赖） | P2 |
| 3.2 节点类型与节点间数据传递（LLM/条件/循环/并行） | 支持 LLM 节点、知识库检索节点、工具节点、条件分支（if/else/switch）、循环/迭代、并行 fan-out/fan-in、HTTP/代码节点；节点输出通过变量引用传递 | 无任何 LLM/条件/循环/并行节点执行能力；`task.depends_on` 只表达“全部上游 Succeeded 才唤醒”，用于计算任务前置依赖；`training_pipeline` 固定顺序；无变量表达式、节点输入输出 schema、上下文对象、并行汇聚、循环边界 | 无 `{{nodes.nodeId.output}}` 数据引用与类型校验；无条件分支路由/跳过；无循环最大次数与中断；无并行分支与错误策略；无 LLM 节点（模型/提示词/参数/输出结构）与知识库/工具节点 | `internal/model/task.go:62`（DependsOn）；`internal/store/task.go:583-650`；`internal/scheduler/scheduler.go:428-456`；`internal/worker/worker.go:580-805`；`internal/logic/pipelinelogic.go:28-30,155-184` | 节点执行器接口 `NodeExecutor.Execute(ctx, input, cfg) (output, error)`；首批实现：Start/End、LLM（复用网关+变量模板）、KnowledgeRetrieve、ToolCall、Condition（按表达式选边/跳过）、Parallel（同一层级并发调度）、Loop（有界迭代子图）；上下文字典/JSONPath 解析变量与 schema 校验；节点独立超时/重试/幂等/取消；上游失败按策略 fail-fast 或 continue；运行状态机与节点级日志/Token/成本 | P2 |
| 3.3 已有任务级 DAG 与线性训练流水线（相邻基础，可复用边界） | 百炼工作流聚焦 LLM 应用节点编排；本项目已有任务依赖图与训练四步流水线 | `task.depends_on` 支持阻塞/唤醒：提交校验依赖存在且非自身、`CheckDeps` 要求上游全部 Succeeded、`WakeDependents`/`wakeBlocked` 推进 Blocked→Queued/Running；`GET /api/v1/tasks/:id/dag` BFS 返回 nodes+edges；`training_pipeline` 由 worker 每 2s 顺序驱动 `data_prepare→train→evaluate→register`，`pipeline_step` 留时间线；前端 PipelinesView 只读列表/重试 | 不能直接充当 LLM 工作流：无环检测（`tasklogic.go:109-125` 只校验自依赖/不存在，环任务会永久 Blocked）；仅“全部成功”依赖，无条件/分支/循环/失败容忍；无节点数据传递/输出引用；无画布编辑；`training_pipeline` 无自定义节点/并行/条件，仅固定 ML 流程；`GetDAG` 无前端可视化 | `internal/model/task.go:53-62`；`internal/logic/tasklogic.go:109-125,525-586`；`internal/store/task.go:583-650`；`internal/scheduler/scheduler.go:428-456`；`internal/handler/business_routes.go:50-52`；`migrations/015_pipeline.sql:1-40`；`internal/worker/worker.go:580-805`；`web/src/views/PipelinesView.vue:1-50` | 将 `task.depends_on` 的 CheckDeps/WakeDependents 思路用于异步节点调度；但应用工作流独立建表/引擎，不复用 `task` 业务语义；补 `depends_on` 环检测（若继续保留任务 DAG）；为 `training_pipeline` 保持现状或未来作为内置系统工作流模板；若做工作流画布，`/tasks/:id/dag` 可参考为只读可视化 API 规范 | P2（附加：任务 DAG 环校验 P2） |

### 3.5 知识库

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 4.1 知识库数据模型与文档管理 | 知识库独立资产：创建/编辑/删除，文档上传/批量导入、状态、预览、启用/停用、版本与权限 | 无 `knowledge_base`/`knowledge_document`/`knowledge_chunk` 表/模型/API/页面/权限；`migrations/` 全部表清单无知识库相关表；MinIO 仅训练数据集/产物（`prepare_dataset.py`）；无文档上传 API（`internal` 中 upload 仅训练脚本参数 `--upload`） | 无知识库资源与文档生命周期（Pending/Processing/Ready/Failed）；无文档解析与切片配置；无原文件存储与预览；无项目级 ACL、配额、审计；无知识库多应用共享绑定 | `migrations/001_init.sql`–`042_security_p0_multitenant.sql`（无 KB 表）；`migrations/002_extensions.sql:1-9`；`internal/worker/worker.go:371,626-627`；`internal/handler/business_routes.go`；`internal/auth/permissions.go:16-69`；`web/src/views/` | 新增表：`knowledge_base`(id,name,project_id,description,embedding_model,chunk_config JSONB,retrieval_config JSONB,status,created_by)、`knowledge_document`(id,kb_id,filename,mime,size,sha256,object_key,status,error,chunk_count,created_by)、`knowledge_chunk`(id,doc_id,kb_id,chunk_index,content,heading,page/offset,token_count,metadata JSONB,embedding vector(N),tsv tsvector)；MinIO 存原文件；提供 KB/文档 CRUD、上传（multipart/预签名）、重建索引、启停 API；补 `knowledge:view/write/admin` 权限与菜单；项目隔离与审计 | P2 |
| 4.2 向量数据库与索引集成 | 支持向量索引（HNSW/IVF 等）、增量写入/删除、按知识库/模型维度隔离、备份 | 无 pgvector 扩展/向量表/索引；无 Qdrant/Milvus/Weaviate/Chroma 客户端或部署；`go.mod` 无向量/Embedding 库；`002_extensions.sql` 实际是任务优先级/`depends_on` 而非向量扩展；`semcache` 名为 SemanticCache 实为 sha256 精确匹配 | 无向量存储选型与索引；无 Embedding 模型/维度管理；无切片级增删改重建索引；无按项目/KB 过滤的 ANN 检索；无 FTS 关键词索引与混合检索 | `migrations/002_extensions.sql:1-9`；`go.mod`（无相关依赖）；`internal/gateway/semcache/cache.go:14-18,43-111`；`deployments/docker-compose.yml`（无向量库服务） | MVP 用现成 PostgreSQL 的 `pgvector`（迁移 `CREATE EXTENSION IF NOT EXISTS vector;`，chunk 表 `embedding vector(1024/1536/模型维度)` + HNSW/IVFFlat 索引 + `tsv` GIN 索引），避免新增外部依赖；数据量增大后可抽象 `VectorStore` 接口切换 Qdrant/Milvus；写入按 `kb_id/doc_id` 幂等 upsert/delete；检索带 `project_id/kb_id` 过滤；补向量维度与模型版本字段，模型切换触发重建索引 | P2 |
| 4.3 检索策略（语义/混合/重排）与权限引用 | 知识库支持语义检索/混合检索/关键词检索，TopK/相似度阈值/重排/去重，应用回答返回引用并可追溯来源 | 无检索 API/服务/算法；无 `/v1/rerank`；无混合检索/重排；无引用溯源。仅有 AI 助手 DuckDuckGo HTML 联网搜索：最多 5 条标题/URL/摘要，`formatWebSourcesForPrompt` 注入 prompt，答案要求 `[n]` 引用；无本地文档、无向量相似度、无权限过滤 | 无向量相似度检索 + 全文检索融合（RRF/权重）；无 Rerank Provider 与分数阈值；无 MMR/去重/上下文 token 预算；无检索审计与评测（recall@k/命中率）；无文档级权限过滤与引用片段页码/偏移 | `internal/logic/ai_websearch.go:17-20,33-97,132-145`；`internal/logic/aiassistlogic.go:133-159,254-265`；`internal/handler/routes.go:265-325`（无 embeddings/rerank） | 在 `internal/knowledge` 实现 `Retrieve(ctx, kbIDs, query, topK, opts)`：pgvector cosine TopN + PostgreSQL `websearch_to_tsquery/ts_rank` 关键词 TopN，RRF 融合；可选调用 `/v1/rerank`（新增路由与 Provider）；MMR 去重、相似度阈值、上下文 token 预算；返回 `chunks[{chunk_id,doc_id,content,score,source_offset}]`；SQL 强制 `project_id`/KB ACL 过滤；记录检索日志（query/hits/latency）和评测集；前端展示引用与原文定位 | P2 |
| 4.4 知识库前端与检索可观测性 | 知识库列表/详情、文档上传进度/失败重试/切片预览/检索测试、权限与用量统计 | 无知识库页面/路由/菜单/权限；无文件上传组件；无检索测试面板；无知识库指标；现有 Playground 不支持选择知识库或上传附件 | 用户无法管理文档与切片、无法在控制台验证检索效果；SRE 无法观察 ingestion 失败率、切片数、检索延迟/命中；无知识库容量/配额管理 | `web/src/router/index.ts:53-75`；`web/src/views/`（29 个视图无知识库）；`internal/metrics/metrics.go:124-250`（无 KB 指标）；`internal/auth/permissions.go:16-69` | 新增知识库页面：KB 列表/创建、文档上传（拖拽/进度/状态/错误/重试/删除）、切片列表与预览、检索调试（query→TopK chunks+score）、重建索引；路由权限 `knowledge:view`；指标 `kb_documents_total{status}`、`kb_ingest_duration_seconds`、`kb_retrieval_latency_seconds`、`kb_chunks_total`；审计上传/删除/重建；与 App 编辑页联动选择 KB | P2 |

---

## 4. 关键差距与最小可行改造路线

### 4.1 建议迭代拆分与验收

| 阶段 | 优先级 | 范围 | 最小改造内容 | 验收标准 |
| --- | --- | --- | --- | --- |
| 阶段 1：App 最小闭环 | **P1** | 应用实体/Prompt App/会话/权限 | `application`/`app_session`/`app_message`/`app_version` 表与迁移；`/api/v1/apps` CRUD + `/apps/:id/chat`（非流式先，流式可选）+ 发布/版本；新增 `apps:view/write` 权限和“应用中心”页面（列表/编辑 systemPrompt+模型+参数/调试对话）；用量写 `inference_usage`（增加 app_id/session_id）；审计 | 可创建 Prompt 应用、保存草稿、发布 v1、通过应用接口多轮对话；刷新后会话仍在（PG）；不同项目不可见；发布/删除/调试有审计；`go test ./...` + 前端构建通过 |
| 阶段 1B：Embedding/Rerank API | **P1** | 网关与 Provider 扩展 | 新增 `POST /v1/embeddings`（OpenAI 兼容，批量 input、usage/计费、配额、请求日志）与可选 `POST /v1/rerank`；Provider 适配（百炼 compatible/OpenAI/vLLM/本地）；配置及模型目录支持 `embedding`/`rerank` 能力；补单测（mock upstream） | `/v1/embeddings` 可用 API Key 鉴权并返回向量/usage；模型目录可识别 embedding 模型；RAG ingestion 内部可调用；错误码/超时/重试/限流符合网关既有语义 |
| 阶段 2：知识库 + RAG MVP | **P2** | 知识库实体、ingestion、pgvector、检索、RAG App | 迁移启用 `pgvector` + `knowledge_base/document/chunk`；MinIO 原件；ingestion worker（解析→切片→embedding→写索引，状态/重试）；检索（向量+全文 RRF + 可选 Rerank）；App 绑定 KB、chat 组装上下文并返回 citations；前端知识库列表/上传/切片预览/检索测试 | 上传 TXT/MD/PDF 后文档最终 Ready、chunk 数与原文可查；检索测试返回 TopK+分数；RAG 应用回答带 `[1]` 引用且前端可展开来源；删除文档后索引同步删除；不同项目/KB 越权检索被拒绝 |
| 阶段 3：Agent Runtime | **P2** | 工具注册/执行循环/会话记忆 | `tool_definition`/`app_tool`/`agent_run`/`agent_step` 表；HTTP Tool（SSRF 防护/超时/重试/SecretRef）+ 内置 KB 检索工具；Agent loop（tool_calls 解析→Schema 校验→执行→tool 消息回填→max_steps/timeout/budget）；SSE 事件 `tool_call/tool_result/delta/done`；会话持久化与历史 API；前端工具绑定与测试聊天 | 配置一个 HTTP 工具后，模型可自动发起调用并得到最终回答；非法参数/超时/工具 5xx 有可控错误；工具调用轨迹/成本可查；超过 max_steps/预算安全终止；无 SSRF 和非授权工具访问；有 mock 工具单测 |
| 阶段 4：工作流引擎 | **P2** | DAG 定义/节点执行/画布 | `workflow_definition`/`workflow_run`/`workflow_node_run` 表；DAG JSON schema 与环校验；首批节点 Start/End/LLM/KB/Tool/Condition/Parallel/Loop；变量表达式解析与 schema 校验；运行 worker（并发/重试/超时/取消）；前端画布/运行详情 | 可创建含 LLM→条件分支→KB/工具节点的 DAG 并运行；节点输入输出可传递 `{{nodes.x.output}}`；环/缺边/未知变量在保存时 422；运行详情显示每节点状态/耗时/Token/错误；失败节点可按配置重试/中断；并发与取消生效 |
| 持续：测试与安全 | **P2** | 评测/可观测/权限 | 补 `app`/`kb`/`agent`/`workflow` 单测与集成测试；权限与审计全覆盖；prompt injection/内容安全 hook；指标看板；文档上传 MIME/大小/病毒扫描 | 关键路径单测 + 集成测试通过；越权/环/非法 schema/SSRF 用例全部拒绝；指标/审计可查 |

### 4.2 设计约束与复用建议

- **不要重写网关**：Embedding/Rerank 作为 OpenAI 兼容入口并入现有网关鉴权（API Key/项目白名单/模型白名单/RPM/TPM/TokenBudget/成本/请求日志/指标），复用 `internal/gateway` 的 quota、breaker、stats、usage；Chat 已支持 `tools` 透传，Agent Runtime 直接复用 `ChatCompletionsHandler`/内部调用方法，注意补齐 `tool_calls` 响应解析与流式事件。
- **不要混淆“SemanticCache”与向量检索**：`internal/gateway/semcache/cache.go` 是 sha256 精确匹配 + Redis/内存缓存，不包含 Embedding/相似度索引；知识库向量存储需独立表/索引，两者不能互相替代。
- **任务 DAG 不直接承载应用工作流**：`task.depends_on` 的 CheckDeps/WakeDependents 可借鉴调度思路，但应用工作流需要“节点有输入输出数据、条件分支、循环、并行、节点内 LLM/知识库/工具调用”；建议独立领域表与执行器，避免污染计算任务状态机（尤其 `task` 的 Blocked/Queued/Running 语义与资源调度耦合）。
- **知识库存储策略**：项目已有 PostgreSQL，MVP 首选 `pgvector`（`vector` 类型 + HNSW/IVFFlat + `tsvector` 全文索引），减少新基础设施；原文件用既有 MinIO；抽象 `EmbeddingProvider`/`RerankProvider`/`VectorStore` 接口，后续可平滑切换 Qdrant/Milvus。
- **安全边界**：文档上传需 MIME/类型/大小/病毒扫描与隔离解析（PDF 解析勿在请求同步执行，异步 worker + 超时）；HTTP Tool 必须走 `util.ValidateEndpointURL`/`NewSafeHTTPClient` 防 SSRF，密钥走 Secret/Vault 不落明文配置；知识库检索 SQL 必须带 `project_id/kb_id` 过滤；应用/工具/工作流操作写审计。
- **前后端契约**：新增 `apps:*`/`knowledge:*`/`workflows:*` 权限码与路由表（`internal/auth/permissions.go`、`route_permissions.go`、`web/src/router/index.ts`、`shared/auth/permission.ts` 的 MENU 同步），补 OpenAPI catalog/swagger 与前端类型。

---

## 5. 开源参考映射

| 能力 | 参考项目 | 可借鉴设计 | 对应本项目改造 |
| --- | --- | --- | --- |
| App/Prompt 应用与发布 | Dify（`api/core/app`/`app` 模型、应用 DSL 版本）、Flowise、Coze、Open WebUI | 应用=模型+Prompt+参数+知识/工具绑定；草稿/发布版本；独立应用 API 与 Web 会话；应用级用量/日志 | 0.1/0.2、阶段 1：App 表/版本表、`/apps/:id/chat`、App 中心/编辑页 |
| 知识库/RAG | Dify Knowledge、LlamaIndex、RAGFlow、pgvector、Qdrant、Milvus；DashScope/OpenAI Embeddings；bge-reranker | 文档解析→切片策略→Embedding→向量/关键词混合检索→Rerank→引用；知识库独立资产与项目隔离 | 阶段 1B/2：`/v1/embeddings`/`/v1/rerank`、pgvector+tsvector、ingestion worker、检索评测 |
| Agent Runtime | OpenAI Agents SDK、LangGraph、Dify Agent、AutoGen、CrewAI | 工具 JSON Schema 注册、tool_calls 循环、最大步数/预算、并行工具、会话/轨迹持久化、human-in-the-loop | 阶段 3：`tool_definition`/`agent_run`/`agent_step`、HTTP+内置 KB 工具、SSE 轨迹 |
| 工作流引擎 | Dify Workflow、Coze Workflow、LangGraph、Temporal、Argo Workflows（仅借鉴 DAG/节点状态/重试/可观测思想） | DAG 定义+版本、LLM/条件/循环/并行节点、变量传递、节点重试/超时、运行追踪、画布调试 | 阶段 4：`workflow_definition/run/node_run`、拓扑校验/环检测、节点执行器、画布 |
| Embedding/Rerank 网关 | LiteLLM（多 Provider embeddings/rerank 路由、配额/计费）、vLLM OpenAI server、DashScope compatible-mode | 统一 OpenAI 兼容接口、模型能力路由/fallback、Token/成本计量、限流与缓存 | 阶段 1B：网关 `/v1/embeddings`、`/v1/rerank`、Provider 扩展与 usage |

---

## 6. 测试缺口与验证建议

**当前测试现状（只读核查）：**
- 已有 `internal/logic/aiassistlogic_test.go`、`ai_websearch_test.go`、`playground_stream_test.go` 等相关测试，以及 `internal/gateway/platform_protocol_test.go`、`gateway_test.go`、`playground_stream_test.go`；但 `internal/gateway` 测试中未发现 `tools`/`tool_calls`/函数调用透传用例；无应用/KB/Agent/工作流测试（对应代码尚不存在）。
- 门户/权限测试集中于现有角色权限，无 apps/knowledge/workflows 权限测试。

**改造后建议验证：**
1. 后端：`go test ./...`、`go vet ./...`、`go build ./...`（WSL `/home/<deploy-user>/goproject/src/base`）。
2. 前端：`npm test`、`vue-tsc --noEmit`（或项目脚本）、`npm run build`（`web/`）。
3. 契约测试：`/v1/embeddings` mock upstream 请求/响应/usage/超时/429；`/v1/chat/completions` `tools` 与 `tool_calls` 非流式/流式透传；`ChatCompletions` 缓存 key 对 `tools/tool_choice` 的行为；Agent 工具循环的 mock 上游 + mock HTTP 工具（成功/超时/非法 JSON/SSRF 拒绝/max_steps 终止）。
4. RAG 集成冒烟：上传 Markdown/TXT → 解析切片数正确 → 向量维度/索引写入 → 检索命中目标片段 → RAG 回答含 citations 且引用片段匹配原文 → 删除文档后检索不到；跨项目/KB 检索被拒绝。
5. 工作流冒烟：保存含环/未知变量 DAG 返回 422；执行 LLM→条件分支→KB 检索→工具→LLM 汇聚流程；验证节点输入传递、失败重试、取消、运行详情与 Token/成本归集。
6. 权限/审计：无 `apps:view`/`knowledge:view` 用户访问 403；审计覆盖应用创建/发布/删除、知识库上传/删除/重建索引、工具调用、工作流发布/运行。

---

## 7. 结论

当前项目在**模型广场、训练、推理服务、网关**方面已有较完整基座，但**应用编排层为结构性空白**：百炼 4 项核心能力（RAG、Agent、工作流、知识库）在当前代码中均无可交付实现；现有可复用资产是 OpenAI 兼容 Chat 网关的原始协议透传、Playground 的客户端内存多轮、AI 助手的联网检索增强、训练任务级 DAG 与线性流水线，以及 MinIO 对象存储。

建议按 **“P1 先建 App 容器 + Embedding/Rerank API，P2 再做知识库/RAG → Agent Runtime → 工作流引擎”** 的顺序推进，避免在缺乏 App 实体与会话持久化的情况下直接做重型编排；所有阶段均需同步补权限、审计、项目隔离、配额计量与测试。本轮为只读源码调试，未修改任何代码、未执行构建或测试。

---

*报告生成：2026-12-28；仓库留档：`docs/project-audit/APPLICATION_ORCHESTRATION_DEBUG_REPORT_2026-12-28.md`。*