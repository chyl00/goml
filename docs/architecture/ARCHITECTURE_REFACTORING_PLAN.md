# Mini ML Platform 代码架构调整方案

> 版本：v1.0（2026-12-27）  
> 范围：Go 后端 `internal/` + Vue 3 前端 `web/src/`，仓库路径 `/home/<deploy-user>/goproject/src/base`（WSL Ubuntu）  
> 关联文档：[重复代码扫描基线](./duplicate-scan-baseline.md)、[改造后扫描报告](./duplicate-scan-after.md)、[公共模块使用规范与治理流程](./SHARED_MODULE_GUIDELINES.md)、[公共模块变更记录](./SHARED_MODULE_CHANGELOG.md)

## 1. 改造目标与结果摘要

本次改造不改变任何对外 API、数据库结构、认证授权语义与页面行为，只做三件事：

1. 用可重复执行的脚本量化重复代码与分层依赖，建立改造前基线；
2. 按 Go + Vue 3 技术栈建立“应用层 / 页面层 / 公共层 / 后端领域与映射层”的公共模块边界，抽离高复用价值逻辑；
3. 把架构约束固化为 `make arch-check` 与 CI 门禁，避免架构回退。

### 1.1 关键指标

| 指标 | 改造前 | 改造后 | 说明 |
|---|---:|---:|---|
| web 非测试源文件 | 48 | 54 | 新增公共模块与弹窗包装 |
| go 非测试源文件 | 125 | 127 | 新增 `mapping/inference.go`、`logic/training_defaults.go` |
| web ≥14 行重复块 | 1 组（14 行） | **0 组** | TasksView/TrainingView SSE 日志状态机已抽为 `useLogStream` |
| go ≥14 行重复块 | 3 组 | 1 组 | 仅剩 `model/inference.go ↔ types/types.go` 23 行 DTO 边界（登记容忍） |
| `inference` CRD Spec 转换 | 5 处（2 个实现 + 3 处调用） | **0 处**（收敛为 1 个映射函数） | `internal/mapping.InferenceCRDSpec` |
| 状态色映射定义 | 6 处 | **0 处** | `shared/constants/status.ts` + `StatusTag.vue` |
| 独立 `modalOpen` 状态 | 11 处 | 1 处 | 仅 `useFormModal.ts` 内部持有 |
| `Object.assign` 表单重置 | 11 处 | **0 处** | `useFormModal` 默认值工厂 |
| `@click="reload"` 模板刷新 | 9 处 | **0 处** | `ListPage` 统一刷新/重试 |
| scoped `.toolbar` 样式 | 15 处 | 1 处 | 仅 `ListPage.vue` |
| `instanceof ApiError ? e.message` fallback | 21 处 | 2 处 | 仅 `useCrud.ts` 与 `error.ts` 内部 |
| `a-modal` 原生弹窗 | 16 处 | 7 处 | 通用表单弹窗走 `FormModal.vue`，业务型弹窗保留 |
| `errcode.WriteError` | 134 处 | 131 处 | 新增 `writeUserCreateError` 统一创建用户错误映射 |

### 1.2 验证结论

| 验证项 | 结果 |
|---|---|
| `gofmt -l` / `go build ./...` / `go vet ./internal/...` | 通过 |
| `go test -race ./internal/...` | 全部通过（含 `internal/mapping`、`internal/handler`、`internal/logic`、`internal/k8s` 新/改测试） |
| `go test ./tests/...` | 通过 |
| `vue-tsc -b` | 通过 |
| `vitest run` | 11 个测试文件、37 个用例通过（含新增 `format.test.ts`） |
| `vite build` | 成功（仅既有 chunk 体积警告） |
| `python3 scripts/architecture/check_architecture.py --verbose` | 通过：web 8 层无违规；Go 包依赖方向无违规 |
| `duplicate_scan.py --area all --min-lines 14 --fail-above 2` | 通过（当前 ≥14 行重复块共 1 组，阈值容忍 2） |

---

## 2. 重复代码扫描方法与分布清单

### 2.1 扫描工具

脚本：`scripts/architecture/duplicate_scan.py`（纯 Python 标准库，无第三方依赖）。

- 扫描范围：`web/src/**/*.{ts,vue}`、`internal/**/*.go`，跳过 `node_modules`、`dist`、`vendor`、测试文件与构建目录。
- 重复块算法：去除空行、注释、低信息行与多余空白后，使用 `difflib.SequenceMatcher` 查找跨文件连续相同行块（默认最短 6 行并可配置 `--min-lines`），合并相邻块。
- 高频模式：对已知重复模式做正则计数，覆盖前端 9 类、后端 5 类。
- 输出与门禁：`--json`、`--output <md>`、`--fail-above N`；CI 与 `make arch-check` 使用 `--min-lines 14 --fail-above 2`。

改造前报告：`docs/architecture/duplicate-scan-baseline.md`（以 `--min-lines 6` 生成，含 6–13 行候选块）；改造后报告：`docs/architecture/duplicate-scan-after.md`（按门禁口径 `--min-lines 14` 生成）；高频模式计数同口径比较。

### 2.2 改造前重复块分布（按业务含义归类）

基线报告输出 web 与 Go 各 25 组（按重复行数降序）：

| 类别 | 基线命中示例 | 行数 | 处理结果 |
|---|---|---:|---|
| SSE 日志状态机 | `TasksView.vue:23` ↔ `TrainingView.vue:31` | 14 | 抽为 `shared/composables/useLogStream.ts`，两页复用 |
| 认证页样式/结构 | Login ↔ Register / ForgotPassword，Forbidden ↔ NotFound | 14/12 | 样式收敛到 `styles/global.css`（`.auth-links`、`.error-page` 等） |
| 列表页弹窗骨架 | ApiKeys/ExperimentData/Exports/Inference/ModelVersions/Projects/Repos/Workspaces 互相重复（7 行，多对） | 7 | `ListPage.vue` + `FormModal.vue` + `useFormModal` 统一 |
| 后台管理页头样式 | `RolesView.vue:112` ↔ `UsersView.vue:143` | 9 | 去 scoped 重复，收敛到全局 `.page-title/.page-sub/.toolbar` |
| 非列表异步加载 | `DashboardView.vue:41` ↔ `QuickstartView.vue:18` | 8 | 抽为 `useAsyncData` |
| 推理 CRD Spec 映射 | `inferencelogic.go:73` ↔ `worker.go:963` | 14 | 抽为 `internal/mapping/inference.go` |
| 训练/流水线默认值 | `pipelinelogic.go:57` ↔ `traininglogic.go:77` | 10 | 抽为 `internal/logic/training_defaults.go` |
| 创建用户错误映射 | `authhandler.go:102` ↔ `userhandler.go:44` | 9 | 抽为 `handler/errorx.go:writeUserCreateError` |
| 模型/协议 DTO 字段重复 | `model/inference.go` ↔ `types/types.go`（多段） | 23/14/11 | 有意保留的领域模型/协议 DTO 边界，登记为例外 |
| 包声明与 import 样板 | `handler/*.go:1`、`store/*.go:3` 系列 | 9–11 | 扫描器对文件头样板的误报，不视为业务重复 |
| store 分页/过滤片段 | `store/inference.go:119` ↔ `store/training.go:88` | 10 | 真实重复，列入第 4 阶段候选（见第 7 节） |

### 2.3 高频模式改造前后对比

| 模式 | 改造前 | 改造后 | 分布（改造后） |
|---|---:|---:|---|
| 状态色映射定义 | 6 | 0 | — |
| 独立 `modalOpen` | 11 | 1 | `useFormModal.ts` |
| `openModal` / 表单重置 | 10 | 3 | `ApiKeysView`、`ReposView`、`TrainingView`（业务差异较大的定制弹窗，合理保留） |
| `Object.assign` 表单重置 | 11 | 0 | — |
| 模板刷新 `@click="reload"` | 9 | 0 | — |
| scoped `.toolbar` | 15 | 1 | `ListPage.vue` |
| ApiError 错误 fallback | 21 | 2 | `useCrud.ts`、`error.ts` |
| `a-modal` | 16 | 7 | `IdeView`(2)、`UsersView`(2)、`FormModal`(1)、`TasksView`(1)、`TrainingView`(1) |
| `a-table row-key="id"` | 16 | 16 | 含各页透传给 `ListPage` 的显式属性与原生表格；低优先级 |
| `errcode.WriteError` | 134 | 131 | handler 统一错误码写出 |
| `WriteLogicError` | 86 | 86 | handler 错误包装 |
| `decodeJSONBody` | 10 | 10 | 请求体解析助手 |
| `NormalizeListLimit` | 28 | 28 | 列表分页上限归一化 |
| inference CRD spec 转换 | 5 | 0 | — |

---

## 3. 公共模块分层体系

### 3.1 前端目录结构（改造后）

```text
web/src/
├── main.ts / App.vue             # 应用入口（app 层）
├── router/                       # 路由与守卫
├── layouts/                      # 应用壳：MainLayout、NotificationBell 等
├── views/                        # 页面层：仅承载页面状态、业务编排与视图
│   ├── auth/                     # 登录/注册/找回密码/403/404
│   └── admin/                    # 用户、角色管理
├── stores/                       # 全局状态（Pinia）
├── styles/                       # 全局样式变量与公共类（global.css）
└── shared/                       # 公共层（禁止反向依赖应用层）
    ├── api/                      # HTTP 客户端、统一错误模型、接口契约
    ├── auth/                     # 权限模型与菜单配置
    ├── components/               # 通用展示/交互组件（无业务数据源耦合）
    ├── composables/              # 可复用状态机与交互逻辑
    ├── constants/                # 跨页面枚举、状态色、终态集合
    ├── types/                    # 共享类型定义
    └── utils/                    # 纯函数工具
```

原 `web/src/{api,components,composables,utils,types}` 已整体迁入 `web/src/shared/`；`utils/permission.ts` 归位到 `shared/auth/permission.ts`；`NotificationBell.vue` 因直接调用审计接口并表达应用壳业务，从 `shared/components` 移至 `layouts/NotificationBell.vue`。

### 3.2 前端各层职责与依赖方向

| 层 | 职责边界 | 核心能力 | 允许依赖（除同层外） |
|---|---|---|---|
| `app` | 装配入口、全局插件、根组件 | 启动、挂载 router/store | 全部 shared、stores、router、views、layouts |
| `router` | 路由表、访问守卫 | 页面注册、权限跳转 | 全部 shared、stores、views、layouts |
| `layouts` | 应用框架与壳层业务组件 | 侧栏、顶栏、通知、页面容器使用方 | 全部 shared、stores、router |
| `views` | 单页业务状态与交互编排 | 数据展示、业务弹窗、调用 composable/store | 全部 shared、stores |
| `stores` | 跨页面全局状态与登录态 | 会话、全局配置 | shared/api、types、utils、constants、auth |
| `shared/components` | 可复用 UI 组件 | `ListPage`、`FormModal`、`StatusTag`、`StatCards`、`PageContainer`、`Breadcrumb` | constants、utils、types、composables、api、auth |
| `shared/composables` | 可复用状态机与交互逻辑 | `useCrud`、`useAutoRefresh`、`useFormModal`、`useAsyncData`、`useLogStream`、`useSSEStream` | api、types、utils、constants |
| `shared/api` | HTTP 传输与接口契约 | `apiGet/apiPost/...`、ApiError、SSE 封装 | types、utils |
| `shared/auth` | 权限判定与菜单模型 | `hasPermission`、`MENU` | types、utils |
| `shared/utils` / `constants` | 纯函数与常量映射 | 错误提取、格式化、ID、JSON、状态色/终态 | types |
| `shared/types` | 共享类型 | 领域/接口 DTO | 无内部依赖 |

依赖总方向：`app/router/layouts/views → stores → shared/components → shared/composables → shared/api/auth/utils/constants → shared/types`。禁止 shared 反向导入 `views/stores/layouts/router`，也禁止跨层循环。

### 3.3 后端目录与包依赖

```text
internal/
├── handler/        # HTTP 传输层：参数校验、调用 logic、错误码写出
├── logic/          # 业务编排层：任务、训练、流水线、推理、治理等
├── mapping/        # 领域模型 ↔ K8s/外部协议映射（纯函数，可单测）
├── worker/         # 异步 worker / 控制器协调
├── store/          # PostgreSQL 持久化
├── model/          # 领域模型
├── types/          # 协议/接口 DTO 与响应包络
├── k8s/            # K8s 客户端封装
├── svc/            # 服务装配上下文
├── errcode/        # 业务错误码
├── util/           # 通用工具
└── ...             # config/auth/cache/queue/scheduler/gateway 等基础设施包
```

依赖方向：`handler → logic → store/model/mapping/k8s/...`；`worker → logic/store/mapping/k8s`；`store → model/config/util/errcode/eventbus`；`model → constants/errcode/util/types`；`mapping → model/k8s/types/constants/util`；基础包不反向依赖 `handler/logic/worker`。

**已登记例外（脚本 `GO_ALLOWED` 注释可查）**：

| 例外 | 原因 | 收敛方向 |
|---|---|---|
| `types → mlflow` | 现有 DTO 复用 mlflow 类型 | 定义平台自有 `RunInfo` 或在 types 内拆分边界 |
| `errcode → types` | 响应包络类型复用 | 将包络结构下沉或由 errcode 自带轻量结构 |
| `store → eventbus/types` | 事件发布与模板类型复用 | 定义 store 侧事件接口，再由上层适配 |
| `handler → gateway/ratelimit/swagger` 等 | 现有网关限流与文档注册耦合在 handler | 后续引入 handler 中间件适配层 |
| `model ↔ types` DTO 字段重复 | 领域模型与对外协议解耦的有意边界 | 保留边界；可评估生成或显式转换器 |

---

## 4. 已抽离公共模块清单

### 4.1 前端公共模块

| 文件 | 类型 | 职责与契约 | 迁移/消费方 |
|---|---|---|---|
| `shared/constants/status.ts` | constant + pure fn | `STATUS_COLORS`、`statusColor()`、`TERMINAL_PHASES`、`isTerminalPhase()` | `StatusTag.vue`、Dashboard/Tasks/Training/Pipelines/Exports/Inference 等视图 |
| `shared/utils/error.ts` | util | `getErrorMessage(err, fallback?)`：优先提取数值 `code + message`，不反向依赖 `api/client` | 各视图、`useCrud`、hooks |
| `shared/utils/format.ts` | util | `joinList(value, sep?)`、`formatJsonCell(value, fallback?)` | 列表/详情单元格展示 |
| `shared/composables/useFormModal.ts` | composable | 默认值工厂 + `open(patch?)` / `close()` / `submitting` / `submit()`；支持 `closeOnSuccess:false`、`notifyOk` | 所有列表编辑弹窗与自定义弹窗 |
| `shared/composables/useAsyncData.ts` | composable | 非列表页面异步状态机：`data/loading/error/reload`，支持 `{notify:false}` | Dashboard、Gateway、Quickstart、Repos |
| `shared/composables/useLogStream.ts` | composable | SSE 日志流状态机：`logs/loading/error/open` + `start/close/retry`，统一管理连接关闭与重试 | TasksView、TrainingView |
| `shared/components/ListPage.vue` | component | 列表页面骨架：标题/工具栏/错误重试条/表格默认列插槽/空态/分页；默认 `rowKey='id'`、`inheritAttrs:false` | 11 个列表/管理页 |
| `shared/components/FormModal.vue` | component | 统一样式与提交 loading 的表单弹窗包装 | 通用增改弹窗 |
| `shared/components/StatusTag.vue` | component | `phase?` / `label?` → 统一颜色与中文标签 | Dashboard、Tasks、Training、Inference 等 |
| `styles/global.css` | style | 新增 `.toolbar`、`.toolbar-spread`、`.page-title`、`.page-sub`、`.auth-links`、`.auth-links-center`、`.error-page` | 页面与应用壳复用 |

### 4.2 后端公共模块

| 文件 | 职责与契约 | 替换的重复实现 |
|---|---|---|
| `internal/mapping/inference.go` + `inference_test.go` | `InferenceCRDSpec(s *model.InferenceService) *k8s.InferenceServiceSpec`，纯函数映射 | `inferencelogic.crdSpec`、`worker.inferenceCRDSpec`、`governance_logic` 调用 |
| `internal/logic/training_defaults.go` + `training_defaults_test.go` | `defaultTrainingImageFor`、`defaultTrainingExperimentName`、`resolveTrainingTimeout(int32)`、`resolveTrainingBackoff(int32)` | 训练 `Submit` 与流水线 `Submit` 各自硬编码默认值 |
| `internal/handler/errorx.go` + `errorx_test.go` | `writeUserCreateError` 统一处理创建用户冲突/校验错误映射 | `authhandler.go` 与 `userhandler.go` 重复错误映射 |

### 4.3 抽离边界原则

- **抽状态机与默认值，不抽一次性视图结构**：SSE 日志、表单打开/重置/提交、默认镜像/超时/重试次数具有稳定协议与多处消费，值得抽离；`ApiKeysView`、`ReposView`、`TrainingView` 的定制弹窗差异大，保留页面层。
- **公共模块不依赖业务单例**：`shared/utils` 不导入 `shared/api/client`；`shared/composables` 不导入 stores/router/views；`StatusTag` 只接收 props，不自行拉取数据。
- **保留必要边界**：`model` 与 `types` 的 DTO 字段重叠属于领域模型与协议解耦成本，不强行合并；`errcode.WriteError` 与 `WriteLogicError` 属于统一错误协议，仅对特殊映射（创建用户）做 helper。

---

## 5. 目录、导入导出与版本管理规范

### 5.1 导入导出规范

1. 跨层导入统一使用路径别名 `@/shared/<module>/<file>`、`@/views/...`、`@/stores/...`，禁止 `../../` 跨层相对路径。
2. 仅类型依赖使用 `import type`；禁止运行时导入仅用于类型。
3. TS 工具函数与 composable 使用具名导出，禁止 default export；Vue SFC 保持 `<script setup>`。
4. 不在 barrel `index.ts` 中无差别重导出全部公共模块（`shared/types/index.ts` 作为共享类型入口保留）；避免打包摇树失效与循环依赖隐蔽化。
5. 禁止 `views` 之间互相导入页面组件；公共页面片段下沉 `shared/components` 或由路由级复用。
6. 禁止 `shared` 导入 `views/stores/layouts/router` 或应用专属配置。

### 5.2 命名与测试规范

| 类型 | 命名 | 示例 | 测试要求 |
|---|---|---|---|
| Composable | `useXxx.ts` | `useFormModal.ts` | 同目录 `useXxx.test.ts`，覆盖成功/失败/关闭/重试等状态迁移 |
| 通用组件 | `PascalCase.vue` | `ListPage.vue` | 至少通过 `vue-tsc` 与构建；交互复杂组件补组件测试 |
| 纯函数 | `camelCase.ts` | `error.ts` / `format.ts` | 同目录 `*.test.ts` |
| 常量映射 | `camelCase.ts` | `status.ts` | 覆盖状态到色/终态的映射与边界 |
| 后端映射 | 领域名文件 | `mapping/inference.go` | 表驱动单测，覆盖默认值与边界字段 |
| 后端默认值/helper | 主题文件 | `logic/training_defaults.go` | 单测覆盖空值与显式值优先级 |

### 5.3 版本管理规则

- 内部公共模块随主仓库演进，不做独立 npm/Go module 发包；版本通过 `docs/architecture/SHARED_MODULE_CHANGELOG.md` 与 Git 历史追踪。
- 语义约定：新增可选项/新导出为 MINOR；不改变签名的缺陷修复为 PATCH；删除/重命名导出、修改必填 props、修改默认值语义为 MAJOR，必须附迁移说明与调用方全量改造。
- 破坏性变更步骤：新增替代 API → 保留旧 API 并标注 `@deprecated`（至少一个迭代周期）→ 全量迁移并 grep 确认零调用 → 删除旧 API → 更新 CHANGELOG。
- 禁止静默改变默认行为（如默认分页大小、默认 `rowKey`、默认镜像/超时）；变更必须同步测试与 CHANGELOG。

---

## 6. 架构门禁与例外管理

- `scripts/architecture/check_architecture.py`：解析 web 相对/别名导入与 Go `base/internal/*` 导入，校验白名单依赖矩阵与前端分层循环依赖；白名单外失败退出非 0。
- `scripts/architecture/duplicate_scan.py`：`--min-lines 14 --fail-above 2` 作为 CI 阈值。允许 1 组 `model ↔ types` 23 行 DTO 边界（`fail-above 2` 容忍 1 组，第 2 组即失败）。
- `Makefile`：新增 `arch-check` 目标；`test-unit` 纳入 `internal/mapping`、`internal/handler`、`internal/logic`、`internal/k8s`。
- `.github/workflows/ci.yml`：`backend-lint` 步骤运行架构与重复门禁；测试步骤同步纳入新增包。
- 例外登记：新增白名单例外必须在 `check_architecture.py` 的 `GO_ALLOWED`/`WEB_ALLOWED` 旁注释原因、负责人、退出条件，并同步更新本文第 3.3 节表格；每季度复核一次。

---

## 7. 迁移路线图与后续待办

### 7.1 已完成阶段

| 阶段 | 内容 | 验收 | 状态 |
|---|---|---|---|
| P0 基线 | 写扫描器、记录改造前重复清单与模式计数 | `duplicate-scan-baseline.md` | 完成 |
| P1 目录与低风险工具 | 目录迁入 `shared/`、统一状态色/错误提取/格式化/全局样式类 | `vue-tsc` + 单测 + 构建通过；依赖门禁通过 | 完成 |
| P2 前端状态机与列表壳 | `useFormModal` 重写、`useAsyncData`、`useLogStream`、`ListPage`、`FormModal`、`StatusTag`；迁移 12+ 视图 | 10 测试文件 35+ 用例通过；≥14 行 web 重复块归零 | 完成 |
| P3 后端公共映射与默认值 | `mapping/inference.go`、`logic/training_defaults.go`、`handler/errorx.go` 及单测 | `go build/vet/test -race` 全绿；CRD 映射 0 重复 | 完成 |
| P4 门禁固化 | `make arch-check` + CI 接入 + 改造后扫描报告刷新 | 门禁在本地与 CI 命令通过 | 完成 |

### 7.2 后续迁移候选（按优先级，均不影响当前功能）

| 优先级 | 候选 | 位置 | 目标与验收 | 风险控制 |
|---|---|---|---|---|
| P1 | 列表分页/过滤 SQL 重复 | `internal/store/inference.go`、`training.go`、`project.go` 等 | 抽 `store/pagination.go` 统一 `NormalizeListLimit` + LIMIT/OFFSET/条件拼接；保持 SQL 结果一致，单测 + API 回归 | 先补 store 测试，逐步替换，不改表结构 |
| P1 | handler 错误响应样板 | 131 处 `errcode.WriteError` / 86 处 `WriteLogicError` | 抽统一 `response`/`errorx` 包络写出函数，消除 `errcode → types` 例外 | 保持响应 JSON 与错误码完全一致，按 handler 分批迁移 |
| P1 | 原生 `a-modal` 迁移 | `IdeView.vue`(2)、`UsersView.vue`(2)、`TasksView`/`TrainingView`(1 each) | 通用表单弹窗改用 `FormModal`；终端/日志预览保留定制弹窗并统一样式 | 页面行为回归 + 构建 |
| P2 | 侧栏菜单桌面/移动模板重复 | `layouts/MainLayout.vue` | 抽 `SidebarMenu.vue` 或递归菜单组件，单一数据源渲染两套布局 | 视觉/路由高亮回归 |
| P2 | 日志弹窗模板近似 | `TasksView.vue`、`TrainingView.vue` | 若出现第三处消费方，抽 `LogStreamModal.vue` 包装 `useLogStream` | 当前仅两处且标题/操作略异，暂不强抽 |
| P2 | `row-key="id"` 透传清理 | 11 个 ListPage 调用 | 依赖 `ListPage` 默认 `rowKey='id'`，移除冗余属性；原生表格保留 | 低风险，模板快照/构建 |
| P3 | DTO 重复与例外收敛 | `model/inference.go`、`types/types.go`、`types→mlflow`、`store→eventbus` | 评估显式转换器/共享子结构或 ACL 接口，逐步清退白名单例外 | 大改动前先写 ADR 与兼容转换测试 |

### 7.3 平滑迁移约束（后续同样适用）

1. 先加公共模块与测试，再按视图/包逐个替换，单个 PR 不同时做行为变更与大规模搬移。
2. 不改对外 API 路径/请求响应字段、数据库 schema、权限判定；需要变更时单独评审并更新接口文档。
3. 每批迁移必须通过：后端 `gofmt -l`、`go build ./...`、`go vet ./internal/...`、`go test -race ./internal/...`、`go test ./tests/...`；前端 `vue-tsc -b`、`vitest run`、`vite build`；架构 `make arch-check`。
4. 回滚以文件/阶段为单位，不跨阶段混滚；公共模块被外部引用前保留兼容导出或同步改完全部调用方。

---

## 8. 本次改造文件索引

- 扫描与门禁：`scripts/architecture/duplicate_scan.py`、`scripts/architecture/check_architecture.py`、`Makefile`、`.github/workflows/ci.yml`
- 报告：`docs/architecture/duplicate-scan-baseline.md`、`docs/architecture/duplicate-scan-after.md`
- 前端公共模块：`web/src/shared/{api,auth,components,composables,constants,types,utils}/`、`web/src/shared/README.md`
- 后端公共模块：`internal/mapping/inference.go`、`internal/mapping/inference_test.go`、`internal/logic/training_defaults.go`、`internal/logic/training_defaults_test.go`、`internal/handler/errorx.go`、`internal/handler/errorx_test.go`
- 文档：`docs/architecture/ARCHITECTURE_REFACTORING_PLAN.md`、`docs/architecture/SHARED_MODULE_GUIDELINES.md`、`docs/architecture/SHARED_MODULE_CHANGELOG.md`