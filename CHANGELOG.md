# Changelog

## [Unreleased] — 架构治理（0.2.0 → 0.3.0 重构）

### 公共模块抽离
- `internal/util`：分页归一化（9 处）/ JSON 序列化（13 处）/ 请求 ID 生成
- `handler.WriteLogicError`：logic 错误统一映射（41 调用点，删除 2 份重复 switch）
- 分层依赖方向与治理规范见 [docs/architecture.md](docs/architecture.md)

## [0.2.0] — 生产级 MaaS / ML 平台

### 可观测性
- OTel 分布式追踪：OTLP gRPC / stdout / noop 三态，HTTP 中间件 span 贯穿（`internal/tracing`）
- PrometheusRule SLO 告警：错误预算燃尽（短窗+长窗）/ P99 延迟 / 队列积压 / 对账失败 / Pod 重启

### 可靠性
- 迁移随二进制发布（go:embed）+ `server -migrate` 子命令，Helm pre-install/pre-upgrade hook Job
- PodDisruptionBudget：节点维护时保证至少 1 个 server 副本
- PG 定时备份 CronJob：pg_dump 全量 → PVC，滚动保留最近 7 份

### 网关生产化
- 语义缓存：Redis 后端（多实例共享），键=sha256(model+messages+采样参数)，仅非流式，命中 `X-Cache: HIT`
- 项目级多租户配额：按 project 聚合全部 API Key 用量，日 token 预算（按天重置）+ TPM 窗口

### 运维
- HPA 队列深度自定义指标（`compute_queue_depth`）+ Alertmanager 告警路由（飞书 / PagerDuty）

## [0.1.0] — 初始版本

- 任务提交 / 状态机 / CRD / K8s Job 执行（REST API + PG + Redis + go-zero）
- 训练平台：TrainingJob CRD + MLflow 实验追踪 + 模型注册 + 流水线编排
- MaaS 网关：OpenAI 兼容入口 / 多厂商路由 / 熔断重试 / Canary 灰度 / API Key / 成本台账 / 评测门禁
- Helm Chart：server / PG / Redis / CRD / ConfigMap / ServiceMonitor
