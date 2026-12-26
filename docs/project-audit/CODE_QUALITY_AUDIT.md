# 代码质量审计 · CODE_QUALITY_AUDIT

> 证据均附文件路径/函数。等级：P0/P1/P2/P3（定义见 RISK_REGISTER）。

## A. 过大单元（可维护性）

| ID | 等级 | 证据 | 问题 | 建议 |
|----|------|------|------|------|
| C1 | P2 | `internal/store/task.go` 1282 行；`Store` 接口 ~120 方法含 `any` 返回（如 `CreateAuditLog(..., detail any)`） | 上帝文件/接口，聚合混杂，类型安全弱 | 按聚合拆 7 文件 + 收敛接口，禁 any 返回 |
| C2 | P2 | `internal/gateway/gateway.go` 1316 行，含 HTTP handler 逻辑 | 网关运行时与 HTTP 适配混层 | handler 迁至 handler 层；gateway 纯领域化 |
| C3 | P2 | `internal/types/types.go` 1152 行，~70 结构，含死结构（TaskListReq/StatsResp 等声明未用） | 契约文档失真 | 清理死结构；proto 作为单一事实源 |
| C4 | P2 | `cmd/server/main.go` 1102 行，含 8 循环 + drivePipeline 状态机 | 组合根承载业务，不可测 | 循环下沉 scheduler 子模块；pipeline 外迁 internal/pipeline |
| C5 | P3 | `internal/logic/traininglogic.go` 624 行、`tasklogic.go` 578 行 | 偏大 | 按子能力拆分 |

## B. 重复实现

| ID | 等级 | 证据 | 问题 | 建议 |
|----|------|------|------|------|
| C6 | P2 | 退避计算 3 处：`scheduler.go`、`main.go` ×2（已收编 `util.Backoff`，部分残留） | 重复 | 全量改用 util.Backoff |
| C7 | P2 | 裸 `json.Marshal` ~28 处（store/main/scheduler/k8s）绕过 `util.MarshalJSON` | 修改多点同步 | 收编 util.MarshalJSON |
| C8 | P2 | HealthPath 默认值重复（gateway/provider/k8s） | 重复 | util.HealthPath 单一事实源 |
| C9 | P2 | 前端 13 视图 CRUD 脚手架复制（`.toolbar` scoped 样式逐字复制、phaseColor 5-6 处重复） | 一致性漂移 | ListPage/useFormModal/useStatusColor 迁移 |
| C10 | P3 | 熔断/退避逻辑 gateway 与 provider 重复 | 重复 | 统一 provider 侧 |

## C. 分层与依赖

| ID | 等级 | 证据 | 问题 | 建议 |
|----|------|------|------|------|
| C11 | P2 | `logic → gateway`（inferenceapikeylogic、playgroundlogic、modeldeploylogic 调用 gateway 方法） | 业务层依赖运行时，层级倒置 | API Key 生成下沉 store/crypto；logic 去 gateway |
| C12 | P2 | `gateway.Store` 接口与 `store.Store` 双抽象并存 | 双真相源 | 合并入 store.Store |
| C13 | P3 | `internal/model/ide.go` json tag 与 types 契约重复定义 | 数据模型双源 | 以 model 为准，types 引用 |

## D. 类型安全与契约

| ID | 等级 | 证据 | 问题 | 建议 |
|----|------|------|------|------|
| C14 | P2 | `store` 多处 `any` 返回（CreateAuditLog detail、Dashboard 等） | 类型安全弱 | 具体结构或 json.RawMessage |
| C15 | P3 | 前端视图仍大量 `any`（组件 props、record 访问） | 类型检查失效 | 引用 types 契约 |

## E. 并发与资源

| ID | 等级 | 证据 | 问题 | 建议 |
|----|------|------|------|------|
| C16 | P2 | `main.go` 8+ goroutine 循环共享 store，无统一 context 超时管理 | 资源/优雅退出风险 | 循环统一 ctx + 超时；可观测 |
| C17 | P3 | `gateway` 语义缓存/熔断状态为进程内 map（多实例不一致） | 状态不一致 | Redis 共享（语义缓存已做；熔断状态待确认） |

## F. 命名/注释/格式（P3 汇总）

- `internal/auth/auth.go:2` 注释引用"阶段 2 收尾 TODO"但中间件已落地——**文档与代码不一致**。
- `internal/logic/aiassistlogic.go:62` TODO 位于生成字符串模板内（非真实代码 TODO）。
- 死代码标记密度极低（全仓仅 2 处），无 panic/FIXME——**债务标记健康**。

## G. 已修复项（本次审计前已闭环，供参考）

- 前后端 14 类字段错配、go-zero httpx.Parse any 解析 422、SSE 非标准帧、drift sensor SQL 参数类型、审计 IP 缺失——均已修复并冒烟通过（见 `docs/api-alignment-report.md`、`docs/project-status-analysis-2026-12.md`）。
