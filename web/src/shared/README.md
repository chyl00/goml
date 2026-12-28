# web/src/shared 公共层速查

> 完整设计、迁移路线图与治理流程见仓库 `docs/architecture/ARCHITECTURE_REFACTORING_PLAN.md` 与 `docs/architecture/SHARED_MODULE_GUIDELINES.md`。

## 分层

- `api/`：HTTP 客户端与接口契约（`client.ts`、`endpoints.ts`）
- `auth/`：权限模型与菜单配置（`permission.ts`）
- `components/`：无业务状态耦合的通用组件（`ListPage`、`FormModal`、`StatusTag`、`StatCards`、`PageContainer`、`Breadcrumb`）
- `composables/`：列表 CRUD、自动刷新、表单弹窗、异步加载、SSE 日志流
- `constants/`：状态色与终态映射（`status.ts`）
- `types/`：跨模块共享的 TypeScript 类型
- `utils/`：纯函数工具（`error.ts`、`format.ts`、`id.ts`、`json.ts`）

## 硬约束

- 依赖只能由上层流向下层：`views/layouts/router/app → stores → shared/components → shared/composables → shared/api/auth/utils/constants → shared/types`。
- `shared` 不得导入 `views`、`layouts`、`stores`、`router`。
- 业务专属组件（如通知铃铛）放 `layouts/`；页面专属状态放 `views/`。
- 新增重复逻辑前先查本目录；同一逻辑出现第 3 处，或涉及状态机/默认值/错误语义时抽为公共模块并补 `*.test.ts`。
- 修改公共模块后运行：`make arch-check`；前端 `vue-tsc -b`、`vitest run`、`vite build`。