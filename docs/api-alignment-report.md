# API 契约对齐校验报告（2026-12）

> 范围：Go 后端（`internal/handler`、`internal/types`、`internal/logic`、`internal/store`、`internal/model`）与 Vue 前端（`deployments/web/src`）
> 方法：路由表 ↔ 请求/响应类型 ↔ 持久化模型三层交叉核对 + 前端 `endpoints.ts`/视图表单 ↔ 后端 json tag 逐字段比对 + 真实服务冒烟

---

## 一、结论摘要

- 路由表与 handler 一一对应，无孤儿路由；响应 envelope（`{code,message,data}`，`code=0`）全链路一致。
- 发现并修复 **14 类前端契约错配** 与 **6 类后端契约缺陷**；修复后构建（`vue-tsc`、`go build`、`go vet`）与 **12 项接口冒烟全部通过**。
- 核心根因：前端表单字段命名与后端 `json` tag 不一致（`timeout` vs `timeoutSeconds` 等）、后端多数创建接口要求客户端生成 `id`（幂等键）而前端未传、go-zero `httpx.Parse` 无法解析 `any` 字段。

---

## 二、发现的偏差与修复

### 2.1 前后端字段错配（前端视图 → 后端契约）

| # | 视图 | 偏差 | 修复 |
|---|------|------|------|
| F1 | TasksView | `timeout`/`group` 未映射到 `timeoutSeconds`/`concurrencyGroup`；`id` 留空时后端 422 | 字段改名；空 id 用 `genId('task')` 自动生成 |
| F2 | TrainingView | 发送 `trainType/namespace/replicas/configYaml`（后端无此字段）；缺 `id` | 对齐 `SubmitTrainingReq`：`id/name/modelName/image/workers/gpuPerWorker/config/timeoutSeconds` |
| F3 | InferenceView | 缺必填 `id`/`modelName`；状态列用 `status`（后端为 `phase`）；发布/回滚传 `name`（后端按 `id` 查） | 新增 `modelName`/`image`；列改 `phase`；发布/回滚改传 `record.id` |
| F4 | WorkspacesView | `env` 应为 `config`；缺必填 `id`；列表列 `env` | 字段与列改 `config`；自动生成 id |
| F5 | ReposView | `env` 应为 `config`；缺必填 `id`/`language` | 对齐 `CreateRepositoryReq`；自动生成 id |
| F6 | ModelVersionsView | 缺 `id`/`trainingJobId`；`hyperParams` 应为 `hyperparams`；`variablesDiff` 应为 `ablationVars` | 全量对齐 `CreateModelVersionReq` |
| F7 | ExperimentDataView | 缺必填 `id`/`dataVersion`；`name/dataset/modelVersion/environment/owner` 与后端字段不符 | 对齐 `CreateExperimentDataReq`：`dataVersion/sourceDataset/modelVersionId/trainingEnv/metrics/experimenter/description` |
| F8 | ExportsView | `targets/path` 应为 `targetIds/destPath`；`type` 枚举不符；缺必填 `id` | 对齐 `CreateExportJobReq`，类型枚举 `model_version/experiment_data/batch` |
| F9 | ApiKeysView | `scopes` 发送字符串（后端为 `[]string`）；读取响应 `key`（后端为 `apiKey`）；列表未传 `project` 导致恒空 | scopes 拆数组；读 `apiKey`；列表默认 `project=default` |
| F10 | ProjectsView | 缺 `id`；发送 `description`（后端无）；缺少配额字段 | 对齐 `ProjectReq`：`id/name/namespace/owner/tokenBudgetDaily/tpmLimit` |
| F11 | IdeView | `repoId = Number(query.repo)` 对字符串 ID 得 `NaN`；commit 发 `changes`（后端要 `files[{path,action}]`）；实验运行发 `name/command/image`（后端要 `id/type/params/envConfig`） | repoId 改字符串；commit 改 `files`；运行改 `id/type/params/envConfig` |
| F12 | PlaygroundView | 读取 `data.output`（后端字段为 `content`） | 改 `data.content` |
| F13 | GatewayView | 统计卡读取 `totalRequests/avgLatencyMs/successRate/totalTokens`（后端返回 `{models: Snapshot}`）；流水列 `id/tokens` 与后端不符 | 由 `stats.models` 聚合卡片；流水列改 `requestId/promptTokens/completionTokens/totalCost` |
| F14 | DashboardView / QuickstartView | Dashboard 读 `totalTasks/runningTasks/...`（后端 `StatsResp` 为 `{byPhase,runningByGroup}`）；Quickstart 读 `desc/command`（后端为 `message/exampleSpec`） | Dashboard 用 `byPhase` 聚合；Quickstart 用 `message/exampleSpec` |

**类型层统一**：`endpoints.ts` 中所有资源 ID 参数由 `number` 修正为 `string`（工作空间/仓库/项目/API Key 后端均为字符串幂等键），并统一 `encodeURIComponent`。
**新增工具**：`utils/id.ts`（`genId` 幂等键生成）、`utils/json.ts`（`parseJsonField` 安全 JSON 解析，替代 7 处裸 `JSON.parse`）。

### 2.2 后端契约缺陷

| # | 缺陷 | 修复 |
|---|------|------|
| B1 | **`httpx.Parse` 无法解析含 `any` 字段的请求体**（`config/metrics/hyperparams/params`），且将未标 `,optional` 的字段视为必填 → 工作空间/模型版本/实验数据/导出/仓库/实验运行/实验运行创建返回 422 | 新增 `handler/jsonbody.go` 的 `decodeJSONBody`（标准库 `json.Decoder`），应用于 `modelversion`/`experimentdata`/`export`/`ideworkspace`/`iderepository`/`aiassist` 六个 handler；必填校验仍由 logic 层统一负责 |
| B2 | `model-versions`/`experiment-data`/`exports` 的 GET-by-id handler 已实现但**未注册路由**，且从 query 读 `id` | 注册 `GET /model-versions/:id`、`/experiment-data/:id`、`/exports/:id` + RoleTable；handler 改为优先路径参数、回退 query（兼容旧调用） |
| B3 | 分页上限不一致（tasks/training/pipelines 20/100，其余 50/200） | 统一走 `util.NormalizeListLimit`（默认 50 / 上限 200） |
| B4 | `ModelDeployHandler` 将 `ErrMLflowUnavailable` 映射为 500（其余路径为 503） | 统一改为 `errcode.ErrServiceUnavailable`（503） |
| B5 | `TaskSpec` 缺 `queueId`/`callbackUrl`，cron/sensor 触发任务丢失 `priority`/`queueId`/`callbackUrl` | `types.TaskSpec` 补齐字段；`scheduler` 的 `fireCronJob`/`fireSensor` 透传 |
| B6 | `InferenceRequestLogResp` 未暴露已持久化的 `promptLength` | 响应类型与 `Inferencelogic.Requests` 补齐 `PromptLength` |

> 说明：审计中提到的 `allowed_models` 未持久化经核实已在 `store/governance.go` 的 INSERT 中包含，无需修改。

---

## 三、验证结果

### 3.1 构建校验

| 项 | 结果 |
|----|------|
| `npm run build`（vue-tsc + vite） | ✅ 通过（0 TS error） |
| `go build ./...` | ✅ 通过 |
| `go vet ./internal/...` | ✅ 通过 |

### 3.2 接口冒烟（dev 模式，真实 PG/K8s/Redis）

| 用例 | 端点 | 结果 |
|------|------|------|
| 工作空间创建（含嵌套 `config`） | POST /api/v1/workspaces | ✅ 201 `code:0` |
| 工作空间列表 | GET /api/v1/workspaces | ✅ 200 含新建项 |
| 模型版本创建（`metrics/hyperparams` 嵌套对象） | POST /api/v1/model-versions | ✅ 201 |
| 模型版本详情（新路由） | GET /api/v1/model-versions/:id | ✅ 200 |
| 实验数据创建（`trainingEnv/metrics`） | POST /api/v1/experiment-data | ✅ 201 |
| 导出创建（缺省 destPath） | POST /api/v1/exports | ✅ 201 |
| 导出详情（新路由） | GET /api/v1/exports/:id | ✅ 200 |
| 仓库创建（含 `config`） | POST /api/v1/workspaces/:id/repos | ✅ 201 |
| 实验运行创建 | POST /api/v1/repos/:id/experiment-runs | ✅ 201 |
| AI 辅助 | POST /api/v1/ai/assist | ✅ 200 |
| Commit 创建 | POST /api/v1/repos/:id/commits | ✅ 201 |
| 文件保存 | PUT /api/v1/repos/:id/files/:path | ✅ 200 |
| 静态路由不被 `:id` 遮蔽 | GET /model-versions/compare、/experiment-data/by-model | ✅ 200 |
| 任务/推理服务/API Key 创建 | POST /tasks、/inference-services、/inference/api-keys | ✅ 201 |
| 统计/快速上手/静态入口 | GET /stats、/quickstart、/web/ | ✅ 200 |

---

## 四、遗留与建议

- SSE 日志接口：后端以 `text/event-stream` 返回原始 Pod 日志字节（无 `data:` 帧），前端按原始文本流读取，功能正常但非标准 SSE；结构化进度流 `GET /tasks/:id/progress`（标准 `data:` 帧）已存在但前端未接入，建议后续统一为结构化 SSE。
- `AuditLogResp.ipAddress` 当前未写入（审计中间件未传 IP），不影响主流程，建议在网关/BFF 层补齐 `X-Forwarded-For` 采集。
- 部分 `types.go` 中未被 handler 使用的响应结构（如 `StatsResp` 已启用、`WorkspaceResp` 等仍由 model 直出）建议在微服务拆分时随 proto 契约一并收敛。
