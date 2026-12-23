# 阶段 C（Mini Inference Platform）技术优化与架构升级方案

> 基线版本：commit `f3cefcf`（InferenceService CRD/Controller + OpenAI 兼容推理网关 + vLLM + Mock 推理后端 + Prometheus/Grafana）
> 文档定位：面向「LLM 推理平台 / AI Infra / ML Platform / LLM Gateway 工程师」求职的技术升级与包装执行方案
> 环境约束：本机仅 7.6GB 内存 / 6GB 显存（GTX 1660 SUPER），**后续只写代码与轻量本地测试，不默认新增常驻容器**；重型组件以代码/配置/可选 profile 形式提供，验证优先使用 `httptest`、client-go fake client、Prometheus 内存指标或已有单容器栈；真实厂商能力通过 HTTPS API 接入（需用户自备密钥，可选 smoke）。

---

## 1. 结论摘要与前提校正

**前提事实核对（重要）**：当前仓库阶段 C **尚未包含**百炼（DashScope）、火山引擎方舟（Ark）或其他大模型厂商平台的实际集成代码、配置或密钥；阶段 B 优化方案中的 A1「多厂商 LLM 统一接入层」也尚未实施，阶段 C 提交 `f3cefcf` 实现的是自建推理底座：

- 自建 vLLM 真实服务（Qwen2.5-0.5B-Instruct，宿主机 GPU 容器）+ Mock OpenAI 兼容后端（kind 集群内验证）
- InferenceService CRD + Controller（Deployment/Service、滚动更新、健康探针、基于延迟/并发/KV Cache 的自定义弹性伸缩）
- OpenAI 兼容推理网关（`/v1/chat/completions`、`/v1/models`）：API Key 鉴权、按模型路由、单模型并发限制/排队 429、SSE 透传、TTFT/TPOT/token 采集
- PG 元数据/请求日志、Prometheus 指标、Grafana 阶段 C 面板、接口与网关集成测试

因此本方案把「**接入并充分利用百炼、火山引擎等主流大模型平台能力**」作为 **P0 必补能力**，与现有自建 vLLM 底盘组成「**自建引擎 + 云厂商弹性供给**」的双供给推理平台；同时按环境约束，不引入需要常驻的重型组件（不默认部署 KEDA/Envoy AI Gateway/KServe/Kubeflow/独立 OTel Collector 等），而是在现有 Go 网关/控制面内以模块化代码、配置与 Mock 契约测试完成能力升级。

> 说明：用户需求第 1 条中「阶段 B」按上下文理解为「阶段 C」；本方案仅针对阶段 C（推理平台）做优化升级。

**一句话升级主线**：

> 从「单模型 vLLM + 基础推理网关」升级为「**自建 vLLM 推理底盘 + 百炼/火山/OpenAI 兼容多厂商弹性供给 + 灰度发布/智能路由/降级 + 多租户配额与成本 + 评测驱动发布 + 可观测/SLO 的生产级 LLM 推理平台**」。

**优先级结论**：

| 结论 | 内容 |
|---|---|
| 立即执行（P0） | 多厂商统一接入与路由（百炼/火山/OpenAI 兼容/本地 vLLM/Mock）、网关数据面生产化、灰度/多版本流量治理、可观测与成本、安全与多租户、Model Registry→推理部署闭环、推理评测门禁、测试/文档/求职包装 |
| 差异化执行（P1） | 推理引擎与 GPU 性能优化、弹性伸缩升级、可靠性与混沌、配额计费、语义/Prefix Cache 路由、成本感知高级路由、协议增强 |
| 暂缓/不采纳（P2） | kind GPU Device Plugin/GPU Operator、重型网关/服务网格/KServe 全家桶、自研推理引擎/算子、完整计费系统/控制台、多区域多云容灾 |

---

## 2. 现状基线（commit f3cefcf）

**已具备（且已在前序容器环境中跑通验证）**
- **推理控制面**：`InferenceService` CRD（`serving.compute.io/v1alpha1`）与 Controller（`internal/k8s/inference_controller.go`）
  - `backend=k8s`：渲染 Deployment（readiness/liveness 探针、RollingUpdate `maxUnavailable=0/maxSurge=1`、模板 hash 驱动滚动更新）+ Service（NodePort/ClusterIP）；Pod 故障由 Deployment 恢复
  - `backend=external`：健康探测外部端点（如宿主机 GPU 上的真实 vLLM）并回写状态
  - 自定义弹性伸缩：结合网关侧 p95 延迟、入口并发、空闲时间与推理引擎 `/metrics` 的 `vllm:gpu_cache_usage_perc`，在 `minReplicas..maxReplicas` 带冷却期扩缩容，CRD status 记录 `lastScaleReason`
- **推理数据面**：`internal/gateway` OpenAI 兼容入口
  - `POST /v1/chat/completions`、`GET /v1/models`；API Key（Bearer / X-API-Key）鉴权
  - 按请求 `model` 路由到 PG `inference_service`；单模型并发信号量 + 有界排队超时返回 429；SSE 流式透传；客户端断开取消
  - 逐请求采集 TTFT、TPOT、端到端延迟、prompt/completion token、状态码，写 Prometheus 与 `inference_request_log`
- **平台 API/存储**：migration `016_inference.sql`（`inference_service`、`inference_request_log`）；推理服务 submit/list/get/update/delete/scale；`/api/v1/inference/stats`、`/api/v1/inference/requests`
- **运行形态**：vLLM 真实服务（Qwen2.5-0.5B-Instruct，6GB 显存可跑，Turing/XFormers 与 WSL 兼容参数）；`inference/mock_server.py` 提供 OpenAI 兼容 + SSE + vLLM 风格 `/metrics`，用于 kind 内 CRD/滚动更新/自动伸缩端到端验证
- **监控**：Prometheus 抓取平台网关指标与 vLLM 原生指标（`vllm:gpu_cache_usage_perc`、`vllm:num_requests_running/waiting` 等）；Grafana 新增阶段 C 面板（QPS/错误、token 吞吐、TTFT/TPOT P95、端到端延迟 P95/P99、并发/排队、副本数、vLLM KV Cache/引擎队列）
- **测试**：`tests/inference_test.go` 覆盖推理服务提交幂等/校验/更新/扩缩容/删除、网关 API Key 鉴权、`/v1/models` 聚合、SSE 流式转发与 TTFT/TPOT/token 日志采集、非流式转发、未知模型 404

**关键缺口（面试官会直接追问）**
1. **无百炼/火山等厂商实际接入**：没有 Provider Registry/适配器、没有跨厂商路由/降级/A-B/成本对比，无法支撑多厂商叙事
2. **网关仍是单进程数据面**：并发信号量、排队、统计均在进程内；多副本部署时限流与统计不一致；每次请求查 PG；无分布式限流/配额/熔断/重试预算
3. **无发布治理**：CRD 仅支持单版本滚动更新，缺少网关级灰度/金丝雀/蓝绿、按权重/租户/版本分流、自动回滚、灰度期间指标对比
4. **无租户/安全治理**：API Key 是全局静态配置，无项目/租户/权限/配额/预算；推理服务 env 可含敏感信息；无内容安全/PII 脱敏/审计；无 TLS/Secret 引用规范
5. **可观测与成本不足**：指标缺少 provider/engine/version/project 维度；无 token 成本、预算、SLO/错误预算、OpenTelemetry 链路；请求日志未脱敏
6. **推理与模型资产未闭环**：MLflow Model Registry / 训练流水线与 InferenceService 无联动，模型版本上线/回滚仍手工操作
7. **缺少评测门禁**：只有延迟/吞吐指标，没有通过统一网关做质量评测、跨厂商对比与发布前门禁
8. **弹性伸缩信号与部署形态耦合**：自定义 HPA 依赖网关同进程统计；无 scale-to-zero/冷启动缓解；无 prefix-cache 感知路由，缩容可能破坏缓存命中
9. **外部后端能力有限**：`backend=external` 仅单端点健康探测，无多端点负载均衡/多厂商 fallback/自动扩缩容
10. **工程与包装**：无 Controller fake-client 单测、无厂商契约测试、无压测/混沌报告、无 OpenAPI/架构图更新、无面试素材；环境内存/显存有限，后续不启动新容器需以代码与 Mock 验证为主

---

## 3. 双重视角审视

### 3.1 资深面试官视角（技术深度 / 工程可信度）

| 维度 | 现状评分（10） | 加分项 | 扣分项 / 追问风险 | 目标分 |
|---|---:|---|---|---:|
| 产品设计 | 7.0 | 控制面（CRD/Controller）与数据面（网关）分离；部署配置化、版本、模型路由、扩缩容、监控主线清晰；有真实 vLLM + Mock 双后端 | 无多厂商弹性供给/成本路由；无灰度发布产品化；无租户/配额/API Key 生命周期；无评测驱动发布；外部端点能力单一 | 8.8 |
| 技术实现 | 7.5 | 真机跑通 vLLM 流式 + TTFT/TPOT、CRD 滚动更新、基于延迟/KV Cache 的自定义扩缩容、并发限流 429、vLLM 原生指标 | 网关统计/限流单进程；无熔断/重试/分布式协调；无 Prefix Cache 感知；无多版本流量切分；无厂商适配层；Controller 缺 fake-client 单测 | 9.0 |
| 演示亮点 | 7.0 | 真实 LLM 流式输出、TTFT/TPOT 可观测、滚动更新、压测触发自动扩缩容、429 保护可复现 | 仅单模型/单机 GPU；无跨厂商质量/延迟/成本对比；无灰度/降级/预算演示；演示脚本与量化报告缺失 | 8.8 |
| 项目包装 | 6.5 | README/CRD/API/测试/监控面板较完整，已能讲清「推理平台」而非玩具脚本 | 未实现百炼/火山却易在简历夸大；缺 OpenAPI/架构图/benchmark/ADRs；缺 SLO 与量化数据；缺面试 Q&A | 8.8 |

**面试官高频追问清单（必须准备深答）**
1. 为什么自研 `InferenceService` CRD/Controller，而不是直接用 Deployment/KServe？控制面与数据面谁是真相源？PG 与 CRD 如何防脑裂？
2. 推理网关为什么不用 Envoy/Nginx/API Gateway？流式 SSE 场景下普通反向代理会踩哪些坑（缓冲、超时、重试、连接断开）？
3. TTFT/TPOT 如何定义和采集？流式 chunk 计数 vs `usage` 哪个准？首 token 是否包含排队与 prefill？
4. 并发限流与排队怎么做？为什么队列超时要返回 429？多副本网关如何做分布式限流/配额？
5. 自定义 HPA 与 K8s HPA/KEDA 的差异？为什么要看 KV Cache/队列而不是只 CPU？缩容时如何避免抖动和缓存失效？
6. vLLM 的 PagedAttention、Continuous Batching、Prefix Caching、Chunked Prefill、TP/量化/speculative decoding 原理与调优取舍？
7. 模型滚动更新如何做到零 5xx？readiness/terminationGracePeriod/preStop/网关摘流如何配合？
8. 灰度发布/多版本流量切分怎么设计？如何根据指标自动回滚？如何对比 canary 与 stable 的 TTFT/TPOT/错误率/质量？
9. 如何接入百炼/火山方舟并屏蔽差异？OpenAI 兼容接口有哪些“不兼容”细节（model/endpoint 命名、usage、流式结束、错误结构、限流码、上下文缓存参数）？
10. 本地 vLLM 与云厂商如何做 fallback/burst/成本路由？重试何时安全（幂等/首字节前）？熔断如何避免雪崩？
11. Token 成本如何核算与对账？如何做预算/配额/多租户隔离？429 与 402 的语义如何区分？
12. 如何做推理评测与发布门禁？LLM-as-judge 偏差、数据集污染、线上 SLO 与离线质量如何统一？
13. 模型版本如何与 MLflow Model Registry、S3 产物联动上线/回滚？如何保证 checkpoint → 推理服务一致？
14. 安全：API Key 如何存储/轮换？Prompt 注入、PII、越狱、输出长度限制如何防护？日志如何脱敏？
15. 系统容量与 SLO：如何估算 QPS/并发/token 吞吐/显存/KV Cache 容量？P99 延迟与队列长度的关系？指标如何做 SLO/错误预算？

### 3.2 HR / 招聘决策视角（匹配度 / 简历转化）

- **目标岗位**：LLM 推理平台工程师、AI Infra 工程师（初级/中级）、ML Platform 工程师、LLM Gateway / 大模型应用基础设施工程师
- **高匹配关键词（当前已可写）**：Kubernetes Operator（CRD/Controller）、vLLM、OpenAI 兼容网关、SSE 流式、TTFT/TPOT、KV Cache、自动扩缩容、滚动更新、Prometheus/Grafana、Go、PG
- **高匹配关键词（升级后补齐）**：百炼 DashScope、火山引擎方舟 Ark、多模型路由、主备降级/熔断、灰度发布/金丝雀、Token 成本治理、多租户配额、Prompt Cache、语义缓存、模型评测门禁、OTel、SLO
- **HR 关注点**：项目是否“可讲清业务价值 + 个人主导 + 有量化结果”；目前缺少跨厂商对比、成本节省、SLO、故障恢复与发布治理证据
- **风险点**：若声称“已集成百炼/火山”但仓库无代码/无运行记录，深挖即失分；必须坚持「先落地/有证据，再包装」
- **包装原则**：
  - 明确区分「自建 vLLM 推理底盘」「云厂商弹性供给」「统一网关/治理」三部分贡献
  - 所有 `<实测值>` 必须来自仓库脚本、Go benchmark、Prometheus 查询或真实厂商 smoke 记录
  - 受本机资源限制，强调「代码级设计 + Mock 契约测试 + 可选云 API」验证方式，不虚构大规模压测

---

## 4. 优化建议清单

> 成本刻度：S = 小（单模块改造 + 测试），M = 中（跨层改造 + 联调），L = 大（新子系统 + 外部依赖）
> 优先级：P0 = 本迭代必须完成；P1 = 形成差异化；P2 = 暂缓/不采纳
> 环境约束：不默认新增常驻容器；优先复用现有 Go 进程/PG/Redis，外部依赖以可选配置提供

| 编号 | 优化方向 | 具体措施 | 预期收益 | 成本 | 优先级 | 决策 |
|---|---|---|---|---|---|---|
| A1 | 多厂商模型统一接入与路由 | Provider Registry + 适配器：`bailian`（DashScope OpenAI 兼容）、`volcengine_ark`（方舟 v3 OpenAI 兼容）、`openai_compatible`、`local_vllm`、`mock`；统一 chat/stream/embeddings/usage/错误模型；模型目录（别名、能力标签、上下文长度、价格、RPM/TPM、权重、fallback 链）；支持 endpoint/接入点 ID、上下文缓存/prefix cache 参数、批量/异步任务扩展点 | 补齐百炼/火山硬伤；本地 vLLM 与云端互为 burst/fallback；跨厂商 A/B 与成本对比 | M | P0 | **采纳** |
| A2 | 网关数据面生产化 | 路由缓存避免每请求查 PG；API Key/项目维度限流与配额（Redis Lua 原子计数，单进程可退化内存）；重试预算/幂等；熔断与主备降级（含“首字节前才可切换”约束）；多端点 LB（轮询/权重/最少在途）；多副本网关状态一致；优雅下线/drain + readiness/liveness；流式解析容错与 token 回退估算；`/v1/completions` 等协议补齐 | 从“演示网关”升级为可多副本部署、抗抖动、可观测的生产数据面 | M–L | P0 | **采纳** |
| A3 | 灰度发布与多版本流量治理 | InferenceService 增加 `versions[]`/`trafficSplit`（stable/canary 权重、按 header/租户/API Key 分流）；Controller 管理多版本 Deployment 或版本别名；网关按权重路由并回写版本响应头；支持 canary 自动门禁（错误率/延迟/评测）与一键回滚；支持 canary 目标为外部厂商模型（如本地 vLLM v1 + 百炼 Qwen v2） | 展示生产级 LLM 发布能力；支持模型升级与本地/云灰度对比 | M | P0 | **采纳** |
| A4 | 可观测性与成本治理 | 指标标签增加 provider/engine/model/version/status/stream/key_id/project；TTFT/TPOT/端到端直方图与 SLO 面板；模型单价目录 + `inference_usage` Token/成本台账；OpenTelemetry trace（可选导出器，不强制部署 Collector）；请求日志脱敏与采样；预算/成本告警 | 面试最有说服力的“生产化/降本”证据；可量化成本与 SLO | M | P0 | **采纳** |
| A5 | 安全与多租户治理 | API Key 表（哈希存储、前缀、项目、scope、状态、过期、RPM/TPM/预算）替代全局静态 Key；平台签发/吊销 API；InferenceService 敏感值改 Secret 引用/脱敏视图；输入输出长度与 token 上限；可选 Prompt 注入/PII 规则插件；审计日志复用现有 audit；TLS/转发头规范（部署文档） | 消除明文密钥与越权风险；支撑多租户/多团队叙事 | M | P0 | **采纳** |
| A6 | 模型资产到推理部署闭环 | 打通阶段 B MLflow Model Registry/训练流水线：模型版本进入 Staging/Production 或流水线注册后，自动创建/更新 InferenceService（本地镜像/Checkpoint URI 或厂商精调接入点）；记录 `modelVersionRef` 与血缘；支持上线前评估、回滚上一版本、模型卡展示 | 阶段 B+C 串成完整 MLOps 闭环，差异化亮点 | M | P0 | **采纳** |
| A7 | 推理评测与发布门禁 | 通过统一网关对 Golden Set 做离线评测（准确率/规则分/可选 LLM-judge、TTFT/TPOT、成本），支持本地 vLLM vs 百炼 vs 火山对比；结果写 MLflow 与评测表；canary 发布前/中做质量与 SLO 双门禁，不达标自动回滚 | 把“模型能上线”变成“可证明可上线”；支撑跨厂商选型 | M | P0 | **采纳** |
| A8 | 演示/文档/测试与求职包装 | OpenAPI、架构图、ADR、benchmark 报告、3 分钟 demo 脚本（支持无容器 Mock 模式）；Controller fake-client 单测、厂商契约测试、SSE/并发/取消/429 测试、`-race` 与覆盖率门禁；简历 STAR 素材与面试 Q&A | 提升工程可信度与面试转化率；适配本机资源约束 | S–M | P0 | **采纳** |
| B1 | 推理引擎与 GPU 性能优化 | vLLM 调优：chunked prefill、prefix caching、CUDA graph/WSL 兼容、max-model-len/显存比例、AWQ/GPTQ/FP8 量化（硬件允许时）、speculative decoding、TP 多卡/多模型；对比 SGLang；固化 benchmark 脚本（TTFT/TPOT/QPS/显存/冷启动） | 体现推理底层理解与性能调优能力 | M | P1 | **部分采纳**（6GB 显存只做可落地项） |
| B2 | 弹性伸缩与调度升级 | 解耦扩缩容指标源（Prometheus/Redis 共享网关统计，避免依赖同进程）；支持队列深度/延迟/KV Cache/GPU 利用率多信号与稳定窗口；scale-to-zero + warm pool 缓解冷启动；缩容时 prefix-cache 感知摘除；文档化与阶段 D GPU 调度边界 | 修复当前统计耦合；更接近生产弹性伸缩 | M | P1 | **采纳** |
| B3 | 可靠性与混沌工程 | Mock Provider 注入 429/5xx/超时/慢响应/流式中断；杀网关/重启 Controller/PG/Redis 不可用/vLLM OOM 模拟；验证重试、熔断、降级、无孤儿资源与恢复；输出混沌报告 | “高可用”从口号变为可复现证据 | S–M | P1 | **采纳** |
| B4 | 多租户配额与计费 | API Key/项目维度的日/月 Token 预算与 RPM/TPM 限流；模型单价表计价；台账查询/导出；超限 429/预算告警；不做发票/复杂财务系统 | 成本治理与多租户落地；可讲 FinOps | M | P1 | **采纳（简化版）** |
| B5 | 语义缓存与 Prefix/KV Cache 路由 | 精确响应缓存（hash prompt+params+model+version，Redis）+ 可选语义缓存（Embedding 相似度、TTL、仅低温度非敏感场景）；Prefix Cache 感知路由（同前缀粘性到同一副本）；透传百炼/火山上下文缓存参数 | 显著降低 TTFT/成本，体现对推理缓存的深度理解 | M | P1 | **部分采纳**（语义缓存可选开关） |
| B6 | 高级路由与成本优化 | 能力标签路由（tools/vision/长上下文/embedding）；成本/延迟/健康度加权；小模型先试 + 大模型兜底；按 API Key/项目允许模型白名单；本地→百炼→火山 fallback chain；A/B 实验分流 | 多厂商能力最大化；成本/延迟最优路由 | M | P1 | **采纳** |
| B7 | 推理协议增强 | 补齐 `/v1/completions`、`/embeddings`、tools/function calling 透传、OpenAI 错误结构、`stream_options.include_usage` 兼容、Batch/异步任务扩展点（百炼/火山批量推理） | 提升 OpenAI 兼容完整度；支持更多模型类型与离线批量 | S–M | P1 | **部分采纳** |
| C1 | kind GPU Device Plugin/GPU Operator | kind 集群内 GPU 调度与设备插件改造 | 更贴近 GPU 集群 | L | P2 | **暂缓**（阶段 D；当前资源不允许） |
| C2 | 重型网关/服务网格/KServe 全家桶 | 默认部署 Envoy AI Gateway/Istio/KServe/llm-d/SGLang Router | 生态组件熟悉 | L | P2 | **不采纳**（7.6GB 内存不允许，仅写对比 ADR） |
| C3 | 自研推理引擎/CUDA 算子 | 重写 PagedAttention/自定义 kernel | 底层算法深度 | L | P2 | **不采纳**（偏离平台工程定位） |
| C4 | 完整计费系统/控制台 UI | 账单、发票、前端控制台 | 商业化展示 | L | P2 | **不采纳**（只保留简化 Token 预算与 API） |
| C5 | 多区域多云容灾/合规全套 | 跨 region 双活、完整等保/合规审计 | 企业级容灾 | L | P2 | **暂缓**（写架构设计，不做运行验证） |

---

## 5. 可行性评估与执行路径

### A1 多厂商模型统一接入与路由（采纳，P0，可行性：高）

**执行路径**
1. 新增 `internal/provider`（或扩展 `internal/gateway` 内部包）：定义统一接口
   - `Chat(ctx, ChatRequest) (ChatResponse, error)`、`ChatStream(ctx, ChatRequest) (Stream, error)`、`Embeddings`（可选）、`ListModels`、`Health`
   - 统一 `Usage{PromptTokens, CompletionTokens, TotalTokens, CachedTokens?}`、统一错误模型（`Auth/InvalidRequest/RateLimited/Timeout/UpstreamUnavailable/ContentFiltered` + HTTP 状态映射 + 厂商原始 error code 保留）
2. 适配器实现：
   - `bailian`：DashScope OpenAI 兼容端点（配置化 `baseUrl`、模型目录、API Key 来自 env/Secret；兼容流式 `usage`、上下文缓存等扩展参数透传）
   - `volcengine_ark`：方舟 v3 OpenAI 兼容端点（支持 `model` 填模型名或推理接入点 `ep-xxx`；适配其限流/错误码）
   - `openai_compatible`：覆盖 DeepSeek/智谱/Moonshot/自建 OpenAI 兼容服务
   - `local_vllm` / `k8s_inference`：复用已实现的 vLLM/CRD Service 路由
   - `mock`：支持注入延迟/TTFT/Token/错误码/流式中断，用于 CI 与离线演示
3. 模型目录与配置（`configs/config.yml` + env 引用密钥，禁止明文入库/入 CRD）：
   - `providers[]`：name、type、baseUrl、apiKeyEnv/secretRef、timeout、健康检查、熔断参数、enabled
   - `models[]`：alias（对外 `model` 名）、provider、upstreamModel/endpointId、capabilities、contextWindow、pricing（输入/输出/缓存 token 单价）、rateLimits、weight、priority、fallbackChain
   - 路由规则：精确模型名 → 候选 provider 列表（本地优先/云端兜底/成本优先/显式 alias）；请求头支持 `X-Provider` 强制调试（可限制权限）
4. 平台 API：`GET /api/v1/llm/providers`（脱敏）、`GET /api/v1/llm/models`、`POST /api/v1/llm/providers/:name/probe`（连通性探活，限制管理员权限）
5. 契约测试：`httptest` 模拟百炼/火山成功、流式、429、5xx、超时、畸形响应，断言统一 usage/错误映射与回退行为；真实调用通过可选环境变量 smoke，不进入默认测试路径

**风险与对策**：无 API Key → Mock 默认可用 + 契约测试覆盖；厂商 endpoint/模型名/价格变化 → 全部配置化模型目录；不同厂商流式/usage 字段差异 → 适配器归一化 + 对账测试；密钥泄露 → 仅 env/Secret 引用 + 日志脱敏测试。

### A2 网关数据面生产化（采纳，P0，可行性：中高）

**执行路径**
1. 路由/配置缓存：网关内存缓存 PG 中 Running 服务列表（TTL 1–2s + 版本号/事件失效），避免每请求查库；模型目录与 API Key 同样缓存
2. 分布式并发/限流（可选 Redis，单进程自动退化为内存）：
   - Redis Lua 原子脚本维护每模型/每 API Key 在途计数、RPM/TPM 滑动窗口与队列令牌；lease 超时释放防泄漏
   - 现有单进程信号量保留为无 Redis 的降级路径；网关多副本共享同一 PG/Redis 状态
3. 弹性与容错：上游超时分级（连接/首字节/整体）；幂等重试仅限“首字节前 + 可重试错误（429/502/503/504）”；每请求重试预算 + 退避；熔断器（closed/open/half-open，按 provider/model 维度）；fallback chain 与健康探测；流式开始后不可重试，返回规范错误/中止事件
4. 多端点负载均衡：Provider 配置多个 endpoint/region/权重；策略支持 round_robin、weighted、least_inflight、latency_aware（基于最近窗口）；`external` InferenceService 支持 endpoints 列表
5. 生命周期与协议细节：网关 `/healthz`、`/readyz`；`SIGTERM` 先摘流（readiness 失败）等待在途完成/超时强制；请求体上限、`max_tokens` 上限、超时上限；SSE 逐行解析兼容 CRLF/多行 data/厂商差异；无 usage 时使用 tokenizer/估算回退并标记来源；补齐 `/v1/completions`（可选 `/v1/embeddings`）
6. 可观测埋点：每次尝试（attempt）记录 provider、upstream 延迟、重试次数、fallback 标记；请求日志补 provider/模型版本/usage 来源

**注意**：当前 `internal/gateway` 的 limiter/stats 为进程内实现；若网关与 Controller 分离部署，自定义 HPA 统计需改为 Prometheus/Redis 共享（见 B2）。本机资源受限时优先保持单进程集成部署，但代码需支持多副本语义。

### A3 灰度发布与多版本流量治理（采纳，P0，可行性：中高）

**执行路径**
1. CRD 演进：`InferenceServiceSpec` 增加 `versions[]`（version、image/args/env 或 external endpoint、weight、ready）或新增 `InferenceServiceRevision` 子资源；兼容现有单版本字段（默认生成一个 stable version）
2. Controller：为每个版本维护 Deployment/Service（或通过 label `serving.compute.io/version` 区分），发布新版本时旧版本保持运行；status 汇总每版本 ready/endpoint/指标；维护 revision 历史与 rollback 命令
3. 网关灰度：
   - 模型流量分配：`stable/canary` 权重（如 90/10），支持按 `X-Canary: true`、header、API Key/项目、用户 hash 粘性分流
   - 响应头回写 `X-Model-Version`、`X-Provider`、`X-Canary`；请求日志/指标记录 version，便于对比
   - 外部厂商作为版本目标：可将 canary 指向百炼/火山模型，实现“本地 vLLM 稳定 + 云端新模型灰度”
4. 自动门禁与回滚：canary 评估窗口内比较 stable/canary 的错误率、TTFT/TPOT P95、成本与离线评测分数；超阈值自动将 weight 置 0/回滚（记录事件与告警）；支持人工确认推进 100%
5. 验收：同一模型 v1/v2 按权重分流且指标可按 version 分组；`PUT` 新版本不中断旧版本服务；回滚后流量回到旧版本；非 k8s 的外部端点也可做多版本权重切换

### A4 可观测性与成本治理（采纳，P0，可行性：高）

**执行路径**
1. 指标扩展（保持低基数，避免把请求 ID/prompt 加入 label）：
   - `inference_requests_total{provider,engine,model,version,status,stream}`
   - `inference_ttft_seconds`、`inference_tpot_seconds`、`inference_request_duration_seconds` 增加上述维度（可按需在调用层写入）
   - `inference_tokens_total{provider,model,type}`（prompt/completion/cached）、`inference_cost_total{provider,model}`、`inference_fallbacks_total`、`inference_circuit_state`
   - 现有 `inference_inflight_requests`、`inference_queue_depth`、`inference_service_replicas` 保留并对齐 Redis 计数
2. 数据模型：migration `017_gateway_governance.sql` 可包含 `api_key`、`inference_usage`（request_id、provider、model、version、key_id、project、prompt/completion/cached tokens、unit prices、cost、latency、ttft、tpot、status、created_at）；或先扩展 `inference_request_log` 加 provider/version/key_id/cost 字段（兼容旧数据）
3. 成本计算：模型目录价格表（分/百万 token），支持输入/输出/缓存读不同单价；Mock 固定假价格；台账汇总与响应 usage 对账（容差测试）
4. 链路追踪：为每个请求生成 `X-Request-Id`，方案 A 用现有日志字段串联，方案 B 可选 OpenTelemetry exporter（OTLP endpoint 为空则关闭，不强制部署 Collector）；记录路由决策、每次 provider 尝试、重试/降级、流式首字节耗时
5. 日志与隐私：请求日志默认仅记录元数据（不含完整 prompt/响应），可配置采样与脱敏规则（邮箱/手机号/密钥模式）；生产建议脱敏后采样
6. SLO 与 Grafana：按模型/Provider 展示 QPS、错误率、TTFT/TPOT P95/P99、队列/429、fallback 率、成本趋势、缓存命中；可在 Prometheus 规则中定义 SLO burn rate（代码/配置交付，不依赖 Alertmanager 运行）

### A5 安全与多租户治理（采纳，P0，可行性：中高）

**执行路径**
1. API Key 生命周期：migration 新增 `inference_api_key`（id、name、key_prefix、key_hash、project、scopes/model allowlist、rpm_limit、tpm_limit、token_budget、enabled、expires_at、created_by、last_used_at）；创建时一次性返回明文，仅存哈希（SHA-256 + salt 或 bcrypt）；平台 API：创建/列表(脱敏)/吊销；保留 env 静态 key 作为 dev/向后兼容引导
2. 网关鉴权改查 key 元数据（缓存 + 更新失效）：校验 scope/model allowlist、过期、配额；返回标准 401/403/429（`Retry-After`），审计失败请求
3. 敏感配置：InferenceService 支持 `envFromSecretRefs`/`env` 的 `valueFrom.secretKeyRef` 表达（Go 类型与 CRD schema 扩展），API 返回脱敏；vLLM 厂商 API Key 不写入 CRD/PG 明文（如必须存储，使用 K8s Secret 引用或外部 secret manager 占位）
4. 输入输出保护（轻量规则，不引入重型内容安全平台）：
   - 请求体/上下文 token 长度上限、`max_tokens` 上限、并发/排队上限
   - 可配置敏感词/正则 PII 检测与遮罩策略（拒绝/替换/仅记录）；Prompt 注入检测规则（轻量启发式，可选）
   - 可选透传厂商内容安全审核结果（百炼/火山安全字段归一化为 `content_filter` 错误类型）
5. 审计与 RBAC：复用阶段 A 审计日志，记录 key 创建/吊销、推理服务提交/更新/删除/scale、provider 配置变更（不记录密钥）；平台角色补充 provider 管理/配额管理权限
6. 传输与部署：README/部署清单给出 TLS 终止（反代/Ingress/云 LB）与内网 mTLS 建议；本地仅 HTTP 时明确标注；请求超时/连接数限制

### A6 模型资产到推理部署闭环（采纳，P0，可行性：中）

**执行路径**
1. 数据关联：`inference_service` 增加 `model_version_ref`（MLflow registered model name/version 或训练产物 URI）、`source_run_id`、`prompt_version`（可选）；推理请求日志/指标带 version 便于回溯
2. 发布触发：
   - 显式 API：`POST /api/v1/inference-services` 接受 `modelVersionRef` + backend（k8s 镜像/checkpoint URI 或 external 厂商 endpoint）；逻辑校验 MLflow 版本存在并取 model URI/元数据
   - 自动联动（可选开关）：MLflow 模型版本 stage 变更到 Production 或 Pipeline 注册成功后发出事件/回调，自动创建 canary InferenceService（需用户开启自动发布策略，避免意外上线）
   - 本地 vLLM 部署时，将 MinIO/MLflow 模型信息映射为镜像/挂载/Provider 占位（当前模型为 HF 路径，工程上可扩展 `modelSource` 字段）
3. 回滚：保存上一可用 revision/version 引用；`POST /api/v1/inference-services/:id/rollback` 或通过 A3 将流量切回稳定版本；回滚写事件与审计
4. 血缘与 Model Card：推理服务详情聚合 model version、训练 Run、数据集版本、评测结果；提供 `/lineage` 返回链路（可与阶段 B Model Card 对齐）
5. 验收：从模型注册到推理服务可路由全链路有记录；切换/回滚版本后请求指标按版本可见；无 MLflow 时不影响现有推理服务路径（降级兼容）

### A7 推理评测与发布门禁（采纳，P0，可行性：中高）

**执行路径**
1. 评测集与任务：MinIO 中 JSONL（prompt/expected/rubric），任务表 `inference_evaluation`（模型/版本/数据集/样本数/指标/状态/时间）；任务通过网关内部调用或程序内调用 provider（复用网关路由/审计/成本）
2. 指标：规则分（exact match/关键词/正则）、可选 LLM-judge（标明 judge 模型与 bias 说明）、TTFT/TPOT/成本、错误率、拒答率/安全违规率；输出每条样本结果与汇总 artifact（可选写 MLflow Run 关联）
3. 对比与门禁：本地 vLLM vs 百炼 vs 火山横向对比表；canary 前跑小规模评测，未达阈值拒绝推进；canary 后结合线上 SLO/错误率判断是否全量；结果进 API 与 Grafana 注释
4. 轻量化：仅写 Go 评测执行器或复用现有 Task 框架（可选），默认不依赖 GPU/新容器；无厂商密钥时使用 Mock/本地 vLLM 验证流程

### A8 演示/文档/测试与求职包装（采纳，P0，可行性：高）

**执行路径**
1. 文档：本方案、更新 README 的架构图（控制面/数据面/多厂商供给/治理面）、OpenAPI（`docs/openapi.yaml`）、ADR（CRD/Controller 选型、SSE 网关 vs Envoy、自定义 HPA vs KEDA、vLLM vs SGLang、厂商适配层）
2. 演示脚本：`scripts/demo-c.sh` 或 Makefile 目标，提供 **无容器 Mock 模式**（`go test`/内置 mock provider + `go run` 网关）与可选容器/云厂商模式；输出关键 curl、Prometheus 查询、评测对比与成本表
3. 测试门禁：
   - Controller fake client（client-go fake clientset + dynamic fake）：Deployment/Service 创建、版本滚动更新、健康恢复、自动扩缩容决策、删除清理
   - 网关：并发 429、排队超时、SSE 拆分/多行/中途断开、API Key 401/403、未知模型 404、token 回退估算、取消传播、metrics 断言
   - Provider 契约：DashScope/Ark 成功/流式/429/5xx/超时/畸形响应；gateway→provider fallback
   - `gofmt -l`、`go vet`、`go test -race ./...`、新增包覆盖率目标 ≥ 60%
4. 量化材料：benchmark 报告（网关额外开销、QPS/TTFT/TPOT、并发上限、fallback 成功率、自动扩缩容收敛 tick、成本节省）；混沌报告；简历 STAR/面试 Q&A（见第 11 节）

### B1 推理引擎与 GPU 性能优化（部分采纳，P1，可行性：中）

- **落地项**：vLLM 参数固化与实验对比（`max-model-len`、`gpu-memory-utilization`、`--enable-prefix-caching`、chunked prefill、`--enforce-eager`/CUDA graph、xformers/Turing 兼容）；在 6GB 卡上测试 AWQ/GPTQ/FP8（若权重可得且引擎支持）；量化前后 TTFT/TPOT/显存/吞吐对比；基准脚本化输出 JSON/Markdown
- **文档/设计项**：speculative decoding、TP/PP 多卡、多 LoRA、PD 分离、KV Cache 量化/卸载、SGLang 对比；不在 6GB 单卡上硬凑规模数据
- **验收**：相同输入集下记录 baseline 与调优配置的 TTFT/TPOT/QPS/显存；明确每一步收益与代价

### B2 弹性伸缩与调度升级（采纳，P1，可行性：中）

- 解耦统计：将网关流量快照写入 Prometheus 指标或 Redis（当前 `gateway.Stats` 为进程内，Controller 与网关同进程时可读；拆分后必须共享），自定义 HPA 从共享存储查询
- 信号升级：队列深度/排队时间、TTFT 上升、KV Cache 使用率、GPU 利用率（vLLM 指标）多信号；加入稳定窗口/最小停留时间防抖动；扩容快、缩容慢
- 冷启动：支持 `minReplicas=0` 的 scale-to-zero（仅外部/可选场景）+ 预热请求（warm pool）或 readiness 延迟；记录冷启动耗时
- 缓存感知缩容：缩容优先摘除无 prefix cache 命中的副本（若可获取路由统计），避免热点缓存丢失
- 边界：GPU Device Plugin/节点调度留给阶段 D，不在本机强行运行

### B3 可靠性与混沌工程（采纳，P1，可行性：中高）

- 场景矩阵：Mock Provider 注入 429/500/503/超时/慢响应/流式首包后断开；vLLM 容器停止/OOM/端口不可达；网关进程被杀/重启；PG/Redis 短暂不可用；Controller 重启；并发突发打满队列
- 断言：错误映射正确、重试预算不放大故障、熔断快速失败并半开恢复、fallback 成功、无孤儿资源、指标/审计完整、恢复后自动收敛
- 输出：`docs/chaos-report.md`（场景、注入方式、观测指标、恢复结论、改进项）

### B4 多租户配额与计费（采纳简化版，P1，可行性：中高）

- 按 API Key/project 维度：RPM、TPM、日/月 Token 预算；Redis 原子计数/窗口；超限 429（预算耗尽可返回 429/403 并在错误体区分）；预算预警事件
- 计费：基于 A4 模型价格表生成 `inference_usage` 台账；提供按项目/模型/时间聚合 API；与 Prometheus `inference_cost_total` 对账导出
- 不做：复杂账单、发票、支付、多币种财务系统

### B5 语义缓存与 Prefix/KV Cache 路由（部分采纳，P1，可行性：中）

- **精确缓存**：key = hash(model+version+canonical request+参数) → 缓存响应/流式重放；Redis TTL；仅对显式开启的模型生效；支持缓存命中指标与成本节省统计
- **语义缓存（可选开关）**：Embedding（本地小模型或百炼 embedding）计算相似度，阈值 + TTL + 权限隔离；仅低温度/非敏感/白名单场景；严格说明正确性风险与失效策略，不默认开启
- **Prefix Cache 路由**：对相同 system prompt/长前缀的请求按 prefix hash 粘性路由到同一 vLLM 副本；结合 vLLM `--enable-prefix-caching` 提升命中；厂商上下文缓存参数透传（百炼/火山各自字段配置化）
- 评测：相同前缀重复请求场景下对比 TTFT/成本/缓存命中率；验证缓存未串租户/未返回过期内容

### B6 高级路由与成本优化（采纳，P1，可行性：中高）

- 策略：能力标签（tools/vision/长上下文/低成本/高速）→ 候选集合；优先级/权重/成本预算；“小模型先试 + 置信度不足/失败回退大模型”；本地优先、云厂商 burst；fallback chain 可配置（local_vllm → bailian → volcengine_ark）
- 实验：按 API Key/项目/流量比例做 A/B；记录路由决策与结果标签，统一看 TTFT/TPOT/错误率/成本/质量
- 治理：模型白名单与数据合规区域约束（如敏感数据只允许本地 vLLM，禁止路由到外部云厂商）——这是企业推理平台的高价值卖点

### B7 推理协议增强（部分采纳，P1，可行性：高）

- `/v1/completions`、`/v1/embeddings`、tools/function calling 透传字段、OpenAI 标准错误体、`stream_options.include_usage` 对不支持厂商的兼容降级、请求 ID/上游请求 ID 回传
- 批量/异步推理可按厂商能力做配置化扩展点（百炼/火山批量任务），本机不部署额外任务系统，先预留接口与 Mock

### C1–C5（暂缓/不采纳）

- **C1 GPU Operator / kind GPU 调度**：需要重新配置 WSL NVIDIA runtime 与 kind 节点，当前明确不做；留给阶段 D
- **C2 重型网关/服务网格/KServe**：Envoy AI Gateway/Istio/KServe/llm-d/SGLang Router 等内存占用与运维复杂度高，本机 7.6GB 无法承载；不默认部署，仅在 ADR 中对比能力与适用规模
- **C3 自研推理引擎/算子**：定位平台工程，不做 CUDA kernel/推理内核重写
- **C4 完整计费/控制台**：只做简化台账、配额与 API，不做前端控制台/支付/发票
- **C5 多区域多云容灾/合规全套**：方案层面给出路由/密钥/审计边界，不投入多集群实跑

---

## 6. 主流大模型平台能力利用矩阵

| 平台/协议 | 可发挥的平台特性 | 平台落地方式（阶段 C 升级） | 验证/证据 |
|---|---|---|---|
| **阿里云百炼 / DashScope** | OpenAI 兼容推理入口（compatible-mode）、Qwen 全系模型（文本/视觉/Embedding）、流式输出、上下文缓存/前缀缓存、批量推理、模型部署/独占实例接入点、内容安全审核、按 Token 计费与额度 | Provider 适配器 `bailian` 统一接入；作为云端弹性/兜底、跨厂商质量对比、Embedding 语义缓存/评测；模型部署接入点作为 `external` InferenceService 版本；上下文缓存参数配置透传；内容安全结果映射为统一 `content_filter` | Mock 契约测试 + 可选真实 smoke（记录模型、时间、usage、成本）；对比评测表 |
| **火山引擎方舟 / Ark** | OpenAI 兼容 v3 接口、Doubao 系列模型（语言/视觉/推理）、推理接入点（endpoint id）、上下文缓存/前缀缓存、批量推理、精调/蒸馏模型接入、TPM/RPM 配额、调用监控与计费 | Provider 适配器 `volcengine_ark`；支持 `model` 为模型名或 `ep-*` 接入点；作为第二云端 Provider 做主备降级/灰度/A-B/成本路由；配额与限流映射到统一指标 | 同上；故障注入（429/5xx）验证 fallback 与熔断 |
| OpenAI 兼容生态（DeepSeek/智谱/Moonshot 等） | 标准 chat/stream/tools/embeddings 协议，差异化模型与价格 | 只需新增 `providers`/`models` 配置项，复用 `openai_compatible` 适配器与路由策略 | 配置驱动测试，不写死厂商代码 |
| 自建 vLLM（现有） | PagedAttention、Continuous Batching、Prefix Caching、Chunked Prefill、张量并行、量化、原生 `/metrics`（KV Cache/队列/TTFT/TPOT）、OpenAI 兼容 API | 保留为默认主推理底盘与敏感数据本地执行域；通过 A1/A3/A6 纳入统一模型目录与版本流量治理；B1/B2/B5 持续优化 | 已有端到端验证 + 后续 benchmark/混沌报告 |
| SGLang（对比学习，不默认部署） | RadixAttention 前缀复用、高并发调度、结构化输出 | ADR 对比 vLLM/SGLang 架构与适用场景，保留思考深度，不在本机额外常驻部署 | 文档与追问回答质量 |
| 现有平台底座（PG/Redis/Prometheus/Grafana/MLflow/Model Registry） | 状态机、限流/缓存、指标面板、模型版本与实验追踪 | 复用 PG 存 provider/key/usage/eval 元数据，Redis 做分布式限流/缓存，Prometheus/Grafana 做 SLO/成本可视化，MLflow 做模型版本与评测记录 | 复用阶段 A/B 已有测试与面板，不引入新数据库/新重型组件 |

**设计原则**：平台不绑定单一厂商 SDK；核心域模型（InferenceService、Revision、Provider、ModelCatalog、ApiKey、Usage、Evaluation）自主可控；厂商差异收敛在适配器与配置目录中，做到「换厂商不改核心网关、加模型只改配置」。

---

## 7. 分阶段落地时间表（里程碑门禁）

> 以下用批次与出口门禁表示顺序，不绑定具体日历工期；每批可独立提交、评审与演示；遵守「只写代码、不默认启动容器」约束。

| 批次 | 主题 | 关键交付 | 出口验收门禁（Gate） |
|---|---|---|---|
| M0 | 前提纠偏 + 包装基线 | 本方案评审；OpenAPI 初版；README 架构图标注「已实现/规划中」；无容器 demo 脚本骨架；ADR 草稿 | 文档不再声称未实现的百炼/火山集成；现有阶段 C 测试可编译通过；演示脚本 Mock 路径可跑 |
| M1 | 多厂商接入 + 网关生产化 + 观测/安全 | A1 Provider Registry/适配器/Mock；A2 路由缓存、Redis 限流/队列、重试/熔断/fallback、多端点 LB、优雅下线；A4 指标/成本台账/OTel 可选；A5 API Key 哈希/多租户/脱敏；A8 Controller fake-client 单测与网关测试 | Mock 契约测试覆盖百炼/火山成功/流式/429/5xx/超时；网关多副本限流语义测试通过；密钥扫描无明文；`go test -race ./...` 通过；真实厂商 smoke 可选完成并记录证据 |
| M2 | 灰度发布 + 资产闭环 + 评测门禁 | A3 多版本/trafficSplit/canary 自动回滚；A6 Model Registry→InferenceService 发布/回滚/血缘；A7 评测集、对比与发布门禁 | 本地 vLLM v1 与百炼/火山/Mock v2 可按权重灰度且指标按 version 分组；超阈值自动回滚；模型注册→推理路由闭环可追溯；评测结果写入并作为门禁 |
| M3 | 性能/弹性/可靠性/路由差异化 | B1 vLLM 调优与 benchmark；B2 统计解耦与多信号 HPA/稳定窗口；B3 混沌注入与报告；B4 简化配额计费；B5 精确/语义缓存与 Prefix Cache 路由；B6 成本/能力路由与数据合规约束；B7 协议补齐 | benchmark 报告记录网关额外开销、TTFT/TPOT/QPS、扩缩容收敛与冷启动；故障注入全部恢复且无孤儿资源；配额超限 429/成本对账误差符合阈值；缓存命中收益可量化 |
| M4 | 求职闭环定稿 | 更新 README/架构图/OpenAPI/benchmark/混沌报告；3 分钟演示脚本；简历 STAR 与 10+ 追问标准答案；模拟面试 | 所有简历数字可复现；能从控制面/数据面/厂商适配/发布治理/安全成本五层完整讲述；3 轮模拟面试无明显盲点 |

---

## 8. 验收标准

### 8.1 功能验收

| 能力 | 验收标准（可执行判定） |
|---|---|
| 多厂商 Provider 路由（A1） | 配置同时存在 `bailian`、`volcengine_ark`（真实或 Mock）、`local_vllm`、`openai_compatible`；`GET /providers` 脱敏；同一对外模型 alias 可路由到多个候选 provider 并按 fallback chain 切换；Mock 契约测试覆盖成功/流式/429/5xx/超时 |
| 网关生产化（A2） | 路由缓存命中后不查 PG；Redis 模式在双网关实例下并发上限仍准确不超卖；首字节前上游失败可按策略重试/切换，首字节后不重复生成；支持 `/v1/completions`；`SIGTERM` 期间 readiness 失败且在途请求优雅完成；流式无 usage 时回退估算并标记来源 |
| 灰度发布（A3） | `InferenceService` 支持两版本与 90/10 权重；请求日志/指标带 version 且可按版本对比；错误率/延迟超阈值自动把 canary 权重降为 0；回滚后流量回到 stable；外部厂商 endpoint 可作为 canary 目标 |
| 可观测与成本（A4） | Prometheus 可按 provider/model/version 查询 QPS、错误率、TTFT/TPOT P95、token、成本、fallback 次数；Grafana 面板展示成本/SLO；每次调用写 usage 台账，Token 与响应 usage 对齐（Mock 精确相等，真实厂商在容差内）；日志默认不记录完整 prompt/响应 |
| 安全与多租户（A5） | API Key 创建仅返回一次明文，库中只存哈希；吊销/过期立即 401；模型白名单外 403；RPM/TPM/预算超限 429（带 Retry-After/错误码区分）；日志/CRD/API 无明文密钥（自动化扫描断言）；审计记录 key 与服务生命周期操作 |
| 模型资产闭环（A6） | 给定 `modelVersionRef` 创建/更新推理服务能查询 MLflow 版本并关联 Run；发布/回滚事件可查；推理服务详情可返回血缘链路；MLflow 不可用时现有推理服务仍可按既有数据运行 |
| 评测门禁（A7） | 提交评测任务后产出汇总与逐样本结果；同一评测集可对比本地 vLLM 与百炼/火山（Mock/真实）；未达阈值时 canary 推进被拒绝；结果可被发布门禁读取 |
| 弹性与可靠性（B2/B3） | 突发流量下扩容在约定 reconcile 周期内完成且无频繁抖动；空闲后按稳定窗口缩容；Mock 注入 429/5xx/超时/流式中断后 fallback/熔断/恢复符合预期；无孤儿 Deployment/Service/CRD；滚动更新期间持续请求无新增 5xx |
| 性能与数据（B1/B4/B5） | 记录调优前后 TTFT/TPOT/QPS/显存对比；缓存命中场景 TTFT/成本下降可量化；配额计数与台账/指标一致 |
| 阶段 A/B 不回归 | 阶段 A 任务状态机/限流/Cron/Sensor/审计测试通过；阶段 B 训练提交→DDP→MLflow→模型注册与流水线测试通过 |

### 8.2 非功能验收（建议目标）

- 网关自身额外开销（不含上游推理，本机 Mock 压测）p95 ≤ 20ms；流式首包转发额外延迟 ≤ 10ms（同机测试）
- TTFT/TPOT/token 采集：流式 usage 可获取时与上游 usage 偏差 ≤ 1%；无 usage 时估算来源显式标记
- 并发/队列：并发上限不超卖；排队超时返回 429 时延符合配置（误差 ≤ 100ms）；多副本网关共享限流（Redis）一致
- 可靠性：注入 429/5xx/超时/流式中断后 100% 按策略降级或返回规范错误；网关/Controller 重启后状态自动收敛；滚动更新期间错误率为 0（受控压测下）
- 自动扩缩容：扩容决策在 ≤ 2 个 reconcile tick 生效，缩容有稳定窗口防抖；scale-to-zero 可选场景冷启动耗时被记录
- 资源约束：默认运行栈不新增常驻重型容器；新增依赖仅为已授权的官方 SDK/轻量库；单个测试/演示可在 7.6GB 内存环境完成；无 Docker 时 Mock/单元测试路径仍可运行
- 工程质量：`gofmt -l` 为空、`go vet` 通过、`go test -race ./...` 通过；新增 `internal/provider`、网关治理、Controller 逻辑关键路径覆盖率 ≥ 60%
- 安全：密钥零明文（CRD/PG/日志/API/指标）；PII 脱敏规则测试通过；越权/过期 Key 100% 拒绝

### 8.3 演示与求职验收

- 无容器 Mock 演示：一条命令完成「本地/Mock 模型路由 → 429 限流 → fallback → 灰度切换 → 评测门禁 → 成本/指标输出」
- 可选真实演示：本地 vLLM 流式 + 百炼/火山至少一家真实 smoke（环境变量密钥），展示跨厂商 TTFT/TPOT/成本对比或 fallback；无密钥时用契约测试证据替代
- 文档材料：更新架构图、README、OpenAPI、ADR、benchmark 报告、混沌报告、3 分钟演示脚本
- 面试材料：10+ 高频追问可 2 分钟结构化回答；简历每条 bullet 均能指出代码路径/测试命令/Prometheus 查询/实验记录

---

## 9. 效果验证方法

### 9.1 自动化验证
1. **Provider 契约测试**：`httptest` 模拟 DashScope/Ark：SSE 分片、多行 data、`usage` 结束块、429/500/超时/畸形 JSON；断言统一 usage/错误类型、fallback 触发、熔断状态机
2. **网关测试**：并发上限与队列超时 429、Redis 多实例限流（可用 miniredis/内存 fake 或真实 redis 可选）、客户端取消、SSE 中途断开、token 估算回退、API Key 401/403/过期、路由缓存失效、优雅下线
3. **Controller 测试**：client-go fake clientset/dynamic：Deployment/Service 创建与探测、版本/模板 hash 触发滚动更新、扩缩容决策（注入 stats 与 fake `/metrics` 值）、冷却期防抖、删除清理、CRD status 回写
4. **集成测试**：PG/Redis 可选容器环境跑 API 全流程（创建 key → 提交推理服务 → mock provider → 网关请求 → usage/审计/评测查询）；无容器环境用单元测试与内存 fake 覆盖
5. **门禁**：`gofmt -l`、`go vet ./...`、`go test -race ./...`、覆盖率报告纳入 CI

### 9.2 真实厂商验证（可选、受凭证与预算保护）
- 环境变量注入百炼/火山密钥，执行 `make smoke-c`（单条 chat + 小规模流式/评测，限制 `max_tokens` 与样本数，设置成本上限）
- 记录：模型名/endpoint、调用时间、usage、延迟、成本、错误；保存 API 响应与 Prometheus/日志证据；文档注明「真实调用可选，CI 默认 Mock」
- 校验：百炼/火山 usage 字段与平台归一化一致；若存在字段缺失，验证回退估算与标记正确

### 9.3 性能与容量验证
- Go benchmark / 轻量压测脚本：固定上游延迟（Mock Provider 注入）下测量网关额外开销 p50/p95/p99、QPS、并发与排队行为
- 真实 vLLM 对比：直连 vLLM 与经网关的 TTFT/TPOT/吞吐差异；不同并发下的吞吐拐点与 429 触发点
- 扩缩容验证：持续/突发流量下记录副本变化时间线、扩容决策原因、稳定窗口与空闲缩容；记录冷启动耗时
- 灰度验证：注入 canary 延迟/错误/质量下降，验证自动回滚触发与恢复时间

### 9.4 故障注入与混沌验证
- 注入矩阵：Provider 429/500/超时/流式中断；vLLM 停止/端口拒绝/慢响应；网关进程重启；PG/Redis 短暂不可用；Controller 重启；突发流量打满队列
- 判定：错误映射与状态码正确；熔断打开/半开/恢复符合预期；fallback 次数与来源正确；无孤儿资源；恢复后请求成功率、状态与指标收敛；输出 `docs/chaos-report.md`

### 9.5 成本与配额验证
- 台账对账：`inference_usage` 汇总成本 = Σ(tokens × 单价)，Mock 场景精确相等；真实厂商与账单/响应 usage 对比记录偏差原因
- 配额测试：RPM/TPM/预算边界并发下不超额；429 返回规范错误与 Retry-After；预算预警与审计记录完整
- 缓存收益：精确/语义缓存命中率、节省 Token/成本、TTFT 改善数据记录

### 9.6 求职效果验证（人工）
- 模拟面试：围绕 3.1 节 15 个追问做 3 轮演练，能画清请求链路、控制面/数据面边界、灰度/回滚状态机、重试/熔断/降级判断
- 证据核对：简历每条量化描述均可指向代码/测试/benchmark/Prometheus 查询/厂商 smoke 记录；未完成项不得写成已完成
- 可复现评审：面试前按 README 执行 Mock 模式演示与测试；真实云厂商 smoke 准备环境变量与预算保护说明

---

## 10. 风险清单与应对

| 风险 | 影响 | 应对 |
|---|---|---|
| 本机内存/显存有限且不再启动新容器 | 无法默认运行多套重型组件/多模型 | 升级以 Go 代码/配置/单进程/内存 fake 为主；重型组件仅写 ADR 与可选配置；真实验证使用已有单容器栈或 Mock |
| 无百炼/火山 API Key 或额度 | 真实联调受阻 | Mock Provider 默认可用 + 契约测试完整；真实 smoke 可选并设成本上限；文档不夸大 |
| 厂商 API/SDK/模型名/价格变化 | 适配器失效/成本算错 | 模型目录与价格配置化；适配器隔离；契约测试与启动探活；版本变更记录 |
| 网关多副本状态不一致/超卖 | 配额与并发控制失效 | Redis Lua 原子计数 + lease 超时；无 Redis 时明确单实例限制；压测验证 |
| 流式错误与 token 统计偏差 | 指标/计费不准确 | 优先使用上游 usage；回退估算并标记来源；对账测试；流式异常单独错误分类 |
| 灰度/多版本增加 Controller 复杂度 | 资源泄漏/状态不一致 | 版本资源标签化 + 明确 owner/清理逻辑；fake-client 单测覆盖；先外部端点双版本再扩展 Deployment 多版本 |
| 6GB GPU 无法验证大模型/多卡 | 性能/规模演示不足 | 聚焦 0.5B 级可运行基准 + 云厂商对比；多卡/TP/PD 分离作为设计与 ADR，不伪造数据 |
| 范围膨胀（KEDA/Envoy/OTel/语义缓存等） | 主线被稀释、环境不够 | 严格按 P0→P1 门禁推进；默认关闭可选特性；每个特性必须有验收与回滚开关 |
| 包装与实现不一致 | 面试/背调风险 | 明确区分「已实现/规划中」；简历数字白名单管理；所有数据可复现 |

---

## 11. 简历与面试包装要点（模板）

> 以下 `<实测值>` 必须在对应批次实跑后填入，禁止编造；当前仓库**尚未**接入百炼/火山，未实施前不得表述为「已集成」，可表述为「已设计统一多厂商适配层并完成 Mock 契约验证」。

**简历要点模板（STAR/动作+结果）**
- 设计并实现 Mini Inference Platform：基于 InferenceService CRD/Controller 管理 vLLM 推理服务（Deployment/Service、滚动更新、健康探针），支持本地 k8s 与外部 GPU 端点双模式，故障/滚动更新期间 `<实测值>` 请求零失败
- 实现 OpenAI 兼容推理网关：API Key 鉴权、模型路由、并发限制与排队 429、SSE 流式透传、TTFT/TPOT/token 采集；网关自身额外开销 p95 `<实测值>` ms，Mock 压测 `<实测值>` QPS
- 构建自定义弹性伸缩：结合网关 p95 延迟、入口并发与 vLLM KV Cache 指标在 min/max 副本间扩缩容，突发流量 `<实测值>` 个 reconcile 周期内完成扩容，空闲 `<实测值>` 完成缩容且无抖动
- 设计多厂商（百炼 DashScope / 火山方舟 Ark / OpenAI 兼容 / 本地 vLLM）统一适配与路由层：支持 fallback、熔断、灰度分流与成本路由，Mock 契约覆盖 `<实测值>` 个成功/限流/超时/流式用例，可切换厂商不改核心网关
- 建立推理可观测与治理：Prometheus/Grafana 展示 QPS、错误率、TTFT/TPOT P95、并发/排队、KV Cache 与 Token 成本；API Key 哈希化、项目配额与 Token 台账，成本/配额对账误差 `<实测值>`%
- 打通 Model Registry → 推理部署与评测门禁：模型版本发布/回滚可追溯，评测集上本地/云端模型对比并自动阻止不达标 canary，形成训练→注册→部署→评测闭环

**面试叙述主线（3 分钟）**
1. 业务背景与痛点：自建 vLLM 能私有化但容量/模型选择有限，云厂商模型强但存在锁定、成本与合规风险；需要一个能统一接入、调度、治理与发布的推理平台
2. 总体架构：控制面（InferenceService CRD/Controller + 版本/灰度）与数据面（OpenAI 兼容网关：鉴权/路由/限流/流式/观测）分离；底层 vLLM 与百炼/火山通过 Provider 适配器接入；PG/Redis/Prometheus/MLflow 复用阶段 A/B
3. 关键技术决策：为什么自建 CRD/Controller 与轻量网关；为什么 TTFT/TPOT/KV Cache 驱动扩缩容；为什么灰度先在网关做流量切分；为什么重试只在首字节前；为什么厂商差异收敛在适配器与配置目录
4. 量化结果：可靠性/延迟/吞吐/成本/测试覆盖率/混沌恢复（全部引用实测证据）
5. 反思与边界：6GB 本地显存限制、未做 GPU Operator/多区域、语义缓存一致性风险、下一步阶段 D GPU 调度与多租户治理

**高频追问答案提纲（至少准备 10 个）**
- CRD/Controller 真相源：PG 存业务元数据与 API 状态，CRD 是 K8s 期望状态；Controller 负责 level-triggered 收敛，reconcile 幂等；通过 Generation/ObservedGeneration、status 回写与资源标签防冲突
- vLLM 关键机制：PagedAttention 以 block 管理 KV Cache 降低碎片、Continuous Batching 动态合批提升吞吐、Prefix Caching 复用系统提示前缀；TTFT 受 prefill 与排队影响，TPOT 受 decode 每步耗时影响
- 自定义 HPA：K8s HPA 看 CPU/内存对 GPU 推理不敏感；用网关 p95/并发 + vLLM KV Cache/等待队列更贴近真实负载；需稳定窗口、冷却期、共享指标源避免多副本误判
- 网关 429 与重试：并发满先有界排队，超时返回 429+Retry-After；上游 429/5xx 在首字节前才可重试/切换 provider，流式开始后不可重试；重试预算与熔断防雪崩
- 百炼/火山差异：均提供 OpenAI 兼容端点但模型/接入点命名、usage/缓存参数、限流错误码、流式结束细节不同；通过适配器归一化并配置化模型目录
- 灰度与回滚：网关按权重/header/key 分流，指标按 version 打标；比较 stable/canary 的错误率、TTFT/TPOT、成本与评测分数；超阈值权重归零并保留旧版本；支持外部厂商作为 canary 目标
- 安全：API Key 哈希、按项目 scope/限额、日志脱敏、敏感 env 用 Secret 引用、输入输出上限与内容规则、审计留痕
- 模型资产闭环：MLflow 版本/URI → InferenceService `modelVersionRef` → 发布/灰度/回滚；评测结果与发布门禁联动；无 MLflow 时兼容降级
- 容量估算：由目标 QPS、平均输入/输出 token、模型 KV Cache 每 token 开销与显存估算可支持并发与副本数；通过压测验证拐点并设置队列/限流保护
- 失败排查：先看请求日志（provider/version/attempt/TTFT/TPOT/status）→ Prometheus 指标（分流/fallback/熔断/队列/KV Cache）→ 网关/Controller 事件 → 上游 vLLM/厂商返回；定位是排队、prefill、decode、网络还是限流
