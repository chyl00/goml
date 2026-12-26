# 模块清单 · MODULE_INVENTORY

> 依据：实际文件与函数追踪（非文件名推断）。标注 ⚠️ 表示存在职责重叠/异常处理不足。

## 一、后端业务模块

| 模块 | 目录/文件 | 核心职责 | 主要接口/函数 | 依赖 | 被调用 | 职责重叠/异常 |
|------|-----------|----------|----------------|------|--------|----------------|
| task（算力任务） | `internal/{handler,logic,store}` task*、`scheduler`、`k8s`(CRD/Job/controller) | 任务提交/取消/查询/日志/进度、定时任务、模板、准入调度、K8s 下发与对账 | `TaskLogic.Submit/Get/List/Cancel/Progress`、`scheduler.Run`、`k8s.RunController` | store, model, k8s, queue, limiter, webhook, util | handler, main 循环 | ⚠️ store 聚合过大；logic 与 scheduler 职责边界模糊 |
| training（训练） | training*、`pipeline*`、`mlflow` | 训练作业（DDP Gang）、流水线编排、MLflow 集成 | `TrainingLogic.Submit/Get/List/Cancel/Retry/Clone`、`PipelineLogic.Submit` | store, mlflow, k8s, task（流水线复用任务） | handler, main pipeline 循环 | ⚠️ 624 行 logic；流水线状态机在 main |
| model（模型资产） | modelversion*、experimentdata*、export*（治理包内） | 模型版本（M1）、实验数据（M2）、导出（M3） | `ModelVersionLogic.Create/Get/List/Compare`、`ExperimentDataLogic.*`、`ExportLogic.*` | store, mlflow | handler | ⚠️ 归属 governance 包但属训练域，边界不清 |
| inference（推理） | inference*、`gateway*`、`provider*`、`ratelimit`、`limiter` | 推理服务生命周期、OpenAI 兼容网关（路由/Canary/熔断/语义缓存）、计费、API Key、评测 | `InferenceLogic.Submit/Release/Rollback`、`GatewayLogic.ChatCompletions/Requests` | store, gateway, provider, ratelimit | handler, main 网关循环 | ⚠️ gateway 1316 行 handler 越层；logic→gateway 倒置依赖 |
| ide（在线 IDE） | ideworkspace*、iderepository*、aiassist* | 工作空间、仓库、文件、版本控制、实验运行、AI 辅助 | `WorkspaceLogic.*`、`RepositoryLogic.*`、`AIAssistLogic.*` | store, training（实验运行触发） | handler | ⚠️ 实验运行跨域触发训练，依赖方向需明确 |
| governance（治理） | project*、audit*、dashboard*、favorite*、webhook* | 多租户项目（namespace 配额）、审计、仪表盘、收藏、Webhook 模板 | `ProjectLogic.*`、`GovernanceLogic.AuditLogs` | store, eventbus（审计消费） | handler, 各服务（审计） | ⚠️ 审计 IP 采集刚落地；model 资产混入本包 |

## 二、后端基础设施模块

| 模块 | 文件 | 职责 | 接口 | 依赖 | 被调用 | 问题 |
|------|------|------|------|------|--------|------|
| store（仓储） | `store/*.go`（task 1282 行最大） | PG 持久化、状态机迁移、事件发布 | `Store` 接口（~120 方法，含 any 返回） | db, model, eventbus | logic, handler, main | ⚠️ 上帝文件/接口；any 返回破坏类型安全 |
| types（契约） | `types.go`（1152 行） | HTTP 请求/响应结构 | ~70 结构 | constants | handler, logic | ⚠️ 部分死结构（TaskListReq 等） |
| gateway（网关） | `gateway.go`（1316 行） | OpenAI 兼容入口、路由、熔断、语义缓存 | `Gateway`（ChatCompletions 等） | store（Store 抽象）、provider、metrics | logic, main | ⚠️ 与 store.Store 双抽象；handler 越层 |
| k8s | `k8s/*.go` | K8s 适配、3 控制器 | `Client`、`RunController/RunTrainingController/RunInferenceController` | client-go | scheduler, logic, main | ⚠️ 3 控制器混一包 |
| provider | `provider/*.go` | 模型供应商抽象 | Provider 接口 | — | gateway | ⚠️ 熔断/退避与 gateway 重复 |
| scheduler | `scheduler.go` | 准入调度 | `Run` | store, cron, model, types, util | main | — |
| mlflow | `mlflow/*.go` | MLflow 客户端 | `New/Experiments/Runs/RegisterModel` | — | logic | — |
| queue/limiter/cache/eventbus/ratelimit | 各单文件 | Redis 队列/信号量/幂等/事件/限流 | Queue/Limiter/Cache/EventPublisher | redis | main, store | — |
| metrics/tracing | 各单文件 | Prometheus/OTel | Observe*/Handler/Middleware | — | main, handler, gateway | — |
| auth/config/util/constants/errcode/svc | 各单文件 | JWT/配置/工具/常量/错误码/依赖容器 | AuthService/Load/NormalizeListLimit 等 | — | 全局 | — |

## 三、前端模块

| 模块 | 文件 | 职责 | 依赖 | 问题 |
|------|------|------|------|------|
| api/client | `client.ts` | fetch 封装、envelope、Bearer、401 | — | — |
| api/endpoints | `endpoints.ts` | 58 端点（已泛型化） | client, types | 视图仍大量 any 透传 |
| router | `index.ts` | 18 路由懒加载 + MENU + 守卫 + 404 | stores/auth | MENU 与 routes 双源 |
| stores/auth | `auth.ts` | 登录态 Pinia | api | — |
| layouts/MainLayout | `MainLayout.vue` | 侧边栏/顶栏/响应式/skip-link | router | 魔法值残留 |
| composables | `useCrud.ts`、`useFormModal.ts` | 列表/确认/提交/表单弹窗状态机 | api, ant-design-vue | error ref 死状态 |
| components | `ListPage.vue`、`StatCards.vue` | 列表骨架/卡片行 | ant-design-vue | 仅 2 个，13 视图未迁移 |
| views | 18 个 `*View.vue` | 业务页面 | composables/api/components | CRUD 脚手架重复、魔法值 |
| types | `index.ts` | 响应契约 | — | 视图未全面引用 |
| utils | `id.ts`、`json.ts` | 幂等键/JSON 解析 | — | — |
