# 功能收敛与模块扩展指南

> 背景：平台已具备数据、训练、模型、推理、开发、治理等 20+ 模块，继续横向加功能会稀释主路径。
> 目标：**不删除既有能力与接口**，把主框架收敛到清晰的核心闭环；其余能力统一收入可折叠的「扩展模块」；后续新模块按统一注册表接入，默认不打扰主流程。

## 1. 分层原则

| 层级 | 侧栏分组 | 定位 | 变更规则 |
|---|---|---|---|
| `core` | 开始 / 核心流程 / 开发环境 / 系统管理 | 主框架闭环与运行必需能力 | 仅保留支撑「数据集 → 训练作业 → 模型版本 → 推理服务 → API 调用」的页面与必要管理页；新增前必须证明属于核心闭环 |
| `extension` | 扩展模块（默认折叠） | 增强能力与历史功能 | 保留页面、路由、后端 API 与权限码；不抢占主导航；可按需展开使用 |

收敛后的核心流程（侧栏始终可见）：

- 开始：工作台、快速上手
- 核心流程：数据集 → 训练作业 → 模型版本 → 推理服务 → API Key → 调用与用量
- 开发环境：代码编辑（含 AI 助手）
- 系统管理：用户管理、节点与算力、角色权限、审计日志

扩展模块（收入侧栏底部默认折叠的「扩展模块」分组，当前路由命中时自动展开）：

- 实验数据、模型评测、体验中心、模型广场
- 训练流水线、通用任务、导出中心、项目管理、工作空间、代码仓库

说明：`/model-market/:id` 是模型广场详情页，不是独立菜单模块；`/ai-assist` 继续重定向到 `/ide`。后端路由、权限码、数据库迁移与 OpenAPI 均保持不变。

## 2. 单一事实源：前端模块注册表

模块元数据统一维护在 `web/src/shared/modules/registry.ts`：

| 字段 | 说明 |
|---|---|
| `id` / `path` | 模块唯一标识，同时作为路由 path、菜单 key 与 `name`（当前约定 `id === path`） |
| `title` / `label` | 浏览器标题与侧栏显示名（收敛后保持一致，如 `tasks` → 通用任务） |
| `icon` | Ant Design Vue 图标组件名，需在 `AppNav.vue` 的 `ICON_MAP` 中有映射 |
| `permission` | 访问所需权限码；必须存在于后端 `PermissionCatalog` 或为已登记权限 |
| `group` / `tier` | 所属分组与 `core`/`extension` 分层，模块 tier 必须与分组 tier 一致 |
| `order` / `description` | 组内排序与菜单/说明文案 |

派生关系：

- `web/src/shared/auth/permission.ts`：`MENU` 由 `MODULE_GROUPS` + `MODULES` 生成，菜单过滤、面包屑、首屏路由不再单独维护菜单树。
- `web/src/router/index.ts`：`MODULE_VIEW_LOADERS` 由 `Record<ModuleId, ...>` 约束，注册表新增模块必须登记对应页面组件，路由自动生成；详情页与重定向路由单独保留。
- `web/src/layouts/AppNav.vue`：按分组的 `tier` 区分核心分组与扩展分组，扩展分组默认折叠，点击可展开，访问扩展模块深链时自动展开；侧栏折叠模式下隐藏扩展分组，只保留核心图标。
- `internal/auth/permissions.go`：`PermissionCatalog` 的 `Group` 与侧栏分组名保持一致（`开始`、`核心流程`、`开发环境`、`扩展模块`、`系统管理`），由 `internal/auth/rbac_test.go` 回归校验。

## 3. 新增一个模块

默认按扩展模块接入，验证后再评估是否提升为核心流程。

1. **登记元数据**：在 `web/src/shared/modules/registry.ts` 增加 `ModuleDef`，`group: 'extensions'`、`tier: 'extension'`，设置唯一 `id`/`path`、标题、权限码、图标与说明。
2. **登记页面**：在 `web/src/router/index.ts` 的 `MODULE_VIEW_LOADERS` 中增加对应懒加载组件（`Record<ModuleId, ...>` 会在缺漏时编译报错）。
3. **登记图标**：如使用新图标，在 `web/src/layouts/AppNav.vue` 的 `ICON_MAP` 中映射。
4. **权限与后端路由**（仅在新增 API/权限时）：
   - 新权限码登记到 `internal/auth/permissions.go` 的 `PermissionCatalog`，`Group` 与上方分组名一致；
   - 服务路由登记到 `internal/handler/business_routes.go`，并同步 `internal/handler/routes.go` 的 `RoleTable`、`internal/auth/route_permissions.go` 的 `RoutePermissions`；
   - 同步 `internal/swagger/catalog.go` 与 `docs/openapi.yaml`（`go run ./cmd/openapi-gen`）；
   - 如需持久化，新增 `migrations/NNN_*.sql`。
5. **补测试与验证**：
   - `web/src/shared/modules/registry.test.ts` 校验唯一性、权限、分层；
   - 如涉及权限/菜单结构，同步 `web/src/shared/auth/permission.test.ts`；
   - 运行前端 `vue-tsc -b`、`vitest run`、`vite build`，以及与后端改动对应的 Go 检查/测试和架构门禁 `python3 scripts/architecture/check_architecture.py`。

## 4. 演进规则

- **默认 `extension`**：新能力先进入扩展模块分组，不直接进核心流程，避免导航再次膨胀。
- **晋升 `core` 的条件**：属于北极星闭环的必要步骤，或被多个核心页面强依赖；晋升时同步调整侧栏分组、权限目录分组、工作台入口与文档。
- **不删除保留能力**：下线功能优先沿「核心 → 扩展 → 标记 deprecated」渐进降级，保留路由/API 兼容周期，不直接断崖删除。
- **扩展分组单一入口**：当前侧栏渲染一个扩展分组；若未来需要多个扩展分组，应扩展 `AppNav.vue` 对 `tier === 'extension'` 分组的遍历，而不是重新硬编码菜单。
- **页面与文档同步**：新增或调整模块后同步更新本文件、`docs/architecture/SHARED_MODULE_GUIDELINES.md` 与 `CHANGELOG.md`。
