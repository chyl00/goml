# 代码架构调整方案（0.2.0 → 0.3.0）

> 状态：清单扫描完成，公共模块抽离已落地（本提交），迁移路线与治理规范见下文。
>
> **现行运行架构提示（2026-12-28）**：本文记录的是 0.2.0→0.3.0 时期的代码分层与公共模块治理（逻辑单体阶段），仍作为 `internal/` 分层规范参考；当前生产形态已演进为 **BFF（:8088）+ 7 个领域服务 + gateway + worker** 的单仓库多角色微服务（每个角色独立 `services/<role>/Dockerfile` 与独立镜像，Docker Compose 编排）。角色边界、路由归属、端口、部署与 CI 流程请以 [微服务拆分与数据归属方案](./microservice-split.md) 第 9 节、[README](../README.md) 和 [运维命令手册](./platform-runbook.md) 为准。

## 一、重复代码清单与分布统计（扫描结果）

| # | 重复模式 | 重复次数 | 分布 | 处置 |
|---|----------|---------|------|------|
| D1 | 列表分页校验 `if limit<=0 \|\| limit>Max { limit=Default }` | 9 | store/task(2) training(1) inference(2) governance(3) pipeline(1) | ✅ 已抽离 `util.NormalizeListLimit` |
| D2 | JSONB 序列化 `mustJSON(v, fallback)` | 13 | store/inference(11) governance(2) | ✅ 已抽离 `util.MarshalJSON` |
| D3 | 请求 ID 生成 `fmt.Sprintf("req-%d-%04d", UnixNano, rand)` | 1+ | gateway + logic/test 散落 | ✅ 已抽离 `util.NewRequestID` |
| D4 | logic 哨兵错误 → HTTP 错误码映射 switch | 41 调用点/2 份实现 | handler/taskhandler + traininghandler 结构相同（errors.Is 链） | ✅ 已抽离 `handler.WriteLogicError` |
| D5 | `strconv.Itoa(status)` 指标标签 | 15 | metrics/gateway/k8s 多文件 | 保留（标准库惯用法，抽离无收益） |
| D6 | 资源配额检查（quota check） | 2 | logic/tasklogic + traininglogic 结构相同 | ⏳ 后续（涉及 store 接口签名，迁移风险中等） |

## 二、公共模块分层体系（参考大厂 Go 分层规范）

```
services/        服务组装层（每个角色独立目录：main.go 仅参数解析；grpcserver/ 注册 gRPC 实现）—— 不含业务逻辑
cmd/openapi-gen/ 开发工具（OpenAPI 生成，不作为服务进程部署）
internal/
  config/       配置（唯一读 viper 的包）
  constants/    常量（APIPrefix 等）
  errcode/      错误码枚举 + HTTP 映射（唯一错误出口）
  types/        HTTP 契约（请求/响应 DTO，无逻辑）
  model/        领域模型（Task/TrainingJob/InferenceService/Project/Dashboard/Favorite，无 IO）
  store/        仓储层（唯一写 SQL 的地方，返回 model.*；按资源分文件：task/training/inference/governance/pipeline/project）
  logic/        业务逻辑（编排 store + 校验，返回哨兵错误；含 playground/quickstart/templategallery/batch/costestimate/modelcompare/dashboard/webhooktemplate/favorite/projectlogic）
  handler/      HTTP 适配（参数绑定 → logic → errcode 写响应；routes.go 集中注册 + RoleTable RBAC）
  gateway/      推理网关（独立鉴权体系，不依赖 logic 层）
  k8s/          K8s 控制器（CRD 类型 + reconcile；含 namespace.go 多租户 namespace provision）
  scheduler/    调度对账（事件驱动 + 定时兜底）
  auth/ ratelimit/ metrics/ tracing/ migration/ mlflow/ provider/
  webhook/ eventbus/ queue/ cache/ limiter/ redisx/ svc/ cron/
  util/         ★ 新增：公共工具（无业务耦合，仅标准库）
docs/           OpenAPI 契约 + 本方案
helm/ deployments/   交付物
```

### 依赖方向（单向，禁止反向/循环）

```
services/<role> → bootstrap → handler → logic → store → model
services/<role>/grpcserver → gen/<role>/v1 + logic + svc（bootstrap 负责装配并启动 gRPC server）
              ↘ gateway → provider/store（网关独立鉴权，不经 logic）
k8s/scheduler → store + model（控制器层直连仓储）
util ← 任意层（叶子包，零依赖业务包）
errcode ← handler/logic（错误出口）
config ← 任意层（读配置）
```

**边界铁律**：
- `util` 只依赖标准库（本次抽离验证：util 被 store/gateway/handler 引用，无反向依赖）
- `handler` 不写 SQL、不含业务判断；`logic` 不 import `net/http`
- `store` 只返回 `model.*` 与哨兵错误；`model` 不 import 任何 `internal/*`
- `gateway` 与 `logic` 互不依赖（网关用独立 API Key 鉴权体系）

## 三、本次抽离落地清单

| 模块 | 文件 | 内容 | 迁移点 |
|------|------|------|--------|
| `internal/util` | list.go / json.go / id.go | 分页归一化 / JSON 序列化 / 请求 ID | store 9 处分页 + 13 处 mustJSON + gateway reqID |
| `handler.WriteLogicError` | errorx.go | logic 错误统一映射（source 参数区分日志上下文） | 41 调用点，删除 2 份重复实现 |

抽离后验证：`gofmt` 零 diff、`go build`、`go vet`、`go test -race` 全绿。

## 四、迁移改造路线图（平滑、不影响现有功能）

| 阶段 | 内容 | 风险 | 验证 |
|------|------|------|------|
| P0（已完成） | util 包 + WriteLogicError + store/handler/gateway 调用点替换 | 低（纯等价替换） | build/vet/test -race 全绿 |
| P1（待做） | D6 配额检查统一：store 层加 `QuotaUsage(submitter)` 接口，tasklogic/traininglogic 共用 | 中（接口签名变更） | store 单测 + logic 集成测试 |
| P2（待做） | `internal/web` 抽离 HTTP 公共件（ParseJSON/WriteOK 外壳/限流头解析），handler 统一入口 | 低 | handler 测试回归 |
| P3（待做） | k8s 控制器公共件：Pod 模板构造（worker/deployment 公共字段） | 中 | k8s fake client 测试 |
| P4（待做） | `deployments/` 与 `helm/templates/` 命名对齐（Chart 0.3.0） | 低 | helm template 渲染验证 |

**迁移原则**：每阶段独立 commit、独立验证；旧调用点全部替换后才删除旧实现；禁止跨阶段混改。

## 五、架构治理规范（防重复回归）

1. **复用审核（PR 门禁）**：新增工具函数前先检索 `internal/util` 与同层既有实现；PR 描述需声明"是否引入新的重复模式"
2. **分层铁律 CI 检查**（可后续加 golangci-lint 规则）：
   - `model` 包不得 import `internal/*`（除 constants/errcode）
   - `store` 包不得 import `handler/logic/gateway`
   - `logic` 包不得 import `net/http`
3. **util 准入标准**：≥3 处真实调用、仅标准库依赖、无业务类型引用；不满足则留在原包
4. **错误出口唯一**：业务错误一律经 `errcode` + logic 哨兵错误，handler 只调 `WriteLogicError`，禁止散落 switch
5. **版本规则**：公共模块（util/errcode/types）变更走 semver minor；Chart 版本与功能里程碑同步（CHANGELOG.md 登记）
6. **每季度架构盘点**：按本方案第二节分层图核对依赖方向，清理违规引用

## 六、0.4.0+ 新增模块（多租户 + 用户体验增强）

### 多租户命名空间隔离（0.4.0）

```
model.Project ──> store/project.go ──> logic/projectlogic.go ──> handler/projecthandler.go
                                       └──> k8s/namespace.go（EnsureNamespace + ResourceQuota）
```

- 创建项目时自动 provision K8s namespace + ResourceQuota（CPU/GPU 配额），删除项目级联清理
- API Key / Usage 查询强制 project 过滤（空 project 返回空，不泄露全表）

### 用户体验增强（0.5.0，12 项）

| 功能 | logic 文件 | 数据源 |
|---|---|---|
| F1 Playground | playgroundlogic.go | gateway.PlaygroundCall（不部署服务直连 provider） |
| F2 Quick Start | quickstartlogic.go | 静态步骤定义（3 步上手） |
| F3 进度流 | tasklogic.go StreamProgress | task_event 表增量推送（结构化 SSE） |
| F4 模板画廊 | templategallerylogic.go | 静态预置模板（llm/vision/training/data/batch） |
| F5 批量推理 | batchinferencelogic.go | batch_inference 表（异步处理 + 单次配额扣减） |
| F6 成本预估 | costestimatelogic.go | GPU 时长 × 单价（纯计算，无 IO） |
| F7 版本对比 | modellogic.go | model_version_eval 评测表并排 |
| F8 预算告警 | —（Helm PrometheusRule） | budget.enabled + warningRatio 配置 |
| F9 仪表盘 | dashboardlogic.go | dashboard 表（JSONB 配置，多租户 userId 隔离） |
| F10 Key 作用域 | —（store 层校验） | api_key.allowedModels/allowedProjects |
| F11 Webhook 模板 | webhooktemplatelogic.go | webhook_template 表（预置 + 自定义） |
| F12 收藏 | favoritelogic.go | favorite 表（userId 多租户隔离） |

**分层约束**：新增 logic 文件均遵循 `logic → store → model` 单向依赖；F5 批量推理经 gateway
复用 Playground 路由（不绕过网关鉴权）；F9/F12 按 userId 过滤实现多租户数据隔离。
