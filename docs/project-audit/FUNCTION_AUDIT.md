# 功能完整性审计 · FUNCTION_AUDIT

> 逐功能核对接口/逻辑/持久化/前端。状态：✅ 完整 · ⚠️ 部分/待验证 · ❌ 缺陷。

## 一、算力任务（task）

| 功能 | 后端 | 持久化 | 前端 | 状态/证据 |
|------|------|--------|------|-----------|
| 提交任务（幂等 id、spec 校验） | ✅ `TaskLogic.Submit` | ✅ INSERT Pending | ✅ TasksView（字段已对齐） | ✅ |
| 取消/重试/日志/进度 | ✅ handler | ✅ 状态机 | ✅ 日志 SSE 已规范化 | ✅ |
| 定时任务/模板/队列/集群 | ✅ scheduler/cron | ✅ cron_job/template | ❌ 前端无对应页面 | ⚠️ 后端完整、前端缺失 |
| 准入调度（并发分组/限流） | ✅ scheduler.Run | ✅ | ❌ 无前端可视 | ⚠️ |

## 二、训练与实验（training）

| 功能 | 后端 | 持久化 | 前端 | 状态 |
|------|------|--------|------|------|
| 训练作业提交/取消/重试/克隆 | ✅ TrainingLogic | ✅ training_job | ✅ TrainingView | ✅ |
| DDP Gang 调度 | ✅ k8s | ✅ | ❌ 无可视 | ⚠️ |
| 流水线编排 | ✅ main drivePipeline | ✅ pipeline(+step) | ⚠️ PipelinesView 只读 | ⚠️ 状态机在 main |
| MLflow 集成 | ✅ mlflow | 外部 | ⚠️ | ⚠️ 未配置时 503 降级 |

## 三、模型资产（model）

| 功能 | 后端 | 持久化 | 前端 | 状态 |
|------|------|--------|------|------|
| 模型版本 CRUD/消融对比 | ✅ ModelVersionLogic | ✅ model_version | ✅ ModelVersionsView | ✅ |
| 实验数据 CRUD/按模型查 | ✅ ExperimentDataLogic | ✅ experiment_data | ✅ ExperimentDataView | ✅ |
| 导出任务 | ✅ ExportLogic | ✅ export_job | ✅ ExportsView | ✅ |
| 归属 | ⚠️ 位于 governance 包 | — | — | ⚠️ 边界不清 |

## 四、推理网关（inference）

| 功能 | 后端 | 持久化 | 前端 | 状态 |
|------|------|--------|------|------|
| 推理服务生命周期 | ✅ InferenceLogic | ✅ inference_service | ✅ InferenceView | ✅ |
| OpenAI 兼容网关/路由/Canary/熔断/语义缓存 | ✅ gateway | ✅ usage/log | ✅ GatewayView（只读） | ✅ |
| API Key 管理 | ✅ logic→gateway | ✅ inference_api_key | ✅ ApiKeysView | ⚠️ 依赖倒置 |
| 评测/Playground | ✅ | ✅ evaluation | ✅ PlaygroundView | ✅ |
| 用量计费 | ✅ | ✅ inference_usage | ✅ | ✅ |

## 五、在线 IDE（ide）

| 功能 | 后端 | 持久化 | 前端 | 状态 |
|------|------|--------|------|------|
| 工作空间 CRUD | ✅ WorkspaceLogic | ✅ workspace | ✅ WorkspacesView | ✅ |
| 仓库 CRUD | ✅ RepositoryLogic | ✅ repository | ✅ ReposView | ✅ |
| 文件读写/列表 | ✅ | ✅ repo_file | ✅ IdeView | ✅ |
| 版本控制 commit | ✅ | ✅ repo_commit | ✅ IdeView | ✅ |
| 实验运行（触发训练） | ✅ ExperimentRunLogic | ✅ experiment_run | ✅ IdeView | ⚠️ 跨域触发 |
| AI 辅助 complete/fix/generate/explain | ✅ AIAssistLogic | ✅ | ✅ AiAssistView | ✅（模板化实现） |

## 六、治理（governance）

| 功能 | 后端 | 持久化 | 前端 | 状态 |
|------|------|--------|------|------|
| 多租户项目（namespace 配额） | ✅ ProjectLogic | ✅ project | ✅ ProjectsView | ✅ |
| 审计日志 | ✅（IP 已采集） | ✅ audit_log | ✅ AuditView | ✅（IP 刚落地） |
| 仪表盘/收藏/Webhook 模板 | ✅ | ✅ | ❌ 前端无页面 | ⚠️ 后端完整、前端缺失 |

## 七、发现的功能缺陷

| ID | 等级 | 证据 | 问题 |
|----|------|------|------|
| F1 | P2 | `routes.go` 审计中间件仅记录 GET 读；写操作审计散落各 logic（create/release/rollback 等） | 审计覆盖不一致，写操作依赖各 logic 自觉记录，易遗漏 |
| F2 | P2 | `AuditLogResp.ipAddress` 现为 `host:port` 形式（如 `[::1]:54282`） | 非纯 IP，合规/展示需清洗 |
| F3 | P3 | 定时任务/模板/队列/集群/仪表盘/收藏/Webhook 后端完整但前端无页面 | 功能"后端可用、前端不可达" |
| F4 | 待验证 | `gateway` 熔断状态是否进程内（非 Redis） | 多实例不一致风险，需读 security.go 确认 |
| F5 | 待验证 | `experiment_run` 触发训练失败时的回滚/补偿 | 跨域事务，需读 ideexperimentrunlogic 确认 |
