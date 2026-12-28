# 可观测性模块对标分析与改进方案

> 对标对象：Prometheus、Grafana、OpenTelemetry、Langfuse、Arize Phoenix  
> 审计日期：2026-12-28  
> 审计范围：`/home/<deploy-user>/goproject/src/base` 的可观测性模块（`internal/metrics/`、`internal/tracing/`、网关/Worker/审计/日志链路、Prometheus/Alertmanager/Grafana 部署与仪表盘）  
> 审计方式：只读源码与部署清单审计（未修改任何源码）；对标项目官方文档与 GitHub 源码路径已逐一核实可达（HTTP 200）；定向测试基线已执行

---

## 0. 结论摘要

**总体判断：项目并非“只有 tasks-by-phase / queue-depth 两个指标”。`internal/metrics/metrics.go` 已定义 27 个指标，覆盖 HTTP、任务/训练阶段、队列、对账、并发、推理网关 TTFT/TPOT/Token/成本/Provider/降级/熔断/缓存和漂移；同时已具备 PostgreSQL 推理请求日志与用量台账、OTel Go 依赖与初始化骨架、Prometheus 抓取配置、Grafana Dashboard、Compose/Helm 告警规则。但“监控栈能真正用于生产值班”的关键闭环几乎全部断裂：**

1. **看板与真实指标契约漂移**：Grafana 18 个面板中 6 个推理面板查询已不存在的旧指标名（`inference_*`）；`tasks_submitted_total` 与 `llm_cache_hits_total` 打点函数从未被调用；核心外部 API `/v1/*`、`/v2/*` 未经过 HTTP 指标中间件。
2. **告警规则大量失效且不可送达**：Compose 告警规则引用了不存在的 `llm_inference_requests_total`，熔断器 `== 1` 只匹配 half_open 而非 open（2），且 `alerting-rules.yml` 未挂载进容器、无 Alertmanager；Helm 规则引用不存在的 `compute_queue_depth`，预算告警按不存在的 `project` 标签分组且速率/小时单位混用；Helm 中 `prometheusRule`/`alertmanager`/`serviceMonitor` 默认全部关闭，Alertmanager 模板只有 ConfigMap 没有工作负载。
3. **GPU 与训练资源完全不可观测**：无 GPU 利用率、显存、GPU 空闲、训练 Pod 资源与失败率指标；仅直接抓取单个 `vllm:8000` 的原生指标，无 node-exporter、DCGM exporter、kube-state-metrics、Postgres/Redis exporter。
4. **Trace 没有端到端贯穿**：OTel 依赖与 `tracing.Init` 已存在，但默认关闭、Compose/Helm 未注入 `OTEL_EXPORTER_OTLP_ENDPOINT`/`TRACING_ENABLED`、无 Collector/Tempo/Jaeger；未设置 W3C Propagator、Resource 与 `Shutdown`；仅业务路由有 `otelhttp` 服务端 Span，无 DB/Redis/K8s/调度器/Worker/Gateway 上游子 Span，也无异步任务链路关联。
5. **日志没有集中聚合**：训练/推理日志仅经 API SSE 实时读取 K8s Pod 日志，Pod 删除或 K8s 不可用即丢失；Go 使用标准库 `log.Printf`，无 JSON、级别、request_id/trace_id；无 Loki/ELK/Vector/Fluent Bit；审计日志仅中间件记录 GET 读请求且无保留策略。
6. **LLM 可观测性有台账基础但缺 Trace 级能力**：有 `inference_request_log` / `inference_usage`（token、TTFT/TPOT、成本、Provider/项目/API Key），但无 prompt/completion、请求参数、session、多步 Span/Trace 树、质量评分与评测联动；Playground SSE/Triton/批量推理入账不完整，成本币种口径不统一。
7. **Grafana 面向业务/用户的面板不足**：仅一份 `阶段C 推理平台` 看板，无变量、无成本/预算/Provider/熔断/降级/缓存/训练失败/GPU/项目维度面板；数据源 provisioning 未设置 `uid`，面板却按 `uid: Prometheus` 引用，存在数据源绑定失败风险；应用内置 `GatewayView` 仅展示最近 20 条流水与进程内快照，`DashboardView` 只有统计卡与最近列表。

### 0.1 成熟度评估

| 维度 | 当前能力 | 评分（0–5） | 对标目标 |
|---|---|---:|---|
| 指标定义广度 | 27 个指标覆盖 HTTP/任务/训练/推理/成本/熔断/缓存/漂移 | 3.0 | Prometheus 规范 + 全栈资源/业务指标 |
| 指标真实有效性 | 部分指标未打点、旧指标名、标签缺失、路由覆盖不全 | 1.5 | 指标契约与看板/告警 100% 对齐 |
| 告警规则 | 两套规则分叉，多条规则永不触发/误判，无预算/训练/GPU/目标存活 | 1.0 | Prometheus 规则最佳实践 + SLO 多窗燃尽 |
| 告警投递 | Compose 无 Alertmanager；Helm 默认关闭、仅 ConfigMap、占位 webhook | 0.5 | Alertmanager 分组/抑制/静默/飞书/PagerDuty |
| Trace 追踪 | 有 OTel 依赖与初始化，但仅业务路由 Server Span，部署未启用 | 1.0 | OTel 端到端 submit→schedule→train→infer |
| 日志聚合 | 仅实时 SSE，无集中存储/检索/留存/结构化 | 0.5 | 结构化日志 + Loki/ELK + trace 关联 |
| LLM 可观测性 | PG 请求日志/成本台账 + 部分指标 + 前端少量视图 | 2.0 | Langfuse/Phoenix 级 Trace、Prompt、成本、评测 |
| 仪表盘 | 1 份 Grafana（6 面板无数据）+ 简单内置页 | 1.5 | 分角色/分业务 Grafana + 用户侧用量成本视图 |
| 可观测性工程化 | 无指标/规则单测，无 CI 契约校验，配置分叉 | 1.0 | promtool 单测、CI 校验、provisioning 可复现 |

### 0.2 最高优先级问题

- **P0｜G-01 告警表达式/指标契约错误**：Compose 错误率/限流告警引用不存在的 `llm_inference_requests_total`；熔断告警判断 `==1`（half_open）而非 `==2`（open）；Helm 队列告警引用不存在的 `compute_queue_depth`；预算告警 `by(project)` 无此标签且 `rate`（每秒）与“日预算/24”（每小时）单位不一致。
- **P0｜G-02 告警链路未部署/不可送达**：Compose 只挂载 `prometheus.yml`，未挂载 `alerting-rules.yml`，`alertmanager.targets: []` 且无 Alertmanager 服务；Helm `prometheusRule.enabled=false`、`alertmanager.enabled=false`、`serviceMonitor.enabled=false`，Alertmanager 模板仅 ConfigMap 无 Deployment/Service，空 webhook 回退到 `localhost:9093/-/debug/lastError`。
- **P0｜G-03 GPU/训练资源盲区**：无 GPU 利用率/显存/空闲、无节点/容器/K8s 指标、无训练任务失败率/耗时/资源用量；无法支撑“GPU 空闲告警”“队列积压/任务失败率告警”。
- **P0｜G-04 看板与关键指标失效**：Grafana 第 11–16 号 6 个推理面板查询旧指标名（实际为 `llm_*`）无数据；数据源未显式 `uid: Prometheus`；`tasks_submitted_total`、`llm_cache_hits_total` 从未递增；`/v1/*`、`/v2/*` 未走 HTTP 指标/追踪中间件。
- **P1｜G-05～G-12**：OTel Trace 不端到端、日志不集中、审计日志设计缺陷、指标缺项目/版本/币种标签与多副本重复、告警覆盖与 SLO 缺失、LLM 缺 Trace 级观测、用户侧仪表盘薄弱、成本口径不统一。

### 0.3 测试基线

- `go test ./internal/metrics ./internal/tracing -count=1`：**无测试文件**（`[no test files]`）。
- `go test ./internal/gateway/... -count=1`：`internal/gateway` 通过；`auth/quota/semcache/stats` 均无测试文件。
- 项目中无 `promtool` 规则单测、无 Dashboard/告警指标名契约测试、无 OTel 冒烟测试、无日志脱敏测试。

---

## 1. 模块现状与数据流

### 1.1 资产地图

| 层 | 文件/目录 | 规模/内容 | 现状与职责 |
|---|---|---|---|
| 指标定义 | `internal/metrics/metrics.go` | 486 行，27 个指标 | HTTP 3 个；任务/训练/队列/对账/并发/漂移 9 个；推理网关 8 个；Provider/成本/降级/熔断/缓存 7 个；含 Middleware、`/metrics` Handler、路由 pattern 上下文 |
| 指标采样 | `internal/worker/worker.go:136-220` | `runMetricsLoop` 每 10s | 采样 `tasks_by_phase`、`queue_depth`、`training_jobs_by_phase`；`runDriftSensor` 每 5 分钟检测 prompt_length 漂移 |
| HTTP 中间件 | `internal/handler/routes.go:389-411` | 业务路由 | `metrics.Middleware` 仅包 `businessRoutes`；`otelhttp.NewHandler` 仅包 `routes`（同一批业务路由）；`/v1/*`、`/v2/*`、`/metrics`、`/healthz` 单独注册未包 |
| 网关埋点 | `internal/gateway/gateway.go`、`completions.go`、`playground_stream.go`、`triton.go` | 多处 | Chat/Completions 写入指标 + 请求日志 + 用量；Playground SSE 只打指标/内存统计；Triton 只打请求日志+请求指标；批量推理 `PlaygroundCallWithIdentity` 只写请求日志不写用量 |
| 内存统计 | `internal/gateway/stats/stats.go` | 约 200 行 | 进程内按模型统计，延迟窗口 200 条，空闲 5 分钟由 janitor 删除整个模型条目（累计计数清零）；单实例内有效 |
| 追踪 | `internal/tracing/tracing.go` | 70 行 | 支持 stdout / OTLP gRPC exporter；未设置 Propagator、Resource、Shutdown；`bootstrap.go:70` 调用 `tracing.Init` |
| 追踪配置 | `configs/config.yml:180-183`、`internal/config/config.go:203-210` | 默认 `enabled: false` | 配置与 env 绑定存在，但部署清单未注入 |
| LLM 台账 | `migrations/016_inference.sql`、`017_gateway_governance.sql`；`internal/store/inference.go`、`governance.go` | 两表 + 索引 | `inference_request_log`（request_id/model/provider/model_version/api_key/project/status/stream/tokens/cached/prompt_length/ttft/tpot/latency/total_cost/error）；`inference_usage`（tokens/input/output/total_cost/latency/ttft/tpot/fallback_from/error） |
| 网关用量 API | `internal/handler/governancehandler.go`；`web/src/views/GatewayView.vue` | 2 个 GET API + 1 页面 | `/api/v1/inference/usage`、`/usage/summary`；前端只展示最近 20 条流水和内存快照 |
| 审计日志 | `migrations/009_audit.sql`、`internal/handler/routes.go:348-386`、`internal/store/task.go:1161-1195` | 1 张表 | 中间件对所有 GET 请求异步开 goroutine 写 `audit_log`；部分治理写操作手工写审计；无清理任务 |
| 日志流 | `internal/logic/logstream.go`、`internal/k8s` StreamLogs | 68 行 logic | 任务/训练 Worker 日志经 K8s API 实时 SSE 返回，要求 owner 权限；无持久化、无检索、无归档 |
| Prometheus | `deployments/prometheus.yml`、`deployments/docker-compose*.yml`、`helm/templates/service-monitor.yaml` | v2.53.0 | 仅抓 `server:8080` 与 `vllm:8000`；30s 间隔；无 node/DCGM/kube-state/DB/Redis exporter；TSDB 15d 保留 |
| 告警规则 | `deployments/alerting-rules.yml`、`helm/templates/prometheus-rule.yaml`、`helm/templates/alertmanager.yaml` | 两套规则 | Compose 规则与 Helm 规则分叉；均存在失效表达式；Alertmanager 在 Compose 缺失、Helm 仅 ConfigMap 且默认关闭 |
| Grafana | `deployments/grafana/dashboards/compute-platform.json`、`provisioning/*` | 30KB，18 面板 | 数据源 `http://prometheus:9090`；面板含旧指标名；无变量；无 Helm Grafana 模板 |
| 内置仪表盘 | `web/src/views/DashboardView.vue`、`internal/logic/dashboardlogic.go` | 4 卡 + 列表 | `DashboardView` 展示任务/服务/模型统计与最近任务/训练；`DashboardLogic` 自定义仪表盘仅后端部分 CRUD，无前端消费 |
| 成本估算 | `internal/logic/costestimatelogic.go` | 28 行 | 训练成本按 workers×GPU×timeout×2.0（美元/GPU·h）估算；无实际用量汇总；币种与前端 ¥ 展示不一致 |

### 1.2 现有 27 个指标清单与打点状态

| 分组 | 指标 | 标签 | 打点状态/问题 |
|---|---|---|---|
| HTTP | `http_requests_total` | method, path, status | 仅业务路由；`/v1/*`、`/v2/*`、`/auth/*`、健康检查未覆盖 |
| HTTP | `http_inflight_requests` | — | 同上，仅业务路由 |
| HTTP | `http_request_duration_seconds` | method, path | 同上；默认桶上限 10s，长流式响应落 +Inf |
| 任务 | `tasks_submitted_total` | — | **`metrics.IncTaskSubmit` 无任何调用点，恒为 0** |
| 任务 | `tasks_by_phase` | phase | Worker 每 10s 从 PG 采样；多副本 HPA 时各 Pod 各打一份，看板 `sum` 会重复计数 |
| 队列 | `queue_depth` | — | Worker 每 10s 采样 Redis 队列；无 queue/priority 维度；Redis 不可用/DB 回退队列未体现 |
| 调度 | `reconcile_total` / `reconcile_errors_total` | — | 无 task/training/type 标签；成功/失败粒度粗 |
| 调度 | `concurrency_in_use` | group | Worker 打点；仅当前进程视角 |
| 调度 | `drift_prompt_length_avg` / `drift_alerts_total` | model / — | 仅超过基线 1.5 倍时递增；与 Worker 日志判定（±30% / p95 ±50%）不一致；`drift_alerts_total` 无 model 标签 |
| 训练 | `training_jobs_by_phase` | phase | Worker 采样；仅阶段数量，无失败率/耗时/资源/重试/队列指标 |
| 推理 | `llm_requests_total` | model, status | Gateway Chat/Completions/Playground/Triton 调用；缺 provider/project/route/stream/error_type |
| 推理 | `llm_request_duration_seconds` | model | 同上；Triton 传入 0 tokens、无 TTFT/TPOT |
| 推理 | `llm_ttft_seconds` / `llm_tpot_seconds` | model | 仅流式且 TTFT/TPOT >0 时记录 |
| 推理 | `llm_tokens_total` | model, type | 同上 |
| 推理 | `llm_inflight_requests` / `llm_queue_depth` | model | Gateway 内部并发/队列；仅进程内视角 |
| 推理 | `llm_service_replicas` | service, type | Worker 定期采集 InferenceService ready/current |
| Provider | `llm_provider_requests_total` | provider, model, status, stream | Chat/Completions/Playground 记录；Triton 未记录 |
| Provider | `llm_provider_duration_seconds` | provider, model | 同上 |
| Provider | `llm_provider_tokens_total` | provider, model, type | prompt/completion/cached；Triton 未记录 |
| 成本 | `llm_cost_total` | provider, model | **无 project/api_key/currency 标签**；`cost>0` 才记录；`ObserveInferenceProvider` 接收 `version` 参数但未使用（`metrics.go:350-369`） |
| 降级 | `llm_fallbacks_total` | model, from_provider, to_provider | Gateway 路径记录；无原因标签 |
| 熔断 | `llm_circuit_state` | provider, model | 0=closed、1=half_open、2=open（`metrics.go:374-385` 及 `SetInferenceCircuitState`）；告警表达式写错 |
| 缓存 | `llm_cache_hits_total` | model, type | **`metrics.IncInferenceCacheHit` 无任何调用点，恒为 0** |
| Go/进程 | `go_*`、`process_*` | — | 由 client_golang 默认 collector 提供（非自定义） |

### 1.3 数据流现状

- **指标链路**：`/metrics` 暴露默认 registry → Prometheus 每 30s 抓 `server:8080/metrics` 与 `vllm:8000`（vLLM 仅在 `--profile llm` 时存在）→ Grafana 查询 Prometheus。业务路由经 `metrics.Middleware`，但 `/v1/*`、`/v2/*` 绕过；Worker 采样任务/训练/队列指标；Gateway 内部打推理指标。
- **追踪链路**：`bootstrap.go:70` → `tracing.Init` → 若 enabled 且配置 exporter 则设全局 TracerProvider（stdout 或 OTLP gRPC）；`routes.go:405-407` 仅对 `businessRoutes` 包 `otelhttp.NewHandler`；无下游传播与手动 Span。
- **日志链路**：Go 标准库 `log.Printf` 输出 stdout；训练/任务日志经 K8s API 实时 SSE；无日志采集器/存储；审计日志写 PG `audit_log`。
- **LLM 可观测链路**：Chat/Completions 请求 → 内存 `stats` + Prometheus 指标 + 异步 goroutine 写 `inference_request_log`/`inference_usage`；Playground SSE → 仅指标 + 内存 stats；Triton → 指标 + 异步请求日志；批量推理 → `LogInferenceRequest`（不写 usage）；前端 `GatewayView` 读取最近 20 条 usage + 内存 stats 快照。

---

## 2. 重点检查结论

### 2.1 指标覆盖：是否仅有 tasks-by-phase / queue-depth？是否有 GPU 利用率、显存、推理 QPS/延迟/错误率？

**结论：推理 QPS/延迟/错误率/Token/成本/TTFT/TPOT 已有指标定义与大部分打点，但 GPU 利用率、显存、GPU 空闲与训练资源指标完全缺失；现有指标存在未打点、标签缺失、覆盖不全问题。**

- 已有能力（比“仅 tasks-by-phase/queue-depth”强）：
  - HTTP 请求量/延迟/在途；任务阶段/提交/队列/对账/并发；训练任务阶段；推理 QPS（`llm_requests_total`）、错误状态（status 标签）、端到端延迟、TTFT、TPOT、Token、并发、排队、副本数；Provider 请求/延迟/Token/成本/降级/熔断/缓存；Prompt 长度漂移。
- 关键缺陷：
  1. `tasks_submitted_total`、`llm_cache_hits_total` 从未递增；Grafana “任务提交吞吐”面板恒为 0。
  2. `ObserveInferenceProvider(provider, model, version, ...)` 接收 `version` 但未建 `model_version` 标签，无法按模型版本区分；`llm_cost_total` 只有 `provider,model`，没有 `project` 与 `currency`。
  3. `llm_requests_total` 仅有 `model,status`，无 `provider`、`project`、`stream`、`endpoint`、错误类型；多租户/项目级错误率无法直接聚合。
  4. `/v1/chat/completions`、`/v1/completions`、`/v2/models/.../infer`、`/v1/chat/completions/batch` 等通过 `server.AddRoute` 单独注册（`routes.go:266-323`），不在 `metrics.Middleware`/`otelhttp` 包裹范围内，HTTP 层 QPS/延迟/错误完全缺失；只能依赖网关内部指标。
  5. 无 GPU 利用率、显存使用/总量、GPU 空闲、功耗、温度、ECC/XID；`deployments/prometheus.yml` 只抓 `server` 与单个 `vllm`，无 DCGM exporter、node-exporter、kube-state-metrics、Postgres/Redis exporter；`internal/k8s/inference_controller.go:604-634` 内部抓取 `vllm:gpu_cache_usage_perc` 仅用于自动扩缩容，未暴露为平台指标。
  6. 无训练任务资源/性能指标：无训练成功/失败计数、耗时、重试、队列等待、GPU 时、训练吞吐；只有 `training_jobs_by_phase` 的 10s 快照。
  7. 队列指标 `queue_depth` 只有全局一条 gauge，无 queue/priority 标签；无 DB 回退队列、无等待时长直方图；多副本下后台采样 gauge 会重复。
  8. 历史/趋势数据依赖 Prometheus 15 天保留，无 recording rules 聚合 SLO/成本/日用量。
- 对标做法：
  - Prometheus 指标命名/标签规范（`https://prometheus.io/docs/practices/naming/`）与 recording rules 最佳实践（`https://prometheus.io/docs/practices/rules/`）；用 exporter 标准化硬件/K8s/DB 指标（DCGM exporter、node-exporter、kube-state-metrics、postgres_exporter、redis_exporter）。
  - Grafana 11 已内置 Prometheus 数据源，应通过统一 provisioning 与变量驱动多维度面板（`https://grafana.com/docs/grafana/latest/datasources/prometheus/`）。
- 优先级：**P0（G-03、G-04）/ P1（G-08）**。

### 2.2 告警：是否有告警规则？队列积压/任务失败率/GPU 空闲是否可触发告警？

**结论：有告警规则文件，但当前版本下关键告警要么表达式错误永不触发、要么阈值错误、要么根本没有部署与通知链路；队列积压（Compose）、任务失败率、GPU 空闲、训练失败均无有效告警。**

- **Compose 告警规则（`deployments/alerting-rules.yml`）**：
  - `HighInferenceErrorRate`（L19-23）与 `ConcurrencySlotFull`（L43-47）使用不存在的 `llm_inference_requests_total`，实际指标为 `llm_requests_total` → PromQL 返回空，**永不告警**。
  - `CircuitBreakerOpen`（L33-37）表达式为 `llm_circuit_state == 1`；代码定义 `closed=0 / half_open=1 / open=2`，表达式只匹配半开，**真正 open 时不告警**，与告警说明“open”相反。
  - `HighTTFTP99`（L6-15）用 P99 > 2×历史 P50 作为阈值：P99 与 P50 天然差距大（如 50ms vs 100ms 即触发），且无最小请求量门槛，低流量下极易误报/抖动。
  - 规则文件未挂载进 Prometheus 容器：`docker-compose.yml:201-212` 与 `docker-compose.prod.yml:135-146` 只挂载 `prometheus.yml`，而 `prometheus.yml` 的 `rule_files: [alerting-rules.yml]` 指向容器内不存在的文件 → 规则无法加载。
  - `prometheus.yml` 的 `alerting.alertmanagers.targets: []`；Compose 未定义 Alertmanager 服务，Prometheus 即使有告警也无处发送。
- **Helm 告警规则（`helm/templates/prometheus-rule.yaml`）**：
  - `QueueBacklog`（L49-55）使用不存在的 `compute_queue_depth`，实际为 `queue_depth` → 队列积压告警永不触发。
  - `BudgetThresholdWarning`（L78-87）`sum(rate(llm_cost_total[1h])) by (project)`：`llm_cost_total` 没有 `project` 标签（只有 `provider,model`）→ 结果为空；`rate(...[1h])` 单位是“成本单位/秒”，右侧 `(dailyPerProject / 24) * warningRatio` 是“成本单位/小时”，单位不一致；即使补了标签也会按错误阈值触发。告警注释写“USD/日”，但指标未定义币种。
  - `PodCrashLooping`（L66-68）依赖 `kube_pod_container_status_restarts_total`，但抓取配置/Chart 中没有部署 kube-state-metrics 与对应 ServiceMonitor，默认环境无此指标。
  - `HighInferenceErrorRate` 注释称“14.4 倍速错误预算燃尽”，表达式实际是“1h 错误率 > 2%”的固定阈值，并非多窗多燃率公式；`HighInferenceErrorRateBurnRate` 实际是 6h 错误率 > 5% 固定阈值；属于文案误导 + 缺少真正 SLO 燃尽。
  - `prometheusRule.enabled: false`、`serviceMonitor.enabled: false`、`alertmanager.enabled: false`（`helm/values.yaml:122-144`）全部默认关闭；`helm/templates/alertmanager.yaml` 只渲染了一个 ConfigMap，无 Alertmanager Deployment/Service；没有飞书/PagerDuty 时回退到 `http://localhost:9093/-/debug/lastError`（Alertmanager 容器自身不存在的调试端点），告警等于丢弃。
  - `helm/templates/server-deployment.yaml` 未渲染 `server.extraEnv` 中的 `OTEL_EXPORTER_OTLP_ENDPOINT`/`OTEL_EXPORTER_OTLP_INSECURE`，与 tracing 相关配置也未打通（见 2.3）。
- **覆盖缺口（无论 Compose 还是 Helm）**：
  - 无队列积压告警（Compose 完全无；Helm 有但指标名错）。
  - 无任务/训练失败率告警、无训练超时/Worker 异常、无训练队列等待过久。
  - 无 GPU 空闲/GPU 利用率/显存压力/GPU 温度/ECC 告警（无数据源）。
  - 无抓取目标存活告警（`up == 0`）、无 Prometheus/Alertmanager 自监控、无 TSDB 空间/磁盘告警。
  - 无预算告警可用实现；无告警分组/抑制/静默/值班路由/runbook 链接；无告警规则测试。
- 优先级：**P0（G-01、G-02、G-09）**。

### 2.3 追踪：OpenTelemetry Trace 是否端到端贯穿 submit→schedule→train→infer？

**结论：没有。仅在代码层面引入了 OTel 依赖与 `tracing.Init`，且只对部分业务 HTTP 路由包了 `otelhttp` Server Span；部署默认未启用、无 Collector/后端，缺少传播、资源属性、优雅关闭、全部自定义 Span 与异步任务链路关联。**

- 证据：
  - `internal/tracing/tracing.go:23-65`：`Init` 按 `enabled`/`exporter`/`OTEL_EXPORTER_OTLP_ENDPOINT` 设置 TracerProvider，否则 noop；未调用 `otel.SetTextMapPropagator(...)`（默认 no-op，无法解析/注入 W3C `traceparent`）；`sdktrace.NewTracerProvider` 未加 `WithResource`（无 `service.name`/版本/环境）；不返回/不调用 `ForceFlush`/`Shutdown`（`bootstrap.go` 退出流程没有关闭 TracerProvider，批量 Span 可能丢失）。
  - 部署未启用：`configs/config.yml` 默认 `tracing.enabled: false`；Compose 未设置 `TRACING_ENABLED`/`OTEL_EXPORTER_OTLP_ENDPOINT`；`helm/values.yaml` 虽列出 `server.extraEnv.OTEL_EXPORTER_OTLP_ENDPOINT`，但 `helm/templates/server-deployment.yaml` 未渲染该字段；Compose/Helm 均无 otel-collector、Tempo、Jaeger。
  - 覆盖面：`routes.go:405-407` 的 `otelhttp.NewHandler` 只包 `businessRoutes`；`/v1/chat/completions`、`/v1/completions`、`/v2/*`、`/metrics` 等 `server.AddRoute` 路由不在其中。
  - 无手动 Span：全仓库 grep 无 `otel.Tracer(...).Start(...)`；DB（pgx）、Redis、K8s client、HTTP 上游 Provider 调用（`gateway.go:403,423`、`completions.go:57`、`triton.go:365` 使用普通 `http.Client`）均未 instrument，因此没有 `submit → schedule → train → infer` 子 Span，也没有向 Provider 传播 `traceparent`。
  - 异步任务断链：`Task`/`TrainingJob`/`ExperimentRun` 无 `trace_id`/`traceparent` 字段；API 请求 Span 在提交响应用完后结束，Worker 进程内调度/对账/运行时没有关联 Span/Link；K8s Job/Pod 无 trace 上下文注入。
  - 无 trace 与日志/指标关联：日志无 trace_id，Prometheus 指标无 exemplars，Grafana 未配置 Tempo 数据源。
- 对标做法：
  - OTel Go SDK 的 TracerProvider 生命周期（`sdk/trace/provider.go:322,337` ForceFlush/Shutdown）、W3C TraceContext Propagator（`propagation/trace_context.go:24-85`）、`sdk/resource` 设置 service.name/version/env、批量导出与 Collector（`https://opentelemetry.io/docs/collector/`）。
  - 异步链路用持久化 `traceparent`/Span Link 衔接；LLM Span 使用 OTel GenAI 语义约定（`https://opentelemetry.io/docs/specs/semconv/gen-ai/gen-ai-spans/`）。
- 改造方向：API 入口全路由启用 `otelhttp`；`tracing.Init` 设置 Resource + W3C Propagator 并返回 Shutdown；为 Gateway 上游 HTTP 客户端与 MLflow/K8s 客户端加 `otelhttp.NewTransport`；在 scheduler/worker/reconcile/训练提交、Inference 路由/Provider 调用处创建 Span；提交任务时把 `traceparent` 写入 Task/TrainingJob 记录及 K8s Job Annotation/环境变量，Worker 从记录恢复上下文；日志统一注入 trace_id/span_id；Grafana Tempo/Loki 关联。
- 优先级：**P1（G-05）**。

### 2.4 日志聚合：训练/推理日志是否集中？检索/过滤/留存策略？

**结论：没有日志聚合。训练/推理日志只是实时 SSE 通道，不落盘、不集中、不可检索；平台日志是非结构化 stdout；无采集/存储/留存/脱敏方案。**

- 证据：
  - `internal/logic/logstream.go`：`ResolveLogJob` / `ResolveWorkerLogJob` 校验 owner 后返回 K8s Job 名；`StreamLogs` 直接调用 `K8s.StreamLogs` 把 Pod 日志流式写入 HTTP 响应（SSE）。日志源是 Pod 本地 stdout/stderr，Pod 删除/驱逐/重建后历史丢失；K8s 不可用则无法查看。
  - 训练多 Worker 日志只支持按 rank 选一个 Job 读取（`traininghandler.go`），没有跨 rank 聚合、下载、归档、全文检索；日志没有 request/trace 关联。
  - 平台 Go 代码全部使用标准库 `log.Printf`（如 `worker.go`、`gateway.go`、`handler`），无 JSON 字段、无日志级别、无 `request_id`/`trace_id`/`actor`/`project` 等结构化信息；未使用 `log/slog` 或其他 logger。
  - 部署中无 Loki、Elasticsearch、OpenSearch、Fluent Bit、Vector、Filebeat、Promtail；无日志保留/轮转策略；Compose 仅保留容器默认日志驱动。
  - 审计日志 `audit_log`：迁移注释写“数据保留策略”，但无过期清理；查询 API 仅支持 `resource`、`resourceId`、`limit`，无 `actor`/`action`/时间范围/分页；`detail` 在中间件中恒为空；中间件对所有 GET 请求 `go func()` 异步写库（`routes.go:348-380`），无并发上限/重试/批量写入。
- 对标做法：
  - OTel Logs + Collector → Loki/Tempo（或 ELK）；Prometheus/Grafana 体系常用 Grafana Loki + Promtail/Alloy；日志结构化带 trace_id/request_id 实现 Metrics→Traces→Logs 下钻。
  - Langfuse/Phoenix 将 LLM 输入输出、事件、评分存为可查询的 observation/span，不走 Pod 日志临时流。
- 改造方向：
  - 统一 `log/slog` JSON logger，字段至少 `ts,level,service,env,version,request_id,trace_id,span_id,actor,project,model,route,status,latency_ms,error`；HTTP 访问日志中间件覆盖所有路由（含 `/v1/*`）。
  - 部署 Fluent Bit/Vector/Promtail → Loki（或 ClickHouse/ES）；配置 7–30 天热存 + 对象存储归档；Pod 日志持久化与按 rank 检索。
  - 训练日志在 Worker/训练任务结束时归档到 MinIO（如 `logs/{trainingJobID}/rank-{i}.log`）并保留索引；API 支持历史分页/下载/关键字过滤。
  - 审计日志改为有界缓冲 + 批量异步写入，补齐写操作覆盖（任务/训练/推理服务/密钥/工作空间/权限/模型发布）、保留策略（如 180 天热存 + 归档）与过滤分页 API；不要把每个 GET 都当成审计事件（改成访问日志/采样）。
- 优先级：**P1（G-06、G-07）**。

### 2.5 LLM 可观测性：Playground 推理的 prompt/completion/成本/延迟是否记录展示？

**结论：已有较好的“元数据台账 + 指标 + 部分前端展示”，但远未达到 Langfuse/Phoenix 的 Trace 级可观测性；Playground/Triton/批量路径入账不完整；没有 prompt/completion 内容、会话/用户、多步 Span、质量反馈与评测关联。**

- 已有能力：
  - `inference_request_log` 与 `inference_usage` 记录 request_id、provider、model、model_version、api_key_id、project、status、stream、tokens/cached tokens、ttft/tpot/latency、total_cost、fallback_from、error、is_canary（`migrations/016,017`；`store/inference.go:231-278`、`store/governance.go:118-205`）。
  - 指标：`llm_requests_total`、`llm_request_duration_seconds`、`llm_ttft_seconds`、`llm_tpot_seconds`、`llm_tokens_total`、`llm_provider_*`、`llm_cost_total`、`llm_fallbacks_total`、`llm_circuit_state` 等（`metrics.go:123-247`）。
  - 前端：`PlaygroundView.vue` 展示单次 TTFT/总延迟/Token/估算成本；`EvaluationsView.vue` 展示评测平均延迟/成本/通过率；`GatewayView.vue` 展示模型流量快照与最近 20 条用量（含 tokens/成本/延迟）。
- 关键缺口：
  1. **无 Prompt/Completion 内容与请求参数**：台账只存 `prompt_length` 字符数，不存 messages/temperature/max_tokens/tools/response 内容、finish_reason、tool calls；无法回放/定位模型输出问题，也无法支持 Prompt 版本管理（Langfuse/Phoenix 核心能力）。
  2. **无 Trace/Span/Session 模型**：没有 `trace_id`、`span_id`、`session_id`、`user_id`、父子 Span/多步 Agent 树；无法把“检索→Prompt 组装→网关路由→Provider 调用→回退→评测”串起来。
  3. **路径覆盖不完整**：
     - `playground_stream.go:305-311` 只打 Prometheus 指标与内存 stats，不写 `inference_request_log`/`inference_usage`，也不走配额/项目账本；Playground 调用在用量页/成本页不可见。
     - `triton.go:258-283` 只写 `inference_request_log`（且 `ObserveInferenceRequest` 的 tokens 全为 0），不写 `inference_usage`、不记 Provider 指标/成本。
     - `gateway.go:1358-1400` `PlaygroundCallWithIdentity`（批量推理使用）失败/成功只写 `LogInferenceRequest`，成功路径不调用 `SaveInferenceUsage`，不记 TTFT/TPOT/Provider 指标，成本台账缺失。
     - 缓存命中路径（`gateway.go` 语义缓存命中）是否记用量需逐路径核对；`llm_cache_hits_total` 从未递增。
  4. **无质量/评测/反馈关联**：`inference_evaluation` 是离线评测任务表，与单次请求/会话无关联；无用户反馈（点赞/点踩）、人工标注、在线 evaluator；`inference_usage.error` 有错误文本但未脱敏/聚合分类。
  5. **成本口径与币种不统一**：训练成本估算 `constGPUHourlyPrice = 2.0` 美元（`costestimatelogic.go:11-27`）；Playground/Evaluations 前端用 `¥`（`PlaygroundView.vue:98-101`、`EvaluationsView.vue:88-91`）；GatewayView `formatCost` 只显示数字无币种；Helm 预算告警写 USD/日；`llm_cost_total` 无 `currency` 标签。任何跨模块成本聚合都会错。
  6. **统计生命周期问题**：`internal/gateway/stats/stats.go` 每模型只保留 200 个延迟样本，空闲 5 分钟删除模型条目导致累计请求/错误/Token 计数清零；前端“请求总数/成功率”基于该内存快照，重启/空闲后跳变，不能作为业务统计依据。
  7. **隐私与采样策略未设计**：若未来记录 prompt/completion，需要按租户/项目配置“内容不落库/脱敏/采样/保留 TTL”，并防止密钥/个人信息进入日志/台账/Trace。
- 对标做法：
  - Langfuse：`traces` / `observations` / `scores` ClickHouse 表（`packages/shared/src/server/clickhouse/schema.ts:2-25`）；OTLP 接收端点（`web/src/pages/api/public/otel/v1/traces/index.ts`）与批量摄入（`web/src/pages/api/public/ingestion.ts`）；trace 查询（`packages/shared/src/server/repositories/traces.ts`）；成本追踪（`https://langfuse.com/docs/model-usage-and-cost`）、Prompt 版本（`https://langfuse.com/docs/prompts/get-started`）、Scores（`https://langfuse.com/docs/scores/overview`）、Sessions（`https://langfuse.com/docs/observability/features/sessions`）。
  - Phoenix：OTel/OpenInference 原生 Span 入库（`src/phoenix/db/insertion/span.py`）、Trace 聚合（`src/phoenix/db/trace_aggregates.py`）、Trace 保留策略（`src/phoenix/db/types/trace_retention.py`、迁移 `bb8139330879_create_project_trace_retention_policies_table.py`）；会话与成本（`https://arize.com/docs/phoenix/tracing/llm-traces/sessions`、`.../cost-tracking`）；在线 evaluator（`.../evaluation/project-evaluators/overview`）。
- 改造方向：
  - 短期（P1）：统一 Gateway 观测出口 `observeInference(...)`，确保 Chat/Completions/Playground SSE/Triton/批量推理全部写指标 + 请求日志 + 用量台账（含 project/provider/model_version/cost/currency）；修复 `llm_cache_hits_total` 与 `tasks_submitted_total`；统一成本币种（建议统一为 USD 或 CNY，后端返回 `currency` 字段并统一前端格式化）；把 GatewayView 改为基于 PG 用量台账的时序聚合 API（按项目/模型/Provider/时间范围）而非内存快照。
  - 中期（P2）：引入 OTel GenAI Span（`gen_ai.operation.name`、`gen_ai.request.model`、`gen_ai.provider.name`、`gen_ai.usage.input_tokens`、`gen_ai.usage.output_tokens`、`gen_ai.response.finish_reasons`、自定义 `platform.project`、`platform.cost`、`platform.ttft_ms`、`platform.tpot_ms`、`platform.cache_hit`）并持久化 trace_id 到台账；可选接入自建 Langfuse 或 Phoenix 作为 LLM Trace 后端（推荐先评估自建 Langfuse：ClickHouse+PG+Redis+S3，与现有台账互补；Phoenix 适合偏评测/实验），或在平台内基于 PG/ClickHouse 建轻量 Trace 详情页。
  - 长期（P2/P3）：会话/用户维度、在线采样、Prompt/Completion 内容按项目开启（默认脱敏/不存正文）、用户反馈、在线 evaluator（复用 `inference_evaluation`）、数据集/实验回放、预算/成本看板与告警。
- 优先级：**P1（G-10、G-12）/ P2（G-11、G-15）**。

### 2.6 仪表盘：Grafana 是否有面向用户的业务仪表盘（任务概览/成本/推理用量）？

**结论：Grafana 只有一份偏运维的 `阶段C 推理平台` 看板，且 6 个推理面板因指标改名无数据；没有面向业务/用户的任务概览、成本、推理用量、训练、GPU 看板；应用内仪表盘也只是简单统计卡。**

- Grafana 现状（`deployments/grafana/dashboards/compute-platform.json`）：
  - 18 个面板：任务阶段、队列深度、HTTP 速率/P95/错误、提交吞吐、对账错误/吞吐、在途、并发组、训练阶段、6 个推理面板（QPS、Token、TTFT/TPOT、P95/P99、在途/排队、副本数）、vLLM 原生 3 指标。
  - **6 个推理面板（第 11–16 号）查询不存在的 `inference_*` 指标**（`inference_requests_total`、`inference_tokens_total`、`inference_ttft_seconds_bucket`、`inference_tpot_seconds_bucket`、`inference_request_duration_seconds_bucket`、`inference_inflight_requests`、`inference_queue_depth`、`inference_service_replicas`），实际指标为 `llm_*`（`metrics.go:128-247`），面板无数据。
  - 面板 5“任务提交吞吐”查 `tasks_submitted_total`，该指标从未递增，恒为 0。
  - 面板 2 `queue_depth`、面板 11–17 等无 `project`/`provider` 过滤；templating 为空，无模型/Provider/项目/环境变量。
  - 数据源引用 `{type: prometheus, uid: "Prometheus"}`，但 `deployments/grafana/provisioning/datasources/prometheus.yml` 没有显式 `uid: Prometheus`；Grafana 11 provisioning 未指定 `uid` 时会生成随机 UID，存在数据源无法绑定导致全部面板报错的部署风险。
  - 未使用 `llm_provider_*`、`llm_cost_total`、`llm_fallbacks_total`、`llm_circuit_state`、`llm_cache_hits_total`、`drift_*`、`http_inflight_requests` 之外的错误/业务指标；无成本/预算/项目用量/GPU/训练失败面板；无告警状态/注释/链接；无业务 SLO 看板。
  - 无 Helm Grafana 模板（仅 Compose 有 Grafana），Kubernetes 部署需外部自建 Grafana。
- 应用内置仪表盘：
  - `DashboardView.vue`（工作台）仅 4 个统计卡（任务总数/运行中/推理服务/可用模型）+ 快捷操作 + 模型广场 + 最近任务/训练列表；无时间序列图、无 Token/成本/延迟趋势、无 GPU/队列/错误率。
  - `GatewayView.vue` 只请求最近 20 条用量和内存快照；平均延迟/请求总数/成功率基于内存 `stats`（空闲 5 分钟清零、200 样本窗口）；无 TTFT/TPOT、无按时间聚合、无成本趋势、无项目/模型筛选、无分页导出。
  - `DashboardLogic`（自定义仪表盘，F9）只有后端 `Create/Get/List/Delete` 逻辑与存储，路由只注册了 `POST /api/v1/dashboards`、`GET /api/v1/dashboards`（`business_routes.go:105-106`），前端无任何调用，属于半成品。
- 对标做法：
  - Grafana 官方 Dashboard/Explore 能力（`https://grafana.com/docs/grafana/latest/dashboards/`、`https://grafana.com/docs/grafana/latest/explore/`），模板变量、注释、面板链接、Alert 状态面板；provisioning 显式声明数据源 `uid`（`pkg/services/provisioning/datasources/datasources.go:36-60`）与 Dashboard Provider（`pkg/services/provisioning/dashboards/file_reader.go`）。
  - Grafana Unified Alerting 的状态机（`pkg/services/ngalert/state/manager.go:353 ProcessEvalResults`、`schedule/schedule.go:307 processTick`）可将告警状态直接展示在看板。
- 改造方向：
  - 修复现有 Dashboard 指标名与数据源 `uid`；增加 `templating` 变量（`project`、`model`、`provider`、`env`、`datasource`）与 `job` 标签过滤。
  - 拆分并新增看板：①平台总览（SLO、QPS、错误、延迟、队列、活跃任务）；②训练调度（训练队列/阶段/失败率/耗时/重试/资源）；③推理网关（按模型/Provider/项目的 QPS、P95/P99、TTFT/TPOT、错误率、熔断、降级、缓存命中）；④成本与预算（按项目/模型/Provider 的 Token、成本、预算燃尽）；⑤GPU/资源容量（GPU 利用率、显存、空闲 GPU、K8s 重启、节点资源）；⑥日志/追踪 Explore 入口（Loki/Tempo）。
  - 用户侧（前台）：`GatewayView` 增加时间范围选择、时序图（请求/错误/延迟/TTFT/TPOT/Token/成本）、按项目/模型/Provider 筛选、分页流水导出；`DashboardView` 增加用户自己的任务/用量/成本卡片与趋势；如需多租户自建图表可完善 `DashboardLogic` 路由与前端，或直接嵌入 Grafana 带签名/租户过滤的 Explore/Link（不要暴露 Grafana 管理员）。
- 优先级：**P0（G-04 修复无数据面板）/ P1（G-11 业务看板缺失）/ P2（G-16 高级看板）**。

### 2.7 额外发现：配置漂移、多副本语义与工程化

- **两套规则源分叉**：`deployments/alerting-rules.yml`（Compose）与 `helm/templates/prometheus-rule.yaml`（Helm）规则不一致（指标名、阈值、告警名称/严重级别都不同），且均未通过 `promtool` 校验；无 CI 校验看板/规则引用的指标是否真实存在于 `metrics.go`。本次静态比对已确认：Dashboard 引用 5 个未定义指标基名（对应 6 个面板），Compose 规则引用 1 个未定义指标，Helm 规则引用 1 个未定义指标。
- **多副本/HPA 指标语义**：部署支持 `replicas` 与 HPA（`helm/values.yaml` maxReplicas 10），但 `tasks_by_phase`、`queue_depth`、`training_jobs_by_phase`、`reconcile_*` 等由每个 Pod 各自后台循环打点（`worker.go:136-166`），没有 leader 选举或 singleton 标记；Prometheus 抓取每个 Pod 的 `/metrics` 后，Dashboard `sum(tasks_by_phase)` 会按副本数重复计数；计数器 `sum(rate(...))` 可以跨副本相加，但 gauge（队列深度/阶段数量/在途）需要 `max` 或只由 leader 上报。HPA 启用时该问题会立即出现。
- **未使用的指标/函数**：`metrics.IncTaskSubmit`、`metrics.IncInferenceCacheHit` 无调用点；`ObserveInferenceProvider` 的 `version` 参数未使用；`DashboardLogic` 半成品；`/metrics` 直接挂在业务端口（无独立监听/网络限制）；`/readyz` 只检查 PostgreSQL（`HealthLogic.CheckDatabase`），不检查 Redis/K8s/MLflow/Gateway。
- **部署默认值**：Compose dev 下 Grafana `admin/admin` + 匿名访问开启（注释为学习环境）；生产 Compose 要求环境变量且匿名关闭，但 Prometheus 只绑定 127.0.0.1；Prometheus 15d 保留硬编码不可配；vLLM dev 镜像 `v0.6.6` 与 prod `v0.36.0` 不一致（监控指标名可能随版本变化，进一步增加 Dashboard 漂移风险）。
- **异步写入可靠性**：Gateway 在每次请求结束 `go func()` 异步写 `inference_request_log` 与 `inference_usage`（`gateway.go:820-832`），无重试、无队列、无丢失计数；中间件审计每个 GET 都 `go func()` 写 DB（`routes.go:359-373`），高 QPS 下 goroutine 与 DB 连接压力不可控；请求日志与用量台账两写入非原子，失败只 `log.Printf`。

---

## 3. 差距清单（按优先级）

> P0 = 阻断运维可用性/核心告警失效/关键资源盲区；P1 = 生产级可观测性核心能力缺失；P2 = 工程化、质量与体验；P3 = 高级增强。

| 编号 | 优先级 | 模块 | 当前状态与代码证据 | 对标目标与参考位置 | 改造方案（可落地） |
|---|---|---|---|---|---|
| G-01 | **P0** | 告警规则 | Compose：错误率/限流告警用不存在的 `llm_inference_requests_total`（`alerting-rules.yml:19-23,43-47`）；熔断 `==1` 只匹配 half_open，open=2（`:33-37`）；Helm：`QueueBacklog` 用不存在的 `compute_queue_depth`（`prometheus-rule.yaml:49-55`）；预算告警 `by(project)` 无 project 标签、`rate` 每秒 vs `/24` 每小时单位错误（`:78-87`）；P99>2×P50 噪声 | Prometheus `rules/alerting.go`（for/keep_firing_for、状态机）、`model/rulefmt/rulefmt.go` 校验；`https://prometheus.io/docs/practices/rules/` | 修复所有指标名/标签/阈值：`llm_requests_total`、`queue_depth`、`llm_circuit_state == 2`；给 `llm_cost_total` 增加 `project,currency` 或改为从台账聚合；预算用 `increase(llm_cost_total[1h])` 并明确 1h/日预算比例；用 `promtool check rules` + 单测覆盖；去掉 P99 vs 2×P50，改绝对阈值 + 最小流量门槛 + 多窗燃尽 |
| G-02 | **P0** | 告警部署/投递 | Compose 未挂载 `alerting-rules.yml`（`docker-compose*.yml` 只挂 `prometheus.yml`）；`prometheus.yml` 的 `alertmanager.targets: []`；无 Alertmanager 服务；Helm `prometheusRule/alertmanager/serviceMonitor` 默认 false；`alertmanager.yaml` 仅 ConfigMap 无工作负载；空 webhook 回退 `localhost:9093/-/debug/lastError`；Helm 未渲染 `server.extraEnv` OTEL 环境变量 | Prometheus `cmd/prometheus/main.go` / `rules/manager.go:287 LoadGroups`；Alertmanager 文档 `https://prometheus.io/docs/alerting/latest/alertmanager/`；Grafana `pkg/services/ngalert/notifier/alertmanager.go` | Compose 增加 Alertmanager 服务与规则/配置挂载（只读）；Helm 增加 Alertmanager Deployment/Service/ConfigMap 引用与真实 `alertmanager.enabled/prometheusRule.enabled/serviceMonitor.enabled` 默认配置；移除占位 receiver，缺失 webhook 时渲染失败而不是静默丢弃；建立飞书/PagerDuty 路由、分组、抑制、静默与 `runbook_url` |
| G-03 | **P0** | GPU/训练资源指标 | 无 GPU 利用率/显存/空闲/温度/ECC；无 DCGM/node-exporter/kube-state-metrics/DB/Redis exporter；`prometheus.yml` 仅 `server:8080`、`vllm:8000`（仅 llm profile）；训练只有 `training_jobs_by_phase`（10s 采样），无失败/耗时/重试/GPU 时/队列等待 | Prometheus 抓取/导出器模式；Grafana GPU/资源看板；DCGM exporter、node-exporter、kube-state-metrics（Prometheus 生态标准导出器） | 新增 exporter 与抓取 job（node、kube-state、DCGM、postgres、redis、可选 vLLM 多实例 service discovery）；新增训练/队列指标（`training_jobs_total{result}`、`training_job_duration_seconds`、`training_job_retries_total`、`training_queue_depth`、`gpu_allocated`）；同步补 GPU 空闲/显存压力告警 |
| G-04 | **P0** | 指标/看板契约 | Grafana 18 面板中第 11–16 号 6 个推理面板查询旧 `inference_*` 指标无数据；`tasks_submitted_total`/`llm_cache_hits_total` 从未递增；`ObserveInferenceProvider` 忽略 `version`；`llm_cost_total` 无 project/currency；`/v1/*`、`/v2/*` 未经过 HTTP 指标/追踪中间件（`routes.go:266-323,389-407`）；Dashboard 数据源 `uid: Prometheus` 但 provisioning 未声明 uid | Prometheus 指标规范 `https://prometheus.io/docs/practices/naming/`；Grafana Prometheus 数据源与 Dashboard 变量 `https://grafana.com/docs/grafana/latest/dashboards/`；Grafana `pkg/services/provisioning/datasources/datasources.go:36-60` | 统一指标名（删除旧 `inference_*` 引用）；给 Dashboard 与规则加 CI 指标名校验；补齐 `IncTaskSubmit`/`IncInferenceCacheHit` 调用；`llm_*` 增加 `project,provider,model_version,stream,route,currency` 等低基数标签（控制基数）；把 `/v1/*`、`/v2/*`、`/metrics` 之外的入口统一包 `metrics.Middleware` + `otelhttp`；provisioning 增加 `uid: Prometheus`；为 SSE 长连接设置合适桶 |
| G-05 | **P1** | 分布式追踪 | 仅 `tracing.Init` + 业务路由 `otelhttp.NewHandler`；默认关闭；Compose/Helm 未注入 `TRACING_ENABLED`/`OTEL_EXPORTER_OTLP_ENDPOINT`，无 Collector/Tempo；无 W3C Propagator、无 Resource（service.name）、无 Shutdown/ForceFlush；无 DB/Redis/K8s/调度/Worker/Gateway 上游子 Span；无异步任务 trace 关联 | OTel Go `sdk/trace/provider.go:322,337`（ForceFlush/Shutdown）、`propagation/trace_context.go:24-85`、`sdk/resource/resource.go`；`https://opentelemetry.io/docs/collector/`、`.../gen-ai/gen-ai-spans/` | 改造 `tracing.Init` 返回 shutdown 并在 `bootstrap` 退出时调用；设置 `resource.NewWithAttributes(service.name/version/env)` 与 `otel.SetTextMapPropagator(propagation.TraceContext{}+Baggage{})`；部署 OTel Collector + Tempo/Jaeger + Grafana Tempo 数据源；全路由 `otelhttp`；统一 `otelhttp.NewTransport` 包装 Provider/MLflow/K8s HTTP；为调度/训练提交/reconcile/推理路由/Provider 调用加 Span；持久化 `traceparent` 到 Task/TrainingJob 并注入 K8s Job annotation/env；日志带 trace_id/span_id |
| G-06 | **P1** | 日志聚合 | `internal/logic/logstream.go` 仅 SSE 实时读取 K8s Pod 日志；Pod 删除即丢；多 rank 需手动切换；无集中存储/检索/下载；Go 全部 `log.Printf` 非结构化、无级别/request_id/trace_id；无 Loki/ELK/Fluent Bit/Vector；无保留策略 | OTel Logs + Collector；Grafana Loki/Promtail/Alloy；Langfuse/Phoenix 可查询的 observation/span 存储思路 | 引入 `log/slog` JSON logger + 访问日志中间件（request_id、trace_id、actor、project、route、status、latency）；部署采集器 → Loki/ES，配置保留/归档；任务/训练日志结束时归档 MinIO 并提供历史查询/下载/按 rank 聚合；对日志做密钥/个人信息脱敏 |
| G-07 | **P1** | 审计日志 | 中间件对所有 GET 请求 `go func()` 异步写 `audit_log`（`routes.go:348-386`），无并发上限/批量/重试；写操作仅少量治理接口覆盖，任务/训练/密钥/工作空间等未覆盖；`detail` 恒为空；`audit_log` 无保留/清理；查询只有 resource/resourceId/limit，无 actor/action/时间/分页 | JupyterHub/平台审计实践；Grafana/OTel 日志检索与留存；`audit_log` 索引与分页规范 | 只对关键写操作与敏感读操作记录结构化审计（actor/action/resource/id/before/after/request_id/ip）；改为有界 channel + worker 批量写入 + 失败重试/丢弃指标；补 actor/action/time 过滤与分页；设置保留/归档策略；避免每个 GET 写入 |
| G-08 | **P1** | 指标标签/多副本 | `llm_*` 缺 project/api_key/provider/model_version/route/stream/currency；`llm_cost_total` 仅 provider/model；`ObserveInferenceProvider` 的 version 未用；后台指标循环每个 Pod 独立运行（`worker.go:136-166`），HPA 多副本下 `tasks_by_phase`/`queue_depth`/`training_jobs_by_phase` 重复或被 `sum` 放大；无 leader/singleton 语义；无 SLO recording rules | Prometheus 标签基数与聚合最佳实践；Grafana/kube-state-metrics 多实例标签；SLO 多窗燃尽（Google SRE / Prometheus 规则实践） | 增加低基数维度（project/model/provider/model_version/route/currency），禁止在 Prometheus 标签放 api_key/user/request_id（放台账/Trace）；多副本下 gauge 改为 leader 上报或统一 `max by` 查询，增加 `replica` 标签与文档；用 recording rules 预聚合 SLO（可用性、P95/P99、TTFT、错误预算燃尽），成本/用量按小时/日聚合 |
| G-09 | **P1** | 告警覆盖/SLO | 无队列积压（Compose）、任务/训练失败率、训练超时、GPU 空闲/显存、目标存活（`up==0`）、TSDB/磁盘、Prometheus 自监控、日志/审计写入失败告警；无告警分组/抑制/静默/值班升级；无 SLO 定义、错误预算与 runbook | Prometheus 告警规则实践；Alertmanager 路由/抑制；Grafana Unified Alerting（`pkg/services/ngalert/schedule/schedule.go:307`、`state/manager.go:353`） | 建立告警目录（见 5.3）：目标存活、队列积压、任务/训练失败率、训练超时、GPU 空闲/显存、推理错误率/延迟/TTFT/熔断/降级、成本预算、对账失败、Pod 重启、审计/台账写入失败；每条附 severity、for、runbook_url、dashboard 链接；配置 grouping/inhibition/silence；定义 SLO/SLI 文档与燃尽告警 |
| G-10 | **P1** | LLM 可观测性 | 无 prompt/completion/参数/工具调用/finish_reason/session/user/span 树；`inference_usage` 无 trace_id；Playground SSE/Triton/批量推理入账不完整（Playground 不写台账，Triton 无 usage，`PlaygroundCallWithIdentity` 不写 usage）；无在线评测/用户反馈关联；`stats` 5 分钟清零、200 样本 | Langfuse：`packages/shared/src/server/clickhouse/schema.ts:2-25`（traces/observations/scores）、`web/src/pages/api/public/otel/v1/traces/index.ts`、`web/src/pages/api/public/ingestion.ts`、`repositories/traces.ts`；文档 tracing/cost/prompts/scores/otel；Phoenix：`src/phoenix/db/insertion/span.py`、`trace_aggregates.py`、`trace_retention.py`、docs tracing/sessions/cost/evaluators | 统一 `observeInference` 出口，Chat/Completions/Playground/Triton/Batch 全部写指标 + 请求日志 + 用量台账（含 project/provider/model_version/currency/trace_id）；修复缓存/Playground 计费缺口；定义 OTel GenAI Span（`gen_ai.*` + 平台属性）并持久化 trace_id；可选自建 Langfuse/Phoenix 或轻量 Trace 详情页；Prompt/Completion 内容按项目 opt-in、脱敏/采样/TTL；补 session/用户反馈/在线 evaluator 与台账关联 |
| G-11 | **P1** | 用户侧仪表盘 | `GatewayView.vue` 仅最近 20 条 usage + 内存快照（平均延迟/成功率基于 `stats`，空闲清零）；无时序趋势/TTFT/TPOT/成本/项目筛选/导出；`DashboardView.vue` 仅 4 卡 + 最近列表；`DashboardLogic` 自定义仪表盘仅后端 Create/List，无前端；Grafana 无成本/训练/GPU/Provider/SLO 面板 | Grafana Dashboard/Explore 文档（`https://grafana.com/docs/grafana/latest/dashboards/`、`.../explore/`）；Langfuse/Phoenix 的成本与 Trace 视图 | 后端新增用量/成本时序聚合 API（按时间桶、project、model、provider，来源 `inference_usage` + 训练台账/成本）；`GatewayView` 加时间范围、折线/柱状图、TTFT/TPOT/成本趋势、分页导出；`DashboardView` 增加用户各自用量/成本/任务趋势；Grafana 新增平台/训练/推理/GPU/成本/SLO 看板与变量；修复 datasource uid；评估把 Grafana 嵌入或提供只读脱敏链接 |
| G-12 | **P1** | 成本/预算口径 | 训练估算 2.0 美元/GPU·h（`costestimatelogic.go:11-27`）；Playground/Evaluations 展示 `¥`；GatewayView 无币种；Helm 预算写 USD/日；`llm_cost_total` 无 currency/project；预算告警标签/单位均错；无日/月预算燃尽看板与扣费/导出 | Langfuse model usage & cost tracking（`https://langfuse.com/docs/model-usage-and-cost`）；Phoenix cost tracking（`https://arize.com/docs/phoenix/tracing/how-to-tracing/cost-tracking`）；Prometheus 预算/成本核算实践 | 定义统一计费币种与单位（建议后端统一 USD 或 CNY，字段 `currency`）；价格表带币种/生效时间；Gateway/训练/评测成本统一计算并落台账；`llm_cost_total` 增加 project/currency 或改由台账 recording 到 Prometheus；预算软/硬限、日/月燃尽告警 + 看板；前端统一 `formatCurrency` |
| G-13 | **P2** | 测试/CI 契约 | `internal/metrics`、`internal/tracing` 无测试；gateway stats/auth/quota/semcache 无测试；无 promtool 单测；无 CI 检查 Dashboard/告警引用的指标名是否存在；本次审计已静态发现 5 个 Dashboard 未知指标基名、2 个规则未知指标 | Prometheus `model/rulefmt/rulefmt.go` 校验、`promtool test rules` 单测；Grafana provisioning/JSON lint；OTel `sdktrace` 测试（`sdk/trace`） | 增加 `internal/metrics/metrics_test.go`（gather 断言、标签、打点路径）；`promtool check rules` + `promtool test rules` 针对每条告警构造时序；CI 脚本解析 Dashboard/规则表达式并核对 `metrics.go` 指标（白名单含 vllm/kube/go 指标）；Grafana JSON 校验与 provisioning 启动测试；OTel 冒烟测试（span 导出、propagator、shutdown） |
| G-14 | **P2** | 部署一致性 | Compose 与 Helm 两套告警规则分叉；Helm 未渲染 `server.extraEnv`（OTEL 端点无效）；`prometheusRule/serviceMonitor/alertmanager` 默认关闭；Helm 无 Grafana/Prometheus 部署模板；`/metrics` 挂在业务端口且无网络限制；`/readyz` 只检查 DB；保留期 15d 硬编码；dev Grafana 匿名开启 | Grafana provisioning（`pkg/services/provisioning/datasources/datasources.go`）；Prometheus Operator ServiceMonitor/PrometheusRule 规范；K8s 探针最佳实践 | 以一份 `observability/rules/*.yml` 为单一规则源，Compose/Helm 共用；Helm 渲染 `server.extraEnv`；补充 Prometheus/Alertmanager/Grafana/Loki/Tempo/Collector 部署模板或明确外部依赖；`/metrics` 独立端口或 NetworkPolicy；`/readyz` 汇总 DB/Redis/K8s/Gateway；保留期/采样率/告警阈值全部 values/config 可配；dev 匿名访问仅限显式 profile |
| G-15 | **P2** | 异步写入/数据生命周期 | Gateway 每请求 `go func()` 异步写请求日志+用量（`gateway.go:820-832`），非原子、无重试/队列/丢弃指标；审计每 GET 一个 goroutine；`inference_request_log`/`inference_usage`/`audit_log` 无 TTL/清理；`stats` 内存窗口 200 且空闲 5 分钟清零；drift baseline 仅内存、重启丢失；`drift_alerts_total` 与日志判定不一致 | OTel BatchSpanProcessor/Collector 批量导出；Langfuse 异步 ingestion（`web/src/pages/api/public/ingestion.ts`）；Phoenix trace retention（`src/phoenix/db/types/trace_retention.py`） | 指标/台账/审计写入改为有界队列 + 批量 worker（背压丢弃计数指标）；请求日志与用量同事务或 outbox；为大表建时间分区/TTL（如 request_log 30d、usage 13 个月、audit 180d，归档 MinIO/S3）；统计改为 PG 聚合或导出到 TSDB，内存 stats 仅作瞬时并发；drift 基线持久化并统一阈值语义 |
| G-16 | **P3** | 高级能力 | 无 OTel Collector tail sampling/脱敏、exemplars、Loki/Tempo/Mimir 集成、SLO 报表、成本分摊/账单导出、合成探测、告警演练与 runbook 体系 | OTel Collector 文档；Grafana Explore/Tempo/Loki；Langfuse/Phoenix；Prometheus/Alertmanager 最佳实践 | 引入 Collector 做 tail sampling/属性脱敏/多后端路由；Prometheus exemplars 关联 Trace；按项目/租户的日/月成本账单与导出；Blackbox/synthetic 探测与 game day 告警演练；完善 observability runbook |

---

## 4. 对标项目参考实现位置（已核实）

| 项目 | 参考位置（HTTP 200 / 源码路径已核实） | 可复用设计 |
|---|---|---|
| Prometheus | `rules/manager.go:287 Update`、`:389 LoadGroups`；`rules/alerting.go:65-70 StatePending/StateFiring`、`:221-227 HoldDuration/KeepFiringFor`；`model/rulefmt/rulefmt.go`；`cmd/prometheus/main.go`；`https://prometheus.io/docs/practices/rules/`；`https://prometheus.io/docs/prometheus/latest/configuration/alerting_rules/`；`https://prometheus.io/docs/alerting/latest/alertmanager/`；`https://prometheus.io/docs/practices/naming/` | 规则加载/校验与热更新、`for`/`keep_firing_for` 状态机、规则分组/并发评估、命名与基数规范、Alertmanager 分组/抑制/静默 |
| Grafana | `pkg/services/ngalert/schedule/schedule.go:156 NewScheduler,205 Run,307 processTick`；`pkg/services/ngalert/state/manager.go:353 ProcessEvalResults`；`pkg/services/ngalert/notifier/alertmanager.go`；`pkg/services/provisioning/datasources/datasources.go:36 Provision,59 provisionDataSources`；`pkg/services/provisioning/dashboards/file_reader.go`；`pkg/api/dashboard.go`；`https://grafana.com/docs/grafana/latest/dashboards/`；`https://grafana.com/docs/grafana/latest/alerting/`；`https://grafana.com/docs/grafana/latest/explore/`；`https://grafana.com/docs/grafana/latest/datasources/prometheus/` | Unified Alerting 调度与状态机、数据源/Dashboard provisioning（显式 uid）、变量化 Dashboard、Explore 下钻、告警状态与看板联动 |
| OpenTelemetry | `sdk/trace/provider.go:322 ForceFlush,337 Shutdown`；`sdk/trace/batch_span_processor.go`；`propagation/trace_context.go:24-85`（W3C TraceContext Inject/Extract）；`sdk/resource/resource.go`；`exporters/otlp/otlptrace/otlptracegrpc/client.go`；`https://opentelemetry.io/docs/collector/`；`https://opentelemetry.io/docs/concepts/signals/traces/`；`https://opentelemetry.io/docs/specs/semconv/gen-ai/`；`https://opentelemetry.io/docs/specs/semconv/gen-ai/gen-ai-spans/` | TracerProvider 生命周期、Baggage/TraceContext 传播、Resource 语义、批量导出、Collector 管线、GenAI Span 语义约定（model/token/operation/finish_reason） |
| Langfuse | `packages/shared/src/server/clickhouse/schema.ts:2-25`（traces/observations/scores 等表）；`web/src/pages/api/public/otel/v1/traces/index.ts`（OTLP 接收）；`web/src/pages/api/public/ingestion.ts`（批量 ingestion）；`packages/shared/src/server/repositories/traces.ts`；`https://langfuse.com/docs/observability/overview`；`https://langfuse.com/docs/tracing`；`https://langfuse.com/docs/model-usage-and-cost`；`https://langfuse.com/docs/prompts/get-started`；`https://langfuse.com/docs/scores/overview`；`https://langfuse.com/docs/opentelemetry/get-started`；`https://langfuse.com/docs/observability/features/sessions` | Trace/Observation/Score 数据模型、OTLP 接入与异步 ingestion、Token/成本追踪、Prompt 版本管理、Scores/人工反馈、Sessions/用户维度、看板与数据集 |
| Arize Phoenix | `src/phoenix/db/insertion/span.py`（SpanInsertionEvent/Span 写入与 session 关联）；`src/phoenix/db/trace_aggregates.py`；`src/phoenix/db/types/trace_retention.py`；`src/phoenix/db/migrations/versions/bb8139330879_create_project_trace_retention_policies_table.py`；`packages/phoenix-otel/src/phoenix/otel/otel.py`；`https://arize.com/docs/phoenix/tracing/llm-traces`；`https://arize.com/docs/phoenix/tracing/llm-traces/sessions`；`https://arize.com/docs/phoenix/tracing/how-to-tracing/cost-tracking`；`https://arize.com/docs/phoenix/evaluation/project-evaluators/overview`；`https://arize.com/docs/phoenix/self-hosting` | OTel/OpenInference 原生 Span 入库、Trace 聚合与会话/成本、按项目 Trace 保留策略、在线 evaluator/人工标注、Datasets/Experiments、自托管部署 |

> 说明：Prometheus/Grafana/OTel/Langfuse/Phoenix 的上述路径与文档均在本次审计中通过 curl 验证可达（200）；Langfuse 与 Phoenix 为高基数 Trace/内容数据的参考实现，平台落地时需结合现有 PostgreSQL/Redis/MinIO 与隐私要求做取舍。

---

## 5. 目标架构与改造方案

### 5.1 总体原则与目标架构

**原则：Metrics 走 Prometheus/Grafana 标准化；Traces 走 OTel + Collector + Tempo；Logs 走结构化日志 + Loki；LLM 内容级可观测性以 OTel GenAI Span 为统一模型，可按需接入自建 Langfuse/Phoenix 或基于现有 PG 台账构建轻量 Trace 详情；现有 PostgreSQL 台账保留作为计费/审计的权威明细，Prometheus 做聚合与告警，不把高基数数据塞进指标标签。**

```
┌─────────────────────────── 平台服务（Go） ───────────────────────────┐
│ slog JSON 日志 (trace_id/request_id)                                  │
│ /metrics（Prometheus client, 低基数标签）                             │
│ OTel SDK: TraceContext Propagator + Resource + BatchSpanProcessor     │
│   HTTP middleware(all routes incl /v1,/v2) → handler → logic         │
│   Gateway → Provider HTTP(otelhttp.Transport) → DB/Redis/K8s spans    │
│   Scheduler/Worker: traceparent ← Task/TrainingJob → linked spans     │
└───────────┬──────────────────────┬───────────────────────┬───────────┘
            │ scrape               │ OTLP/gRPC             │ stdout/JSON
            ▼                      ▼                       ▼
     Prometheus             OTel Collector          Fluent Bit/Vector
   （recording/alert rules）   ├─ Tail sampling         │
            │                  ├─ Redaction             ▼
            ▼                  ▼                     Loki（热存+归档）
       Alertmanager ──► 飞书/PagerDuty    Tempo/Jaeger
            │                  │                 │
            └──────────────► Grafana ◄──────────┘
                    （Dashboards / Explore / Alerting / 变量）
     Gateway/训练/评测 ──► inference_usage / inference_request_log / audit_log（PG）
                              └─ 聚合 API → 应用内 DashboardView/GatewayView
```

### 5.2 指标契约与新增指标

**先修契约，再扩指标：**

1. 统一指标命名，清理 Dashboard/规则中的旧名：`inference_*` → `llm_*`；`compute_queue_depth` → `queue_depth`。
2. 修复未打点指标：在任务提交成功处调用 `metrics.IncTaskSubmit()`；在语义缓存/精确缓存命中处调用 `metrics.IncInferenceCacheHit(model, cacheType)`；`ObserveInferenceProvider` 的 `version` 要么加入 `model_version` 标签（低基数），要么删除参数避免误导。
3. 统一全入口 HTTP 指标：将 `/v1/chat/completions`、`/v1/completions`、`/v1/models`、`/v2/*`、`/v1/chat/completions/batch`、`/v1/batch/:id` 等路由统一包 `metrics.Middleware` + `otelhttp`（通过统一 route wrapper 生成 `route` pattern 标签，禁止原始 URL 标签）。
4. 新增/调整指标（建议清单）：

| 指标 | 类型 | 标签（低基数） | 用途 |
|---|---|---|---|
| `http_requests_total` / `http_request_duration_seconds` | Counter/Histogram | `method,route,status` | 全入口 HTTP 流量/延迟/错误（含 `/v1`、`/v2`） |
| `tasks_submitted_total` | Counter | `type,queue` | 提交吞吐（修复调用） |
| `tasks_failed_total` / `task_duration_seconds` | Counter/Histogram | `type,queue,reason` | 任务失败率/耗时/重试 |
| `queue_depth` / `queue_oldest_age_seconds` | Gauge | `queue,priority` | 队列积压与等待时长（替代全局单值） |
| `training_jobs_total` | Counter | `result,type` | 训练成功/失败/取消/超时 |
| `training_job_duration_seconds` | Histogram | `type,result` | 训练耗时 |
| `training_job_retries_total` | Counter | `reason` | 重试/Spot 中断 |
| `training_queue_depth` / `training_queue_wait_seconds` | Gauge/Histogram | `queue` | 训练排队 |
| `gpu_utilization_ratio` / `gpu_memory_used_bytes` / `gpu_memory_total_bytes` / `gpu_idle` | Gauge | `node,gpu,model`（来自 DCGM exporter） | GPU 利用率/显存/空闲告警 |
| `llm_requests_total` | Counter | `model,provider,project,status,stream,route` | 推理 QPS/错误率/按项目 |
| `llm_request_duration_seconds` / `llm_ttft_seconds` / `llm_tpot_seconds` | Histogram | `model,provider` | 延迟/TTFT/TPOT |
| `llm_tokens_total` / `llm_provider_tokens_total` | Counter | `model,provider,type`（或加 project） | Token 吞吐/成本核算 |
| `llm_cost_total` | Counter | `provider,model,project,currency` | 成本预算告警（或由台账 recording rule 生成） |
| `llm_cache_hits_total` | Counter | `model,type` | 命中率（修复调用） |
| `llm_circuit_state` / `llm_fallbacks_total` | Gauge/Counter | `provider,model` / `model,from_provider,to_provider` | 熔断/降级 |
| `audit_write_failures_total` / `usage_write_failures_total` / `ingest_dropped_total` | Counter | `component,reason` | 可观测性写入可靠性 |

> 高基数（`user_id`、`api_key_id`、`request_id`、`trace_id`、prompt 内容）禁止进入 Prometheus 标签，放 PG 台账 / Trace / 日志。

### 5.3 告警体系与规则修订

**目标：每条告警有明确 SLI、阈值、持续时间、严重级别、runbook 链接、看板链接、通知路由；规则通过 promtool 单测与 CI 校验；Compose 与 Helm 共用同一规则源。**

1. **修复现有规则**：
   - `HighInferenceErrorRate` / `HighInferenceErrorRateBurnRate` / `ConcurrencySlotFull`：指标改为 `llm_requests_total`；先加最小流量条件（如 `sum(rate(llm_requests_total[5m])) by (model) > 0.1`）避免低流量误报；使用多窗燃尽或明确固定阈值。
   - `CircuitBreakerOpen`：改为 `max by (provider, model) (llm_circuit_state) == 2`（open），可另设半开长时间告警 `== 1 and ...`；验证 `SetInferenceCircuitState` 的写入时机（是否每次状态变化/定时写）。
   - `QueueBacklog`：改为 `queue_depth > threshold`，按队列维度；Helm 的 `compute_queue_depth` 删除。
   - `BudgetThresholdWarning`：给 `llm_cost_total` 增加 `project/currency` 或改为基于 `inference_usage` 的小时聚合任务导出指标；表达式使用 `increase(llm_cost_total[1h]) > dailyPerProject * burnRatio`（统一单位），同时明确币种；不要混用 `rate`（每秒）与小时预算。
   - `HighTTFTP99`：移除 P99 vs 2×P50 的天然比例阈值；改为绝对 SLO 阈值（如 P99 > 2s 持续 10m）或相对基线只在流量足够时比较，并给 TTFT 单独建 SLO。
   - `PodCrashLooping`：明确依赖 kube-state-metrics，部署其 exporter 或删除该规则。
   - 新增 `TargetDown`（`up == 0`）、`PrometheusTSDBStorageFull`、`ReconcileErrors` 分类型、`TaskFailureRateHigh`、`TrainingJobFailureRateHigh`、`TrainingJobStuck`、`GPUUtilizationLowWithQueue`（GPU 空闲同时训练/推理队列有积压）、`GPUMemoryPressure`、`InferenceFallbackSpike`、`AuditWriteFailures`、`UsageLedgerWriteFailures`。
2. **告警路由**：
   - Compose：加入 `prom/alertmanager` 服务，挂载 `alertmanager.yml` 与 `alerting-rules.yml`；Prometheus `alerting.alertmanagers` 指向 `alertmanager:9093`；飞书 webhook/PagerDuty 通过环境变量注入。
   - Helm：将 `prometheus-rule.yaml` 与 `alertmanager` 默认开启（至少 production values 开启），增加 Alertmanager Deployment/Service/Secret，移除 `localhost:9093/-/debug/lastError` 占位；`server.extraEnv` 在 Deployment 中渲染。
   - 按 `severity=critical` → PagerDuty/电话，`warning` → 飞书群；配置 `group_by`、`group_wait`、`group_interval`、`repeat_interval`、抑制（如 TargetDown 抑制其上业务告警）与维护静默。
3. **SLO/记录规则**：
   - availability SLI = 非 5xx / 总请求（按服务/模型/项目）；延迟 SLI = P95/P99 达标比例；TTFT/TPOT SLI；训练成功率 SLI；队列等待 SLI。
   - Recording rules：`slo:http_error_ratio:5m/1h`、`slo:inference_p95:5m`、`slo:inference_cost_1h:by_project`、`slo:training_success_rate:1h` 等；错误预算燃尽多窗告警（1h/5m + 6h/30m）。

### 5.4 Trace 端到端设计（submit → schedule → train → infer）

**Span 层级建议：**

```
HTTP server span（全路由：/api/v1/*、/v1/*、/v2/*）
├─ auth / ratelimit / audit（轻量子 span）
├─ API handler span（按业务：task.submit / training.submit / gateway.chat_completion / gateway.completions）
│  ├─ DB span（pgx 封装：INSERT/UPDATE/SELECT 关键表，去掉 SQL 参数只留表/操作）
│  ├─ Redis span（XADD/BRPOP/限流/语义缓存）
│  ├─ K8s span（CreateJob/Watch/StreamLogs）
│  └─ Gateway span
│     ├─ gateway.auth / quota.check
│     ├─ gateway.cache.get（命中标记）
│     ├─ gateway.route.select（provider/model/canary/fallback）
│     └─ http.client span → Provider（otelhttp.NewTransport，注入 W3C traceparent；标签 gen_ai.*）
│        └─ 可选：gateway.usage.record（outbox/异步写入，含 trace_id）
├─ Worker / Reconcile（异步 Span，SpanLink 指向提交时持久化的 traceparent）
│  ├─ worker.dispatch / k8s.submit / k8s.reconcile / state.transition
│  └─ worker.training_sync / worker.mlflow_sync
└─ 训练 Job / 推理服务（trace_id 写入 K8s Annotation/环境变量 + 日志输出 trace_id；训练脚本不强制接 OTel，但可注入）
```

**实现要点：**

- `internal/tracing/tracing.go`：新增 `Init(...) (shutdown func(context.Context) error, err error)`；设置 `resource.NewWithAttributes(semconv.SchemaURL, semconv.ServiceName(service), semconv.ServiceVersion(version), semconv.DeploymentEnvironmentName(env))`；`otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))`；error 时返回 noop 但记录明确日志并设有指标；`bootstrap.go` 退出时 `Shutdown` 并 `ForceFlush`。
- 所有路由统一包 `otelhttp.NewHandler`（含 `/v1/*`、`/v2/*`、`/metrics` 可排除），并注入 route pattern。
- Provider/MLflow/K8s HTTP 客户端使用 `otelhttp.NewTransport(base)`；pgx 查询用轻量 wrapper 或 pgx tracer 创建 span；Redis 命令用 wrapper。
- 在 Task/TrainingJob/ExperimentRun 中新增 `trace_id`/`trace_parent`（或统一 `trace_context` JSONB）字段（迁移）；提交时把当前 Span 的 `traceparent` 写入记录；Worker 处理时用 `otel.GetTextMapPropagator().Extract(...)` 恢复父上下文或 `trace.Link` 关联；K8s Job 模板注入 `TRACE_ID`/`TRACEPARENT` annotation/env；训练脚本 logger 可打印 trace_id（若暂不输出，也能按 Job 名查链路）。
- Gateway LLM Span 遵循 OTel GenAI 语义约定：`gen_ai.operation.name=chat/completions`、`gen_ai.request.model`、`gen_ai.provider.name`、`gen_ai.usage.input_tokens/output_tokens`、`gen_ai.response.finish_reasons`、`gen_ai.request.temperature/max_tokens`；平台属性 `platform.project`、`platform.cost`、`platform.currency`、`platform.ttft_ms`、`platform.tpot_ms`、`platform.cache_hit`、`platform.fallback_from`；**禁止记录 API Key、Authorization、完整 Prompt/Completion（除非项目显式开启并脱敏）**。
- Grafana 配置 Tempo 数据源，开启 `tracesToLogs`（Loki）与 `tracesToMetrics`（exemplars）；日志输出 trace_id/span_id；Prometheus histogram 可加 exemplar（OTel/prom client 支持时）。

### 5.5 日志与审计方案

- **结构化日志**：新建 `internal/logging`（或复用 `log/slog`）输出 JSON 到 stdout；字段 `ts, level, msg, service, env, version, request_id, trace_id, span_id, actor, project_id, method, route, status, latency_ms, error_code`；HTTP 访问日志中间件覆盖全部路由（含 `/v1/*`）；替换 `log.Printf` 的关键路径（启动、调度、Worker、Gateway、Handler 错误）。
- **采集与存储**：Compose 增加 Loki + Promtail/Alloy（或 Fluent Bit），Helm 增加对应 DaemonSet/StatefulSet 或外部 Loki 配置；日志保留策略（例如 7 天热存 + 30 天冷存/对象存储）；敏感字段脱敏（Authorization、api_key、Secret、Prompt 内容默认不写日志）。
- **训练/推理日志**：保留 SSE 实时体验；训练 Worker 退出时由平台把各 rank 日志归档至 MinIO（`logs/{jobID}/rank-{rank}.log`）并写台账/MLflow artifact；API 增加历史日志分页/下载/关键字过滤/按 rank 聚合；推理服务日志同样归档或走 Loki，不依赖 Pod 存在。
- **审计日志**：中间件只记录写操作与敏感读操作（如配置/密钥/模型下载），不记录每个 GET；改为有界 channel + 后台批量 worker（带重试、丢弃计数）；`detail` 写结构化前后变更/请求 ID；新增保留清理任务与 `actor/action/resource/time` 过滤分页 API；`/api/v1/audit` 仅管理员可见（已配置 admin 角色）。

### 5.6 LLM 可观测性方案（对标 Langfuse / Phoenix）

**分层：**

| 层 | 数据 | 存储/查询 | 用途 |
|---|---|---|---|
| Metrics | QPS/延迟/TTFT/TPOT/Token/成本/错误/熔断/降级/缓存（低基数标签） | Prometheus → Grafana | 值班告警、SLO、容量 |
| 台账（已有） | request_id、project、api_key、provider、model_version、tokens、cost、latency、fallback、error、trace_id | PostgreSQL `inference_request_log` / `inference_usage`（分区/TTL） | 计费、按项目/模型聚合、应用内用量页 |
| Trace | OTel GenAI Span 树（请求→路由→Provider→工具/检索/评测），gen_ai 属性 + 平台属性 | Tempo（可选自建 Langfuse/Phoenix） | 定位慢调用/失败/降级/模型版本差异 |
| 内容（可选） | messages/prompt/completion/tool_calls/finish_reason/用户反馈/评分 | 默认不存正文；项目 opt-in 时脱敏后存 Langfuse/Phoenix 或独立表（加密+TTL） | 质量分析、Prompt 版本、评测/数据集 |

- **统一观测出口**：在 Gateway 抽 `observeInference`（输入：identity/project/route/provider/model/version/stream/usage/ttft/tpot/total_cost/status/error/cache_hit/fallback_from/trace_id），统一输出：Prometheus 指标、PG 请求日志/用量台账（同事务或 outbox 队列）、OTel Span 属性；确保 Chat/Completions/Playground SSE/Triton/Batch 全部走该出口。
- **补全路径**：
  - Playground SSE：提取 identity/project，接入配额/台账（或明确标记为 playground 内部流量不计费但须入账），写 `inference_request_log` + `inference_usage` + 指标；
  - Triton：记录 usage/tokens/cost（若模型有价格）与 Provider 指标；
  - 批量推理：`PlaygroundCallWithIdentity` 成功路径补 `SaveInferenceUsage`、TTFT/TPOT、Provider 指标；
  - 缓存命中：调用 `IncInferenceCacheHit`，台账记录 `cache_hit`/cached tokens 与成本规则（命中是否计费按产品策略明确写入计算并展示）。
- **内容记录策略**：默认只存元数据与长度；提供项目级开关/采样率/字段白名单/脱敏规则（PII/密钥正则+hash）；设置 TTL（如 7–30 天）；访问受 RBAC 控制并写审计。
- **自建 vs 集成**：若只需平台内排障与成本，OTel GenAI Span → Tempo + 现有 PG 台账即可满足大部分需求；若需要 Prompt 版本管理、在线 evaluator、人工标注、数据集/实验、复杂 Trace UI，优先自建 Langfuse（已有 ClickHouse/Postgres/Redis/S3 技术栈匹配），Phoenix 适合偏评测/实验场景；二者都通过 OTLP 接入，避免锁定。
- **在线质量评估**：复用现有 `inference_evaluation` 表与评测逻辑，新增“按采样把线上请求送入 evaluator”的任务（或接入 Phoenix project evaluators/Langfuse scores）；把用户反馈（点赞/点踩/原因）关联到 trace_id/request_id。

### 5.7 Grafana 与用户侧仪表盘

1. **修复现有 Grafana 栈**：
   - `deployments/grafana/provisioning/datasources/prometheus.yml` 增加 `uid: Prometheus`（与 Dashboard 引用一致），或统一改为 `uid: prometheus` 并同步 Dashboard。
   - 修正 `compute-platform.json` 中所有 `inference_*` 为 `llm_*`，把 `tasks_submitted_total` 面板在修复打点后恢复；增加 `job`、`project`、`model`、`provider`、`env` 变量。
   - 增加 Dashboard `uid`/版本控制、面板 `links` 与 Alert 状态面板；Grafana JSON 由 CI 校验并引用同一指标契约。
2. **看板清单（建议拆分，便于权限与复用）**：
   - `platform-overview`：SLI/SLO、QPS、错误率、P95/P99、任务/训练队列、活跃任务、GPU 总体利用率、告警状态。
   - `training-scheduling`：训练队列深度/等待时长、各阶段数量、成功率、失败原因、耗时、重试、GPU 分配与利用率、Worker 资源。
   - `inference-gateway`：按模型/Provider/项目 QPS、错误率、端到端 P95/P99、TTFT P95、TPOT P95、Token 吞吐、并发/排队、副本数、缓存命中、降级/熔断。
   - `cost-budget`：按项目/模型/Provider 的 Token 与成本（小时/日/月）、预算余额、燃尽速率、异常成本日；币种统一。
   - `gpu-capacity`：DCGM GPU 利用率、显存使用/总量、空闲 GPU、节点资源、Pod 重启（kube-state-metrics）。
   - `logs-traces`：Grafana Explore 入口/Tempo Trace 搜索与 Loki 日志关联。
3. **用户侧页面**：
   - `GatewayView.vue`：增加时间范围（1h/24h/7d/30d）、按项目/模型/Provider 过滤、请求/错误率/延迟/TTFT/TPOT/Token/成本折线图、分页流水、导出 CSV；数据来自新增后端聚合 API（基于 `inference_usage`），不再用内存 `stats` 作为业务统计。
   - `DashboardView.vue`：按当前用户/项目展示自己的任务趋势、训练成功率、推理用量、成本卡片与最近告警/运行；避免泄露其他租户数据。
   - `DashboardLogic`：要么补全 Get/Update/Delete 路由 + 前端自定义看板功能（若产品需要），要么删除未使用代码避免“半成品”。

### 5.8 文件级改造清单

**后端（Go）**

- `internal/metrics/metrics.go`：修复指标名/标签/打点函数；新增训练/队列/GPU/成本/写入失败指标；`ObserveInferenceProvider` 使用或移除 `version`；统一指标注册测试。
- `internal/tracing/tracing.go`：Resource + W3C Propagator + Shutdown/ForceFlush；新增 `StartSpan` 帮助函数/中间件；`internal/bootstrap/bootstrap.go` 退出时关闭 tracing，注册 `OTEL_EXPORTER_OTLP_ENDPOINT` 生效检查日志。
- 新增 `internal/logging/logger.go`（或 `internal/observability/logging.go`）：slog JSON logger、request_id/trace_id 注入、敏感字段脱敏。
- `internal/handler/routes.go`：统一路由包装器（auth/audit/metrics/otel/access log），覆盖 `/v1/*`、`/v2/*`；`/metrics` 独立端口/网络限制；`auditMW` 改有界异步队列；`/readyz` 聚合依赖检查。
- `internal/gateway/gateway.go`、`completions.go`、`playground_stream.go`、`triton.go`：统一 `observeInference` 出口；接入 OTel HTTP 子 Span 与 Provider 数据；成本币种/trace_id 入台账；补 Playground/Triton/Batch usage；异步写入改有界队列/outbox。
- `internal/gateway/stats/stats.go`：明确仅做瞬时并发/近期延迟，不参与业务总量；考虑只保留窗口统计并从 PG 聚合业务指标。
- `internal/worker/worker.go`：修复 drift 指标/日志语义一致；训练/队列指标扩展；trace context 恢复与 Worker Span；多副本指标 leader 语义或文档化聚合规则。
- `internal/store/`、`migrations/`：新增 trace_id/span_id/currency/route 等字段（`inference_request_log`/`inference_usage`/`audit_log`/`tasks`/`training_jobs`）；为日志/用量/审计表设置分区/TTL/索引；新增用量时序聚合查询。
- `internal/logic/`：新增观测聚合 logic（usage time-series、cost、slo summary）；补全或清理 `dashboardlogic.go`；训练日志归档到 MinIO。
- `internal/k8s/`：K8s Job 注入 trace 上下文/annotation；日志归档接口；Inference/Training 资源事件到指标。

**部署**

- `deployments/prometheus.yml`：挂载规则文件；补 `evaluation_interval`、`external_labels`、node/kube-state/DCGM/Postgres/Redis/vLLM 多目标/job；保留期配置化；`deployments/docker-compose*.yml` 增加 alertmanager（配置+rule 挂载）与可选 loki/tempo/otel-collector profile。
- `deployments/alerting-rules.yml` / `helm/templates/prometheus-rule.yaml`：合并为单一规则源或由同一生成器产出；修复指标/标签/单位；新增告警；每条附 runbook URL；`promtool test rules` 用例文件。
- `helm/templates/server-deployment.yaml`：渲染 `server.extraEnv`；增加 `TRACING_ENABLED`/`OTEL_EXPORTER_OTLP_ENDPOINT`；values 默认生产开启告警/ServiceMonitor/Tracing（可配置）；增加 Alertmanager Deployment/Service/Secret；补 Grafana/Prometheus/Collector/Loki/Tempo 部署模板或明确外部 chart 依赖。
- `deployments/grafana/provisioning/datasources/prometheus.yml`：增加 `uid: Prometheus`；新增 Tempo/Loki 数据源；`dashboards/*.json` 修正指标名、变量与新看板；CI 校验 JSON 与指标契约。
- `deployments/docker-compose*.yml` + `helm/values.yaml`：统一 vLLM 版本与指标兼容；Grafana 匿名访问仅限 dev profile；Prometheus/Grafana 端口保护（prod 已绑 127.0.0.1，保持）。

**前端**

- `web/src/views/GatewayView.vue`、`DashboardView.vue`、`PlaygroundView.vue`、`EvaluationsView.vue`：时序图表、TTFT/TPOT/成本/错误率、项目/模型/Provider 过滤、统一币种格式化、分页导出；数据来源改为后端聚合 API，不依赖内存 stats。
- 新增共享组件 `UsageTrendChart.vue`/`CostSummaryCard.vue`/`MetricTimeRange.vue`；类型定义与 endpoints 同步。

**测试与文档**

- `internal/metrics/metrics_test.go`：注册表 Gather 断言、标签校验、关键打点调用测试；`internal/tracing/tracing_test.go`：Propagator/Shutdown/内存 exporter Span 冒烟。
- `promtool check rules` + `promtool test rules`；CI 脚本校验 Dashboard/规则表达式中的指标是否在 `metrics.go`/已知 exporter 白名单；Grafana provisioning 冒烟（起 Prometheus+Grafana 容器请求健康/数据源/dashboard）。
- `docs/observability-runbook.md`：SLO 定义、告警目录（告警名/阈值/严重级/排查步骤/看板链接）、Trace/日志查询方法、值班升级；替代当前 runbook 中几乎空白的可观测性部分。

---

## 6. 实施路线图与验收

| 阶段 | 建议周期 | 范围与对应差距 | 交付与验收标准 |
|---|---|---|---|
| 阶段 0：止血与契约修复 | 1–2 天 | G-01、G-02、G-04、G-12 最小修复 | 所有 Dashboard/告警表达式指标名校验通过；Compose 挂载规则+启动 Alertmanager，Helm 开启规则与有效 receiver；修复熔断 `==2`、错误率指标、队列指标、预算标签/单位；Grafana 数据源 uid 显式化；`/v1`、`/v2` 纳入 HTTP 指标；测试告警能送达飞书/测试 webhook；关键看板所有面板有数据 |
| 阶段 1：指标补齐与告警覆盖 | 1 周 | G-03、G-08、G-09、G-11 基础 | 部署 node-exporter、kube-state-metrics、DCGM exporter、Postgres/Redis exporter；新增训练/队列/GPU/成本指标；补齐队列积压、任务/训练失败率、训练超时、GPU 空闲/显存、目标存活、预算、对账失败、台账/审计写入失败告警；定义 SLO + recording rules；多副本 gauge 语义修正；`promtool` 单测 + CI 契约校验通过 |
| 阶段 2：日志与 Trace 闭环 | 1–2 周 | G-05、G-06、G-07、G-14 | slog JSON + request_id/trace_id + 全路由访问日志；部署 Loki + Collector + Tempo；OTel Resource/Propagator/Shutdown 生效；HTTP/DB/Redis/K8s/Gateway Provider/Worker Span 贯通；Task/TrainingJob trace 上下文持久化与 Worker SpanLink；训练日志归档 MinIO + 历史查询下载；审计日志有界批量写入 + 保留策略；Grafana Tempo/Loki 数据源与 Trace→Logs→Metrics 下钻验证 |
| 阶段 3：LLM 可观测性深化 | 2 周 | G-10、G-12、G-11 | 统一 `observeInference` 覆盖 Chat/Completions/Playground/Triton/Batch；补全 usage 台账与缓存指标；成本币种统一；GatewayView/DashboardView 时序/成本/筛选/导出上线；OTel GenAI Span + trace_id 入台账；评估并落地自建 Langfuse/Phoenix 或轻量 Trace 详情页（Prompt/Completion opt-in + 脱敏 + TTL）；Trace 级排障与成本/用量看板验收 |
| 阶段 4：生产化与演练 | 持续 | G-13、G-15、G-16 | 完成指标/Trace/规则/看板自动化测试与 CI；台账/审计日志 TTL/分区/归档；背压与异步写入失败告警；告警降噪/抑制/静默/值班演练；SLO 周报与成本分摊报表；容量/故障演练（K8s/Redis/DB/Provider 故障）验证告警与 runbook 有效 |

**上线/验收门槛（DoD）**

- 100% Grafana 面板与告警规则引用的指标通过 CI 契约校验；`promtool check rules` 与 `promtool test rules` 全绿；关键告警（错误率、TTFT/延迟、队列积压、训练失败、GPU 空闲、预算、目标存活）逐条触发测试并成功送达通知渠道。
- 端到端 Trace：≥95% API/网关请求有 Trace；≥90% 异步训练任务通过持久化上下文关联到提交 Trace；无 API Key/Secret/Prompt 敏感内容进入 Span/日志（脱敏测试通过）；Tracing 关闭时零显著性能开销（P99 增幅 <5ms）。
- 日志：服务日志 JSON 结构化并带 trace_id/request_id；训练/任务日志可在平台/Loki 查询、按 rank 过滤、下载归档；保留策略生效。
- LLM 观测：Chat/Completions/Playground/Triton/Batch 全部进入指标与用量台账（覆盖 100% 入口）；同一币种口径；按项目/模型/Provider 的成本、延迟、Token、错误率看板可用；Playground/批量调用可在用量流水查询。
- 可观测性自身可靠：退出时 Span 正确 Flush；台账/审计异步写入失败有指标与告警；Prometheus/Alertmanager/Grafana 自身目标存活有监控；值班 runbook 覆盖全部 critical 告警。

---

## 7. 风险与边界

1. **高基数标签是最大风险**：不要将 `api_key_id`、`user_id`、`request_id`、`trace_id`、`prompt` 内容放入 Prometheus 标签；项目/模型/Provider 维度需限制枚举值并做基数监控（Prometheus 自监控 `prometheus_tsdb_head_series`）。
2. **Prompt/Completion 内容采集需合规设计**：默认只记录元数据与长度；若采集正文，必须项目级 opt-in、字段脱敏（密钥/PII）、加密存储、RBAC 与审计、TTL；Langfuse/Phoenix 集成需网络隔离/自托管评估，禁止把密钥和全量用户数据无差别发往外部 SaaS。
3. **多副本与 HPA 语义**：当前指标循环在每个副本独立运行；修复时要么引入 leader/lease 控制 singleton 采样，要么在所有 gauge 查询显式使用 `max by`/单副本过滤，并在文档与看板中标注；不要继续用 `sum(tasks_by_phase)` 跨副本求和。
4. **告警噪声与“告警疲劳”**：修复阈值时同时配置最小流量条件、`for` 持续时间、分组/抑制/静默与 runbook；避免 P99 vs 2×P50 这类天然比例比较；预算告警需与真实计费币种和周期一致。
5. **部署边界**：Gitpod/Compose/Helm 两套部署配置长期存在，应抽取单一可观测性规则源与配置生成/校验；Helm 中 Prometheus Operator CRD 依赖外部 operator，若启用 `PrometheusRule`/`ServiceMonitor` 需在文档中明确前置条件。
6. **审计范围**：本轮为只读审计，未修改源码/配置/部署；所有改造需在后续迭代中遵循项目既有约束（不改历史未提交改动、测试先行、保留旧功能），并将规则/看板/告警变更纳入代码评审与 CI。

---

## 8. 附录

### 8.1 核心证据索引

| 结论 | 证据位置 |
|---|---|
| 27 个指标定义；两指标未打点；version 未用作标签 | `internal/metrics/metrics.go:20-250,299,350-369,389`；全仓库 grep `IncTaskSubmit`/`IncInferenceCacheHit` 仅定义处 |
| `/v1`、`/v2` 路由未包指标/追踪中间件 | `internal/handler/routes.go:266-323`（单独注册）与 `:389-407`（只包 `businessRoutes`） |
| 6 个 Grafana 推理面板旧指标名；无变量；数据源 uid 风险 | `deployments/grafana/dashboards/compute-platform.json` 面板 11–16；`deployments/grafana/provisioning/datasources/prometheus.yml` |
| Compose 告警规则错误/未挂载/无 Alertmanager | `deployments/alerting-rules.yml:6-47`；`deployments/prometheus.yml:5-14`；`deployments/docker-compose.yml:201-212`；`deployments/docker-compose.prod.yml:135-146` |
| Helm 规则错误/默认关闭/Alertmanager 仅 ConfigMap | `helm/templates/prometheus-rule.yaml:49-87`；`helm/values.yaml:122-144`；`helm/templates/alertmanager.yaml`；`helm/templates/server-deployment.yaml`（无 extraEnv 渲染） |
| OTel 仅初始化骨架、未贯穿 | `internal/tracing/tracing.go:23-65`；`internal/bootstrap/bootstrap.go:69-70,220-240`；`configs/config.yml:180-183`；全仓库无 `Tracer().Start`/Propagator/上游 transport |
| 日志仅 SSE、无集中化 | `internal/logic/logstream.go`；`internal/handler/traininghandler.go` 日志流；仓库无 Loki/ELK/Fluent 配置；全仓库 `log.Printf` |
| 审计中间件 GET goroutine + 无留存 | `internal/handler/routes.go:348-386`；`migrations/009_audit.sql`；`internal/store/task.go:1161-1195` |
| LLM 台账表与覆盖缺口 | `migrations/016_inference.sql:41-58`；`migrations/017_gateway_governance.sql:43-72`；`internal/gateway/gateway.go:793-832,1358-1400`；`playground_stream.go:305-311`；`triton.go:258-283` |
| 内存 stats 空闲清零/200 样本 | `internal/gateway/stats/stats.go:26-55,108-113` |
| 成本币种不一致 | `internal/logic/costestimatelogic.go:11-27`；`web/src/views/PlaygroundView.vue:98-101`；`EvaluationsView.vue:88-91`；`GatewayView.vue`；`helm/templates/prometheus-rule.yaml:87` |
| 内置仪表盘简单/自定义 Dashboard 半成品 | `web/src/views/DashboardView.vue:31-108`；`web/src/views/GatewayView.vue:17-90`；`internal/logic/dashboardlogic.go`；`internal/handler/business_routes.go:105-106` |
| 测试基线 | `internal/metrics`、`internal/tracing` 无测试文件；`go test ./internal/gateway/...` 通过（`stats` 等子包无测试） |

### 8.2 参考链接（已核实 200）

- Prometheus：`https://prometheus.io/docs/practices/rules/`、`https://prometheus.io/docs/prometheus/latest/configuration/alerting_rules/`、`https://prometheus.io/docs/alerting/latest/alertmanager/`、`https://prometheus.io/docs/practices/naming/`
- Grafana：`https://grafana.com/docs/grafana/latest/dashboards/`、`https://grafana.com/docs/grafana/latest/alerting/`、`https://grafana.com/docs/grafana/latest/explore/`、`https://grafana.com/docs/grafana/latest/datasources/prometheus/`
- OpenTelemetry：`https://opentelemetry.io/docs/collector/`、`https://opentelemetry.io/docs/concepts/signals/traces/`、`https://opentelemetry.io/docs/specs/semconv/gen-ai/`、`https://opentelemetry.io/docs/specs/semconv/gen-ai/gen-ai-spans/`
- Langfuse：`https://langfuse.com/docs/observability/overview`、`https://langfuse.com/docs/tracing`、`https://langfuse.com/docs/model-usage-and-cost`、`https://langfuse.com/docs/prompts/get-started`、`https://langfuse.com/docs/scores/overview`、`https://langfuse.com/docs/opentelemetry/get-started`、`https://langfuse.com/docs/observability/features/sessions`
- Arize Phoenix：`https://arize.com/docs/phoenix/tracing/llm-traces`、`https://arize.com/docs/phoenix/tracing/llm-traces/sessions`、`https://arize.com/docs/phoenix/tracing/how-to-tracing/cost-tracking`、`https://arize.com/docs/phoenix/evaluation/project-evaluators/overview`、`https://arize.com/docs/phoenix/self-hosting`