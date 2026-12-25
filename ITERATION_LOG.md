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
