# Changelog

## [Unreleased] — 2026-12-31 文档与工程产物清理：移除重复/过时内容并对齐代码与文档

### 删除的过时/中间产物
- 删除重复且过时的 Helm Chart 副本 `deployments/helm/`（根目录 `helm/` 为唯一 Chart），`Makefile` 的 `helm-template` 目标改指向 `helm/`。
- 删除已废弃的 `web/e2e/` 旧 Playwright JS 套件（依赖已移除的默认账号与旧表单字段）；保留并统一使用 `web/e2e-ui/`，`web/package.json` 补齐 `test:e2e` 脚本，`.gitignore` 同步 Playwright 报告/结果目录。
- 移除误入库的 5 个 `.pyc` 字节码文件并清理本地 `__pycache__/` 缓存。

### 文档刷新
- `README.md` 重构为当前产品形态：核心 5 分钟主路径 vs 扩展模块、通用任务 vs 训练作业边界、当前架构/端口/配置/验证命令/文档索引，移除阶段化历史叙述与重复 API 细节。
- 重写 `docs/integration.md`：补充通用任务新字段与校验约束、资源 requests+limits 语义、Cron TaskSpec 新字段、当前权限数（46）、迁移/表数（54/44）、Redis 键与 19 面板监控；移除已不存在的队列/Sensors 接口与旧手工灌 SQL 列表，修正无免鉴权模式、arraySize 上限 1000、无默认账号口令等描述。
- 同步更新 `docs/manual.md`、`docs/microservice-split.md`、`docs/ide-workspace.md`、`docs/troubleshooting.md`、`docs/platform-runbook.md`、`docs/module-convergence.md`、`web/README.md`、`docs/architecture.svg` 中的计数、链接、Helm 路径与测试说明；修正手册中失效的绝对链接与旧登录示例。

### 代码一致性
- `TaskLogic.CreateCron` 对 `TaskSpec` 复用与 `Submit` 相同的 `name` / `workingDir` / `env` / `entrypoint` / `command` 校验（新增共享 helper 与单测）。
- Swagger 目录中的任务摘要统一为「通用任务（任意容器镜像）」并重新生成 `docs/openapi.yaml`。

## [Unreleased] — 2026-12-31 通用任务去训练化：任意容器任务入口与运行时参数补齐

### 后端运行参数
- 新增迁移 `054_task_general_runtime.sql`：`task` 表新增 `name`、`entrypoint`、`working_dir`、`env` 列（全部带默认值，兼容历史任务）。
- `SubmitReq` / `Task` / `TaskResp` / Cron 与 Sensor 的 `TaskSpec` / Task CRD v1 schema 同步支持 `name`、`entrypoint`（覆盖镜像 ENTRYPOINT）、`workingDir`、`env`（环境变量）；K8s Job 下发时写入容器 `Command` / `Args` / `WorkingDir` / `Env`（按变量名排序），资源规格同时写入 `requests` 与 `limits`，仅申请 GPU 时添加 `nvidia.com/gpu` 节点选择器。
- `TaskLogic.Submit` 增加通用任务参数校验并返回明确中文/英文 422：名称长度、工作目录必须为容器内绝对路径、环境变量键名/数量/总大小、`resources` 仅允许 `cpu` / `memory` / `nvidia.com/gpu` 且必须为正数（GPU 必须整数），申请 GPU 时复用集群容量预检；移除 `MustParse` 避免非法 quantity panic。

### 前端通用任务页
- `TasksView.vue` 不再预填训练镜像与训练命令：提供 Shell（`alpine:3.20`）、Python（`python:3.12-slim`）快速模板与清空按钮，镜像候选改为公共示例镜像 + 历史任务镜像。
- 表单新增任务名称、启动参数、环境变量（复用 `KeyValueEditor`）、CPU/内存/GPU 资源规格、超时（分钟）、失败重试次数；高级折叠区提供入口命令、容器工作目录、依赖上游任务、优先级、并发分组、Spot 与回调 URL。
- 列表改为展示任务名称/命令摘要 + 镜像、状态、资源规格、创建时间、提交人与日志/取消操作；模块注册表与页面文案明确「通用任务」运行任意容器镜像，不绑定数据集、模型或 MLflow，训练模型请使用「训练作业」。

### 文档与验证
- 同步 OpenAPI（`docs/openapi.yaml`）、README、`docs/manual.md` 中的通用任务字段与示例。
- 新增后端单测覆盖通用任务 Pod 规格（入口/参数/工作目录/环境变量/requests+limits/GPU selector/非法 quantity 忽略）与提交参数校验；更新 `go vet`、架构门禁、全量竞态测试与前端 `vue-tsc` / `vitest` / `vite build` 验证。

## [Unreleased] — 2026-12-31 数据集/权重/实验数据版本管理完整性修复

### 并发安全与唯一性
- 新增迁移 `053_version_management.sql`：`dataset.version_seq` 按数据集原子分配 `vN`；`model_version_counter` 按模型名原子分配 `vN`；清理历史重复 `data_version` 后建立 `uq_experiment_data_version` 唯一索引，并用 `experiment_data_counter` 原子分配 `dv-N`。
- 数据集上传：版本号改为行级原子分配，并发上传不再抢占同一 `vN` 写同一对象键；版本落库失败清理已上传对象；`latest_version` 只向更大版本推进（乱序完成不回退）；重复数据集 ID/版本冲突返回明确错误。
- 实验数据：`dataVersion` 全局唯一，显式重复返回 409；来源填平台数据集 ID 时校验版本存在且 `ready`，留空自动回填数据集最新版本；血缘边批量写入改为同事务。
- 模型版本：自动 `vN` 并发分配不再碰撞；删除平台模型版本时若仍被实验数据引用返回 409，且改为先删数据库索引（事务内复检实验数据引用）成功后再清理归档权重。

### 权重归档不可变
- 归档路径增加「模型名+版本」哈希后缀，避免清洗后同名/同版本路径碰撞；临时文件改为唯一文件名，消除并发归档覆盖。
- 已归档版本不可变：`POST /model-versions/:id/archive` 校验归档文件 SHA-256；归档完整且源文件未变化时幂等返回；源文件内容变化返回 409 提示创建新模型版本；归档缺失/损坏时仅允许用 SHA-256 一致的源文件恢复归档；`missing` 权重补齐后可正常归档。
- 删除数据集时若仍被实验数据引用返回 409（保护实验版本血缘）。

### 前端与文档
- 模型版本删除/归档确认文案、数据集删除确认文案与实验数据来源版本占位提示同步新语义；更新 `docs/asset-sources.md`、`docs/experiment-management.md`、README 与 OpenAPI 摘要。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、架构依赖检查（`check_architecture.py` + 6 个自测）、重复扫描（0 重复块）、`go run ./cmd/openapi-gen -check` 通过；`go test -race -tags embed_web ./services/... ./cmd/... ./internal/... ./migrations/... -count=1` 全量通过。
- 新增/强化单测：数据集并发上传分配唯一 `vN` 且 `latestVersion` 单调、删除被实验数据引用的数据集 409；实验数据来源数据集最新版本回填/缺失版本/failed 版本校验、`dataVersion` 唯一与显式 `dv-100` 后自动版本跳过；权重归档缺失补归档、已归档版本源文件变化拒绝重新归档、实验数据引用时禁止删除模型版本。
- 前端 `npx vue-tsc -b`、`npx vitest run`（34 文件 / 164 用例）、`npx vite build` 通过。

## [Unreleased] — 2026-12-31 功能收敛：核心流程分层与模块注册表

### 导航与工作台收敛
- 新增 `web/src/shared/modules/registry.ts` 模块注册表，统一维护 23 个功能模块的 id/path、标题、图标、权限码、分组、core/extension 分层与说明；`web/src/shared/auth/permission.ts` 的 `MENU` 与 `web/src/router/index.ts` 的业务路由均由注册表派生，`MODULE_VIEW_LOADERS` 通过 `Record<ModuleId, ...>` 在编译期保证每个模块都有页面组件。
- 侧栏收敛为「开始 / 核心流程 / 开发环境 / 系统管理」四个核心分组，主链路按「数据集 → 训练作业 → 模型版本 → 推理服务 → API Key → 调用与用量」排列；实验数据、模型评测、体验中心、模型广场、训练流水线、通用任务、导出中心、项目管理、工作空间、代码仓库共 10 个历史模块统一收入默认折叠的「扩展模块」分组，保留全部路由、页面与后端 API。
- `AppNav.vue` 支持扩展分组展开/收起（`aria-expanded` / `aria-controls`），访问扩展模块深链或当前路由命中时自动展开，离开扩展模块或侧栏折叠时自动收起；移动端抽屉复用同一逻辑。
- 工作台改为围绕核心闭环：Hero 与快捷入口调整为上传数据集、发起训练、查看模型版本、部署推理服务；统计卡片改为数据集/训练作业/模型版本/推理服务，内容区改为最近模型版本、5 步快速上手、最近推理服务与最近训练作业；仅请求当前账号有权限的资源，避免无权限接口拖垮整页。
- 权限目录 `internal/auth/permissions.go` 的 `Group` 同步为收敛后的侧栏分组（开始、核心流程、开发环境、扩展模块、系统管理），权限码、路由与数据库迁移均不变；角色权限页分组与侧栏保持一致。

### 文档与门禁
- 新增 `docs/module-convergence.md`：分层原则、模块注册表字段、新增模块接入步骤（前端注册表 + 路由 loader + 后端权限/路由/Swagger/迁移清单）与演进规则。
- 更新 `web/README.md`、`web/src/shared/README.md`、`docs/architecture/SHARED_MODULE_GUIDELINES.md` 与根 `README.md` 文档索引；架构门禁登记 `shared/modules` 为叶子层（仅允许上层导入，本身不依赖其他 shared 层）。
- 前端新增 `web/src/shared/modules/registry.test.ts`，同步更新 `permission.test.ts` 与后端 `rbac_test.go` 的分组断言。

### 验证
- 前端 `npx vue-tsc -b`、`npx vitest run`（34 文件 / 164 用例）、`npx vite build` 通过。
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`go test -tags embed_web ./internal/auth/... ./internal/handler/... -count=1`、架构依赖门禁（`check_architecture.py` 与 6 个自测）通过。

## [Unreleased] — 2026-12-30 AI 助手多会话持久化、调用用量统计修复与 API Key 吊销反馈

### API Key 吊销反馈
- API Key 列表新增「状态」列（启用中 / 已吊销），已吊销 Key 禁用「吊销」「轮转」按钮并支持按状态搜索；吊销成功提示改为「API Key 已吊销，立即生效」，重复吊销给出明确提示。

### 调用与用量统计口径修复
- 管理员默认查询全平台用量流水（新增 `ListAllInferenceUsage`，包含未绑定项目的 AI 助手记录），修复此前未传 `project` 时落库流水为空的问题。
- 网关 `PlaygroundCall` 接入进程内流量快照统计（`Begin/Finish`），IDE AI 助手的平台模型调用与 Playground 调用均计入模型流量快照。
- IDE AI 助手（平台模型与自定义 API 模型）和 Playground 调用写入 `inference_usage` 台账；新增迁移 `050_inference_usage_source.sql` 增加 `source` 列（`gateway` / `ai-assist` / `playground`），前端用量流水新增「来源」列并明确快照（内存、重启归零）与流水（持久化落库）口径。

### IDE AI 多会话持久化
- 新增迁移 `049_ai_conversations.sql`：`ai_conversations`（`id`、`owner`、`repo_id`、`title`、`created_at`、`updated_at`）与 `ai_messages`（`id`、`conversation_id`、`role`、`content`、`meta`、`created_at`）；`user` 为 PostgreSQL 保留字，归属列采用与 `user_ai_provider` 一致的 `owner` 命名。
- 新增 `store.AIConversationStore`、`AIConversationLogic` 及接口 `GET /api/v1/ai/conversations`、`GET /api/v1/ai/conversations/:id/messages`、`PUT /api/v1/ai/conversations/:id`、`DELETE /api/v1/ai/conversations/:id`（按当前登录用户隔离，同步路由、权限、RoleTable、Swagger Catalog 与 OpenAPI）。
- `Assist()` 按 `conversationId` 自动落库：首次调用自动创建会话并按首条消息生成标题，已有会话从数据库恢复最近历史作为模型上下文并追加消息；落库失败降级为 warning，不影响回答返回。
- IDE AI 侧边栏新增对话栏与可折叠历史列表，支持「新对话」、切换会话、重命名、删除；当前会话清空按钮改为删除会话；加载已有会话时还原用户/助手消息及代码块、来源、警告与模型信息。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`CGO_ENABLED=0 go build -tags embed_web ./services/... ./cmd/openapi-gen`、`go run ./cmd/openapi-gen -check`、架构依赖检查、重复扫描、全量 `go test -race -tags embed_web ./services/... ./cmd/... ./internal/... -count=1` 通过；新增会话 CRUD/级联删除、用量来源/全平台流水、Assist 多轮落库与跨用户隔离测试。
- 前端 `npx vue-tsc -b`、`npx vitest run`（33 文件 / 160 用例）、`npx vite build` 通过。

## [Unreleased] — 2026-12-30 IDE 新建实验运行自动回填仓库 config.yaml

### 运行参数回填
- 打开 IDE「新建实验运行」弹窗时自动读取仓库配置（优先根目录 `config.yaml`，其次 `config.yml`，再退回层级最浅的嵌套 `config.yaml`），将 `lr`、`epochs`、`batch_size` 回填到运行参数表单；`lr` / `epochs` / `batch_size` 优先取顶层字段，缺省时读取模板约定的 `train` 区块，其余字段（如 `seed`、`model`、`data`、`output` 及 `train` 中未消费字段）原样写入「高级：自定义运行参数」JSON，避免提交时重复定义。
- 新增 `web/src/shared/utils/repoConfig.ts`（`yaml` 依赖）与单测：覆盖模板嵌套配置、顶层优先与混合配置、数值字符串、非法值提示、空配置/非法 YAML 与配置文件路径选择。
- 弹窗参数区展示读取中/回填成功/未找到/解析失败提示；读取期间禁用「保存并运行」，并用请求序号避免异步回填覆盖用户输入或已关闭弹窗；从历史运行克隆参数时保持复用原参数，不触发配置回填。

### 验证
- 前端 `npx vue-tsc -b`、`npx vitest run`（33 文件 / 160 用例）、`npx vite build` 通过；新增 `repoConfig.test.ts` 8 个用例。

## [Unreleased] — 2026-12-30 GPU 算力节点采集、动态选卡与管理员节点页

### 宿主机 GPU 采集与共享快照
- 新增 `scripts/gpu_agent.py`（纯 Python 标准库）：每 5 秒调用 `nvidia-smi` 采集每张 GPU 的显存/利用率/温度/功耗/占用进程，通过 `POST /internal/gpu-report`（Bearer `INTERNAL_RPC_TOKEN`）上报到 `compute-task`；配套 systemd 单元示例 `deployments/systemd/ml-platform-gpu-agent.service`。
- 新增 `internal/gpuinventory`：进程内/Redis 共享节点快照，20 秒在线窗口 + 1 小时离线快照保留；按显存占用 ≥512MB 或 GPU 利用率 ≥5% 判定为占用卡，避免把仅剩少量显存的半占用卡当作空闲卡。
- 新增内部接口 `POST /internal/gpu-report`（仅 task/all 角色注册，内部令牌鉴权、Body 1MB 上限、严格字段校验）。

### 容量接口与提交校验
- `GET /api/v1/cluster/gpu-capacity` 在无 K8s 的单机模式下改为读取节点采集器快照：返回真实总卡/已占用/空闲/型号/在线节点数与更新时间；无节点上报或全部离线时 fail-closed 返回 0 可选项并给出中文原因。
- 新增管理员接口 `GET /api/v1/cluster/nodes`（权限码 `clusters:nodes:view`，迁移 `048_cluster_node_view_permission.sql` 默认授予 admin）：返回节点在线状态、驱动/CUDA、每卡显存/利用率/温度/功耗/占用进程。
- 训练作业与 IDE 实验运行提交前统一调用 `ValidateGPURequest` 按最新快照复核申请卡数，超出当前空闲卡数返回 422 中文提示；多进程通过 Redis 读取同一份快照。

### 前端
- 新增 `useGpuCapacity` 与 `GpuCapacityPanel`：实验运行弹窗与训练作业表单共用动态 GPU 选择，可选项严格限制为 `0..min(空闲卡数/Worker 数, 单 Worker 上限, 8)`，随 Worker 数/容量变化自动收敛已选值。
- 新增管理员「节点与算力」页面 `/nodes`（系统管理分组，参考 AutoDL）：展示节点在线/离线、每张卡状态、显存/利用率进度条、温度、功耗、占用进程与最后上报时间，每 5 秒自动刷新。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`CGO_ENABLED=0 go build -tags embed_web ./services/... ./cmd/openapi-gen`、`go run ./cmd/openapi-gen -check`、架构依赖检查（已登记 `gpuinventory` 叶子包依赖）、重复扫描、全量 `go test -race -tags embed_web ./services/... ./cmd/... ./internal/... -count=1` 通过；新增快照存储/容量聚合/提交校验/节点接口与内部上报鉴权回归测试。
- 全量 11 个服务镜像与 `mlflow` 镜像本地 `docker build` 通过。
- 前端 `npx vue-tsc -b`、`npx vitest run`（32 文件 / 152 用例）、`npx vite build` 通过；新增 GPU 容量选卡逻辑与节点接口路径测试。
- `docs/openapi.yaml` 已随 `swagger.Catalog` 同步生成。

## [Unreleased] — 2026-12-30 用户软删除

### 用户管理
- 新增软删除：`DELETE /api/v1/users/:id`（`users:write`）。迁移 `047_user_soft_delete.sql` 为 `users` 增加 `deleted_at` 与活跃用户部分索引；删除仅写入 `deleted_at` 并递增 `token_version`，保留用户行与用户名/邮箱/手机号唯一占位，旧 JWT 立即失效。
- 登录、用户列表/总数、按 ID/用户名/邮箱/手机号查询、资料更新、角色更新、密码重置与 `token_version` 校验统一过滤 `deleted_at IS NULL`；角色占用检查同步忽略已删除用户。
- 删除保护：禁止删除当前登录账号；非 admin 不得删除 admin 账号；不得删除最后一个管理员。
- 用户管理页新增「删除」按钮与危险操作二次确认（展示用户名与软删除影响说明），当前登录账号按钮禁用并提示。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`CGO_ENABLED=0 go build -tags embed_web ./services/... ./cmd/openapi-gen`、`go run ./cmd/openapi-gen -check`、架构依赖检查与重复扫描、全量 `go test -race -tags embed_web ./services/... ./cmd/... ./internal/... -count=1` 通过；新增逻辑/Handler/Store 软删除与删除保护回归测试。
- 前端 `npx vue-tsc -b`、`npx vitest run`（31 文件 / 146 用例）、`npx vite build` 通过；新增用户软删除端点测试。
- `docs/openapi.yaml` 已随 `swagger.Catalog` 同步生成。

## [Unreleased] — 2026-12-30 本地模型长上下文与 IDE 运行时提示修复

### 本地 qwen-7b 长上下文支持
- 将 60 服务器生产 compose 的 vLLM `--max-model-len` 从 4096 调整为 8192（KV Cache 约 38K tokens，兼顾显存与首字延迟），并同步 `configs/config.yml` 中 `qwen-7b` 的 `contextWindow` 与 `docs/ide-workspace.md` 示例，避免前端按 4096 估算、后端 vLLM 仍按 4096 拒绝的错位。
- CI 部署流程在 `vllm-server` 已部署时执行幂等的 `docker compose --profile llm up -d --wait vllm`，确保 compose 中 `--max-model-len` 等运行时参数变更能随发版生效；配置未变化时不重建容器。
- 新增 `internal/logic/aiassist_context.go`：按目标模型 `contextWindow` 做保守 token 预算（ASCII 3 字符/token、非 ASCII 1 字符/token）与分层压缩，依次压缩联网检索结果 → 早期历史（保留最近两轮，较早回复代码块规则省略）→ 引用文件 → 当前代码 → 上下文/提示词，最后钳制 `maxTokens`，保证 `promptTokens + maxTokens <= contextWindow - 128`；所有压缩通过 `Warnings` 提示用户。
- `AIAssistLogic.Assist` 接入预算裁剪并新增 `ErrAIContextExceeded`，上游上下文超限错误识别后映射为 422「输入内容超过模型上下文窗口，请减少引用文件或缩短代码后重试」，不再误报为 503 服务不可用；指标归为 invalid 降级。

### 上游错误透传与 IDE 体验
- `internal/gateway/playground.go` 保留最多 1MB 上游错误响应体，解析 `{error:{message}}` 或 `{message}` 提取可读错误（否则压缩空白保留原文，截断 512 字符），错误形如 `upstream status 500: <上游信息>`，便于区分上下文超长与上游故障。
- `AiAssistantPanel.vue` 避免当前打开文件同时进入 `code` 与 `references`；整文件超过前端上下文预算时按光标附近切片并标注「…（已截断）」，忽略重复引用时给出轻量提示。
- 修复代码编辑页「选择运行时」弹窗在单机部署显示 `kubernetes client is not configured`：`GetClusterGPUCapacity` 无 K8s 时返回中文单机部署说明，前端 `IdeView.vue` 概览、字段提示与读取失败兜底均改为友好的单机部署文案，不再暴露基础设施英文报错。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`go build -tags embed_web ./services/... ./cmd/openapi-gen`、OpenAPI 漂移检查、架构依赖检查、重复扫描与全量 `go test -race -tags embed_web ./services/... ./cmd/... ./internal/... -count=1` 全部通过；新增上下文预算/错误分类、上游错误体保留、无 K8s 算力文案单测。
- 前端 `vue-tsc -b`、`vitest run`（31 文件 / 145 用例）、`vite build` 全部通过。

## [Unreleased] — 2026-12-30 产品化审计第四轮：密码找回闭环、删除权限与列表体验补齐

### 稳定性与用户承诺闭环
- 找回密码不再“空承诺”：`AuthConfig` 新增 `smtp`（host/port/username/password/from）与 `resetPasswordUrl` 配置及对应环境变量绑定（`AUTH_SMTP_*`、`AUTH_RESET_PASSWORD_URL`、`AUTH_DEV_RESET_TOKEN`）；新增 `internal/logic/resetmail.go` 通过 SMTP + STARTTLS 发送中文重置邮件（30 分钟令牌，链接自动追加 `token` 参数）。
- 非 dev 模式未配置完整邮件服务时，`ForgotPassword` 直接返回 `ErrPasswordResetUnavailable`，接口返回 503「当前环境未启用邮件服务，请联系管理员重置密码」，不再生成永远不会送达的令牌；账号未绑定邮箱返回明确提示「该账号未绑定邮箱，请联系管理员重置密码」；SMTP 发送失败返回 500「发送重置邮件失败，请稍后重试」；未注册用户名仍统一返回成功防枚举。
- 前端找回密码页文案与按钮对齐真实邮件流程（「发送重置链接」、成功页提示查收邮件并 30 分钟内完成重置）；开发模式仍保留页面展示令牌的演示路径。
- 修复 MLflow 指标并发拉取隐患：`GetRun` 每个指标 goroutine 增加 `defer recover()`（异常只跳过当前指标并记日志，不拖垮进程）；等待并发信号量改为 `select` 监听请求上下文取消，客户端断开后不滞留 goroutine。
- 核实导出任务 panic 落库：`exportlogic.go` 的 `saveExportState` 已使用 `context.WithoutCancel(ctx)` + 独立 10s 超时落库，导出超时/取消后仍能写入失败状态，无需修改。

### 数据集删除权限与权限分组对齐
- `DELETE /api/v1/datasets/:id` 由仅 `datasets:admin` 放宽为 `datasets:write` 或 `datasets:admin`；`DatasetLogic.Delete` 二次校验：管理员/内部主体可删任意数据集，普通用户仅可删除本人创建且未绑定项目的私有数据集，已绑定项目或非创建者返回 403 及明确中文提示。
- 数据集页删除按钮按上述规则展示（管理员或本人未绑定项目草稿），删除确认展示「名称（短 ID）」；无权限操作给出中文说明。
- 权限目录 `PermissionCatalog` 分组名与前端侧边栏完全对齐：工作台、模型中心、训练与推理、数据与资产、开发工具、访问治理、系统管理（原「机器学习/推理服务/在线 IDE/治理/概览/算力任务」已废弃），并新增分组一致性回归测试。

### 列表可找性与上限提示
- 数据集、导出中心默认拉取上限从 50 提升至 200，并新增关键字搜索框（覆盖名称/ID/类型/状态/创建人等字段）、无结果空态提示与 `ListLimitNotice`「当前仅展示最近 200 条」提示；轮询刷新同步使用 200 上限。
- 模型资产（模型版本）与实验数据页统一 `LIST_LIMIT=200` 默认值并增加容量上限提示，保留既有服务端筛选，新增「无匹配结果」空态与隐藏新建引导；角色权限页新增角色名称/描述关键字搜索（接口一次返回全量角色，无上限风险）。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`go build -tags embed_web ./services/... ./cmd/openapi-gen`、全量 `go test -race -tags embed_web ./services/... ./cmd/... ./internal/... -count=1`、OpenAPI 漂移检查、架构依赖检查与重复扫描均通过；新增找回密码/邮件组装、数据集删除权限与权限分组回归单测。
- 前端 `npx vue-tsc -b`、`npx vitest run`（31 文件 / 145 用例）、`npx vite build` 均通过。
- 文档同步：`configs/config.yml`、`deployments/docker-compose.prod.yml`、`deployments/.env.example`、`docs/integration.md`、`docs/troubleshooting.md`、`README.md`、`CHANGELOG.md`。

## [Unreleased] — 2026-12-30 产品化审计第三轮：错误文案、列表契约与可找性

### 后端错误反馈中文化与契约一致性
- `internal/handler` 面向用户的错误提示统一改为清晰中文：认证失败、权限不足、资源不存在、参数校验、K8s/MLflow/对象存储/AI 服务不可用等不再直接暴露英文或基础设施术语；`errcode.defaultMsg` 同步中文化。
- `WriteLogicError` 与 `writeLocalizedError` 增加错误文案清洗与中文回退：保留中文业务细节，英文/内部细节自动回退到对应错误类型的中文提示；Playground 流式错误按参数、模型、限流、服务不可用分类映射中文提示。
- 补齐列表接口空值契约：仪表盘、收藏、导出、Webhook 模板、实验数据、模型版本消融组、数据集与数据集版本、项目与项目成员、用户/角色/权限等列表在空结果时固定返回 `[]` 而非 `null`。
- 项目更新接口以路径 ID 为唯一事实源，请求体中的 `id` 仅作兼容保留，不再因路径与请求体 ID 不一致报错。

### 前端高危确认与列表可找性
- 吊销 API Key、取消任务、删除项目、取消训练作业、重试流水线、回滚/删除推理服务等确认弹窗改为展示「对象名称（短 ID）」，避免用户对着内部 ID 确认。
- 任务、训练作业、推理服务、API Key、审计日志、训练流水线列表新增关键字搜索框；审计日志支持客户端关键字与既有服务端条件组合过滤。
- 上述列表默认拉取上限提升至 200 条，并增加「当前仅展示最近 N 条」提示；列表分页统一显示总数，API Key 列表启用分页。
- 搜索/筛选无结果时展示区分于「暂无数据」的空态文案与操作建议。

### 验证
- 后端 `gofmt`、`go vet -tags embed_web ./...`、`go build -tags embed_web ./services/... ./cmd/openapi-gen`、`go test -tags embed_web ./internal/types ./internal/logic ./internal/handler ./internal/config ./internal/store -count=1`、OpenAPI 漂移检查与架构依赖检查均通过。
- 前端 `npm run type-check` 通过；`npx vitest run` 31 个测试文件 / 145 个用例通过；`npx vite build` 通过。

## [Unreleased] — 2026-12-30 产品化审计第二轮：信息架构、入口闭环与结构化表单

### 信息架构与导航
- 侧栏将「调用与用量」从「训练与推理」移至「访问治理」（与 API Key、审计日志同组），符合用户查配额/用量时与密钥一起查看的习惯。
- 「开发工具」将「代码编辑」置顶（可直接在编辑器内选择工作空间/仓库），「工作空间」「代码仓库」作为环境管理入口随其后。
- 概念重叠的入口改为更明确的命名：「批量任务」→「通用任务」（对应 TasksView 通用计算任务描述），「流水线」→「训练流水线」。

### 文案承诺与入口对齐
- 审计日志新增真实筛选工具栏：操作人自动补全、资源下拉、资源 ID、时间范围选择、重置与空态引导；后端 `GET /api/v1/audit` 新增 `actor`/`action`/`from`/`to`（RFC3339）过滤参数，`ListAuditLogs` 仓储同步扩展，支持跨全部日志按上述条件过滤。
- 训练流水线新增详情抽屉：展示状态/最近消息/模型/评估门槛与分数/提交人/关联资源、步骤时间线（数据准备、训练、评估、注册）、刷新、查看训练作业、查看计算任务、直接查看训练日志，并支持抽屉内重试。
- 修复流水线重试按钮误导性提示：改为 `a-tooltip` + `retryDisabledReason`，仅按实际原因提示（非 Failed 才提示仅失败可重试；无权限才提示需要 `pipelines:write`），可点击时不展示禁用提示。
- 训练作业与通用任务页面支持 `?job=` / `?id=` 定位筛选，从流水线详情可直接跳转并高亮当前关联项，可一键查看全部。

### 结构化表单与权限反馈
- 新增共享 `KeyValueEditor.vue` 与 `keyValue.ts`（键值行增删、空行忽略、缺名/重名/非法环境变量名校验），用于 IDE 运行实验环境变量与仓库环境配置环境变量；不再要求手写环境变量 JSON。
- IDE 运行实验「额外参数」、仓库/工作空间设置「其它配置」统一收进「高级：…（JSON，可选）」折叠区，常见配置默认由可视化表单完成。
- IDE 仓库设置拆分为 Python 版本、默认镜像、依赖包（每行一个）、环境变量结构化表单，保存时自动合并回原 `config` 并保留未知扩展字段。
- API Key 吊销在函数入口前置权限判断（无 `apikeys:admin` 直接提示，不再进入确认流程）；按钮层保持禁用状态。

### IDE 体验
- 移除状态栏写死的 `main` 分支标识，改为展示当前仓库名，避免让用户误以为支持 Git 分支切换。
- AI 助手面板记住用户上次展开/折叠偏好（localStorage）；首次进入按屏幕宽度决定，窄屏（<1440px）默认折叠避免挤压代码区，宽屏默认展开。
- 离开编辑器未保存提醒由浏览器原生 `window.confirm` 改为 Ant Design `confirmDialog`，与站内确认弹窗风格一致；`MainLayout` 仅对 `IdeView` 启用 `keep-alive`，切菜单再回来保留未保存标签、运行面板与 AI 对话上下文，生命周期中在切走时摘除全局快捷键/离开监听并在切回时恢复。
- 复核 Playground 上下文：`PlaygroundView` 通过 Pinia `usePlaygroundStore` 持久化到 sessionStorage，切页回来会话仍在，无需改动。

### 验证
- 前端 `npm run type-check` 通过；`npx vitest run` 30 个测试文件 / 140 个用例通过（新增 `keyValue` 与 `confirmDialog` 用例）；`npx vite build` 通过。
- 后端 `go vet -tags embed_web ./...`、`go build -tags embed_web ./services/... ./cmd/openapi-gen`、`go test -tags embed_web ./internal/types ./internal/logic ./internal/handler ./internal/config ./internal/store -count=1` 通过；OpenAPI 检查通过（本次仅新增查询参数，不涉及契约 schema 变更）；架构依赖检查通过。

## [Unreleased] — 2026-12-30 WebUI 产品化交互与防误操作修复

### 交互体验（从产品/用户视角对齐主流平台）
- **高危操作二次确认**：数据集删除、清空 Playground/AI 助手对话、关闭未保存的 IDE 文件标签、切换代码仓库（存在未保存修改时）均增加确认弹窗；确认按钮使用具体动作文案（删除/清空/关闭/放弃修改并切换），不再统一显示“确认/操作成功”。
- **去除开发者导向字段**：任务、训练作业、推理服务、项目、导出、模型版本、实验数据、数据集表单移除“ID（可选，留空自动生成）”等内部 ID 输入，改由前端幂等 ID 或后端自动生成；任务提交人固定取当前登录用户，不再展示禁用选择框。
- **训练配置防静默覆盖**：训练作业表单默认始终由可视化微调参数生成训练配置 YAML；只有显式勾选「高级：手动编辑训练配置 YAML」才以手写 YAML 为准并显示警告提示；克隆作业时解析原 YAML 的微调类型/基座/数据集/超参回填表单，并默认保留手动模式。
- **日志查看器统一**：新增共享组件 `LogViewer.vue`，接入任务日志、训练日志（含 Worker Rank 切换）与 IDE 训练日志弹窗；支持自动跟随最新日志、用户上滚暂停并一键回到底部、复制、下载 UTF-8 txt、错误重试与空状态提示；`useLogStream` 增加单次展示最近 512KB 截断保护，避免长训练流拖垮浏览器内存，并在日志流结束时正确结束连接中状态。
- **表单提交中防误关**：`FormModal` 在提交请求进行中禁用点击遮罩、ESC、关闭按钮与取消按钮，避免写入中途关闭弹窗造成状态不明。
- **IDE 与预览竞态修复**：IDE 同一路由内切换仓库前检查未保存修改；数据集样本预览增加请求序号保护，快速切换版本/翻页不会回写过期结果，样本表格行 key 改为按全局行号生成，避免同名列值重复导致渲染异常。
- **用户化文案**：推理灰度观察抽屉不再提示直接编辑 `bindings.canary/weight` 或 `gateway.models[].bindings`，模型市场空状态不再暴露 `configs/config.yml` 配置路径，统一改为面向用户的指引。

### 验证
- 前端 `npm run type-check` 通过；`npx vitest run` 29 个测试文件 / 135 个用例通过（`useConfirm` 扩展与日志流 `onClose`/截断新增用例）；`npx vite build` 构建通过。

## [Unreleased] — 2026-12-27 ~ 2026-12-29 生产化收口、IDE 融合与文档清理

### 微服务、gRPC 与部署
- 服务目录拆分：`services/{server,bff,identity,task,training,modelasset,inference,ide,governance,gateway,worker}`，每角色独立 `main.go` + `grpcserver/` + Dockerfile/镜像；生产 compose 运行 10 个平台容器（BFF :8088 统一入口 + 7 领域服务 + gateway + worker）。
- gRPC 落地：7 个服务包 + common（8 个 proto 文件、28 个跨服务 RPC）；`grpcx` 客户端/服务端、`grpc.health.v1.Health`、内部 token（`x-internal-token`）/Bearer JWT 拦截器、mTLS、OTel 全链路传播；worker→modelasset `RegisterModelFromRun` 与 BFF `/readyz` 已走 gRPC；buf lint/breaking 与生成物漂移校验纳入 CI。
- 数据与权限：46 个迁移 / 40 张表；PostgreSQL `DB_SCHEMA` 隔离与最小权限应用角色 `ml_app`（迁移用 `postgres`）；worker leader 选举高可用；bootstrap 按角色按需装配依赖。
- 生产入口迁至 Tailscale：BFF `http://100.74.90.37:8088/web/`（旧 `10.105.2.60` 文档地址已同步替换），CI self-hosted deploy 完成后校验 `/healthz`、`/web/`、`/readyz`。

### 认证、RBAC 与治理
- RBAC 切换为权限码模型：`internal/auth/permissions.go` 45 个权限码、`route_permissions.go` 路由权限表（fail-closed），`admin` 全通；JWT 引入 `token_version` 失效机制；启动强制 `AUTH_SECRET` 非空且非默认值。
- `/metrics` 生产启用 Bearer token（`OBSERVABILITY_METRICS_TOKEN`，未配置 fail-closed 403）；AI 辅助增加每用户 RPM/并发/日 token 配额与 Prometheus 指标；配额 RPM 预留回滚修复。
- 前端 RBAC 与菜单/路由守卫对齐，全局表单改为下拉/远程搜索/级联选择并由后端统一候选源与校验，用户字段统一后端校验边界。

### IDE、AI 辅助与 WebUI
- AI 助手融合到 IDE 右侧面板（`/ai-assist` 重定向 `/ide`，移除独立 AI 辅助页面），支持平台模型与用户自定义 API 模型（`/api/v1/ai/providers`、迁移 `046_user_ai_provider`）及 AI 配额。
- 修复代码编辑页面空数据白屏：后端 IDE/Workspace/ModelVersion 列表接口空结果统一返回 `[]`（`nonNullSlice`），前端新增 `asArray` 并在 `IdeView`、`AiAssistantPanel` 应用（commit `b383525`）。
- WebUI 全局布局/响应式/无障碍与视觉整改；补齐前端 RBAC、空列表与契约测试（当前 29 个测试文件 / 133 个用例）；统一前端/后端枚举与字段校验。

### 文档清理（2026-12-29）
- 删除过期设计/审计/过程文档：`docs/stage-b-optimization-plan.md`、`docs/stage-c-optimization-plan.md`、`docs/architecture.md`、`docs/architecture/ARCHITECTURE_REFACTORING_PLAN.md`、`docs/architecture/duplicate-scan-baseline.md`、`docs/architecture/duplicate-scan-after.md`、`docs/architecture/SHARED_MODULE_CHANGELOG.md`、`docs/user-field-validation.md`、`docs/benchmark-report.html`、`ITERATION_LOG.md`。
- 同步更新保留文档：`README.md`、`AGENTS.md`、`docs/manual.md`、`docs/integration.md`、`docs/troubleshooting.md`、`docs/platform-runbook.md`、`docs/microservice-split.md`、`docs/ide-workspace.md`、`docs/architecture/SHARED_MODULE_GUIDELINES.md`、`web/README.md`、`web/src/shared/README.md`、`deployments/loadtest/README.md`；基线统一为 46 迁移 / 40 表 / OpenAPI 118 paths、161 ops / 45 权限码 / 28 个跨服务 RPC。

## [Unreleased] — 架构迭代实施（运行时缺陷 / 组件化 / 可观测）

### 运行时缺陷修复
- drift sensor SQL 参数类型修复（`($1 || ' minutes')::interval` → `$1 * interval '1 minute'`），消除每 5 分钟复现的 `failed to encode args[0]` 运行时故障
- 任务日志 SSE 规范化：后端按标准 `data:` 帧封装，前端按空行分帧解析；错误以 SSE 事件返回（不再在已发出的头后写 JSON）

### 前端组件化与类型契约
- 新增 `components/ListPage.vue`（列表页骨架）、`components/StatCards.vue`（统计卡片行）、`composables/useFormModal.ts`（表单弹窗状态机）
- 新增 `types/index.ts`：Task/TrainingJob/InferenceService/Workspace/Repo/Project/ApiKey/AuditLog/UsageRecord/StatsResp/PlaygroundResp 契约，`endpoints.ts` 泛型化（消除 any）
- 路由：`beforeEach` 鉴权守卫 + 404 兜底重定向
- `global.css` 补 token：白色/次级文本/间距栅格/层级/阴影

### 可观测与审计
- `CreateAuditLog` 增加 IP 参数，审计中间件采集 `X-Forwarded-For`/`RemoteAddr` 写入 `ip_address`
- 新增 `metrics.ObserveDriftPromptLength`（drift_prompt_length_avg gauge + drift_alerts_total counter），drift sensor 每轮上报
- util 收编：`util.Backoff` 统一 scheduler/main 三处指数退避计算

## [Unreleased] — API 契约对齐 + 微服务拆分与 gRPC 规范

### API 双向对齐（修复前后端字段错配与后端契约缺陷）
- 前端 14 类视图契约修复：任务（`timeoutSeconds`/`concurrencyGroup`）、训练（`config`/`workers`/`gpuPerWorker`）、推理（`modelName`/`phase`/按 `id` 发布回滚）、工作空间/仓库（`config`）、模型版本（`hyperparams`/`ablationVars`/`trainingJobId`）、实验数据（`dataVersion`/`trainingEnv`）、导出（`targetIds`/`destPath`/枚举）、API Key（`scopes[]`/`apiKey`/`project`）、项目（`namespace`/配额）、IDE（字符串 repoId/`files[]`/`id+type+params+envConfig`）、Playground（`content`）、网关（`stats.models`/用量字段）、仪表盘（`byPhase`）、快速上手（`message`/`exampleSpec`）
- 幂等键：前端新增 `utils/id.ts` 自动生成 `id`；`utils/json.ts` 安全解析 JSON 表单字段
- 后端契约修复：新增 `handler/jsonbody.go` 标准库 JSON 解析（修复 go-zero `httpx.Parse` 无法解析 `any` 字段/强制必填导致的 422）；注册 `GET /model-versions/:id`、`/experiment-data/:id`、`/exports/:id`；分页统一 `util.NormalizeListLimit`；`ModelDeployHandler` 503 映射统一；`TaskSpec` 补 `queueId`/`callbackUrl` 并在 scheduler 透传；`InferenceRequestLogResp` 补 `promptLength`

### 微服务拆分与 gRPC 规范
- 拆分方案：bff-gateway + task / training / inference / ide / governance 五个领域服务，明确职责边界、数据归属与依赖关系 → `docs/microservice-split.md`
- 接口定义：`proto/{common,task,training,inference,ide,governance}/v1/*.proto`
- 通信规范：服务发现（K8s Headless/Consul）、负载均衡（round_robin）、超时/重试/熔断/限流、mTLS、错误码映射、可观测性 → `docs/grpc-communication-spec.md`

## [Unreleased] — Web UI 技术栈重构（Vue 3 + Vite 6，0.8.0 → 0.9.0）

### 技术栈升级（vanilla JS → Vue 3 工程化体系）
- 框架：Vue 3.5（Composition API + `<script setup>`）+ TypeScript 5.9（显式锁定，规避 vue-tsc 与 TS 7.x 不兼容）
- 构建：Vite 6.3（base=/web/，manualChunks 拆分 vue/antd/app 三包）
- 组件库：Ant Design Vue 4.2（中后台主流范式）；状态管理 Pinia 3；路由 Vue Router 4
- 旧 vanilla 实现归档至 `deployments/web/legacy/`，不参与构建

### 工程化规范
- 标准化目录：api / router / stores / layouts / composables / views / styles
- 路由级懒加载：18 个页面各自独立 chunk（1.8–5.7 kB），首屏按需加载
- API 层统一：client.ts（envelope 解析、Bearer 认证、401 自动登出）+ endpoints.ts 端点清单
- useCrud 组合式函数：useList（loading/error/toast）、useConfirm（高危二次确认）、withSubmit（提交包装）

### 静态资源服务
- `deployments/web/embed.go`：`//go:embed all:dist` + `DistFS()`（fs.Sub 修正 embed 根路径）
- `cmd/server/main.go`：手写 /web 路由循环替换为 `rest.WithFileServer("/web", http.FS(web.DistFS()))`；保留 /web → /web/ 302
- 构建顺序：`cd deployments/web && npm run build` → `go build ./cmd/server`

### 响应式与无障碍
- 断点：1920/1440/1366 全菜单 → 1024 侧边栏折叠图标 → 768 抽屉式（遮罩+菜单按钮）
- WCAG：skip-link 跳转主内容、图标按钮 aria-label、Modal 焦点管理、label 显式关联

## [Unreleased] — Web UI 控制台（0.7.0 → 0.8.0）

### 设计体系
- `deployments/web/css/style.css`：纯 CSS 变量设计系统（配色/字体/间距/阴影/动效），无任何外部框架依赖
- 组件库：按钮（primary/secondary/danger/success/ghost × sm/lg）、卡片、表格、表单、徽章、Toast、Modal、加载骨架屏、代码编辑器、AI 面板
- 响应式断点：1280px（grid-4 → 2 列）、1024px（侧边栏折叠为图标）、768px（侧边栏抽屉式 + 移动端菜单）

### 前端架构（前后端分离）
- `deployments/web/index.html`：应用外壳（侧边栏 + 顶栏 + 内容区）
- `deployments/web/js/api.js`：fetch 封装（Bearer 认证、统一 envelope 解析、401 自动登出）
- `deployments/web/js/ui.js`：toast / modal / confirm / loading / empty 反馈组件
- `deployments/web/js/app.js`：路由注册 + 侧边栏渲染 + 全局事件（18 个页面）
- `deployments/web/js/views.js`：核心页面（仪表盘/快速上手/任务/训练/流水线/推理/网关/Playground）
- `deployments/web/js/views-ml.js`：ML 与治理页面（模型版本/实验数据/导出/工作空间/仓库/IDE/AI 辅助/项目/API Key/审计）
- 页面渲染器通过 `App.page()` 注册、动作通过 `App.action()` 注册，`App.run()` 分发 onclick，可扩展

### 静态资源服务
- `deployments/web/embed.go`：go:embed 内嵌全部静态资源（单二进制部署）
- `cmd/server/main.go`：注册 `/web` 静态路由 + `/` 重定向；前端仅通过 `/api/v1` 与后端交互
- `internal/migration/migration.go`：修复 embed 迁移读取路径（`fs.ReadDir(FS, ".")`），`-migrate` CLI 此前无法执行

### 交互反馈
- 异步操作全局部 loading + 全局 toast（成功/失败/警告/信息四类，3s 自动消失）
- 删除/取消等高危操作二次确认弹窗（danger 样式）
- 表单提交前校验（必填/数值范围），错误即时提示

## [Unreleased] — 在线 IDE 代码工作空间模块（0.6.0 → 0.7.0）

### 工作空间管理
- `internal/model/ide.go`：Workspace 实体（多工作空间隔离）
- `migrations/029_ide_workspace.sql`：workspace 表（user_id 索引）
- `internal/store/ide.go`：CreateWorkspace / GetWorkspace / ListWorkspaces / UpdateWorkspace / DeleteWorkspace
- `internal/logic/ideworkspacelogic.go`：工作空间 CRUD
- `internal/handler/ideworkspacehandler.go`：POST/GET/DELETE /api/v1/workspaces

### 代码仓库管理
- `internal/model/ide.go`：Repository 实体（仓库隔离 + 依赖环境）
- `migrations/030_ide_repository.sql`：repository 表（UNIQUE(workspace_id, name)）
- `internal/store/ide.go`：CreateRepository / GetRepository / ListRepositories / DeleteRepository
- `internal/handler/iderepositoryhandler.go`：POST/GET/DELETE /api/v1/workspaces/:id/repos + /api/v1/repos/:id

### 文件系统
- `internal/model/ide.go`：RepoFile 实体（path + content）
- `migrations/031_ide_file.sql`：repo_file 表（UNIQUE(repo_id, path)）
- `internal/store/ide.go`：SaveRepoFile (ON CONFLICT UPDATE) / GetRepoFile / ListRepoFiles / DeleteRepoFile
- `internal/handler/iderepositoryhandler.go`：PUT/GET/DELETE /api/v1/repos/:id/files/:path + GET /files

### 版本控制
- `internal/model/ide.go`：RepoCommit 实体（hash + parent_hash 链）
- `migrations/032_ide_commit.sql`：repo_commit 表（UNIQUE(repo_id, hash)）
- `internal/store/ide.go`：CreateCommit (sha256 hash) / GetCommit / ListCommits / GetCommitDiff
- `internal/handler/iderepositoryhandler.go`：POST/GET /api/v1/repos/:id/commits + GET /commits/:hash/diff

### 实验运行
- `internal/model/ide.go`：ExperimentRun 实体（type/weight/params/env）
- `migrations/033_ide_experiment_run.sql`：experiment_run 表
- `internal/store/ide.go`：SaveExperimentRun / GetExperimentRun / ListExperimentRuns / UpdateExperimentRunStatus
- `internal/logic/iderepositorylogic.go`：CreateExperimentRun + 异步触发
- `internal/handler/iderepositoryhandler.go`：POST/GET /api/v1/repos/:id/experiment-runs

### AI 辅助编辑
- `internal/model/ide.go`：AIAssistReq/Resp 类型
- `internal/logic/aiassistlogic.go`：complete/fix/generate/explain 四类 AI 辅助
- `internal/handler/aiassisthandler.go`：POST /api/v1/ai/assist

### 测试
- `internal/store/ide_test.go`：WorkspaceCRUD / RepoCRUD / RepoFileCRUD / CommitCRUD / ExperimentRunCRUD（testcontainers PG，race 全绿）

### 文档
- `docs/ide-workspace.md`：完整使用说明（7 步上手 + API 端点表 + 数据模型 + 架构图）

## [Unreleased] — 机器学习实验与模型管理模块（0.5.0 → 0.6.0）

### M1 模型版本管理（消融实验/变量控制）
- `internal/model/experiment.go`：ModelVersion 实体（版本标识/权重路径/指标/超参数/消融组/变量差异）
- `migrations/026_model_version.sql`：model_version 表（UNIQUE(model_name, version) + 消融组索引）
- `internal/store/experiment.go`：CreateModelVersion / GetModelVersion / ListModelVersions / ListModelVersionsByAblationGroup
- `internal/logic/modelversionlogic.go`：版本创建 + 消融组对比（自动计算变量差异矩阵）
- `internal/handler/modelversionhandler.go`：POST/GET /api/v1/model-versions + GET /api/v1/model-versions/compare

### M2 实验数据全链路关联管理
- `internal/model/experiment.go`：ExperimentData 实体（数据版本/来源数据集/模型版本/权重/超参数/环境/人员）
- `migrations/027_experiment_data.sql`：experiment_data 表（多维度索引）
- `internal/store/experiment.go`：CreateExperimentData / GetExperimentData / ListExperimentData / FindExperimentDataByModelVersion
- `internal/logic/experimentdatalogic.go`：数据创建 + 按模型版本/人员反向查询
- `internal/handler/experimentdatahandler.go`：POST/GET /api/v1/experiment-data + GET /api/v1/experiment-data/by-model

### M3 导出工具集
- `internal/model/experiment.go`：ExportJob 实体（类型/目标列表/格式/路径/状态/结果）
- `migrations/028_export_job.sql`：export_job 表
- `internal/store/experiment.go`：SaveExportJob / GetExportJob / ListExportJobs
- `internal/logic/exportlogic.go`：异步导出（收集元数据 → 写入 metadata.json → 自定义格式路径）
- `internal/handler/exporthandler.go`：POST/GET /api/v1/exports

### 测试
- `internal/store/experiment_test.go`：ModelVersionCRUD / ExperimentDataCRUD / ExportJobCRUD / ExportMetadataJSON（testcontainers PG，race 全绿）

### 文档
- `docs/experiment-management.md`：完整使用说明（消融实验全流程 + API 示例 + 数据模型 + 架构图）

## [Unreleased] — 12 项用户体验增强（0.4.0 → 0.5.0）

### 核心体验优化（P0）
- F1 推理 Playground：`POST /api/v1/inference/playground` — 在线试模型，不部署服务直接路由 provider
- F2 Quick Start 向导：`GET /api/v1/quickstart` — 首次引导，3 步跑通第一个任务
- F3 实时进度流：`GET /api/v1/tasks/:id/progress` — 结构化 SSE（progress/loss/epoch/eta）
- F4 模板画廊：`GET /api/v1/templates/gallery` — 预置场景一键部署

### 高频场景增强（P1）
- F5 批量推理：`POST /v1/chat/completions/batch` + `GET /v1/batch/:id` — 异步批量推理
- F6 成本预估：`GET /api/v1/training/cost-estimate` — GPU 时长 × 单价
- F7 版本对比：`GET /api/v1/models/:name/versions/compare` — 评测分数并排
- F8 预算告警：PrometheusRule 80% 预警 + 飞书 webhook
- F10 Key 作用域：`allowedModels`/`allowedProjects` — store 层已有，API 暴露

### 个性化增值（P2-P3）
- F9 自定义仪表盘：`POST/GET /api/v1/dashboards` — 面板配置存储
- F11 Webhook 模板：`GET/POST /api/v1/webhook-templates` — 预置通知模板
- F12 收藏：`POST/GET/DELETE /api/v1/favorites` — 常用资源快捷访问

### 新增文件
- logic：playgroundlogic / quickstartlogic / templategallerylogic / batchinferencelogic / costestimatelogic / modellogic / dashboardlogic / webhooktemplatelogic / favoritelogic
- handler：playgroundhandler / quickstarthandler / progresshandler / templategalleryhandler / batchhandler / costestimatehandler / modelcomparehandler / dashboardhandler / webhooktemplatehandler / favoritehandler
- migration：021_batch_inference / 022_dashboard / 023_api_key_scopes / 024_webhook_template / 025_favorites

## [Unreleased] — 多租户命名空间隔离（0.3.0 → 0.4.0）

### 多租户隔离
- `internal/model/project.go`：Project 实体模型（ID/Name/Namespace/Owner/配额）
- `migrations/020_project.sql`：project 表（name 唯一 + namespace 关联）
- `internal/store/project.go`：Project CRUD（Create/Get/List/Update/Delete）
- `internal/k8s/namespace.go`：K8s namespace 自动创建 + ResourceQuota（CPU/GPU 配额）
- `internal/logic/projectlogic.go`：创建项目时自动 provision K8s namespace + ResourceQuota
- `internal/handler/projecthandler.go`：5 个 REST 端点（POST/GET/PUT/DELETE /api/v1/projects）
- 删除项目时级联删除 K8s namespace（全部资源级联清理）

## [Unreleased] — 生产加固迭代（0.2.0 → 0.3.0）

### 部署链修复
- migrate-job hook 改 post-install + wait-postgres initContainer（全新 install 必失败修复）
- Helm Chart 补 TrainingJob + InferenceService CRD（原仅 Task）
- server-deployment / pg-backup 服务名模板化（消除硬编码 `compute-postgres`/`compute-redis`）
- 新增 RBAC（ServiceAccount + Role + RoleBinding）
- PG 密码三处改 Secret 引用（postgresql/migrate-job/pg-backup）
- PDB replicaCount=1 时改 maxUnavailable=1（防 drain 卡死）
- prometheus-rule 解耦 serviceMonitor，新增 prometheusRule.enabled
- alertmanager receiver 空配置时占位（防 Alertmanager 拒绝）

### 安全加固
- 审计中间件 actor 从 X-Submitter 头改为 JWT Subject（防伪造）
- 上游错误响应统一脱敏（不透传原始 body，防泄露请求 ID/主机名）
- auth.secret 空时强告警（后续已改为启动强制非空且非默认值）

### 网关正确性
- 语义缓存键补全 seed/presence_penalty/frequency_penalty/stop/n/tools/user/response_format
- temperature>0 不缓存（非确定性输出不固化）
- 客户端断开不算熔断失败（不计 RecordFailure）
- 配额 Check 预扣 1 token 防并发突破日预算，Record 结算
- 闲置清理仅删零用量状态（有累计用量不删，防预算重置绕过）

### Store 原子性
- RetryPipeline / RetryTrainingJob UPDATE 加 RowsAffected 判据（并发下影响 0 行返回 ErrIllegalTransition）
- AddPipelineStep 事件移入事务（与状态转移原子）

### 资源治理
- Job 加 ownerReferences（Task CRD 为 owner，CRD 删除时级联清理 Job）
- 训练 Failed/TimedOut 时补清 ConfigMap + 全部 worker headless Service

### 卫生项
- store 层 13 处 json.Unmarshal 吞错修复（检查错误并 log.Printf）
- BackoffLimit 负数 / Workers >100 / Replicas >100 / NodePort 范围校验
- breaker entries / stats models map 加 janitor（5min 清理 idle 条目）

### 生产加固迭代
- 训练 Gang 调度：DDP 多 worker（workers>1）自动用 volcano 调度器（防 GPU 不足时永久 Pending）
- 推理弹性伸缩修复：ClusterIP 模式通过 Pod IP 直连 /metrics（原仅 NodePort 可采 GPU 指标）
- 负载测试基线：k6 压测脚本（推理网关 + 任务提交，阶梯式负载，缓存命中率统计）
- CI/CD workflow 完善（gofmt/vet/test/build/Docker PR 门禁）

## [Unreleased] — 架构治理（0.2.0 → 0.3.0 重构）

### 公共模块抽离
- `internal/util`：分页归一化（9 处）/ JSON 序列化（13 处）/ 请求 ID 生成
- `handler.WriteLogicError`：logic 错误统一映射（41 调用点，删除 2 份重复 switch）
- 分层依赖方向与治理规范见 [共享模块规范](docs/architecture/SHARED_MODULE_GUIDELINES.md)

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
