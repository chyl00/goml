# Mini ML Platform Web UI（`web/`）

Vue 3 + Vite + TypeScript + Ant Design Vue 4 + Pinia + Vue Router 构建的企业级后台控制台，构建产物由 Go 后端通过 `go:embed` 挂载在 `/web/` 前缀下（支持 SPA history 回退），也可独立部署到任意静态托管 / Nginx / 容器 / 云平台。

## 1. 设计语言与模板参考

本界面对齐主流开源企业级后台的布局、导航与权限模型，并遵循 Ant Design 设计规范中的 8px 栅格基准、侧边导航宽度公式（`200 + 8n`）、顶部导航高度（`64px`）与响应式断点策略：

- [Ant Design Pro（GitHub）](https://github.com/ant-design/ant-design-pro)：企业级中后台完整页面模板、登录/注册/结果页、403/404/500 异常页与权限菜单组织方式。
- [Vue Vben Admin（GitHub）](https://github.com/vbenjs/vue-vben-admin)：Vue 3 + Vite + TypeScript 中后台方案，参考其动态菜单、路由级权限、按钮级权限与多主题思路。
- [Ant Design 布局规范（Layout）](https://4x-ant-design.antgroup.com/components/layout-cn/) 与 [Ant Design 栅格规范（Grid）](https://ant.design/docs/spec/layout/)：栅格单位 8、侧边导航与顶部导航尺寸、导航选中态层级与响应式收缩策略。

在实现上坚持复用项目现有技术栈（Ant Design Vue 4 按需引入），不引入新的 UI 框架或状态库；滚动条、表格、表单错误提示、键盘焦点与 `prefers-reduced-motion` 均做了统一处理。

## 2. 目录结构

```text
web/
├── index.html                 # SPA 入口 HTML（标题、主题色、挂载点）
├── vite.config.ts             # base=/web/、AntDV 自动按需引入、/api 开发代理、Vitest 配置
├── tsconfig.json             # TypeScript 配置
├── package.json               # 依赖与 dev/build/test/lighthouse 脚本
├── embed.go                   # Go go:embed all:dist，挂载 dist 为 /web
├── e2e-ui/                    # Playwright UI 冒烟/响应式/无障碍用例与 Mock API fixtures
├── public/                    # 静态公共资源
├── dist/                      # npm run build 产物（已内嵌进 Go 二进制）
└── src/
    ├── main.ts / App.vue      # 应用启动、Pinia、Router、全局样式与 AntDV 主题配置
    ├── layouts/
    │   ├── AuthLayout.vue     # 登录/注册/找回/重置共用居中卡片布局
    │   ├── MainLayout.vue     # 全局布局：顶栏 + 侧栏（移动端抽屉）+ 面包屑 + 内容区
    │   ├── AppNav.vue         # 权限过滤后的导航菜单（核心分组 + 默认折叠的扩展模块；侧栏与抽屉复用）
    │   ├── NotificationBell.vue # 消息通知下拉（按 audit:view 权限降级、未读持久化）
    │   └── ...                # 顶栏用户菜单、移动端导航抽屉等
    ├── router/index.ts        # 由模块注册表生成业务路由、meta.permission 权限码、全局守卫（401/403 处理）
    ├── stores/auth.ts         # 登录态、roles/permissions、hasPermission/hasAnyPermission、fetchMe
    ├── styles/global.css      # 设计令牌（颜色/间距/圆角/阴影）、AntDV 覆盖、认证页与响应式样式
    ├── shared/
    │   ├── api/
    │   │   ├── client.ts      # envelope 解析、Bearer 注入、401 登出、20s/60s 超时、下载
    │   │   └── endpoints.ts   # 类型化 API 端点（apiGet/apiPost/apiPut/apiDel）
    │   ├── auth/permission.ts # 由模块注册表派生的 MENU、filterMenuByPermissions、firstAccessiblePath
    │   ├── modules/registry.ts # 模块注册表单一事实源：分组、core/extension 分层、路径、权限码
    │   ├── components/        # PageContainer、Breadcrumb、FormModal、MobileNavDrawer 等通用组件
    │   ├── composables/       # useAsyncData、useCrud、useAutoRefresh、useLogStream 等
    │   ├── constants/         # 状态字典、枚举颜色与文案
    │   ├── types/index.ts     # 领域模型（User/RoleDef/PermissionDef/MeInfo/...）
    │   └── utils/             # 错误提取、格式化、响应式、ID、markdown/code 处理
    └── views/
        ├── auth/              # LoginView、RegisterView、ForgotPasswordView、ResetPasswordView、403/404
        ├── admin/             # UsersView（分页/校验/角色分配）、RolesView（角色 CRUD/权限分配）
        └── *.vue              # 仪表盘、任务、训练、推理、网关、模型版本、实验数据、导出、
                               # 工作空间、仓库、IDE（内嵌 AI 助手）、项目、API Key、审计等页面
```

分层约束见 `src/shared/README.md`：`views/layouts/router/app → stores → shared/components → shared/composables → shared/api/auth/utils/constants → shared/types`；`shared` 不得反向导入 `views`、`layouts`、`stores`、`router`。

## 3. 依赖说明

运行依赖：

- `vue` ^3.5、`vue-router` ^4.5、`pinia` ^3.0：视图、history 路由与全局状态。
- `ant-design-vue` ^4.2：UI 组件库，由 `unplugin-vue-components` + `AntDesignVueResolver` 按需自动引入（`vite.config.ts`），无需手动注册全部组件。
- `@codemirror/*`、`codemirror`：在线 IDE 代码编辑器，单独拆为 `codemirror` chunk 并在 IDE 路由按需加载。
- `@ant-design/icons-vue`（由 AntDV 传递依赖）：菜单与操作图标按需导入。

开发/测试依赖：

- `vite` ^6.3、`@vitejs/plugin-vue`、`typescript` ~5.9、`vue-tsc`：开发服务器、单文件组件编译与类型检查。
- `vitest` ^3.1：单元测试（`src/**/*.test.ts`）。
- `@playwright/test`、`@axe-core/playwright`：E2E、响应式与无障碍扫描。

要求 Node.js ≥ 20（推荐 22/24 LTS）与 npm ≥ 10。

## 4. 开发与构建

```bash
cd web
npm ci                 # 按 package-lock.json 安装依赖
npm run dev            # http://localhost:5173/web/ ，/api 代理到 http://localhost:8080
npm test               # Vitest 单元测试（34 个测试文件 / 164 个用例）
npm run build          # vue-tsc -b 类型检查 + vite build 生成 dist/
npm run preview        # 本地预览 dist（端口 4173，前缀 /web/）
```

后端联调时先在仓库根启动 Go 服务（默认 `:8080`），前端开发服务器会把 `/api` 代理到 `http://localhost:8080`。`vite.config.ts` 中 `base: '/web/'` 必须与后端挂载前缀或反向代理路径保持一致，否则静态资源与路由跳转会 404。

端到端与无障碍用例（需要本机已安装 Playwright 浏览器，可用 `npx playwright install chromium` 安装）：

```bash
npx playwright test -c web/playwright.config.ts
npm run lighthouse     # 需先启动后端并监听 :8080
```

## 5. 身份认证与 RBAC

### 5.1 认证流程

- 登录页 `/web/login`：提交 `POST /api/v1/auth/login` 获取 JWT，写入 `localStorage.mcp_token`，随后调用 `GET /api/v1/auth/me` 加载用户名、角色与权限码。
- 注册页 `/web/register`：`POST /api/v1/auth/register`，成功后携带 `username` 回到登录页预填；新用户默认角色 `viewer`。
- 找回密码 `/web/forgot-password`：`POST /api/v1/auth/forgot-password`；开发模式返回重置 token 直接展示，生产模式返回统一“若账号存在已发送”结果态。
- 重置密码 `/web/reset-password?token=...`：`POST /api/v1/auth/reset-password`，前后端均校验两次密码一致与最小长度。
- 401 统一由 `client.ts` 清理 token 并跳转 `/web/login`（认证页内不重复跳转，避免刷新循环）；路由守卫在 `fetchMe` 失败时同样执行登出；登录回跳参数仅允许站内单斜杠路径，防止开放重定向。

### 5.2 权限模型

- 后端 `GET /api/v1/auth/me` 返回 `{ username, roles, permissions }`；`admin` 角色自动拥有全部权限，后端中间件同时按 `internal/auth/permissions.go` 的权限目录与 `internal/auth/route_permissions.go` 对每个路由做强制校验（fail-closed）。
- 前端 `stores/auth.ts` 提供 `hasPermission(key)` / `hasAnyPermission(keys)`：`admin` 直接放行，其余用户按接口返回的权限码精确判定（默认拒绝）；`hasRole` 保留兼容。
- `shared/modules/registry.ts` 是侧栏、路由与权限码的单一事实源：`shared/auth/permission.ts` 的 `MENU` 与 `router/index.ts` 的业务路由均由注册表派生；`AppNav.vue` 使用 `filterMenuByPermissions` 动态渲染菜单，核心分组常显，`extension` 模块收进默认折叠的「扩展模块」分组（访问扩展模块时自动展开）。`router/index.ts` 的 `meta.permission` 在全局守卫中拦截无权限路由并重定向 `/403`，已登录用户访问 `/dashboard` 无权限时自动跳到 `firstAccessiblePath`。
- 页面级按钮按权限控制：`UsersView` 的写操作需 `users:write`，`RolesView` 的角色/权限维护需 `roles:write`，通知铃铛需 `audit:view` 才会请求 `/audit` 并展示动账。
- 角色管理页数据来自 `GET /api/v1/permissions`（权限目录，按 `group` 分组，与侧栏分组一致）与 `GET /api/v1/roles`（含 `builtin`/`permissions`）；支持 `POST /api/v1/roles`、`PUT /api/v1/roles/:name`、`DELETE /api/v1/roles/:name`。`admin` 内置角色权限锁定仅可改描述；修改当前登录账号所属角色后前端刷新 `fetchMe` 或要求重新登录（后端会递增 `token_version`）。

### 5.3 权限码分组（与侧栏分组一致）

| 分组 | 权限码 |
| --- | --- |
| 开始 | `dashboard:view/write`、`quickstart:view` |
| 核心流程 | `datasets:view/write/admin`、`training:view/write`、`models:view/write/admin`、`inference:view/write/admin`、`apikeys:view/write/admin`、`gateway:view/write` |
| 开发环境 | `ide:view/write`、`ai:view/use` |
| 扩展模块 | `tasks:view/write/admin`、`pipelines:view/write`、`playground:view/use`、`experiments:view/write`、`exports:view/write`、`projects:view/write`、`workspaces:view`、`repos:view` |
| 系统管理 | `audit:view`、`users:view/write`、`roles:view/write`、`clusters:view/manage`、`clusters:nodes:view` |

## 6. 全局组件与交互规范

- 布局：`MainLayout.vue` 统一顶栏（页面标题、通知、主题/用户菜单）、侧栏/移动端抽屉导航、全局面包屑与主内容区 `<main id="main-content">`；`PageContainer.vue` 只负责加载骨架与内容留白，避免面包屑重复。
- 通用能力：`Breadcrumb.vue`（基于菜单与路由生成，超长截断）、`FormModal.vue`（视口自适应宽度、统一 ok/cancel 与 loading）、`MobileNavDrawer.vue`、表单校验（AntD `Form` rules，统一用户名/密码/邮箱/角色必选规则）、状态提示（`message` + 页面级 `a-alert` 含重试）、分页（`a-table` 分页器，支持切换页大小并重新请求）、`NotificationBell.vue`（未读角标、`localStorage.mcp_notif_seen_at` 持久化已读时间、无权限/403 降级、Esc 与点击外部关闭）。
- 视觉与响应式：`styles/global.css` 定义设计令牌与断点（≤1024px 侧栏折叠/栅格降列，≤768px 抽屉导航/单列/弹窗贴边/表格横向滚动），认证页统一 `.auth-heading` 标题区与 `.auth-links` 链接区；保留 `prefers-reduced-motion` 兼容。
- 请求层：`client.ts` 统一 `{code,message,data}` envelope；超时 20s（下载 60s）抛 `ApiError(-2, '请求超时，请稍后重试')`，网络错误抛 `ApiError(-1, ...)`，响应解析失败与 403 均有可读提示。

## 7. 部署指引

### 7.1 方式一：Go 后端内嵌托管（推荐，零额外组件）

`web/embed.go` 使用 `//go:embed all:dist`，`internal/bootstrap/bootstrap.go` 通过 `WithFileServer` 挂载 `/web` 并处理 SPA fallback（`/web` 重定向 `/web/`，根路径重定向 `/web/`）。

```bash
cd web && npm ci && npm run build
cd .. && go build -tags embed_web -o server ./services/server
./server   # 本地 all-in-one 访问 http://<host>:8080/web/；生产由 BFF 容器提供 http://<host>:8088/web/
```

> 注意：必须先执行 `npm run build` 生成最新 `web/dist` 再编译 Go 二进制；修改前端后未重新构建，内嵌资源仍是旧版本。

### 7.2 方式二：Nginx / 静态服务器 / CDN

将 `web/dist/` 下全部文件部署到站点 `/web/` 前缀目录，并配置 SPA 回退与 `/api` 反向代理：

```nginx
server {
    listen 80;
    server_name _;

    location /web/ {
        alias /usr/share/nginx/html/web/;
        index index.html;
        try_files $uri $uri/ /web/index.html;
    }
    location = /web { return 302 /web/; }

    location /api/ {
        proxy_pass http://backend:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
    location = / { return 302 /web/; }
}
```

云对象存储/CDN 场景同样保持 `/web/` 路径前缀，并将 404/无扩展名请求重写到 `/web/index.html`；如独立域名根路径部署，需同步修改 `vite.config.ts` 的 `base` 为 `/` 后重新构建。

### 7.3 方式三：容器化部署

参考多阶段 Dockerfile（将 `dist` 交给 Nginx 托管，并把 `/api` 代理到后端服务）：

```dockerfile
FROM node:24-alpine AS build
WORKDIR /app
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM nginx:1.27-alpine
COPY --from=build /app/dist /usr/share/nginx/html/web
COPY web/nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 80
```

`web/nginx.conf` 采用 7.2 的 server 配置（将 `proxy_pass` 指向编排网络内后端服务名，如 `http://backend:8080`）。容器探测建议使用 `GET /web/` 返回 200 作为健康检查；云平台（K8s/Serverless 容器）只需暴露 80 端口并保留 `/web/` 前缀即可。

### 7.4 部署检查清单

- `/web/` 可直接打开且刷新任意子路由（如 `/web/roles`、`/web/users`）不返回 404。
- 静态资源路径以 `/web/assets/` 开头，`index.html` 无缓存，带 hash 资源可长缓存。
- `/api/v1` 反向代理保留 `Authorization` 头且不走缓存；后端全部迁移（`bff -migrate=all`，当前 54 个）已执行。
- 首次登录后 `/api/v1/auth/me` 返回 `permissions`，菜单按角色动态展示；`viewer` 不展示写入按钮与系统管理入口，直接访问 `/web/roles` 应跳转 `/web/403`。
- 移动端（≤768px）抽屉导航、表格横向滚动与弹窗宽度正常。

## 8. 已知限制与后续建议

- 当前构建仍有 CodeMirror 及语言包形成的大 chunk（>700 kB）警告；该包仅在进入 IDE 路由时按需加载，不在首屏加载，后续可继续按语言包拆分。
- 认证 token 沿用现有后端契约保存在 `localStorage.mcp_token`；如需更高 XSS 防护，可在后端支持后迁移至 `HttpOnly` Cookie + CSRF 防护。
- 前端测试覆盖了权限菜单工具函数、请求层、格式化/响应式等单元测试；`web/e2e-ui/` 为当前 Playwright 测试套件，安装浏览器后运行 `npm run test:e2e`（默认使用本地 preview 与 Mock API，不需内网地址）。