# 接口一致性对齐校验报告

- 项目：ML Platform（Go 后端 + Vue 3 WebUI，仓库 `/home/<deploy-user>/goproject/src/base`）
- 文档版本：v2.0（取代仓库旧版 `docs/api-alignment-report.md`）
- 日期：2026-12-28
- 状态：本轮代码修复、契约重生成与自动化验证均已完成；改动位于工作区，尚未提交 Git
- 配套文档：
  - [微服务拆分与数据归属方案](./microservice-split.md)
  - [gRPC 通信规范与契约说明](./grpc-communication-spec.md)
  - 机器可读 REST 契约：`docs/openapi.yaml`（OpenAPI 3.0.3，由生成器产出）

---

## 1. 结论摘要

本轮围绕“前置功能（历史已实现路由、Swagger 目录、旧版 OpenAPI/Proto 文档）与现有功能（当前运行时路由、RBAC、前端调用、7 个业务域）的一致性”做了三向对齐：**运行时路由 ↔ RoleTable 鉴权表 ↔ Swagger/OpenAPI 文档**，并把结果固化为自动化测试与生成器。

核心结果如下：

| 校验项 | 对齐前 | 对齐后 |
|---|---|---|
| 业务路由（`businessRoutes`） | 129 条，独立散落在 `routes.go` | 129 条，抽出到 `business_routes.go`，`RegisterRoutes` 直接消费该清单 |
| `RoleTable` 鉴权条目 | 125 条（缺 4 条，非 admin 请求 fail-closed 403） | 129 条，与业务路由一一对应，无缺失、无重复 |
| `swagger.Catalog` 文档条目 | 缺少 17 条已注册业务路由和 1 条 deploy 路由；2 条 DELETE 角色写错 | 137 条操作（129 业务 + 4 条公开鉴权 + 4 条 OpenAI 兼容网关），权限与 RoleTable 一致 |
| `docs/openapi.yaml` | 手写、OpenAPI 3.1.0，与实现漂移 | 生成器产出、OpenAPI 3.0.3，102 个 path、8,421 行、205,656 bytes，`-check` 可校验漂移 |
| 契约回归测试 | 仅零散测试，未覆盖三向一致性 | 新增 `routes_consistency_test.go`、`path_params_test.go`，重写 `swagger_test.go` |
| Proto 契约 | 6 个文件，缺 identity/modelasset，模型资产 RPC 混入 training | 8 个 proto 文件、7 个服务包、8 个 gRPC service 定义、136 个 RPC，`protoc` 校验通过并生成 Go 桩代码 |
| gRPC 通信基础能力 | 无 | 新增 `internal/grpcx`（服务发现、round_robin、超时、幂等重试、健康检查、panic 恢复）及测试 |
| 前端端点命名 | 4 个 DELETE 调用挂在 `apiPost` 下 | 迁至 `apiDel`，调用点与测试同步更新 |
| 构建门禁 | Makefile/CI 未校验 OpenAPI/Proto，单测包清单不含 swagger/grpcx | 新增 `make openapi` / `openapi-check` / `proto` / `proto-check`，CI 接入 |

**最终验证全部通过**：`go test ./...` 退出码 0；`go vet ./...` 退出码 0；`gofmt -l internal cmd gen` 无输出；`go run ./cmd/openapi-gen -check` 通过；`make proto-check` 通过；前端 `vue-tsc -b --force` 退出码 0；`vitest run` 16 个测试文件、69 个用例全部通过。

---

## 2. 校验范围、基线与方法

### 2.1 范围

1. **REST 路由与鉴权契约**：`internal/handler/routes.go`、`internal/handler/business_routes.go`、`internal/handler/routes_consistency_test.go`
2. **OpenAPI 文档链路**：`internal/swagger/catalog.go`、`internal/swagger/spec.go`、`cmd/openapi-gen/main.go`、`docs/openapi.yaml`
3. **前端调用契约**：`web/src/shared/api/endpoints.ts` 及其测试、使用端点封装的视图
4. **Proto 契约与 gRPC 基础能力**：`proto/**`、`gen/**`、`internal/grpcx/**`
5. **数据模型与数据归属**：`migrations/001_init.sql` ~ `040_ide_workspace_enhancements.sql`
6. **构建与文档门禁**：`Makefile`、`.github/workflows/ci.yml`、`docs/api-alignment-report.md`、`docs/microservice-split.md`、`docs/grpc-communication-spec.md`

### 2.2 基线状态

- 当前仓库是**模块化单体**：`cmd/server` 只做进程装配，业务领域已按 `identity/governance/task/training/modelasset/inference/ide` 分出 logic/handler/store 边界，但尚未物理拆分为独立微服务进程。
- 基线时工作区包含此前 WebUI 重构与实验/模型管理模块的未提交改动；本轮在其上继续修复，不覆盖、不回滚既有改动。
- 方法：静态脚本对比路由表三份数据源 → 人工核对前端路径与参数 → 编写/运行自动化一致性测试 → 修复生成器并重生成 `docs/openapi.yaml` → 重写 Proto 并经 `protoc` 与 `go build ./gen/...` 校验 → 实现 `internal/grpcx` 并跑单测 → 全量 Go/前端测试。

### 2.3 三向一致性口径

| 数据源 | 作用 | 约束 |
|---|---|---|
| `businessRoutes`（`business_routes.go`） | 运行时注册的业务路由清单 | 129 条，无重复 `METHOD pattern` |
| `RoleTable`（`routes.go`） | auth 中间件逐路由查角色，缺失则 fail-closed 403 | 必须与 `businessRoutes` 的 `METHOD pattern` 集合完全相等 |
| `swagger.Catalog`（`catalog.go`） | OpenAPI 文档的操作清单（单一事实源） | 必须覆盖全部业务路由 + 公开鉴权入口 + OpenAI 网关路由，Role 字段必须与 RoleTable 一致（公开入口/网关除外） |

> 说明：`/metrics`、`/healthz`、`/readyz`、`/api/v1/openapi.json`、`/api/v1/swagger/*` 属于运维/文档类特殊路由，不走业务 RoleTable，也不要求进入业务开放 API 目录。

---

## 3. 缺陷清单与修复记录

### 3.1 P0 级（导致权限错误或文档不可用）

| 编号 | 问题 | 证据 | 修复 | 状态 |
|---|---|---|---|---|
| AL-01 | `RoleTable` 缺少 4 条已注册业务路由，非 admin 用户访问时被 fail-closed 拒绝返回 403 | 缺：`POST /api/v1/model-versions/:id/archive`、`GET /api/v1/model-versions/ablation-groups`、`GET /api/v1/experiment-data/:id/lineage`、`GET /api/v1/exports/:id/download` | 补齐 4 条并按语义配置角色：archive=submit，其余 3 条 viewer | 已修复并测试 |
| AL-02 | `swagger.Catalog` 缺 17 条已注册业务路由，另缺 `POST /api/v1/models/:name/versions/:version/deploy`；`DELETE /api/v1/workspaces/:id`、`DELETE /api/v1/repos/:id` 角色写成 `admin`，运行时为 `submit` | 逐条脚本比对 `businessRoutes`/`RoleTable`/`Catalog` | 补齐 18 条操作，修正 2 条 DELETE 角色；Catalog 现为 137 条、无重复 | 已修复并测试 |
| AL-03 | OpenAPI 生成器存在 5 类结构性缺陷：① 同路径多方法互相覆盖（如 `/api/v1/tasks` 的 GET 被 POST 覆盖）；② 路径参数名从 json tag 读取，`{id}` 变成 `ID`；③ 路径键保留 go-zero 的 `:id` 未转成 `{id}`；④ HTTP 方法键未转小写；⑤ `schemaCache` 为包级全局，第二次生成或并发请求丢失 components schema | `internal/swagger/spec.go` 旧实现 | ① 按路径合并多方法；② 从路由模板解析 path 参数并复用 `path` tag 类型；③ 统一输出 `{param}`；④ 方法键小写；⑤ 缓存改为每次 `Spec` 新建的 builder 字段 | 已修复并测试 |
| AL-04 | 旧 `docs/openapi.yaml` 为手写 OpenAPI 3.1.0，与 129 条业务路由不一致 | 文件头部与路径数比对 | 新增 `cmd/openapi-gen`，从 `swagger.Catalog` + `Spec` 生成 OpenAPI 3.0.3 YAML；支持 `-out` 与 `-check`；已覆盖生成（102 paths） | 已修复，`-check` 通过 |

### 3.2 P1 级（可维护性与契约一致性）

| 编号 | 问题 | 修复 | 状态 |
|---|---|---|---|
| AL-05 | 契约三向一致性、OpenAPI 结构、路径参数完整性没有自动化守卫 | 新增 `internal/handler/routes_consistency_test.go`：校验 `businessRoutes ↔ RoleTable ↔ swagger.Catalog` 操作集合与 Role 完全一致、无重复；重写 `swagger_test.go`：校验 `{id}`、同路径多方法保留、path 参数 required、`$ref` 可解析、连续两次 `Spec` 自包含；新增 `path_params_test.go`：所有目录路由 `{param}` 均有 in=path/required 参数且方法键小写 | 已落地，测试通过 |
| AL-06 | Proto 契约漂移：旧版 6 个 proto 缺少身份服务与模型资产服务；模型版本/实验数据/导出 RPC 混在 training 包；公共分页/错误/上下文约定不统一；无 Go 桩代码 | 重写/新增为 8 个 proto、7 个服务包（`common/identity/task/training/modelasset/inference/ide/governance`）、8 个 service 定义、136 个 RPC；统一 `common.v1` 公共消息；`protoc` 描述符编译通过；生成 `gen/**` 桩代码（15 个文件）并 `go build ./gen/...` 通过 | 已完成 |
| AL-07 | 缺少 gRPC 服务间通信统一基线（服务发现、负载均衡、超时、重试、健康检查） | 新增 `internal/grpcx`：DNS/静态 Endpoints 解析、round_robin/pick_first、每 RPC 超时、仅显式 `WithRetryable` 的幂等重试、TLS/mTLS 或显式 Insecure、可选 keepalive、服务端 panic 恢复、标准 health Check/List/Watch 服务；配套 5 组单元测试全部通过 | 已完成 |
| AL-08 | `docs/api-alignment-report.md`、`docs/microservice-split.md`、`docs/grpc-communication-spec.md` 仍为 2026-12-26 前后的旧版，包含旧路径与旧数字 | 用本轮三份正式文档覆盖仓库同名文件，并同步保存到交付目录 | 已完成 |
| AL-09 | 前端 `endpoints.ts` 中 4 个 DELETE 操作的封装挂在 `apiPost` 对象下，语义错位 | 将 `deleteWorkspace`、`deleteRepo`、`deleteProject`、`revokeApiKey` 从 `apiPost` 移到 `apiDel`；更新 4 个视图与 `endpoints.test.ts` 引用 | 已完成 |

### 3.3 已复核、无需改动的契约项

| 检查项 | 核对结果 |
|---|---|
| 前端 `apiGet`/`apiPost`/`apiPut`/`apiDel` 使用的路径是否都存在于后端 | 全部匹配；`apiGet.repoFile` 使用 `/repos/:id/file?path=`，后端查询参数版已支持 |
| `CreateCommitReq.files` | 后端已标 `omitempty` 并注释“兼容旧客户端；留空时由快照自动计算”，IDE 前端仅传 `{message}` 可正常工作 |
| `CreateWorkspaceReq.ID` / `CreateRepositoryReq.ID` / `CreateExperimentRunReq.ID` | 逻辑层必填（缺省返回 422），请求结构注释为“必填”，一致 |
| `CreateModelVersionReq.ID` / `CreateExperimentDataReq.ID` | 逻辑层缺省自动生成（`mv-*`/`ed-*`），请求结构注释为“可选：缺省由服务端生成”，一致 |
| 错误响应格式 | 统一 `types.Envelope{code,message,data}`；`WriteLogicError` 将 `ErrInvalidArgument→422`、`store.ErrNotFound→404`、`store.ErrIllegalTransition→409`、`ErrForbidden→403`、MLflow 不可用→503、其他→500 |
| 请求体解码 | `decodeJSONBody` 限制 1MB，未知字段忽略，缺省走 logic 默认值，必填校验统一在 logic 层 |

---

## 4. 对齐后的接口契约全景

### 4.1 REST 接口清单规模

数据源：`internal/swagger/catalog.go` → `docs/openapi.yaml`（完整路径、方法、参数、请求/响应 schema、错误响应见 `docs/openapi.yaml`）。

- **操作总数**：137（`POST` 45、`GET` 74、`DELETE` 11、`PUT` 7）
- **唯一路径数**：102
- **业务路由**：129 条（`businessRoutes` / `RoleTable` 同步）
- **公开鉴权入口**：`POST /api/v1/auth/login`、`register`、`forgot-password`、`reset-password`（4 条，免 JWT）
- **OpenAI 兼容推理网关**：`POST /v1/chat/completions`、`GET /v1/models`、`POST /v1/chat/completions/batch`、`GET /v1/batch/:id`（4 条，独立 API Key 鉴权）

按业务前缀分布（`/api/v1/<prefix>`）：

| 前缀 | 操作数 | 前缀 | 操作数 | 前缀 | 操作数 |
|---|---:|---|---:|---|---:|
| tasks | 7 | training-jobs | 7 | training | 1 |
| pipelines | 4 | cron | 4 | templates | 5 |
| clusters | 3 | ai | 2 | audit | 1 |
| auth | 5 | users | 3 | roles | 1 |
| stats | 1 | quickstart | 1 | projects | 5 |
| dashboards | 2 | favorites | 3 | webhook-templates | 2 |
| model-versions | 6 | models | 6 | experiment-data | 5 |
| exports | 4 | experiments | 3 | runs | 1 |
| llm | 2 | inference | 12 | inference-services | 9 |
| workspaces | 7 | repos | 21 | openai-gateway（`/v1/*`） | 4 |

### 4.2 鉴权与角色模型

- JWT 鉴权入口由 `auth` 中间件统一处理；`RoleTable` 为 `METHOD pattern → role` 映射，当前角色为 `viewer`、`submit`、`admin`；`admin` 在中间件内特殊放行。
- 业务路由未命中 `RoleTable` 时 **fail-closed** 拒绝，避免新增路由漏配权限被放行。
- `swagger.Catalog` 中：公开鉴权入口与 OpenAI 网关路由不填 JWT Role（由各自认证机制处理，需在 `openapi.yaml` 安全声明中体现）；业务路由 Role 与 `RoleTable` 逐条一致。
- 修复后 `RoleTable` 129 条、`businessRoutes` 129 条、Catalog 137 条，一致性测试锁定。

### 4.3 文档生成链路

```
internal/handler/business_routes.go ──┐
internal/handler/routes.go (RoleTable)┼─ routes_consistency_test.go（三向一致性）
internal/swagger/catalog.go ──────────┘
          │
          ▼
internal/swagger/spec.go  ──►  /api/v1/openapi.json（运行时）
          │
          ▼
cmd/openapi-gen/main.go   ──►  docs/openapi.yaml（离线，go run ./cmd/openapi-gen [-out] [-check]）
```

- `Spec` 每次调用创建独立 schema builder，避免包级全局缓存导致的并发/多次生成缺 schema 问题。
- 路径参数由路由模板自动解析，参数名与 `{param}` 一致且 `required: true`。
- `openapi-gen -check` 在 CI 中校验生成文件与 Catalog 是否漂移。

### 4.4 前端调用对齐结果

- `web/src/shared/api/endpoints.ts` 的 GET/POST/PUT/DELETE 封装已人工逐条核对，全部映射到后端已注册路由；未发现指向废弃路由的调用。
- 修正了 4 个 DELETE 操作在 `apiPost` 下的命名错位，现统一由 `apiDel` 承载，视图调用点和 `endpoints.test.ts` 已同步。
- 查询参数 `path` 用于仓库文件读写接口；前端已通过 `encodeURIComponent` 编码，支持多级目录。

---

## 5. 数据库与数据归属对齐

- 迁移文件 `migrations/001_init.sql` ~ `040_ide_workspace_enhancements.sql` 共定义 **35 张业务表**（去重统计）。
- 本轮未改动迁移文件；数据归属仅是**逻辑边界划分与目标态方案**，用于后续微服务拆分，详见《微服务拆分与数据归属方案》。
- 7 个服务的数据归属汇总：identity 3 张、task 7 张、training 4 张、modelasset 4 张、inference 5 张、ide 5 张、governance 7 张，合计 35 张。

---

## 6. 验证记录

| 验证项 | 命令 | 结果 |
|---|---|---|
| Go 全量测试 | `go test ./...` | 退出码 0（含 `internal/grpcx`、`internal/swagger`、`internal/handler`、`internal/store`、`tests` 等） |
| 契约定向测试 | `go test ./internal/swagger/ ./internal/handler/ ./internal/grpcx/ -count=1` | 全部通过；grpcx 测试明细见下 |
| gRPC 基础能力单测 | `go test ./internal/grpcx/ -v` | 5 组顶层测试全过：客户端参数校验、Unary 超时、仅显式标记才重试且可恢复/非重试码不重试、round_robin 两静态地址分流、Health Check SERVING + panic 恢复 Internal |
| OpenAPI 漂移校验 | `go run ./cmd/openapi-gen -check`（`make openapi-check`） | `openapi-gen: docs/openapi.yaml is up to date` |
| Proto 与桩代码校验 | `make proto-check` | `protoc` 描述符编译通过；`go build ./gen/...` 通过 |
| Go 静态检查 | `go vet ./...` | 退出码 0 |
| Go 格式检查 | `gofmt -l internal cmd gen` | 无输出 |
| 前端类型检查 | `cd web && npx vue-tsc -b --force` | 退出码 0 |
| 前端单测 | `cd web && npx vitest run` | 16 个测试文件、69 个用例全部通过 |
| Git 状态 | `git status --short` | 本轮改动（含此前未提交改动）仍在工作区，未提交、未推送 |

> 说明：`go test ./...` 在本轮全量执行时退出码为 0；其中部分包命中测试缓存，修改过的 `internal/grpcx` 与前端相关测试为实时执行通过。

---

## 7. 遗留风险与后续动作

| 级别 | 事项 | 说明 / 建议 |
|---|---|---|
| P1 | 物理微服务拆分尚未实施 | 当前仍是模块化单体；7 个服务的边界、数据归属、Proto 与 `internal/grpcx` 已就绪，但各服务尚未独立进程化，gRPC 尚未接入现存业务链路。按《微服务拆分与数据归属方案》阶段 1~4 推进即可。 |
| P1 | `gen/` 桩代码和新 proto 的契约测试未覆盖真实服务实现 | 目前验证的是 proto 语法、描述符、桩代码编译和 `grpcx` 通用行为；服务化后需为每个服务补充 gRPC handler 集成测试与 BFF↔服务契约测试。 |
| P2 | 部分历史文档仍可能引用旧数字或旧目录 | 本轮三份核心文档与 `docs/openapi.yaml` 已更新；`docs/manual.md`、`docs/stage-*.md` 等历史文档未逐一改写，若对外发布需再做一次引用巡检。 |
| P2 | CI 中 `protoc` 版本依赖 runner 环境 | CI 仅在 `protoc` 存在时执行描述符编译（否则 warning），`go build ./gen/...` 仍始终执行；建议后续在 CI 固定安装 protobuf 编译器版本。 |
| P2 | 工作区改动未提交 Git | 为避免遗漏，请按现有分支规范提交；`gen/` 是否提交可按团队生成物策略决定（当前未加入 `.gitignore`，可被直接编译与测试）。 |

---

## 8. 本轮变更文件清单

### 后端契约与路由
- `internal/handler/routes.go`（RoleTable 补 4 条；路由列表抽出为 `businessRoutes` 调用）
- `internal/handler/business_routes.go`（新增，129 条业务路由定义）
- `internal/handler/routes_consistency_test.go`（新增，三向一致性测试）
- `internal/swagger/catalog.go`（补 18 条操作，修正 2 条 DELETE 角色）
- `internal/swagger/spec.go`（多方法合并、`{param}`、路径参数、去全局缓存、方法小写）
- `internal/swagger/swagger_test.go`（重写）
- `internal/swagger/path_params_test.go`（新增）
- `cmd/openapi-gen/main.go`（新增 OpenAPI 生成器/校验器）
- `docs/openapi.yaml`（重新生成）

### Proto 与 gRPC 基础能力
- `proto/common/v1/common.proto`
- `proto/identity/v1/identity.proto`（新增）
- `proto/task/v1/task.proto`
- `proto/training/v1/training.proto`
- `proto/modelasset/v1/modelasset.proto`（新增）
- `proto/inference/v1/inference.proto`
- `proto/ide/v1/ide.proto`
- `proto/governance/v1/governance.proto`
- `gen/common/v1/common.pb.go`、`gen/{identity,task,training,modelasset,inference,ide,governance}/v1/*.pb.go`、`*_grpc.pb.go`（生成）
- `internal/grpcx/grpcx.go`、`internal/grpcx/grpcx_test.go`（新增）

### 前端、构建与文档
- `web/src/shared/api/endpoints.ts`、`web/src/shared/api/endpoints.test.ts`
- `web/src/views/ApiKeysView.vue`、`WorkspacesView.vue`、`ProjectsView.vue`、`ReposView.vue`
- `Makefile`、`.github/workflows/ci.yml`
- `docs/api-alignment-report.md`、`docs/microservice-split.md`、`docs/grpc-communication-spec.md`（由本轮三份文档覆盖）