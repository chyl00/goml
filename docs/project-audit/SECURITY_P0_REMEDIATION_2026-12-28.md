# 安全对标 P0 整改与回归测试迭代报告

**日期**：2026-12-28  
**仓库**：`/home/<deploy-user>/goproject/src/base`（mini-ml-platform）  
**依据**：上一轮《鉴权与多租户安全对标分析与改进方案_2026-12-28.md》总表 P0 = S-01～S-05  
**范围口径**：P0 直接修复源码并回归测试；P1（S-06～S-13）仅给出最小可行改造方案（MVP），不改代码；P2/P3（S-14～S-17）仅记录。本轮未改前端，因此未执行 `npm run build`。

## 1. 结论摘要

- 5 项 P0（S-01～S-05）已完成源码修复：默认种子管理员账号清除与一次性管理员引导、导出越权、评测越权、模型/实验资产越权、四类高危资产租户归属与项目成员数据模型。
- 验证结果：`gofmt`、`go build ./...`、`go vet ./...`、`go test ./... -count=1` 全部通过（新增 4 组逻辑回归测试、1 组迁移防回退测试、1 组引导参数校验测试）。
- 边界说明：S-05 本轮按 P0 最小必要范围落地到 `model_version`、`experiment_data`、`export_job`、`inference_evaluation` 四张已确认存在越权面的资产表，外加 `project_members` 数据模型；其他已有 owner/userID 字段的表（task/training/pipeline/inference/IDE 等）统一迁 `project_id` 与成员治理 API 留作 P1（S-06/S-07/S-08）。
- 前端无需改动：后端仅新增可选请求字段 `projectId` 与可选响应字段 `projectId/createdBy`，旧前端请求/解析保持兼容。

## 2. 修改文件清单与 diff 摘要

| 文件 | 类型 | diff 摘要 |
|---|---|---|
| `migrations/012_user.sql` | 修改 | 删除 `alice`/`bob` 默认种子 INSERT 与公开口令注释；改为说明通过 `server -bootstrap-admin <username>` 创建管理员 |
| `migrations/042_security_p0_multitenant.sql` | 新增 | 删除仍使用初始公开哈希的历史种子账号（已改密账号保留）；为 4 张资产表增加 `project_id`、`created_by` 及索引；新增 `project_members` 表与 `project(owner)` 索引 |
| `internal/bootstrap/bootstrap_admin.go` | 新增 | `BootstrapAdminUser`：用户名/口令校验、crypto/rand 生成随机口令、bcrypt 哈希、拒绝覆盖已存在用户 |
| `internal/bootstrap/bootstrap_admin_test.go` | 新增 | 非法用户名/过短口令校验单测 |
| `internal/bootstrap/bootstrap.go` | 修改 | `Run(migrateTo, bootstrapAdmin)` 支持 `-bootstrap-admin`：先执行迁移，再一次性创建 admin；随机口令仅 stdout 打印一次 |
| `cmd/server/main.go` | 修改 | 新增 `-bootstrap-admin` CLI 参数并传入 `bootstrap.Run` |
| `internal/model/experiment.go` | 修改 | `ModelVersion`、`ExperimentData`、`ExportJob` 增加 `ProjectID/CreatedBy`；`ModelVersionFilter`、`ExperimentDataFilter` 增加仅由 logic 注入的 `AccessSubject` |
| `internal/model/inference.go` | 修改 | `InferenceEvaluation` 增加 `ProjectID/CreatedBy` |
| `internal/model/project.go` | 修改 | 新增 `ProjectMember` 结构 |
| `internal/types/types.go` | 修改 | 4 个创建请求增加可选 `projectId`；对应响应 DTO 增加 `projectId/createdBy` |
| `internal/store/experiment.go` | 修改 | 模型版本/实验数据 SELECT/INSERT 增列；导出任务 SELECT/INSERT/UPDATE 增列；新增 `resourceAccessSQL` 可见性谓词；`ListModelVersionsFiltered`/`ListExperimentDataFiltered` 支持 `AccessSubject`；新增 `ListAblationGroupsScoped`、`ListExportJobsScoped` |
| `internal/store/governance.go` | 修改 | 评测 SELECT/INSERT 增列；新增 `ListInferenceEvaluationsScoped` |
| `internal/store/project.go` | 修改 | 新增 `AddProjectMember/RemoveProjectMember/ListProjectMembers/IsProjectMember` |
| `internal/store/interfaces.go` | 修改 | 注册上述新增 Store 方法（`ListAblationGroupsScoped`、`ListExportJobsScoped`、`ListInferenceEvaluationsScoped`、项目成员方法） |
| `internal/logic/authz.go` | 修改 | 新增 `accessFilterSubject`、`ownershipActor`、`actorCanAccessResource`、`requireResourceAccess`、`requireProjectScope`；统一归属/项目域授权语义 |
| `internal/logic/modelversionlogic.go` | 修改 | Create 幂等路径/显式基线/自动基线做归属校验，写入 `ProjectID/CreatedBy`；Get/List/ListFiltered/Archive/ListAblationGroups/CompareAblationGroup 读隔离 |
| `internal/logic/experimentdatalogic.go` | 修改 | Create 幂等路径/关联模型归属校验、写入归属；Get/Search/List/FindByModelVersion/Lineage 过滤；enrichOne/enrichMany 仅回填可见模型 |
| `internal/logic/exportlogic.go` | 修改 | Create 校验复用任务 ID 与导出目标（batch 双集合）归属并写入归属；Get/List/DownloadPath 隔离；导出包关联模型过滤不可见记录；后台 goroutine 使用 `WithoutCancel` ctx 做权限检查 |
| `internal/logic/governance_logic.go` | 修改 | 评测 Create 校验 `projectId` 并写入归属，Get 校验归属，List 走 Scoped 查询；`DeployModelVersion` 增加模型版本归属校验 |
| `internal/logic/experiment_flow_test.go` | 修改 | fake store 支持新增字段/Scoped 方法/项目成员/评测任务/审计桩 |
| `internal/logic/security_p0_multitenant_test.go` | 新增 | 模型/实验隔离、导出隔离、评测隔离、项目成员共享与非成员隔离测试 |
| `migrations/security_p0_migration_test.go` | 新增 | 防回退：012 不得含种子账号，042 必须含清理 DELETE、归属列、成员表 |
| `docs/troubleshooting.md` | 修改 | 移除默认种子账号说明，改为 bootstrap-admin/强制 `AUTH_SECRET` 说明 |
| `ITERATION_LOG.md` | 修改 | 追加第 12 轮记录，不覆盖第 1–11 轮历史 |

## 3. P0 逐项修复说明

### S-01 默认种子管理员账号

- `migrations/012_user.sql` 不再写入任何默认账号/公开口令。
- `migrations/042_security_p0_multitenant.sql` 清理已有部署中仍使用初始公开哈希的 `alice`、`bob` 记录；若真实用户已修改密码（哈希不同）则保留，避免误删。
- 新增一次性引导命令：
  ```bash
  # 推荐：口令来自环境变量，至少 12 位，不进入 shell history
  BOOTSTRAP_ADMIN_PASSWORD='<强口令>' ./server -bootstrap-admin admin

  # 未设置环境变量：使用 crypto/rand 生成 32 字符随机口令，仅 stdout 打印一次
  ./server -bootstrap-admin admin
  ```
  内部流程：执行迁移 → 校验用户名（`^[A-Za-z0-9_]{3,32}$`）与口令长度（≥12）→ bcrypt `DefaultCost` 哈希 → `INSERT ... ON CONFLICT DO NOTHING`，若已存在则报错拒绝覆盖。`bootstrapAdmin`/随机口令不写入应用日志文件。
- 文档 `docs/troubleshooting.md` 移除 `alice/alice-pass`、`bob/bob-pass` 说明。

### S-02 导出任务越权

- `Create`：
  - 写入 `CreatedBy = JWT subject`（无 claims 内部调用回退 `system`，不可被请求体伪造）。
  - 可选 `projectId` 经 `requireProjectScope` 校验项目 owner/成员/admin。
  - 复用已有导出任务 ID 时先校验既有任务归属（防止借助 `SaveExportJob` upsert 覆盖他人任务）。
  - 导出前校验目标资源归属：`model_version` 查模型版本集合、`experiment_data` 查实验数据集合、`batch` 同时校验两者；目标存在但归属他人直接 `ErrForbidden`（handler 返回 403）；目标不存在保留旧行为（任务执行期标记 missing）。
- `Get`、`DownloadPath`：读取/下载前校验任务归属；`DownloadPath` 复用 `Get`，归属不通过不会泄露状态或文件。
- `List`：非 admin 已认证调用走 `ListExportJobsScoped`，SQL 条件为“创建者 = 主体，或资源 project_id 属于主体拥有的项目/主体作为成员的项目”；admin 与内部无 claims 调用不加限制。
- 后台导出 `collectExportBundle`：对实验数据关联的模型版本补全也做可见性检查，防止历史跨租户关联通过导出包泄露模型元数据/权重。

### S-03 评测结果越权

- `CreateEvaluation`：写入 `ProjectID`（校验项目范围）与 `CreatedBy`（JWT subject，兼容内部 actor 参数）；响应增加归属字段。
- `GetEvaluation`：归属校验失败返回 `ErrForbidden`。
- `ListEvaluations`：非 admin 使用 `ListInferenceEvaluationsScoped`（SQL 同 S-05 可见性谓词），admin/内部不限制。
- 异步评测执行与结果回写逻辑不变。

### S-04 模型版本与实验数据越权

模型版本（`ModelVersionLogic`）：

- `Create`：写入 `ProjectID/CreatedBy`；显式 `id` 幂等重试前校验既有记录归属；显式 `baselineVersionId` 必须对调用方可见；自动基线候选不可见时忽略（不返回、不据此计算消融差异）；重复 `modelName+version` 仍按既有契约返回参数错误，不返回既有记录。
- `Get`、`List`、`ListFiltered`、`Archive`：全部校验归属/项目成员；`ListFiltered/List` 通过 SQL `AccessSubject` 过滤，不是分页后内存裁剪。
- `ListAblationGroups`：非 admin 走 `ListAblationGroupsScoped`，只聚合可见版本；admin/内部走原全量聚合。
- `CompareAblationGroup`：逐版本做可见性过滤后再构造响应与选基线，组名相同不跨租户泄露。

实验数据（`ExperimentDataLogic`）：

- `Create`：写入 `ProjectID/CreatedBy`；幂等 ID 复用前校验既有记录归属；关联 `modelVersionId` 必须可见（禁止继承他人权重路径/超参数）。
- `Get`、`Search`、`List`、`FindByModelVersion`、`Lineage`：读路径做归属/项目过滤。
- `enrichOne`/`enrichMany`：关联模型版本仅对调用方可见时回填，历史跨租户关联不泄露模型信息。

模型发布（`InferenceLogic.DeployModelVersion`）：

- 平台内已登记（`model_version` 存在）的版本要求调用方可见；未在平台登记的 MLflow 模型版本因 MLflow Registry 当前无租户标签，仅 admin 可发布，普通用户返回 403。

### S-05 多租户数据模型（P0 最小落地）

- 数据模型（迁移 042）：
  - `model_version`、`experiment_data`、`export_job`、`inference_evaluation` 增加 `project_id TEXT NOT NULL DEFAULT ''`、`created_by TEXT NOT NULL DEFAULT ''` 及索引。
  - 新增 `project_members(project_id REFERENCES project(id) ON DELETE CASCADE, username, role DEFAULT 'developer', created_at, updated_at, PRIMARY KEY(project_id, username))` 与 `idx_project_members_username`、`idx_project_owner`。
- Store 层：
  - 列表/聚合查询使用统一 SQL 可见性谓词：`created_by = subject OR project_id IN (SELECT id FROM project WHERE owner = subject) OR project_id IN (SELECT project_id FROM project_members WHERE username = subject)`。
  - 项目成员方法已实现但本轮未暴露 HTTP 管理接口（属 P1 S-07）。
- 授权规则（`internal/logic/authz.go`）：
  - 无 claims 内部调用、admin：放行/不限制列表（保持内部任务与管理员运维能力）。
  - 已认证用户：资源 `created_by == subject`，或资源 `project_id` 对应项目 owner / `project_members` 成员。
  - 历史空归属数据（`created_by=''` 且 `project_id=''`）：非 admin 默认拒绝，admin 可访问；避免升级后历史数据泄露。新资源通过 `ownershipActor` 强制写入创建者，不会再产生空归属。
  - 创建请求可选 `projectId`：不存在返回参数错误，不属于调用方（非 owner/成员且非 admin）返回 `ErrForbidden`。
- 安全边界：`AccessSubject` 仅由 logic 根据认证上下文注入，不接受请求参数；请求体 `experimenter` 等在已认证请求下不参与归属判断（JWT subject 优先）。

## 4. 验证结果

执行环境：WSL Ubuntu，Go 1.26.0，仓库 `/home/<deploy-user>/goproject/src/base`。

| 命令 | 结果 |
|---|---|
| `gofmt -w ...` | 通过（所有本轮改动 Go 文件已格式化） |
| `go build ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test ./... -count=1` | 全部包通过（含 `internal/logic`、`internal/store`、`internal/handler`、`internal/auth`、`internal/gateway`、`internal/bootstrap`、`migrations`、`tests` 等） |
| `npm run build` | 未执行（本轮未修改 `web/` 任何文件） |

新增/强化的回归用例：

- `TestP0ModelAndExperimentOwnershipIsolation`：跨用户 Get 403、Archive 403、幂等创建复用他人 ID 403、显式基线越权 403、自动基线不泄露、列表/消融组/消融对比不泄露、实验数据读取/创建/关联模型隔离、历史无归属记录仅 admin 可读、`experimenter` 不能覆盖 JWT 主体。
- `TestP0ExportOwnershipIsolation`：导出任务 Get/DownloadPath 403、List 过滤、导出他人模型目标 403、复用他人导出任务 ID 403、管理员/内部列表全量。
- `TestP0EvaluationIsolation`：评测 Get 403、List 过滤、把评测挂到他人项目 403、未知项目参数错误、admin 全量可见。
- `TestP0ProjectScopeAndMembership`：项目 owner 创建带 `projectId` 资产、项目成员可读/列出/在项目下创建、非成员全部拒绝。
- `TestP0SeedAccountsRemovedAndTenantColumnsAdded`：012 不得含种子账号/口令，042 必须含清理语句与全部新增列/成员表。
- `TestBootstrapAdminInputValidation`：非法用户名、过短口令在校验层拒绝。

说明：本轮单测基于内存 fake store，未在本地连接真实 PostgreSQL 执行 042 迁移；上线前需按第 7 节在 staging 执行迁移冒烟。

## 5. P1 最小可行改造方案（MVP，未改代码，等确认）

| 项 | MVP 目标 | 涉及文件（预计） | 验证 |
|---|---|---|---|
| S-06 项目命名空间与配额落地 | ① `ProjectLogic.Create` 失败即返回错误（当前 `EnsureNamespace` 失败只记日志）；② 项目创建后调用 K8s ResourceQuota/LimitRange 下发 CPU/GPU 配额并记录状态；③ gateway quota 从 DB `project.token_budget_daily/tpm_limit` 读取（带缓存+失效），替换 config 静态表 | `internal/logic/projectlogic.go`、`internal/k8s/*`、`internal/gateway/quota/*`、`internal/store/project.go`、`configs` | 项目创建失败回滚/重试测试；quota 单元测试；K8s fake client 测试 |
| S-07 项目治理与 owner 转让 | ① 暴露成员 CRUD API（`GET/POST/DELETE /api/v1/projects/:id/members`），仅 owner/admin 可写；② owner 转让：事务内校验目标用户存在、更新 `project.owner`、将原 owner 写入 `project_members` 为 admin、写审计；③ `Update` 禁止静默改写 `owner`/`name`（改走显式转让接口）；④ 项目 disable 时拒绝新增资产访问/写入 | `internal/logic/projectlogic.go`、`internal/handler/projecthandler.go`、`internal/auth/route_permissions.go`、`internal/store/project.go`、补充测试 | handler 权限映射测试；成员授权/转让并发测试 |
| S-08 RBAC 粒度与统一 PDP | ① 新建 `internal/authz` 决策包：`Can(ctx, Action, Resource)` 组合角色权限码 + 资源 owner/project 成员关系；② 将 `internal/logic/authz.go` 的 `requireResourceAccess/requireProjectScope` 迁入该包作为对象级决策；③ 路由权限表保持粗粒度，对象级检查统一走 PDP；④ 为 project/model/export/evaluation/experiment 五类对象补表驱动测试 | `internal/authz/*.go`、`internal/logic/authz.go`、调用点 logic 文件、`internal/auth/rbac_test.go` | PDP 表驱动单测；现有 ownership 测试保持全绿 |
| S-09 密钥与凭据管理 | ① `config.Load` 校验 JWT secret 最小长度/熵（拒绝重复字符/低熵）并补 `iss/aud` 校验；② 密码重置令牌只存 SHA-256 哈希、单次使用、TTL 缩短；③ 所有默认/示例 dev secret 从 `configs/config.yml`、`helm/values.yaml`、`deployments/docker-compose.yml` 移除并改用 `existingSecret` 引用；④ prod compose `DB_SSLMODE=require`（或 verify-full） | `internal/config/config.go`、`internal/auth/auth.go`、`internal/store/user.go`、`internal/logic/userlogic.go`、部署配置 | 配置校验单测；重置令牌哈希与一次性测试 |
| S-10 Dev 模式与生产 fail-fast | ① 引入 `APP_ENV`/`APP_PROFILE`（默认 production）；② production 启动自检：拒绝 `auth.devResetToken`、`gateway.allowAnonymous`、`scheduler.simulate`、默认/空密钥、开放注册（除非显式 `auth.openRegistration=true`）；③ 删除 `auth.New("")` 免鉴权分支与 `LoginHandler` 返回 `DevToken` 降级；④ `ForgotPassword` 响应永不回传令牌，仅外部通知通道发送 | `internal/config/config.go`、`internal/auth/auth.go`、`internal/handler/authhandler.go`、`internal/logic/userlogic.go`、`cmd/server/main.go` | production fail-fast 表驱动单测；authhandler 测试更新 |
| S-11 审计日志 | ① 扩展 `audit_logs`：`result`、`request_id`、`user_agent`、`project_id`、`route`、`status_code`；② 关键写操作（导出、评测、模型版本、项目/成员、密钥）补审计事件；③ 列表接口支持按 actor/action/resource/time 过滤；④ 审计写入失败进入本地缓冲重试（MVP 不做 WORM，标注为 P3） | `migrations/043_*`、`internal/store/task.go`、`internal/handler/routes.go`、`internal/logic/*`、`internal/model` | 审计字段/过滤单测；中间件并发测试 |
| S-12 速率限制与配额全链路 | ① Redis Lua 令牌桶实现 per-user/per-project/per-model 限流（认证接口按 IP+username，失败 fail-closed 并本地兜底）；② 网关 quota 读取 DB 项目配额并校验 API Key `Scopes`/`AllowedProjects`（修复自比较）；③ `CreateAPIKey` 校验 scope 枚举；④ 返回 429 细分错误码与 `Retry-After` | `internal/ratelimit/*`、`internal/gateway/quota/*`、`internal/gateway/auth/*`、`internal/logic/governance_logic.go`、`internal/handler/authratelimit.go` | Redis miniredis 测试；网关限流/配额并发测试 |
| S-13 输入校验与工作负载安全 | ① auth 路由加 body 大小限制（如 64KB），敏感 handler 启用严格 JSON 解码；② `k8s/job.go` 替换 `resource.MustParse` 为 `ParseQuantity` 并返回错误；③ 训练/推理 Pod 模板补 `SecurityContext`（runAsNonRoot、drop ALL caps、禁止提权、只读根文件系统）、`automountServiceAccountToken=false`、`NetworkPolicy`、镜像白名单；④ Helm server Role 去掉同 namespace `secrets` 全权，改按名称 resourceNames；⑤ 统一安全响应头（CSP/HSTS/Frame-Options/Referrer-Policy） | `internal/handler/routes.go`、`internal/handler/*`、`internal/k8s/job.go`、`internal/k8s/training_controller.go`、`helm/templates/rbac.yaml`、`helm/templates/*` | k8s YAML 断言单测；Router 安全头测试；Helm template lint |

> 备注：S-09/S-10 与上一轮“P0 立即整改清单”中的紧急项重叠，但按本轮总表优先级归 P1，未改源码；建议作为下一轮首个迭代批次。

## 6. P2/P3 记录（仅记录，不改代码）

| 项 | 优先级 | 记录 |
|---|---|---|
| S-14 API Key 与令牌生命周期 | P2 | API Key 轮换/过期/scope 生命周期、静态 `env-static` 共享 key 隔离、前端 token 存储改 HttpOnly cookie/短期刷新、MFA/SSO 前置设计 |
| S-15 信息暴露面 | P2 | `/metrics`、`/swagger/`、`/api/v1/openapi.json` 与业务同端口免鉴权，建议独立管理端口或内网 ACL |
| S-16 测试与工程保障 | P2 | 增加 IDOR/配额并发/审计完整性/密钥轮转测试；接入 gosec、govulncheck、trivy 扫描门禁 |
| S-17 企业级身份与合规 | P3 | SSO/OIDC/SAML、MFA、SCIM、策略即代码（OPA Gatekeeper）、Vault 动态凭据、WORM 审计 |

## 7. 部署建议

1. **上线前数据库备份**：042 会删除仍使用初始公开哈希的 `alice`/`bob` 账号（如密码已改则保留）；先备份并确认没有服务/脚本依赖这两个默认账号。
2. **执行迁移**：发布前运行 `./server -migrate`（或 Helm hook Job）；042 为纯增列/加表 + 定向删除，SQL 可重复校验。staging 先执行并检查 `project_members` 表、四张表的 `project_id/created_by` 列及索引是否创建成功。
3. **初始化管理员**：
   ```bash
   BOOTSTRAP_ADMIN_PASSWORD='<至少12位强口令>' ./server -bootstrap-admin admin
   ```
   或省略环境变量获取一次性随机密码（仅终端打印一次）。不要把密码写入日志/CI 变量明文；登录后尽快在用户管理修改口令。
4. **密钥轮换**：若生产曾使用过仓库示例 `AUTH_SECRET`、DB/MinIO/Gateway key，请按上一轮报告一并轮换；`AUTH_SECRET` 必须是高熵随机值。
5. **历史数据归属**：升级后历史 `created_by/project_id` 为空的数据仅 admin/系统可见、非 admin 访问返回 403/列表为空。先巡检：
   ```sql
   SELECT 'model_version' AS tbl, count(*) FROM model_version WHERE created_by=''
   UNION ALL SELECT 'experiment_data', count(*) FROM experiment_data WHERE created_by=''
   UNION ALL SELECT 'export_job', count(*) FROM export_job WHERE created_by=''
   UNION ALL SELECT 'inference_evaluation', count(*) FROM inference_evaluation WHERE created_by='';
   ```
   人工确认归属后，可由管理员用 SQL 按 `id` 回填 `created_by`/`project_id`（不建议按 `experimenter` 批量盲回填，需先确认与登录用户名一致）。
6. **前端/接口兼容**：新增字段均可选；旧前端无需改动即可工作。非 admin 用户将不再看到他人的导出任务/评测/模型版本/实验数据；导出或发布他人模型会返回 403，属预期安全行为。`DeployModelVersion` 对未在平台 `model_version` 登记、仅存在于 MLflow 的模型版本仅 admin 可发布，请提前告知模型发布用户：先登记平台模型版本，或由管理员发布。
7. **回滚说明**：代码回滚到旧版不会破坏新列（列有默认值）；但已删除的种子账号不会恢复（符合安全要求），新增的归属字段旧代码不会读取。若回滚需保留隔离能力，不要回滚本轮 logic 校验。
8. **上线后冒烟**：admin 登录成功；新建普通用户无法读取/下载他人导出、评测、模型版本、实验数据（403 或列表为空）；项目 owner 创建带 `projectId` 的模型版本后，项目成员可读、非成员 403；`./server -bootstrap-admin` 对已存在用户报错不覆盖。

## 8. 残余风险与限制

- S-05 只覆盖四类已确认越权的资产表，尚未把 task/training/pipeline/inference/IDE/API Key 等全部统一到 `project_id`；统一项目治理、配额、成员 API 与 RBAC PDP 属 P1。
- 历史无归属数据默认 admin-only 会造成普通用户升级后暂时看不到旧资产，需要运维按第 7 节盘点回填。
- MLflow Registry 仍是全局命名空间，跨租户模型名/版本隔离与项目命名空间前缀属 P1 S-06/S-08；当前非 admin 发布未登记 MLflow 模型已收紧为 admin-only。
- 单测使用 fake store，未在本地执行真实 PostgreSQL 迁移集成测试；需在 staging 完成迁移冒烟。
- 未修改前端，前端尚无 `projectId` 选择器/成员管理界面（属 P1）。