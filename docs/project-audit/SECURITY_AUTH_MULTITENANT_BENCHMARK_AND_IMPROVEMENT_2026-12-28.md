# 鉴权与多租户安全对标分析与改进方案

> 对标对象：AWS IAM、Kubernetes RBAC、OPA Gatekeeper、Casbin、HashiCorp Vault  
> 审计日期：2026-12-28  
> 审计范围：`/home/<deploy-user>/goproject/src/base` 的鉴权与多租户链路：`internal/auth/`、`internal/handler/`（认证/RBAC/限流/审计中间件与具体 handler）、`internal/logic/`（用户、角色、项目、API Key、导出、评测、推理、任务、训练、IDE 工作区、仓库）、`internal/store/`、`internal/config/`、`configs/`、`migrations/`、`internal/gateway/`、`internal/ports/inference.go`、`internal/k8s/`、`internal/webhook/`、`deployments/`、`helm/`、`web/src/stores/auth.ts` 与 `web/src/shared/api/client.ts`  
> 审计方式：只读静态源码与部署配置审计（未修改任何源码）；定向测试基线已执行；对标文档与源码路径已逐一核验 HTTP 200。**未做动态渗透、数据库实跑 IDOR 复现或 K8s 集群侧验证**，文中“可利用”均指基于代码路径的静态可推导结论。

---

## 0. 结论摘要

**总体判断：项目已有真实可用的 RBAC 骨架，并非“只有 admin/viewer 两个角色”；但它停留在“平台级、操作码级 RBAC”，多租户资源级授权基本没有落地。当前版本存在“默认管理员口令 + 开放注册给 viewer 全局读权限 + 导出/评测/模型资产缺少归属校验”的组合风险，会在生产环境直接暴露全平台数据与模型资产，属于上线阻断项（P0）。**

已确认的正面基础：

- `PermissionCatalog` 定义 42 个 `<资源>:<动作>` 权限码（`internal/auth/permissions.go:14-70`），配合 `roles` + `role_permissions` 动态角色权限表（`migrations/041_rbac_permissions.sql`）；内置 `admin/submit/viewer` 三角色，并支持自定义角色。
- 每条业务路由按 `RoutePermissions` 做 any-of 权限码校验，未登记路由拒绝（fail-closed）；`RoutePermissions` 与权限目录有一致性测试 `TestPermissionCatalogAndRoutePermissions`（`internal/auth/rbac_test.go:105`）。
- admin 不可改权限、内置角色不可删除、被引用角色不可删除；更新用户角色/改密会递增 `token_version`（`internal/store/user.go:196-228`），中间件每请求校验 `token_version` 且查询失败 fail-closed（`internal/auth/auth.go:194-202`）。
- JWT 固定 HS256 算法校验，防 alg 混淆（`internal/auth/auth.go:114-130`）；bcrypt + dummy hash 拉平用户名枚举时序（`internal/logic/userlogic.go:48-50,66-84`）；密码重置令牌 32 字节随机、原子消费（`internal/store/user.go:230-260`）。
- 推理 API Key 仅存 SHA-256 哈希 + 前缀，明文仅创建时返回一次；静态 env key 用常数时间比较；吊销后主动清本地 key 缓存（`internal/gateway/security.go:31-114`）。
- Webhook SSRF 防护较完整：协议/私网/回环/链路本地/CGNAT/多播校验、二次校验解析后的实际连接 IP、禁用代理与重定向，并有单测（`internal/webhook/webhook.go`、`webhook_test.go`）。
- 导出路径用 `safeJoin`/`resolveExportPath` 防目录穿越（`internal/logic/exportlogic.go:31-90`）；SQL 全量参数化，未见用户值直接拼 SQL；IDE workspace/repos 从 JWT 取 userID 并校验归属（`internal/logic/ideworkspacelogic.go:56-66`、`ideworkspacehandler.go:24-49`）。
- `config.Load` 已对空/公开默认 JWT secret、无 gateway key 且未显式匿名放行做启动 fail-fast（`internal/config/config.go:513-527`）。

### 0.1 最高优先级问题（上线前必须关闭）

| 级别 | 编号 | 问题 | 直接影响 |
|---|---|---|---|
| **P0** | S-01 | **默认种子管理员账号**：`migrations/012_user.sql:17-20` 写入 `alice`（submit）与 `bob`（**admin**），注释与 `docs/troubleshooting.md:223` 公开口令 `alice/alice-pass`、`bob/bob-pass`；无后续清理/强制改密 | 生产执行迁移即存在已知管理员口令，攻击者可直接接管平台 |
| **P0** | S-02 | **导出任务全量越权**：`export_job` 无 owner/project 字段，`ExportLogic.Create/Get/List/DownloadPath` 均无身份/归属校验（`internal/logic/exportlogic.go:110-207`）；路由只需 `exports:view`/`exports:write`，viewer/submit 均拥有（`migrations/041_rbac_permissions.sql:43-68`、`internal/auth/route_permissions.go:120-123`） | 任意自助注册的 viewer 可列出并下载全平台已完成的模型权重/实验归档；任意 submit 可指定任意 model/experiment target 创建导出 |
| **P0** | S-03 | **评测结果全局可读**：`InferenceEvaluation` 无 owner/project，`GetEvaluation/ListEvaluations` 无归属/项目过滤（`internal/logic/governance_logic.go:463-483`）；`GET /api/v1/inference/evaluations*` 仅需 `gateway:view`（viewer 有） | 任意 viewer 可读取全平台评测的 samples/input/expected/output |
| **P0** | S-04 | **模型/实验资产全局可写可读**：`ModelVersionLogic.Create/Archive`（`modelversionlogic.go:30-146`）、`ExperimentDataLogic.Create`（`experimentdatalogic.go:31`）、`DeployModelVersion`（`governance_logic.go:559-630`）无 owner/项目检查；`models:write`/`experiments:write` 为 submit 默认权限；模型/实验/MLflow 列表全局可读 | 任意 submit 可归档/部署/覆盖他人模型版本、写他人实验数据，破坏模型供应链完整性；注册 viewer 可读全平台模型与实验 |
| **P0** | S-05 | **多租户数据模型缺失**：`project` 表只被项目 CRUD、API Key 创建/列表/吊销、usage 聚合使用；除 `migrations/020_project.sql` 外业务表无 `project_id`；Project 只有单一 `owner`，无成员/项目角色；任务/训练/推理/工作区/导出/评测均不归属项目 | “项目”是空壳；隔离依赖单用户 owner 检查和零散逻辑，漏检即跨租户；无法支持团队协作与项目配额/命名空间隔离 |

> 以上 P0 的利用链可串联：`POST /api/v1/auth/register` 开放注册（默认 viewer）→ `GET /api/v1/exports` 与 `/exports/:id/download` 读取全平台导出包；或直接使用种子管理员 `bob/bob-pass` 登录。

### 0.2 成熟度评估

| 维度 | 当前能力 | 评分（0–5） | 对标目标 |
|---|---|---:|---|
| RBAC 基础模型 | 42 权限码 + 3 内置角色 + 自定义角色 + 动态权限表 + 路由 any-of + fail-closed | 3.0 | 平台级 RBAC 完整；资源级/项目级/条件级授权未落地 |
| 多租户隔离 | Project 表孤立；业务表无 project_id、无成员、无项目命名空间落地 | 0.5 | 租户/项目域贯穿数据、API、K8s 命名空间与配额 |
| 资源归属校验 | 任务/训练/流水线/推理/IDE 主链路有 owner 检查并有单测；导出/评测/模型/实验/Cron 漏检 | 1.5 | 所有资源读写统一 PDP 授权、列表 SQL 下推 scope |
| 密钥与凭据管理 | API Key 哈希/前缀、token_version 撤销、dummy hash 较好；JWT 单密钥、明文重置令牌、弱默认值、无轮转 | 1.5 | Vault/KMS 集中管理、非对称 JWT + 轮转、禁用弱默认 |
| 审计日志 | 表结构过窄；仅 GET 异步写 `read` + 少量手工审计；IP 可伪造；无防篡改 | 1.0 | 全量 who/what/when/where/result、防篡改、可靠投递、可检索告警 |
| 输入校验与工作负载安全 | SQL 参数化、Webhook SSRF 扎实；认证接口无 body 上限、无统一 schema、资源量可 panic、容器工作负载无安全上下文/网络策略 | 1.5 | 统一 schema 校验 + Pod Security Standards/Gatekeeper + 最小权限 SA |
| 速率限制与配额 | 认证内存限流；业务限流默认关闭；网关 quota 进程内、静态 key 豁免、项目 DB 配额未接入、Scopes 未执行 | 1.0 | 分布式多维度限流 + 持久化配额 + scope 强制执行 |
| Dev 模式与生产保护 | 仅拒绝空/默认 JWT secret 和无 gateway key；无 APP_ENV 判定；`devResetToken`/`allowAnonymous` 可误开；dev 绕过代码仍在主二进制 | 1.5 | 显式环境模式 + 生产启动强校验 + 编译/构建隔离 |
| 安全测试与工程保障 | 已有 auth/RBAC/config/限流/Webhook/任务训练归属性测试；缺 IDOR、配额并发、多副本、审计完整性、密钥轮转测试与静态扫描门禁 | 1.5 | 权限矩阵自动化负向测试 + CI 安全扫描门禁 |

### 0.3 测试基线

- 本次执行：`go test ./internal/auth ./internal/config ./internal/handler ./internal/ratelimit ./internal/webhook ./internal/gateway/... -count=1` → **全部通过**（`gateway/auth`、`gateway/quota`、`gateway/semcache`、`gateway/stats` 子包无测试文件）。
- 已有归属隔离测试：`internal/logic/ownership_access_test.go` 覆盖 Task/Training/Pipeline/Inference；`internal/logic/security_logic_test.go` 覆盖 `actorSubmitter/actorCanAccessOwner`。
- 明显缺口：导出、评测、模型版本/实验数据、Cron、项目 owner 转让/成员隔离没有负向 IDOR 测试；`gateway/quota` 无并发/多副本测试；无审计防篡改/失败重试测试；无密钥轮转/弱默认启动拒绝测试；仓库未发现 gosec/govulncheck/trivy/semgrep 等扫描配置。

---

## 1. 差距总清单（模块 / 当前状态 / 对标目标 / 差距 / 优先级 / 参考项目 / 改造方案）

> 优先级定义：P0=阻塞上线（可直接导致租户越权、平台接管或数据/模型资产完整性破坏）；P1=生产级必需能力缺失（上线前或首批迭代必须补齐）；P2=重要增强；P3=企业级/锦上添花。

| ID | 模块 | 当前状态（证据） | 对标目标 | 差距 | 优先级 | 参考项目 | 改造方案 |
|---|---|---|---|---|---|---|---|
| S-01 | 初始化账号与默认凭据 | `migrations/012_user.sql:17-20` 种子 `alice`/`bob(admin)`，注释与 `docs/troubleshooting.md:223` 公开 `alice-pass`/`bob-pass`；`ON CONFLICT DO NOTHING`，无清理/强制改密 | 无默认账号；首次部署通过一次性引导创建管理员并强制改密 | 已知管理员口令随迁移进入生产 | **P0** | AWS IAM 最小权限/无根访问密钥理念；Vault 无默认根令牌（需显式 bootstrap） | 新增迁移禁用/删除种子账号（保留已改密真实用户需人工确认）；提供 `bootstrap-admin` CLI 生成随机口令或一次性 token；生产启动扫描弱口令/默认用户名；清理文档明文口令；为已有部署轮换 AUTH_SECRET/DB/MinIO/GATEWAY key |
| S-02 | 导出任务归属与下载 | `export_job` 无 owner/project；`ExportLogic.Create/Get/List/DownloadPath` 无任何身份/归属校验（`exportlogic.go:110-207`）；viewer 有 `exports:view`，submit 有 `exports:write` | 资源级授权：导出仅创建者/项目成员/管理员可见可下载；下载短时签名 URL；创建时校验 target 归属；全量审计 | 任意 viewer 枚举/下载全平台模型权重与实验归档；任意 submit 可导出任意 target | **P0** | AWS IAM 资源级授权；K8s RBAC 命名空间域隔离；Casbin 域 RBAC | `export_job` 增 `project_id/created_by`（回填 default/admin）；`Create` 校验每个 `targetIds` 对应模型/实验对当前主体可读；`Get/List/DownloadPath` 统一 `Authorize(export:read/download, resource)`；列表 SQL 按 project/member 过滤；下载写审计；IDOR 负向测试 |
| S-03 | 推理评测结果 | `InferenceEvaluation` 无 owner/project；`GetEvaluation/ListEvaluations` 无归属检查（`governance_logic.go:463-483`）；`gateway:view` viewer 有 | 评测数据按项目隔离；列表/详情按 scope 过滤；评测创建绑定 actor+project；敏感样本/输出可脱敏或审批导出 | 任意 viewer 读取全平台 prompt/input/expected/output | **P0** | AWS IAM 资源策略；Casbin domain RBAC | 表加 `project_id/created_by`；`CreateEvaluation` 绑定 actor 与 `req.ProjectID`（默认用户项目）；`Get/List` 接 PDP 并 SQL 过滤；历史数据归 default project；补越权读取测试 |
| S-04 | 模型注册表与实验资产 | `ModelVersionLogic.Create/Archive`（`modelversionlogic.go:30-146`）、`ExperimentDataLogic.Create`、`DeployModelVersion` 无 owner/项目校验；`models:write/experiments:write` submit 默认有；模型/实验/MLflow 列表全局读 | 模型注册表与实验数据项目级读写隔离；归档/部署/阶段流转有角色与审批约束；MLflow run 按项目标签/独立 experiment 隔离；全部写操作审计 | 任意 submit 可归档/部署/覆盖他人模型版本与实验数据；viewer 全局读取；模型投毒/供应链完整性风险 | **P0** | AWS IAM 资源授权 + 最小权限；Casbin domain RBAC；Vault/K8s 密钥保护实验凭证 | 模型版本/实验数据表加 `project_id/created_by`；所有写/读走 PDP（部署/归档要求 project owner/developer 或平台 admin）；`POST /model-versions/:id/archive`、`/deploy` 增加归属+stage 校验并审计；MLflow 查询按项目过滤（实验命名或 tag）；补双用户矩阵测试 |
| S-05 | 多租户数据模型与成员 | 仅 `project` 表与 API Key/usage 引用；任务/训练/流水线/推理/模型/实验/IDE/导出/评测无 `project_id`；`Project` 无成员/角色；`projectlogic.go:40-49` 仅 admin/owner | 所有租户资源带 `project_id`；项目成员+项目角色（Owner/Admin/Developer/Viewer）；列表/详情/日志/产物/查询全部按项目域授权；跨项目访问审计 | 项目是空壳；无团队协作；隔离靠单 owner 零散手写校验，漏检即越权 | **P0** | K8s Namespace + Role/RoleBinding；AWS IAM roles/resource policies；Casbin 域 RBAC；Gatekeeper | 迁移新增 `project_members(project_id,user_id,role)`、`project_roles`（或复用 role_permissions 加 project scope）；业务表批量加 `project_id` + 索引/外键，历史数据回填 `default` 项目；引入统一 PDP，logic 层按 `resource.project_id` 校验；Store 列表把 scope 下推到 SQL（替换 `ListTasks/ListTrainingJobs` 先分页后内存过滤，`tasklogic.go:242-268`）；管理 API 增加成员 CRUD；跨项目仅 admin 显式授权并审计 |
| S-06 | 项目命名空间与配额落地 | `CreateProject` 调 `EnsureNamespace` 失败仅 log（`projectlogic.go:63-112`）；任务/推理用 `Config.K8s.Namespace`，训练用 `trainingNamespace()`（`traininglogic.go:41-46`）；项目 `namespace/cpu_request/gpu_request` 未绑定工作负载；无 NetworkPolicy/PSA | 每个项目独立 namespace/ServiceAccount/ResourceQuota/LimitRange/NetworkPolicy；工作负载必须落在所属项目 namespace；配额创建失败 fail-fast | “每项目独立 namespace”只停留在注释；ResourceQuota 虚设；所有负载共享命名空间与网络 | **P1** | K8s Namespace RBAC、ResourceQuota、Pod Security Standards、NetworkPolicy；Gatekeeper 策略约束 | workload 提交携带 `project_id`；K8s 下发统一从项目解析 namespace；`EnsureNamespace` 改为同步返回错误并失败回滚/重试；namespace 上设置 ResourceQuota（对接 project cpu/gpu 配额）、LimitRange、NetworkPolicy（默认拒绝东西向）、Pod Security Admission `restricted`；分阶段迁移历史任务；配额变更审计 |
| S-07 | 项目治理与 owner 转让 | `Project` 单 owner；`Update` 允许 owner 将 `Owner` 改写为任意非空值，不校验目标用户、不审计（`projectlogic.go:150-152`）；`Update` 对 0 配额静默忽略；Create 非 admin 绑定 self、namespace 不可变与保留名校验（正面） | owner 转让需显式操作+目标用户存在/确认+审计；项目配额变更校验范围并审计；成员按角色管理 | 无成员/团队；owner 可被写成不存在用户形成孤儿项目；无法安全交接项目；配额绕道/误改无记录 | **P1** | AWS IAM 资源所有权/角色切换；K8s RBAC RoleBinding；Casbin 域模型 | 从 `UpdateProject` 移除 `Owner` 修改；新增 `POST /projects/:id/transfer`（admin 或 owner + 目标用户存在校验 + 二次确认 + 审计）；新增成员 CRUD 与角色绑定；配额字段校验上下界并记录 diff 审计；项目列表按成员关系 SQL 过滤 |
| S-08 | RBAC 粒度与执行架构 | 42 权限码/3 内置角色/自定义角色/动态表/RoutePermissions/fail-closed（正面）；但仅页面/操作码级；无资源级/项目级/条件级/显式拒绝；资源授权散落 logic 手写 `actorCanAccessOwner`/`isAdminRequest`；`authz.go:17-56` 无 claims 时视作可信且 admin（fail-open 式上下文语义） | 中央策略决策点（PDP）：`(subject, project/domain, resource, action, conditions)`；显式 deny 优先；路由层粗粒度门 + 资源层强制授权；系统身份显式类型化；策略可审计/可测试 | 资源级授权零散、漏检（S-02~S-04）；无项目域与条件策略；缺失上下文时默认放行是脆弱设计 | **P1** | Casbin 域 RBAC/ABAC；K8s RBAC authorizer；AWS IAM 策略评估逻辑（显式拒绝/条件键）；Gatekeeper | Phase 1：新增 `internal/authz` 包定义 `Authorize(ctx, Action, Resource{Type,ID,ProjectID,OwnerID})`；RoutePermissions 保留做动作门，logic 层所有读写必须调用 `authz.Require`；用显式 `SystemPrincipal`/`RequestContext` 替换“无 claims=admin”；建立双用户三项目权限矩阵单测。Phase 2：策略复杂后接入嵌入式 Casbin domain model（`sub, dom, obj, act`）或 OPA REGO，策略文件版本化/审计 |
| S-09 | 密钥与凭据管理 | JWT HS256 单 secret、无 `kid/iss/aud/jti`、TTL 24h、无 refresh/服务端登出（仅 `token_version` 在改密/改角色时失效，`auth.go:99-130,194-202`）；`config.Load` 只拒空/公开默认串，无长度/熵校验（`config.go:513-516`）；`configs/config.yml` 提交 dev JWT/API Key/MinIO 默认；Helm Secret 仅 JWT/DB 密码，`GATEWAY_API_KEYS` 明文 env，DB 默认 `postgres`、`DB_SSLMODE=disable`（`helm/values.yaml:29-38,59`、`server-deployment.yaml:53-59`）；prod compose `DB_SSLMODE: disable`；重置令牌明文存库（`034_user_ext.sql:8-16`、`store/user.go:230-260`）；provider key 只从 env 读取（正面）；API Key 哈希/前缀/常数时间比较/撤销清缓存（正面） | Vault/KMS 集中密钥管理：KV/DB 动态凭据/租约轮换、最小权限策略、访问审计；非对称 JWT（RS256/EdDSA）+ JWKS + 短时 access/refresh；生产启动拒绝弱默认；重置令牌仅存哈希；K8s Secret 加密与外部注入 | 单对称密钥无轮转；弱默认与明文凭据面广；重置令牌明文；密钥访问无审计；JWT 缺标准声明与撤销/刷新闭环 | **P1** | HashiCorp Vault policies、KV/DB secrets engine、audit devices；AWS IAM roles（无长期密钥）；K8s Secret 加密 | 立即：移除配置/Chart/Compose 默认密钥与口令，生产 fail-fast 要求 `AUTH_SECRET` 长度≥32/高熵、DB/MinIO 非默认、禁止 `DB_SSLMODE=disable`；重置令牌改存 SHA-256/HMAC 哈希并在消费时对比；`GATEWAY_API_KEYS` 改 Secret。近期：JWT 换 RS256/EdDSA + `kid` 轮换 + `iss/aud/exp`，access 15–60min + refresh 轮转与撤销列表；前端令牌改 HttpOnly Secure SameSite Cookie。中期：Vault + External Secrets Operator/K8s Auth，DB 动态凭据、KV 托管 provider key、Transit 签名/加密、审计设备外送 |
| S-10 | Dev 模式与生产 fail-fast | 代码中无名为 `dev-mode-no-auth` 的配置项，实际行为是：`auth.New("")` 返回 nil，中间件 `s==nil` 注入 `dev/admin`（`auth.go:85-91,171-177`）；`constants.DevToken="dev-mode-no-auth"`；`LoginHandler` 在 authSvc nil 或 UserStore 不可用时返回 DevToken（`authhandler.go:32-37`）；`config.Load` 已拒空/默认 JWT secret、无 gateway key 且未 allowAnonymous（正面）；但无 `APP_ENV`/production 判定；`auth.devResetToken=true` 时 forgot 直接返回明文重置令牌（`userlogic.go:369-395`、`authhandler.go:119-135`）；`gateway.allowAnonymous=true` 可匿名推理；开放注册无开关 | 显式环境模式；生产启动自检拒绝任何 dev/匿名/回传令牌/模拟/默认凭据；dev 绕过代码不进入生产构建或需显式不可误开的 opt-in；默认拒绝 | 无生产判定；免鉴权/回传令牌/匿名开关可误开即接管或绕过；dev 降级路径残留主二进制且 UserStore 故障时误发 DevToken | **P1** | Vault 显式 unseal/bootstrap；K8s 安全默认；AWS IAM 默认拒绝与最小权限 | 引入 `APP_ENV=production` 配置/环境变量；production 下启动校验拒绝 `auth.devResetToken`、`gateway.allowAnonymous`、`scheduler.simulate`、开放注册（除非显式策略）、默认/弱口令、空重置通道；`ForgotPassword` 仅接受外部邮件/通知通道发送令牌，响应永不返回令牌；删除 `auth.New("")` 免鉴权分支与 LoginHandler DevToken 降级（或 build tag `dev` 物理隔离）；`MeHandler` 同理；补 fail-fast 单测 |
| S-11 | 审计日志 | `audit_log` 仅 `actor/action/resource/resource_id/detail/ip_address/created_at`（`migrations/009_audit.sql:4-16`）；仅 GET 中间件每请求起 goroutine 写 `action=read`（无并发上限/重试/背压/失败落盘，`routes.go:348-377`）；写操作仅约 7 类手工审计（API Key 创建/吊销、评测创建、推理发布/回滚、模型部署、金丝雀自动回滚）；登录成功/失败、注册、找回/重置密码、用户/角色/权限变更、项目 CRUD/转让、任务/训练/流水线提交/取消、工作区/仓库/文件、导出创建/下载、模型归档/阶段、集群 CRUD、配额修改均无审计；`auditClientIP` 信任可伪造的 XFF 首段（`routes.go:420-438`）；查询仅 resource/resourceID/limit（`store/task.go:1172-1193`）；无防篡改/保留清理 | who/what/when/where/result；认证与授权事件、全部变更操作、敏感数据访问；可靠投递（outbox/队列+重试）与失败告警；防篡改（hash chain/append-only/WORM）；可信代理 IP；可按 actor/action/resource/time/result 检索与告警；明确保留策略 | 审计覆盖不足、不可防篡改、GET 写放大且丢日志、IP 可伪造、无检索与留存治理 | **P1** | Vault audit devices（HMAC 敏感字段/多后端）；K8s audit policy；AWS CloudTrail 结构化事件模型 | 扩展表：`actor_type, project_id, action, resource, resource_id, result, status_code, request_id, trace_id, ip, user_agent, detail(jsonb), prev_hash, hash`；审计写入改本地事务 outbox + 批量消费/重试，关键写操作同步记录失败则拒绝；补齐登录/注册/重置/角色/项目/工作负载/导出下载/模型部署等事件；敏感字段 HMAC/脱敏；表仅追加（撤销 UPDATE/DELETE 权限或分区+对象锁），哈希链每日锚定外部存储；可信代理 CIDR 配置后再解析 XFF；审计查询 API 分页/filter；Grafana/告警接入 |
| S-12 | 速率限制与配额全链路 | `rateLimit.rules` 默认空（`config.go:393`）；`internal/ratelimit/ratelimit.go` Redis 1 秒固定窗口按“路由 pattern”全局计数，Redis 故障 fail-open（`17-23,45-64,113-124`），只包 businessRoutes（`routes.go:336-341`），`/v1`、`/v2`、`/auth` 不经过；认证限流为进程内 map、每副本独立（`authratelimit.go:24-29`），`authClientIP` 只取 RemoteAddr，反代后所有用户共享代理 IP；无全局账号锁定/CAPTCHA/MFA；网关 quota 为进程内 map，`Check/Record` 跳过 `ident.Static`/`env-static`/`dev`（`quota/quota.go:63-66,157-181`），项目配额只读配置 `gateway.projectQuota` 而非 DB `project.token_budget_daily/tpm_limit`，多副本各自计数、重启清零；`Scopes` 载入未校验；`AllowedProjects` 与 `ident.Project` 自比较（`gateway.go:686-689`）；`CreateAPIKey` 不校验 scopes/allowedProjects/allowedModels 枚举 | 分布式 token bucket/滑动窗口，多维度 per-IP/per-user/per-project/per-API-key/per-model；DB 持久化配额配置与原子扣费，全副本一致、重启不丢；静态 key 也受限（或仅显式 dev 豁免）；认证分布式限流 + 全局账号失败计数/渐进锁定 + 验证码/MFA；标准 `X-RateLimit-*`/`Retry-After` 与 429 指标审计 | 默认无限流；内存态/单副本可绕过；项目 DB 配额未接网关；API Key scope 形同虚设；反代下认证限流失真 | **P1** | K8s API Priority and Fairness（多租户公平排队/令牌桶）；Vault policies（最小权限 token）；LiteLLM 路由限流思路（见 `GATEWAY_BENCHMARK_AND_IMPROVEMENT_2026-12-28.md`） | Redis Lua 实现令牌桶+滑动窗口，key 维度：`rl:route:{pattern}:{user|ip|project}`、`rl:key:{id}`、`rl:model:{key}:{model}`；`/api/v1`、`/v1`、`/v2` 全接入；gateway 启动/变更时从 PostgreSQL 加载项目配额并订阅失效，日预算用 `budget:{project}:{yyyymmdd}` Redis 原子 INCRBY；static key 默认受限（仅 `dev` 显式豁免且禁止生产）；认证限流迁移 Redis + 全局 `login-fail:{username}` 计数、指数退避/锁定、验证码；可信代理配置解析真实客户端 IP；`CreateAPIKey` 枚举校验 + 运行时强制执行 `Scopes/AllowedProjects/AllowedModels`；429 指标与审计；多副本并发配额测试 |
| S-13 | 输入校验、注入与工作负载安全 | SQL 全参数化、动态 SQL 仅占位符/白名单（正面）；业务路由 8MB `MaxBytesReader`、`jsonbody.go` 1MB、batch 2MB、gateway 8MB LimitReader；**`/api/v1/auth/*` 单独注册无 body 上限**（`routes.go:231-251`）；无统一 schema/validator，HTTP `httpx.Parse` 零散检查；密码仅 `len>=8`，无 72 字节上限/复杂度；`CreateAPIKey` 无枚举校验；`k8s/job.go:292-295` `resource.MustParse` 对非法 resources 会 panic（controller `recover()` 兜底导致任务反复下发失败）；用户可控 `Image/Command/Env/Resources` 跑在共享命名空间，Pod 无 `SecurityContext`、无 `AutomountServiceAccountToken=false`、无 NetworkPolicy/镜像白名单（`job.go:239-286`、`training_controller.go:309-360`）；Helm server Role 对 `secrets` 有 create/update/delete/get 全权（`helm/templates/rbac.yaml:34-36`）；无 CSP/HSTS/X-Frame-Options/Referrer-Policy 安全头，仅导出下载设 `X-Content-Type-Options: nosniff`；前端全仓无 `v-html/innerHTML/eval` sink（`ReposView.vue:286` 的 `model.eval()` 为 Monaco API，正面）；Webhook SSRF 防护完整（正面）；`DeployModelVersion` 的 MLflow filter 用 `strings.ReplaceAll(name,"'","")` 而非参数化（低风险但需改造） | 统一请求 schema/validator 与全局 body 大小限制；字段枚举/长度/范围/资源量校验返回 400/413/422；容器工作负载强制 Pod Security Standards（non-root/drop ALL/no SA token/seccomp/只读 rootfs）、镜像白名单/签名、namespace 隔离、NetworkPolicy、最小权限 controller SA；安全响应头/CSP；可信代理 | auth 接口可被大 body DoS；非法资源量 panic；任意镜像/命令在共享集群内运行可横向移动/滥用 GPU；管理面 SA 可读 secrets；缺安全头；scope 字段未校验 | **P1** | Gatekeeper constraints（镜像/安全上下文/标签策略）；K8s Pod Security Standards；OWASP ASVS 输入校验/安全头；Vault 最小权限 | 全局 `http.MaxBytesReader` 覆盖 auth/网关/公共路由（登录 64KB、注册 16KB 等）；引入统一 validator（如 go-playground/validator 或 OpenAPI 请求校验），字段枚举/范围/长度校验、`DisallowUnknownFields`；`parseQuantity` 改 `resource.ParseQuantity` 返回 error，非法资源在提交阶段 422；任务/训练/推理提交校验镜像白名单/仓库、资源上限、env key 白名单、命令长度；K8s Pod 模板设置 `RunAsNonRoot/AllowPrivilegeEscalation=false/ReadOnlyRootFilesystem/SeccompProfile=RuntimeDefault/Capabilities.Drop=ALL`、`AutomountServiceAccountToken=false`，配 NetworkPolicy 与 PSA restricted，Gatekeeper 强制校验镜像来源/安全上下文/禁止 hostPath/hostNetwork；拆分 server Role 去掉 `secrets` 全权（改用命名空间限定的特定 secret 名或 Vault/ESO）；安全头中间件（CSP/HSTS/X-Frame-Options/Referrer-Policy）；MLflow 过滤改参数化/安全转义 |
| S-14 | API Key 与令牌生命周期 | 动态 key 随机/只存 SHA-256/前缀/明文仅一次、常数时间静态 key 比较、撤销清本实例缓存（正面）；但 `Scopes` 载入未执行；`AllowedProjects` 自比较无效；静态 `env-static` 被批量推理作为 owner 共享导致多个静态 key 可互读他人批量结果（`batchinferencelogic.go:132-141`）；`DELETE /inference/api-keys/:id` 需 `apikeys:admin` 仅 admin，submit 不能自助吊销自己的 key；keyCache TTL 5s，多副本吊销最多延迟 5s；前端 JWT 存 localStorage（`web/src/shared/api/client.ts:15-20`）无 refresh/服务端登出；无 MFA/SSO/OIDC；password 用 bcrypt DefaultCost=10 | API Key 最小权限 scope 强制执行；项目/模型 allowlist 实际生效；项目成员可自助吊销/轮换；`last_used`/过期提醒；撤销跨副本即时生效；短时令牌 + HttpOnly Secure Cookie；SSO/MFA | key scope 与 allowlist 是“装饰字段”；无自助吊销；静态 key 身份混用；令牌长期驻留 localStorage；缺 MFA/SSO | **P2**（scope 强制可并入 S-12 作为 P1） | AWS IAM 最小权限与临时凭证；Casbin；Vault token leases/轮换 | 在网关认证后执行 `Scopes`（如 `chat:write`、`embeddings:read`、`models:list`）与 `AllowedProjects`（请求显式 `X-Project-ID`/body project 或 key 仅绑定项目）、`AllowedModels`；`CreateAPIKey` 校验 scope/allowlist 枚举与上限；项目成员可吊销/轮换项目 key，记录 `last_used_at` 并审计；撤销走 Redis pub/sub 跨副本清缓存；批量推理 owner 改 `APIKeyID`（静态 key 用 key 指纹而非共享 `env-static`）；JWT 改 HttpOnly Cookie + refresh 轮转/服务端会话；规划 OIDC SSO + MFA |
| S-15 | 信息暴露面 | `/metrics`、`/swagger/`、`/api/v1/openapi.json`、`/healthz`、`/readyz` 与业务同端口免鉴权（`routes.go:208-263`）；`/metrics` 暴露模型/队列/错误等运营指标；`/v2/health/*` 免鉴权；认证路由未走统一 metrics/otel | 监控/文档端口与管理网络隔离或鉴权；健康检查仅暴露最小状态；API 目录生产收紧 | 运营指标与 API 目录对公网暴露，辅助攻击者侦察 | **P2** | K8s NetworkPolicy / Ingress 鉴权；Vault 管理面隔离 | `/metrics` 拆独立管理端口或 Ingress 白名单/NetworkPolicy 限制；生产关闭或 basic-auth/JWT 保护 `/swagger/`、`/api/v1/openapi.json`；health 只返回最小字段；所有路由统一 metrics/otel/日志中间件 |
| S-16 | 测试与工程保障 | 已有 auth 撤销、RBAC/权限目录一致性、config fail-fast、认证限流、Webhook SSRF、task/training/pipeline/inference ownership 测试且通过；缺 export/eval/model/experiment/cron/project IDOR 测试；`gateway/quota` 无测试；无多副本并发配额/审计完整性/密钥轮转/弱默认启动测试；无 gosec/govulncheck/trivy/semgrep 配置 | 权限矩阵自动化负向测试；IDOR/滥用/并发配额/多副本/审计防篡改；CI 安全门禁与依赖漏洞扫描；定期权限评审 | 安全回归覆盖不完整，静态扫描缺失，漏检难以及时发现 | **P2** | K8s RBAC 测试模式；Gatekeeper audit；Casbin 模型测试 | 建双用户（alice/bob/admin）+ 三项目（p1/p2/default）权限矩阵测试；每个写/读详情接口加“非成员 403/404”负向用例；Redis/miniredis 多实例 quota 并发测试；审计 hash chain/outbox 重试测试；CI 加 `go test -race`、`gosec`、`govulncheck`、`trivy fs`、`npm audit`；每季度权限/密钥评审 |
| S-17 | 企业级身份与合规 | 无 SSO/OIDC/SAML、MFA、SCIM、组/团队、策略即代码、Vault 动态凭据、条件策略（时间/IP/环境/资源标签）、WORM 审计、密钥自动轮转、KMS 信封加密 | 对齐企业 MaaS 平台：集中身份、最小权限、策略即代码、密钥生命周期、合规审计与租户自助 | 企业采购/合规/规模化运营能力欠缺 | **P3** | AWS IAM Identity Center/roles；Vault；Gatekeeper；Casbin | 路线图：OIDC SSO + MFA；组/项目角色与 SCIM；Casbin/OPA 策略 GitOps 与审查；Vault + ESO 动态凭据与 Transit/KMS；审计外送 SIEM/WORM；自动轮转与季度权限复核 |

---

## 2. 七项检查逐项审计

### 2.1 RBAC 细粒度

**当前实现（超出题面预期的部分）：**

- `PermissionCatalog` 共 42 个权限码，覆盖 dashboard、tasks、training、pipelines、inference、gateway、playground、models、experiments、exports、workspaces/repos/ide/ai、projects、apikeys、audit、users、roles、clusters（`internal/auth/permissions.go:14-70`）。
- 角色不是仅 `admin/viewer`：`migrations/034_user_ext.sql:24-28` 与 `041_rbac_permissions.sql` 建立 `roles` + `role_permissions`，内置 `admin/submit/viewer`，并支持自定义角色 CRUD；`admin` 在中间件直接放行（`internal/auth/auth.go:204-208`），角色权限解析失败/路由未登记均拒绝（fail-closed，`routes.go:378-388`、`auth.go:216-228`）。
- 权限与路由映射集中在 `internal/auth/route_permissions.go`，且有 `TestPermissionCatalogAndRoutePermissions` 校验目录与路由表一致。

**差距：**

1. **只有操作码级 RBAC，没有资源级/项目级/条件级授权**：`tasks:view` 允许查看任意任务详情吗？不是，详情仍靠 logic 层 `requireOwnerAccess/actorCanAccessOwner` 手工判断；但导出、评测、模型版本、实验数据等大量资源根本没有做这一步。RBAC 中间件只回答“你能调用这个动作”，不能回答“你能操作这个 ID 对应的资源吗”。
2. **无项目/域（domain）维度**：权限不随项目成员关系变化；所有角色是全局平台角色，无法表达“张三是项目 A 的 Developer、项目 B 的 Viewer”。
3. **无 ABAC/条件策略/显式拒绝**：没有基于资源 owner、项目、模型 stage、环境（prod/staging）、IP、时间、命名空间的策略条件；也不支持 Gatekeeper/Casbin 式的 explicit deny/约束。
4. **授权执行点分散**：`internal/logic/authz.go:17-56` 中 `actorIdentity`、`isAdminRequest`、`actorCanAccessOwner` 每个 logic 自行调用；漏写一个检查就是 IDOR（S-02~S-04 即实例）。更危险的是“无 claims 时 `isAdminRequest` 返回 true、`actorCanAccessOwner` 放行”，这是基于 HTTP 上下文存在性的 fail-open 设计——一旦 handler 从非认证路径/后台任务误调用，或新路由漏包中间件，就会绕过全部归属校验。
5. **admin 短路与自定义角色不完全一致**：中间件与 logic 里多处 `isAdminRequest` 以角色名 `admin` 判断；给自定义角色授予全部 42 权限仍不能通过 `isAdminRequest` 分支，容易出现“权限码够但逻辑拒绝”的不一致。

**对标参考：**

- **AWS IAM**：身份策略 + 资源策略 + 权限边界 + 条件键 + 显式拒绝优先的评估逻辑（[策略评估逻辑](https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_policies_evaluation-logic.html)、[IAM 角色](https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles.html)）。
- **Kubernetes RBAC**：`Role/RoleBinding` 以 namespace 为域，`ClusterRole` 聚合与绑定；授权决策集中在 `plugin/pkg/auth/authorizer/rbac`（[RBAC 文档](https://kubernetes.io/docs/reference/access-authn-authz/rbac/)、[rbac.go](https://github.com/kubernetes/kubernetes/blob/master/plugin/pkg/auth/authorizer/rbac/rbac.go)），资源对象策略在 registry strategy 层校验（[strategy.go](https://github.com/kubernetes/kubernetes/blob/master/pkg/registry/rbac/role/strategy.go)）。
- **Casbin**：域 RBAC 模型 `(sub, dom, obj, act)` 与 ABAC 条件（[模型示例](https://github.com/casbin/casbin/blob/master/examples/rbac_model.conf)、[RBAC 文档](https://casbin.org/docs/rbac)）。
- **OPA Gatekeeper**：策略即代码 + 审计（[文档](https://open-policy-agent.github.io/gatekeeper/website/docs/)、[audit manager](https://github.com/open-policy-agent/gatekeeper/blob/master/pkg/audit/manager.go)），适合用于 K8s 工作负载准入策略而非业务 HTTP 授权。

**改造方案：**

1. **新增统一策略决策点 `internal/authz`**（不立即引入新依赖，先纯 Go 实现，保持现有技术栈约束）：

   ```go
   type Principal struct {
       UserID   string
       IsSystem bool // 显式系统身份，替代“无 claims 即 admin”
       Roles    []string
   }
   type Resource struct {
       Type      string // "task" / "export_job" / "model_version" / "project" ...
       ID        string
       ProjectID string
       OwnerID   string
   }
   func (a *Authorizer) Require(ctx context.Context, action string, res Resource) error
   ```

   - 规则默认拒绝；`admin` 显式全通；项目成员角色（Owner/Admin/Developer/Viewer）按 `action × resource.type` 授权；资源 owner 作为补充条件；支持后续接入 Casbin adapter。
   - 中间件 `RoutePermissions` 继续做第一层动作门；**所有 logic 层资源入口（Get/List/Update/Delete/Download/Cancel/Retry/Deploy/Archive/Scale/Logs/DAG）必须调用 `authz.Require`**，禁止新增手写 `if !isAdmin && owner != subject` 分支。
2. **移除“无 claims 即可信/admin”语义**：非 HTTP 后台任务显式设置 `WithSystemPrincipal(ctx)`；缺失上下文一律拒绝或要求显式 `RequireSystem`。
3. **列表权限下推 SQL**：定义 scope `AllProjects | ProjectIDs | OwnedOnly`，查询改为 `WHERE project_id = ANY($1)` 或成员 join；禁止先分页再内存过滤。
4. **补权限矩阵测试**：双用户（alice submit、bob submit、admin、匿名 viewer）+ 三项目矩阵覆盖每个写接口与敏感读接口。

### 2.2 项目隔离与资源归属

**当前实现：**

- 项目表 `migrations/020_project.sql` 有 `id, name, namespace, owner, token_budget_daily, tpm_limit, cpu_request, gpu_request, enabled`。
- `ProjectLogic` 仅支持单 owner；`canAccessProject` 为 admin 或无 claims 放行、否则 `owner==subject`（`projectlogic.go:40-49`）；`Update` 允许修改 `Owner` 为任意值（`projectlogic.go:150-152`）；创建时非 admin 绑定 self，namespace 默认=name 且不可变、检查保留名（正面）。
- 全仓项目引用仅：项目 CRUD、API Key 创建/列表/吊销、usage/summarize 聚合（`governance_logic.go`、`project.go`）。`migrations` 中仅 `020_project.sql` 含 project 字段；task/training/pipeline/inference/model/experiment/export/evaluation/IDE 表均无 `project_id`。
- 工作负载 namespace：训练用 `trainingNamespace()` 返回 `training.namespace` 或 `k8s.namespace`（`traininglogic.go:41-46`）；推理服务部署到 `Config.K8s.Namespace`（`inferencelogic.go`）；任务用 `k8s.namespace`；`EnsureNamespace` 创建的项目 namespace 基本闲置，且失败仅 `log.Printf`（`projectlogic.go:63-112,169-173`）。

**归属检查现状明细：**

| 资源/接口 | 归属检查 | 证据 | 结论 |
|---|---|---|---|
| Task Get/Cancel/Logs/DAG | Get 有 `requireOwnerAccess`；DAG 校验 root owner | `tasklogic.go:230-239,528+` | 基本正向；建议补 DAG 全节点权限过滤 |
| Task List / Training List | 先 DB 分页，再内存按 submitter 过滤 | `tasklogic.go:242-268` 等 | 不越权但分页缺页/空页；应 SQL 下推 |
| Cron List/Get | 无 owner 过滤；Delete 仅 admin | `tasklogic.go:359-390,393-395` | 任意 viewer 可读全部 Cron TaskSpec；P2 |
| Template List/Get | 全局共享 | `tasklogic.go:419-450` | 可作为共享库；写/删需 `tasks:write/tasks:admin`，需审计 |
| Training Get/Cancel/Retry/Clone | ownership 测试覆盖 | `ownership_access_test.go` | 正向；需复核全部子操作 |
| Pipeline / Inference Service | owner 校验 | `ownership_access_test.go`、`inferencelogic.go:130-152,225,246,260,428,468,638` | 正向；但部署 target 仍落配置 namespace |
| IDE Workspace / Repo | `ensureWorkspaceAccess` 按 userID；handler 从 JWT 取 userID | `ideworkspacelogic.go:56-66`、`ideworkspacehandler.go:24-49` | 正向（用户级，非项目级） |
| **Export Job** | **无 owner/project 字段，Create/Get/List/DownloadPath 全部无检查** | `028_export_job.sql`、`model/experiment.go:110-121`、`exportlogic.go:110-207` | **P0 越权** |
| **Inference Evaluation** | **无 owner/project，Get/List 无检查；viewer `gateway:view` 可读全部** | `governance_logic.go:339-483` | **P0 越权** |
| **ModelVersion / ExperimentData / DeployModelVersion** | **Create/Archive/Deploy 无 owner/project 检查；列表/MLflow 全局读** | `modelversionlogic.go:30-146`、`experimentdatalogic.go:31`、`governance_logic.go:559-630` | **P0 跨租户写与供应链完整性风险** |
| API Key 管理/usage | 非 admin 通过项目 owner 校验；CreatedBy 强制 self；吊销允许 Creator 或 project owner | `governance_logic.go:70-294` | 正向；但 `DELETE` 路由需 `apikeys:admin`，submit 实际不能自助吊销 |
| 项目 Update/Delete | owner/admin 可访问；**owner 可在 Update 中改写任意 Owner** | `projectlogic.go:135-176` | 治理缺陷 P1 |

**对标参考：**

- **Kubernetes**：Namespace 作为租户边界，`RoleBinding` 把角色限定在 namespace；ResourceQuota/LimitRange/NetworkPolicy 隔离资源与网络（[RBAC 文档](https://kubernetes.io/docs/reference/access-authn-authz/rbac/)、[Pod Security Standards](https://kubernetes.io/docs/concepts/security/pod-security-standards/)）。
- **AWS IAM**：主体—角色—资源策略分离，资源策略描述“谁能对这个资源做什么”（[IAM 介绍](https://docs.aws.amazon.com/IAM/latest/UserGuide/introduction.html)）。
- **Casbin**：`sub, dom, obj, act` 域模型天然匹配“项目 = 域”（[模型示例](https://github.com/casbin/casbin/blob/master/examples/rbac_model.conf)）。
- **OPA Gatekeeper**：在 K8s 侧强制“每个工作负载必须带 project 标签/在对应 namespace/符合安全上下文”（[约束示例](https://open-policy-agent.github.io/gatekeeper/website/docs/howto/)）。

**改造方案（按落地顺序）：**

1. **P0 先补归属字段与校验**：新增迁移为 `export_job`、`inference_evaluation`、`model_version`、`experiment_data`、`cron_job`（如存在）、业务主表增加 `project_id TEXT` 与 `created_by`；历史数据回填到一个 `default` 项目（owner 为系统/现有管理员），索引 `(project_id, created_at)`。
2. **P0 修 P0 越权接口**：`exportlogic`、`governance_logic` 的 Evaluation/ModelVersion/Deploy、`experimentdatalogic`、`modelversionlogic` 全部接入 `authz.Require`；导出下载校验归档元数据与归属；列表查询在 SQL 过滤。
3. **P1 完成项目模型**：
   - `project_members(project_id, user_id, role, created_at)`，角色 `owner/admin/developer/viewer`；项目列表/详情按成员关系过滤；
   - `Project.Owner` 仅由创建/转让 API 修改，转让校验目标用户存在并写审计；
   - Task/Training/Pipeline/Inference/IDE/Export/Evaluation/Model/Experiment 统一带 `project_id`，API 入参可选 `projectId`（缺省用户默认项目）；
   - 列表接口 SQL 下推 scope，移除内存过滤。
4. **P1 命名空间与配额真正落地**：训练、任务、推理服务使用 `project.namespace`；`EnsureNamespace` 创建/更新失败时提交失败或进入重试状态；namespace 绑定 ResourceQuota/LimitRange/NetworkPolicy/PSA restricted；server RBAC 按项目 namespace 授权，不再在共享 namespace 创建用户负载。
5. **P2 防御纵深**：PostgreSQL Row Level Security（按 `project_id = current_setting('app.project_id')`）或至少查询层强制 scope；跨项目访问审计与告警；项目删除异步清理、保留审计。

### 2.3 密钥管理

**现状清单：**

| 密钥/凭据 | 存储与生成 | 风险/问题 | 证据 |
|---|---|---|---|
| JWT 签名密钥 | `AUTH_SECRET` 环境变量/config，HS256 单对称密钥 | 无 `kid`/轮换；无 issuer/audience/jti；`config.Load` 仅拒空值和固定默认串，无最小长度/熵；`configs/config.yml:26` 带公开默认串；dev compose 固定默认 | `internal/auth/auth.go:99-130`、`internal/config/config.go:386,513-516`、`configs/config.yml:26`、`deployments/docker-compose.yml:58` |
| JWT 会话 | `IssueWithVersion` 24h TTL；token_version 每请求查库；前端 localStorage | 无 refresh/服务端登出/会话列表；被盗 token 最长 24h 有效（改密/改角色才失效）；localStorage 暴露于 XSS | `auth.go:98-112,194-202`、`web/src/shared/api/client.ts:15-24`、`web/src/stores/auth.ts:46-63` |
| 用户密码 | bcrypt DefaultCost=10；注册/改密仅 `len>=8` | 无 72 字节上限（bcrypt 截断语义）、无复杂度/泄露密码检查；cost 10 偏低可提升 12/Argon2id | `userlogic.go:108-140,399-411` |
| 密码重置令牌 | 32 字节随机 hex，30 分钟，库中**明文 `token`**；原子消费 | 明文落库；无清理/轮转；无重置审计；`devResetToken=true` 时直接从 HTTP 响应回传令牌 | `userlogic.go:369-425`、`store/user.go:230-260`、`migrations/034_user_ext.sql:8-16`、`authhandler.go:119-135` |
| 推理 API Key | `sk-mi-` + 24 字节随机；库中 SHA-256 哈希 + 前缀；明文仅创建返回；静态 env key 常数时间比较；创建/吊销清本地缓存 | 哈希无 pepper（高熵下可接受）；静态 key 跳过全部 quota、固定 `default`/`env-static`；吊销仅清本副本缓存（其他副本最多 5s 延迟）；`Scopes` 未执行、`AllowedProjects` 无效；`CreateAPIKey` 不校验字段枚举 | `ports/inference.go:16-69`、`gateway/security.go:31-114`、`governance_logic.go:70-185`、`quota/quota.go:63-66` |
| 数据库/MinIO/Gateway 默认值 | `configs/config.yml:9,62-63,82`：DB `postgres`、MinIO `minioadmin/minioadmin`、gateway key `sk-mini-inference-dev`；Helm `values.yaml:29,59` DB `postgres`；`DB_SSLMODE: disable`（Helm 与 prod compose）；Helm `GATEWAY_API_KEYS` 明文 env 非 Secret | 仓库提交弱默认值；若部署未覆盖即弱口令；DB 传输未加密；API key 出现在 Pod spec 环境变量明文 | `configs/config.yml`、`helm/values.yaml:24-38,56-60`、`helm/templates/server-deployment.yaml:53-59`、`deployments/docker-compose.prod.yml:117-129`、`deployments/docker-compose.yml:11,58,80-81` |
| Provider API Key（DashScope/Ark） | 只从 env 变量 `DASHSCOPE_API_KEY`/`ARK_API_KEY` 读取，不落配置文件 | 正面；但仍是长期静态 env Secret，无轮换/最小权限/访问审计 | `configs/config.yml:107,112` |
| K8s 平台 ServiceAccount | Helm Role 授予 server SA 在 release namespace 对 `secrets` 的 `get/list/watch/create/update/patch/delete` | 一旦 server 被攻破即可读取/篡改同 namespace 全部 Secret；应拆分/移除 secrets 全权 | `helm/templates/rbac.yaml:18-40` |
| 集中密钥管理 | 无 Vault/ESO/KMS；依赖 env + Helm Secret（`stringData`） | 无动态凭据、无租约续期/轮转、无集中策略与访问审计 | 全仓 grep 无 vault/casbin/opa 依赖；`go.mod` 仅 jwt/crypto |

**正面的部分：** JWT 算法固定防 alg 混淆；token_version fail-closed；API Key 仅存哈希/前缀并常数时间比较；重置令牌原子消费；Webhook SSRF 防护；导出路径防穿越——这些应保留并在重构中保护。

**对标参考：**

- **HashiCorp Vault**：路径级策略 capabilities（[策略文档](https://developer.hashicorp.com/vault/docs/concepts/policies)、[policy.go](https://github.com/hashicorp/vault/blob/main/vault/policy.go)）；Database secrets engine 动态凭据与租约（[文档](https://developer.hashicorp.com/vault/docs/secrets/databases)）；audit devices 记录敏感字段 HMAC（[文档](https://developer.hashicorp.com/vault/docs/audit)）。
- **AWS IAM**：优先使用角色/临时凭证而非长期静态密钥（[IAM 角色](https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles.html)）。
- **Kubernetes**：Secret 挂载与 SA 最小权限；配合 External Secrets Operator 思路。

**改造方案：**

1. **立即（P0/P1）**：移除 `configs/config.yml` 中可用的默认 JWT/API Key/MinIO 凭据（改为空占位并仅用于本地 overlay）；`config.Load` 对 `auth.secret` 增加长度≥32/高熵检查；生产禁止 `DB_SSLMODE=disable`；Helm 的 `DB_PASSWORD`/`postgresql.password` 不设默认值（`required`），`GATEWAY_API_KEYS` 放 Secret 并 `secretKeyRef`。
2. **密码与令牌**：重置令牌库内存 `sha256(token)`（或 HMAC），查库/原子消费用哈希；`ForgotPassword` 永不回传 token（`devResetToken` 仅由显式 dev 构建启用，production 启动拒绝）；密码增加最大 72 字节（或改 Argon2id）与强度/常见口令检查；bcrypt cost 提到 12；补登录成功/失败和重置审计。
3. **JWT 与会话**：升级为非对称签名（RS256/EdDSA），增加 `kid`、`iss`、`aud`、`jti`，支持密钥轮换与 JWKS；access token 缩短到 15–60 分钟 + refresh token 轮转；服务端会话/撤销表或 token_version + per-session; 前端改 HttpOnly/Secure/SameSite Cookie（BFF 或 Cookie 模式），降低 localStorage 窃取风险。
4. **API Key**：保留当前哈希/前缀/常数时间比较与缓存清理；执行 `Scopes`/`AllowedProjects`/`AllowedModels`；吊销通过 Redis pub/sub 跨副本即时失效；项目成员允许自助吊销/轮换；记录 `last_used_at`。
5. **Vault/ESO 分阶段**：Phase 1 Helm Secret 全部 `secretKeyRef` + 启动强校验；Phase 2 接入 External Secrets Operator + Vault KV（provider key、网关 key），K8s Auth 绑定 SA；Phase 3 DB credentials engine 动态账号 + 租约续期，Vault Transit/KMS 托管 JWT 签名密钥，Vault audit device 外送审计；所有 Vault 访问走最小权限策略并纳入监控。

### 2.4 审计日志

**当前实现：**

- 表结构（`migrations/009_audit.sql:4-16`）：`id, actor, action, resource, resource_id, detail, ip_address, created_at`；有 actor/resource/created 索引。
- 写入路径：
  - GET 审计中间件：仅 GET；actor 从 claims 取，resource 用路由 pattern；每请求 `go` 启动 goroutine、2s 超时、panic recover，失败仅 `log.Printf`（`routes.go:348-377`）；无并发上限/重试/背压，高 QPS 会放大 DB 写与 goroutine 压力。
  - 手工审计调用点仅 7 类：`create_inference_api_key`、`revoke_inference_api_key`、`create_inference_evaluation`、`release_inference_service`、`rollback_inference_service`、`deploy_model_version`、`canary_auto_rollback`（`governance_logic.go:103,183,371,498,538,627`、`gateway.go:604`）；多数调用 `ip` 传 `""` 且忽略错误。
- 查询接口 `GET /api/v1/audit` 仅 `audit:view`（种子仅 admin 拥有），`ListAuditLogs(resource, resourceID, limit)` 无 actor/action/时间范围/分页（`tasklogic.go:501-523`、`store/task.go:1172-1193`）。
- IP：`auditClientIP` 取 `X-Forwarded-For` 首段并 ParseIP 校验，但未校验来源是否可信代理，任意客户端可伪造首段（`routes.go:420-438`）。
- 无 result/status、request_id、trace_id、project_id、user_agent、before/after diff、哈希链/签名/append-only/WORM、保留清理、审计失败告警。

**差距：**

1. **覆盖不足**：认证事件（登录成功/失败、注册、找回/重置密码）、用户/角色/权限变更、项目 CRUD/转让、配额修改、任务/训练/流水线提交/取消/重试、工作区/仓库/文件/提交、导出创建与下载、模型归档/阶段/部署、集群 CRUD、Secret/环境变量修改均未审计。
2. **不可防篡改**：表无 hash/签名/append-only 约束，普通 DB 权限即可 UPDATE/DELETE；`GET` 读审计写入失败直接丢弃。
3. **结构不足**：无 result、request_id、trace_id、user_agent、project_id，无法回答“哪次请求、成功没有、哪个租户”；细节 JSON 无敏感字段脱敏。
4. **IP 不可信与写放大**：XFF 伪造；每个 GET 一个 goroutine 无界并发，可能被用来打满 DB；变更操作反而多数没记审计。
5. **查询与合规能力弱**：仅按 resource/resourceID 查固定 limit，无导出、留存策略、SIEM 告警。

**对标参考：**

- **Vault audit devices**：可配置多后端（file/syslog/socket），对敏感字段做 HMAC，审计写入独立于业务路径（[文档](https://developer.hashicorp.com/vault/docs/audit)）。
- **Kubernetes audit**：按 audit policy 分阶段/级别记录 `RequestReceived/ResponseStarted/ResponseComplete`，包含 user、verb、resource、result、source IP、request URI，支持 webhook 后端（[文档](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/)）。
- **AWS CloudTrail** 概念：结构化事件（who/what/when/where/result）、集中投递、与监控告警联动。

**改造方案：**

1. **扩展 schema（P1）**：

   ```sql
   ALTER TABLE audit_log ADD COLUMN actor_type TEXT NOT NULL DEFAULT 'user';
   ALTER TABLE audit_log ADD COLUMN project_id TEXT;
   ALTER TABLE audit_log ADD COLUMN result TEXT NOT NULL DEFAULT 'success'; -- success/denied/error
   ALTER TABLE audit_log ADD COLUMN status_code INT;
   ALTER TABLE audit_log ADD COLUMN request_id TEXT;
   ALTER TABLE audit_log ADD COLUMN trace_id TEXT;
   ALTER TABLE audit_log ADD COLUMN user_agent TEXT;
   ALTER TABLE audit_log ADD COLUMN prev_hash TEXT;
   ALTER TABLE audit_log ADD COLUMN entry_hash TEXT;
   ```

2. **可靠写入**：变更操作在业务事务内写本地 outbox（或 audit 表本身），消费器批量投递/重试/死信；关键安全事件（认证、角色、项目转让、导出下载、模型部署）写审计失败则业务失败；GET 访问日志与业务审计分离，改批量异步（带缓冲 channel + 超时/丢弃指标），避免 goroutine 无界增长。
3. **覆盖清单**：登录成功/失败（含原因分类）、登出、注册、密码找回/重置、用户 CRUD/角色分配、角色/权限修改、项目 CRUD/成员/转让/配额、API Key 创建/吊销/轮换、任务/训练/流水线/Cron/Template 提交/取消/重试/删除、工作区/仓库/文件/提交、导出创建/下载、模型版本创建/归档/阶段/部署、推理服务 CRUD/扩缩容/发布/回滚、集群 CRUD、配置/Secret 修改、跨项目拒绝访问（`result=denied`）等。
4. **防篡改**：应用层计算 `entry_hash = hash(prev_hash || canonical(event))`，按日归档锚定到外部不可变存储/对象锁；DB 撤销应用账号对 `audit_log` 的 UPDATE/DELETE 权限（或用仅 INSERT 角色 + 分区归档）。
5. **可信 IP**：配置 `TRUSTED_PROXIES` CIDR，仅当直连来源在可信代理内才从 `X-Forwarded-For` 右侧选第一个不可信 IP；否则使用 RemoteAddr。网关 `ClientIP`、认证限流、审计共用同一解析函数。
6. **查询与告警**：增加 `GET /api/v1/audit?actor=&action=&resource=&result=&from=&to=&cursor=`；权限仅 admin/审计员；敏感 detail 字段脱敏；异常事件（高频 401/403、批量导出、角色变更、跨项目访问）接告警。
7. **保留策略**：热数据 90 天、归档 1–3 年（按合规要求），定时分区与清理日志。

### 2.5 输入校验、注入与工作负载安全

**SQL 注入 / XSS / SSRF：**

- SQL：`internal/store` 全量参数化占位符（`$N`），动态拼接仅限占位符/白名单查询片段；本次抽查未发现用户值直接拼 SQL。残余：`DeployModelVersion` 构造 MLflow filter 用 `strings.ReplaceAll(name,"'","")`（`governance_logic.go:559-630`），建议改参数化/安全构造器；补静态检查防回归。
- XSS：前端全仓无 `v-html`、`innerHTML`、`document.write`、`eval` 注入 sink；`ReposView.vue:286` 的 `model.eval()` 是 Monaco API；Vue 默认转义使 XSS 风险较低。但 **JWT 存在 localStorage**，一旦出现 XSS 即可窃取 24h 会话；且无 CSP/HSTS/X-Frame-Options/Referrer-Policy，仅导出下载设置 `X-Content-Type-Options: nosniff`。
- SSRF：`internal/webhook/webhook.go` 较完整（仅 http/https、拒绝 userinfo/私网/回环/链路本地/CGNAT/多播、提交时校验 + 发送前再校验 + 自定义 Dialer `Control` 对解析后 IP 二次校验防 DNS rebinding、禁用代理/重定向，有测试）；推理服务 `Endpoint` 用 `util.ValidateEndpointURL(svc.Endpoint, allowPrivate)`，`gateway.allowPrivateEndpoints` 默认 false。保持该防护；对管理员可配置的 provider baseURL 增加同等级校验。

**请求体与 schema 校验：**

- 业务路由统一 `http.MaxBytesReader(..., 8MB)`（`routes.go:392-403`）；`jsonbody.go` 1MB；批量推理 2MB；网关 `io.LimitReader(8<<20)`（`gateway.go`）。
- **`/api/v1/auth/login|register|forgot-password|reset-password` 单独注册，没有 body 上限、没有 metrics/otel 中间件**（`routes.go:231-251`），未认证即可发送大 JSON 打内存；仅有 IP 固定窗口限制。
- 无统一 schema/validator 库；多处手写零散检查（如 `BatchInference` items≤200、samples≤500、input≤64KB）；密码仅 `len>=8`（bcrypt 72 字节截断），`CreateAPIKey` 接受任意 `Scopes/AllowedProjects/AllowedModels/RPMLimit/TPMLimit/TokenBudget` 无枚举/范围校验；`Project.Update` 忽略 0 配额、不校验上下界；部分名称/ID 仅 TrimSpace。

**资源解析与容器工作负载风险：**

- `internal/k8s/job.go:239-286` `podSpecFor`：容器镜像、Args 用户可控；无 `SecurityContext`、无 `ServiceAccountName`/`AutomountServiceAccountToken=false`、无 NetworkPolicy、无镜像白名单。`parseQuantity` 使用 `resource.MustParse`（`job.go:292-295`），用户传入非法 resources（如 `"abc"`）会 panic；该路径在 controller reconcile 中，虽有 `internal/k8s/controller.go:45` 的 recover 防进程崩溃，但会造成任务反复下发失败/异常日志。
- `trainingPodTemplate`（`training_controller.go:309-360`）同样无安全上下文/SA token 禁用；`traininglogic.go:69-156` 未校验 `Image/Command/Resources/CheckpointS3URI`，非法资源量被 `resource.ParseQuantity` 静默忽略（`training_controller.go:353-357`）。
- 推理服务 `Submit`（`inferencelogic.go:87-152`）接受任意镜像/命令/Args/Env/Resources；`Update` 接受任意字段覆盖（`inferencelogic.go:311-312`）；所有负载落在共享配置 namespace；没有 Pod Security Admission、RBAC namespacing、NetworkPolicy 或准入控制器。恶意 submit 用户可在集群内运行任意镜像并访问共享网络（含 DB/Redis/MinIO/其他 Pod），并消耗 GPU。
- Helm server SA Role 可管理同 namespace 的 `secrets`（`helm/templates/rbac.yaml:34-36`），扩大被攻破后的凭据暴露面；Helm `GATEWAY_API_KEYS` 以明文 env 注入 Pod spec。
- `authz.go` 无 claims 视为 admin 的设计与路由/Handler 遗漏耦合，属于授权上下文层面的输入信任问题（见 2.1）。

**对标参考：**

- **Kubernetes Pod Security Standards**：`restricted` 档位（no privilege escalation、runAsNonRoot、seccomp、drop ALL、禁止 hostPath 等）（[文档](https://kubernetes.io/docs/concepts/security/pod-security-standards/)）。
- **OPA Gatekeeper**：ConstraintTemplate + Constraint 在准入时校验镜像白名单/安全上下文/required labels，audit 定期巡检存量资源（[文档](https://open-policy-agent.github.io/gatekeeper/website/docs/)、[howto](https://open-policy-agent.github.io/gatekeeper/website/docs/howto/)）。
- **Kubernetes RBAC/最小权限**：server SA 仅授予必要 verbs/resources，限制 secrets 访问（[RBAC 文档](https://kubernetes.io/docs/reference/access-authn-authz/rbac/)）。
- **OWASP ASVS**：统一输入校验、最大请求体、安全响应头/ CSP 基线。

**改造方案：**

1. 全局请求体限制中间件覆盖所有路由（包括 auth 与 `/v1`、`/v2`）；登录 64KB、注册/重置 16KB、普通业务 1–8MB、批量 2MB；超限返回 413。
2. 统一验证层：引入 schema validator（可为 go-playground/validator 或基于 OpenAPI 的校验器，保持依赖审批）；`DisallowUnknownFields`；校验字段长度/枚举/范围/格式：用户名、密码（含最大 72 字节）、邮箱、项目名/namespace、镜像引用、资源 map key/value、env key、数组上限、分页 limit。
3. 资源量：把所有 `resource.MustParse` 改 `resource.ParseQuantity` 返回 error；在 logic 提交阶段校验所有 `Resources` 与 `GPUPerWorker/GPUPerReplica`，非法返回 422；拒绝未知资源名/负数/超大值。
4. 工作负载准入：
   - 所有 Pod spec 显式设置：`AutomountServiceAccountToken=false`、`SecurityContext{RunAsNonRoot:true, AllowPrivilegeEscalation:false, ReadOnlyRootFilesystem:true, Capabilities.Drop:["ALL"], SeccompProfile:RuntimeDefault}`；`Resources.Requests/Limits` 完整设置；
   - 工作负载放项目 namespace + ResourceQuota/LimitRange + PSA `restricted` + 默认拒绝 NetworkPolicy（仅放行必要 DNS/对象存储/网关出口）；
   - 镜像仓库白名单/摘要校验；上线 Gatekeeper Constraint 强制所有 Task/Training/Inference 负载满足安全上下文、禁止 hostPath/hostNetwork/privileged、必须带 project 标签；
   - server SA 拆分：去掉 `secrets` 全权，仅最小资源 verbs；如需用户 Secret 通过 Vault/ESO 注入，不由 server 任读全部 Secret。
5. 安全头中间件：`Content-Security-Policy`（按前端实际资源收敛）、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: strict-origin-when-cross-origin`、HTTPS 下 HSTS；前端令牌迁移 HttpOnly Cookie（见 2.3）。
6. 保留并扩展 Webhook SSRF 测试；将同样的 URL/IP 校验复用给 provider baseURL/推理 endpoint 配置。

### 2.6 速率限制

**当前实现：**

| 层 | 实现 | 边界/缺陷 |
|---|---|---|
| 业务路由 | `internal/ratelimit/ratelimit.go`：Redis `INCR` Lua 1 秒固定窗口，key=`ratelimit:{METHOD pattern}:{unixSecond}`；`Allow` 在 Redis 错误时 fail-open；`rateLimit.rules` 默认空即全部直通（`config.go:393`）；仅包 `businessRoutes`（`routes.go:336-341`） | 全局按路由计数，不区分用户/项目/IP；1 秒固定窗口边界突刺；默认完全不限流；`/v1`、`/v2`、`/auth` 不覆盖；Redis 故障放行 |
| 认证接口 | `authRateLimiter` 进程内固定窗口 map（`authratelimit.go`）；登录 IP 30/min + IP+用户名 10/5min；注册 10/min；forgot 10/min；reset 20/min；`authClientIP` 只取 RemoteAddr | 每副本独立可绕过（多副本 2×/N×）；无分布式共享；反代后 RemoteAddr 为代理 IP → 所有客户端共享限额，可被 DoS 锁死或正常用户碰撞；无验证码/全局账号锁定；DevToken 分支在账号限流之前返回 |
| 网关推理 | `internal/gateway/quota`：进程内 map；API Key 级 RPM/TPM/TokenBudget；项目级配额来自 config `gateway.projectQuota` map（默认 `{}`）；`Check`/`Record` 跳过 `ident.Static`/`env-static`/`dev` | 多副本各自计数、重启清零，可绕过；项目 DB `project.token_budget_daily/tpm_limit` 未接入网关，配置与数据库双源脱节；静态 env key 无任何配额；`TokenBudget` 为 key 生命周期累计而非日/月；无成本预算硬限/软告警；quota 子包无测试 |
| API Key scope/quota 关联 | `Identity.Scopes` 从 DB 载入但全仓无 scope 校验；`AllowedProjects` 只检查 key 自己的 `ident.Project` 是否在列表内；`CreateAPIKey` 接受任意字段 | scope 形同虚设；无跨项目/模型级配额；key 字段枚举未校验 |
| 通用平台限流 | 无 per-user/per-project 通用 API 限流；无 Kubernetes API Priority & Fairness 类公平排队；无 `X-RateLimit-*` 响应头；无 429 指标/审计 | 高并发/滥用用户可耗尽服务；无法按租户配置套餐配额 |

**对标参考：**

- **Kubernetes API Priority and Fairness（APF）**：多租户并发限制、排队与公平性，区分流量类别与限流级别（[文档](https://kubernetes.io/docs/concepts/cluster-administration/flow-control/)）。
- **Vault policies**：最小权限与有限能力 token/lease 思想（[策略文档](https://developer.hashicorp.com/vault/docs/concepts/policies)）。
- 推理网关限流/预算的更细设计见前序报告 `GATEWAY_BENCHMARK_AND_IMPROVEMENT_2026-12-28.md`（LiteLLM 多 Provider/预算/限流对标）。

**改造方案：**

1. **统一分布式限流器（Redis Lua）**：实现令牌桶（平滑）+ 滑动窗口（精确 RPM/TPM）；key 维度 `rl:{scope}:{id}`：IP、user、project、API key、model、route；失败策略按场景定义并写入配置/监控：认证与写操作建议最近等价 fail-closed（或降级到本地令牌桶），只读低风险可 fail-open 并告警。
2. **全路由覆盖**：`/api/v1/*`、`/v1/*`、`/v2/*`、auth 全部接入；按 endpoint 成本配规则（登录/注册、训练提交、导出、评测、Playground、批量推理单独限额）；响应 `X-RateLimit-Limit/Remaining/Reset`、`Retry-After`；429 记录指标与审计。
3. **认证防爆破**：限流迁移到 Redis；维度为 per-IP + per-username（全局不依赖 IP）+ 账号连续失败计数；失败指数退避/临时锁定（带解锁/管理员解锁）；成功登录重置；高风险时验证码；规划 MFA。可信代理配置后解析真实客户端 IP。
4. **项目配额从 DB 到网关**：`project.token_budget_daily/tpm_limit` 为权威源；网关启动加载并订阅 PostgreSQL/Redis 变更；用 Redis 日 key 原子计数（`INCRBY` + 首次设 TTL 至次日零点），实现跨副本一致、重启不丢；预算支持硬限（429）+ 软限（80%/100% 告警/降级到 cheap model 的扩展点）；记录用量对账。
5. **API Key 策略执行**：`CreateAPIKey` 校验 scopes 白名单、allowedProjects/Models 存在与权限范围、limits 非负/上限；网关请求校验 scope、显式目标 project（header/body）是否在门控内、AllowedModels；静态 env key 同样受配额（仅 `dev` 身份可显式豁免且 production 禁止）；批量推理 owner 改 key ID 指纹。
6. **测试**：Redis/miniredis 下多实例并发请求验证配额与限流计数准确、429 后 Retry-After、重启恢复预算；auth 多副本限流测试。

### 2.7 Dev 模式与 fail-fast

**当前事实（纠正题面表述）：**

- 代码中**没有名为 `dev-mode-no-auth` 的配置项**；它是 dev 占位 token 字符串 `internal/constants/constants.go:20-21`（`DevToken = "dev-mode-no-auth"`），前端 `auth.ts:50-54` 识别该值后本地置为 admin 占位身份。
- 免鉴权实际路径：`auth.New("")` 返回 nil（`auth.go:85-91`）；中间件 `s == nil` 直接注入 `dev/admin` 放行全部路由（`auth.go:171-177`）；`MeHandler` 在 authSvc nil 时返回 dev/admin 与全部权限（`authhandler.go:69-76`）；`LoginHandler` 在 `authSvc == nil || !ul.Available()` 时返回 DevToken（`authhandler.go:32-37`）。注意：若 `authSvc != nil` 但 UserStore 不可用，返回的 DevToken 不是合法 JWT，后续请求会被中间件 401（不会直接绕过），但会让前端误入本地 admin 占位态。
- 已具备的启动 fail-fast（正面）：`config.Load` 拒绝 `auth.secret == "" || == "dev-secret-change-in-production"`（`config.go:513-516`）；拒绝 `gateway.apiKeys` 为空且未显式 `gateway.allowAnonymous`（`config.go:517-527`）。因此正常 `config.Load → bootstrap` 路径下无法以空 secret 进入 s==nil dev 模式；dev 分支仍编译在主二进制，且单测/其他构造路径可绕过。
- **缺失的环境级强校验**：
  - 无 `APP_ENV`/`production` 模式判定，无法区分 dev/prod；
  - `auth.devResetToken=true` 时 `ForgotPassword` 直接返回明文重置令牌（`userlogic.go:392-394`），`ForgotHandler` 原样 JSON 返回（`authhandler.go:133`）——任意已知用户名（含 admin）请求 forgot 即拿令牌重置密码，若生产误开即账号接管；
  - `gateway.allowAnonymous=true` 可生产误开匿名推理；
  - 开放注册 `/api/v1/auth/register` 无开关/邀请码/邮箱验证；
  - 种子 admin `bob/bob-pass`；
  - 开发/示例默认值散落在 `configs/config.yml`、`deployments/docker-compose.yml`（`AUTH_SECRET:-local-dev-only-change-me-9f3c2b7a8d1e4f60`、`POSTGRES_PASSWORD: postgres`、`MINIO_ROOT_PASSWORD: minioadmin`）、Helm `values.yaml`（`DB_PASSWORD: postgres`、`postgresql.password: postgres`、`DB_SSLMODE: disable`）；prod compose 对 AUTH_SECRET/DB/MinIO 口令已 required（正面），但 `DB_SSLMODE` 仍 disable。

**改造方案：**

1. 引入显式 `APP_ENV`（`development|test|production`）或 `--env` flag；`production` 启动自检（fail-fast，聚合报错）：
   - 拒绝空/默认/短于 32 字符/低熵 `AUTH_SECRET`；拒绝已知 dev gateway key/空 key；拒绝默认 DB/MinIO 凭据；拒绝 `DB_SSLMODE=disable`（或至少告警并强制 TLS）；
   - 拒绝 `auth.devResetToken=true`、`gateway.allowAnonymous=true`、`scheduler.simulate=true`、`gateway.allowPrivateEndpoints=true`（除非显式白名单）；
   - 开放注册需显式 `auth.allowRegistration=true`，生产默认 false 或仅邀请；
   - 检测数据库是否存在默认种子账号（`bob/alice`）或未改密标记，存在则拒绝启动。
2. 移除/物理隔离 dev 绕过：删除 `auth.New("")` 返回 nil 免鉴权语义（改为必须显式 `NewDevNoAuth()` 且仅 `//go:build dev` 文件提供）；生产二进制不编译 `constants.DevToken` 路径；`LoginHandler`/`MeHandler` 的 dev 降级移除，UserStore 不可用直接 503。
3. 迁移清理种子管理员：新增迁移删除/禁用 `bob/alice` 默认行（若密码未改），提供 `platform admin bootstrap` 子命令生成随机口令或一次性引导链接；文档删除明文口令和 dev secret 示例值。
4. 全部部署模板用 `required`/Secret 注入，禁止 `GATEWAY_API_KEYS` 明文 env；`auth.devResetToken` 配置项从生产 schema 中移除，重置令牌仅经邮件/通知渠道；启动日志打印安全检查摘要（不打印敏感值）。
5. 增加配置测试：遍历危险配置组合验证 `Load` 在 production 下全部 fail-fast；集成测试验证 dev token 在生产二进制不可获取。

---

## 3. P0 立即整改清单（上线阻断项）

| 顺序 | 动作 | 代码/文件落点 | 验收标准 |
|---|---|---|---|
| 1 | **清理默认管理员与弱默认** | `migrations/012_user.sql` 配套新迁移；`docs/troubleshooting.md:223`；`configs/config.yml`；`helm/values.yaml`；`deployments/docker-compose.yml`；`helm/templates/server-deployment.yaml` | 新部署迁移后无默认账号；生产无弱默认能通过启动；文档不再出现可用口令；已有环境轮换全部默认/已泄露凭据并记录 |
| 2 | **关闭导出/评测/模型/实验 P0 越权** | `internal/logic/exportlogic.go`、`governance_logic.go`、`modelversionlogic.go`、`experimentdatalogic.go`；`internal/store/` 查询；新迁移加 `project_id/created_by`；`internal/auth/route_permissions.go` 必要时收紧权限 | 自助注册 viewer 调 `/exports`、`/inference/evaluations` 看不到他人数据；直接访问他人 ID 返回 403/404；submit 不能导出/归档/部署他人项目资源；全部拒绝与成功写审计；新增 IDOR 单测通过 |
| 3 | **开放注册与默认 viewer 权限收敛** | `internal/handler/authhandler.go:97-117`、`internal/logic/userlogic.go:123-129`、`migrations/041_rbac_permissions.sql` | 生产默认关闭或邀请制注册；新用户默认无平台全局资产读权限（必须加入项目）；配置开关与启动校验生效 |
| 4 | **生产模式 fail-fast 与移除 dev 后门** | `internal/config/config.go`、`internal/auth/auth.go`、`internal/handler/authhandler.go`；部署模板 | production 下开启 `devResetToken`/`allowAnonymous`/默认 JWT/弱 DB 凭据/种子账号均拒绝启动；生产二进制不存在空 secret 免鉴权路径；单测覆盖 |
| 5 | **多租户数据模型 MVP** | 新迁移（`project_members`、各业务表 `project_id`、回填 default 项目）；`internal/authz` 新包；`internal/logic/authz.go` 替换为统一调用；Store 列表下推 scope | 每个敏感接口/列表通过统一 `authz.Require`；跨项目列表/详情/日志/产物不可见；用户只能选自己所属项目；管理员全局视图正常；双用户三项目集成测试通过 |
| 6 | **项目治理与工作负载归属基础** | `projectlogic.go:150-152` 移除 owner 直接改写；新增转让/成员 API；`tasklogic.go`/`traininglogic.go`/`inferencelogic.go`/`k8s` 传递 project namespace；`EnsureNamespace` 错误不再吞掉 | owner 转让需目标校验+审计；工作负载落入所属项目 namespace；namespace 创建失败则提交失败；项目成员可协作但不可越权操作他人项目 |
| 7 | **紧急密钥与日志卫生** | `store/user.go:230-260` 重置令牌哈希；`routes.go:348-377,420-438` 审计 IP/并发改造；全局 body cap 覆盖 auth；`helm/templates/rbac.yaml` 降权 secrets；JWT 密钥长度检查 | 重置令牌不明文落库/不回传；审计 IP 可配置可信代理；auth 接口超大 body 返回 413；server SA 不再可删改全部 secrets；审计关键事件覆盖登录/角色/项目/导出下载/模型部署 |

---

## 4. 分阶段路线图

| 阶段 | 时间估算 | 内容 | 退出标准 |
|---|---|---|---|
| **Phase 0（P0 止血）** | 1–3 人日 | S-01 默认账号/弱默认清理；S-02~S-04 导出/评测/模型/实验 IDOR 立即修复；开放注册收敛；生产 fail-fast/dev 后门移除 | P0 越权链不可复现；生产配置自检通过；安全回归用例绿 |
| **Phase 1（P1 多租户与治理基础）** | 5–8 人日 | project_members + 业务表 project_id 全量迁移与回填；统一 `internal/authz` PDP；列表 SQL 下推 scope；项目转让/成员 API；任务/训练/推理迁项目 namespace + ResourceQuota/NetworkPolicy/PSA；审计 schema/outbox/关键事件；全局 body cap + 校验层 + 资源量 ParseQuantity | 双用户三项目权限矩阵全通过；跨项目零越权；K8s 工作负载按项目隔离；审计覆盖核心事件且 hash chain 可验证 |
| **Phase 2（P1/P2 生产级安全能力）** | 8–12 人日 | 重置令牌哈希、JWT 非对称+refresh/HttpOnly、密钥全部 Secret/启动强校验、Helm RBAC 降权；Redis 分布式限流/项目 DB 配额接入网关/Scopes 执行；Pod 安全上下文/Gatekeeper 约束；安全头；审计查询/告警/保留；静态扫描 CI 门禁 | 多副本限流与配额压测通过；无弱默认；CI 安全扫描无高危；审计可检索告警；工作负载准入策略生效 |
| **Phase 3（P2/P3 企业级）** | 迭代 | Vault/ESO 动态 DB 凭据与 KV；OIDC SSO/MFA/SCIM；组/项目角色与策略即代码（Casbin/OPA）；SIEM/WORM 审计外送；自动轮转与季度权限复核；成本预算/软限降级 | 通过企业安全评审与渗透测试；密钥/权限审计闭环 |

---

## 5. 回归测试与验证计划

1. **现有基线保持**：每次改动后执行 `go test ./internal/auth ./internal/config ./internal/handler ./internal/ratelimit ./internal/webhook ./internal/gateway/... ./internal/logic/... ./internal/store/... -count=1`；`go test -race` 覆盖 auth/quota/key cache。
2. **新增 IDOR 矩阵测试**（fake store + 真实 auth context，不需要真实 DB）：
   - 类型：viewer（自助注册）、alice(submit, p1 owner)、bob(submit, p2 owner)、admin；
   - 断言：viewer/alice 访问 bob 的 export/eval/model_version/experiment_data/cron/task/training/inference/workspace 均 403/404；列表不含对方资源；submit 创建 export 引用 bob target 被拒；alice 不能通过 `PUT /projects/:id` 改 owner；admin 全通；所有拒绝写 `result=denied` 审计。
3. **配置安全测试**：表驱动构造 production 配置：默认 JWT、短 secret、devResetToken=true、allowAnonymous=true、默认 DB/MinIO 密码、seed 用户存在、DB SSL disable 等，全部应启动失败并返回明确错误；开发配置不依赖仓库默认密钥。
4. **配额/限流并发测试**：miniredis 或真实 Redis 启动两个网关实例，并发发送超过 RPM/TPM/日预算的请求，总放行量不超过配额；重启实例后预算保持；吊销 API key 后第二个实例立即拒绝（pub/sub 清缓存）；静态 env key 同样受限；认证限流多副本共享计数。
5. **审计完整性测试**：并发写入下 hash chain 连续；模拟 DB 失败验证 outbox 重试；`auditClientIP` 在可信/不可信代理配置下取到正确 IP；关键事件（登录失败、角色变更、导出下载、模型部署）均有记录。
6. **工作负载安全测试**：K8s client fake 断言生成的 Pod/Job spec 含 `AutomountServiceAccountToken=false`、SecurityContext、正确 project namespace、ResourceQuota/LimitRange；非法 `Resources` 返回 422 而非 panic；Gatekeeper/Kyverno 在 kind 集群执行策略测试（镜像白名单、安全上下文、禁止 hostPath）。
7. **静态与依赖扫描**：CI 增加 `gosec ./...`、`govulncheck ./...`、`trivy fs`（镜像/依赖）、前端 `npm audit --omit=dev`；对 `internal/store` 增加禁止字符串拼接 SQL 的 review/检查清单。
8. **渗透/合规演练**：每次发布前跑一遍 P0 利用链脚本（注册 viewer → 访问导出/评测应为 0 条；默认账号登录应失败；devResetToken 启动应失败；普通 submit 提交非法资源/大包/越权 target 应被拒）。

---

## 6. 参考项目与核验链接

> 以下链接已于 2026-12-28 通过 HTTP 200 核验可达；引用的是设计思想/公开文档/源码目录，不涉及复制实现。

### AWS IAM

- IAM 概览：<https://docs.aws.amazon.com/IAM/latest/UserGuide/introduction.html>
- 策略评估逻辑（显式拒绝、条件、资源策略）：<https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_policies_evaluation-logic.html>
- IAM 角色（临时凭证/角色扮演）：<https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles.html>

### Kubernetes RBAC / 工作负载安全 / 审计 / 限流

- RBAC 文档：<https://kubernetes.io/docs/reference/access-authn-authz/rbac/>
- RBAC 授权器源码：<https://github.com/kubernetes/kubernetes/blob/master/plugin/pkg/auth/authorizer/rbac/rbac.go>
- RBAC 策略注册校验：<https://github.com/kubernetes/kubernetes/blob/master/pkg/registry/rbac/role/strategy.go>
- Pod Security Standards：<https://kubernetes.io/docs/concepts/security/pod-security-standards/>
- Kubernetes Audit：<https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/>
- API Priority and Fairness：<https://kubernetes.io/docs/concepts/cluster-administration/flow-control/>

### OPA Gatekeeper

- 文档首页：<https://open-policy-agent.github.io/gatekeeper/website/docs/>
- Constraint 使用示例：<https://open-policy-agent.github.io/gatekeeper/website/docs/howto/>
- Audit manager 源码：<https://github.com/open-policy-agent/gatekeeper/blob/master/pkg/audit/manager.go>

### Casbin

- 概览：<https://casbin.org/docs/overview>
- RBAC：<https://casbin.org/docs/rbac>
- 仓库：<https://github.com/casbin/casbin>
- RBAC 模型示例：<https://github.com/casbin/casbin/blob/master/examples/rbac_model.conf>

### HashiCorp Vault

- 策略概念：<https://developer.hashicorp.com/vault/docs/concepts/policies>
- 审计设备：<https://developer.hashicorp.com/vault/docs/audit>
- Database secrets engine：<https://developer.hashicorp.com/vault/docs/secrets/databases>
- 策略源码：<https://github.com/hashicorp/vault/blob/main/vault/policy.go>
- 仓库：<https://github.com/hashicorp/vault>

### 本仓库前序专项审计（可交叉参考）

- `docs/project-audit/GATEWAY_BENCHMARK_AND_IMPROVEMENT_2026-12-28.md`（推理网关路由/限流/预算与多租户链路）
- `docs/project-audit/SCHEDULER_BENCHMARK_AND_IMPROVEMENT_2026-12-28.md`（任务调度与队列）
- `docs/project-audit/IDE_BENCHMARK_AND_IMPROVEMENT_2026-12-28.md`（IDE 工作区/仓库归属与协作）
- `docs/project-audit/OBSERVABILITY_BENCHMARK_AND_IMPROVEMENT_2026-12-28.md`（审计日志/可观测性）

---

## 7. 附：主要证据索引

| 主题 | 文件:行号 |
|---|---|
| 权限目录（42 码） | `internal/auth/permissions.go:14-70` |
| 路由权限映射 | `internal/auth/route_permissions.go:13-128+` |
| 角色权限种子 | `migrations/041_rbac_permissions.sql:18-71` |
| JWT 签发/解析/中间件/dev 注入 | `internal/auth/auth.go:85-130,168-239` |
| 默认种子账号 | `migrations/012_user.sql:17-20`、`docs/troubleshooting.md:223` |
| 用户认证/注册/重置 | `internal/logic/userlogic.go:66-140,369-425` |
| 认证 handler/DevToken | `internal/handler/authhandler.go:24-165`、`internal/constants/constants.go:20-21` |
| 认证限流 | `internal/handler/authratelimit.go:24-105` |
| 项目逻辑与 owner 改写 | `internal/logic/projectlogic.go:40-176` |
| 归属检查工具（no-claims 放行） | `internal/logic/authz.go:17-56` |
| 导出越权 | `internal/logic/exportlogic.go:31-90,110-207`、`migrations/028_export_job.sql`、`internal/model/experiment.go:110-121` |
| 评测越权 | `internal/logic/governance_logic.go:339-483` |
| 模型/实验资产权限 | `internal/logic/modelversionlogic.go:30-146`、`internal/logic/experimentdatalogic.go:31`、`governance_logic.go:559-630` |
| 任务列表内存过滤/Cron | `internal/logic/tasklogic.go:242-268,359-450,501-528` |
| 训练/推理命名空间与资源 | `internal/logic/traininglogic.go:41-46,69-156`、`internal/logic/inferencelogic.go:87-152,311-312` |
| Pod 规格与资源解析 | `internal/k8s/job.go:239-295`、`internal/k8s/training_controller.go:309-360`、`internal/k8s/controller.go:45` |
| 审计表/中间件/IP/查询 | `migrations/009_audit.sql:4-16`、`internal/handler/routes.go:348-377,420-438`、`internal/store/task.go:1172-1193` |
| 全局限流 | `internal/ratelimit/ratelimit.go:16-64,110-124`、`internal/config/config.go:393`、`internal/handler/routes.go:231-251,336-341` |
| 推理网关认证/配额/scope | `internal/gateway/security.go:31-114`、`internal/gateway/quota/quota.go:61-181`、`internal/gateway/gateway.go:686-689,1360-1403`、`internal/ports/inference.go:16-69` |
| API Key 逻辑 | `internal/logic/governance_logic.go:56-294`、`internal/logic/batchinferencelogic.go:132-141` |
| 配置 fail-fast/默认值 | `internal/config/config.go:386-436,513-553`、`configs/config.yml:9,26,62-63,82` |
| Helm/Compose 默认值与 RBAC | `helm/values.yaml:24-60`、`helm/templates/secret.yaml`、`helm/templates/server-deployment.yaml:31-67`、`helm/templates/rbac.yaml:18-40`、`deployments/docker-compose.yml:11,58,80-81`、`deployments/docker-compose.prod.yml:112-129` |
| 前端令牌存储/dev 占位 | `web/src/shared/api/client.ts:3-24`、`web/src/stores/auth.ts:12-98` |
| Webhook SSRF 防护（正面） | `internal/webhook/webhook.go`、`webhook_test.go` |
| 现有归属/安全测试 | `internal/logic/ownership_access_test.go`、`internal/logic/security_logic_test.go`、`internal/auth/auth_test.go`、`internal/auth/rbac_test.go`、`internal/config/config_test.go`、`internal/handler/authratelimit_test.go` |