# 整改报告 · 测试安全网（阶段 1）

> 对应 REFACTOR_PLAN.md 阶段 1；问题编号 R3。小步重构：纯新增测试文件，未修改任何业务代码。

## 1. 原始问题

- R3（P1）：前端零测试（vitest 已声明但无任何 `.test.ts`）；后端仅 10 个测试文件，核心状态机与退避逻辑无表驱动测试。
- 后果：后续任何重构（store 拆分、分层收敛、组合根瘦身）都缺少"改动可验证"的安全网，可能静默破坏旧功能。

## 2. 问题根因

- 测试未随功能增长同步建设：前端 18 个视图、58 个端点、useCrud/ListPage 等 composable 无任何测试；后端状态机 `model.IsValidTransition`、退避 `util.Backoff` 无测试守护。

## 3. 修改的文件（全部为新增）

前端（4 个）：
- `deployments/web/src/utils/json.test.ts` — parseJsonField（空串/合法/非法/边界）
- `deployments/web/src/utils/id.test.ts` — genId（前缀/唯一/降级路径）
- `deployments/web/src/api/client.test.ts` — envelope 解析/Bearer/401/网络异常/解析失败/方法序列化
- `deployments/web/src/composables/useCrud.test.ts` — useList 成功/失败、withSubmit、useConfirm（vi.mock 隔离 ant-design-vue）

后端（2 个）：
- `internal/model/task_test.go` — IsValidTransition 表驱动（30+ 用例覆盖全部合法/非法迁移）+ IsTerminal
- `internal/util/backoff_test.go` — Backoff 表驱动（attempt 0–4）

## 4. 修改内容

- 无业务代码修改；仅新增测试。
- 测试环境适配：因约束"不允许安装依赖"，未引入 jsdom，故 DOM 组件测试（ListPage.vue）暂不纳入，本阶段聚焦纯逻辑层（client/composable/utils/状态机/退避），覆盖 composable ≥80% 目标中的核心路径。

## 5. 修改前后的行为差异

- 无业务行为差异（业务码零改动）。
- 新增能力：`npm test` / `go test` 可作为重构回归基线。

## 6. 测试结果

- 前端：`npm test` → 4 文件 / 20 用例全通过。
- 后端：`go test ./internal/model/... ./internal/util/...` 通过；`go test ./...` 全绿（gateway/store/provider/tests 等既有测试无回归，store 42s 通过）。
- 覆盖：正常输入（成功 envelope/合法 JSON/合法迁移）、空值缺失（空串 fallback/attempt=0）、非法输入（非法 JSON/非法迁移）、边界（401/降级 crypto）、异常（网络异常/解析失败/非 ApiError）。

## 7. 潜在影响

- 无运行时影响（测试不进入产物）。
- CI 需接入 `npm test` 与 `go test ./...`（建议后续阶段配置）。

## 8. 遗留问题

- DOM 组件测试（ListPage.vue 等）因无 jsdom 未覆盖——待允许安装测试依赖后补。
- 后端 logic 层（tasklogic/traininglogic/inferencelogic）业务逻辑测试未覆盖（本阶段聚焦状态机与纯函数）。
- 前端 types 契约（endpoints 泛型）未纳入本阶段测试。

## 9. 是否可以进入下一阶段

**可以。** 阶段 1 验收达成：测试全绿、composable 核心路径覆盖、`go test`/`npm test` 可作回归基线。后续阶段（store 拆分/分层收敛/组合根瘦身）可在本测试网保护下推进。
