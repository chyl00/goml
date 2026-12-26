# 项目现状分析报告 · 问题台账 · 架构迭代方案 · 实施路线图（2026-12）

> 范围：全栈（Go 后端 27 包 + Vue 3 前端 + 部署/运维配置）
> 依据：静态结构审计、API 契约三层交叉核对、构建/冒烟验证、运行时日志证据
> 状态基线：commit `2d5ce6a`（契约对齐已修复并推送）

---

## 一、项目现状分析报告

### 1.1 业务域模块清单（后端）

| 业务域 | 模块 | 关键文件 | 职责 | 数据归属 |
|--------|------|----------|------|----------|
| 算力任务 | task | `internal/{handler,logic,store}` task*、`internal/scheduler`、`internal/k8s`（CRD/Job/controller） | 任务提交/取消/日志/进度、定时任务、模板、准入调度、K8s 下发与对账 | task, cron_job, task_template, queue, cluster, task_sensor |
| 训练与实验 | training | training*、pipeline*、`internal/mlflow` | 训练作业（含 DDP Gang）、流水线编排、MLflow 集成 | training_job, training_pipeline(+step) |
| 模型资产 | model | modelversion*、experimentdata*、export*（治理包内） | 模型版本（M1）、实验数据（M2）、导出（M3） | model_version, experiment_data, export_job |
| 推理网关 | inference | inference*、gateway*、provider*、ratelimit、limiter | 推理服务生命周期、OpenAI 兼容网关（路由/Canary/熔断/语义缓存）、计费、API Key、评测 | inference_service, inference_api_key, inference_usage, inference_request_log, inference_evaluation |
| 在线 IDE | ide | ideworkspace*、iderepository*、aiassist* | 工作空间、仓库、文件、版本控制、实验运行、AI 辅助 | workspace, repository, repo_file, repo_commit, experiment_run |
| 治理 | governance | project*、audit*、dashboard*、favorite*、webhook* | 多租户项目（namespace 配额）、审计、仪表盘、收藏、Webhook 模板 | project, audit_log, dashboard, favorite, webhook_template |
| 平台基座 | infra | config、auth、cache、eventbus、metrics、migration、redisx、tracing、util、constants、errcode、types、svc | 配置、JWT/RBAC、幂等缓存、事件总线、可观测、迁移、工具 | — |

### 1.2 技术分层清单（后端）

| 层 | 包 | 状态 |
|----|----|------|
| 契约 | `types`（1149 行，~70 结构） | ⚠️ 偏大，部分死结构 |
| 路由 | `handler`（22 handler + routes） | ✅ 契约对齐后一致 |
| 业务 | `logic`（20 文件） | ⚠️ 3 个 500+ 行文件；存在 logic→gateway 倒置依赖 |
| 仓储 | `store`（task.go 1282 行上帝文件） | ⚠️ 单接口 120 方法 |
| 领域 | `model`（状态机） | ✅ |
| 组合根 | `cmd/server/main.go`（1100 行） | ⚠️ 混入 8 循环 + 流水线状态机 |
| 基础设施 | k8s / gateway / mlflow / redisx / queue / limiter / ratelimit / cache / eventbus / metrics / tracing | ⚠️ gateway 537 行 handler 越层；k8s 混 3 控制器 |

### 1.3 前端模块清单

| 层 | 模块 | 状态 |
|----|------|------|
| 入口 | main.ts / App.vue / router（18 路由懒加载 + MENU） | ✅ 契约对齐后一致；⚠️ 无 beforeEach 守卫、无 404 |
| 状态 | stores/auth（Pinia） | ✅ |
| API | api/client（envelope/Bearer/401）+ endpoints（58 端点） | ✅ 契约已对齐；⚠️ 43 处 any |
| 组合式 | composables/useCrud（useList/useConfirm/withSubmit） | ✅；⚠️ error ref 死状态、缺 useFormModal |
| 布局 | layouts/MainLayout（响应式/skip-link/过渡） | ✅ |
| 视图 | views/ 18 个（任务/训练/推理/网关/试用/模型版本/实验数据/导出/工作空间/仓库/IDE/AI 辅助/项目/API Key/审计/仪表盘/快速上手） | ✅ 字段契约已修复；⚠️ CRUD 脚手架 13 视图重复、魔法值未 token 化 |
| 工具 | utils/id、utils/json（新增） | ✅ |

### 1.4 依赖关系图谱（后端 import，已验证无环）

```
handler ──▶ logic ──▶ store ──▶ model ──▶ constants
  │           │         │         └─▶ types
  │           ├─▶ gateway ─▶ store/metrics/provider/model/types/util
  │           ├─▶ mlflow
  │           └─▶ webhook
  ├─▶ auth ──▶ types
  ├─▶ errcode / metrics / ratelimit / svc
  └─▶ types
svc ──▶ {store, gateway, k8s, mlflow, queue, cache, eventbus, config}
scheduler ──▶ {config, cron, model, store, types}
k8s ──▶ client-go（唯一 K8s 出口）
cmd/server ──▶ handler/svc/scheduler/k8s/store/...（组合根）
```
前端：`views → composables/api/components → stores → router`；`MainLayout → router(MENU)`。

---

## 二、问题汇总台账

> 严重等级：P0 阻断/数据错误 · P1 功能缺陷/运行时故障 · P2 性能/边界 · P3 可维护性
> 状态：✅ 已修复（本次）· ⬜ 待实施（路线图排期）

| ID | 问题 | 位置 | 影响范围 | 等级 | 根因 | 状态 |
|----|------|------|----------|------|------|------|
| Q1 | 前后端 14 类字段错配（timeout/group、configYaml、status/env、targets 等），提交字段被静默丢弃、列表列恒空 | 8 视图 ↔ types | 全部写表单与列表展示 | P0 | 表单命名未随后端 json tag 演进 | ✅ |
| Q2 | 创建接口缺 `id` 幂等键直接 422；前端未生成 | logic 各 Create* | 任务/训练/推理/工作空间/仓库/模型版本/实验数据/导出/项目/实验运行 | P0 | 契约要求客户端幂等键，前端未实现 | ✅ |
| Q3 | go-zero `httpx.Parse` 无法解析 `any` 字段且强制非 optional 字段 → 422 | 6 个 handler | 含 config/metrics/hyperparams/params 的全部写接口 | P0 | 框架 mapping 不支持 any + 与 logic 必填语义不一致 | ✅ |
| Q4 | `GET /model-versions/:id`、`/experiment-data/:id`、`/exports/:id` handler 已实现但未注册路由 | routes.go | 3 个详情接口不可用 | P1 | 路由遗漏，且 handler 从 query 读 id | ✅ |
| Q5 | 分页上限不一致（20/100 vs 50/200 vs 100/1000） | task/training/pipeline logic | 客户端 limit 语义不可依赖 | P2 | 各 logic 自行 clamp，未统一 util | ✅ |
| Q6 | `ModelDeployHandler` 将 MLflow 不可用映射为 500（其余 503） | governancehandler.go | 错误码语义不一致 | P2 | 遗漏 ErrServiceUnavailable 映射 | ✅ |
| Q7 | `TaskSpec` 缺 queueId/callbackUrl，cron/sensor 触发任务丢 priority/queue/callback | types/scheduler | 定时任务字段丢失 | P2 | 契约结构不完整 | ✅ |
| Q8 | `InferenceRequestLogResp` 未返回已持久化的 promptLength | types/inferencelogic | 漂移监控列采而不用 | P3 | 响应结构遗漏字段 | ✅ |
| Q9 | **drift sensor 运行时故障**：`failed to encode args[0]: unable to encode 60 into text format for text (OID 25)`，每 5 分钟复现 | main.go runDriftSensor | 数据漂移监控持续失效（日志实证） | P1 | SQL 参数类型与列类型不匹配（int→text） | ✅ |
| Q10 | SSE 日志返回原始 Pod 字节（无 `data:` 帧），非标准 SSE；结构化 `/progress` 端点前端未接入 | taskhandler/TasksView | 日志体验/协议规范 | P2 | 实现按原始流转发，未做事件帧封装 | ✅ |
| Q11 | `AuditLogResp.ipAddress` 永不写入（中间件未传 IP） | store/governance + routes 审计中间件 | 审计缺来源 IP | P2 | 采集点缺失 | ✅ |
| Q12 | 前端 13 视图 CRUD 脚手架复制粘贴、`.toolbar` 样式逐字复制、phaseColor 5-6 处重复 | views/* | 维护成本、一致性漂移 | P3 | 缺 ListPage/StatCards/FormModal 组件与 useFormModal | ⬜ |
| Q13 | 前端 API 层 43 处 `any`，无共享 types 模块 | api/endpoints.ts | 类型检查在边界失效 | P3 | 未定义响应接口 | ✅ |
| Q14 | 视图 7 处裸 `JSON.parse` 无防护 | 5 视图 | 非法 JSON 崩溃提交 | P2 | 未统一解析工具 | ✅（parseJsonField 已落地，视图待迁移） |
| Q15 | 路由无鉴权守卫、无 404；MENU 与 routes 双源手写易漂移 | router/index.ts | 直链绕过、白屏 | P2 | 守卫与兜底缺失 | ✅ |
| Q16 | `store/task.go` 1282 行 + `Store` 接口 120 方法（含 any 返回） | store | 合并冲突、类型安全 | P3 | 上帝文件/接口 | ⬜ |
| Q17 | `main.go` 1100 行混入 8 循环 + drivePipeline 状态机 | cmd/server | 组合根不可测 | P3 | 业务未下沉 | ⬜ |
| Q18 | gateway 537 行 handler 绕过 handler/logic 分层；logic→gateway 倒置依赖；gateway.Store 与 store.Store 双抽象 | gateway/logic | 复用与测试困难 | P3 | 分层纪律缺失 | ⬜ |
| Q19 | 零测试（vitest 声明但无文件/无 jsdom）；后端 store 有 3 个测试文件 | 前后端 | 重构无安全网 | P2 | 测试未落地 | ⬜ |
| Q20 | 魔法值未 token 化（#fff/z-index/内联 style 10+ 处） | MainLayout/views | 视觉一致性 | P3 | 缺 token 补全 | ✅（token 落地，视图迁移进行中） |
| Q21 | types.go 9 个死结构（TaskListReq/StatsResp/WorkspaceResp 等声明未用） | types | 契约文档失真 | P3 | 重构残留 | ⬜ |
| Q22 | 裸 `json.Marshal` 28 处绕过 util.MarshalJSON；退避/HealthPath 重复 3 处 | store/main/scheduler/k8s | 修改多点同步 | P3 | 工具未统一 | 🔶（util.Backoff 收编完成；json.Marshal 收编待实施） |

---

## 三、架构迭代方案

### 3.1 目标架构（承接 microservice-split.md，落地为可执行形态）

```
Web UI ──/web, /api/v1──▶ bff-gateway（REST 聚合 + JWT/RBAC + 限流）
                            │ gRPC（proto 已定义，buf 生成）
        ┌─────────────────┼──────────────────┐
        ▼                 ▼                  ▼
  task-service     training-service     inference-service
  （scheduler+     （pipeline+MLflow     （gateway 纯领域化：
   k8s 任务控）      +M1/M2/M3）           HTTP 适配入 handler）
        │                 │                  │
        └────▶ ide-service（实验运行触发 training）◀── governance-service（审计/项目/配额）
                            共享：PG（按服务 schema）· Redis · K8s · MLflow · OTel
```

**迭代原则**：先模块化（单体内边界）→ 契约 gRPC 化（proto 已就绪）→ 按域抽取部署；对外 REST 与前端零改动。

### 3.2 针对性重构（覆盖 Q9–Q22）

| 主题 | 方案 | 闭环问题 |
|------|------|----------|
| 运行时缺陷 | 修复 drift sensor 参数类型（int→text），补单元测试 | Q9 |
| 协议规范 | 日志统一标准 SSE（`data:` 帧）或前端切结构化 `/progress`；后端错误不得在 SSE 头后写 JSON | Q10 |
| 仓储拆分 | store 按聚合拆 7 文件 + 7 接口，禁 any 返回；`store/task.go` ≤400 行 | Q16 |
| 组合根瘦身 | drivePipeline→`internal/pipeline`，8 循环→scheduler 子模块，main ≤250 行 | Q17 |
| 分层收敛 | gateway handler→handler 层；logic 去 gateway 依赖（API Key 生成下沉 store/crypto）；gateway.Store 合并入 store.Store | Q18 |
| 前端组件化 | ListPage/StatCards/FormModal + useFormModal/useStatusColor；13 视图迁移；global.css 补 token | Q12/Q20 |
| 类型契约 | `src/types/index.ts` 泛型化 endpoints（消除 any）；types.go 死结构清理 | Q13/Q21 |
| 路由健壮性 | beforeEach 鉴权守卫 + 404 兜底；MENU 与 routes 同源派生 | Q15 |
| 测试体系 | vitest+happy-dom（client/useCrud/useJsonField/ListPage）；后端补 logic/scheduler 表驱动测试 | Q19 |
| 工具收敛 | util.MarshalJSON 收编 28 处；util.Backoff/MapJobPhase 单一事实源 | Q22 |
| 可观测补齐 | 审计中间件采集 X-Forwarded-For → ipAddress；drift sensor 接入 metrics | Q11 |

---

## 四、优化实施路线图

| 阶段 | 周期 | 交付物 | 验收标准 | 闭环问题 |
|------|------|--------|----------|----------|
| **R1 运行时缺陷与协议** | 第 1 周 | drift sensor 修复 + 日志 SSE 规范化（或前端切 /progress） | 漂移监控日志无 encode 错误且产出基线/告警；日志流为标准 SSE 或结构化进度可渲染 | Q9/Q10 |
| **R2 仓储与组合根重构** | 第 2–3 周 | store 聚合拆分；main 循环下沉；util 收敛 | `go build`/`go vet` 通过；单文件 ≤400 行、main ≤250 行；现有测试全绿 | Q16/Q17/Q22 |
| **R3 分层收敛** | 第 3–4 周 | gateway handler 迁移；logic 去 gateway 依赖；双 Store 合并 | logic 包不再 import gateway；网关契约测试通过；全量冒烟通过 | Q18 |
| **R4 前端组件化与类型** | 第 4–5 周 | ListPage/StatCards/FormModal、useFormModal、types 泛型化、路由守卫/404、token 补全 | vue-tsc 0 error；views 平均行数 -40%；grep 无 `.toolbar` scoped、无裸 JSON.parse | Q12/Q13/Q14/Q15/Q20 |
| **R5 测试与可观测** | 第 5–6 周 | vitest 套件、审计 IP 采集、drift metrics | `npm test` 通过且 composable 覆盖 ≥80%；审计含 IP；漂移指标上 Prometheus | Q11/Q19 |
| **R6 微服务化与 gRPC 落地** | 第 6–8 周 | buf 生成代码；BFF 进程内 gRPC 化；按域独立部署（Helm） | proto breaking 检测入 CI；契约测试通过；灰度切流行为等价 | 承接拆分方案 P1–P4 |

**里程碑验收（R6 末）**：全部 18 个页面业务 100% 可用；Lighthouse 性能/可访问性 ≥90（具备 Chrome 环境时实测）；跨浏览器（Chrome/Firefox/Safari/Edge）冒烟通过；问题台账 Q1–Q22 全部闭环并复核。

**风险与对策**：重构期以"接口先拆、实现后迁"保证任意中间态可编译；每阶段独立 commit/push；契约测试守护 REST 兼容；性能回归以冒烟 + 构建产物体积监控兜底。
