# 推理网关模块对标分析与改进方案（2026-12-28）

> 分析范围：`/home/<deploy-user>/goproject/src/base/internal/gateway/`（`gateway.go`、`completions.go`、`triton.go`、`playground_stream.go`、`canary.go`、`security.go`、`eval.go`、`quota/`、`semcache/`、`stats/`、`auth/`、`cache_alias.go`、`stats_alias.go`），并联动检查 `internal/provider/`（`registry.go`、`breaker.go`）、`internal/metrics/metrics.go`、`internal/bootstrap/bootstrap.go`、`internal/config/config.go`、`internal/model/inference.go`、`internal/model/project.go`、`internal/logic/governance_logic.go`、`internal/logic/projectlogic.go`、`configs/config.yml`。
> 对标：LiteLLM（`BerriAI/litellm` main）、OpenRouter（闭源平台，参考官方公开文档与 API）、Kong（`Kong/kong` master）、Envoy（`envoyproxy/envoy` main）。
> 说明：本次为只读源码审计，未修改任何源码。行号以当前工作区源码为准；参考项目路径与文档 URL 已通过 curl 核实可达。现有测试基线：`go test ./internal/gateway/... ./internal/provider/...` 全部通过（`quota`、`semcache`、`stats` 子包当前无独立测试文件）。

---

## 0. 总体判断

当前推理网关不是“裸转发”，已经具备一组难得的原型能力：**OpenAI 兼容入口、多 Provider 顺序 fallback、显式 Canary 加权灰度 + 自动回滚门禁、按 provider+model 的简单熔断、同模型并发限制、API Key 鉴权/白名单、Key/项目内存配额、非流式确定性缓存、请求日志/成本台账、Prometheus 指标、Triton v2 与 Playground 接口**。

但距离“生产级多租户 LLM 网关”仍有四类本质差距：

1. **状态面全部在进程内**：`quota`、并发 `limiter`、`breaker`、`canary`、`stats`、API Key 缓存均为单副本内存；多副本部署时限额乘以副本数、重启即重置预算、熔断/灰度状态不一致、吊销 Key 在其他副本最多 5s 才生效。
2. **缺少统一策略管线**：Chat、Completions、Playground、PlaygroundStream、Triton 各自手写路由/重试/熔断/配额/记账，功能漂移明显（例如 Completions 没有缓存与 Canary 结果记录，Triton 没有 fallback/breaker/usage，Playground/PlaygroundStream 绕过 API Key 配额与计费）。
3. **路由与韧性仍偏简单**：权重仅在存在 Canary 路由时生效，否则严格按配置顺序；没有按延迟/成本/并发负载的动态路由，没有端点多实例池，没有 Envoy 式 outlier detection、hedge、retry budget、Retry-After 遵循；熔断只是 provider+model 维度的连续失败计数器。
4. **预算与多租户闭环不完整**：Project 表的 `token_budget_daily/tpm_limit` 没有接入网关（网关只读静态 YAML `gateway.projectQuota`）；APIKey 的 `TokenBudget` 是进程生命周期累计值而非日/月预算；没有成本预算、软限告警或超额降级；`Scopes` 从未校验，`AllowedProjects` 判定是自指逻辑，缓存为全局命名空间存在跨租户复用风险。

---

## 1. 七项重点检查结论

| # | 检查项 | 结论 | 关键代码证据 | 优先级 |
| --- | --- | --- | --- | --- |
| 1 | 路由策略 | **部分支持，仍以顺序 fallback 为主**：仅当候选里存在 `Canary` 路由时按权重随机选主路由；非 Canary 权重被忽略；无延迟/成本/最少忙动态路由、无端点多实例负载均衡、无 hedge、无粘性灰度 | `gateway.go:483-530` `orderRoutes`；`provider/registry.go:97-230`（每个 provider 单 BaseURL）；`gateway.go:927-1005` 请求尝试循环；`gateway.go:611-636` Canary 结果 | P1 |
| 2 | 熔断器 / outlier detection | **只有简单熔断，不是 outlier detection**：按 `provider+model` 统计连续失败，达到阈值打开固定 15s，半开放 1 个探测；无端点级隔离、滑动窗口错误率/失败率、最小样本量、最大隔离比例、退避式隔离时长、抖动；流式中断不计失败；重试每次失败都计一次熔断失败 | `provider/breaker.go:17-128`；`gateway.go:927-995`；`canary.go:77-127` | P1 |
| 3 | 限流 | **仅两层半限流且为进程内实现**：API Key RPM/TPM、项目 TPM/日 Token（来自静态 YAML），单模型并发 channel；**无 per-model RPM/TPM、无项目 RPM、无按 Key/项目并发、无分布式的令牌桶/漏桶组合**；滑动窗口用内存时间戳切片（O(N) 内存）；`Retry-After` 固定为 1s | `quota/quota.go:63-197`；`gateway.go:242-299`；`config.go:67-113`；`config.yml:81-102, 122-158` | P0 |
| 4 | 预算控制 | **不闭环**：Key `TokenBudget` 无日/月重置（进程内累计）；项目只有静态 YAML 日 token 预算，PG `project` 表预算未接入；`costUsed` 有记录但没有任何成本预算检查；**无软限告警、无超额降级 cheap model**；项目日预算仅预扣 1 token（并发可超支，且 `ps.tokens+1 >= limit` 有 off-by-one） | `quota/quota.go:19-45, 63-153, 157-182`；`bootstrap.go:151-160`；`model/project.go:9-20`；`logic/projectlogic.go:80-160` | P0 |
| 5 | 缓存 | **不是语义缓存，是精确匹配确定性缓存**：sha256(model+messages+采样参数)，无 embedding/相似度；命中后**不计费、不扣 token/成本、且完全跳过配额与并发检查**，但写入一条 `provider=cache`、cost=0 的 usage 记录；`llm_cache_hits_total` 指标从未调用；全局命名空间不区分项目/Key；TTL 固定 10 分钟；无模型版本失效；内存模式是 FIFO 非 LRU 且只按条数限 1000 | `semcache/cache.go:46-166`；`gateway.go:838-853, 1138-1152`；`bootstrap.go:155-159`；`metrics.go:244-250, 388-391` | P1 |
| 6 | 可观测性 | **有 Prometheus 基础指标，但内置仪表盘能力弱**：已有 per-model 请求数/延迟直方图/TTFT/TPOT（仅流式）/token、per-provider 延迟/token/成本/熔断/fallback、并发/排队 gauge；但 `/api/v1/inference/stats` 只返回模型级 P95 与平均 TTFT/TPOT（200 样本、进程内、无 P99、无 provider/项目维度）；Completions/Triton 传 0 TTFT/TPOT；缓存命中指标未打点；前端未使用 `llm_*` 指标；`sendErr.Error()` 会向客户端泄露内部地址细节 | `metrics.go:124-250, 314-391`；`stats/stats.go:95-190`；`ports/inference.go:112-128`；`gateway.go:789-816, 979-991`；`completions.go:100-135`；`triton.go:265-284`；`web/src` 无 `llm_*` 面板 | P1 |
| 7 | 多租户 | **身份链存在，但隔离/配额闭环断裂**：API Key → Project 字段已有，usage 查询按 project 过滤、Key 存 SHA256 哈希；但 Project 预算未接入网关、`Scopes` 从未校验、`AllowedProjects` 是把 Key 自身 Project 与自身允许列表比对（无效校验）、项目禁用状态未校验、`/v1/models` 与 `/v2/models` 不按 `AllowedModels` 过滤、静默环境 Key 绕过配额、语义缓存跨项目共享、吊销缓存只在当前副本失效 | `security.go:32-112`；`gateway.go:167-229, 655-690`；`triton.go:65-118, 225-241`；`semcache/cache.go:46-113`；`ports/inference.go:15-26` | P0 |

---

## 2. 差距清单（含参考代码位置、改造方案、优先级）

> 参考位置说明：LiteLLM 以 `BerriAI/litellm` main 为准（其 `litellm/router.py` 现为 Router 门面，核心委托 `RouterCore`/Rust core；路由策略与限流/缓存实现仍位于独立 Python 模块，下列路径均已验证 200）。OpenRouter 为闭源平台，无公开实现源码，参考其官方文档与 API 契约。Kong 以 `Kong/kong` master 为准。Envoy 以 `envoyproxy/envoy` main 为准。

| 编号 | 差距 | 优先级 | 当前代码位置与证据 | 参考项目代码位置 | 改造方案 |
| --- | --- | --- | --- | --- | --- |
| **G-01** | **多副本状态面不一致**：配额、并发 limiter、熔断器、Canary 门禁、流量统计、API Key 缓存全部在进程内；多副本限额成倍放大、重启预算清零、熔断/灰度各副本分裂、吊销 Key 在其它副本最长 5s 仍有效；`quota` 状态只清理零用量 Key，已用量 Key 永久驻留内存 | **P0** | `gateway.go:47-69` Gateway 字段；`quota/quota.go:36-46, 63-90`；`gateway.go:242-299` channel limiter；`provider/breaker.go:25-34`；`canary.go:17-38`；`stats/stats.go:27-33`；`security.go:66-112` keyTTL=5s 本地缓存、`InvalidateAPIKeyCache` 只清本进程；`bootstrap.go:155-159` 仅 Redis 语义缓存是共享的 | LiteLLM：`litellm/proxy/hooks/parallel_request_limiter_v3.py:158, 529-640`（Redis 原子计数 + 多窗口/描述符）；`litellm/router_utils/cooldown_cache.py`、`cooldown_handlers.py:565-788`（共享冷却）；Kong：`kong/plugins/rate-limiting/policies/init.lua`（local/cluster/redis policy）、`schema.lua:49-67`；Envoy：`source/common/upstream/resource_manager_impl.h:85-156`（本地 circuit breaker/retry budget，单实例设计边界） | ① 引入 Redis 作为状态平面：限流/预算/并发租约/熔断冷却统一 Lua 原子执行；PG `inference_usage` 作为最终账本，定时对账补偿 Redis；② 熔断/cooldown 状态存 Redis Hash/ZSET，各副本共享；③ API Key 缓存吊销通过 Redis Pub/Sub 广播（或把 TTL 降至 1-2s + 本地事件）；④ 单机开发模式保留内存实现，通过 `StateStore` 接口切换；⑤ 多副本压测验收：N 副本共享同一限额、重启不重置预算、吊销 1s 内全副本生效 |
| **G-02** | **三层限流与算法不完整**：仅 API Key RPM/TPM、项目 TPM/日 Token、单模型并发；缺 per-model RPM/TPM、项目 RPM、按 Key/项目并发；只有内存滑动窗口时间戳数组，无令牌桶+漏桶组合；没有窗口级 `X-RateLimit-*` 响应头与精确 `Retry-After`；`ps.tokens+1 >= limit` 阈值 off-by-one；`Check` 在项目日预算预扣 1 token 后若 Key RPM/TPM 或项目 TPM 校验失败不会回滚，预扣泄漏；预算只预扣 1 token，长响应/流式可大幅超支 | **P0** | `quota/quota.go:19-33, 63-153, 157-182`；`gateway.go:242-299` `acquire`；`config.go:67-113`；`model/inference.go:98-113`；`handler/routes.go:262-320` | LiteLLM：`litellm/proxy/hooks/parallel_request_limiter_v3.py:158-340`（按 key/team/project/model 的 RPM/TPM 描述符）、`529-640`（descriptor 合并与 sliding-window 语义）、`litellm/proxy/_types.py:1923-1955, 2090-2120`（`rpm_limit/tpm_limit/model_rpm_limit/model_tpm_limit`、`budget_duration`、`model_max_budget`）；Kong：`kong/plugins/rate-limiting/policies/init.lua`（shared dict / cluster / redis 计数）、`schema.lua:7, 49-67, 86-92`（second..year 多周期 + limit_by + policy）、`handler.lua:29-45`（RateLimit 响应头）；Envoy：`source/extensions/filters/http/local_ratelimit/local_ratelimit.cc:37-47`（`token_bucket` fill_interval/max_tokens/tokens_per_fill）、`source/common/router/retry_state_impl.cc:318-337`（解析 Retry-After/reset interval） | ① 定义 `RatePolicy`：scope=`api_key/project/model/global`，metric=`rpm/tpm/itpm/otpm/concurrency/cost`，window=`1m/1d/1mo`；② 算法组合：入口突发用 **token bucket**（Lua HASH：tokens/last_refill），长窗口配额用滑动窗口计数（Redis ZSET 或分桶 HASH）；并发用 **leaky bucket/租约**：`acquire` 写 `lease:{model}:{project}:{key}` ZSET（score=expire），结束时 ZREM，Stale 过期自动清理；③ 一次检查所有层级取最严结果，失败返回最小时限的 `Retry-After` 和 `X-RateLimit-Limit/Remaining/Reset`；④ 请求前按 `prompt_tokens_est + max_tokens` 预扣，响应结束按实际 usage 结算差额，流式断连也结算；⑤ 项目配额改为从 PG `project` 表读取并缓存（见 G-03） |
| **G-03** | **预算控制不闭环**：Key `TokenBudget` 是进程生命周期累计值（无日/月重置）；PG 项目 `TokenBudget/TPMLimit` 与网关完全脱节，只有 `config.yml gateway.projectQuota` 静态 team 生效；`costUsed` 只记不查；无日/月成本预算、软限告警、超额降级；无预算预留，单请求可花超剩余额度；后台 usage 落库异步失败无补偿 | **P0** | `quota/quota.go:19-45, 63-153, 157-182`；`bootstrap.go:151-160`（`gwquota.New(cfg.ProjectQuota)` 仅静态配置）；`config.yml:98-102`；`model/project.go:9-20`；`logic/projectlogic.go:80-160`（只写 PG，不更新网关）；`logic/governance_logic.go:65-110`（Key 创建只写 PG）；`store/governance.go:118-210`（只落台账，不做预算扣减） | LiteLLM：`litellm/proxy/_types.py:1923-1955`（`max_budget`、`soft_budget`、`budget_duration`、`model_max_budget`）、`2090-2120`（`model_max_budget`/`model_rpm_limit`/`model_tpm_limit`）、`litellm/router_strategy/budget_limiter.py:103-118, 600`（deployment/provider 预算窗口与成功回调扣减）、`litellm/proxy/hooks/model_max_budget_limiter.py:86-130`（org/team/project/key/user/tag 多实体模型预算窗口）、`litellm/proxy/hooks/parallel_request_limiter_v3.py:529-568`（输入/输出 token 分开限额）；OpenRouter：`https://openrouter.ai/docs/api-reference/list-available-models`（模型定价透明目录） | ① 建立 `quota_policy`/扩展 `project`、`inference_api_key` 字段：`budget_limit`、`budget_period=daily/monthly`、`budget_scope=cost/tokens`、`soft_limit_ratio`、`over_budget_action=block|downgrade`、`downgrade_model`；② 网关通过 Store 查询 Project/Key 策略（带版本号 + Redis 失效广播），不再依赖静态 YAML；③ Redis Lua 原子维护 `spend:{scope}:{id}:{day|month}` 与 token 窗口，入口校验软限（80% 触发事件/Webhook/审计，只告警一次）与硬限；硬限默认 429 + `Retry-After` 到窗口重置，`downgrade` 策略把模型别名映射到便宜的 fallback 模型并校验白名单；④ 预扣改为 `prompt_estimate + max_tokens`（无 max_tokens 用模型默认/上限），实际结算差额；⑤ `inference_usage` 写库 + 周期性对账（PG 聚合日/月花费修复 Redis 漂移），流式/断连/失败也写台账；⑥ 统一覆盖 Chat/Completions/Triton/Playground/批量 |
| **G-04** | **路由策略仍以顺序 fallback 为主**：权重随机只在存在 Canary 路由时启用，普通多 Provider 配置的 weight 无效；无基于延迟/成本/最少在途/错误率的动态路由；无端点池（同一 provider 多 BaseURL/实例）；重试为线性退避 `RetryBackoffMs * try`（无 jitter/上限），忽略上游 `Retry-After`，无 retry budget；无 hedge；`X-Provider` 头允许任意调用方强制指定 provider，可能绕过灰度与成本策略；Canary 每请求独立随机、无按 Key 粘性 | **P1** | `gateway.go:483-530` `orderRoutes`；`provider/registry.go:97-230`；`gateway.go:927-1005` 尝试/重试循环；`gateway.go:611-636`；`gateway.go:121-165, 438-480`（单 BaseURL）；`gateway.go:497-508` X-Provider 强制；`canary.go:77-127` | LiteLLM：`litellm/router_strategy/simple_shuffle.py`（权重随机）；`lowest_latency.py:266, 640, 908`（延迟路由）；`lowest_cost.py:44, 132, 211`（成本路由）；`least_busy.py:412, 541, 580`（最少忙）；`litellm/types/router.py:133-179, 229-242`（`routing_strategy`、`fallbacks`、`context_window_fallbacks`、`content_policy_fallbacks`、`retry_policy`、`cooldown_time`）；`litellm/router_utils/cooldown_handlers.py:565-788`（失败冷却与 fallback 链）；OpenRouter：`https://openrouter.ai/docs/guides/routing/provider-selection`（`order`/`allow_fallbacks`/`sort: price|latency|throughput`/`only`/`ignore`）、`https://openrouter.ai/docs/guides/routing/model-fallbacks`（模型 fallback 数组）；Envoy：`api/envoy/config/route/v3/route_components.proto:1921`（`HedgePolicy`）、`source/common/router/router.cc:391, 1594-1646`（hedge 执行）、`source/common/router/retry_state_impl.cc:91-103, 163-177, 351-362`（jittered exponential backoff + 每 try 超时 hedge） | ① 路由候选升级为 `Endpoint{provider, model, baseURL, version, weight, canary, price, health}`，每个 provider 支持多个 endpoint；② 策略接口：`weighted`、`least_latency`（EWMA/TTFT+总延迟）、`least_cost`、`least_busy`（inflight/并发容量）、`priority_fallback`，配置可按模型指定；③ fallback 链支持主备、上下文窗口超限 fallback、内容策略 fallback；④ 重试统一为 jittered exponential backoff + maxDelay + retry budget（参考 Envoy `RetryBudgetImpl`），尊重上游 `Retry-After`；首 token 前才重试/hedge，流开始后不重试；⑤ Canary 用 `hash(api_key/user)%100` 粘性分桶 + 权重持久化，`X-Canary/X-Provider` 仅允许带 `gateway:debug` scope 或 admin 调试；⑥ 候选评分接入滚动窗口探测（G-05） |
| **G-05** | **熔断器不是 outlier detection**：仅 `provider+model` 级连续失败阈值（默认 3）→ open 15s → 半开 1 个探测；无端点级隔离；无 success-rate/failure-percentage 滑动窗口、最小请求量、最大隔离比例、指数退避隔离时长、jitter；流式中断/首 token 后错误不记入 breaker；重试每次失败都会 `RecordFailure`（单请求可打开全局熔断）；无主动健康探测；`ProviderInfo.Healthy` 只是“配置可解析”而非运行健康 | **P1** | `provider/breaker.go:17-150`；`gateway.go:927-995`；`gateway.go:83-87`；`provider/registry.go:212-235`；`canary.go:77-127`（另一套窗口门禁，重复且粗糙） | Envoy：`api/envoy/config/cluster/v3/outlier_detection.proto:34-191`（`consecutive_5xx`、`interval`、`base_ejection_time`、`max_ejection_percent`、`enforcing_success_rate`、`failure_percentage_*`、`max_ejection_time_jitter`）；`source/common/upstream/outlier_detection_impl.cc:52-99, 243-293, 389-430`（ejection/unejection 与退避）；`resource_manager_impl.h:85-156`（连接/请求/重试 circuit breaker 与 retry budget）；LiteLLM：`router_utils/cooldown_handlers.py:565-788, 922-967`（allowed_fails/cooldown 策略、stream TTFT stall 冷却） | ① 两级健康：`provider+model` 与 `endpoint`；指标包含连续 5xx、滑动窗口错误率、失败率、P95 延迟异常；② 淘汰（eject）按 `base_ejection_time * ejections`（上限 + jitter）并受 `max_ejection_percent` 保护（至少保留一个健康端点）；到期后半开按探测配额（如 1 并发或 N 个探测）恢复，失败重新退避；③ 只有“首字节前失败”计入端点失败，流中错误单独统计 `stream_error`，避免误杀；一次请求重试失败只记一次最终失败；④ 主动健康检查/探测（定期 HEAD/轻量请求）与被动统计结合；⑤ 将 Canary 自动回滚门禁与 outlier 状态统一或共享事件；⑥ 可选：若未来部署 Envoy sidecar，可由 Envoy 负责 HTTP 级 outlier，网关保留 LLM 语义健康（首 token 延迟、流中断） |
| **G-06** | **缓存并非语义缓存，计费/隔离/失效缺陷**：精确 sha256 匹配不是 embedding 相似度；缓存 key 不含 project/APIKey，跨租户共享同一响应（数据泄露 + 绕过各自配额）；命中跳过 `quota.AllowRequest` 与并发限制，0 token/0 成本，但仍写一条 `provider=cache` usage；`IncInferenceCacheHit` 从未调用；TTL 固定 10 分钟；模型版本发布/回滚不失效缓存（`InvalidateServiceCache` 只清路由缓存）；key 遗漏 `tool_choice/max_completion_tokens/reasoning_effort/parallel_tool_calls/modalities/logprobs` 等参数且包含 `user` 导致不同终端用户无法共享；内存缓存 FIFO 非 LRU、按条数不按字节、无 singleflight 防击穿；仅 Chat 非流式启用，Completions/Playground 无缓存 | **P1** | `semcache/cache.go:46-166`；`gateway.go:838-853, 1138-1152`；`gateway.go:131-140`；`bootstrap.go:155-159`；`metrics.go:244-250, 388-391`；`gateway.go:121-128` | LiteLLM：`litellm/caching/redis_semantic_cache.py:86-155, 207-312, 393-397`（embedding 相似度阈值、TTL、向量索引）；`litellm/caching/caching_handler.py:112-126, 317-336`（缓存命中回调/流式缓存重放与计费记录）；`litellm/caching/qdrant_semantic_cache.py`、`redis_cache.py` | ① 拆成两类：**ExactCache**（严格参数 key，包含 `project`/`api_key` 或显式 `cache_scope`、`model_version`、全部生成参数）与 **SemanticCache**（embedding + 相似度阈值 + opt-in，默认按项目隔离）；② 命中仍执行配额/预算检查（至少 RPM/并发；token 预算按 `cache_hit_billing=free|discount|full` 策略扣减或仅记录），并在 `InferenceUsage` 增加 `cache_hit`/`cache_type` 字段；③ TTL 按模型/请求配置，Redis 用 `namespace:{model}:{version}`，部署/回滚时版本号递进自然失效或显式 purge；④ 内存模式实现带字节上限的 LRU；Redis 命中加 singleflight 防击穿；⑤ 接入 `IncInferenceCacheHit(model, type)` 与 cache miss/latency/stale 指标；⑥ 请求参数 `X-Cache-Bypass` 仅允许管理/调试 scope |
| **G-07** | **可观测性未形成 per-model/per-tenant 运营视图**：内置 `stats` 仅模型级 P95 + avg TTFT/TPOT（200 样本、进程内、空闲 5 分钟整条删除累计计数）；无 P99、无 provider 维度聚合、无项目/Key 维度（Prometheus 也未带 project/key）；Completions/Triton 的 TTFT/TPOT 传 0；无缓存命中指标；无排队等待时间直方图、无吞吐（tokens/s）直方图、无预算使用率/outlier 隔离指标；前端没有 `llm_*` 仪表盘；客户端错误包含 `sendErr.Error()` 可能泄露内部地址 | **P1** | `stats/stats.go:95-190`；`ports/inference.go:112-128`；`metrics.go:124-250, 314-391`；`gateway.go:789-816, 979-991`；`completions.go:100-135`；`triton.go:265-284`；`web/src` 检索不到 `llm_*` 指标；`playground_stream.go` 有 TTFT/TPOT 但仅 Playground | LiteLLM：`router_strategy/lowest_latency.py:640-700`（按 deployment 记录延迟与错误用于路由）、`router_utils/cooldown_handlers.py`；Envoy：`source/common/upstream/outlier_detection_impl.cc:314-367`（ejection active 计数/间隔指标）、`resource_manager_impl.h:65-71`（circuit breaker open gauge）、`source/common/router/retry_state_impl.cc`（重试统计）；Kong：`plugins/rate-limiting/handler.lua:29-45`（限流响应头观测）；OpenRouter：`https://openrouter.ai/docs/guides/routing/provider-selection`（按 provider 展示延迟/吞吐/价格） | ① 保留 Prometheus 直方图，统一 `llm_request_duration_seconds{model,provider,stream}`、`llm_ttft_seconds{provider,model}`、`llm_tpot_seconds{provider,model}`、`llm_tokens_per_second`、`llm_queue_wait_seconds{model}`、`llm_cache_events_total{model,type,result}`、`llm_budget_utilization{project,key}`、`llm_outlier_ejections_total`；② 内置 `/api/v1/inference/stats` 扩展 P99、provider/route 明细、cache hit rate、budget 使用率；统计改用 t-digest 或固定环形窗口并保留累计计数器，避免空闲 5 分钟清零；③ 修复 `IncInferenceCacheHit` 调用；Completions 补齐 TTFT/TPOT；④ 提供 Grafana dashboard JSON + 告警规则（P99 超阈、错误率、熔断打开、预算 80%/100%、Canary 回滚）；⑤ 面客错误改为脱敏文案（"upstream unreachable"），内部地址/错误只写日志与带 trace id 的审计；⑥ 多租户维度通过 PG usage 聚合/报表提供，避免 Prometheus 高基数 |
| **G-08** | **多租户隔离与鉴权链缺陷**：`AllowedProjects` 校验是把 `ident.Project` 与自己比较，逻辑无效；`Scopes` 存储但从未校验；网关不校验 Project 是否禁用；`/v1/models`、`/v2/models` 不按 `AllowedModels` 过滤导致模型目录越权可见；静态 env Key 完全绕过 RPM/TPM/预算；API Key 吊销只在当前副本清缓存；批量/Playground 入口计量不一致（PlaygroundCall/PlaygroundStream 绕过配额与台账） | **P0** | `security.go:32-66`；`gateway.go:655-690`；`gateway.go:167-229`；`triton.go:65-118, 230-241`；`quota/quota.go:65-68`（`ident.Static` 直接放行）；`governance_logic.go:65-110, 160-180`；`gateway.go:1222-1410`；`playground_stream.go:26-120` | LiteLLM：`litellm/proxy/auth/user_api_key_auth.py`、`auth_checks.py`（虚拟 Key/Team/Project 校验链路）、`litellm/proxy/_types.py:2090-2130`（team member/project 预算与模型白名单）；Kong：`kong/plugins/key-auth/handler.lua:20-71`（Key 凭据→Consumer 认证与头注入）、`kong/plugins/rate-limiting/schema.lua:86-92`（按 consumer/credential/header 等标识限流） | ① 重写鉴权后的租户上下文：`Identity{APIKeyID, ProjectID, ProjectEnabled, Scopes, AllowedModels, AllowedProjects}`，每次鉴权/缓存检查 Project 存在且 Enabled；② `AllowedProjects` 语义改为"该 Key 可代表/访问的目标项目白名单"，请求未指定项目时默认自身项目；若未来支持 `X-Project` 头则必须校验目标在列表内；③ 强制 scope 检查（`inference:chat`/`inference:models`/`inference:batch`/`gateway:debug`），未配置 scopes 的旧 Key 兼容策略显式化；④ `/v1/models` 与 `/v2/models` 按 `AllowedModels` 过滤；⑤ 静态 env Key 只用于引导，设置默认项目并同样受限或启动告警；⑥ Key 吊销通过 Redis Pub/Sub 全副本失效；⑦ Playground/批量/Triton/Completions 全部走统一 Pipeline（见 G-09） |
| **G-09** | **入口实现重复、能力漂移**：Chat、Completions、PlaygroundCall/Stream、PlaygroundCallWithIdentity、Triton 各自复制鉴权/路由/熔断/配额/日志逻辑；已验证差异：Completions 无缓存、无 Canary 结果记录、无流式 TTFT/TPOT；Triton 无云端 fallback、breaker、usage/cost 落库；PlaygroundCall/PlaygroundStream 绕过 API Key 配额与台账；PlaygroundCallWithIdentity 只有配额检查但没有并发限制和缓存；后续新增端点更容易漏策略 | **P1** | `gateway.go:741-1215`（Chat）、`completions.go:55-424`、`gateway.go:1222-1410`（Playground 非流/带身份）、`playground_stream.go:26-357`、`triton.go:216-407`；`gateway.go:838-853` 仅 Chat 有 semCache | LiteLLM：`litellm/proxy/hooks/parallel_request_limiter_v3.py`（统一 pre/post hook 接入所有 LLM 入口）、`litellm/caching/caching_handler.py`（统一缓存钩子）；Kong：`kong/pdk/plugin.lua`（插件生命周期 `rewrite/access/header_filter/log`）、`kong/db/schema/plugin_loader.lua`（插件加载与执行顺序）、`kong/plugins/rate-limiting/handler.lua`、`kong/plugins/key-auth/handler.lua`；Envoy：`source/extensions/filters/http/local_ratelimit/local_ratelimit.cc`、`ratelimit.cc`（HTTP filter chain 可插拔） | ① 抽出 `InferencePipeline`：`Auth → Tenancy/Scope → RequestNormalize/Validate → RateLimit/BudgetReserve → CacheLookup → RouteSelect → Dispatch(Retry/Hedge/Breaker) → ResponseStream → UsageSettle/Billing/Log/Metrics`；② 每个协议只保留 adapter（OpenAI Chat/Completions/Playground/Triton 请求/响应转换），策略全部走 hook 接口；③ 允许按 endpoint 配置 hook 开关（如 Playground 使用内部身份但仍记内部用量与并发）；④ 统一错误映射/脱敏与请求 ID；⑤ 契约测试矩阵覆盖每个入口的鉴权/配额/缓存/熔断/记账一致性 |
| **G-10** | **并发/重试/隔离可靠性不足**：并发 limiter 是单模型 buffered channel，等待无公平性（非 FIFO），仅进程内，按模型不按租户隔离（一个租户可占满）；队列超时 2s 后固定 `Retry-After: 1`；重试无 jitter/上限/预算，重试放大打爆上游并加速熔断；无 bulkhead；无 panic/timeout 统一兜底；上游 429 的 `Retry-After` 不回传；请求排队超时会计入 RPM（`AllowRequest` 已记 RPM 后才 acquire） | **P1** | `gateway.go:242-299`；`gateway.go:877-910`（quota 先记 RPM，再 acquire）；`gateway.go:940-966`（线性重试退避）；`gateway.go:1219-1390`；`gateway.go:979-991` | Envoy：`source/common/upstream/resource_manager_impl.h:85-156`（max_connections/pending_requests/requests/retries + retry budget）；`source/common/router/retry_state_impl.cc:91-103, 163-177, 318-337`（jittered exponential backoff、Retry-After 解析）；`api/envoy/config/route/v3/route_components.proto:1921`（hedge）；LiteLLM：`litellm/types/router.py:229-242`（retry_policy/cooldown）；Kong：`plugins/rate-limiting/policies/init.lua`（多策略计数） | ① 并发控制改为按 `model+project`（可选 `+api_key`）的分布式租约 + 公平排队（Redis ZSET 按到达时间，Lua 原子取号/超时清理），容量按项目权重分配；② 排队超时返回带真实等待秒数的 `Retry-After` 与 `X-Queue-Position`；③ 重试采用 full-jitter 指数退避（初始 50ms、factor 2、max 2s），严格受 retry budget（如 10% 请求量）约束，尊重上游 `Retry-After`，只对 408/429/5xx/连接错误重试，4xx 不降级；④ 每租户/Provider 设 bulkhead，单租户不得占满全部并发；⑤ 请求失败/取消先区分"未开始即拒绝（不记 RPM）"与"已进入执行"再记账 |
| **G-11** | **模型目录/定价透明不足**：`/v1/models` 只返回 id/object/created/owned_by/source/capabilities/contextWindow/providers，无价格、无路由/版本明细、本地 `contextWindow` 恒 0；无按 provider 端点的价格/延迟/吞吐/可用状态端点（类似 OpenRouter endpoints）；模型目录启动时从静态 YAML 构建，无热更新/版本；费用单位未在目录声明（Price 注释称“美元/元由部署方定义”） | **P2** | `gateway.go:167-229`；`provider/registry.go:36-95, 235-260`；`config.yml:122-158`；`model/inference.go:71-124` | OpenRouter：`https://openrouter.ai/docs/api-reference/list-available-models`（模型定价/上下文/能力字段）、`https://openrouter.ai/docs/guides/routing/provider-selection`（`sort: price|latency|throughput`）；LiteLLM：`litellm/router_utils/model_group_pricing.py`、`router_strategy/lowest_cost.py`、`router_strategy/lowest_latency.py`；Kong：`plugins/rate-limiting/schema.lua`（按 route/service/consumer 维度配置的元数据模型） | ① 扩展 `/v1/models` 返回 `pricing{input,output,cached,unit}`、`context_length`、`capabilities`、`top_provider`、`providers`；② 增加 `/v1/models/:id/endpoints` 返回每个 provider/endpoint 的价格、上下文、滚动 P95 延迟、TTFT、吞吐、健康/熔断状态（OpenRouter 公开目录模型）；③ 模型/定价/路由配置存 PG 并版本化，管理 API 修改后通过 pubsub 热更新；本地服务 `contextWindow` 取服务元数据；④ 全项目统一价格单位（建议 USD/1M tokens）并在 UI/文档明示 |
| **G-12** | **灰度/路由配置治理缺失**：Canary 百分比仅靠静态 YAML + 每请求随机；`X-Canary: true` 任何调用方可强制切流；自动回滚只存在单副本内存且仅冷却后自动恢复，无持久化、无管理 API 暂停/继续/晋级/回滚、无分阶段放量；`ProviderInfo.Healthy` 非真实健康；路由/Provider 配置不支持运行时热更新 | **P2** | `gateway.go:483-530`；`canary.go:57-157`；`provider/registry.go:97-230`；`gateway.go:121-140`；`config.yml:83-158` | LiteLLM：`litellm/router_utils/cooldown_handlers.py:565-788`、`litellm/types/router.py:133-179, 229-242`；OpenRouter：`https://openrouter.ai/docs/guides/routing/provider-selection`、`https://openrouter.ai/docs/guides/routing/model-fallbacks`；Kong：`kong/db/schema/plugin_loader.lua`（插件配置动态加载） | ① 路由/Canary 配置落 PG（`model_route` 表：weight/canary/stage/effective_at/status），管理 API 支持 `draft→5%→25%→100%/paused/rolledback`，所有变更审计；② Canary 粘性分桶 + 指标门禁（错误率、P95 TTFT/总延迟、成本），回滚状态写 PG/Redis 共享；③ 配置热更新经 Redis pubsub/DB watch 推送到所有副本；④ `X-Canary`/`X-Provider` 强制仅对 `gateway:debug` 或 admin 开放并记录审计；⑤ `/v1/models/:id/endpoints` 展示真实健康状态 |

---

## 3. 重点改造方案

### 3.1 目标架构：统一推理管线（Pipeline）+ 可插拔策略

当前 `Gateway` 同时承担入口、路由、限流、缓存、记账，导致五个入口各写一遍且行为漂移。建议拆分：

```text
HTTP Adapter (OpenAI Chat / Completions / Triton / Playground)
   │
   ▼
InferencePipeline.Run(ctx, req)
   ├─ 1. AuthHook        : API Key（含 scopes/project enabled/expiry/AllowedModels）
   ├─ 2. TenancyHook     : project 上下文、cross-project 校验、usage 归属
   ├─ 3. QuotaHook       : RateLimit（Key/Project/Model × RPM/TPM/ITPM/OTPM/Concurrency）
   ├─ 4. BudgetHook      : 日/月 token/cost 预算预扣 + 软限告警 + 超额 block/downgrade
   ├─ 5. CacheHook       : Exact/Semantic lookup，命中仍走配额校验与记账
   ├─ 6. RouteHook       : 选路策略（weighted / least_latency / least_cost / least_busy）
   ├─ 7. DispatchHook    : Endpoint pool、breaker/outlier、retry+jitter+retry budget、hedge
   ├─ 8. StreamHook      : 首 token 观测、流中错误分类、usage 收集
   └─ 9. UsageHook       : 结算预留、落 inference_usage、日志、Prometheus/审计/Webhook
```

建议接口（Go 伪代码）：

```go
type InferencePipeline struct {
    auth    AuthHook
    quota   QuotaHook
    budget  BudgetHook
    cache   CacheHook
    router  RouteHook
    dispatch DispatchHook
    usage   UsageHook
}
type InferenceRequest struct {
    Protocol string                 // openai_chat | openai_completions | triton | playground
    Ident    Identity
    Model    string
    Stream   bool
    Payload  map[string]any
    Estimate TokenEstimate          // prompt/max_tokens
}
```

- 先以 `ChatCompletionsHandler` 为基准抽出，Completions/Playground/Triton 改为 adapter；每个 hook 可独立单测。
- 这样可一次性修复：Completions 缺缓存/TTFT、Triton 缺 fallback/usage、Playground 绕过配额、批量缺并发限制等问题。

### 3.2 路由与容错引擎

1. **候选端点池**：`provider.Registry` 的 `Route` 扩展 `EndpointID`、`BaseURL` 池（同一 Provider 多实例/区域）、`Version`、`Tags`、`HealthState`；`resolveRoutes` 返回端点池而非单 URL。
2. **策略接口**：
   - `weighted`：对稳定池与灰度池都生效（不再仅 `hasCanary`），权重来自 DB/配置，按 `hash(api_key+model)%100` 做粘性分桶（同 Key 同模型在一段时间内保持一致，避免对话反复切换）；
   - `least_latency`：维护每个端点 EWMA 首 token 延迟与总延迟，选 `latency / weight` 最小（参考 LiteLLM `lowest_latency.py:908`）；
   - `least_cost`：按价格目录与输入 token 估算排序（参考 `lowest_cost.py:211`）；
   - `least_busy`：按 `inflight / maxConcurrency` + 窗口 RPM/TPM 余量评分（参考 `least_busy.py:580`）；
   - `priority_fallback`：保留现有顺序 fallback，作为兜底语义。
3. **Fallback 链**：支持 `fallbacks`（主模型失败回退到备用模型）、`context_window_fallbacks`（超长上下文回退）、`content_policy_fallbacks`（内容策略拒绝回退），参考 LiteLLM `types/router.py:174-179, 240-242` 与 OpenRouter 模型 fallback 文档。
4. **重试与 hedge**：
   - 重试策略：`maxAttempts=1+MaxRetries` 保持不变，但退避改为 full jitter 指数：`min(maxDelay, base * 2^(try-1)) * rand(0.5..1)`；仅对 `408/429/5xx/连接失败/超时（首字节前）` 重试；解析并尊重上游 `Retry-After`（参考 Envoy `retry_state_impl.cc:318-337`）；
   - Retry budget：每个 provider/模型维护“重试次数/主请求数”预算（参考 Envoy `RetryBudgetImpl` `resource_manager_impl.h:122-156`），防止故障时重试风暴；
   - Hedge（可选 P2）：仅对首 token 超时（如 P95 的 2 倍）的请求并发第二个端点，先返回者胜出并取消另一个；复用 Envoy `HedgePolicy` 思路（`route_components.proto:1921`，`router.cc:1594-1646`），设置最大并发 hedge 比例与预算，避免成本翻倍；
   - 不允许在流已开始后重试/fallback，但要把流中错误按 `upstream_stream_error` 单独计数，计入端点健康度但不一定触发熔断（避免长回复偶发断流误杀）。
5. **受限调试头**：`X-Provider`/`X-Canary` 改为需 `gateway:debug` scope（或仅本机/管理员），默认外部 Key 忽略该头并记审计，避免调用方绕过灰度与成本策略。

### 3.3 熔断 / Outlier Detection

双层层级：
- **端点级（endpoint = provider + baseURL + model）**：滑动窗口统计（固定 interval 如 10s/30s）：
  - `consecutive_5xx`（阈值可配，如 3）；
  - `success_rate`（最小请求量 `success_rate_request_volume`，阈值如 70%）；
  - `failure_percentage`（可选）；
  - 首字节延迟异常（可配置 `max_ttft_ms`，连续 N 次超阈值）；
  - 流中错误率单列 `stream_error_rate`。
- **淘汰语义**（参考 Envoy `outlier_detection_impl.cc:389-430`）：
  - `ejection_duration = min(max_ejection_time, base_ejection_time * eject_count) + jitter`；
  - `max_ejection_percent` 限制（如 50%，且始终保留至少一个健康端点，`always_eject_one_host` 可配）；
  - 冷却结束后进入 half-open，允许有限探测并发（如 1），成功 N 次恢复 closed，失败立即重新 open 并递增 eject_count；
  - 主动健康检查（周期轻量请求）成功可提前 uneject（可选）。
- **状态共享**：淘汰状态写 Redis（key `outlier:{provider}:{endpoint}:{model}`，TTL 为 ejection_until），多副本一致；事件写日志/审计/指标 `llm_outlier_ejections_total`；管理 API 可手动恢复。
- **与 Canary 统一**：Canary 自动回滚用同一窗口指标（错误率、P95 延迟、TTFT），但动作是降低 Canary 权重（写 DB/Redis），而不是仅本地内存禁用。

### 3.4 三层分布式限流 + 预算控制

#### 3.4.1 策略模型（PG 表）

```sql
-- 示例：策略可挂在 project / api_key / model / global 上
CREATE TABLE IF NOT EXISTS quota_policy (
  id            TEXT PRIMARY KEY,
  scope_type    TEXT NOT NULL,            -- api_key | project | model | endpoint
  scope_id      TEXT NOT NULL,            -- key id / project id / model alias
  rpm           INT,
  tpm           INT,
  itpm          INT,
  otpm          INT,
  max_concurrent INT,
  budget_tokens BIGINT,
  budget_cost   NUMERIC(18,6),
  budget_period TEXT,                     -- daily | monthly | lifetime
  soft_limit_ratio NUMERIC(4,3) DEFAULT 0.8,
  over_budget_action TEXT DEFAULT 'block', -- block | downgrade
  downgrade_model TEXT,
  enabled       BOOLEAN NOT NULL DEFAULT true,
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- project 表已有 token_budget_daily/tpm_limit，可迁移合并；inference_api_key 的 token_budget 作为 key 级 lifetime/daily 策略来源
```

#### 3.4.2 Redis 数据结构与原子操作

```text
# 令牌桶（突发容量 + 稳态速率）：redis.call 原子 refill + take
tb:{scope}:{id}:{metric}   HASH {tokens, last_refill_ms, rate_per_sec, burst}

# 滑动窗口计数（RPM/TPM/日/月 token）：
sw:{scope}:{id}:{metric}:{window_start}  INTEGER  (INCRBY + EXPIRE window*2)
或 ZSET 精确滑动：zw:{scope}:{id}:{metric}  member=request_id score=timestamp_ms；Lua 清理过期并 ZCARD/ZRANGEBYSCORE SUM

# 并发租约/漏桶队列：
lease:{model}:{scope}:{id}:{req_id}  with TTL=request_timeout；ZSET 按到达时间排队，Lua 原子检查容量/取租约/超时清理

# 预算花费（日/月）：
spend:{scope}:{id}:{period_key}:cost    FLOAT (INCRBYFLOAT)
spend:{scope}:{id}:{period_key}:tokens  INTEGER
```

一次预检查按 **Key → Project → Model → Endpoint/Global** 顺序（或并行读取）取全部策略，任一超限即拒绝，返回最紧约束的 `Retry-After`；响应统一附带：

```text
X-RateLimit-Limit-Requests / X-RateLimit-Remaining-Requests / X-RateLimit-Reset-Requests
X-RateLimit-Limit-Tokens   / X-RateLimit-Remaining-Tokens   / X-RateLimit-Reset-Tokens
Retry-After: <seconds>
```

#### 3.4.3 预算控制语义

- **硬限**：`budget_tokens` / `budget_cost` 达 100% → 默认 429（`rate_limit_error`，code=`budget_exceeded`，`Retry-After` = 到日/月窗口重置秒数）；错误体包含 `budget_scope` 与重置时间（参考 LiteLLM `max_budget` / `budget_duration`）。
- **软限**：达到 `soft_limit_ratio`（默认 80%）→ 写 `task_event` 风格审计/事件与 Webhook（`budget.soft_limit`），同一周期只告警一次，指标 `llm_budget_utilization` 不再增长后重复告警。
- **超额降级**：`over_budget_action=downgrade` → 把请求模型替换为 `downgrade_model`（必须在 Key 的 AllowedModels 内或内部降级白名单校验），响应头 `X-Model-Downgraded: true` / `X-Downgrade-From: <model>`，usage 记录实际调用的模型与原模型，审计记录降级原因。
- **预扣与结算**：`Reserve = estimatePromptTokens + requestedMaxTokens`（无 `max_tokens` 用 `max(默认, min(模型上下文上限, 配置 cap))`），成功后结算实际 `usage` 的差额；流式在结束（含客户端断连）时结算；Redis 失败时采用 fail-closed 或降级到本地计数（配置项 `fail_open`），并通过 `inference_usage` 定时对账修复。
- **数据源统一**：Project/Key 策略查询走 Store（带 5s 本地缓存 + Redis pubsub 失效），管理 API 修改 Project/API Key 预算后立即广播；不再读取静态 `gateway.projectQuota`（可保留为 bootstrap 初始种子）。

### 3.5 缓存：语义缓存、计费与隔离

1. **双层缓存**：
   - `ExactCache`：key 包含 `project_scope`、`model`、`upstream_model`、`model_version`、规范化 messages、全部生成参数（`temperature/top_p/presence_penalty/frequency_penalty/max_tokens/max_completion_tokens/stop/seed/n/tools/tool_choice/parallel_tool_calls/response_format/reasoning_effort/modalities/logprobs/user`）；`cache_scope=global` 仅管理员显式开启；默认 `project`（或 `api_key`）隔离，避免跨租户数据泄露。
   - `SemanticCache`：参考 LiteLLM `redis_semantic_cache.py:86-155`，对 prompt（或规范化 messages 文本）做 embedding，使用 RedisVL/Qdrant 向量索引 + `similarity_threshold`（如 0.92）+ TTL；只对 `temperature==0` 与显式启用语义缓存的请求生效；命中后仍校验参数兼容性（模型、工具、响应格式）。
2. **命中计费**：
   - 命中前仍执行 RPM/并发/预算校验（至少 RPM 与并发；token 预算按策略）；
   - 平台侧缓存命中成本为 0（不产生上游费用），但 usage 记录 `cache_hit=true, cache_type=exact|semantic, provider="cache", prompt_tokens/completion_tokens=0 或原始 token（按账本口径）`；是否计入用户 Token 预算通过 `cache_hit_billing=free|discount|full` 配置（默认 `free`，但保存 `estimated_saved_cost` 指标）；
   - 在 `InferenceUsage` 增加字段（迁移）：`cache_hit bool`、`cache_type text`、`saved_cost numeric`；Webhook/用量报表可区分。
3. **失效与一致性**：
   - Redis key 命名 `semcache:{scope}:{model}:{version}:{hash}`；`model_version` 或模型资产 hash 变化自然失效；`Release/Rollback` 处理函数额外按旧版本前缀异步清理（SCAN+UNLINK 或版本号递增）；
   - TTL 每模型可配（默认 10 分钟，确定性/非确定性默认仅 `temperature==0` 写缓存）；
   - 单飞（singleflight）合并同 key 并发 miss，避免击穿上游；
   - 内存模式按字节上限做 LRU（当前 `keys` 仅插入序，不是 LRU，且只限条数）；
   - Redis 错误分类指标（`cache_errors_total`），不因 Redis 故障阻断主链路。
4. **指标**：接入 `IncInferenceCacheHit(model, "exact"|"semantic")`，加 `llm_cache_lookups_total{model,result}`、`llm_cache_latency_seconds`。

### 3.6 可观测性

| 维度 | 已有 | 需补充 |
| --- | --- | --- |
| 模型延迟 | `llm_request_duration_seconds{model}` 直方图；内置 P95（200 样本） | 加 `provider`/`stream` 标签；内置 P99、P95；滚动窗口 t-digest；PromQL `histogram_quantile(0.99, ...)` |
| 首 token / TPOT | `llm_ttft_seconds{model}`、`llm_tpot_seconds{model}` 仅流式 Chat/Playground | 补齐 Completions 流式；非流式按 `latency/completion_tokens` 估算并明确标注 `estimated`；加 `provider` 标签与 token/s 直方图 |
| 错误率 | `llm_requests_total{model,status}`、provider 请求 status/stream | 加 `error_class`（timeout/unreachable/429/5xx/stream_abort/client_cancel）；项目维度通过 usage 表聚合 |
| 路由/熔断 | `llm_circuit_state`、`llm_fallbacks_total` | 端点级 outlier ejections/active、half-open 探测、retry budget 使用率、Canary 窗口请求/错误率/回滚事件 |
| 缓存/限流/预算 | 无（`llm_cache_hits_total` 未打点） | 缓存 lookup/hit/miss/latency；限流拒绝 `{scope,metric}`；并发租约数；预算利用率/软限/硬限/降级次数 |
| 仪表盘与告警 | 仅有 metrics endpoint，无前端面板 | 提供 Grafana JSON dashboard（per-model/per-provider 延迟 P50/P95/P99、TTFT、TPOT、吞吐、错误率、成本、预算、熔断）与 AlertRule（预算 80%/100%、P99 超阈、错误率、熔断打开、Canary 回滚） |
| API 统计 | `/api/v1/inference/stats` 返回 model P95/avg TTFT/TPOT/requests/errors/tokens | 扩展 P99、provider 明细、cache hit rate、queue wait、budget；修复 5 分钟 janitor 清零累计计数问题（累计计数单独保留，延迟窗口单独清理） |
| 日志/安全 | `InferenceRequestLog` 有 requestId/model/provider/tokens/cost/TTFT/TPOT/fallbackFrom | 增加 `route_strategy`、`attempt_count`、`cache_hit`、`queue_wait_ms`、`error_class`、`upstream_request_id`；客户端错误统一脱敏，不透传 `sendErr.Error()` 原始网络错误 |

### 3.7 多租户与安全闭环

1. **身份链**：`InferenceAPIKey.Project` 改为/关联 `ProjectID`；认证后加载 Project 信息（enabled、预算策略、allowed models 可选），若 Project 不存在或禁用则 403；静态 env Key 映射到配置的 `default` 项目并同样纳入限流/预算（可配置 `staticKeyUnlimited` 仅 dev）。
2. **授权**：强制校验 `Scopes`（如 `inference:chat`、`inference:completions`、`inference:models`、`inference:batch`、`gateway:debug`）；修复 `AllowedProjects` 语义（仅在支持目标项目头/参数时校验目标是否在列表，否则至少不把自身 Project 做无效比较）；`/v1/models`、`/v2/models` 过滤为 Key 允许的模型集合；`AllowsModel` 同时用于路由 fallback/降级目标校验。
3. **缓存隔离**：默认 `cache_scope=project`，禁止全局跨项目共享除非显式配置并由管理员开启；APIKey 哈希不进入日志明文。
4. **缓存失效传播**：Revoke Key/修改预算/启停项目后发 Redis Pub/Sub `invalidate:key` / `invalidate:policy`，所有副本清本地缓存；本地缓存 TTL 从 5s 降到 1s 作为兜底。
5. **审计**：`X-Provider`/`X-Canary`/缓存绕过/降级/预算拒绝/越权模型访问全部写审计日志（actor=key id + project，资源=model/key）。

---

## 4. 实施路线与验收

| 阶段 | 改造内容 | 覆盖条目 | 验收标准 |
| --- | --- | --- | --- |
| **Phase 1（P0，2-3 周）** | Redis 状态平面（限流/预算/并发/熔断/Canary 共享）；三层限流 + Token Bucket/滑窗 + 并发租约；Project/Key 预算接入 PG 并支持日/月 + 软限/硬限/降级；多租户鉴权修复（scopes/AllowedProjects/Project enabled/模型过滤/Key 吊销广播）；统一 Pipeline 骨架并让全部入口接入配额与记账 | G-01、G-02、G-03、G-08、G-09（基础部分） | 双副本/三副本下同一 Key RPM/TPM 精确共享；预算日/月切换与 80%/100% 告警；超额 429 含正确 `Retry-After` 或降级；禁用项目/吊销 Key 1s 内全副本拒绝；跨项目缓存隔离；Playground/Triton/Completions/Chat 用量一致落库 |
| **Phase 2（P1，2-3 周）** | 动态路由（权重/延迟/成本/最少忙）、多端点池、jittered retry + retry budget、尊重 Retry-After、可选 hedge；端点级 outlier detection + half-open 探测；精确/语义双缓存 + 版本失效 + singleflight + 命中计费策略；补全指标/统计 API/脱敏错误；并发公平排队与 bulkhead | G-04、G-05、G-06、G-07、G-10 | 按延迟/成本策略可观测地改变流量分配；连续失败端点被隔离并按退避恢复；故障注入 429 时遵守 Retry-After 且重试受预算限制；缓存命中不计上游费用但记录/校验租户配额；P99/TTFT/TPOT/缓存/熔断指标完整且 Grafana 面板可用 |
| **Phase 3（P2，1-2 周）** | 模型目录定价透明（`/v1/models` 扩展、`/v1/models/:id/endpoints`）；路由/Canary 配置落库、分阶段放量、热更新、调试头 scope 控制；可选 Envoy sidecar/hedge 增强 | G-11、G-12 | 模型目录公开价格/上下文/端点健康；Canary 按 5%→25%→100% 晋级并持久化回滚状态；`X-Canary` 非调试 Key 被忽略并审计；配置变更无需重启生效 |

### 关键测试矩阵（新增/回归）

- **多副本限流/预算**：并发 N 副本发请求，验证 Redis 计数一致、重启后预算从 PG 对账恢复、流式断连结算差额。
- **路由与容错**：Mock 上游注入延迟/5xx/429+Retry-After/流中途断开，验证策略选路、熔断状态迁移、半开探测、retry budget、hedge 只在前缀阶段触发。
- **缓存**：同项目命中/跨项目不命中、`temperature>0` 不命中、参数变更不碰撞、版本发布失效、模型发布/回滚清缓存、并发 miss singleflight。
- **多租户**：禁用 Project、过期/吊销 Key、错误 scope、AllowedModels 限制、模型列表过滤、Playground/批量/Triton 入口均受控。
- **契约一致性**：Chat/Completions/Playground/Triton 四种入口在成功、流式、429、5xx、客户端取消下产生一致的 usage、audit、metrics 与错误码。

---

## 5. 参考项目代码位置索引（已核实）

### LiteLLM（`github.com/BerriAI/litellm`，main）

- 路由策略：`litellm/router_strategy/simple_shuffle.py`（权重随机）、`lowest_latency.py:266, 640, 908`（`LowestLatencyLoggingHandler`/延迟评分）、`lowest_cost.py:44, 132, 211`（成本路由）、`least_busy.py:412, 541, 580`（最少忙）、`budget_limiter.py:103-118, 600`（provider/deployment 预算窗口）
- Router 配置与 fallback：`litellm/types/router.py:133-179, 229-242`（`routing_strategy`、`fallbacks`、`context_window_fallbacks`、`content_policy_fallbacks`、`retry_policy`、`cooldown_time`、`allowed_fails`）；注：`litellm/router.py` 现为门面，核心在 `RouterCore`/Rust core
- 冷却/故障处理：`litellm/router_utils/cooldown_handlers.py:565-788`（`_should_cooldown_deployment`/`set_cooldown_deployments`/`async_get_cooldown_deployments`）、`922-967`（stream TTFT/stall 冷却判断）、`litellm/router_utils/cooldown_cache.py`
- 多租户/模型限流：`litellm/proxy/hooks/parallel_request_limiter_v3.py:158-340`（`RateLimitedModel` 与描述符）、`529-640`（descriptor key/合并/sliding-window）、`litellm/proxy/_types.py:1923-1955, 2090-2120`（`max_budget`/`soft_budget`/`budget_duration`/`model_max_budget`/`model_rpm_limit`/`model_tpm_limit`）
- 模型预算：`litellm/proxy/hooks/model_max_budget_limiter.py:86-130`（org/project/key/team/user/tag 实体模型预算窗口）
- 语义缓存与缓存命中回调：`litellm/caching/redis_semantic_cache.py:86-155, 207-312, 393-397`（embedding + similarity threshold + TTL）；`litellm/caching/caching_handler.py:112-126, 317-336`（缓存命中/流式重放回调）；`litellm/caching/qdrant_semantic_cache.py`、`redis_cache.py`
- 模型定价：`litellm/router_utils/model_group_pricing.py`

### OpenRouter（闭源平台，无官方网关实现源码；参考公开文档与 API 契约）

- 模型目录/定价：`https://openrouter.ai/docs/api-reference/list-available-models`
- Provider 路由：`https://openrouter.ai/docs/guides/routing/provider-selection`（`order`、`allow_fallbacks`、`sort: price|latency|throughput`、`only/ignore` 等）
- 模型 fallback 数组：`https://openrouter.ai/docs/guides/routing/model-fallbacks`
- 模型路由概览：`https://openrouter.ai/docs/features/model-routing`

### Kong（`github.com/Kong/kong`，master）

- 插件体系：`kong/pdk/plugin.lua`（插件生命周期 Phase）、`kong/db/schema/plugin_loader.lua`（插件加载）
- 限流插件：`kong/plugins/rate-limiting/handler.lua:29-45`（RateLimit/Retry-After 响应头）、`schema.lua:7, 49-67, 86-92`（second..year、policy local/cluster/redis、limit_by）、`policies/init.lua`（shared dict/Redis 计数）
- Key 认证：`kong/plugins/key-auth/handler.lua:20-71`（凭据→Consumer、头注入）
- 负载均衡健康检查：`kong/runloop/balancer/healthcheckers.lua:135-188, 228-250`（passive/active 健康检查）、`kong/runloop/balancer/targets.lua`

### Envoy（`github.com/envoyproxy/envoy`，main）

- Outlier detection 配置：`api/envoy/config/cluster/v3/outlier_detection.proto:34-191`（`consecutive_5xx`、`interval`、`base_ejection_time`、`max_ejection_percent`、`enforcing_success_rate`、`failure_percentage_*`、`max_ejection_time_jitter`）
- Outlier 实现：`source/common/upstream/outlier_detection_impl.cc:52-99, 243-293, 389-430`（eject/uneject、检测器初始化、退避隔离）
- Circuit breaker / retry budget：`source/common/upstream/resource_manager_impl.h:65-71, 85-156`（connections/pending_requests/requests/retries 限制、`RetryBudgetImpl`）
- 重试与 Retry-After：`source/common/router/retry_state_impl.cc:91-103, 163-177, 318-337`（jittered exponential backoff、`shouldRetryHeaders` 解析 reset interval）
- Hedge：`api/envoy/config/route/v3/route_components.proto:1921`（`HedgePolicy`）、`source/common/router/router.cc:391, 1594-1646`（hedge_on_per_try_timeout 执行）
- 限流 filter：`source/extensions/filters/http/local_ratelimit/local_ratelimit.cc:37-47`（token bucket：fill_interval/max_tokens/tokens_per_fill）、`source/extensions/filters/http/ratelimit/ratelimit.cc`（外部 RateLimit 服务）

---

## 6. 现有测试基线

```text
$ go test ./internal/gateway/... ./internal/provider/...
ok   base/internal/gateway
?    base/internal/gateway/auth [no test files]
?    base/internal/gateway/quota [no test files]
?    base/internal/gateway/semcache [no test files]
?    base/internal/gateway/stats [no test files]
ok   base/internal/provider
```

已有测试覆盖：fallback + 熔断 + `X-Provider` 强指定、流式本地用量/成本日志、API Key 白名单 + RPM、Models/Provider Catalog/Evaluate、Canary 自动回滚、Completions/Triton 转发与鉴权、PlaygroundStream delta/done/usage 与首字节前 fallback。**缺口**：`quota`、`semcache`、`stats` 三个子包无独立单测；没有多副本/分布式状态、预算上限、缓存跨租户隔离、并发队列公平性、流中错误熔断语义的测试；改造时建议先为这些行为补表驱动单测与 httptest 集成测试。