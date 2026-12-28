# Mini ML Platform 20 轮自检迭代与主流 MaaS 对标报告

- 日期：2026-12-28
- 范围：`/home/<deploy-user>/goproject/src/base`（Go 1.26 + go-zero 后端、Vue 3.5 + Vite 6 + Ant Design Vue 4.2 前端、PostgreSQL/Redis/K8s/MLflow 集成）
- 方法：每轮执行「代码质检 → 主流平台/开源项目检索对标 → 最小可验证改动 → 定向测试」；第 13–20 轮结束后执行全量 `go build` / `go vet` / `go test` 与前端 `npm run build` / `vitest`。所有改动均基于磁盘源码核实，不覆盖历史 `ITERATION_LOG.md` 第 1–12 轮记录。

## 1. 对标对象：公开技术栈与可借鉴设计思想

> 说明：云厂商内部实现未公开，表中“技术栈/接口”仅列公开文档可见的协议、运行时与产品能力；开源项目列公开仓库/文档中的技术栈。设计思想列为本项目实际采纳或建议采纳的架构原则。

| 平台 / 项目 | 公开技术栈 / 接口协议 | 核心设计思想 | 参考链接 |
|---|---|---|---|
| 阿里云百炼 Model Studio | OpenAI 兼容 API；模型广场展示模型能力、上下文长度、最大输出、计费价格、RPM/TPM 限流；模型体验 Playground | 模型目录作为统一元数据真源；目录字段直接服务选型（能力/上下文/价格/限流）；限流按模型/调用方分级；模型体验与 API 共用配额与计量 | https://help.aliyun.com/zh/model-studio/ ；https://help.aliyun.com/zh/model-studio/rate-limit ；https://help.aliyun.com/zh/model-studio/qwen4-35b-a3b |
| 火山方舟 Ark | 推理接入点（Endpoint）异步创建，`Scheduling → Running` 状态机；推理/训练 API、OpenAI 兼容接口；Endpoint 滚动发布（rolling plan/create/rollback）；按 token/RPM/TPM 计量与限流 | 接入点（Endpoint）作为部署与调用入口；部署/扩缩容/滚动发布状态机化；灰度切换基于目标模型版本并可回滚；上线流程分阶段放量与观测 429/缓存命中/延迟 | https://docs.volcengine.com/docs/ark/inference-and-training?lang=zh ；https://ark.volcengine.com/region:cn-beijing/docs/create-endpoint-api ；https://www.volcengine.com/docs/82379/1544856 ；https://ark.volcengine.com/region:cn-beijing/docs/go-live-access-sop |
| 腾讯云 TI-ONE 大模型训推平台 | 大模型广场（模型卡片/详情/一键部署/一键精调）；在线服务支持标准部署、多机分布式、PD 分离（白名单）；模型仓库与版本管理；在线体验页面 | 模型广场连接“选型—部署—精调—体验”闭环；服务版本系统自动生成并可多版本并存；部署方式与资源规格前置校验；在线服务状态列表集中运维 | https://cloud.tencent.cn/document/product/851/109354 ；https://cloud.tencent.com.cn/document/product/851/74141 ；https://cloud.tencent.cn/document/product/851/75060 |
| AWS Bedrock | 托管模型运行时（`bedrock-runtime`）、模型目录、Provisioned Throughput、按模型/区域配额（RPM/TPM/并发）、Guardrails；OpenAI 兼容与原生 Converse API | 配额是权限不是预留（需 Provisioned Throughput 保障容量）；429/503 遵守 `Retry-After` 指数退避；建议每 15 分钟最多提升约 50% 流量；模型级配额与跨区域推理结合 | https://docs.aws.amazon.com/us_en/bedrock/latest/userguide/scaling-throughput-best-practices.html ；https://docs.aws.amazon.com/en_en/general/latest/gr/bedrock.html |
| Microsoft Azure AI Foundry / Azure OpenAI | 模型目录与部署（Global Standard/Data Zone Standard 等）；配额按订阅/区域/模型/部署类型分配 TPM，并映射 RPM 与并发；部署级限流 | 配额与部署解耦：订阅配额池分配到各部署，部署 TPM 决定推理限流；多部署共享配额池；容量分层治理 | https://learn.microsoft.com/en-us/AZURE/foundry/openai/how-to/quota ；https://learn.microsoft.com/ga-ie/azure/foundry/foundry-models/quotas-limits?view=foundry |
| LiteLLM Proxy | Python 网关；PostgreSQL 存虚拟 Key/预算/团队；Redis 共享缓存与认证缓存；OpenAI 兼容入口；支持 fallback、预算预留、按 caller/team 缓存分区 | 虚拟 Key 绑定预算/模型访问/团队；预算预留（request 前预估最大成本）防并发超支；缓存必须按租户/调用方分区，禁止跨租户共享；fallback 也受模型访问与预算约束 | https://docs.litellm.ai/docs/proxy/virtual_keys ；https://docs.litellm.ai/docs/proxy/users ；https://docs.litellm.ai/docs/proxy/caching_redis ；https://docs.litellm.ai/docs/proxy/config_settings |
| vLLM OpenAI-Compatible Server | 提供 `/v1/chat/completions`、`/v1/completions`、`/v1/embeddings` 等 OpenAI 兼容端点；pooling models 支持 embedding | 统一 OpenAI 协议降低客户端接入成本；embedding 与 chat 共用鉴权/计量/限流语义；上游多实例由网关路由与熔断保护 | https://docs.vllm.ai/en/latest/serving/online_serving/openai_compatible_server/ ；https://docs.vllm.ai/en/latest/models/pooling_models/embed/ |
| RAGFlow | Go 单二进制（API/Admin/Ingestor/Syncer）+ Elasticsearch/Infinity 检索 + MySQL 元数据 + MinIO 文件 + NATS 队列 + Kvrocks 缓存；DeepDoc OCR/版面/表格解析；多路召回融合重排；Agentic RAG | 文档接入流水线化（解析→切片→抽取→索引）；处理任务队列解耦；检索策略可配置（混合检索 + 重排）；引用溯源 | https://ragflow.io/docs/dataset_configuration ；https://patch-diff.githubusercontent.com/infiniflow/ragflow |
| KServe / Knative Serving | Kubernetes CRD `InferenceService`；`canaryTrafficPercent` 金丝雀流量；`minReplicas/maxReplicas` 自动扩缩；Standard/Serverless 模式；KEDA External 指标（如 vLLM 队列） | 声明式期望状态 + 控制器 reconcile；金丝雀按比例放量，0 可做回滚/预热；副本与 HPA/KEDA 指标联动 | https://help.aliyun.com/en/ack/cloud-native-ai-suite/user-guide/deploy-kserve-model-inference-service ；https://kubezilla.io/kserve-0-20-tutorial-serving-llms-on-kubernetes-with-autoscaling-and-scale-to-zero/ |
| MLflow Model Registry | REST/Python Client；Registered Model / Version / Alias/Stage（Stage 已自 2.9 弃用推荐 alias）；模型血缘到 Experiment/Run | 模型版本与运行血缘绑定；环境晋级通过 alias/复制模型版本；训练产物可复现、可审计 | https://mlflow.org/docs/latest/registry.html?highlight=model%20lineage ；https://mlflow.github.io/mlflow-website/docs/latest/ml/model-registry/workflow/ |
| Prometheus / Grafana SLO | Prometheus 指标 + PromQL；Google SRE 多窗口多燃烧率（multi-window multi-burn-rate）告警；Grafana Dashboard/Alerting | 告警基于错误预算燃烧率而非裸阈值；指标名与看板/告警保持契约一致；路由/模型/状态标签控制基数 | https://sreference.com/burn-rate-alerting/ ；https://docs.litellm.ai/docs/proxy/caching |
| OWASP Secure Headers | HTTP 安全响应头基线：`X-Content-Type-Options`、`X-Frame-Options`/CSP `frame-ancestors`、`Referrer-Policy`、`Permissions-Policy`、HSTS | 默认安全（secure by default）在统一中间件注入，覆盖 API 与静态/文档页面；避免覆盖下游更严格策略 | https://cheatsheetseries.owasp.org/cheatsheets/HTTP_Headers_Cheat_Sheet.html |

### 1.1 提取的共性设计原则（本项目迭代主线）

1. **单一目录真源**：模型能力、上下文、最大输出、价格、限流、版本集中定义，前端模型广场/详情/Playground 与网关执行共用同一份元数据。
2. **配额与限流可解释**：拒绝返回可区分的错误码与 `Retry-After`；预算/TPM/RPM/模型 RPM 分层执行，而不是笼统 429。
3. **多租户默认隔离**：缓存、配额、审计、资产查询都以 project/API Key 为边界，空上下文 fail-closed。
4. **声明式状态与收敛**：PG 为期望状态真源，worker/controller 向 CRD 与运行时收敛；关键写操作保证顺序与补偿。
5. **安全默认开启**：生产环境拒绝开发后门与弱默认口令；全局安全响应头；成员访问走真实后端授权。
6. **可观测性即契约**：指标名、Grafana 面板、告警规则由测试互校，避免“看板存在但无数据”。
7. **能力闭环而非孤立页面**：模型广场 → Playground/API → 配额与计量 → 观测与告警 → 审计与项目权限。

## 2. 20 轮自检迭代总览

### 第 1–5 轮：网关与数据一致性/安全加固（2026-12-23）

| 轮次 | 模块 | 改动摘要 | 代码位置 | 验证 |
|---|---|---|---|---|
| 1 | 推理服务/网关 | 回滚改为 PG 先行再 CRD，避免状态分裂；quota state 惰性清理防内存泄漏 | `internal/logic/governance_logic.go`、`internal/gateway/security.go` | build + test -race 全绿 |
| 2 | 多租户数据层 | `ListInferenceAPIKeys/Usage` 强制 project 过滤，空 project 返回空集 | `internal/store/governance.go` | 同上 |
| 3 | SQL 安全/规范 | governance 三处 `fmt.Sprintf(LIMIT)` 改 `$N` 参数化 | `internal/store/governance.go` | 同上 |
| 4 | 网关金丝雀 | canary 窗口超限重置；手写浮点格式化改 `strconv.FormatFloat` | `internal/gateway/canary.go` | 同上 |
| 5 | Handler/密钥 | 三处裸 JSON 解码改 `httpx.Parse`；scan 后清空 `KeyHash` 防流转泄露 | `internal/handler/governancehandler.go`、`internal/store/governance.go` | gofmt/build/vet/test -race |

### 第 6–12 轮：训练-推理一致性、任务原子性、前端体验与安全 P0（2026-12-25 ~ 12-28）

| 轮次 | 模块 | 改动摘要 | 代码位置 | 验证 |
|---|---|---|---|---|
| 6 | 模型版本固化 | MLflow Run 打 `training_image` 标签；推理服务固化 `training_image/checkpoint_sha256`；部署校验镜像一致性 | `internal/mlflow/client.go`、`migrations/018_model_version_pinning.sql`、`internal/store/inference.go`、`internal/logic/governance_logic.go` | build/vet/test -race |
| 7 | 任务/批量推理 | 任务初始 phase 与 INSERT 同事务；批量推理完成仅更新 status/results 不清空 items | `internal/store/task.go`、`internal/logic/batchinferencelogic.go`、新增 store 单测 | 全量 Go 回归 |
| 8 | 训练前端 DX | 训练页接入 SSE 日志、取消、克隆、失败诊断；修复 vitest 误收集 e2e 与 client 测试 stub | `web/src/views/TrainingView.vue`、`web/src/api/endpoints.ts`、`web/vite.config.ts` | vue-tsc + vite build + vitest 20/20 |
| 9 | 批量推理语义 | `completed=成功+失败`，新增 `succeeded/failed` 字段并同步 OpenAPI | `internal/types/types.go`、`internal/logic/batchinferencelogic.go`、`docs/openapi.yaml` | 全量 Go 回归 |
| 10 | 推理服务对账 | 新增 `EnsureInferenceServiceCRD`；worker 每 2s 全量收敛 PG→CRD，修复 split-brain | `internal/k8s/inference_crd.go`、`internal/worker/worker.go` | 全量 Go 回归 |
| 11 | 前端列表刷新 | 新增 `useAutoRefresh`；`useCrud` 支持静默刷新并修复 `@click=reload` 把事件当 limit；训练/任务列表自动刷新 | `web/src/composables/useAutoRefresh.ts`、`web/src/composables/useCrud.ts`、`TrainingView.vue`、`TasksView.vue` | vitest 24/24 + build |
| 12 | 安全 P0 多租户 | 移除默认种子账号并加 `-bootstrap-admin`；导出/评测/模型版本/实验数据归属隔离；042 迁移增加归属字段与 `project_members` | `migrations/042_security_p0_multitenant.sql`、`internal/logic/authz.go`、`exportlogic.go`、`governance_logic.go`、`modelversionlogic.go`、`experimentdatalogic.go` | 全量 Go 回归 |

### 第 13–20 轮：平台化对齐与生产基线（2026-12-28，本轮组）

| 轮次 | 对标 | 改动摘要 | 代码位置 | 优先级/状态 | 验证 |
|---|---|---|---|---|---|
| 13 | 12-Factor / 云平台生产配置校验 | 新增 `environment/APP_ENV`；production 下拒绝开发重置码、匿名网关、模拟调度、空/默认 DB 口令；compose.prod 注入 `APP_ENV=production` | `internal/config/config.go`、`configs/config.yml`、`deployments/docker-compose.prod.yml`、`production_guard_test.go` | P0 安全配置 / 已实现 | `go test ./internal/config` |
| 14 | LiteLLM/OpenAI 错误语义 | 429 配额拒绝细分错误码（project/day budget、project TPM、RPM、TPM、budget），保留 Retry-After/rate_limit_error；确认 Scope 已执行 | `internal/gateway/gateway.go`、`internal/gateway/completions.go`、`quota_codes_test.go` | P1 可诊断性 / 已实现 | `go test ./internal/gateway ./internal/gateway/quota` |
| 15 | LiteLLM 缓存租户隔离 | 缓存键纳入 `project` 与 `apiKeyID` 分区；空分区 fail-closed；仅 temperature=0 精确缓存 | `internal/gateway/semcache/cache.go`、`gateway.go`、`semcache/cache_test.go` | P0 数据泄露 / 已实现 | `go test ./internal/gateway/semcache ./internal/gateway` |
| 16 | Prometheus/Grafana 契约 | 修复看板 10 处 `inference_*`→`llm_*`；新增测试校验 Dashboard/Alert 引用指标在代码中存在 | `deployments/grafana/dashboards/compute-platform.json`、`internal/metrics/deployment_contract_test.go` | P1 可观测性 / 已实现 | `go test ./internal/metrics` |
| 17 | 百炼模型广场/模型限流 | ModelConfig/ModelInfo 增加类型、最大输出、RPM、版本、文档；模型级 RPM 执行与 429；`/v1/models` 输出元数据；前端厂商/价格/上下文筛选与详情展示 | `internal/config/config.go`、`internal/provider/registry.go`、`internal/gateway/gateway.go`、`web/src/views/ModelMarketView.vue`、`ModelDetailView.vue` | P1 模型广场 / 已实现（模型并排对比仍缺） | Go 定向测试 + `npm run build` |
| 18 | OpenAI/vLLM Embeddings | 新增 `/v1/embeddings`，复用鉴权/scope/白名单/模型 RPM/配额/并发/熔断/fallback/计量/日志/指标；输入校验与上游 URL 兼容 | `internal/gateway/embeddings.go`、`internal/handler/routes.go`、`internal/svc/gatewayclient.go`、`embeddings_test.go` | P1 模型能力 / 已实现（待配置 embedding 模型） | `go test ./internal/gateway ./internal/handler` |
| 19 | 百炼 RAM/项目协作 | 项目成员表 API 落地；`canAccessProject` 允许成员；`canManageProject` 仅 owner/admin；角色校验与 owner 保护；修复项目更新路径 ID 校验 | `internal/logic/projectlogic.go`、`internal/handler/projecthandler.go`、`business_routes.go`、`internal/auth/route_permissions.go`、`internal/swagger/catalog.go` | P1 多租户协作 / 已实现（列表/权限映射为残留） | `go test ./internal/logic ./internal/handler ./internal/swagger ./internal/auth` |
| 20 | OWASP Secure Headers | 全局中间件注入 nosniff、X-Frame-Options、CSP frame-ancestors、Referrer-Policy、Permissions-Policy；HTTPS 下发 HSTS；保留已有头 | `internal/handler/securityheaders.go`、`routes.go`、`securityheaders_test.go` | P1/P2 安全基线 / 已实现 | `go test ./internal/handler ./internal/gateway ./internal/auth` |

## 3. 按百炼核心模块的当前对齐状态

### 3.1 模型管理 / 模型广场

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| 模型卡片 | 名称/厂商/能力标签/上下文/最大输出/价格/限流 | `/v1/models` 与 `/api/v1/llm/models` 输出 provider、capabilities、modelType、contextWindow、maxOutput、pricing、rateLimitRpm、version、docsUrl；模型广场卡片展示 | 能力标签仍以 capabilities 字符串呈现，未做统一图标/分组；价格配置依赖 config | `internal/provider/registry.go`、`web/src/views/ModelMarketView.vue`、`ModelDetailView.vue` | 已落地；后续补 capabilities→中文能力标签映射与价格单位展示格式化 | 已实现 |
| 模型筛选 | 按能力/厂商/价格/上下文过滤 | 模型广场新增厂商、价格、上下文窗口筛选 + 搜索 | 尚无“能力类型”筛选（语言/多模态/Embedding 等）；价格筛选基于模型单价区间 | `ModelMarketView.vue` | 复用 `modelType/capabilities` 增加能力筛选，与后端目录字段对齐 | P2 |
| 模型对比 | 多模型并排对比价格/延迟/能力 | 仅已有模型版本对比（`/models/:name/versions/compare`）；模型广场无跨模型并排对比 | 缺跨模型对比视图与延迟/成本实测聚合 | `web/src/views/ModelVersionsView.vue`、`internal/logic/modelversionlogic.go` | 新增 `ModelCompareView` 选择 2–3 个模型，并排展示目录字段 + 近 7 天 usage 平均延迟/成本（复用 inference_usage） | P1 |
| 版本管理 | 版本号、变更日志、版本切换 | 模型目录含 `version`；模型注册表/版本列表/阶段/对比已有；训练镜像与 checkpoint SHA 固化 | 模型目录版本切换（alias 路由到新版本）与变更日志未形成产品化流程 | `internal/provider/registry.go`、`ModelVersionsView.vue`、`internal/logic/modelversionlogic.go` | 为 ModelConfig 增加 `versionAliases` 或依据 Model Registry stage 自动生成路由；记录版本变更审计日志 | P1 |
| 在线试用 Playground | 选模型→输入→输出，参数 temperature/top_p/max_tokens | `PlaygroundView.vue` 从后端模型目录加载可用路由模型，带参数调节与 SSE/非流式接口 | 模型选择依赖配置路由；参数模板/多轮会话管理较弱 | `web/src/views/PlaygroundView.vue`、`internal/handler/playgroundhandler.go`、`internal/logic/playgroundlogic.go` | 已对齐核心；后续增加参数预设、历史会话与 token 计费实时展示 | 已实现（增强 P2） |

### 3.2 推理服务部署

| 功能项 | 百炼/火山行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| 一键部署 | 选模型→GPU 规格→部署 vLLM/SGLang→自动扩缩 | `InferenceService` 已建模 `engine/backend/image/gpuPerReplica/resources/port/healthPath`；模型版本部署与 K8s CRD 下发、worker 对账已实现 | 缺 SGLang 等引擎模板目录与“模型→推荐 GPU 规格”引导；前端创建表单字段较少（未暴露 GPU/资源/自动扩缩参数） | `internal/model/inference.go`、`internal/logic/inferencelogic.go`、`internal/k8s/inference_controller.go`、`web/src/views/InferenceView.vue` | 增加引擎/规格模板与部署参数完整表单，按模型规模给出显存/GPU 推荐 | P2 |
| 服务状态 | Starting/Running/Stopping/Failed/副本/健康 | `Phase/ReadyReplicas/CurrentReplicas/Message/healthPath` 已持久化，controller 调和 K8s Deployment 状态并回写 PG | 状态枚举未完全统一为 Scheduling/Starting/Running/Stopping/Failed；健康检查结果详情与条件列表未完整展示 | `internal/k8s/inference_controller.go`、`inferencelogic.go`、`InferenceView.vue` | 统一状态机与 status.conditions，前端展示就绪副本、最近伸缩原因与健康状态 | P2 |
| 自动扩缩容 | 按 QPS/延迟自动扩缩，min/max，冷却期 | 后端已实现自定义 HPA：P95 延迟、入口并发、GPU KV Cache/显存使用率触发扩容；空闲 `scaleDownAfter` 缩容；支持 min/max、扩缩容冷却期与 `LastScaleReason` | 前端创建/编辑页未暴露自动扩缩参数（仅手动 scale）；QPS 未作为显式指标（以并发等价近似） | `internal/k8s/inference_controller.go` (`applyInferenceAutoscaling`)、`internal/model/inference.go`、`InferenceView.vue` | 前端补齐 autoscaling 表单与状态展示；如需精确 QPS 指标可增加滑动窗口 QPS 统计 | 已实现（前端 P1 增强） |
| 灰度发布 | 新版本流量比例，错误率/延迟超阈值自动回滚 | 网关支持 `canary` 路由权重分流、`X-Canary` 强制灰度、`canaryGuard` 按最小样本统计错误率/平均延迟并自动回滚（权重归零 + 冷却期 + 审计），提供 `/api/v1/inference/canary/stats` | 阈值与冷却期为网关全局配置，未按推理服务粒度配置；前端仅展示统计，缺灰度比例/阈值编辑与一键恢复入口 | `internal/gateway/canary.go`、`internal/gateway/gateway.go`、`internal/handler/business_routes.go`、`GatewayView.vue` | 将 canary 策略下沉到模型/服务级配置，前端增加灰度发布向导、实时对比指标与手动恢复 | 已实现（产品化 P1） |
| 监控 | QPS/延迟 P50/P95/P99/错误率/Token/GPU | 已暴露 `llm_requests_total`、请求延迟 histogram、TTFT/TPOT/token/并发/队列指标；Grafana 指标名已修复；有告警规则与指标契约测试 | 看板缺按模型/服务的 P50/P95/P99/TTFT/TPOT 分位面板与 GPU 利用率采集；无 SLO burn-rate 告警 | `internal/metrics/metrics.go`、`deployments/grafana/dashboards/compute-platform.json`、`deployments/alerting-rules.yml` | 补 histogram_quantile 与 TTFT/TPOT 面板、GPU exporter 指标、SLO 多窗口燃烧率告警 | P1 |
| 端点管理 | 公网 URL、API Key 绑定、限流 | `endpoint/serviceType/nodePort` 已建模；网关统一 `/v1/*` 端点；API Key 创建/吊销/项目绑定/模型白名单/RPM/TPM/预算与模型级 RPM | 公网入口域名/证书/Ingress 模板未内置；API Key 轮转（双 Key 重叠）与过期时间未实现；`endpoint` 生成依赖 K8s Service | `internal/gateway/security.go`、`internal/logic/governance_logic.go`、`internal/model/inference.go`、部署 YAML | 提供 Ingress/Service 模板与端点 URL 输出；为 API Key 增加 rotate/expire 字段与双 Key 平滑切换 | P1 |

### 3.3 应用编排

| 功能项 | 百炼/RAGFlow 行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| RAG 应用 | 上传→解析切片→向量化→检索→重排→生成 | 无 RAG 编排代码；仅新增 `/v1/embeddings` 代理能力 | 缺失整条 RAG 流水线（文档解析、切片、向量库、检索、重排、引用） | `internal/gateway/embeddings.go`（仅嵌入入口） | MVP：新增 knowledge 模块与 `documents/chunks` 表，接 pgvector；提供 `/api/v1/knowledge-bases/{id}/documents`、`/retrieve`、`/chat`；解析先支持 txt/md/pdf 文本，切片按 token+段落；检索向量 + 关键词混合，重排接 `/v1/embeddings` 或 cross-encoder | P1 |
| Agent 应用 | Function Calling + 多轮 + 记忆 | 网关透传 tools/function calling；无 Agent 编排与记忆存储 | 无工具注册中心、无会话状态/记忆、无 Agent 运行时 | `internal/gateway/gateway.go` 请求透传字段 | MVP：定义 tool registry 与会话表；实现 ReAct 循环（LLM→tool call→回填→LLM），加轮次/超时上限与审计；记忆先做会话摘要存储 | P1 |
| 工作流 | DAG 节点（LLM/条件/循环/并行）数据传递 | 已有通用任务 DAG/Cron/模板（任务调度层） | 非 LLM 应用编排 DAG；无 LLM 节点/条件分支/上下文变量传递 | `internal/scheduler/`、`internal/store/task.go`、`web/src/views/TasksView.vue` | MVP：复用任务 DAG 存储，新增 workflow 定义表与 `llm/condition/parallel` 节点执行器；前端用表单 JSON 或轻量画布 MVP | P2 |
| 知识库 | 文档管理/切片策略/向量索引/混合检索 | 无 | 完全缺失 | — | 随 RAG MVP 一起落地，先支持字数/段落两种切片与 pgvector HNSW 索引 | P1 |

### 3.4 数据管理

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| 数据集 | JSONL/CSV/Parquet 上传/预览/清洗/版本 | 有通用任务/模型/导出；无数据集实体与 MinIO 上传管理 | 缺数据集 CRUD、预览、清洗、版本 | `internal/handler/exporthandler.go`（导出侧存在）、无 dataset 模块 | MVP：新增 `dataset`/`dataset_version` 表与 MinIO 对象存储；支持 JSONL/CSV 上传、分页预览、字段统计；版本只追加 | P1 |
| 知识库 | 上传→切片→向量化→索引 | 无 | 同 RAG 缺口 | — | 与 RAG 复用 knowledge 模块（pgvector + 文档切片） | P1 |
| 检索策略 | 纯向量/混合/重排 | 无 | 完全缺失 | — | MVP 先实现 pgvector 向量检索；二期加 PostgreSQL full-text 混合检索与 RRF 融合/重排 | P1/P2 |
| 数据标注 | 人工/模型预标注/质量评估 | 无 | 完全缺失 | — | P2：标注任务表 + 前端标注页 + 预标注异步任务（调用网关模型）+ 一致性统计 | P2 |
| 数据导出 | 训练格式转换 JSONL/Parquet | 已有 export_job 与导出逻辑（模型/实验归档） | 非数据集格式转换；缺 Parquet | `internal/logic/exportlogic.go`、`web/src/views/ExportsView.vue` | 在数据集版本上增加导出为 JSONL/Parquet 的异步任务，复用 export_job 框架 | P2 |

### 3.5 训练微调

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| 微调任务 | SFT/LoRA/QLoRA/RLHF + 基座/数据集/超参 | TrainingJob CRUD/重试/取消/克隆、镜像与超参配置、K8s training CRD、日志 SSE | 未显式建模微调方法类型与数据集绑定；无 RLHF 模板 | `internal/k8s/training_controller.go`、`internal/store/training.go`、`web/src/views/TrainingView.vue` | 增加 `fineTuneType`（SFT/LoRA/QLoRA）与 `datasetVersionId` 字段及参数模板；RLHF 列为 P3 | P1 |
| 分布式训练 | 多 GPU/多节点、DeepSpeed/FSDP、梯度检查点 | `TrainingJob` 已有 `workers/gpuPerWorker/resources/spot`；worker 支持单卡/DDP Gang worker Jobs（`internal/worker/worker.go`）并注入分布式训练环境变量 | 无 DeepSpeed/FSDP 参数模板与校验、无多节点拓扑/弹性策略；梯度检查点依赖训练镜像配置 | `internal/model/training.go`、`internal/worker/worker.go`、`internal/k8s/training_controller.go` | CRD/Job 增加分布式后端（DDP/DeepSpeed/FSDP）与梯度检查点开关；模板镜像内置配置并校验；多节点拓扑按节点 GPU 标签调度 | P1 |
| Checkpoint | 自动保存/恢复、Spot 中断续训、清理 | 已有 `Resume/Spot/CheckpointS3URI`、SIGTERM/Spot 容错与 checkpoint SHA 固化 | 自动保存周期、保留策略（keep-last-N/按大小清理）与自动探测 resume 未产品化 | `internal/model/training.go`、`internal/worker/worker.go`、`internal/logic/traininglogic.go` | 增加 checkpoint 保留策略与定期清理任务；resume 时自动探测最新 checkpoint 并回填 | P2 |
| 超参搜索 | 网格/随机/Bayesian + MLflow 对比 | 有 MLflow 实验/run 对比接口 | 无超参搜索任务生成器与 Bayesian 优化 | `internal/logic/experimentdatalogic.go`、`internal/mlflow/client.go` | MVP：网格/随机生成多个 TrainingJob 并打同一 experiment/sweep 标签；MLflow 对比页面复用现有接口；Bayesian 留 P3 | P2 |
| 训练监控 | Loss 曲线/GPU 利用率/吞吐/ETA | 训练日志 SSE、任务状态与诊断 | 无指标曲线采集（GPU/吞吐/ETA） | `internal/worker/worker.go`、`TrainingView.vue` | 解析训练进程 stdout 或接入 DCGM/Prometheus，按 step 存储 metric 并前端画曲线；ETA 用最近 N step 速度估算 | P1 |
| 模型注册 | 训练完成→自动注册→版本→部署 | 流水线 register 步骤创建 ModelVersion、打 training_image 标签；部署镜像一致性校验 | 注册后自动部署一键化与版本 alias 晋级仍缺 | `cmd/server/main.go`、`internal/logic/governance_logic.go`、`modelversionlogic.go` | 增加“部署此版本”入口与训练完成自动部署开关；版本晋级用 alias | P1 |

### 3.6 可观测性

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| 调用链追踪 | 请求输入→路由→上游→输出，Token/延迟/成本 | 网关 OTel span、请求日志、usage/成本记录；Prometheus 指标 | 未把模型/租户/token 作为 span attribute 串成完整 trace；无采样与日志关联查询 | `internal/handler/routes.go`、`internal/tracing/`、`internal/gateway/gateway.go` | 在 span 上补 `project/model/tokens/latency_ms` attribute；请求日志带 trace_id；提供按 trace_id 查询入口 | P1 |
| 用量统计 | 按 API Key/项目/模型/日/月 Token 与费用 | inference_usage 记录、`/inference/usage`、`/usage/summary`；API Key 级记录 | 聚合维度缺日/月分桶接口与导出 | `internal/store/governance.go`、`internal/logic/governance_logic.go`、`GatewayView.vue` | 增加 `GET /inference/usage/aggregate?groupBy=project/model/key&period=day/month` SQL 聚合 | P1 |
| 成本仪表盘 | 实时费用/预算预警/趋势/模型成本对比 | 有成本字段与 usage summary；前端 GateWay/Dashboard 部分展示 | 无预算预警规则/趋势图/模型成本对比 | `web/src/views/DashboardView.vue`、`GatewayView.vue`、`deployments/alerting-rules.yml` | 增加预算使用率指标与告警；前端加日趋势/模型成本对比图 | P1 |
| 延迟监控 | TTFT/TPOT/端到端 P50/P95/P99 按模型/API Key | 已有 `llm_request_duration` histogram 与 Prometheus 指标 | 缺 TTFT/TPOT 分项、按模型/API Key 标签面板 | `internal/metrics/metrics.go`、`deployments/grafana/dashboards/compute-platform.json` | 流式响应记录 TTFT 与输出 token 推算 TPOT；增加模型/Key 标签（注意基数控制）及 quantile 面板 | P1 |
| 异常告警 | 错误率/延迟/预算告警 | 已有 `deployments/alerting-rules.yml` 与指标契约测试 | 缺多窗口燃烧率告警、预算告警 | `deployments/alerting-rules.yml`、`internal/metrics/deployment_contract_test.go` | 增加 SLO burn-rate（1h/5m、6h/30m）规则与预算告警规则 | P1 |
| 日志聚合 | 推理/训练/系统日志集中检索 | 有训练日志 SSE 与请求审计；无集中日志检索 | 缺结构化日志与检索后端 | `internal/logic/traininglogic.go`、审计表 | 结构化 JSON 日志输出 trace_id；接入 Loki/ES 作为部署可选组件；提供请求日志查询 API | P1/P2 |

### 3.7 安全与多租户

| 功能项 | 百炼 RAM 行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
|---|---|---|---|---|---|---|
| RAM 鉴权 | 用户/角色/策略/资源级权限 | JWT + RBAC + 动态权限码 `RoutePermissions` + 项目成员 API；资源归属校验（S-02~S-05） | 项目成员角色 `admin/developer/viewer` 尚未映射到细粒度业务权限；`ProjectLogic.List` 未包含成员共享项目 | `internal/auth/`、`internal/auth/route_permissions.go`、`internal/logic/projectlogic.go`、`authz.go` | 将 project role 映射到 project-scoped permission 集合；List 合并 `ListProjectsByMember` | P1 |
| 资源隔离 | 项目间数据/模型/任务硬隔离 | 资产表带 `project_id/created_by`；Scoped 查询已落地；导出/评测/模型/实验越权已修 | 历史空归属数据默认仅 admin 可见；部分旧接口可能仍缺 scoped 查询（需逐一核对） | `internal/logic/authz.go`、`internal/store/experiment.go`、`governance.go` | 继续用测试覆盖各 List/Get/Download 的跨项目拒绝；提供历史资产认领脚本 | P1 |
| API Key 管理 | 创建/吊销/轮转，绑定项目+模型+限流 | 创建/吊销/项目/模型白名单/限流/预算 | 缺轮转（双 Key）与过期时间；Scope 检查已存在 | `internal/gateway/security.go`、`internal/logic/governance_logic.go` | 增加 `expires_at`、`rotate` API（生成新 Key 并设旧 Key 宽限期） | P1 |
| 审计日志 | who/what/when/where/result，防篡改，导出 | 读操作审计中间件 + 写操作审计 + 客户端 IP 校验；AuditView | 防篡改（哈希链/WORM）与导出功能未确认落地 | `internal/handler/routes.go`、`internal/logic/auditlogic.go`、`web/src/views/AuditView.vue` | 增加审计导出 API；对审计表增加按日哈希链或外部 WORM 存储 | P1/P2 |
| 数据脱敏 | 日志/展示敏感数据脱敏 | 错误响应脱敏上游地址、API Key 不回显；KeyHash 清空 | 日志中请求体/工具参数脱敏策略不统一 | `internal/gateway/embeddings.go`、`gateway.go`、`security.go` | 建立统一 `redact` 工具函数（key/token/password/手机号）并在日志与审计写入前调用 | P2 |
| 配额管理 | 项目级 Token 预算/调用次数/GPU 时 | API Key/项目 RPM/TPM/日预算/并发 + 模型 RPM；429 细分 code；模型目录限流 | 配额状态为单进程内存，多副本不一致；无 GPU 时配额；无预算预警通知 | `internal/gateway/security.go`、`gateway.go`、`internal/gateway/quota/` | 用 Redis 原子计数/Lua 脚本替代/同步内存配额，实现跨副本一致；增加 GPU 时统计任务与预算告警 | P1 |

## 4. 全量回归结果（第 20 轮后）

- 后端：`go build -mod=vendor ./...` 通过；`go vet -mod=vendor ./...` 通过；`go test -mod=vendor -count=1 ./...` 全绿（`internal/auth`、`bootstrap`、`cache`、`config`、`gateway`、`quota`、`semcache`、`grpcx`、`handler`、`k8s`、`limiter`、`logic`、`mapping`、`metrics`、`mlflow`、`model`、`ports`、`provider`、`ratelimit`、`store`、`swagger`、`util`、`webhook`、`worker`、`migrations`、`tests`、`tests/integration` 均通过）。
- 前端：`vue-tsc -b && vite build` 通过（`vite 6.4.6`，7.66s，仅既有 `codemirror` 等 chunk >500kB 告警）；`vitest run` 21 个测试文件、101/101 用例通过。
- 兼容性说明：`GatewayClient` 接口新增 `EmbeddingsHandler() http.HandlerFunc`，当前仓库内唯一实现 `svc.GatewayClient` 已更新，测试全绿；未来新增 mock 实现需补该方法。
- Embeddings 启用前置：当前 `configs/config.yml` 未预置可路由 embedding 模型，需配置 `gateway.providers`/`gateway.models`（如本地 vLLM embedding 服务或云端 OpenAI 兼容 embedding 端点）后 `/v1/models` 才会展示并可调用。

## 5. 20 轮后仍存的主要缺口与下一阶段建议（按优先级）

### P0（阻塞可用性/安全，需在上线前完成）
1. **生产部署配置与密钥**：确认生产 `APP_ENV=production` 生效；数据库口令、JWT secret、网关 API Key 使用 Secret 注入，不使用仓库默认值。
2. **多副本配额一致性**：当前配额/限流状态主要存于单进程（`internal/gateway/security.go` 的 states / modelRateEvents），多副本部署会出现各副本独立计数，导致实际配额放大；上线多副本前应切换 Redis 原子计数或部署为单副本网关。
3. **生产文档/指标暴露面**：`/metrics`、`/swagger/`、`/api/v1/openapi.json` 当前免鉴权；应通过 Ingress 内网限制或配置开关在生产关闭/加鉴权。

### P1（功能缺失 MVP）
1. 模型广场跨模型对比页（目录字段 + 近 7 天延迟/成本聚合）。
2. 项目成员共享项目列表与项目角色细粒度权限映射。
3. API Key 轮转/过期与审计日志导出。
4. RAG/知识库 MVP：文档上传（txt/md/pdf）→切片→pgvector 向量化→混合检索→引用回答。
5. 数据集管理 MVP：MinIO 上传 JSONL/CSV、预览、版本；导出 JSONL/Parquet。
6. 训练微调产品化：`fineTuneType`、`datasetVersionId`、DeepSpeed/FSDP 模板与校验、训练指标曲线/ETA、checkpoint 保留策略与自动探测 resume、训练完成自动部署开关。
7. 推理服务产品化：前端补齐自动扩缩/灰度比例与阈值配置、GPU/资源/引擎模板表单；补模型/服务维度 P50/P95/P99/TTFT/TPOT 面板、GPU 利用率采集、AI 辅助/vLLM 面板与 SLO burn-rate 告警；补 Ingress/公网端点模板与 API Key 轮转。
8. 调用链增强：span 补 project/model/token/latency 属性，日志带 trace_id，用量日/月/模型/Key 聚合 API。

### P2/P3（增强优化，仅记录）
- 能力标签/模型类型前端筛选、参数预设与 Playground 历史会话、成本趋势图、日志集中检索（Loki/ES）、数据标注平台、Bayesian 超参搜索、RLHF、语义缓存向量化、模型版本 alias 自动路由、审计哈希链/WORM。

## 6. 部署建议

1. **配置**：保持 `configs/config.yml` 的 `environment: "development"` 仅用于本地；生产通过 `APP_ENV=production` 注入，启动时自动执行 `validateProductionGuards` fail-fast。
2. **数据库迁移**：按顺序执行 `migrations/042_security_p0_multitenant.sql`（如未执行），确认 `project_members` 表与资产归属列存在；历史无归属资产默认仅 admin 可见，先盘点认领再开放给项目成员。
3. **网关单副本过渡**：在 Redis 化配额/限流完成前，API 网关（`/v1/*`）保持单副本或会话粘性，避免 RPM/TPM/预算多副本独立放行。
4. **Embeddings 配置**：在 `gateway.providers` 添加 OpenAI 兼容 embedding 服务（如本地 vLLM `/v1/embeddings`），在 `gateway.models` 添加对应模型别名并设置 `modelType: embedding`、`capabilities: [embedding]`、`rateLimitRpm`，再通过 `/v1/models` 验证。
5. **安全入口**：TLS 在 Ingress/反向代理终结并透传 `X-Forwarded-Proto: https`，使 HSTS 生效；`/metrics`、`/swagger/`、`/api/v1/openapi.json` 通过内网/网关策略限制来源；确认 `Auth` 使用强随机 secret。
6. **前端**：运行 `npm run build` 后交付 `web/dist`，构建产物包含模型广场筛选、版本徽标、规格详情等本轮改动。
7. **观测**：部署更新后的 Grafana Dashboard 与 `deployments/alerting-rules.yml`，确认 `llm_*` 指标有数据；`internal/metrics/deployment_contract_test.go` 可作为 CI 门禁防止指标名漂移。
---

## 7. 后续迭代（第 21–28 轮，2026-12-28 续）

用户批注“仍待后续迭代的重点缺口”后继续按“磁盘源码核验 → 最小改动 → 定向测试 → 全量回归 → 日志追加”闭环执行 8 轮：

| 轮次 | 主题 | 主要文件 | 验证 |
|---|---|---|---|
| 21 | 成员共享项目列表与项目名访问（`ListProjectsForUser`、`accessibleProjectNames`、成员放行） | `internal/store/{interfaces,project}.go`、`internal/logic/{projectlogic,authz,governance_logic,inferencelogic}.go`、相关测试 | `go test ./internal/store ./internal/logic` 通过 |
| 22 | 模型广场跨模型对比（最多 3 个模型，对比抽屉） | `web/src/views/ModelMarketView.vue` | `vue-tsc + vite build` 通过 |
| 23 | API Key 轮转（策略继承、立即吊销/1h/1d/7d 宽限期、失败补偿、审计、前端弹窗与过期时间列） | `internal/{store,logic,handler,types,auth,swagger}`、`web/src/views/ApiKeysView.vue`、`web/src/shared/{api,endpoints,types}` | 定向 Go 测试 + 前端构建通过 |
| 24 | 项目成员角色细粒度映射（admin/developer/viewer 写权限矩阵；修复成员可更新/删除项目越权；viewer 禁止签发 Key/归档） | `internal/store/{interfaces,project}.go`、`internal/logic/{authz,projectlogic,governance_logic,modelversionlogic}.go`、`project_members_test.go` | 定向 Go 测试通过 |
| 25 | 推理服务前端产品化（创建/编辑自动扩缩阈值与 min/max 副本、发布新版本弹窗、灰度观察抽屉） | `web/src/views/InferenceView.vue`、`web/src/shared/{types,api/endpoints}.ts` | 前端构建通过 |
| 26 | 模型维度 TTFT/TPOT P99 面板 + SLO 多窗口 burn-rate 告警（可用性 99.9%、延迟 2s/95%） | `deployments/grafana/dashboards/compute-platform.json`、`deployments/alerting-rules.yml` | `go test ./internal/metrics` 契约校验通过 |
| 27 | 训练微调产品化（finetune_type/lora 校验与 MLflow tags、微调表单与 YAML 生成、Checkpoint/Spot 表单、监控抽屉指标曲线） | `internal/logic/traininglogic.go`、`training_config_validation_test.go`、`web/src/views/TrainingView.vue`、`web/src/shared/{types,api/endpoints}.ts` | 定向 Go 测试 + 前端构建通过 |
| 28 | `/metrics` Bearer Token 与 Swagger/OpenAPI 生产访问控制（生产无 token fail-closed，文档默认生产关闭） | `internal/config/config.go`、`internal/handler/{observability_gate,routes}.go`、`configs/config.yml` | `go test ./internal/config ./internal/handler` 通过 |

**阶段全量回归（第 28 轮后）**：
- `go build -mod=vendor ./...`、`go vet -mod=vendor ./...`、`go test -mod=vendor -count=1 ./...` 全绿；
- 前端 `npx vue-tsc -b && npx vite build` 通过（仅既有 chunk 体积告警），`npx vitest run` 21 个文件 101/101 通过。

**截至第 28 轮仍未落地的主要缺口（后续优先级）**：
1. P1：RAG/知识库/Agent/Workflow 完整链路（文档上传→切片→pgvector→混合检索→重排→生成、Function Calling 工具注册、DAG 编排）尚未实现；需引入 pgvector/embedding 服务与前端编排页。
2. P1：数据集管理（MinIO 上传 JSONL/CSV/Parquet、预览、版本、标注、导出格式转换）尚未实现。
3. P1：网关配额/限流仍主要为进程内状态，多副本部署前需 Redis 原子化（或保持单副本过渡）；模型级 P95/P99/TTFT 目前以 Prometheus/Grafana 为主，平台内实时图表可继续补齐。
4. P2/P3：训练超参搜索（网格/随机/Bayesian）与 ETA、checkpoint 清理策略、模型自动部署开关、Ingress 公网端点模板、日志集中检索（Loki/ES）、成本趋势与预算预警、审计哈希链、调用链 span 业务属性增强等。

**部署提醒**：生产启用 `/metrics` 需设置 `OBSERVABILITY_METRICS_TOKEN` 并在 Prometheus 配置 Bearer token；未设置时 `/metrics` 返回 403、Swagger/OpenAPI 返回 404，属预期 fail-closed 基线。
---

## 8. 第 29 轮续（2026-12-28）：推理网关生产化增强

在完成 21–28 轮后，基于网关逐行审阅落地以下改造（默认配置向后兼容）：

- **P0**：修复 `internal/gateway/quota/quota.go` `checkRedis` 拒绝分支项目日/月预算预留泄漏；模型级 RPM 迁入 Redis Lua（`quota:modelrpm:*`），Redis 故障降级内存窗口。
- **P1 预算**：新增月 token 预算、日/月成本预算（`INCRBYFLOAT` 结算）、软限比例（默认 80%）与去重告警回调（日志 + `llm_budget_soft_limit_total` + 可选 `budgetAlertWebhookUrl` SSRF 安全 Webhook）。
- **P1 路由**：`routingStrategy` 支持 `priority`/`weighted`（平滑加权轮询）/`least_latency`（provider EWMA）/`lowest_cost`；`PlaygroundCall` 统一走 `orderRoutes`；`X-Provider` 覆盖保留。
- **P1 熔断**：`BreakerOptions` 支持滑窗错误率异常检测（默认 30s/≥10 样本/20%）、429 短冷却（5s）、半开失败指数退避（上限 300s）、最大驱逐比例（默认 50%）；`RecordFailureStatus` 区分 429 与 5xx。
- **P1 灰度**：`canaryGuard` 改滑动时间窗口（`canaryWindowSeconds` 默认 60s），按项目/类型去重统计。
- **P1 可观测**：`StatsSnapshot` 新增 P50/P99、TTFT/TPOT P95、错误率、近 10s QPS；新增 `llm_cache_saved_tokens_total`、`llm_usage_write_errors_total`、`llm_budget_soft_limit_total` 指标并接入缓存命中与异步落库失败路径。
- **P1 多租户**：`X-Project-Id` 跨项目需 `AllowedProjects` 显式授权；API Key 缓存失效通过 Redis Pub/Sub 同步到多副本。
- **验证**：全量 Go build/vet/test、相关包 `-race`、前端 vitest（101/101）与 vite build 均通过。
- **仍未覆盖（P2/后续）**：预算超额 FallbackModel 降级、Embedding 语义缓存/主动失效 API、Hedge Request、多副本共享熔断状态、Handler 插件链拆分。