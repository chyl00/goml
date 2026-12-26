# 风险清单 · RISK_REGISTER（按严重程度排序）

> 每条含：编号/等级/位置/问题/原因/影响/修复建议/修复风险/是否需验证。

## P0（严重：数据丢失/安全/无法启动/核心不可用）

**当前未发现 P0。** 已修复的契约类 P0（字段错配、any 解析 422、幂等键缺失）见 `docs/api-alignment-report.md`。

## P1（高：核心逻辑错误/关键失效/一致性）

| ID | 位置 | 问题 | 原因 | 影响 | 修复建议 | 风险 | 验证 |
|----|------|------|------|------|----------|------|------|
| R1 | `cmd/server/main.go` runDriftSensor（已修复） | drift sensor SQL 参数类型不匹配曾致每 5 分钟运行时故障 | `($1||' minutes')::interval` 触发 int→text 编码失败 | 漂移监控失效 | 已改 `$1 * interval '1 minute'` | 低 | ✅ 已验证 |
| R2 | `internal/gateway/gateway.go` + SSE handler | 流式响应头发出后写 JSON envelope 非法 | 错误路径未区分流式/非流式 | 客户端解析错乱 | 已改 SSE 错误事件 | 低 | ✅ |
| R3 | `internal/store` 全局 | 零前端测试 + 后端仅 10 测试文件 | 测试未随功能增长 | 重构无安全网，可能静默破坏旧功能 | vitest + 后端表驱动测试 | 中 | ⬜ |

## P2（中：耦合/不统一/重复/异常处理）

| ID | 位置 | 问题 | 影响 | 修复建议 | 风险 | 验证 |
|----|------|------|------|----------|------|------|
| R4 | `store/task.go` | 上帝文件 1282 行 + 120 方法接口 | 可维护性差 | 聚合拆分 | 中 | ⬜ |
| R5 | `gateway/gateway.go` 1316 行 | handler 越层 + logic→gateway 倒置 + 双 Store | 复用/测试困难 | 分层收敛 | 中高 | ⬜ |
| R6 | `cmd/server/main.go` 1102 行 | 组合根承载业务编排 | 不可测 | 循环下沉 | 中 | ⬜ |
| R7 | `types/types.go` 1152 行 | 死结构 + any 返回 | 契约失真 | 清理 + proto 收敛 | 低 | ⬜ |
| R8 | 前端 13 视图 | CRUD 脚手架重复 | 一致性漂移 | 组件迁移 | 低 | ⬜ |
| R9 | 审计中间件 | 仅 GET 读被中间件记录；写操作散落 logic | 审计覆盖不一致 | 统一审计中间件（写+读） | 中 | ⬜ |
| R10 | `ipAddress` | host:port 形式 | 合规/展示 | 清洗 RemoteAddr | 低 | ⬜ |
| R11 | 重复实现 | 退避/HealthPath/json.Marshal 多处 | 修改多点同步 | util 收编 | 低 | ⬜ |
| R12 | `main.go` 8+ goroutine | 无统一 ctx 超时管理 | 资源/优雅退出 | 循环统一 ctx | 中 | ⬜ |

## P3（低：命名/注释/非关键优化）

| ID | 位置 | 问题 | 修复 |
|----|------|------|------|
| R13 | `auth/auth.go:2` | 注释引用已落地的 TODO，文档与代码不一致 | 更新注释 |
| R14 | `model/ide.go` | json tag 与 types 双源 | 以 model 为准 |
| R15 | 前端魔法值 | #fff/z-index/内联 style 残留 | token 迁移 |
| R16 | `aiassistlogic.go:62` | TODO 在字符串模板内（非真实债务） | 无需处理 |
| R17 | 仪表盘/收藏/Webhook/定时任务 | 后端完整前端缺失 | 补页面或标记 roadmap |

## 最严重的 10 个问题（汇总）

1. R3 前端零测试 + 后端测试薄（P1）
2. R5 gateway 分层倒置 + 双 Store（P2，影响推理域）
3. R4 store 上帝文件（P2，影响全域）
4. R6 main 组合根超载（P2）
5. R8 前端 CRUD 重复（P2）
6. R9 审计覆盖不一致（P2）
7. R7 types 死结构/any（P2）
8. R12 goroutine 无统一超时（P2）
9. R2 SSE 错误路径（已修复，登记防回归）
10. R1 drift sensor（已修复，登记防回归）
