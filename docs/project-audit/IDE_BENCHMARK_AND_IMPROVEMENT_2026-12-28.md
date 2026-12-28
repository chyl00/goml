# Web IDE 模块对标分析与改进方案

> 对标对象：GitHub Codespaces、Gitpod、code-server、JupyterHub、Replit  
> 审计日期：2026-12-28  
> 审计范围：`/home/<deploy-user>/goproject/src/base` 的 Web IDE 模块（`web/src/views/IdeView.vue` + workspaces + repos，联动后端 `handler/logic/store/model/proto`、迁移、路由、AI 助手与训练提交链路）  
> 审计方式：只读源码审计（未修改任何源码）；对标项目官方文档与 GitHub 源码路径已逐一核实可达（HTTP 200）；定向后端单测基线通过

---

## 0. 结论摘要

**一句话结论：当前模块不是 Codespaces / Gitpod 意义上的“云端 Web IDE”，而是“PG 虚拟文件系统 + CodeMirror 6 编辑器 + 文件级版本快照 + 训练任务提交入口 + AI 助手”的轻量云端代码编辑器原型。** 编辑体验已有一定完成度，但没有真实工作空间运行环境（容器/PVC/终端/LSP/端口转发），多租户协作、Secrets、计费均未建立；且现有“独立环境配置”并未真正接入实验运行路径，环境变量还会以明文进入训练任务 Command，属于“功能承诺与真实行为不一致 + 密钥泄露”的高风险状态。

### 0.1 成熟度评估

| 维度 | 当前能力 | 评分（0–5） | 对标目标 |
|---|---|---:|---|
| 代码编辑体验 | CodeMirror 6 多标签编辑、语法高亮、片段/局部词补全、JSON 诊断、基础格式化、查找替换、快速打开、上传下载 | 3.5 | code-server / Codespaces 级编辑器体验 |
| 真实运行环境 | 无工作空间容器/PVC/进程；仅向训练系统提交一次性任务 | 0 | 每工作空间独立运行时、终端、LSP、调试 |
| 预构建与环境复现 | 仅 3 个仓库模板 + 环境配置元数据；无 `.devcontainer`、无预构建任务/缓存 | 1.0 | Codespaces devcontainer + prebuild；Gitpod prebuild |
| 快照与版本恢复 | 文件内容级 commit/diff/rollback 可用；无运行时/PVC 快照、无保留策略/GC | 2.5 | Gitpod `TakeSnapshot`/`BackupWorkspace` + 卷快照 |
| 多人协作 | 仅单用户归属；无成员、分享、presence、并发控制 | 0.5 | Replit 多人协作；JupyterHub 角色；Live Share |
| Secrets | 环境变量明文存 JSONB 并返回；写入训练 Command；无密钥管理 | 0.5 | Codespaces / Replit Secrets；K8s Secret |
| 端口转发与预览 | 无端口模型、无代理、无临时 URL；仅训练日志 SSE | 0 | code-server `/proxy/<port>`；Gitpod supervisor 端口隧道 |
| 计量与计费 | 无工作空间用量/成本/配额/空闲回收 | 0.5 | Codespaces 计算分钟 + GB-month 存储计费 |
| 与训练联动 | 已有“一键运行实验”+ SSE 日志+取消，但存在配置断链/血缘不准/内联脚本限制 | 3.0 | 可复现实验提交；产物/密钥/配置正确传递 |
| 可观测与测试 | 仅 helper/store/AI assist 单测与前端 API URL 测试；无 E2E/无 IDE 指标审计 | 1.5 | 生产级审计、指标、E2E、回归保障 |

### 0.2 最高优先级问题

1. **P0｜缺真实运行环境**：无工作空间容器、PVC、终端、LSP、调试器，代码只能在编辑器里改，不能在真实环境中“运行/装依赖/调试”。（G-01）
2. **P0｜配置链路是“假配置”**：Workspace/Repo 的 `pythonVersion`、`dependencies`、`env`、`gpu`、`image` 只存储与展示，`buildExperimentLaunch` 完全不读取；模板中的 `requirements.txt` 也不会安装。（G-02）
3. **P0｜Secrets 明文泄露**：环境变量明文存储在 workspace/repository/experiment_run 的 JSONB 中并原样返回；运行实验时拼进 `sh -c` 脚本，最终进入 `TrainingJob.Command`，训练任务详情接口也会返回。（G-03）
4. **P1｜预构建/环境复现缺失**：没有 `.devcontainer/devcontainer.json` 解析、镜像构建、预构建 Job 和缓存。（G-05）
5. **P1｜协作、端口转发、计费全部空白**：单用户 LWW 写入；无端口代理；无资源用量表/预算/展示。（G-07、G-08、G-09、G-10）
6. **P1｜训练联动已有基础但不可信**：当前工作区运行会把 `commitHash` 记成“最近一次提交”，实际运行的是未提交文件快照；“当前工作区”代码未形成可追溯快照产物。（G-11）

### 0.3 测试基线

- 定向执行 `go test ./internal/logic`（`TestNormalizeRepoPath`、`TestMergeRepoSnapshot`、`TestSplitFileLines`、`TestDiffFileLines`、`TestBuildFileDiff`、`TestCollectChangedPathsAndAction`、`TestHelperConversions`、`TestExperimentJobID`、`TestChooseExperimentEntry`、`TestBuildExperimentLaunch*`、`TestMapTrainingPhaseToRunStatus`、`TestAssist*`、`TestValidateAssistHistory`）：**通过**。
- 定向执行 `go test ./internal/store`（Workspace/Repo/RepoFile/Commit/ExperimentRun CRUD）：**通过**。
- 当前无 `IdeView.vue` / `CodeEditor.vue` 组件测试、无 IDE handler/logic 端到端测试、无 E2E；前端与 IDE 相关的测试仅覆盖 `endpoints.test.ts` URL 拼接、`fileTree.test.ts`、`playgroundStream.test.ts`。

---

## 1. 模块现状与调用链

### 1.1 代码地图

| 层 | 文件 | 行数 | 职责 |
|---|---|---:|---|
| 前端页面 | `web/src/views/IdeView.vue` | 1904 | IDE 主界面：文件树、标签页、编辑保存、上传、快速打开、提交/diff/回滚、运行实验弹窗、运行详情与日志、仓库设置 |
| 前端页面 | `web/src/views/WorkspacesView.vue` | 314 | 工作空间 CRUD，环境配置（Python/CUDA 版本、环境变量、其它 JSON） |
| 前端页面 | `web/src/views/ReposView.vue` | 830 | 仓库 CRUD、3 个初始模板（blank / PyTorch 训练 / 推理）、独立环境配置（版本/依赖/env/gpu/image） |
| 前端组件 | `web/src/shared/components/ide/CodeEditor.vue` | 380 | CodeMirror 6 编辑器：10 类语言高亮、片段补全、文档词补全、JSON lint、格式化/查找 |
| 前端组件 | `web/src/shared/components/ide/AiAssistantPanel.vue` | 557 | AI 对话/解释/审查/修复/补全/生成/联网检索；手动应用生成代码 |
| 前端组件 | `web/src/shared/components/ide/IdeFileTree.vue` | 214 | 文件树、重命名/新建/删除、单文本文件上传 |
| 前端组件 | `web/src/shared/components/ide/DiffViewer.vue` | 159 | 提交级文件 diff 展示与回滚 |
| 前端工具 | `web/src/shared/utils/codeFormat.ts` | — | 语言识别（py/js/ts/json/html/css/md/yaml/sql/sh）、基础格式化 |
| 前端 API | `web/src/shared/api/endpoints.ts` | — | 工作空间/仓库/文件/commit/实验运行/AI 助手 REST 封装 |
| 前端路由 | `web/src/router/index.ts:67-69` | — | `/workspaces`、`/repos`、`/ide`，权限分别 `workspaces:view`、`repos:view`、`ide:view` |
| 数据模型 | `internal/model/ide.go` | 69 | `Workspace`、`Repository`、`RepoFile`、`RepoCommit`、`ExperimentRun` |
| 契约 | `proto/ide/v1/ide.proto` | 427 | `IdeService` 27 个 RPC：Workspace/Repo/File/Commit/ExperimentRun/Assist 六组 |
| Handler | `internal/handler/ideworkspacehandler.go` | 102 | 工作空间 CRUD HTTP 入口 |
| Handler | `internal/handler/iderepositoryhandler.go` | 407 | 仓库/文件/commit/实验运行 HTTP 入口 |
| Handler | `internal/handler/aiassisthandler.go` | — | AI 助手配置与调用入口 |
| Logic | `internal/logic/ideworkspacelogic.go` | 106 | 工作空间归属校验与 CRUD |
| Logic | `internal/logic/iderepositorylogic.go` | 602 | 仓库/文件树/版本控制/实验运行提交与状态同步 |
| Logic | `internal/logic/ide_helpers.go` | 579 | 路径校验、快照构建、LCS 行级 diff、入口推断、实验启动脚本组装 |
| Logic | `internal/logic/aiassistlogic.go` | — | AI 助手参数校验、联网检索、Prompt 构建，复用 `Gateway.PlaygroundCall`（L179） |
| Store | `internal/store/ide.go` | 744 | PG 持久化：workspace/repository/repo_file/repo_commit/experiment_run |
| 迁移 | `migrations/029`–`033`、`038`、`040`、`041` | — | 表结构、外键级联、snapshot 列与索引、RBAC 权限 |
| 路由 | `internal/handler/business_routes.go:151-191`、`routes.go:157-192` | — | REST 路由与角色表（`workspaces:view`/`repos:view`/`ide:view`/`ide:write`/`ai:view`/`ai:use`） |

### 1.2 核心调用链

- **编辑保存**：`IdeView.vue` → `apiPut.saveRepoFile` → `RepoSaveFileQueryHandler` → `IDERepositoryLogic.SaveFileAt`（`ensureRepoAccess` + `normalizeRepoPath` + 单文件 1MB 限制）→ `Store.SaveRepoFile`（`repo_file` upsert，无版本号校验）。
- **提交/回滚**：`IdeView.vue` 提交弹窗 → `CreateCommit` → `ListRepoFiles` → `mergeRepoSnapshot` → `Store.CreateCommitSnapshot`（把完整 `path→content` JSON 写入 `repo_commit.snapshot`；与父快照做 diff）；回滚走 `Store.RollbackCommit` 事务：删除仓库全部 `repo_file`、从目标快照逐个插入文件、追加一条 `rollback to <hash>` commit。
- **实验运行**：`IdeView.vue:submitRun`（自动保存脏标签页）→ `POST /repos/:id/experiment-runs` → `IDERepositoryLogic.CreateExperimentRun`（L389–500）→ `buildExperimentLaunch`（L365–545，把文件 base64 内联到 `sh -c` 启动脚本）→ `TrainingLogic.Submit`（L472）→ 创建 `TrainingJob`；运行日志通过 `useLogStream` 连接 `/api/v1/training-jobs/:jobId/logs?rank=0` SSE。
- **AI 助手**：`AiAssistantPanel.vue` → `POST /api/v1/ai/assist` → `AIAssistLogic.Assist`（L82–200）→ 校验 64KB 代码/8KB 上下文/历史条数 → 组装 messages → `Gateway.PlaygroundCall`（L179，非流式）→ 返回 `suggestion`，前端手动“应用/插入”到当前编辑器。

### 1.3 已实现能力 vs 缺失能力

**已实现（真实可用）**

- 工作空间/仓库 CRUD，租户归属校验（`ensureWorkspaceAccess`/`ensureRepoAccess`，非 admin 只能访问自己空间）。
- 虚拟文件系统：文件/目录新建、重命名/移动、删除、单文本文件上传（≤1MB）、下载、快速打开、多标签、未保存离开保护、Ctrl+S/Ctrl+P。
- CodeMirror 6：Python/JS/TS/JSON/HTML/CSS/Markdown/YAML/SQL/Shell 高亮；预置片段 + 当前文档单词补全；JSON 语法 lint；格式化（JSON 美化，其它统一空白/缩进/换行）。
- 文件级版本控制：commit 快照、逐行 diff、统计、回滚（追加回滚 commit，不改写历史）。
- 实验运行：训练/推理类型、历史 commit 选择、模型权重下拉、命令自动推荐、资源/环境配置、超时、取消、SSE 日志、状态同步。
- AI 助手：解释/审查/修复/补全/生成/对话/联网检索，模型选择、温度、max tokens、可带当前选择代码与历史（最多 8 条/28KB 客户端，后端 12 条/32KB）。
- 仓库模板：blank、PyTorch 训练、推理脚本三个模板（含 `train.py`/`infer.py`/`config.yaml`/`requirements.txt`/`README.md`）。

**关键缺失**

- 真实容器工作空间（Pod/Deployment/StatefulSet、PVC、镜像构建、环境初始化、空闲回收）。
- 终端（PTY/WebSocket）、LSP/语义补全/跳转/重命名/调试器、运行配置、任务面板、扩展体系。
- `.devcontainer/devcontainer.json`、预构建 Job/缓存/镜像 digest、依赖安装与环境可复现。
- 运行时/PVC 快照与恢复、快照保留策略/GC/去重。
- 多人成员体系、分享/邀请、角色权限、实时协作（presence/OT/CRDT）、保存并发冲突控制。
- 独立 Secrets 管理与加密、日志脱敏、与平台 API Key 的安全联动。
- 端口发现/转发/临时 URL/公网预览、WebSocket 代理。
- 工作空间用量计量（CPU/内存/GPU/存储/网络）、成本展示、预算硬/软限、空闲自动停机。
- Git 导入/克隆/推送/分支/合并；当前仅为单文件上传 + 仓库内文件快照。
- IDE 专属审计日志、指标、E2E 测试与组件测试。

---

## 2. 七项重点检查结论

### 2.1 工作空间：是否有预构建配置（`.devcontainer/devcontainer.json`）？快照恢复？

**结论：没有。当前是“元数据式环境配置 + 三个代码模板”，不存在 devcontainer、镜像构建、预构建缓存或工作空间运行时快照；只有仓库文件级 commit 快照。**

- 现状证据：
  - `Workspace.Config` 仅来自 `WorkspacesView.vue` 表单字段 `pythonVersion`、`cudaVersion`、`env`、任意 JSON；`internal/logic/ideworkspacelogic.go:34-97` 原样存取，无 schema 校验、无镜像/构建信息。
  - `Repository.Config` 来自 `ReposView.vue:402-434`：`pythonVersion`、`dependencies`、`env`、`gpu`、`image`、任意 JSON；`iderepositorylogic.go:54-130` 仅原样存储。
  - 仓库模板仅在前端 `ReposView.vue:134-315` 写入静态文件；无 `.devcontainer`、`Dockerfile`、预构建任务。
  - 配置与运行断链：`buildExperimentLaunch`（`ide_helpers.go:365-545`）只读取 `er.EnvConfig`（`envCfg := asStringMap(er.EnvConfig)`，L367）以及 `repo.Language`/`repo.Name`，从未读取 `repo.Config` / `workspace.Config`；`IdeView.vue` 的 `freshRunForm`（L794–810）也不从仓库配置预填。`ReposView.vue:719` 和 `IdeView.vue:1665` 却分别宣称“运行实验时也会合并运行配置中的环境变量”“运行实验时会在这里的独立环境中执行”，与代码行为不一致。
  - 模板生成了 `requirements.txt`，但启动脚本只做“解码文件→export env→执行用户命令”（`ide_helpers.go:427-478`），没有 `pip install`/依赖安装步骤。
  - 快照：`Store.CreateCommitSnapshot` 每次把全部文件内容复制到 `repo_commit.snapshot` JSONB（`store/ide.go:411-490`）；回滚只恢复文件（`store/ide.go:573-655`）；无容器文件系统/PVC/卷快照，无快照过期、去重或 GC；并发提交时父 commit 读取未加锁，可能产生分叉（列表按 `created_at DESC, id DESC` 只显示最新一支）。
  - 环境隔离：`ensureWorkspaceAccess` 仅做用户归属校验；无工作空间级 K8s namespace、NetworkPolicy、ResourceQuota、PVC。
- 对标做法：
  - Codespaces：`.devcontainer/devcontainer.json`（devcontainers/spec）+ prebuild（镜像/依赖预构建并缓存）；工作空间生命周期与存储计费分离。
  - Gitpod：`components/ws-daemon/pkg/content/initializer.go:68-125` 按 workspace initializer 恢复 snapshot/prebuild 内容；`components/ws-manager-api/core.proto:24-41,210-272` 提供 `BackupWorkspace`/`TakeSnapshot` 能力。
  - JupyterHub：`Spawner` 抽象出 `start/stop/poll` 与持久卷挂载，由 Hub 管理用户运行时生命周期。
- 改造要点：
  - 定义环境配置 schema（版本化），将 `Repository.Config`/`Workspace.Config` 解析为“运行时规格”（镜像 digest、依赖、env、资源），运行实验与工作空间启动共用同一解析器；在未实现前立即修正误导文案。
  - P1：新增预构建（`.devcontainer` 子集或 `image + setupCommands`）→ K8s Job 构建/缓存镜像或快照 → 记录 digest/状态/日志；P1：运行时卷快照 + MinIO 存储 + 保留策略；保留现有文件 commit 作为源码版本历史，两者独立。
  - 优先级：**P0（先修配置断链 G-02）/ P1（预构建 G-05、运行时快照 G-07）**。

### 2.2 代码编辑：当前 Web IDE 是否真正可用（终端、LSP、补全）还是仅展示？

**结论：编辑功能是真实可用的（不是展示页），但只是“轻量代码编辑器”，不是完整 IDE：没有终端、LSP、语义补全、调试、运行环境；只有本地片段/词补全与 JSON 语法检查。**

- 现状证据：
  - `CodeEditor.vue:52-65` 按扩展名加载 CodeMirror 语言包；`completionSource`（L125–160）提供预置片段与当前文档词频补全（非语义补全）；`jsonLinter`（L162–180）仅对 JSON 做 `JSON.parse` 诊断；`codeFormat.ts:72-92` 的格式化除 JSON 外只是空白/缩进整理。
  - `IdeView.vue:1289-1325` 展示 CodeMirror 编辑器；工具栏只有格式化、查找、撤销、下载、保存；状态栏只有行列号/语言/保存状态/最新提交/文件数/`main`（并非真实分支）。
  - 无 xterm/PTY、无终端后端 RPC、无 LSP、无 WebSocket 依赖（`web/package.json` 仅 CodeMirror 系列，无 xterm/yjs/monaco/vscode；`go.mod` 无 websocket/pty 相关依赖）。
  - `AiAssistantPanel.vue:123-230` 只发送当前文件/选中片段（≤60000 字符；后端上限 64KB），`apiPost.aiAssist` 为非流式请求；应用生成代码需手动点击“替换/插入”，无 diff 预览/自动保存。
  - 测试只覆盖 helper 与 store，未覆盖 `IdeView`/`CodeEditor`。
- 对标做法：
  - code-server：`src/node/routes/vscode.ts:259-269` 通过 WebSocket 代理加载完整 VS Code Web 工作台；`src/node/proxy.ts:4-56` 处理 HTTP/WS 代理与 Cookie 清理；`docs/FAQ.md:413-428` 明确 code-server 是单用户实例，多租户应“一用户一实例/VM”。
  - Gitpod：`components/supervisor-api/terminal.proto:16-64` 提供 `Open/Shutdown/Get/List/Listen/Write/SetSize` 等终端 RPC；`components/ws-manager-api/core.proto:16` 的 `StartWorkspace` 管理工作空间；`components/ws-proxy/pkg/proxy/proxy.go:129-151` 统一代理 IDE 与端口流量。
  - JupyterHub：`Spawner.get_env/get_args/start/stop/poll`（`jupyterhub/spawner.py:1303,1604,1692,1703,1716`）管理用户服务器生命周期。
- 改造建议（避免重复造轮子）：
  - **推荐路线：工作空间数据面直接嵌入 code-server（或 openvscode-server）**，由平台 Kubernetes Controller 启动“每工作空间一 Pod/PVC”，平台代理层负责 JWT/RBAC/成员校验后，将 `/ide/:workspaceId/*`（含 WebSocket 升级）反向代理到该 Pod；这样终端、LSP、调试、扩展、文件搜索、多光标、主题等直接达到主流可用水平。
  - 保留现有 CodeMirror 作为“轻量编辑模式/降级模式/快速修改”与 AI 助手侧栏；不要在 CodeMirror 上从零自研完整 LSP/终端/调试器。
  - 同时补齐交互：流式 AI、diff 预览应用、跨文件搜索、自动保存草稿、保存冲突提示。
- 优先级：**P0（运行环境 G-01）/ P1（编辑器智能 G-12）/ P2（AI 体验 G-13）**。

### 2.3 端口转发：workspace 内服务能否暴露到公网？临时 URL？

**结论：完全不能。当前没有任何端口模型、端口代理、临时 URL 或 WebSocket 转发；仅有训练任务日志的 SSE 读取。**

- 现状证据：
  - `proto/ide/v1/ide.proto` 27 个 RPC 仅覆盖 Workspace/Repo/File/Commit/ExperimentRun/Assist；无 Port/Terminal/Tunnel/Runtime RPC。
  - 前端 `useLogStream` 仅连接 `/api/v1/training-jobs/:jobId/logs?rank=0`；无端口面板/预览窗口。
  - 后端无端口表、无 `httputil.ReverseProxy`/WS 代理；服务仍是普通 go-zero HTTP 服务。
- 对标做法：
  - code-server：`docs/guide.md:328-365` 支持 `/proxy/<port>/` 与 `--proxy-domain` 子域名代理任意端口，复用 code-server 自身认证与代理；`docs/FAQ.md:533-545` 说明 `--disable-proxy` 控制端口代理范围。
  - Gitpod：`components/supervisor-api/port.proto:14-43` 提供 `Tunnel`、`CloseTunnel`、`EstablishTunnel`（双向流）、`AutoTunnel`、`RetryAutoExpose`；`ws-proxy/pkg/proxy/proxy.go:129-151` 安装 workspace IDE 路由与 workspace 端口路由。
  - Codespaces：端口转发支持私有/组织/公开可见性与分享 URL（官方文档 `forwarding-ports-in-your-codespace`）。
- 改造要点：
  - 工作空间运行时确定后，优先复用 code-server 自带 `/proxy/<port>`（内部只需反向代理到 runtime Service，禁止绕过平台鉴权）；平台增加 `port` 模型：`workspace_id, port, protocol, visibility(private|org|public), name, ttl_seconds, created_by`。
  - 为“临时 URL”增加签名 token（HMAC/JWT，短 TTL）+ 可选公开访问开关；代理必须支持 HTTP 与 WebSocket Upgrade、Host/Origin 校验、超时/大小限制、访问审计。
  - UI 增加“端口/预览”面板：当前监听端口、打开预览、复制临时链接、设置可见性/关闭；首版可只允许显式声明端口（配置或 API），后续由运行时 agent 自动发现监听端口。
- 优先级：**P1（G-09）**。

### 2.4 多人协作：是否支持多用户同时编辑同一 workspace？

**结论：不支持。工作空间只有单一 `user_id` 归属，非 owner 访问即 403；无成员/分享/邀请/在线状态/实时协同，保存为“后写覆盖先写”。**

- 现状证据：
  - `model/ide.go:9` `Workspace.UserID`；`ideworkspacelogic.go:63-72` 与 `iderepositorylogic.go:30-51`：`actorIdentity` 非 admin 且 `w.UserID != subject` 直接 `ErrForbidden`；无成员表/角色表（仓库 grep 无 `project_member`/`workspace_member`）。
  - 保存：`Store.SaveRepoFile` 直接 `INSERT ... ON CONFLICT DO UPDATE`（`store/ide.go:238-249`），无版本号/ETag/最后修改时间前置条件；两标签页或两人同时保存，后提交者静默覆盖。
  - 前端无分享/成员/在线状态 UI；`Workspace.UserID` 在 `ListWorkspaces` 按用户过滤。
  - RBAC 仅有粗粒度路由权限 `workspaces:view`/`repos:view`/`ide:view`/`ide:write`，无资源级共享。
- 对标做法：
  - Replit：`docs.replit.com/build/invite-teammates.md` 与 `core-concepts/workspace` 支持邀请队友进入同一项目、共享任务板、多人并行与 Agent 协作。
  - JupyterHub：`jupyterhub/roles.py:14-120` 以角色→scope 模型实现细粒度授权（用户/组/服务）；`spawner.py` 支持每用户独立服务器与可配置隔离。
  - Codespaces：通过 VS Code Live Share 等扩展实现实时协作（平台本体以单用户 Codespace 为隔离单位）。
- 改造要点（分阶段，避免一次性做重）：
  - **阶段 A（P1）**：新增 `workspace_member(workspace_id, user_id, role: owner|editor|viewer)`；工作空间可关联 `project_id`，项目成员可按角色获得权限；支持邀请链接（限时/一次性/可撤销）与成员管理 UI；保存接口加 `If-Match`/`version` 乐观锁，冲突返回 409 并展示 diff；所有成员操作写审计日志。
  - **阶段 B（P2）**：实时协同首选 Yjs（`y-codemirror.next` + WebSocket 服务）接入现有 CodeMirror 编辑面，或直接使用共享 code-server 运行时 + 平台成员 token 代理（需解决 code-server 单用户会话模型，建议一成员一 token 的代理层，不直接共享 cookie）；增加在线成员、光标/选区、评论与 @提醒。
  - 权限与 Secrets 联动：viewer 不可见 Secret 值，editor 可用不可见，只有 owner 可管理 Secret；禁止沿用 Replit 文档中“协作者可见密钥值”的宽松策略，采用更严格的“仅名称可见 + 运行时注入”。
- 优先级：**P1（基础成员与并发控制 G-08）；P2（实时协同编辑 G-16）**。

### 2.5 Secrets：workspace 内环境变量/密钥管理？与平台 API Key 联动？

**结论：没有独立 Secrets 管理；环境变量是明文业务配置，且在实验运行时被拼进 Shell 脚本与训练任务 Command，存在多通道泄露；与平台 API Key 完全未联动。**

- 现状证据：
  - `Workspace.Config.env`、`Repository.Config.env` 为明文 JSON，随工作空间/仓库 GET 接口原样返回；`WorkspacesView.vue`、`ReposView.vue` 用普通文本框展示/编辑，无脱敏、无“只写”。
  - `ExperimentRun.EnvConfig` 保存 `env` 键值（`iderepositorylogic.go:444-463`），模型序列化后随运行列表/详情接口返回。
  - `buildExperimentLaunch` 在 L473 将 `envMap` 以 `export KEY='value'` 写入启动脚本；L519 `Command: []string{"sh", "-c", script.String()}`；`convertTrainingJob`（`traininglogic.go:512-524`）将 `Command` 放入响应并返回训练任务详情。任何可读训练任务/运行记录的用户或运维面都能看到密钥明文；K8s Job spec/日志亦可读取。
  - 无 K8s Secret 创建/引用逻辑，无加密存储、密钥轮换、访问审计、日志脱敏；无平台 API Key 到工作空间的 scoped token 机制。
  - 另有隐私文案风险：`AiAssistantPanel.vue` 空态写“代码不会离开平台推理网关”，但 `AIAssistLogic` 通过 `Gateway.PlaygroundCall` 路由到上游模型 Provider，代码实际会发送给外部模型供应商，需修正表述并提供私有模型/脱敏选项。
- 对标做法：
  - Codespaces Secrets：仓库/用户/组织三级加密 Secret，启动时注入环境变量，值不可回显；官方文档 `managing-secrets-for-your-codespaces`。
  - Replit Secrets：独立 Secrets 面板与环境变量注入，文档明确不同角色的可见性矩阵；应借鉴“集中管理+角色可见性”，但不照搬“协作者可看值”。
  - JupyterHub：`Spawner.get_env`（`spawner.py:1303`）负责在启动用户服务器时注入环境变量；生产环境应通过 K8s Secret 引用而非明文配置。
- 改造要点：
  - 新增 `workspace_secret` 表：`id, workspace_id, name, encrypted_value, key_version, created_by, created_at, updated_at`；使用平台主密钥（KMS/环境变量密钥）做 AES-GCM 信封加密，密文不返回前端；GET 接口只返回名称、更新时间、引用状态。
  - 运行时通过 K8s Secret 挂载 `envFrom`/按需 `secretKeyRef`，训练提交时也通过 Secret 引用；`Command` 中禁止出现任何用户 env 值；日志输出前做已知 Secret 值脱敏扫描。
  - 平台 API Key 联动：为工作空间/项目签发短期、限定 scope 的 token（或引用已有项目 API Key 的 Secret 名称，不下发明文）；训练任务使用项目级 ServiceAccount/Secret，不把 key 写入仓库配置。
  - 前端 Secrets 面板独立于普通环境变量：普通变量可回显，Secret 只写不可读、可覆盖/删除；保存/运行表单中区分“普通 env”和“Secret 引用”。
- 优先级：**P0（G-03）**。

### 2.6 计费：workspace 资源用量（CPU/内存/存储/GPU 时）计量与展示？

**结论：完全没有。当前没有工作空间运行时，因此没有运行时用量；静态文件/快照存储也未计量，无预算、无空闲回收、无成本展示；仅训练任务有静态可选的 `quota.submitQuota`。**

- 现状证据：
  - `ExperimentRun` 无资源用量/成本/计费字段；`model/ide.go` 无额度/用量字段。
  - 无 `usage`/`metering`/`billing` 表或采集逻辑；无 K8s metrics 采集、无 cgroup/GPU 时长统计。
  - `Project` 已有 `CPURequest`/`GPURequest`/`TokenBudget`（`model/project.go`），但 IDE 模块未读取、未校验、未展示；`traininglogic.go:88-90` 只在配置了静态 `quota.submitQuota` 时限制每 submitter Running 任务数。
  - 前端工作空间列表/详情无状态、资源规格、使用时长、预估费用。
- 对标做法：
  - Codespaces：按机器规格计算使用分钟数 + 存储按小时累计 GB-month（官方文档说明存储包括 codespace/prebuild 占用的磁盘空间，按小时累计，见 `about-billing-for-github-codespaces`）。
  - Replit：套餐/credits 计费，Agent/部署等资源消耗计入额度（`docs.replit.com/billing/plans/replit-core`）。
  - JupyterHub：`poll`/idle culler 负责空闲回收与生命周期，Spawner 可配置资源规格与持久卷（`spawner.py`、`docs/reference/spawners.html`）。
- 改造要点：
  - 运行时采集：workspace Pod 注入 `workspace-agent` 或利用 K8s metrics-server / cAdvisor，每 15–60s 采样 CPU（millicore-seconds）、内存（MB-seconds）、GPU（seconds）、PVC/快照存储（bytes-hour），写入 `workspace_usage_hourly`；定价表按资源 SKU 计算金额。
  - 预算/限额：工作空间启动前校验用户/项目配额（最大并发工作空间、CPU/GPU/存储上限）；支持日/月预算软限告警与硬限停机；空闲超时（最后活动/VSCode 心跳/终端输入）自动停止并保留 PVC；为预构建存储单独计量。
  - 展示：工作空间列表卡片显示状态/规格/已运行时长/预估费用；IDE 状态栏显示“本次会话用量/预算余额”；管理端支持按项目/用户聚合。
  - 与训练联动：同一计费口径覆盖训练与推理，实验运行详情展示资源用量；避免“IDE 免费跑 GPU 工作空间”套利。
- 优先级：**P1（G-10）；计费采集应与运行时 MVP 同步设计，不能等上线后再补。**

### 2.7 与训练联动：workspace 内代码一键提交训练任务？

**结论：已有“一键运行实验”且真实调用训练任务，是可复用的核心资产；但目前实现是“把工作区代码 base64 拼进一次性 Shell 命令”，不是从真实工作空间提交，存在配置不生效、血缘标注不准确、密钥明文进入 Command、大小限制与同步性能问题。**

- 现状证据（可用部分）：
  - `IdeView.vue:838-918` 自动保存脏文件、选择 training/inference、commit、命令自动推荐（`guessCommand` L747–770）、权重下拉（`modelVersions`）、workers/GPU/超时/env/镜像、调用 `POST /repos/:id/experiment-runs`；支持取消与 SSE 日志。
  - `chooseExperimentEntry`（`ide_helpers.go:319-361`）按语言/类型自动找 `train.py/main.py/infer.py/index.js/main.go/run.sh`。
  - `CreateExperimentRun`（`iderepositorylogic.go:389-500`）支持幂等 ID、提交失败落库 failed、回填 `trainingJobId`、同步 job phase/MLflow run/logs 入口。
- 关键缺陷：
  1. **配置断链**：`repo.Config`（依赖/env/gpu/image）与 `workspace.Config` 未参与 `buildExperimentLaunch`；`requirements.txt` 不安装；默认镜像固定 `mini-ml-trainer:latest`，忽略仓库配置。
  2. **血缘失真**：未选择 commit 时，先取当前 `repo_file` 快照，随后 L432–438 把 `commitHash` 设为 `ListCommits(...,1,0)[0].Hash`（最近一次 commit）。运行记录展示“基于该 commit”，实际代码可能包含未提交修改，无法按 `commitHash` 复现。
  3. **代码传输方式不可扩展**：每文件 ≤128KB、总计 ≤256KB（`ide_helpers.go:24-25,443-449`）；base64 内联进 `Command`，大仓库不可用、命令体积膨胀、污染训练任务详情；无 artifact URI/摘要。
  4. **密钥泄露**：见 2.5，env 明文拼进 `Command`。
  5. **同步性能/可靠性**：`ListExperimentRuns`（L536–546）对每个 run 调 `syncExperimentRun` → `Store.GetTrainingJob`（N+1 查询），且状态写回失败被吞（L597–599 `_ = err`）；运行列表轮询会放大 DB 压力。
  6. **日志能力有限**：只查看 `rank=0` 单 rank 日志；多 worker 训练缺少按 rank 切换/聚合与日志下载；无运行产物（模型/checkpoint/metrics）展示入口。
  7. **无工作空间上下文**：无法从运行中的工作空间直接提交当前文件系统/已安装环境，只能从 PG 文件快照重新构造 `/workspace`。
- 改造要点：
  - 短期（P0/P1 止血）：让运行解析器统一合并「工作空间默认配置 → 仓库配置 → 本次运行覆盖」；要么真正生效，要么删掉误导文案；提交前对“当前工作区”生成不可变快照（新增临时 commit 或对象存储 artifact + `snapshot_digest`），`commitHash` 只记录真实对应 commit；env/Secret 改走 K8s Secret 引用。
  - 中期（P1）：代码快照存 MinIO（`workspace-artifacts`），训练 Pod 通过 initContainer 下载并校验 digest；或从工作空间 PVC 只读挂载/归档；使用预构建镜像或 `setupCommands` 安装依赖；提交配置（image、deps、env、resources）与工作空间共用 runtime spec。
  - 运行列表批量查询关联训练任务（一次 `IN` 查询或 join），失败可重试并上报指标；日志支持 rank 选择、全量下载与运行详情页。
- 优先级：**P1（G-11，安全部分并入 P0 G-03）**。

---

## 3. 差距清单（按优先级）

> P0 = 阻塞生产可用/安全合规；P1 = 主流云端 IDE 核心能力缺失或重大功能缺陷；P2 = 体验、可观测、质量与可维护性；P3 = 增强能力。

| 编号 | 优先级 | 模块 | 当前状态与代码证据 | 对标目标与参考位置 | 改造方案（可落地） |
|---|---|---|---|---|---|
| G-01 | **P0** | 运行时/Web IDE | 无容器/PVC/终端/LSP/调试；仅 PG `repo_file` + CodeMirror（`CodeEditor.vue`、`model/ide.go`、`proto/ide/v1/ide.proto` 无 Runtime/Terminal RPC） | code-server `src/node/routes/vscode.ts:259-269`、`src/node/proxy.ts:4-56`；Gitpod `components/ws-manager-api/core.proto:16`、`components/ws-proxy/pkg/proxy/proxy.go:129-151`；JupyterHub `jupyterhub/spawner.py:1692-1716` | 新增 `WorkspaceRuntime` 控制面（K8s Deployment/StatefulSet + PVC + Service + NetworkPolicy，每工作空间一实例），Pod 内嵌 code-server；平台 `ide-proxy` 做 JWT/RBAC 校验后反代 HTTP/WS；`IdeView.vue` 增加“启动/停止/重连/iframe 工作台”，保留 CodeMirror 为轻量模式；proto 增加 Start/Stop/Restart/GetRuntime/GetLogs |
| G-02 | **P0** | 配置/训练链路 | `Workspace.Config`/`Repository.Config` 只存不用；`buildExperimentLaunch` 只读 `er.EnvConfig`（`ide_helpers.go:365-545`）；`requirements.txt` 不安装；前端 `freshRunForm` 不预填（`IdeView.vue:794-810`）；文案却声称会合并/独立环境执行（`ReposView.vue:719`、`IdeView.vue:1665`） | devcontainers/spec `devContainer.base.schema.json`；Codespaces devcontainer/prebuild 文档；Gitpod tasks/prebuild 文档 | 建立统一 `RuntimeSpec` 解析：合并 workspace 默认 → repo 配置 → run 覆盖；执行 `pip/uv install -r requirements.txt` 或走预构建镜像；若暂不支持某字段，后端拒绝/前端隐藏并修正文案；补配置优先级单测与集成测试 |
| G-03 | **P0** | Secrets/安全 | env 明文存 JSONB 并随 workspace/repo/run API 返回；`export KEY=...` 写入脚本（`ide_helpers.go:473`），进入 `TrainingJob.Command`（`ide_helpers.go:519`）且训练详情返回 Command（`traininglogic.go:517`）；无 Secret/加密/脱敏/平台 API Key 联动 | Codespaces Secrets 文档；Replit Secrets（可见性矩阵）；JupyterHub `Spawner.get_env`（`spawner.py:1303`）；K8s Secret | 新增 `workspace_secret` 表 + AES-GCM 信封加密；API 只返回名称；K8s Secret `envFrom` 注入；训练 Command 不含用户 env；日志/错误消息脱敏；支持引用/签发 scoped 平台 API Key；增加“任何响应/Command/日志不含明文值”自动化测试 |
| G-04 | **P0** | 隔离/配额 | 无工作空间 K8s namespace/NetworkPolicy/ResourceQuota/PVC；仅单文件 1MB 限制（`iderepositorylogic.go:18,166-178`）；无文件数/总容量/频率限制；用户命令 `rawShell` 任意执行 | JupyterHub 每用户 Spawner/角色（`spawner.py`、`roles.py:14-120`）；code-server 单实例单用户（`docs/FAQ.md:413-428`）；Codespaces 机器规格限制 | 每工作空间独立 ServiceAccount、默认拒绝 NetworkPolicy、CPU/内存/GPU/存储/ephemeral-storage 配额；限制出网与宿主挂载；文件/快照配额与 API 限流；运行时容器非 root、seccomp/AppArmor、禁止 privileged；工作空间与项目资源配额联动 |
| G-05 | **P1** | 预构建/环境 | 仅前端 3 个静态模板（`ReposView.vue:134-315`）；无 `.devcontainer` 解析、无 Dockerfile 构建、无 prebuild Job、无镜像 digest/缓存/状态 | Codespaces prebuilds 文档；devcontainers JSON reference；Gitpod prebuilds 文档；`ws-daemon` initializer prebuild 分支（`initializer.go:68-125`） | 新增 `prebuild` 表与 Job：支持 `.devcontainer/devcontainer.json` 常用字段（image/features/postCreateCommand/remoteEnv 子集）；用 devcontainer CLI 或 Dockerfile 构建并推镜像；记录 digest/耗时/日志/命中率；工作空间启动优先使用预构建镜像；UI 显示“环境就绪/构建中/失败” |
| G-06 | **P1** | 仓库/导入/Git | 仅虚拟文件系统；上传仅单个文本文件（`IdeFileTree.vue:134`、`IdeView.vue:559-581`）；无文件夹/zip/克隆/推送/分支/合并；唯一版本线为文件快照；按钮用 Git 图标但非 Git 协议 | Gitpod configure repositories 文档；Replit 工作空间导入（`core-concepts/workspace`）；code-server workspace/plugin 扩展；GitHub/GitLab 集成 | 增加“从 Git 克隆/导入 zip/文件夹上传/导出 zip”；支持仓库 remote 配置、pull/push（用短期 token）；版本能力至少提供分支/切换/合并或明确降级为“快照历史”并调整 UI 文案；提供 CLI/SDK 导入 |
| G-07 | **P1** | 快照/恢复/存储 | 文件 commit/diff/rollback 可用；无运行时/PVC 快照；每次 commit 存全量文件 JSONB（`store/ide.go:411-490`），无保留/GC/去重；并发 commit 无锁可分支；回滚丢空目录；无草稿恢复 | Gitpod `BackupWorkspace`/`TakeSnapshot`（`core.proto:24-41,210-272`）与 `initializer.go` 恢复；Codespaces 生命周期/存储文档；JupyterHub 持久卷 | 运行时快照：`workspace_snapshot` + MinIO + PVC/卷快照（或 tar 归档），支持恢复为新工作空间；文件快照增加保留策略/压缩/去重/定期清理；commit 用仓库级 advisory lock；每次运行记录 `snapshot_digest` 与 artifact URI |
| G-08 | **P1** | 多人协作 | `Workspace.UserID` 单归属，非 owner 403（`ideworkspacelogic.go:63-72`、`iderepositorylogic.go:30-51`）；无成员/分享/存在/CRDT；`SaveRepoFile` LWW（`store/ide.go:238-249`） | Replit `build/invite-teammates.md`、`core-concepts/workspace`；JupyterHub `roles.py:14-120`；Codespaces 协作文档 | 新增 `workspace_member` + 角色（owner/editor/viewer）+ 邀请链接；关联 `project_id` 复用项目边界；保存加 `version`/ETag 乐观锁与 409 冲突 UI；审计成员操作；二期接 Yjs 实时协同或共享 code-server 会话代理；Secret 仅 owner 管理、viewer 不可见值 |
| G-09 | **P1** | 端口转发 | 无端口模型/代理/临时 URL/WS；只支持训练日志 SSE（`IdeView.vue:1018-1029`） | code-server `docs/guide.md:328-365`（`/proxy/<port>`、`--proxy-domain`）；`docs/FAQ.md:533-545`；Gitpod `supervisor-api/port.proto:14-43` + `ws-proxy/pkg/proxy/proxy.go:129-151` | 先复用 code-server port proxy（经平台反代鉴权）；新增 `workspace_port` 表与“端口/预览”面板；签名临时 URL（短 TTL、可撤销）、private/org/public 可见性、HTTP+WS 代理、Origin/Host 校验与访问审计 |
| G-10 | **P1** | 计量计费 | 无工作空间用量/成本/预算/空闲回收；Project 的 CPU/GPU 配额未接入 IDE；仅训练静态 `quota.submitQuota`（`traininglogic.go:88-90`） | Codespaces 计费文档（计算 + 小时累计 GB-month 存储，含 prebuild）；Replit plans/credits；JupyterHub idle/spawner（`spawner.py:1716`） | 采样 CPU/内存/GPU/存储用量 → `workspace_usage_hourly`；配置 SKU 单价与预算；启动前校验配额、软限告警/硬限停机、空闲自动停止；工作空间卡片与状态栏展示用量/费用；训练/推理共用计费口径 |
| G-11 | **P1** | 训练联动 | 一键运行/SSE 日志/取消可用；但配置断链、`commitHash=最近提交` 与实际快照不符（`iderepositorylogic.go:432-438`）、代码内联 base64 且限 256KB/128KB、env 入 Command、列表 N+1 查询（L536–546）、状态写回失败被吞（L597–599）、仅 rank0 日志 | Gitpod workspace tasks（`docs/configure/workspaces/tasks`）与启动模型；现有 `TrainingLogic.Submit`；K8s Job initContainer/ConfigMap/Secret 最佳实践 | 统一 RuntimeSpec；提交前生成不可变 artifact（MinIO + digest）或真实 commit；K8s Secret envFrom + initContainer 拉取代码 + 预构建镜像；记录 snapshot digest/artifact URI；批量查询训练状态；日志支持 rank 切换/下载；运行详情展示代码版本、镜像、资源用量 |
| G-12 | **P1** | 编辑器智能 | 仅语法高亮、片段+文档词频补全、JSON lint、基础格式化；无 LSP/语义诊断/跳转/重命名/调试；AI 为单文件非流式（`AiAssistantPanel.vue:123-230`、`aiassistlogic.go:82-200`） | code-server 嵌入完整 VS Code（`vscode.ts`、`docs/FAQ.md:149-211` 扩展）；Replit Agent 文档（`docs.replit.com/build/invite-teammates.md` 等） | 通过 G-01 的 code-server 运行时获得 LSP/调试/扩展/终端；CodeMirror 模式补跨文件搜索与语义 lint（可选 LSP WS）；AI 改 SSE 流式、支持多文件上下文与 diff 预览应用；明确数据出境文案 |
| G-13 | **P2** | 前端体验/可维护性 | `IdeView.vue` 1904 行承担布局/快捷键/文件/提交/运行/日志/设置；无终端/端口/成员/用量/主题切换；无 IDE 组件测试；仓库列表仅 50/100 条无分页 | Codespaces / code-server / Replit 的 Workbench 信息架构：活动栏 + 侧栏 + 编辑区 + 底部面板（终端/输出/问题/端口）+ 状态栏 | 拆分 `IdeView.vue` 为 `IdeWorkbench`/`IdeRuntimePanel`/`IdePortsPanel`/`IdeMembersModal`/`IdeSecretsModal`/`IdeUsageCard` 等组件；补工作空间状态与资源卡、骨架屏/错误恢复、暗色主题、拖拽上传/文件夹上传、跨文件搜索、自动保存草稿；加入组件测试 |
| G-14 | **P2** | 可观测/测试/质量 | 无 IDE 审计（谁打开/保存/删除/提交/运行/访问端口）、无指标/追踪、无限流；测试仅 helper/store/AI assist + `endpoints.test.ts`，无 handler/组件/E2E | code-server `/healthz`（`src/node/routes/health.ts`）；JupyterHub 生产测试体系；平台现有 Prometheus/OTel 能力 | 审计事件：workspace/repo/secret/member/port/run 写操作；指标：活跃工作空间、启动耗时、保存/提交耗时、端口代理错误率、AI 延迟/失败率；限流；补 handler/logic 单测、Vitest 组件测试、Playwright E2E 核心链路 |
| G-15 | **P2** | 数据一致性/性能 | `SaveRepoFile` 不做父子路径校验且 LWW；`MoveRepoPath` 先查后改非事务（`store/ide.go:294-327`）；并发 commit 无锁；`ListExperimentRuns` N+1；`syncExperimentRun` 静默失败（`iderepositorylogic.go:597-599`） | 现有 PG 事务能力；K8s/Git 模型对不可变版本与乐观并发的要求 | 文件路径约束（不能以文件为父目录/覆盖目录节点）；保存带版本号或 `updated_at` 条件更新；`MoveRepoPath` 放事务 + 唯一约束冲突映射；commit 加 `pg_advisory_xact_lock(repo_id)`；列表运行批量查询并记录同步失败指标；为文件/快照表加容量监控 |
| G-16 | **P2** | 实时协作 | 无在线成员/光标/评论/共享终端/实时协同编辑；当前为单机式编辑 + 手动保存 | Replit 多人实时协作（`docs.replit.com/build/invite-teammates.md`）；Codespaces 生态 Live Share；Yjs `y-codemirror.next` | 在成员/版本冲突基础上接入 Yjs CRDT（WebSocket 协同服务）或共享 code-server 会话代理；增加在线成员、光标/选区、评论、共享终端；协同操作审计与限流 |
| G-17 | **P3** | 生态/高级增强 | 无扩展市场、工作空间模板市场、GPU/CPU SKU 选择、自定义域名、dotfiles、组织级策略 | code-server 扩展市场/VSIX（`docs/FAQ.md:149-211`）；Codespaces 机器类型/组织策略；Gitpod 组织配置 | 在核心链路稳定后接入 Open VSX/VSIX 安装与白名单；模板市场（devcontainer 模板）；按 SKU 选择资源与定价；自定义域名/端口可见性策略；dotfiles 与个人偏好同步 |

---

## 4. 对标项目参考实现位置（已核实）

| 项目 | 参考位置（已核实 HTTP 200） | 可复用设计 |
|---|---|---|
| GitHub Codespaces（闭源，参考官方文档与开放规范） | `https://containers.dev/implementors/json_reference/`；`https://raw.githubusercontent.com/devcontainers/spec/main/schemas/devContainer.base.schema.json`；`https://docs.github.com/en/codespaces/setting-up-your-project-for-codespaces/adding-a-dev-container-configuration/introduction-to-dev-containers`；`https://docs.github.com/en/codespaces/prebuilding-your-codespaces/about-github-codespaces-prebuilds`；`https://docs.github.com/en/codespaces/developing-in-a-codespace/forwarding-ports-in-your-codespace`；`https://docs.github.com/en/codespaces/managing-your-codespaces/managing-secrets-for-your-codespaces`；`https://docs.github.com/en/codespaces/about-codespaces/understanding-the-codespace-lifecycle`；`https://docs.github.com/en/billing/managing-billing-for-your-products/managing-billing-for-github-codespaces/about-billing-for-github-codespaces` | `.devcontainer` 声明式环境；prebuild 缓存；端口转发可见性；repo/user/org 三级加密 Secrets；按机器规格计算分钟 + 按小时累计 GB-month 存储（含 prebuild）计费；生命周期/空闲超时 |
| Gitpod（Gitpod Classic 代码；README 已注明品牌更名为 Ona） | `components/ws-manager-api/core.proto`（`StartWorkspace` L16、`BackupWorkspace` L24-25、`TakeSnapshot` L39-40、`StopWorkspace` L18-19）；`components/ws-daemon/pkg/content/initializer.go:68-125`（snapshot/prebuild 初始化）；`components/ws-daemon-api/daemon.proto:11-28`（Init/Dispose/TakeSnapshot/Backup）；`components/supervisor-api/terminal.proto:16-64`；`components/supervisor-api/port.proto:14-43`；`components/ws-proxy/pkg/proxy/proxy.go:129-151`；`https://www.gitpod.io/docs/configure/workspaces/workspace-lifecycle`；`https://www.gitpod.io/docs/configure/workspaces/ports`；`https://www.gitpod.io/docs/configure/repositories/prebuilds` | ws-manager 控制面 + ws-daemon 内容/快照 + supervisor（终端/端口隧道）+ ws-proxy 数据面分层；prebuild/snapshot 恢复；IDE 与端口统一路由代理 |
| code-server | `src/node/routes/vscode.ts:259-269`（WS 代理加载 VS Code）；`src/node/proxy.ts:4-56`（HTTP/WS proxy）；`src/node/routes/health.ts`（`/healthz`）；`src/node/cli.ts`；`docs/guide.md:328-365`（`/proxy/<port>`、`--proxy-domain`）；`docs/FAQ.md:413-428`（单用户实例、多租户一用户一 VM/实例）、`:110-211`（扩展市场/VSIX）；`https://raw.githubusercontent.com/coder/code-server/main/docs/guide.md` | 直接复用成熟 VS Code Web 工作台与终端/LSP/扩展；端口代理；单实例单租户边界清晰；健康检查；扩展安装机制 |
| JupyterHub | `jupyterhub/spawner.py`（`get_env` L1303、`get_args` L1604、`start` L1692、`stop` L1703、`poll` L1716）；`jupyterhub/user.py`（`spawn` L850、`stop` L1170）；`jupyterhub/roles.py:14-120`（角色→scope、授权）；`https://jupyterhub.readthedocs.io/en/stable/reference/spawners.html` | 可插拔 Spawner（每用户/工作空间运行时生命周期 start/stop/poll）；持久卷；角色/scope 细粒度 RBAC；认证与代理分离；空闲 polling/回收 |
| Replit（闭源，产品/交互参考） | `https://docs.replit.com/build/invite-teammates.md`（邀请队友/共享任务板/并行）；`https://docs.replit.com/core-concepts/workspace`（云端工作空间、实时预览、导入）；`https://docs.replit.com/core-concepts/project-editor/app-setup/secrets`（Secrets 可见性矩阵）；`https://docs.replit.com/billing/plans/replit-core`（套餐/credits） | 极简 Workspace 心智、即时预览、多人邀请与并行任务、Secrets 集中管理、套餐/用量透明；注意其“协作者可见 Secret 值”策略不应照搬 |

> 说明：Gitpod Classic 已更名为 Ona，README 声明“不再推荐此版本”，且 Classic 按量付费已于 2025-10-15 日落；本文仅借鉴其开源组件架构模式，不复制其商业/运维前提。

---

## 5. 目标架构与落地改造方案

### 5.1 推荐路线（明确取舍）

**推荐：不自研完整 IDE 数据面，采用“code-server 工作空间运行时 + 平台自研控制面”。**

- **数据面**：每个工作空间一个 Kubernetes 运行时（Pod/StatefulSet + PVC），运行 code-server 官方/内部加固镜像；直接获得终端、LSP、调试、扩展、文件搜索、主题、端口代理等能力。
- **控制面（平台自研）**：身份/RBAC、工作空间成员、环境规格解析、预构建 Job、运行时快照、Secrets、资源配额、计量计费、审计与训练提交联动。
- **前端**：`IdeView.vue` 升级为 Workbench：左侧文件树/仓库信息，中间嵌入运行时 IDE（iframe，走同源反代路径 + 短期票据）或 CodeMirror 轻量模式，右侧/底部为 AI、运行记录、端口、用量；WorkSpaces/Repos 页面增加运行时状态、环境预构建状态与用量卡片。
- **为什么**：在 CodeMirror 上补 LSP/终端/调试/扩展的成本远高于直接集成 code-server，且难以对齐主流体验；平台差异化在 ML 训练联动、配额计费、企业权限与审计，不在编辑器内核。

### 5.2 目标架构（逻辑视图）

```
Browser (IdeView / Workspaces / Repos)
  │  HTTPS + JWT
  ▼
API Server (go-zero)
  ├─ IDE REST/RPC: Workspace / Repo / File / Commit / ExperimentRun / Assist（现有，保留并扩展）
  ├─ 新增: Runtime / Snapshot / Port / Secret / Member / Usage / Prebuild / Import
  ├─ IDE Proxy: /ide/:workspaceId/*  → 校验成员与角色 → 反代 runtime Service（HTTP + WebSocket）
  │              /ide/:workspaceId/ports/:port/* → 校验 port 可见性/签名 → 反代
  ├─ Workspace Controller (复用 internal/k8s client-go)
  │      reconcile: PVC + Pod(code-server + workspace-agent) + Service + NetworkPolicy + Secret
  │      lifecycle: Start/Stop/Restart/IdleStop/TTL；Prebuild Job
  ├─ Artifact/Snapshot: MinIO（代码 artifact、PVC 快照、预构建缓存）+ PG 元数据
  ├─ Metering: workspace-agent / K8s metrics → workspace_usage_hourly → 预算/账单
  └─ Training: 现有 TrainingLogic.Submit ← RuntimeSpec + Artifact + K8s Secret（不再内联 env/代码）
```

### 5.3 数据模型增量（建议 `migrations/042_ide_runtime.sql` 起，分迁）

| 表/变更 | 关键字段 | 用途 |
|---|---|---|
| `workspace` ALTER | `project_id, status, image, resources JSONB, idle_timeout_seconds, last_active_at, version` | 运行时状态、项目归属、资源规格、空闲回收、乐观锁 |
| `workspace_member` | `workspace_id, user_id, role(owner/editor/viewer), created_at`，唯一约束 | 协作成员与资源级 RBAC |
| `workspace_snapshot` | `id, workspace_id, kind(file/volume/image), uri, digest, size_bytes, created_by, expires_at` | 文件/运行时快照元数据与保留策略 |
| `workspace_secret` | `id, workspace_id, name, encrypted_value, key_version, created_by, updated_at`，唯一(`workspace_id,name`) | 独立 Secret 管理（API 不返回密文/明文） |
| `workspace_port` | `id, workspace_id, port, protocol, visibility, name, ttl_seconds, created_by` | 端口声明与临时访问控制 |
| `workspace_usage_hourly` | `workspace_id, hour, cpu_millis_seconds, memory_mb_seconds, gpu_seconds, storage_bytes_hour, estimated_cost` | 按小时聚合计量与计费 |
| `prebuild` | `id, repo_id, commit_hash, config_digest, image_ref, status, logs_uri, started_at, finished_at` | 预构建任务与缓存索引 |
| `experiment_run` ALTER | `workspace_id, snapshot_digest, artifact_uri, usage JSONB` | 运行血缘与用量；`commit_hash` 仅记录真实 commit |

### 5.4 文件级改造清单

**后端（Go）**

- 新增 `internal/k8s/workspace_controller.go`、`workspace_types.go`：生成/更新/删除工作空间 PVC、Pod（code-server + workspace-agent 边车）、Service、NetworkPolicy、K8s Secret；提供状态查询/事件订阅；复用现有 `internal/svc.ServiceContext.K8s` 与 `config.yml` 的 `k8s.namespace`。
- 新增 logic：`internal/logic/ide_runtime_logic.go`（启动/停止/重启/状态/空闲回收）、`ide_snapshot_logic.go`、`ide_secret_logic.go`、`ide_member_logic.go`、`ide_metering_logic.go`、`ide_prebuild_logic.go`、`ide_port_logic.go`。
- 新增 store：`internal/store/ide_runtime.go`（或按域拆分 `ide_secret.go`、`ide_member.go`、`ide_usage.go`），配套迁移 `042_ide_runtime.sql`、`043_ide_collaboration.sql`、`044_ide_metering.sql`。
- 新增 handler：`internal/handler/ideruntimehandler.go`、`ideproxyhandler.go`（HTTP/WS 反代；使用 `net/http/httputil.ReverseProxy` + `Upgrade` 支持，校验 JWT/成员/端口可见性/Origin）、`idesecrethandler.go`、`idememberhandler.go`、`ideusagehandler.go`、`ideprebuildhandler.go`。
- 修改现有文件：
  - `internal/logic/ide_helpers.go`：抽取 `RuntimeSpec` 解析器与 `buildExperimentLaunch` 复用；移除 `export` 明文 env；代码改为 artifact 引用；
  - `internal/logic/iderepositorylogic.go`：commit 血缘修正、批量同步 run 状态、配置合并；
  - `internal/store/ide.go`：保存版本条件、路径父子校验、Move 事务、advisory lock、快照保留；
  - `proto/ide/v1/ide.proto`、`internal/handler/business_routes.go`、`routes.go`、`internal/auth/route_permissions.go`、swagger：新增 Runtime/Snapshot/Port/Secret/Member/Usage/Prebuild/Import RPC/路由与权限（`workspaces:manage`、`secrets:write`、`members:write` 等）。
- 配置：`configs/config.yml` 新增 `ide:` 段（runtime 镜像固定 digest、namespace、默认 CPU/内存/超时、空闲 TTL、每用户最大工作空间数、预构建 registry/缓存、`proxyDomain`、计量采样间隔、SKU 单价）。

**前端（Vue3/TS）**

- `web/src/views/IdeView.vue` 拆分：`IdeWorkbench.vue`、`IdeRuntimePanel.vue`（启动/停止/运行状态）、`IdePortsPanel.vue`、`IdeMembersModal.vue`、`IdeSecretsModal.vue`、`IdeUsageCard.vue`；保留 `CodeEditor.vue`/`AiAssistantPanel.vue`。
- 工作空间/仓库页面：`WorkspacesView.vue` 增加状态/规格/用量/空闲策略；`ReposView.vue` 增加预构建状态、Git/zip 导入、环境配置 schema 校验与“配置是否生效”提示。
- 新增 iframe 工作台：使用短期 ticket 加载 `/ide/:workspaceId/?ticket=...`，禁用未授权嵌入；处理 WebSocket 重连、运行时停止/重建提示。
- API/类型：`web/src/shared/api/endpoints.ts`、`web/src/shared/types` 增加 runtime/snapshot/port/secret/member/usage/prebuild/import 接口；AI 助手改 SSE 流式与 diff 应用。
- UX：活动栏 + 侧栏 + 编辑区 + 底部面板（终端/输出/问题/端口）；空态/加载/错误/断线重连；暗色主题；响应式；键盘可达性；用量/预算状态栏。

**测试**

- 单测：RuntimeSpec 解析与合并优先级、Secret 加密/不泄露、路径约束、保存版本冲突、commit 锁、计费聚合、权限矩阵。
- 集成：K8s 假客户端（envtest/fake client）验证工作空间 reconcile/停止/空闲回收；代理鉴权与 WS Upgrade；MinIO 快照恢复。
- 前端：Vitest 覆盖 IdeView 关键交互、iframe 消息/断线态、端口面板、成员/Secret 表单；Playwright E2E：创建工作空间 → 启动 → 打开终端 → 编辑保存 → 提交 → 运行实验 → 查看日志 → 端口预览 → 邀请成员 → 查看用量。
- 安全回归：响应体中不出现 Secret 明文；`TrainingJob.Command` 不含 env；非成员访问 403/404；端口临时 URL 过期/撤销；跨工作空间隔离。

### 5.5 七项能力目标行为定义（验收口径）

1. **预构建/快照**：支持 `.devcontainer/devcontainer.json`（首版 image/features/postCreateCommand/remoteEnv 子集）或 `image + setupCommands`；首次 prebuild 可缓存为镜像/快照；新工作空间 P95 启动 ≤60s（命中预构建 ≤15s）；可对运行时卷创建快照并在新工作空间恢复；文件版本历史保留。
2. **Web IDE 可用性**：终端可交互、LSP 补全/诊断/跳转、支持常用语言和扩展安装；文件保存/自动保存、断线重连；Monaco/CodeMirror 轻量模式可降级。
3. **端口转发**：列出监听/声明端口；支持打开预览、生成短 TTL 临时 URL（private/org/public）、HTTP+WS、撤销与访问审计。
4. **多人协作**：成员/角色/邀请链接；同工作空间多用户访问控制；保存冲突可见；在线成员/光标（P2）；操作审计。
5. **Secrets**：独立面板只写不读；运行时 K8s Secret 注入；训练与工作空间共用；不进入 API 响应/Command/日志；平台 API Key 可引用但不落盘明文。
6. **计费**：工作空间列表/状态栏显示 CPU/内存/GPU/存储用量与预估费用；支持预算软限告警与硬限停机；空闲自动停止并保留 PVC；计费数据可按项目/用户导出。
7. **训练联动**：从工作空间可一键提交训练/推理；使用真实 commit/artifact digest，镜像与环境配置确定可复现；训练任务日志多 rank/可下载；运行详情展示代码版本、镜像、资源与用量；不再依赖内联 base64 脚本。

---

## 6. 实施路线图与验收

| 阶段 | 建议周期 | 范围与对应差距 | 关键交付与验收 |
|---|---|---|---|
| 阶段 0：止血与诚实化 | 3–5 天 | G-02、G-03（最小安全修复）、G-11（血缘/配置）、G-15 关键项 | 修正文案；统一 RuntimeSpec 或明确禁用未支持字段；移除 `Command` 中的用户 env；运行记录写入真实 `snapshot_digest`；补对应单测；Secret 扫描测试通过 |
| 阶段 1：真实 IDE MVP | 2–3 周 | G-01、G-04、G-09（基础）、G-12 基础 | K8s 工作空间 CRUD/启动停止；code-server 工作台内嵌 + 终端/LSP 可用；PVC/NetworkPolicy/ResourceQuota；单文件/仓库配额与限流；启动/停止审计与状态展示；核心 E2E 通过 |
| 阶段 2：环境与存储 | 2–3 周 | G-05、G-06、G-07、G-09 完整 | `.devcontainer`/setupCommands 预构建 Job + 缓存；Git/zip 导入导出；MinIO 运行时快照/恢复/保留策略；端口面板 + 临时 URL + WS 代理；预构建命中率/启动耗时指标 |
| 阶段 3：协作与计费 | 2–3 周 | G-08、G-10、G-13 | 成员/角色/邀请、version 乐观锁与 409 冲突 UI；`workspace_usage_hourly` 采集与展示；预算告警/硬限/空闲回收；工作空间/仓库页面用量卡；权限/计费 E2E |
| 阶段 4：体验与生产化 | 持续 | G-12 完整、G-13、G-14、G-16 | 实时协同（Yjs 或共享会话）；AI SSE 流式 + diff 应用；拆分前端组件；审计/指标/追踪/告警；Vitest+Playwright 全覆盖；压测与故障演练（K8s 重启、MinIO 故障、代理断线） |

**上线门槛（Definition of Done）**

- 所有 P0 清零；P1 至少完成 G-01/G-02/G-03/G-05/G-07/G-08/G-09/G-10/G-11 并通过验收。
- 安全：任何 API 响应、日志、训练任务 Command/spec 中不出现用户 Secret 明文；跨租户/跨工作空间访问全部 403/404；端口代理不可绕过鉴权。
- 数据：运行记录可通过 `commit/snapshot_digest/artifact_uri` 精确复现；工作空间恢复后文件/PVC 内容校验一致；并发保存/提交不静默丢数据。
- 质量：`go test -race ./...`、前端 `npm test`/`vue-tsc`/`vitest`/`vite build` 通过；核心 E2E 6 条链路通过；关键 API P95 延迟与启动耗时达标；无 P0/P1 安全审计问题。

---

## 7. 风险提示与边界

1. **不要继续在错误文案上叠加功能**：当前“独立环境配置/合并环境变量/挂载 `/workspace`”等表述与实际行为不符，会直接损害用户信任；阶段 0 必须先修正或实现。
2. **不要把 code-server 直接裸露到公网**：必须经平台反代鉴权，关闭/限制其自带登录或使用短期 ticket + 反向代理隔离；运行时 Pod 禁止 privileged、限制宿主挂载、默认拒绝出网。
3. **Secret 与协作的耦合风险**：一旦开放多人协作，必须先做 Secret 值隔离与角色权限，否则任何协作者可通过运行任务读取明文；禁止照搬“协作者可看 Secret 值”的产品策略。
4. **计量必须与运行时同步上线**：若先上线 GPU/CPU 工作空间、后补计量，会出现无法回收的资源成本；阶段 1 即应记录原始用量事件，阶段 3 完成计费展示/预算。
5. **Gitpod 参考边界**：Gitpod Classic 已更名 Ona 并停止按量付费，仅参考其 `ws-manager/ws-daemon/supervisor/ws-proxy` 架构模式；不要依赖其产品路线或外部托管服务。
6. **范围控制**：本轮为只读审计，未修改源码；落地时严格遵循项目既有约束（不一次性重写、不删除旧功能、改动集中在 IDE 域与必要 K8s/迁移/路由，测试先行，保留历史未提交改动）。

---

## 8. 附录：核心证据索引

| 结论 | 证据位置（当前仓库） |
|---|---|
| 无运行时/终端/端口/LSP RPC | `proto/ide/v1/ide.proto:16-54`；`web/package.json`（无 xterm/yjs/monaco）；`go.mod`（无 websocket/pty） |
| 编辑器真实能力与边界 | `web/src/shared/components/ide/CodeEditor.vue:52-180`；`web/src/shared/utils/codeFormat.ts:72-92` |
| AI 助手非流式/单文件 | `web/src/shared/components/ide/AiAssistantPanel.vue:123-230`；`internal/logic/aiassistlogic.go:14-25,82-200` |
| 配置只存不用 | `internal/logic/ide_helpers.go:365-545`（仅 `er.EnvConfig`、`repo.Language/Name`）；`internal/logic/iderepositorylogic.go:54-131`；`web/src/views/IdeView.vue:794-810`；误导文案 `web/src/views/ReposView.vue:719`、`web/src/views/IdeView.vue:1665` |
| env 明文进入训练 Command | `internal/logic/ide_helpers.go:459-478,515-528`；`internal/logic/traininglogic.go:512-524` |
| 文件 commit/快照/回滚 | `internal/store/ide.go:411-490,573-655`；`internal/logic/iderepositorylogic.go:258-366` |
| 运行血缘/同步缺陷 | `internal/logic/iderepositorylogic.go:413-438,536-546,567-599` |
| 单用户归属与 LWW | `internal/model/ide.go:8-15`；`internal/logic/ideworkspacelogic.go:63-72`；`internal/logic/iderepositorylogic.go:30-51`；`internal/store/ide.go:238-249` |
| 文件数量/单文件限制 | `internal/logic/iderepositorylogic.go:18,166-178`；`web/src/views/IdeView.vue:559-581` |
| 测试现状 | `internal/logic/ide_helpers_test.go`（13 个测试）；`internal/store/ide_test.go`（5 个 CRUD 测试）；`internal/logic/aiassistlogic_test.go`；`web/src/shared/api/endpoints.test.ts` |