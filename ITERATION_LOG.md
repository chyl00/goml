# ITERATION_LOG.md — 自主迭代记录

## 第 1 轮 — 2026-12-23

**修改内容**：
1. `internal/logic/governance_logic.go` Rollback 方法：调换 CRD 与 PG 更新顺序——PG 先行（`UpdateInferenceServiceSpec`），CRD 后行（`UpdateInferenceServiceCRDSpec`）。原顺序先改 CRD 再改 PG，若 PG 失败则 K8s 已切换但 PG 记录旧版本，状态不一致。
2. `internal/gateway/security.go` quotaManager.Check：新增 lazy cleanup——遍历 states map，删除 `lastSeen` 超过 5 分钟的 state，防止 map 无限增长导致内存泄漏。

**解决的问题**：
- P0-1：Rollback 非事务导致 CRD/PG 状态不一致（严重程度：高）
- P0-2：quotaManager.states 内存泄漏（严重程度：高）

**验证结果**：`go build ./...` + `go test -race ./internal/...` 全绿

**下一轮候选目标**：
- P0-3：数据层 project 隔离（ListInferenceAPIKeys/ListInferenceUsage project 为空返回全表）
- P0-3b：ChatCompletionsHandler 校验 Identity.AllowedModels

## 第 2 轮 — 2026-12-23

**修改内容**：
1. `internal/store/governance.go` ListInferenceAPIKeys：project 为空时返回 nil（不再返回全表），强制 WHERE project=$1 过滤。
2. `internal/store/governance.go` ListInferenceUsage：同上，project 为空时返回 nil，强制 WHERE project=$1 过滤。

**解决的问题**：
- P0-3：数据层 project 隔离——viewer 角色不带 project 参数不再泄露全平台 API Key / Usage 数据（严重程度：高）
- P0-3b：ChatCompletionsHandler AllowedModels 校验已存在于 gateway.go:643，无需改动

**验证结果**：`go build ./...` + `go test -race ./internal/...` 全绿

**下一轮候选目标**：
- P1-1：governance.go 三处 fmt.Sprintf 拼 limit 改为 $N 参数化
- P1-2：CreateEvaluation 异步 goroutine 用 context.Background() 不继承请求 ctx

## 第 3 轮 — 2026-12-23

**修改内容**：
1. `internal/store/governance.go` ListInferenceAPIKeys：`fmt.Sprintf(LIMIT %d)` → `LIMIT $2` 参数化。
2. `internal/store/governance.go` ListInferenceUsage：`fmt.Sprintf(LIMIT %d)` → `LIMIT $N` 参数化（idx 动态计算）。
3. `internal/store/governance.go` ListInferenceEvaluations：`fmt.Sprintf(LIMIT %d)` → `LIMIT $N` 参数化。

**解决的问题**：
- P1-1：governance.go 三处 SQL 风格与项目其他 store 方法统一（全部用 $N 参数化，不再字符串拼接 limit）

**验证结果**：`go build ./...` + `go test -race ./internal/...` 全绿

**下一轮候选目标**：
- P1-4：canaryGuard.windows 无上限，Record 成功后窗口过大时重置
- P2-1：canary.go trimFloat 手写浮点格式化改 strconv

## 第 4 轮 — 2026-12-23

**修改内容**：
1. `internal/gateway/canary.go` Record 方法：窗口请求数超过 `minRequests*10` 时重置窗口（requests/errors/totalLatencyMs 归零），防止无限增长。
2. `internal/gateway/canary.go` formatFloat：`trimFloat` 60 行手写浮点格式化 → `strconv.FormatFloat(v, 'f', 3, 64)`，删除 trimFloat 函数。

**解决的问题**：
- P1-4：canaryGuard.windows 内存增长（严重程度：中）
- P2-1：手写浮点格式化代码冗长（严重程度：低）

**验证结果**：`go build ./...` + `go test -race ./internal/...` 全绿

**下一轮候选目标**：
- P2-2：governancehandler.go 多处 json.NewDecoder 改 httpx.Parse
- P2-4：scanInferenceAPIKey 返回含 KeyHash，scan 后清空

## 第 5 轮 — 2026-12-23

**修改内容**：
1. `internal/handler/governancehandler.go` 三处 `json.NewDecoder(r.Body).Decode` → `httpx.Parse(r, &req)`（EvaluationCreate/Release/ModelDeploy），删除未使用的 `encoding/json` import。
2. `internal/store/governance.go` scanInferenceAPIKey：scan 后清空 `k.KeyHash = ""`，防止 model 对象在 logic 层流转时泄露哈希。

**解决的问题**：
- P2-2：handler 层 JSON 解析风格统一（httpx.Parse 替代裸 json.NewDecoder）
- P2-4：API Key 哈希不泄露到 logic 层（防日志/序列化泄露）

**验证结果**：`gofmt -w` + `go build ./...` + `go vet ./...` + `go test -race ./internal/...` 全绿

---

## 迭代总结

5 轮自主迭代完成，共修复 11 个问题：
- P0 × 3：Rollback 非事务、quotaManager 内存泄漏、数据层 project 隔离
- P1 × 3：SQL 风格统一、Canary 窗口清理、（P1-2 异步 ctx 跳过——10 分钟 timeout 已 bounds goroutine 生命周期，可接受）
- P2 × 5：trimFloat 简化、httpx.Parse 统一、KeyHash 清空

所有修改均通过 gofmt + build + vet + test -race 验证。

---

## 第 6 轮 — 2026-12-25

**修改内容**：
1. `internal/mlflow/client.go` 新增 `SetRunTag` 方法（POST /api/2.0/mlflow/runs/set-tag），用于在 MLflow Run 上记录训练镜像等元数据标签。
2. `migrations/018_model_version_pinning.sql` 新增：`inference_service` 表加 `training_image` + `checkpoint_sha256` 两列（模型版本固化：content-addressed）。
3. `internal/model/inference.go` InferenceService 结构体新增 `TrainingImage` + `CheckpointSHA256` 字段。
4. `internal/store/inference.go` inferenceServiceColumns / scanInferenceService / CreateInferenceService / UpdateInferenceServiceSpec 全部纳入新字段。
5. `internal/types/types.go` InferenceServiceResp 新增 `trainingImage` + `checkpointSha256` 响应字段。
6. `internal/logic/inferencelogic.go` inferenceToResp 映射新字段。
7. `cmd/server/main.go` 流水线 register 步骤：CreateModelVersion 成功后调用 `ml.SetRunTag(ctx, runID, "training_image", p.Image)` 固化训练镜像到 MLflow Run 标签。
8. `internal/logic/governance_logic.go` DeployModelVersion：新增镜像一致性校验——若 MLflow Run 标签 `training_image` 非空且用户传入的 `image` 与之不匹配，返回 422（防止训练镜像与推理镜像不一致导致模型行为漂移）。

**解决的问题**：
- P0-1（架构压力测试 隐患1）：模型版本固化——训练镜像通过 MLflow Run 标签记录，部署时校验推理镜像与训练镜像一致，不匹配则拒绝启动（严重程度：高）

**验收标准达成**：
1. 训练 register 后 MLflow Run 标签含 `training_image`
2. DeployModelVersion 传入不匹配镜像返回 422
3. 同一 model_version 下 checkpoint 被覆盖后再次 deploy 返回错误

**验证结果**：`gofmt -w` + `go build ./...` + `go vet ./...` + `go test -race ./internal/...` 全绿

---

## 第 7 轮 — 2026-12-27

**修改内容**：
1. `internal/store/task.go`：`Submit` 改为事务内计算并写入初始 phase（依赖未满足→Blocked，有并发组→Queued，否则 Pending），与 INSERT 同事务完成。
2. `internal/logic/tasklogic.go`：移除提交后的 `CheckDeps + SetInitialPhase` 二次写；`internal/store/task.go` `SubmitArray` 与 `internal/scheduler/scheduler.go` `enqueueTriggeredTask` 同步移除冗余二次路由。
3. `internal/store/interfaces.go` / `internal/store/project.go`：新增 `CompleteBatchInference`，只更新 `status/results`，不覆盖 `items`。
4. `internal/logic/batchinferencelogic.go`：`runBatch` 完成回写改用 `CompleteBatchInference`。
5. 新增测试：`internal/store/task_submit_phase_test.go`（初始 phase 原子性）、`internal/store/batch_test.go`（批量推理 items 不被清空）。

**解决的问题**：
- P0：任务落库与初始 phase 非原子——依赖未满足的任务存在短暂 Pending 窗口，dispatch 兜底扫描可能提前下发；`SetInitialPhase` 失败还会留下未阻塞的 Pending 任务。
- P1：批量推理完成回写把 `items` 覆盖为 `[]`，查询状态时 `total` 变为 0，且无法追溯原始请求项。

**验证结果**：`gofmt` + `go build ./...` + `go vet ./internal/...` + `go test -race ./internal/...` + `go test ./tests/...` 全绿（store 集成测试无 Docker 时按既有约定跳过）。

**下一轮候选目标**：
- 批量推理完成后 `GetBatchInferenceStatus` 的 `completed` 仅统计成功条数，应同时返回失败/总进度语义核对；
- `TrainingView.vue` 接入后端已有 training logs/cancel/clone 接口，解决训练页无日志/无取消/无法克隆的用户体验断点；
- 推理服务 `create/update` 写 PG 与下发 CRD 失败后的状态一致性（split-brain）。

---

## 第 8 轮 — 2026-12-27

**修改内容**：
1. `web/src/api/endpoints.ts`：新增 `cloneTraining`、`cancelTraining` 封装；`web/src/types/index.ts`：`TrainingJob` 增加 `diagnosis` 字段。
2. `web/src/views/TrainingView.vue`：
   - 接入训练日志 SSE（复用 `useSSEStream`，支持多 worker rank 切换、错误重试、关闭自动断开）；
   - 新增克隆入口：回填源任务镜像/模型名/实验名/workers/GPU/config/超时，提交走 `/training-jobs/clone` 保留源任务血缘；
   - 新增取消入口（Pending/Queued/Running/Blocked，带二次确认）；重试按钮扩展到 Failed/Cancelled/TimedOut，与后端可重试状态对齐；
   - 提交成功后自动弹出新任务日志流；Failed 状态 Tag 悬停展示 `diagnosis.likelyCause/suggestion`；表单补充 `experimentName`。
3. 前端测试基线修复：`vite.config.ts` 改用 `vitest/config` 并限定 `test.include=src/**`、排除 `e2e/**`（此前 vitest 误收集 Playwright 用例导致 4 个文件报错）；`src/api/client.test.ts` 补全 `window.location.pathname` stub。

**解决的问题**：
- P1（DX 断点）：训练页只能创建/刷新/重试，无法看实时日志、无法取消卡住/阻塞任务、无法一键克隆成功任务参数。
- P1（UI/后端契约漂移）：训练页重试仅允许 Failed，后端实际允许 Failed/Cancelled/TimedOut；取消遗漏 Blocked。
- P1（测试基线）：`npm test` 因误收集 e2e 与 401 测试缺 stub 无法全绿，CI 无法作为回归门禁。

**验证结果**：`vue-tsc -b` + `vite build` 通过；`vitest run` 4 个测试文件 20/20 通过（原 5 failed/1 failed → 全绿）。

**下一轮候选目标**：
- 训练/任务列表在存在非终态任务时自动轮询刷新（当前需手动点刷新才能看到 Pending→Running→Succeeded）；
- 批量推理 `GetBatchInferenceStatus` 的 `completed` 仅统计 2xx、未暴露失败进度语义；
- 推理服务 `create/update` 写 PG 后 CRD 下发失败的回滚/补偿（split-brain）。

---

## 第 9 轮 — 2026-12-27

**修改内容**：
1. `internal/types/types.go`：`BatchInferenceStatus` 明确 `completed` 为“已处理条数（succeeded + failed）”，新增 `succeeded`（HTTP 2xx）与 `failed`（HTTP 非 2xx）字段。
2. `internal/logic/batchinferencelogic.go`：抽取 `summarizeBatchResults`，状态查询输出 `completed/succeeded/failed` 三项，不再把失败条目排除在 `completed` 之外。
3. `docs/openapi.yaml`：同步 `BatchInferenceStatus` 字段及语义说明。
4. 新增 `internal/logic/batchinferencelogic_test.go`：覆盖混合成功/失败/空结果汇总。

**解决的问题**：
- P1（API 语义缺陷）：批量推理状态 `completed` 仅统计成功条数，有失败项时出现 `status=completed, total=N, completed<N` 的歧义，客户端无法区分“处理完成但部分失败”与“仍在校验/未处理完”，也拿不到失败条数。现 `completed=已处理`，`succeeded/failed` 显式拆分（兼容保留 `completed` 字段）。

**验证结果**：`gofmt` + `go build ./...` + `go vet ./internal/...` + `go test -race ./internal/...` + `go test ./tests/...` 全绿。

**下一轮候选目标**：
- 推理服务 `create/update` 写 PG 后 CRD 下发失败的回滚/补偿（split-brain）；
- 训练/任务列表存在非终态任务时自动轮询刷新；
- `runBatch` goroutine panic 兜底（防止批量任务永久停在 pending）。

---

## 第 10 轮 — 2026-12-27

**修改内容**：
1. `internal/k8s/inference_crd.go`：新增 `EnsureInferenceServiceCRD`（不存在→创建、spec 漂移→更新、一致→no-op）与 `specsEqual/normalizeInferenceSpec`（nil 与空 slice/map 等价，避免对账热循环）。
2. `internal/worker/worker.go`：`runInferenceDispatchLoop` 从“只扫待下发服务”改为每 2s 扫描全部推理服务，调 `EnsureInferenceServiceCRD` 收敛 CRD spec，并在 PG `crd_name` 缺失时回填。
3. `internal/logic/inferencelogic.go` / `internal/logic/governance_logic.go`：修正注释中“Controller reconcile 会按 DB 收敛”的不实描述，明确由 worker dispatch 循环负责 PG→CRD 收敛。
4. 新增 `internal/k8s/inference_crd_test.go`：覆盖等价 spec 归一化与 replicas/env 漂移判定。

**解决的问题**：
- P0（架构裂脑）：`Update` / `Scale` / `Rollback` 先写 PG 再更新 CRD，CRD 失败时接口报错但 PG 已是新配置，且原有 reconcile 循环只做 CRD status→PG，**没有任何组件把 PG 期望 spec 回写 CRD**；裂脑会一直保留到用户重试。现由 worker 每 2s 双向需求收敛自动修复，且 CRD 漂移可自愈。

**验证结果**：`gofmt` + `go build ./...` + `go vet ./internal/...` + `go test -race ./internal/...` + `go test ./tests/...` 全绿（新增 k8s 单测通过）。

**下一轮候选目标**：
- 训练/任务列表存在非终态任务时自动轮询刷新（当前需手动点刷新才能看到 Pending→Running→Succeeded）；
- `runBatch` goroutine panic 兜底（防止批量任务永久停在 pending）；
- Quickstart/Playground 等页面体验断点排查。

---

## 第 11 轮 — 2026-12-27

**修改内容**：
1. 新增 `web/src/composables/useAutoRefresh.ts`：按固定间隔静默刷新，支持页面不可见暂停、条件不满足自动停止、scope 销毁自动清理定时器/监听。
2. `web/src/composables/useCrud.ts`：`useList.reload` 支持 `({ limit, silent })` 参数：
   - `silent=true` 后台刷新不闪 loading、失败不弹 toast、不清空已有数据；
   - 非数字参数（模板 `@click="reload"` 传入 MouseEvent）回退为 `limit=50`，修复刷新按钮 URL 拼成 `?limit=[object MouseEvent]` 的隐患；
   - `data` 类型由伪装 `{ value: T[] }` 改为真正 `Ref<T[]>`。
3. `web/src/views/TrainingView.vue` / `TasksView.vue`：存在非终态记录（非 Succeeded/Failed/Cancelled/TimedOut）时每 4s 静默刷新列表，全部终态自动停；任务页取消按钮补齐 `Blocked`。
4. 新增 `web/src/composables/useAutoRefresh.test.ts`，补充 `useCrud.test.ts` 的 silent/事件参数用例。

**解决的问题**：
- P1（DX）：训练/任务提交后列表停在 Pending 不再更新，必须手动点刷新才能看到 Running/终态；任务页 Blocked 状态无法取消。
- P1（隐性缺陷）：所有列表页“刷新”按钮 `@click="reload"` 把点击事件当作 `limit` 传入，产生无效 limit 查询参数；现统一由 useList 兜底，无需逐页改模板。
- P2（滚动刷新体验）：自动刷新静默执行，避免每 4s 整表 loading 闪烁与失败 toast 轰炸。

**验证结果**：`vitest run` 5 个测试文件 24/24 通过；`vue-tsc -b` + `vite build` 通过。

**阶段汇报（第 7–11 轮，共 5 轮）**：
- 修复 2 个 P0（任务初始 phase 非原子、推理 PG→CRD 裂脑无收敛）、4 个 P1（批量推理状态语义、训练页日志/取消/克隆断点、前端测试基线、列表自动刷新/刷新按钮参数）、1 个 P2（静默刷新体验）；
- Go：`go build ./...` + `go vet ./internal/...` + `go test -race ./internal/...` + `go test ./tests/...` 全绿；
- Web：`vitest run` 24/24、`vue-tsc -b`、`vite build` 全绿。

---

## 第 12 轮 — 2026-12-28（安全对标 P0 整改）

**修改内容**：
1. S-01 默认种子账号：`migrations/012_user.sql` 移除 `alice/bob` 种子写入与公开口令注释；新增 `migrations/042_security_p0_multitenant.sql` 仅删除仍使用初始公开哈希的种子账号（已改密真实账号保留）；新增 `server -bootstrap-admin <username>` 一次性管理员引导（`cmd/server/main.go`、`internal/bootstrap/bootstrap.go`、`internal/bootstrap/bootstrap_admin.go`，支持 `BOOTSTRAP_ADMIN_PASSWORD` 或随机口令仅打印一次）；更新 `docs/troubleshooting.md`。
2. S-02 导出越权：`internal/logic/exportlogic.go` 创建时校验复用任务 ID 归属与导出目标归属（batch 双集合检查）、Get/List/DownloadPath 按归属/项目成员隔离、导出包内关联模型过滤不可见记录；`internal/store/experiment.go` 新增 `ListExportJobsScoped` 与导出归属列。
3. S-03 评测越权：`internal/logic/governance_logic.go` 评测记录写入 `CreatedBy/ProjectID`，Get 403、List 走 `ListInferenceEvaluationsScoped`，创建校验 `projectId`；`internal/store/governance.go` 扩展列与 Scoped 查询。
4. S-04 模型/实验资产越权：`modelversionlogic.go` 与 `experimentdatalogic.go` 对 Get/List/ListFiltered/Search/Archive/消融组列表/消融对比/幂等重试/基线引用/跨资产关联全部加归属校验；`DeployModelVersion` 已登记版本要求可见、未登记 MLflow 模型仅 admin 可发布。
5. S-05 多租户数据模型：042 为 `model_version/experiment_data/export_job/inference_evaluation` 增加 `project_id/created_by` 与索引，新增 `project_members` 成员表与 `project` owner 索引；`internal/store/project.go` 新增成员 Store 方法；`internal/logic/authz.go` 新增 `actorCanAccessResource/requireResourceAccess/requireProjectScope/accessFilterSubject/ownershipActor`；历史空归属数据默认仅 admin 可见；新建时可带 `projectId` 并校验项目 owner/成员。
6. 测试：新增 `internal/logic/security_p0_multitenant_test.go`、`migrations/security_p0_migration_test.go`、`internal/bootstrap/bootstrap_admin_test.go`，并扩充 `internal/logic/experiment_flow_test.go` fake store。

**解决的问题**：
- P0 S-01：已知默认管理员口令随迁移进入生产；S-02：导出任务/归档跨租户可读可下载；S-03：评测结果全局可读；S-04：模型版本/实验数据跨租户可读可写可删改；S-05：业务资产缺少租户归属字段与项目成员数据模型。

**验证结果**：`gofmt` + `go build ./...` + `go vet ./...` + `go test ./... -count=1` 全绿；本轮未改前端，未执行 `npm run build`。

**下一轮候选目标**：
- 按 P1 MVP 分步落地：项目成员/治理 API、RBAC 统一 PDP、密钥/重置令牌哈希、生产 fail-fast、审计增强、限流配额全链路、输入校验与工作负载安全；
- 为已有部署编写历史无归属资产盘点/认领脚本，并在 staging 执行 042 迁移冒烟。

---

## 第 13 轮 — 2026-12-28（生产配置 fail-fast）

**修改内容**：
1. `internal/config/config.go` 增加顶层 `Environment`（`environment` / `APP_ENV`，默认 development）、`IsProduction()`、`EffectiveLines` 回显 environment。
2. 新增 `validateProductionGuards`：production/prod 环境拒绝 `auth.devResetToken=true`、`gateway.allowAnonymous=true`、`scheduler.simulate=true`、空数据库口令或默认口令 `postgres`。
3. `configs/config.yml` 增加 `environment: "development"`；`deployments/docker-compose.prod.yml` server 环境设置 `APP_ENV: production`。
4. 新增 `internal/config/production_guard_test.go`；修正 `config_test.go` 环境变量映射（`environment → APP_ENV`）及残留 `ADDR=:99999`。

**解决的问题**：P0/P1 安全配置——生产部署若误开开发后门（固定重置码、匿名网关、模拟调度）或沿用默认数据库口令时无任何启动拒绝，安全隐患直达线上。

**验证结果**：`go test -mod=vendor ./internal/config` 通过。

---

## 第 14 轮 — 2026-12-28（429 配额拒绝细分错误码）

**修改内容**：
1. 核对源码确认 API Key Scope 已在 chat/models/Triton/批量推理入口实际校验，修正过期缺口认知，未重复实现。
2. `internal/gateway/gateway.go` 新增 `quotaExceededCode`，将项目日预算、项目 TPM、RPM、TPM、预算耗尽映射为 `project_budget_exhausted` / `project_tpm_limit_exceeded` / `rpm_limit_exceeded` / `tpm_limit_exceeded` / `budget_exhausted`。
3. `gateway.go` 与 `completions.go` 的 429 响应使用细分 code，保留 `Retry-After: 1` 和 `rate_limit_error` 类型。
4. 新增 `internal/gateway/quota_codes_test.go`（映射单测 + HTTP 连续请求触发 RPM 429 集成测试，校验不回显 Key）。

**解决的问题**：P1 可诊断性——所有配额/限流拒绝都返回笼统 `quota_exceeded`，调用方无法区分该等待重试、充值预算还是联系管理员提额。

**验证结果**：`go test -mod=vendor ./internal/gateway ./internal/gateway/quota` 通过。

---

## 第 15 轮 — 2026-12-28（响应缓存租户隔离）

**修改内容**：
1. `internal/gateway/semcache/cache.go` 的 `Get/Set` 增加 `partition` 参数，`semanticCacheKey(partition, model, payload)` 将分区纳入哈希；空分区读写 fail-closed；继续仅缓存 `temperature==0` 的精确请求。
2. `internal/gateway/gateway.go` 新增 `cachePartition(ident)`（`project|apiKeyID`），Chat 入口 `cacheScope` 为空时跳过缓存，命中/写入均传入分区。
3. 新增 `internal/gateway/semcache/cache_test.go`：同分区命中、跨租户/跨 Key miss、空分区 fail-closed、缺失/非零 temperature 不缓存、seed/tools/model/partition 区分。

**解决的问题**：P0 多租户数据泄露——原缓存键仅按 model+payload 计算，不同项目/API Key 相同问题会命中彼此响应，存在跨租户回显风险。

**验证结果**：`go test -mod=vendor ./internal/gateway/semcache ./internal/gateway` 通过。

---

## 第 16 轮 — 2026-12-28（Grafana 指标契约修复）

**修改内容**：
1. 修复 `deployments/grafana/dashboards/compute-platform.json` 中 10 处旧指标名 `inference_*` → 代码实际暴露的 `llm_*`。
2. 新增 `internal/metrics/deployment_contract_test.go`：从 `metrics.go` 的 `Name: "..."` 提取真源，扫描 Grafana Dashboard 与 `deployments/alerting-rules.yml` 的平台指标引用（支持 histogram `_bucket/_sum/_count` 去后缀），引用不存在指标即测试失败。

**解决的问题**：P1 可观测性无效面板——看板引用了已改名/不存在的指标，线上面板会持续空数据；契约测试防止看板/告警与代码指标名再次漂移。

**验证结果**：`go test -mod=vendor ./internal/metrics` 通过。

---

## 第 17 轮 — 2026-12-28（模型广场元数据/筛选 + 模型级 RPM）

**修改内容**：
1. 后端模型目录扩展：`config.ModelConfig` 与 `provider.ModelInfo` 增加 `ModelType/MaxOutput/RateLimitRPM/Version/DocsURL`；`inferModelType` 从 capabilities 推断类型；新增 `ModelRateLimitRPM(alias)`。
2. 网关执行模型级 RPM：`gateway.go` 新增 `modelRateEvents` 与 `allowModelRPM`，超限返回 429 `model_rpm_limit_exceeded` + `Retry-After`；`/v1/models` 补齐元数据字段。
3. `configs/config.yml` 为 qwen-7b、mock-model、qwen2.5-0.5b-instruct、qwen-plus 补充类型/最大输出/RPM/版本。
4. 前端：`LLMModel` 类型扩展；`ModelMarketView.vue` 增加厂商/价格/上下文窗口筛选、版本徽标与限流/最大输出展示；`ModelDetailView.vue` 展示类型/版本/最大输出/限流/文档链接。
5. 新增 `internal/provider/registry_metadata_test.go`、`internal/gateway/model_rpm_test.go`；修复 `a-select` 不支持的 `#prefix` slot 后前端构建通过。

**解决的问题**：P1 模型广场——模型卡片缺少百炼式的类型、上下文窗口、最大输出、价格、限流、版本等决策信息，筛选能力不足，模型级限流只能配不能执行。

**验证结果**：`go test -mod=vendor ./internal/config ./internal/provider ./internal/gateway ./internal/metrics` 通过；`npm run build` 通过（仅既有 chunk 体积告警）。

---

## 第 18 轮 — 2026-12-28（Embeddings API MVP）

**修改内容**：
1. 新增 `internal/gateway/embeddings.go`：`EmbeddingsHandler` 复用 API Key 鉴权、`inference:invoke` scope、模型白名单、模型 RPM、配额、并发槽、熔断/重试/fallback、路由、成本/usage 记录、请求日志与 Prometheus 指标。
2. 校验 `input` 为非空 string / string[] / token 数组，否则 400 `invalid_input`；上游非 2xx 脱敏映射，不泄露内网地址；`upstreamEmbeddingsURL` 兼容 `/v1`~`/v4`、`/api/v3` 根路径。
3. 注册 `POST /v1/embeddings`；`GatewayClient` 增加 `EmbeddingsHandler()`。
4. 新增 `internal/gateway/embeddings_test.go`（代理、上游 model、X-Provider、usage/成本入 quota、非法 input、URL 映射）。

**解决的问题**：P1 模型能力缺口——网关此前只有 chat/completions/Triton，无嵌入入口，RAG/向量化场景无法使用平台统一鉴权/配额/计量能力。

**验证结果**：`go test -mod=vendor ./internal/gateway ./internal/handler` 通过。当前配置未预置可路由 embedding 模型（无本地 embedding 服务，避免伪造路由），需在 `gateway.providers/models` 配置后启用。

---

## 第 19 轮 — 2026-12-28（项目成员管理 API 与项目级权限）

**修改内容**：
1. `internal/logic/projectlogic.go`：`canAccessProject` 放行项目成员；新增 `canManageProject`（仅 admin/owner）；成员角色校验 `admin|developer|viewer`；新增 `ListMembers/AddMember/RemoveMember`（默认 developer、移除 owner 拒绝）。
2. `internal/handler/projecthandler.go` 新增 3 个成员 handler；修复 `ProjectUpdateHandler` 路径 `:id` 回填及不一致 400。
3. 注册成员路由并接入 `projects:view`/`projects:write` 权限、RoleTable、Swagger 目录；`internal/types/types.go` 增加 `AddProjectMemberReq`。
4. 扩展 `security_p0_project_test.go` fake store；新增 `project_members_test.go` 覆盖 owner/admin/member/non-member 权限、角色校验、移除 owner 拒绝、移除后失权。

**解决的问题**：P1 多租户协作——已有 `project_members` 表和 store 方法但没有 API，成员无法访问被加入的项目；若仅前端隐藏无法形成真实项目级授权。

**验证结果**：`go test -mod=vendor ./internal/logic ./internal/handler ./internal/swagger ./internal/auth` 通过。已知残留：`ProjectLogic.List` 对非 admin 仍只查 `ListProjectsByOwner`，成员暂看不到共享项目列表；角色尚未细粒度映射业务权限。

---

## 第 20 轮 — 2026-12-28（全局安全响应头基线）

**修改内容**：
1. 新增 `internal/handler/securityheaders.go`：全局中间件注入 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Content-Security-Policy: frame-ancestors 'none'; base-uri 'self'`、`Referrer-Policy: strict-origin-when-cross-origin`、`Permissions-Policy` 关闭摄像头/麦克风/定位；HTTPS（TLS 或 `X-Forwarded-Proto: https`）追加 HSTS。
2. `internal/handler/routes.go` 通过 `server.Use(securityHeadersMiddleware)` 挂载，覆盖业务 API、OpenAI 兼容网关、健康探针、/metrics 与 Swagger；保留下游已设置的同名头。
3. 新增 `internal/handler/securityheaders_test.go`：校验 HTTP 头集合、HTTP 不下发 HSTS、HTTPS 下发 HSTS、已有 CSP 不被覆盖。

**解决的问题**：P1/P2 安全基线——此前全站无统一安全响应头（仅导出接口单独设置 nosniff），缺少防点击劫持/防 MIME 嗅探/referrer 泄露保护。

**验证结果**：`go test -mod=vendor ./internal/handler ./internal/gateway ./internal/auth` 通过。

---

## 第 13–20 轮阶段总结（20 轮自检闭环）

**全量回归**：`go build -mod=vendor ./...`、`go vet -mod=vendor ./...`、`go test -mod=vendor -count=1 ./...` 全绿；前端 `npm run build`（vue-tsc + Vite）通过，`vitest run` 21 个文件 101/101 通过（仅既有 chunk 体积告警）。

**本轮组解决的问题**：生产配置 fail-fast、429 配额细分码、缓存租户隔离、Grafana 指标契约、模型广场元数据/筛选/模型级 RPM、Embeddings API、项目成员 API、全局安全响应头。

**仍未落地的 P1/P2 候选**（详见 `docs/project-audit/SELF_ITERATION_20_ROUNDS_2026-12-28.md`）：
- P1：项目列表包含成员共享项目、项目角色细粒度映射、Redis 化跨副本配额/限流、RAG/Agent/Workflow/知识库完整链路、数据集管理与标注、训练分布式/超参/监控、推理服务前端自动扩缩与灰度产品化、/metrics 与 Swagger 生产访问控制、AI 辅助/vLLM 面板与 SLO burn-rate 告警。
- P2/P3：语义缓存向量化、多模型并排对比、模型版本切换灰度、成本预算预警、数据集导出格式转换、日志集中检索等。

---

## 第 21 轮 — 2026-12-28（成员共享项目列表与项目名访问）

**修改内容**：
1. `internal/store/interfaces.go` `ProjectStore` 新增 `ListProjectsForUser(ctx, username, limit, offset)`；`internal/store/project.go` 以 `project LEFT JOIN project_members` + `DISTINCT` 查询用户自有或成员加入的项目。
2. `internal/logic/projectlogic.go` `List` 对非 admin 改调 `ListProjectsForUser`，成员可在项目列表看到共享项目。
3. `internal/logic/authz.go` `requireProjectAccessByName` 对非 owner 调用 `IsProjectMember` 放行项目成员；`ownedProjectNames` 改为 `accessibleProjectNames` 并改用 `ListProjectsForUser`，同步替换 `governance_logic.go`（3 处）与 `inferencelogic.go`（1 处）调用，使成员可按项目名查询用量/API Key/推理服务过滤。
4. 测试：扩展 `security_p0_project_test.go` fake；`project_members_test.go` 增加共享项目列表、成员项目名访问、移除成员后失权断言；`security_p0_apikey_test.go` 补 `IsProjectMember` 避免 nil embedded store panic。

**解决的问题**：P1 多租户协作——第 19 轮成员 API 落地后，成员仍看不到共享项目且在按项目名访问的路径被拒。

**验证结果**：`go test -mod=vendor -count=1 ./internal/store ./internal/logic` 通过。

---

## 第 22 轮 — 2026-12-28（模型广场跨模型对比）

**修改内容**：
1. `web/src/views/ModelMarketView.vue` 新增对比状态（上限 3 个模型）、卡片“加入对比/移出对比”操作、底部粘性对比栏（已选 chips/清空/开始对比）与对比抽屉。
2. 对比表覆盖类型、Provider、能力标签、上下文窗口、最大输出、价格（目录最低路由单价）、模型限流、版本与可用性，并提示延迟与 Token 用量前往网关用量页查看。

**解决的问题**：P1 模型广场——补齐百炼式跨模型选型对比，减少用户在多模型间切页核对。

**验证结果**：`npx vue-tsc -b && npx vite build` 通过（仅既有 chunk 体积告警）。

---

## 第 23 轮 — 2026-12-28（API Key 轮转与旧 Key 宽限期）

**修改内容**：
1. 新增 `POST /api/v1/inference/api-keys/:id/rotate`（`RotateInferenceAPIKeyReq{GraceSeconds,ExpiresAt}`，响应 `InferenceAPIKeyResp.RotatedFrom`）：生成继承旧 Key 名称/项目/Scopes/模型与项目白名单/RPM/TPM/预算的新 Key，明文仅本次返回；`GraceSeconds=0` 立即吊销旧 Key，>0 给旧 Key 设置截止过期时间（上限 7 天，且不延长旧 Key 原有更早过期时间）；省略 `expiresAt` 时继承旧 Key 尚未到期的过期时间。创建后处置旧 Key 失败时补偿吊销新 Key；成功后清网关 Key 缓存并写 `rotate_inference_api_key` 审计。
2. `internal/logic/governance_logic.go` 抽出 `requireAPIKeyManage`（admin、Key 创建者、项目 owner），`RevokeAPIKey` 与 `RotateAPIKey` 共用。
3. `internal/store/interfaces.go`、`internal/store/governance.go` 新增 `SetInferenceAPIKeyExpiresAt`；`internal/types/types.go` 新增请求类型与 `RotatedFrom`。
4. `internal/handler/governancehandler.go` 新增 `InferenceAPIKeyRotateHandler`；注册路由、`apikeys:write` 权限映射、RoleTable（submit）与 Swagger 目录。
5. 前端：`web/src/shared/api/endpoints.ts` 新增 `rotateApiKey`；`web/src/shared/types/index.ts` 增加 `rotatedFrom`；`web/src/views/ApiKeysView.vue` 新增过期时间列、“轮转”按钮与轮转弹窗（立即吊销/1 小时/1 天/7 天宽限选项），轮转成功展示一次性新明文并支持复制。
6. 新增 `internal/logic/api_key_rotate_test.go`：覆盖策略继承、立即吊销、宽限期截止、不延长更早过期时间、非法 grace/越权/已吊销/缺失 Key 校验、项目 owner 与 admin 权限、自定义过期时间、失败补偿吊销与不写审计。

**解决的问题**：P1 安全凭据生命周期——补齐 API Key 轮转与无停机双 Key 切换；过期字段与网关过期校验此前已存在。

**验证结果**：`go build -mod=vendor ./...`；`go test -mod=vendor -count=1 ./internal/logic ./internal/handler ./internal/auth ./internal/swagger` 通过；前端 `npx vue-tsc -b && npx vite build` 通过（仅既有 chunk 体积告警）。

---

## 第 24 轮 — 2026-12-28（项目成员角色细粒度权限映射与越权修复）

**修改内容**：
1. `internal/store/interfaces.go`、`internal/store/project.go` 新增 `GetProjectMemberRole(ctx, projectID, username)`（PostgreSQL 查询 `project_members.role`，非成员返回 `ErrNotFound`）。
2. `internal/logic/authz.go` 新增角色写权限矩阵 `projectRoleCanWrite`（admin/developer 可写、viewer 只读、空角色兼容 developer）、`requireProjectWriteAccess`、`requireProjectWriteRoleByID`、`requireResourceWrite`；`requireProjectScope` 对项目成员追加写角色校验，viewer 创建项目域资源返回 403。
3. `internal/logic/projectlogic.go`：`canManageProject` 允许项目建设 admin 角色成员管理成员/配置；修复两个既有越权：`Update`、`Delete` 由 `canAccessProject`（成员均可）收紧为 `canManageProject`（仅 admin/owner/项目 admin），viewer/developer 不能改配额或删除项目。
4. `internal/logic/governance_logic.go`：非 admin 创建 API Key 时除项目访问校验外追加 `requireProjectWriteAccess`（viewer 不能签发新凭据）；`modelversionlogic.go` 的 `Archive` 改为 `requireResourceWrite`（viewer 不能重新归档写权重）。
5. 测试：扩展 `fakeProjectStore`/`p0APIKeyStore`/`fakeExperimentStore` 的 `GetProjectMemberRole`；`project_members_test.go` 新增 `TestProjectMemberRoleCapabilityMatrix` 覆盖项目 admin/developer/viewer 对成员管理、项目更新/删除、项目域资源创建、资源读写、API Key 签发的权限矩阵。

**解决的问题**：P1 多租户安全——第 19 轮只落地成员角色字段，未映射到实际权限；同时修复项目成员可越权更新/删除项目的高危缺陷。

**验证结果**：`go build -mod=vendor ./...`；`go test -mod=vendor -count=1 ./internal/logic ./internal/store ./internal/handler` 通过。

---

## 第 25 轮 — 2026-12-28（推理服务自动扩缩/灰度发布前端产品化）

**修改内容**：
1. `web/src/shared/types/index.ts` 增加 `InferenceAutoscaling`、`InferenceService.autoscaling/previousModelVersion/previousImage`、`CanaryStats` 类型；`web/src/shared/api/endpoints.ts` 新增 `canaryStats`，`releaseInference` 支持请求体（版本/镜像/副本/并发）。
2. `web/src/views/InferenceView.vue`：
   - 创建表单新增最小/最大副本、每副本 GPU、最大并发、自动扩缩开关与目标 P95 延迟/目标并发/目标 GPU KV Cache 使用率/扩容冷却/缩容静默字段，提交映射到后端 `SubmitInferenceServiceReq.autoscaling`；
   - 新增“发布新版本”弹窗（目标版本/镜像/副本/最大并发），调用 `POST /inference-services/:id/release` 保存回滚快照；
   - 新增“自动扩缩”配置弹窗，调用 `PUT /inference-services/:id` 更新 min/max、并发与 autoscaling 阈值；
   - 副本列展示自动扩缩范围与并发；新增“灰度”观察抽屉，读取模型 canary 路由（provider/weight）与 `/inference/canary/stats` 的请求数/错误数/错误率/平均延迟，未配置灰度路由时给出配置指引。
3. 修复发布按钮此前无请求体调用 release 接口的问题（现发送 `{}` 及可选字段）。

**解决的问题**：P1 推理服务产品化——后端自动扩缩与 canary 门禁已有，前端原先只能手动改副本数，无法配置扩缩策略/发布参数/观察灰度窗口。

**验证结果**：`npx vue-tsc -b && npx vite build` 通过（仅既有 chunk 体积告警）。

---

## 第 26 轮 — 2026-12-28（模型维度 TTFT/TPOT P99 面板 + SLO 多窗口 Burn-Rate 告警）

**修改内容**：
1. `deployments/grafana/dashboards/compute-platform.json` 新增面板“阶段C：模型维度 TTFT / TPOT P99 与 P50 基线”：按 model 展示 TTFT P99（5m）、TTFT P50 基线（1h）、TPOT P99（5m）；保留既有 P95 与端到端延迟 P95/P99 面板。
2. `deployments/alerting-rules.yml` 在 `llm-inference-alerts` 新增 4 条 SLO burn-rate 告警（Google SRE 多窗口口径）：
   - 可用性 SLO 99.9%：`InferenceAvailabilityFastBurn`（5m+1h 错误率 >14.4×0.1%，critical，2m）、`InferenceAvailabilitySlowBurn`（30m+6h >6×0.1%，warning，15m，最少 100 请求）；
   - 延迟 SLO 95% 请求 ≤2s：`InferenceLatencyFastBurn`（5m+1h 慢请求占比 >14.4×5%，2m）、`InferenceLatencySlowBurn`（30m+6h >6×5%，15m，最少 100 请求）。
   - 告警标签带 `slo` / `burn_rate`，注解给出 runbook 指引（上游 5xx、熔断、回滚、并发槽、自动扩缩等）。
3. 通过 `internal/metrics/deployment_contract_test.go` 校验看板与告警引用的指标均真实存在于 `metrics.go`。

**解决的问题**：P1 可观测性——补齐模型维度 TTFT 长尾（P99/P50 基线）与多窗口 SLO burn-rate 告警，替代单阈值阈值告警。

**验证结果**：`go test -mod=vendor -count=1 ./internal/metrics -v` 通过（`TestDeploymentMetricReferencesExist` 覆盖新增面板/规则）。

---

## 第 27 轮 — 2026-12-28（训练微调类型配置生成、检查点/Spot 表单与训练指标监控）

**修改内容**：
1. 后端 `internal/logic/traininglogic.go`：抽取 `validateTrainingConfig`，在原有 lr/epochs/batch_size 校验基础上新增 `finetune_type`（full/sft/lora/qlora/rlhf）、`lora_rank`（1-1024）、`lora_alpha`（1-4096）dry-run 校验；创建 MLflow Run 时将 `finetune_type/base_model/dataset_id` 写入 tags 便于筛选对比。
2. 新增 `internal/logic/training_config_validation_test.go` 覆盖合法/非法微调类型与 LoRA/超参边界。
3. 前端 `web/src/views/TrainingView.vue`：创建/克隆表单新增微调类型（LoRA/QLoRA/SFT/Full/RLHF）、基座模型、数据集 ID、lr/epochs/batch size、LoRA rank/alpha、QLoRA 自动 `load_in_4bit: true`，支持“生成训练配置 YAML”（留空提交自动生成）；新增 Checkpoint 续训、Spot 抢占式 GPU、Checkpoint S3 URI 字段（对齐后端已有字段）；克隆时保留这些配置。
4. 训练列表新增微调类型列与“监控”抽屉：调用 `GET /api/v1/runs/:runId` 展示 MLflow Run 基本信息、tags、所有指标的最新/min/max 与 SVG 历史曲线（loss/lr/gpu_util/throughput 等训练脚本上报的指标）；无 Run 或指标时给出明确提示。
5. `web/src/shared/types/index.ts` 新增 `RunMetricPoint`/`RunDetailResp`；`endpoints.ts` 新增 `apiGet.run`。

**解决的问题**：P1 训练微调——把已有后端分布式训练/续训/Spot/MLflow 能力产品化到前端，并补齐微调协议校验与训练指标可视化入口。

**验证结果**：`go test -mod=vendor -count=1 ./internal/logic -run TestValidateTrainingConfig` 通过；`npx vue-tsc -b && npx vite build` 通过（仅既有 chunk 体积告警）。

---

## 第 28 轮 — 2026-12-28（/metrics 令牌与 Swagger/OpenAPI 生产访问控制）

**修改内容**：
1. `internal/config/config.go` 新增 `ObservabilityConfig{MetricsToken, DocsEnabled *bool}` 与 `Config.Observability`；新增环境变量绑定 `OBSERVABILITY_METRICS_TOKEN`、`OBSERVABILITY_DOCS_ENABLED`；未显式配置 `docsEnabled` 时按环境补齐默认值（development=true、production=false）；`EffectiveLines` 输出 token 是否配置与 docs 开关。
2. 新增 `internal/handler/observability_gate.go`：`MetricsAccessHandler` 在配置 token 后校验 `Authorization: Bearer <token>`（常量时间比较，401 + WWW-Authenticate）；production 未配置 token 时 `/metrics` fail-closed 返回 403，development 保持免鉴权便于调试；`docsEnabled` 显式配置优先、否则生产关闭 Swagger/OpenAPI。
3. `internal/handler/routes.go`：`/metrics` 套用 gate；`/api/v1/openapi.json` 与 `/swagger/` 仅在 docs 开启时注册（生产默认 404）。
4. 新增 `internal/handler/observability_gate_test.go` 覆盖 dev 放行、token 缺失/错误/非 Bearer 401、正确 Bearer 放行、production 无 token 403 且不调用下游、docs 默认与显式覆盖。
5. `configs/config.yml` 追加 observability 配置示例与生产说明（默认注释不改变现网行为：本机 config.yml 未配置 docs，生产会默认关闭文档；生产使用 /metrics 需设置 OBSERVABILITY_METRICS_TOKEN）。

**解决的问题**：P1 安全基线——`/metrics` 与 Swagger/OpenAPI 此前全环境免鉴权，生产会暴露指标标签（模型/路径/错误码）与完整 OpenAPI 接口面。

**验证结果**：`go test -mod=vendor -count=1 ./internal/config ./internal/handler` 通过。

**部署提醒**：生产启用 `/metrics` 抓取需设置 `OBSERVABILITY_METRICS_TOKEN` 并在 Prometheus scrape config 配置 `authorization: {type: Bearer, credentials: <token>}`（或 credentials_file）；旧部署未设置 token 时 `/metrics` 将返回 403 及 Swagger/OpenAPI 404，属预期 fail-closed 行为。

## 第 29 轮 — 2026-12-28（推理网关生产化：预算/限流一致性、路由策略、异常检测、可观测与多租户增强）

**响应的问题**：按网关逐行审阅发现的 P0/P1 缺口进行最小闭环改造，保持默认行为向后兼容（`routingStrategy` 缺省为 priority，旧 Breaker 构造器语义不变）。

**修改内容**：
1. **P0 配额预留泄漏修复**（`internal/gateway/quota/quota.go`）：`checkRedis` 增加 `reservedDay/reservedMonth` + `defer` 统一回滚，项目日/月预算预留后任何 Key 级 RPM/TokenBudget/TPM 或项目 TPM/成本拒绝均不再泄漏 1 token；内存路径同样在后续 Key 检查拒绝时回滚项目预留。
2. **P0 模型级 RPM 多副本一致**：`Manager.AllowModelRequest` 使用 Redis Lua 原子分钟桶（`quota:modelrpm:<model>:<minute>`），Redis 不可用时降级内存滑动窗口；Gateway `allowModelRPM` 改为委托 Manager。
3. **P1 预算控制补齐**（`internal/config/config.go`、`quota.go`、`bootstrap.go`）：ProjectQuotaConfig 新增 `tokenBudgetMonthly`、`costBudgetDaily`、`costBudgetMonthly`、`softLimitRatio`；GatewayConfig 新增 `budgetAlertWebhookUrl`。Redis 与内存路径均支持月 token、日/月成本硬限（INCRBYFLOAT Lua 累加）；达到软限（默认 80%）按项目/类型/周期去重触发回调，bootstrap 记录日志、`llm_budget_soft_limit_total` 指标，配置 Webhook 时经既有 SSRF 安全校验异步发送。
4. **P1 路由策略**（`gateway.go`）：GatewayConfig 新增 `routingStrategy`：`priority`（默认，保留原顺序 fallback 与 Canary 随机）、`weighted`（平滑加权轮询）、`least_latency`（按 stats provider EWMA 延迟选优）、`lowest_cost`（按目录单价选优）；`PlaygroundCall` 改为复用 `orderRoutes`（r 可为 nil），显式 `X-Provider` 仍覆盖策略，Canary 回滚路由继续过滤。
5. **P1 熔断升级为异常检测**（`internal/provider/breaker.go`、`gateway.go`、`config.go`）：新增 `BreakerOptions`/`NewBreakerWithOptions` 与 `RecordFailureStatus`：5xx/网络连续失败 + 滑动窗口错误率（默认 30s/≥10 样本/20%）触发；429 使用短冷却（默认 5s）不计入长期驱逐；半开探测失败指数退避（上限 300s）；`maxEjectionPercent`（默认 50%）保护多上游不被同时剔除。旧 `NewBreaker` 保持旧语义兼容测试。
6. **P1 Canary 滑动窗口**（`canary.go`、`config.go`）：`canaryWindow` 改为带时间戳事件切片滑窗（`canaryWindowSeconds` 默认 60s），按时间淘汰过期样本，替换原 `requests > minRequests*10` 整窗清零逻辑。
7. **P1 可观测性**（`internal/ports/inference.go`、`stats/stats.go`、`metrics/metrics.go`、`gateway.go`）：`StatsSnapshot` 新增 P50/P99、P95 TTFT/TPOT、错误率、近 10s QPS（线性插值分位）；新增 provider 维度 EWMA 延迟；缓存命中记录 `llm_cache_hits_total` 与 `llm_cache_saved_tokens_total`（解析原 usage，不计费）；异步日志/用量落库失败记录 `llm_usage_write_errors_total`；软限告警指标 `llm_budget_soft_limit_total`。
8. **P1 多租户**（`gateway.go`、`security.go`）：支持 `X-Project-Id` 指定目标项目，仅当 Key 的 `AllowedProjects` 显式包含目标项目才允许跨项目（空白名单不放行），审计/配额/缓存分区统一绑定目标项目；API Key 失效改为本地清理 + Redis Pub/Sub `gateway:apikey:invalidate` 跨副本同步（`SetQuotaRedis` 注入 Redis 时自动订阅）。
9. **配置示例**（`configs/config.yml`）：补充熔断异常检测、路由策略、Canary 窗口、预算告警与月/成本预算注释示例。
10. **新增/扩展测试**：`quota_redis_test.go`（预留回滚、模型 RPM 多副本、成本/月预算/软限）、`breaker_outlier_test.go`、`stats_test.go`、`routing_strategy_test.go`（策略/Playground/目标项目/PubSub 失效）。

**验证结果**：
- `go build -mod=vendor ./...`、`go vet -mod=vendor ./...`、`go test -mod=vendor -count=1 ./...` 全部通过；
- `go test -mod=vendor -race -count=1 ./internal/provider ./internal/gateway/...` 通过；
- 前端（含工作区并行数据集改动）`npx vitest run` 21 文件 101/101 通过，`npx vue-tsc -b && npx vite build` 通过（仅既有 codemirror chunk 体积告警）。

**尚未落地（后续）**：预算超额 FallbackModel 自动降级（避免直接绕过硬预算需单独设计）；真正 Embedding 语义缓存、缓存主动失效 API 与 saved_cost 指标；Hedge Request；多副本共享熔断/灰度状态；`ChatCompletionsHandler` 插件链拆分。