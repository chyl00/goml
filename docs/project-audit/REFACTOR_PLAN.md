# 技术债务分析与整改规划 · REFACTOR_PLAN

> 基于 RISK_REGISTER / CODE_QUALITY_AUDIT / FUNCTION_AUDIT / DEPENDENCY_MAP 的关联分析。
> 原则：根因优先、测试先行、接口先拆实现后迁、每阶段独立可验收可回滚、不做整体重写。

---

## 一、根因分析（问题之间的因果关系）

### 1.1 根因链（真实存在的传导关系）

```
根因 A：缺乏测试安全网（R3）
   │  无测试 → 任何重构都"不敢改/改了不知道坏没坏"
   │  ├─→ store 上帝文件无人敢拆（R4 长期滞留）
   │  ├─→ gateway 分层倒置无人敢动（R5 长期滞留）
   │  ├─→ main 组合根持续膨胀（R6）
   │  └─→ 前端组件化停滞（R8）
   ↓
根因 B：契约真相源不唯一（types.go ↔ model json tag ↔ proto 三源）
   │  ├─→ 死结构/any 返回（R7、R14）
   │  ├─→ 前后端字段错配（已爆发为 P0，见 api-alignment-report）
   │  └─→ 重复实现（json.Marshal/退避/HealthPath，R11）—— 各模块各自"就近实现"
   ↓
根因 C：分层纪律缺失（gateway 越层 + logic→gateway 倒置 + 双 Store）
   │  └─→ gateway 1316 行 handler 与领域逻辑混层（R5）
   │       └─→ logic 为复用网关能力反向依赖 gateway（R5/C11）
   │            └─→ gateway.Store 与 store.Store 双抽象（R5/C12）
   ↓
根因 D：组合根承担编排（main 1102 行 = 组装 + 8 循环 + 流水线状态机）
   │  ├─→ 循环无统一 ctx 超时（R12）
   │  └─→ 业务编排不可单测（R6）
   ↓
次生问题：审计覆盖不一致（R9）、IP 格式（R10）、前端脚手架重复（R8）、魔法值（R15）
```

### 1.2 根因归类结论

| 根因 | 本质 | 覆盖问题 | 处理策略 |
|------|------|----------|----------|
| **A 测试缺失** | 过程性根因，是其余重构的前置条件 | R3 → 解锁 R4/R5/R6/R8 | **必须最先做**，否则后续阶段无安全网 |
| **B 契约多源** | 结构性根因，持续产生新债务 | R7、R11、R14、契约错配史 | 阶段 6 收敛（proto 单一事实源） |
| **C 分层纪律** | 架构性根因，影响推理域质量 | R5、C11、C12 | 阶段 3（依赖阶段 2 拆分后更可控） |
| **D 组合根超载** | 结构性根因，影响启动与可维护性 | R6、R12 | 阶段 4 |

### 1.3 次生 vs 根因判定

- **次生（随根因修复而消解）**：R8（组件化停滞是 A 的次生）、R12（随 R6 下沉统一）、R10（审计统一时顺带）。
- **独立根因（需单独处理）**：R9（审计策略设计问题，与分层无关）。
- **可暂缓（低 ROI）**：R13（注释）、R15（非关键样式）、R16（假债务）、R17（功能缺失，非技术债）。

### 1.4 不值得现在重构的项

| 项 | 理由 |
|----|------|
| R16 字符串内 TODO | 非真实债务 |
| R13 注释更新 | 3 行改动，顺手做，不单列阶段 |
| R15 魔法值 | 视觉一致性问题，无功能影响，随阶段 5 顺带 |
| R17 前端缺页面 | 是**功能缺口**不是技术债，应走 roadmap 而非重构 |
| 整体重写 | 违反约束 1；现有分层骨架（handler/logic/store）健康，无需推翻 |

---

## 二、整改优先级排序（按用户优先级原则）

| 序 | 优先级原则 | 对应阶段 | 理由 |
|----|-----------|----------|------|
| 1 | 保证正常运行 | 阶段 1（测试安全网） | 现状可运行；本阶段建立"改动可验证"能力，是后续一切的地基 |
| 2 | 核心缺陷/数据安全 | 阶段 7（审计统一） | 审计覆盖不一致属合规/可追溯风险，影响面跨模块 |
| 3 | 跨模块接口/数据一致性 | 阶段 6（契约收敛） | 契约多源是持续产生新债务的源头（已爆发过 P0） |
| 4 | 模块职责/关键路径耦合 | 阶段 2/3（store 拆分 → 分层收敛） | 关键路径：全域 store → 推理域 gateway |
| 5 | 重复代码/历史兼容 | 阶段 5（前端组件化）+ 阶段 4（组合根） | store 拆分后 util 收编；前端组件化独立低风险 |
| 6 | 可读性/性能 | 阶段 4（组合根瘦身） | 提升可测性与启动可控性，性能收益次要 |

> 说明：阶段顺序 ≠ 一次性执行顺序；每阶段独立 commit，灰度推进。阶段 2/3 是"关键路径耦合"，放在一致性之后，因其接口变更面大，需测试网（阶段 1）先行。

---

## 三、整改阶段计划

### 阶段 1：测试安全网（解锁后续一切）

- **目标**：建立重构的"改动可验证"能力，闭环 R3。
- **问题编号**：R3。
- **涉及模块/文件**：
  - 前端：`deployments/web/src/api/client.ts`、`composables/{useCrud,useFormModal}.ts`、`utils/{id,json}.ts`、`components/{ListPage,StatCards}.vue`（新增 `*.test.ts`）。
  - 后端：`internal/logic/{tasklogic,traininglogic,inferencelogic}.go`（状态机表驱动）、`internal/scheduler/scheduler.go`（util.Backoff）、`internal/store/{task,ide,experiment}_test.go`（补充迁移用例）。
- **修改范围**：纯新增测试文件，不改正业务码。
- **前置条件**：无。
- **可能影响**：无（只读验证）。
- **回归测试**：`go test ./...`、`npm test` 全绿；记录基线用例数。
- **验收标准**：composable 覆盖 ≥80%（useList/useConfirm/withSubmit/parseJsonField/genId）；后端状态机迁移用例覆盖全部合法/非法迁移；`go test`/`npm test` 通过。
- **回滚方式**：删除新增测试文件即可，零风险。

### 阶段 2：store 聚合拆分（全域底座）

- **目标**：拆解上帝文件与接口，闭环 R4/C1/C14。
- **问题编号**：R4、C1、C14。
- **涉及模块/文件**：`internal/store/{task,training,inference,ide,governance,modelasset}`（新增/拆分）、`internal/store/store.go`（接口收敛）。
- **修改范围**：store 内部实现重组 + `Store` 接口按聚合收敛（~120 → 7 组）；`any` 返回改 `json.RawMessage`/具体结构；单文件 ≤400 行。
- **前置条件**：阶段 1（测试网）。
- **可能影响**：logic/handler 的接口调用签名（迁移期保留薄适配层过渡）；事件/状态机行为不变。
- **回归测试**：`go test ./...`；契约测试（各 handler 端点 envelope 一致）；全量冒烟（12 项 API 冒烟清单）。
- **验收标准**：单文件 ≤400 行；接口方法数下降 ≥40%；无行为变更（契约测试守护）；`go build`/`go vet` 通过。
- **回滚方式**：git revert 单阶段 commit；接口适配层保证中间态可编译。

### 阶段 3：分层收敛（推理域）

- **目标**：消除 gateway 越层与 logic→gateway 倒置，闭环 R5/C11/C12。
- **问题编号**：R5、C11、C12。
- **涉及模块/文件**：`internal/handler/inference*`（承接网关 HTTP 适配）、`internal/gateway/gateway.go`（纯领域化）、`internal/logic/{inferenceapikeylogic,playgroundlogic,modeldeploylogic}.go`（去 gateway 依赖）、`internal/store`（API Key 生成下沉）。
- **修改范围**：gateway 的 HTTP handler 迁至 handler 层；API Key 生成逻辑下沉 store/crypto；logic 改经 svc 接口调用网关能力；`gateway.Store` 合并入 `store.Store`。
- **前置条件**：阶段 2（store 收敛后合并 Store 抽象更可控）。
- **可能影响**：推理域核心链路（鉴权/路由/熔断/计费），需灰度；OpenAI 兼容入口契约不变。
- **回归测试**：`internal/gateway/gateway_test.go` 全绿；网关契约测试（鉴权/限流/熔断/流式）；全量冒烟。
- **验收标准**：logic 包不再 import gateway；gateway 单文件 ≤600 行且无 HTTP 适配；契约测试通过。
- **回滚方式**：单阶段 commit revert；网关路由可灰度切回旧实现。

### 阶段 4：组合根瘦身（启动与编排）

- **目标**：main ≤250 行，循环可单测，闭环 R6/R12。
- **问题编号**：R6、R12。
- **涉及模块/文件**：`cmd/server/main.go`、`internal/pipeline/*`（外迁流水线状态机）、`internal/scheduler/*`（循环下沉）。
- **修改范围**：`drivePipeline` → `internal/pipeline`；8 循环下沉各自包并统一 `ctx.WithTimeout`；main 仅保留组装与启动。
- **前置条件**：阶段 1（循环单测）；阶段 2（store 接口稳定）。
- **可能影响**：启动时序与优雅退出行为；需验证信号触发顺序不变。
- **回归测试**：启动日志断言（各循环 started 行）；`go test` 覆盖新包；SIGTERM 排空验证。
- **验收标准**：main ≤250 行；每个循环可独立单测；启动/退出日志与基线一致。
- **回滚方式**：单阶段 commit revert。

### 阶段 5：前端组件化与类型（低风险并行）

- **目标**：消除脚手架重复与魔法值，闭环 R8/R15/C9/C15。
- **问题编号**：R8、R15、C9、C15。
- **涉及模块/文件**：`deployments/web/src/views/*View.vue`（12 个迁移）、`components/`、`composables/useStatusColor.ts`（新增）、`styles/global.css`。
- **修改范围**：视图迁移 ListPage/useFormModal/StatCards；引用 `types` 契约；魔法值 token 化。
- **前置条件**：阶段 1（组件测试）。
- **可能影响**：视图渲染细节（样式迁移需目视核对）；无业务逻辑变更。
- **回归测试**：`npm run build`（vue-tsc 0 error）+ 关键页面冒烟（任务/训练/推理/网关）。
- **验收标准**：views 平均行数 -40%；grep 无 `.toolbar` scoped/裸 JSON.parse/魔法值；vue-tsc 0 error。
- **回滚方式**：单阶段 commit revert。

### 阶段 6：契约与文档收敛（防复发）

- **目标**：契约单一事实源，闭环 R7/R11/R13/R14。
- **问题编号**：R7、R11、R13、R14。
- **涉及模块/文件**：`internal/types/types.go`（死结构清理）、`internal/util/{backoff,json}.go`、`proto/`（buf 生成 + breaking CI）、`internal/auth/auth.go`（注释）。
- **修改范围**：死结构删除；`util.Backoff`/`util.MarshalJSON`/`util.HealthPath` 收编剩余重复点；proto 入 CI。
- **前置条件**：阶段 2（store 拆分后 json.Marshal 收编更集中）。
- **可能影响**：util 收编波及调用点（编译期可发现）；CI 新增 buf breaking。
- **回归测试**：`go build`/`go vet`；CI buf breaking；契约测试。
- **验收标准**：死结构清零；重复实现单一事实源；CI 通过。
- **回滚方式**：commit revert。

### 阶段 7：审计统一与可观测（合规风险）

- **目标**：审计读+写全覆盖、IP 清洗、闭环 R9/R10。
- **问题编号**：R9、R10。
- **涉及模块/文件**：`internal/handler/routes.go`（统一审计中间件）、`internal/store/governance.go`（IP 清洗）、`internal/metrics/metrics.go`（drift 指标已落地）。
- **修改范围**：中间件统一记录写操作（actor/action/resource/IP）；`RemoteAddr` 清洗纯 IP。
- **前置条件**：无（可独立执行）。
- **可能影响**：写操作审计量上升（存储/性能）；需评估 audit_log 增长。
- **回归测试**：写操作审计可追溯（创建/取消/发布等）；`/metrics` 含新指标。
- **验收标准**：写操作 100% 落审计；IP 为纯 IP；合规展示正确。
- **回滚方式**：commit revert。

### 阶段 8：微服务化与 gRPC（高险单独立项）

- **目标**：承接 microservice-split.md，按域抽取部署。
- **问题编号**：承接 R4/R5/R6（拆分后自然落地）。
- **涉及模块/文件**：`gen/`（buf 生成）、各服务 main、Helm chart、`proto/`。
- **修改范围**：BFF 进程内 gRPC 化 → 按域独立部署；服务发现/负载均衡/超时重试按 grpc-communication-spec.md。
- **前置条件**：阶段 1–6 完成（单体边界清晰、测试网完备）。
- **可能影响**：跨服务网络延迟、运维复杂度；需灰度切流。
- **回归测试**：契约测试（BFF 契约不变）；灰度等价验证；前端零改动确认。
- **验收标准**：proto breaking 入 CI；灰度行为等价；可观测贯通。
- **回滚方式**：BFF 回退单体模式（保留过渡实现）。

---

## 四、整改阶段列表（速览）

| 阶段 | 目标 | 问题 | 前置 | 验收核心 |
|------|------|------|------|----------|
| 1 测试安全网 | 可验证能力 | R3 | — | 测试全绿、composable 覆盖 ≥80% |
| 2 store 拆分 | 底座收敛 | R4/C1/C14 | 1 | 单文件 ≤400 行、接口 -40% |
| 3 分层收敛 | 推理域解耦 | R5/C11/C12 | 2 | logic 不 import gateway |
| 4 组合根瘦身 | 启动可控 | R6/R12 | 1,2 | main ≤250 行、循环可单测 |
| 5 前端组件化 | 视图统一 | R8/R15 | 1 | views 行数 -40%、无脚手架 |
| 6 契约收敛 | 防复发 | R7/R11/R13/R14 | 2 | 死结构清零、CI breaking |
| 7 审计统一 | 合规可追溯 | R9/R10 | — | 写操作 100% 审计 |
| 8 微服务化 | 按域部署 | 承接 | 1–6 | 灰度等价、前端零改动 |

> 阶段 1 必须先行；阶段 2/3 是关键路径耦合（依赖测试网）；阶段 5/7 可并行；阶段 8 高风险单独立项。
