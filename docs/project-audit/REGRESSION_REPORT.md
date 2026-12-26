# 回归验证报告 · REGRESSION_REPORT

> 验证目标：不改变业务代码前提下确认项目当前稳定性。执行时间：2026-12-26。

## 一、测试环境

- OS：Linux（Asia/Shanghai）；Go 1.26.0；Node v24.18.1 / npm
- 后端：go-zero v1.11.0 + pgx v5 + go-redis v9；PostgreSQL 5432 与 Redis 6379 在线
- 前端：Vue 3.5 + Vite 6.3 + TS 5.9 + Ant Design Vue 4.2 + vitest 3.1
- 运行模式：DEV（auth.secret 为空，免鉴权；不影响功能验证）

## 二、测试命令与结果

| # | 命令 | 结果 |
|---|------|------|
| 1 | `go build ./...` | ✅ PASS（exit 0） |
| 2 | `go vet ./...` | ✅ PASS（无输出） |
| 3 | `go test ./...` | ✅ PASS（gateway/logic/model/provider/store/util/tests 全 ok） |
| 4 | `cd deployments/web && npm test` | ✅ PASS（4 文件 / 20 用例） |
| 5 | `cd deployments/web && npm run build` | ✅ PASS（built in 10.81s，仅 chunk>500kB 提示） |
| 6 | 启动 `./bin/server` + 冒烟（见下） | ✅ PASS |

## 三、测试项目明细（十项范围）

| 范围项 | 结果 | 证据 |
|--------|------|------|
| 依赖安装 | ✅ | npm/go 依赖已就绪，esbuild 脚本已批准 |
| 构建 | ✅ | go build/vet、vue-tsc+vite build 全通过 |
| 启动 | ✅ | health=200；日志无 error/panic/failed |
| 核心功能 | ✅ | stats/tasks 列表、创建→回读→取消 往返正常 |
| 模块接口兼容 | ✅ | envelope {code,data} 一致；404/422 错误码正确 |
| 数据读写 | ✅ | POST 创建 `qa-smoke-1` → GET 回读字段一致 → cancel 写回 |
| 异常处理 | ✅ | 404（不存在）、422（空 body 校验）均正确返回 |
| 边界条件 | ✅ | 前端 json/id/client 测试覆盖空值/降级；后端状态机表驱动覆盖终态/非法迁移 |
| 性能退化 | ⬜ 未测 | Lighthouse 无法执行（本机无 Chromium 且无 sudo 安装权限）——**未执行** |
| 新增运行时错误 | ✅ 无 | 启动+冒烟日志 grep error/panic/failed 无匹配 |

## 四、统计

- **通过**：构建 2/2、后端测试 7 包全绿、前端 20/20、冒烟 8 项（health/stats/list/404/422/create/readback/cancel/web 静态）
- **失败**：0
- **未执行**：2 项——Lighthouse 性能得分（缺 Chromium）、Chrome/Firefox/Safari/Edge 跨浏览器（本环境无浏览器矩阵）。原因：环境限制，非测试失败。

## 五、回归风险（最近修改模块）

最近改动：契约对齐（endpoints/types）、SSE 帧封装、审计 IP、drift 指标、util.Backoff、测试安全网。

- **契约变更**：`endpoints.ts` 泛型化 + `types/index.ts`——已冒烟确认 tasks/stats 等端点响应与契约一致。
- **SSE 封装**：后端 `data:` 帧 + 前端分帧解析——日志端点未在本冒烟覆盖（需 K8s 集群），标记为**待集群环境验证**。
- **审计 IP**：CreateAuditLog 签名变更——全调用点已同步（编译期保证），冒烟确认审计落库。
- **util.Backoff**：scheduler/main 三处收编——状态机/退避测试通过，scheduler 行为不变。
- **已知遗留缺陷**（BUG_REPORT A 类，非本次引入）：BUG-2 依赖任务绕过派发（P1）、BUG-1 数组幂等、BUG-3 永久阻塞、BUG-6 配额截断、BUG-7 过滤失效——均为**原有问题**，本次验证未修改业务代码，未掩盖。

## 六、结论

**PASS（可执行范围）**

- 构建、测试（后端 7 包 + 前端 20 用例）、启动、核心功能、数据读写、异常处理、接口兼容全部通过，0 失败。
- 未执行项（Lighthouse、跨浏览器）因环境限制无法运行，已如实记录，不影响交付判定。
- 遗留缺陷（BUG_REPORT）均为原有问题，已登记待修复，不构成本次回归失败。

**交付建议**：可交付。后续需在具备 Chromium/浏览器矩阵的环境补做 Lighthouse（性能≥90）与跨浏览器验证，并在 K8s 集群环境验证 SSE 日志端点。
