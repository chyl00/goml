# 在线 IDE 代码工作空间模块使用说明

> 版本：v0.8.3（2026-12-30） · 适用读者：研究生 / 算法工程师 / 开发 / 测试 / 运维
>
> 本版更新：IDE AI 助手交互重构——输入框支持选取代码片段、引用代码文件；解释/审查/修复/生成改为后端下发的内置技能；代码补全内置于编辑器（自动补全 + `Ctrl+Space` 触发 AI 补全，不作为技能动作）；联网检索改为输入框开关（开启时检索结果注入模型输入，关闭时仅发送聊天框内容与代码上下文）。交互保护：切换代码仓库/关闭未保存标签前二次确认，清空对话需确认；IDE 训练日志统一使用 `LogViewer`（自动跟随、上滚暂停、复制/下载、重试，512KB 截断）。本版补充：环境变量改为 KeyValue 行编辑、额外参数/其它配置收进高级折叠区、仓库设置结构化表单；AI 面板偏好持久化且窄屏默认折叠；移除状态栏伪 `main` 分支；离开编辑器改用站内确认；`IdeView` 纳入 `keep-alive` 保留未保存标签与对话上下文。基础能力：CodeMirror 6 编辑器、内容级 diff 与快照回溯、仓库独立依赖/环境配置、多工作空间切换、真实 TrainingJob 实验运行链路（迁移 `migrations/040_ide_workspace_enhancements.sql`）。

---

## 1. 模块总览

在线 IDE 代码工作空间模块在现有多租户机器学习平台上提供“写代码 → 存版本 → 跑实验 → 用 AI 辅助”的闭环，包含三个页面入口（AI 助手内嵌在 IDE 页面内）和一组后端接口。

| 子模块 | 核心能力 | 前端入口 | 对标 |
|---|---|---|---|
| 工作空间 | 一个用户多个独立工作空间；每个空间可配置 Python/CUDA/环境变量 | `/workspaces` 工作空间 | GitHub Codespaces / Project |
| 代码仓库 | 每个工作空间下多个仓库，文件、依赖配置、运行环境完全隔离 | `/repos` 代码仓库 | GitHub Repo |
| 在线 IDE | 多标签代码编辑、语法高亮、补全、格式化、搜索、文件树管理 | `/ide?repo=<repoId>` | VS Code |
| 版本控制 | 文件快照 commit、历史查看、内容级差异对比、回滚生成新 commit | IDE 内「版本」面板 | Git |
| 实验运行 | 选择权重与参数，一键创建真实训练任务并查看日志/状态/取消 | IDE 内「运行」面板 | SageMaker Studio |
| AI 辅助 | 内置技能（解释/审查/修复/生成）、对话、输入框引用代码片段与仓库文件、编辑器内置代码补全（含 AI 补全）、联网检索开关，接入平台推理网关与用户自定义 API 模型 | IDE 右侧 AI 助手面板（`/ai-assist` 重定向 `/ide`） | Copilot / Cursor |

### 1.1 整体架构（逻辑视图）

```text
┌──────────────────────────────── 浏览器（Vue 3 + Ant Design Vue）───────────────────────────────┐
│ WorkspacesView       ReposView                        IdeView（含 AI 助手右侧面板）           │
│   │                    │                     │                                 │              │
│   └────────────┬───────┴──────────┬──────────┴──────────────┬──────────────────┘              │
│                ▼                  ▼                         ▼                                 │
│        shared/api/endpoints.ts（统一 API 封装）   shared/components/ide/*                     │
│                │                                CodeEditor / IdeFileTree / DiffViewer /        │
│                │                                AiAssistantPanel                               │
│                ▼                                                                              │
│        shared/utils/{fileTree,codeFormat,markdownCode}.ts + shared/types                     │
└──────────────────────────────────────────┬────────────────────────────────────────────────────┘
                                           │ HTTPS / JSON + SSE（/api/v1/...）
┌──────────────────────────────────────────▼────────────────────────────────────────────────────┐
│                               Go 后端（go-zero，分层 handler → logic → store → model）          │
│ handler/routes.go（JWT 鉴权 + RBAC 权限码路由表 + 限流 + 读审计）                               │
│   ├─ ideworkspacehandler.go  工作空间 CRUD                                                    │
│   ├─ iderepositoryhandler.go 仓库 / 文件 / 版本 / 实验运行                                     │
│   └─ aiassisthandler.go      AI 助手配置 / 调用；用户自定义 AI Provider CRUD                        │
│ logic/                                                                                         │
│   ├─ ideworkspacelogic.go    空间归属校验、配置归一化                                          │
│   ├─ iderepositorylogic.go   仓库隔离、文件校验、commit/diff/rollback、运行与训练任务同步         │
│   ├─ ide_helpers.go          路径规范化、LCS 行级 diff、实验启动脚本与 TrainingJob 构造          │
│   ├─ aiassistlogic.go        动作校验、提示词组装、多轮历史、模型解析、降级 warning               │
│   └─ ai_websearch.go         Bing RSS 检索与结果解析（失败降级，兼容 DDG）                       │
│ store/ide.go + store/task.go  PostgreSQL 持久化（repo_commit.snapshot、user_ai_provider 等）     │
└──────────────┬──────────────────────────────┬──────────────────────────────┬──────────────────┘
               ▼                              ▼                              ▼
    PostgreSQL（迁移 040、046）       TrainingLogic → 训练任务/K8s     AI Gateway / 用户 AI Provider
```

### 1.2 核心数据流

1. **文件保存**：`IdeView` → `PUT /api/v1/repos/:id/file?path=...` → `IDERepositoryLogic.SaveFileAt`（归属校验 + `normalizeRepoPath` + 1MB 限制）→ `store.SaveRepoFile`（UPSERT）。
2. **提交与差异**：`POST .../commits` → 读取仓库全部文件生成 `snapshot`（path → content）→ `CreateCommitSnapshot`（sha256 前 12 位 hash、parent 链、自动计算 added/modified/deleted，无变化返回 `ErrNoChanges`）。`GET .../commits/:hash/diff` 对比父快照，`buildFileDiff` 产出逐行 `equal/add/del`。回滚 = 恢复工作区文件 + 追加一条新 commit，不改写历史。
3. **实验运行**：`POST .../experiment-runs` → 校验 repo 归属与运行 ID 幂等 → 取指定 commit 快照（或工作区）→ `buildExperimentLaunch` 将代码 base64 内联到 `sh -c`，在 `/workspace` 还原并注入 `MODEL_WEIGHT` / `IDE_RUN_ID` / `IDE_REPO_ID` / 自定义 env，超参写入训练配置 YAML → 调用 `TrainingLogic.Submit` 创建真实训练任务并回填 `trainingJobId` → 之后读取/列表时从训练任务同步状态与诊断信息。
4. **AI 辅助**：`POST /api/v1/ai/assist` → 校验动作、代码/引用文件与长度限制 → `webSearch=true` 时联网检索（默认 Bing RSS，结果注入 system prompt，失败仅写 warning 不阻塞；关闭时不检索）→ 组装 system/user/history 消息（`references` 引用文件内容拼接进 user prompt）→ 通过推理网关真实调用 LLM → 返回代码建议、解释、模型、token/成本、来源与警告。

---

## 2. 快速开始（Web 界面）

> 前置条件：先登录平台。写操作（创建/修改/删除/提交/运行）需要 `ide:write` 权限，读取需要 `ide:view`（工作空间/仓库列表也接受 `workspaces:view`、`repos:view`），AI 调用需要 `ai:use`；`admin` 角色全通并可跨用户访问。

1. **创建工作空间**：进入「工作空间」→ 新建，填写名称，按需配置 Python 版本、CUDA、环境变量（KEY/VALUE）或其他 JSON 配置。
2. **创建代码仓库**：进入「代码仓库」→ 选择所属工作空间 → 新建仓库。可选模板：
   - 空白仓库：从零编写；
   - PyTorch 训练模板：生成 `train.py`、`config.yaml`、`requirements.txt`、`README.md`，支持 `MODEL_WEIGHT` 恢复权重与 checkpoint 保存；
   - 推理脚本模板：生成 `infer.py`、`requirements.txt`、`README.md`，使用 `MODEL_WEIGHT` 执行推理。
   仓库拥有独立环境配置（Python 版本、依赖列表、环境变量、GPU、镜像），并附带 `framework` 等扩展 JSON。
3. **进入 IDE**：在仓库卡片点击「打开 IDE」，进入 `/ide?repo=<repoId>`。
4. **编写代码**：左侧文件树新建/建目录/重命名/移动/删除/上传；编辑器支持多标签、语法高亮、内置代码补全（输入时弹出本地片段/文档词补全，`Ctrl+Space` 可触发 AI 补全建议，回车采纳）、搜索、格式化（`Shift+Alt+F`）、保存（`Ctrl+S`）；`Ctrl/Cmd+P` 快速打开文件。
5. **提交版本**：点击「提交」，填写说明后生成快照 commit；在「版本」面板查看历史、打开差异抽屉、对任意历史版本执行回滚（会追加新 commit）。
6. **一键运行实验**：点击「运行」，选择训练/推理、实验名称、commit、模型权重、启动命令、lr/epochs/batch_size 等参数、镜像/worker/GPU/超时/环境变量，提交后生成真实 TrainingJob，可查看运行状态、阶段诊断、日志流（SSE）并支持取消与克隆。
7. **AI 辅助**：在 IDE 右侧打开 AI 助手，选择平台模型或自己接入的 API 模型；在输入框中选取代码片段（编辑器选区自动附加，或点「选取片段」按行范围选择）并点「引用文件」选择仓库文件；点击「内置技能」（解释代码/审查代码/修复错误/生成代码）或直接对话；输入框底部「联网检索」开关控制是否把实时检索结果加入模型输入；生成结果中的代码块可一键插入或替换选区；原 `/ai-assist` 路径重定向到 `/ide`，不再有独立页面。

---

## 3. 界面使用说明

### 3.1 工作空间（`/workspaces`）

- 展示当前用户的工作空间卡片，点击进入仓库列表；支持创建、编辑、删除。
- 环境配置表单：Python 版本、CUDA 版本、环境变量键值对、其他 JSON 配置。
- 环境变量 key 仅允许 ASCII 字母、数字、下划线，且不能以数字开头（前后端一致校验）。

### 3.2 代码仓库（`/repos`）

- 顶部可切换工作空间，仓库卡片展示名称、语言、描述、模板来源与独立环境摘要。
- 新建仓库支持 3 种模板；创建后若模板文件写入失败，会提示“仓库已创建但模板文件写入失败”，可进入 IDE 手动新建。
- 编辑仓库可修改名称、描述、语言以及独立环境配置（Python/CUDA/依赖/环境变量/GPU/镜像/其他 JSON）。

### 3.3 IDE 编辑器（`/ide`）

| 能力 | 说明 |
|---|---|
| 多标签编辑 | 同时打开多个文件，未保存状态有标记；关闭前提示未保存修改 |
| 语法与体验 | CodeMirror 6，按文件扩展名自动切换语言、行号、括号匹配、缩进（Python 4 空格，其余 2 空格）、JSON lint |
| 补全与搜索 | 输入触发补全；支持搜索面板（大小写/正则等由 CodeMirror 提供） |
| 格式化 | `Shift+Alt+F` 或工具栏按钮（Python/JS/TS/JSON/Go 等按项目内 `codeFormat` 规则） |
| 保存 | `Ctrl/Cmd+S` 或工具栏保存；保存后同步刷新文件树与未保存统计 |
| 文件树 | 新建文件、新建目录、重命名/移动、删除、上传本地文件；目录树由 `fileTree.ts` 构建 |
| 快速打开 | `Ctrl/Cmd+P` 弹出文件搜索框 |
| 上传限制 | 单文件 ≤ 1MB（后端 `maxRepoFileBytes`） |
| 路径规则 | 仅允许仓库内相对路径；拒绝绝对路径、`..` 及越界段；路径自动规范化 |

### 3.4 版本控制

- **提交**：自动捕获仓库全部文件形成快照，无需手工勾选文件；与上一版本相比无变化时提示“没有可提交的变更”。
- **历史**：展示 hash、提交说明、作者、时间；列表接口省略 snapshot 以控制响应体。
- **差异对比**：抽屉中按文件展示新增/修改/删除、逐行 `equal/add/del` 与统计（文件数/新增行/删除行）。
- **回滚**：将工作区文件恢复到目标 commit 内容并追加新 commit（历史只增不改写）；目标内容与当前完全一致时返回参数错误。

### 3.5 实验运行

「运行」弹窗字段：

| 字段 | 说明 |
|---|---|
| 类型 | `training` 或 `inference` |
| 实验名称 | 写入 `params.name`，同时作为训练任务名称与运行列表显示名 |
| 版本 | 可选指定 commit；留空时使用当前工作区文件，并记录最新 commit hash |
| 模型权重 | 可选，注入环境变量 `MODEL_WEIGHT`，并可从「模型版本」中选择已有版本 |
| 启动命令 | 可选；留空时后端按仓库语言/类型自动探测入口（如 `train.py`、`main.py`、`python` / `go run .`） |
| 超参 | `lr`、`epochs`、`batch_size` 及额外 JSON 参数；除 `command`/`name` 外写入训练配置 YAML |
| 环境配置 | 镜像、workers（1–100）、gpuPerWorker（≥0）、超时（0–86400 秒）、额外环境变量、实验名等 |

运行行为：

- 运行 ID 为幂等键；重复提交同一 ID 会返回既有记录（属于其他仓库时拒绝）。
- 创建前若工作区有未保存修改且未指定 commit，会先自动保存。
- 后端真实调用 `TrainingLogic.Submit` 创建训练任务，成功时返回 `trainingJobId`；提交失败会保留 `status=failed` 的运行记录并在 `result.error` 记录原因。
- 运行状态由训练任务阶段映射：`running → running`；`succeeded/completed → completed`；`failed/cancelled/timedout → failed`；其余为 `pending`。
- 支持日志 SSE、手动刷新与自动轮询、运行详情抽屉、取消运行、克隆历史运行配置。

### 3.6 AI 助手

- **内置技能**：`GET /api/v1/ai/assist/config` 返回 `skills` 目录，前端在输入框上方展示「内置技能」按钮：`explain` 解释代码、`review` 审查代码、`fix` 修复错误、`generate` 生成代码。补全不再作为可选快捷动作：`complete` 仅供编辑器内置补全调用（`Ctrl+Space` 触发 AI 补全建议，普通输入时保留本地片段补全）。
- **上下文引用**：编辑器选中代码后自动在输入框显示代码片段胶囊（可移除）；也可点「选取片段」在弹窗中按行范围选取当前文件片段；点「引用文件」可多选仓库文件（最多 8 个、内容总字节 ≤ 48KB，超出自动截断）。发送时片段放入 `code`，引用文件放入 `references`，后端将引用文件内容拼入模型 user prompt。
- **模型与供应商**：模型列表合并平台推理网关 `gateway.models` 与当前用户在「AI 设置」中配置的自定义 API 模型（`POST /api/v1/ai/providers`，迁移 `046_user_ai_provider`）；供应商菜单展示类型、BaseURL、是否配置（`configured`）与是否禁用；平台供应商密钥由服务端环境变量注入，用户 API Key 仅保存在服务端且不回显明文。
- **联网检索开关**：输入框底部提供「联网检索」开关（不再是快捷动作）。开启且服务端 `ai.webSearchEnabled=true` 时，聊天与技能请求都会以 `webSearch=true` 发起，检索结果注入模型输入并在回复下方标注来源；关闭时 `webSearch=false`，不执行检索，仅发送聊天框输入与代码上下文。检索失败会附带 warning 降级，不影响主回答。
- **代码块操作**：回复中的代码块支持复制；在 IDE 侧栏中可一键插入光标处或替换当前选区。
- **输入限制**：代码 ≤ 64KB、上下文/提示词各 ≤ 8KB、引用文件最多 8 个且总字节 ≤ 48KB、单文件路径 ≤ 512 字节、历史最多 12 条且总计 ≤ 32KB、`maxTokens` 0–8192（0 使用默认值）、`temperature` 0–2。

---

## 4. 分层面设计说明

### 4.1 技术层面

| 项 | 内容 |
|---|---|
| 职责边界 | 前端组件/工具/API 封装与后端 handler/logic/store/model 分层；不跨层直接访问数据库 |
| 核心能力 | CodeMirror 6 编辑与内置补全（本地片段 + AI 补全）、LCS 行级 diff、快照提交/回滚、实验启动脚本生成、TrainingJob 集成、AI 内置技能、代码片段/文件引用与联网检索开关 |
| 依赖关系 | `views → shared/components|utils|api → shared/types`；后端 `handler → logic → store → model`，`logic` 不反向依赖 `handler`（`make arch-check` 校验） |
| 交互逻辑 | 所有请求统一走 `/api/v1` JSON Envelope；写操作 `submit`，读操作 `viewer`；SSE 日志流复用任务日志通道 |

新增前端公共模块：

- `shared/components/ide/CodeEditor.vue`：CodeMirror 6 封装，暴露 `format/applyText/openSearch/focus/getCursorInfo/getSelection`。
- `shared/components/ide/IdeFileTree.vue`：目录树展示与操作菜单。
- `shared/components/ide/DiffViewer.vue`：逐行差异着色渲染。
- `shared/components/ide/AiAssistantPanel.vue`：模型配置、内置技能、代码片段/文件引用、联网检索开关、代码块插入/替换、来源与警告。
- `shared/utils/fileTree.ts`、`codeFormat.ts`、`markdownCode.ts`：纯函数工具并配有单元测试。

### 4.2 业务层面

| 项 | 内容 |
|---|---|
| 职责边界 | 多租户工作空间下管理仓库、文件、版本、实验运行与 AI 辅助；不直接操作容器，实验执行复用平台训练任务体系 |
| 核心能力 | 工作空间/仓库 CRUD、模板初始化、仓库独立环境配置、文件与目录管理、commit/diff/rollback、幂等实验运行与状态同步、AI 动作编排 |
| 依赖关系 | 实验运行依赖 `TrainingLogic.Submit/CancelTrainingJob`；AI 依赖 `svcCtx.Gateway.ModelCatalog/ProviderCatalog/PlaygroundCall`；仓库归属依赖工作空间归属 |
| 交互逻辑 | 所有 IDE 资源按 JWT Subject 校验归属（admin 例外）；仓库 ID、运行 ID 为幂等键；同工作空间仓库名唯一；训练任务 ID 由运行 ID 派生 |

### 4.3 数据层面

| 表 | 用途 | 关键字段 |
|---|---|---|
| `workspace` | 工作空间 | `id`(PK), `user_id`, `name`, `description`, `config`(JSONB), 时间戳 |
| `repository` | 代码仓库 | `id`(PK), `workspace_id`, `name`, `description`, `language`, `config`(JSONB：`pythonVersion/dependencies/env/gpu/image` 等), 时间戳 |
| `repo_file` | 仓库文件/目录 | `repo_id + path` 唯一, `content`, `is_dir` |
| `repo_commit` | 版本快照 | `id`, `repo_id`, `hash`, `parent_hash`, `message`, `author`, `files`(JSONB), `snapshot`(JSONB), `created_at` |
| `experiment_run` | 实验运行 | `id`(PK), `repo_id`, `commit_hash`, `type`, `model_weight`, `params`, `env_config`, `training_job_id`, `status`, `result`, 时间戳 |

迁移 `040_ide_workspace_enhancements.sql`：

- `repo_commit.snapshot JSONB NOT NULL DEFAULT '{}'`，保存 `{"path":"content"}` 供内容级 diff 与回滚；
- 索引 `idx_repo_commit_repo_created (repo_id, created_at DESC, id DESC)` 支持历史倒序与父链定位；
- 索引 `idx_repository_workspace_updated (workspace_id, updated_at DESC)` 支持仓库列表排序。

数据流与一致性：

- 文件写入走 UPSERT；路径移动在同一事务内校验目标冲突（目标存在返回参数错误）并批量更新路径前缀。
- commit 快照捕获时自动比对父快照计算 `files`；回滚通过追加新提交保证历史不可变。
- 实验运行 `result` 保存 `command/entrypoint/codeFiles/codeBytes/trainingJobId/jobPhase/error` 等；读取时按训练任务阶段同步并仅在状态或阶段变化时回写。
- 仓库/工作空间/文件/commit/运行删除行为遵循 store 层既有外键/级联策略。

### 4.4 部署层面

| 项 | 内容 |
|---|---|
| 构建 | 前端 `npm run build`（`vue-tsc -b && vite build`）；后端 `go build ./...` |
| 配置 | `configs/config.yml` 的 `ai` 段；模型/供应商在 `gateway.providers`、`gateway.models` 中注册，API Key 通过环境变量注入 |
| 迁移 | 部署前执行内置迁移 `-migrate=all`（包含 040、046 等全部 46 个幂等迁移） |
| 运行依赖 | PostgreSQL；训练任务依赖平台 K8s/训练执行器；AI 依赖推理网关；联网检索需服务端可访问 `ai.webSearchEndpoint`（可配置内网代理/关闭开关） |
| 安全边界 | JWT 鉴权 + RBAC 权限码路由表，fail-closed；路径禁止绝对路径/越界；单文件 1MB；AI 密钥不下发；审计中间件记录 GET 访问 |

配置示例（`configs/config.yml`）：

```yaml
ai:
  assistModel: "qwen-7b"                      # 默认模型，需在 gateway.models 中注册
  allowedModels: ["qwen-7b"]                  # 可选模型白名单（空=允许全部；用户自定义模型另算）
  assistMaxTokens: 2048                       # 默认最大输出 tokens（请求可覆盖，上限 8192）
  perUserRpm: 20                              # 每用户每分钟请求上限
  perUserConcurrency: 2                       # 每用户并发上限
  perUserDailyTokens: 200000                  # 每用户每日 token 预算
  requestTimeoutSeconds: 90                   # 单次 LLM 调用超时（秒）
  webSearchEnabled: true                      # 是否允许联网检索
  webSearchEndpoint: "https://cn.bing.com/search"
  webSearchTimeoutSeconds: 8                  # 单次检索超时（秒）
```

---

## 5. API 接口清单

### 5.1 通用约定

- **基础路径**：`/api/v1`；请求/响应均为 `application/json`（日志 SSE 除外）。
- **鉴权**：`Authorization: Bearer <JWT>`；`admin` 可跨用户访问，普通用户仅能访问自己的 workspace 及下属仓库。
- **响应包裹**：

```json
{ "code": 0, "data": { } }
```

错误响应：`{ "code": 422, "message": "invalid argument: ..." }`。

| 错误码 | HTTP 状态 | 含义 | 典型场景 |
|---|---|---|---|
| 401 | 401 | 未登录/token 无效 | 缺少或过期 Bearer token |
| 403 | 403 | 权限不足或资源属于其他用户/仓库 | 跨用户访问、运行 ID 属于其他仓库 |
| 404 | 404 | 资源不存在 | workspace/repo/file/commit/run 不存在 |
| 409 | 409 | 状态冲突 | 训练任务状态非法迁移 |
| 422 | 422 | 参数错误 | JSON 非法、路径越界、超过大小限制、无变更可提交、AI 参数越界、目标路径已存在等 |
| 429 | 429 | 触发限流 | 按路由 TPS 上限 |
| 500 | 500 | 服务端内部错误 | 数据库/内部异常 |
| 503 | 503 | 依赖服务不可用 | MLflow 等依赖不可用 |

> 通用错误集合：以下各接口均可能返回 401（未鉴权）、403（无权/跨租户）、404（资源不存在）、422（参数错误）、429、500；表中仅列接口特有的关键错误场景。

### 5.2 工作空间接口（5 个）

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/workspaces` | ide:write | 创建工作空间 |
| GET | `/api/v1/workspaces` | ide:view | 工作空间列表（`limit`/`offset`） |
| GET | `/api/v1/workspaces/:id` | ide:view | 工作空间详情 |
| PUT | `/api/v1/workspaces/:id` | ide:write | 更新工作空间名称/描述/配置 |
| DELETE | `/api/v1/workspaces/:id` | ide:write | 删除工作空间 |

**POST `/api/v1/workspaces`**

- 请求体：`{ "id": "ws-001", "name": "my-lab", "description": "可选", "config": { "pythonVersion": "3.11", "cuda": "12.4", "env": { "HTTP_PROXY": "..." } } }`
- `id` 必填且为幂等键；同用户重复创建返回既有空间。
- 响应 `201`：`WorkspaceResp { id, userId, name, description, config, createdAt, updatedAt }`。
- 适用场景：首次进入模块创建实验空间。

**GET `/api/v1/workspaces`**

- 查询参数：`limit`（默认由 store 归一化）、`offset`。
- 响应 `200`：`WorkspaceResp[]`。管理员可列出全部，普通用户仅自己的空间。

**GET `/api/v1/workspaces/:id`**

- 响应 `200`：`WorkspaceResp`；`403` 非本人空间；`404` 不存在。

**PUT `/api/v1/workspaces/:id`**

- 请求体：`{ "name": "必填", "description": "可选", "config": { } }`；`name` 为空返回 `422`；`config` 整体替换。
- 响应 `200`：更新后的 `WorkspaceResp`。

**DELETE `/api/v1/workspaces/:id`**

- 响应 `200`：`{ "deleted": true }`。

### 5.3 仓库接口（5 个）

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/workspaces/:id/repos` | ide:write | 在空间下创建仓库 |
| GET | `/api/v1/workspaces/:id/repos` | ide:view | 仓库列表（`limit`/`offset`） |
| GET | `/api/v1/repos/:id` | ide:view | 仓库详情 |
| PUT | `/api/v1/repos/:id` | ide:write | 更新仓库与独立环境配置 |
| DELETE | `/api/v1/repos/:id` | ide:write | 删除仓库 |

**POST `/api/v1/workspaces/:id/repos`**

- 请求体：`{ "id": "repo-001", "name": "train-project", "description": "可选", "language": "python", "config": { "pythonVersion": "3.11", "dependencies": ["torch==2.11"], "env": { "CUDA_VISIBLE_DEVICES": "0" }, "gpu": "auto", "image": "mini-ml-trainer:latest" } }`
- `id`、`name` 必填；`id` 幂等：同空间重复创建返回既有仓库，已属于其他空间返回 `422`；同空间重名返回 `422`；`language` 缺省为 `python`。
- 响应 `201`：`RepositoryResp { id, workspaceId, name, description, language, config, createdAt, updatedAt }`。

**GET `/api/v1/workspaces/:id/repos`**

- 响应 `200`：`RepositoryResp[]`。

**GET `/api/v1/repos/:id`**

- 响应 `200`：`RepositoryResp`。

**PUT `/api/v1/repos/:id`**

- 请求体：`{ "name": "必填", "description": "可选", "language": "可选", "config": { } }`；不能与同空间其他仓库重名；`config` 整体替换，用于保存独立依赖与环境。
- 响应 `200`：更新后的 `RepositoryResp`。

**DELETE `/api/v1/repos/:id`**

- 响应 `200`：`{ "deleted": true }`。

### 5.4 文件与目录接口（9 个）

> 推荐使用查询参数形式 `/file?path=a/b.py` 以支持多级路径；旧式 `/files/:path` 保留兼容。所有路径均须为仓库内相对路径，拒绝绝对路径、`..` 越界与空路径（`422`）。

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/repos/:id/files` | ide:view | 列出全部文件/目录 |
| GET | `/api/v1/repos/:id/file?path=` | ide:view | 读取文件 |
| PUT | `/api/v1/repos/:id/file?path=` | ide:write | 保存文件或创建目录 |
| DELETE | `/api/v1/repos/:id/file?path=` | ide:write | 删除文件/目录 |
| GET | `/api/v1/repos/:id/files/:path` | ide:view | 读取文件（旧式路径参数） |
| PUT | `/api/v1/repos/:id/files/:path` | ide:write | 保存文件（旧式路径参数） |
| DELETE | `/api/v1/repos/:id/files/:path` | ide:write | 删除文件/目录（旧式路径参数） |
| POST | `/api/v1/repos/:id/fs/mkdir` | ide:write | 创建目录（幂等） |
| POST | `/api/v1/repos/:id/fs/move` | ide:write | 重命名/移动文件或目录 |

**GET `/api/v1/repos/:id/files`**

- 响应 `200`：`RepoFile[] { id, repoId, path, content, isDir, createdAt, updatedAt }`。

**GET `/api/v1/repos/:id/file?path=src/train.py`**

- 响应 `200`：`RepoFile`。文件不存在 `404`；路径非法 `422`。
- 适用场景：IDE 打开文件。

**PUT `/api/v1/repos/:id/file?path=src/train.py`**

- 请求体：`{ "content": "...", "isDir": false }`；`isDir=true` 时等价于创建目录。
- 校验：内容大小 ≤ 1MB（`422`）。
- 响应 `200`：`{ "saved": true, "path": "src/train.py" }`（路径为规范化结果）。

**DELETE `/api/v1/repos/:id/file?path=src/train.py`**

- 删除文件或目录（目录按路径前缀一并删除）；响应 `200`：`{ "deleted": true }`。

**旧式 `/files/:path` 三个接口**

- `GET` 响应 `RepoFile`；`PUT` 请求体 `{ "content": "..." }` 响应 `{ "saved": true }`；`DELETE` 响应 `{ "deleted": true }`。行为与查询参数版一致，路径为单个路由参数。

**POST `/api/v1/repos/:id/fs/mkdir`**

- 请求体：`{ "path": "configs" }`；幂等。
- 响应 `201`：`{ "path": "configs" }`。

**POST `/api/v1/repos/:id/fs/move`**

- 请求体：`{ "from": "old.py", "to": "src/new.py" }`。
- 错误：源/目标路径非法、`from == to`、把目录移动到自身子目录、目标已存在均返回 `422`。
- 响应 `200`：`{ "from": "old.py", "to": "src/new.py" }`。

### 5.5 版本控制接口（5 个）

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/repos/:id/commits` | ide:write | 创建快照提交 |
| GET | `/api/v1/repos/:id/commits` | ide:view | 提交历史（`limit`/`offset`） |
| GET | `/api/v1/repos/:id/commits/:hash` | ide:view | 提交详情（含 snapshot） |
| GET | `/api/v1/repos/:id/commits/:hash/diff` | ide:view | 与父提交的内容级差异 |
| POST | `/api/v1/repos/:id/commits/:hash/rollback` | ide:write | 回滚到目标版本（追加新 commit） |

**POST `/api/v1/repos/:id/commits`**

- 请求体：`{ "message": "必填，≤500 字符", "files": [] }`；`files` 为兼容字段，可省略，服务端根据当前文件快照自动计算 added/modified/deleted。
- 无变更返回 `422`（`no file changes to commit`）；`message` 为空或超长 `422`。
- 响应 `201`：`RepoCommit { id, repoId, hash, parentHash, message, author, files, snapshot?, createdAt }`；`author` 取自 JWT Subject。

**GET `/api/v1/repos/:id/commits`**

- 响应 `200`：`RepoCommit[]`，按时间倒序，列表省略 `snapshot`。

**GET `/api/v1/repos/:id/commits/:hash`**

- 响应 `200`：`RepoCommit`（含 `snapshot`，`map[path]content`）。

**GET `/api/v1/repos/:id/commits/:hash/diff`**

- 响应 `200`：

```json
{
  "hash": "abc123def456", "parentHash": "…", "message": "…", "author": "…", "createdAt": "…",
  "stats": { "filesChanged": 2, "additions": 12, "deletions": 3 },
  "files": [
    { "path": "train.py", "action": "modified", "oldContent": "…", "newContent": "…",
      "oldLine": 10, "newLine": 14, "additions": 5, "deletions": 1,
      "lines": [ { "type": "equal", "oldLine": 1, "newLine": 1, "content": "import torch" },
                 { "type": "add", "newLine": 2, "content": "import os" } ] }
  ]
}
```

- `action` 取值 `added | modified | deleted`；`lines.type` 取值 `equal | add | del`。首个 commit 与空快照对比。

**POST `/api/v1/repos/:id/commits/:hash/rollback`**

- 请求体：无（作者取自 JWT，可空 body）。
- 响应 `201`：新生成的回滚 `RepoCommit`；目标版本与当前内容一致返回 `422`；hash 不存在返回 `404`。

### 5.6 实验运行接口（4 个）

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/repos/:id/experiment-runs` | ide:write | 一键触发实验运行（真实创建 TrainingJob） |
| GET | `/api/v1/repos/:id/experiment-runs` | ide:view | 运行列表（`limit`/`offset`） |
| GET | `/api/v1/repos/:id/experiment-runs/:runId` | ide:view | 运行详情（同步训练任务状态） |
| POST | `/api/v1/repos/:id/experiment-runs/:runId/cancel` | ide:write | 取消运行关联的训练任务 |

**POST `/api/v1/repos/:id/experiment-runs`**

- 请求体：

```json
{
  "id": "run-001",
  "name": "gprnet-abl-lr",
  "type": "training",
  "commitHash": "abc123def456",
  "modelWeight": "models/gprnet/best.pt",
  "params": { "lr": 0.001, "epochs": 10, "batch_size": 16, "command": "python train.py" },
  "envConfig": {
    "image": "mini-ml-trainer:latest", "workers": 1, "gpuPerWorker": 1,
    "timeoutSeconds": 3600, "experimentName": "gprnet-abl",
    "env": { "CUDA_VISIBLE_DEVICES": "0" }
  }
}
```

- 校验：`id` 必填、≤128 字符且仅允许字母/数字/`-_.@`（用于派生训练任务 ID）；`type` 仅 `training|inference`；`workers` 1–100；`gpuPerWorker` ≥0；`timeoutSeconds` 0–86400；env key 须为 ASCII 字母/数字/下划线。
- 代码快照限制：指定 `commitHash` 时使用该版本快照，否则使用工作区文件（并记录最新 commit hash）；单文件 ≤128KB、总代码 ≤256KB，超限返回 `422`。
- 入口解析：优先 `params.command`（字符串按 shell 执行，或字符串数组按 argv 执行）；留空则自动探测（如 `train.py`/`main.py`、`go run .`）；无法确定返回 `422`。
- 注入环境变量：`MODEL_WEIGHT`（非空时）、`IDE_RUN_ID`、`IDE_REPO_ID`、`envConfig.env` 自定义键值；其余 `params`（除 `command`、`name`）序列化为训练配置 YAML。
- 幂等：同 `id` 且属于同仓库时直接返回已有记录并同步状态；属于其他仓库返回 `403`。
- 提交失败：返回 `201` 且记录 `status="failed"`、`result.error`、`result.jobPhase="SubmitFailed"`。
- 响应 `201`：`ExperimentRun { id, repoId, commitHash, type, modelWeight, params, envConfig, trainingJobId, status, result, createdAt, updatedAt }`；`result` 含 `command/entrypoint/codeFiles/codeBytes/trainingJobId/jobPhase/jobName/message/mlflowRunId/error` 等。

**GET `/api/v1/repos/:id/experiment-runs`**

- 响应 `200`：`ExperimentRun[]`（倒序）；会同步各运行关联的训练任务状态。

**GET `/api/v1/repos/:id/experiment-runs/:runId`**

- 响应 `200`：`ExperimentRun`；跨仓库或不存在返回 `404`。

**POST `/api/v1/repos/:id/experiment-runs/:runId/cancel`**

- 请求体：无；取消关联训练任务并同步为失败/取消态。
- 响应 `200`：更新后的 `ExperimentRun`；无关联训练任务返回 `422`。

### 5.7 AI 辅助接口（6 个：辅助 1 + 配置 1 + 用户 Provider CRUD 4）

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/ai/assist` | ai:use | AI 代码辅助（内置技能/对话/补全动作 + 可选联网检索开关） |
| GET | `/api/v1/ai/assist/config` | `ai:view` / `ide:view` | 平台模型/用户自定义模型/供应商/内置技能/联网检索/引用限制配置（密钥脱敏） |
| GET | `/api/v1/ai/providers` | `ai:view` / `ide:view` | 当前用户的自定义 AI Provider 列表 |
| POST | `/api/v1/ai/providers` | `ai:use` / `ide:write` | 新增用户自定义 AI Provider |
| PUT | `/api/v1/ai/providers/:id` | `ai:use` / `ide:write` | 更新用户自定义 AI Provider |
| DELETE | `/api/v1/ai/providers/:id` | `ai:use` / `ide:write` | 删除用户自定义 AI Provider |

**POST `/api/v1/ai/assist`**

- 请求体：

```json
{
  "action": "complete | fix | generate | explain | chat | review（search 为兼容旧客户端保留）",
  "code": "当前代码或用户选取的代码片段（complete/fix/explain/review 与 references 至少提供其一）",
  "language": "python",
  "context": "报错信息或文件路径（≤8KB）",
  "prompt": "生成/问答/补充说明（≤8KB）",
  "fileName": "train.py（≤256 字符）",
  "model": "模型别名（≤64 字符，缺省 ai.assistModel）",
  "temperature": 0.2,
  "maxTokens": 2048,
  "webSearch": false,
  "references": [ { "path": "utils.py", "content": "def helper(): ...", "language": "python" } ],
  "history": [ { "role": "user", "content": "…" }, { "role": "assistant", "content": "…" } ]
}
```

- 校验：`action` 须为允许动作之一（`complete/fix/generate/explain/chat/review`，兼容旧 `search`）；除 `generate/chat/search` 外需提供非空 `code` 或至少一个 `references`；`search` 需 `prompt` 或 `context`；`code` ≤64KB；`references` 最多 8 个、单路径 ≤512 字节、总内容 ≤48KB；`temperature` ∈ [0,2]；`maxTokens` ∈ [0,8192]（0 用默认值）；`history` 角色仅 `user/assistant`，最多 12 条且总字节 ≤32KB；`model` 必须在网关模型目录中解析成功，否则 `422`/对应错误。
- 上下文注入：`references` 中每个文件以“文件: path + 代码围栏”追加到 user prompt，供模型结合回答。
- 联网检索：输入框「联网检索」开关控制 `webSearch`；`webSearch=true` 且服务端 `ai.webSearchEnabled=true` 时，在回答前检索网页（默认 Bing RSS，最多 5 条），检索结果追加到 system prompt 并返回 `sources`；`webSearch=false` 时不检索，仅发送聊天框输入与代码上下文；检索失败不报错，写入 `warnings` 并降级为普通回答。旧 `search` 动作仍兼容处理为联网检索。
- 响应 `200`：

```json
{
  "action": "complete", "suggestion": "AI 生成的代码/回答", "explanation": "说明",
  "model": "qwen-7b", "provider": "vllm", "latencyMs": 820.5,
  "promptTokens": 512, "completionTokens": 256, "totalCost": 0.0012,
  "sources": [ { "title": "…", "url": "https://…", "snippet": "…" } ],
  "warnings": ["web search failed: ..."]
}
```

- 适用场景：IDE 右侧 AI 助手面板、外部脚本调用（不再提供独立 AI 辅助页面）。

**GET `/api/v1/ai/assist/config`**

- 响应 `200`：

```json
{
  "defaultModel": "qwen-7b",
  "models": [ { "id": "qwen-7b", "capabilities": ["chat"], "contextWindow": 8192, "providers": ["vllm"], "hasLocal": true } ],
  "providers": [ { "name": "vllm", "type": "openai-compatible", "baseUrl": "http://vllm:8000", "hasKey": true, "disabled": false, "configured": true } ],
  "webSearchEnabled": true,
  "webSearchEndpoint": "https://cn.bing.com/search",
  "maxCodeBytes": 65536,
  "maxContextBytes": 8192
}
```

> 说明：`providers[].configured` 对应后端字段 `Healthy`（JSON tag 为 `configured`），仅表示是否已配置可用，不返回任何密钥。用户自定义 Provider 通过 `/api/v1/ai/providers` 管理，归属当前登录用户，密钥加密存储、接口脱敏返回。

---

## 6. 验证与测试

### 6.1 前端

```bash
export PATH="$HOME/.nvm/versions/node/v24.18.1/bin:$PATH"
cd /home/<deploy-user>/goproject/src/base/web
./node_modules/.bin/vue-tsc -b --force
./node_modules/.bin/vitest run       # 29 个测试文件，133 个用例
./node_modules/.bin/vite build
```

测试覆盖：`endpoints.test.ts`（API 路径/方法/查询参数）、`fileTree.test.ts`、`codeFormat.test.ts`、`markdownCode.test.ts`，以及既有页面/组件/工具测试。

### 6.2 后端

```bash
export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"
cd /home/<deploy-user>/goproject/src/base
go build ./...
go vet ./internal/...
go test -race ./internal/...
go test ./tests/...
make arch-check
```

新增逻辑测试：`internal/logic/ide_helpers_test.go`、`internal/logic/ai_websearch_test.go`、`internal/logic/aiassistlogic_test.go`，覆盖路径规范化（含绝对路径拒绝）、LCS diff 统计、入口探测与启动脚本约束、env key 校验、联网检索解析与降级、AI 历史/提示词/配置、内置技能目录、引用文件校验与提示词注入、联网检索关闭不注入等。

---

## 7. 已知限制与注意事项

1. **运行代码体量**：实验运行将代码以 base64 内联进 `sh -c` 在容器 `/workspace` 还原，受单文件 128KB、总代码 256KB 限制；超出会返回 `422`，需精简代码或改为外部挂载方案。
2. **仓库文件体量**：仓库单文件上限 1MB，适用于脚本与配置；大权重、大数据集应存放在对象存储/数据集目录，通过 `modelWeight` 或数据集路径引用。
3. **版本控制范围**：当前为线性快照历史 + 回滚追加提交，不支持分支/合并/远程 push/pull；仓库删除后的恢复依赖数据库备份。
4. **AI 联网检索**：默认使用 Bing 搜索 RSS 输出（`https://cn.bing.com/search`，自动附加 `q` 与 `format=rss`），无需 API Key；仍兼容旧 DuckDuckGo HTML 端点配置；受网络环境影响时可能失败并返回 warning；生产环境可配置内网搜索网关或设置 `webSearchEnabled: false`。
5. **AI 模型可用性**：AI 助手依赖推理网关已注册模型与已配置供应商；若未配置任何可用供应商，请求会返回明确错误；密钥只从服务端环境变量读取。
6. **前端构建体积**：CodeMirror 6 及语言包使 `IdeView` 产物 chunk 约 778KB，Vite 会给出体积 warning，但不影响构建与运行；后续可通过路由级懒加载与语言包按需加载优化。
7. **多租户边界**：普通用户仅能访问自己的 workspace 及下属仓库；`admin` 可跨用户访问。运行 ID 为全局幂等键，跨仓库复用会被拒绝。
8. **SSE/轮询**：运行日志与状态使用任务日志接口与轮询结合；后端状态同步在读取运行详情/列表时触发并仅在状态或任务阶段变化时落库。

---

## 8. 常见问题排查

| 现象 | 可能原因 | 处理 |
|---|---|---|
| 提交提示“没有可提交的变更” | 当前文件与上一 commit 快照完全一致 | 修改文件后重试 |
| 路径保存报 422 | 传入了绝对路径（如 `/etc/passwd`）或 `..` 越界 | 使用仓库内相对路径，如 `src/train.py` |
| 实验运行返回 422 | 未找到入口文件/未配置 command；代码超过 128KB/256KB；env key 非法；workers/gpu/超时越界 | 按提示调整运行配置或入口文件 |
| 运行记录创建但状态为 failed | 训练任务提交失败（如镜像/K8s 不可用） | 打开运行详情查看 `result.error` |
| AI 请求报模型错误 | 请求的模型别名未在 `gateway.models` 注册或供应商未配置 | 检查 `/ai/assist/config` 返回的模型/供应商标记与 `configs/config.yml` |
| 联网检索无结果但有 warning | Bing 端点不可达、返回非 RSS 内容或解析失败 | 检查服务端外网/代理与 `webSearchEndpoint`，或关闭开关 |
| 前端构建出现 chunk 体积 warning | CodeMirror 及语言包体积较大 | 功能不受影响，可后续优化拆包 |

---

## 9. 变更记录

- **v0.8.1（2026-12-30）**：IDE AI 助手交互整改：输入框支持代码片段选取与仓库文件引用（`references` 注入提示词）；解释/审查/修复/生成改由后端 `skills` 目录下发为内置技能；补全改为编辑器内置能力（`Ctrl+Space` 触发 AI 补全建议）；联网检索改为输入框开关（开启注入检索结果，关闭仅发聊天内容）；新增后端引用校验与相关测试。
- **v0.8.0（2026-12-29）**：AI 助手融合到 IDE 右侧面板（`/ai-assist` 重定向 `/ide`），支持用户自定义 API 模型（`/api/v1/ai/providers`、迁移 046）；权限说明更新为 RBAC 权限码；补充空列表响应归一化（前端 `asArray` / 后端 `nonNullSlice`）修复空数据白屏；测试更新为 29 文件 / 133 用例。
- **v0.7.0（2026-12-27）**：新增 CodeMirror 6 编辑器与多标签 IDE；文件目录移动/上传/重命名；快照 commit、真实 LCS diff、回滚追加提交；工作空间/仓库独立环境配置与模板；完整实验运行链路（真实 TrainingJob、幂等、状态同步、取消）；AI 助手 7 动作、模型/供应商目录、多轮历史、联网检索降级；迁移 040；补充单元测试与 API 文档。
- **v0.6.0**：初版工作空间/仓库/文件/commit 基线接口与 AI 补全/修复/生成/解释占位实现。
