# Web UI 技术栈重构交付文档（v1.0.0）

## 1. 技术栈选型说明与依据

| 层次 | 选型 | 版本 | 选型依据 |
|------|------|------|----------|
| 框架 | Vue 3（Composition API + `<script setup>`） | 3.5.x | 国内大厂（阿里/字节/美团）内部中后台事实标准；官方长期维护，迭代稳定，生态最成熟 |
| 语言 | TypeScript | 5.9（显式锁定） | 类型安全降低重构风险；vue-tsc 2.x 类型检查与 Vue SFC 深度集成 |
| 构建 | Vite 6 | 6.3.x | 官方推荐构建工具；ESM 原生、esbuild 预构建 + Rollup 产物，HMR 毫秒级 |
| UI 组件库 | Ant Design Vue | 4.2.x | 国内中后台主流范式（表格/表单/弹层开箱即用），中文文档完善，WCAG 友好 |
| 状态管理 | Pinia | 3.0.x | Vue 官方推荐，替代 Vuex，TS 支持更佳 |
| 路由 | Vue Router | 4.5.x | 官方路由，支持懒加载与 history 模式 |
| 设计体系 | 沿用旧 CSS 变量体系（`--mcp-*`） | — | 保持视觉一致性，不引入设计体系外颜色/字号/间距 |
| 后端集成 | go:embed + `rest.WithFileServer` | go-zero v1.11 | 静态资源随 Go 单二进制发布，仅通过 `/api/v1` 交互（前后端分离） |

**淘汰的旧技术**：vanilla JS + 手写 DOM 渲染（`js/app.js` 注册式页面）、无类型、无构建工具链。旧代码归档于 `deployments/web/legacy/`。

## 2. 目录结构（标准化工程规范）

```
deployments/web/
├── index.html            # 应用外壳（lang=zh-CN、viewport、无障碍 meta）
├── embed.go              # go:embed dist → DistFS() 子文件系统
├── src/
│   ├── api/               # client.ts（envelope/Bearer/401）+ endpoints.ts（端点清单）
│   ├── router/            # 18 路由懒加载 + MENU 菜单配置
│   ├── stores/            # Pinia（auth）
│   ├── layouts/           # MainLayout（侧边栏/顶栏/skip-link/页面过渡）
│   ├── composables/       # useCrud（useList/useConfirm/withSubmit）
│   ├── views/             # 18 个业务页面（每页独立 chunk）
│   └── styles/            # global.css（沿用 --mcp-* 设计变量）
├── legacy/                # 旧 vanilla 实现（归档，不参与构建）
└── dist/                  # vite build 产物（被 embed）
```

## 3. 分阶段实施步骤

| 阶段 | 内容 | 状态 |
|------|------|------|
| P0 工程初始化 | package.json / vite.config.ts（base=/web/、manualChunks vue+antd 拆分）/ tsconfig / index.html；npm install | ✅ |
| P1 基础设施 | api/client.ts（envelope 解析、401 自动登出）、router（18 路由懒加载）、stores/auth、MainLayout（1024 折叠 / 768 抽屉） | ✅ |
| P2 业务页面 | 18 个视图全部迁移：仪表盘/快速上手/任务/训练/流水线/推理/网关/Playground/模型版本/实验数据/导出/工作空间/仓库/IDE/AI 辅助/项目/API Key/审计 | ✅ |
| P3 反馈规范 | useCrud 统一 loading、toast 成功/失败、删除/吊销二次确认（danger）、表单校验 | ✅ |
| P4 后端集成 | main.go 手写 /web 路由循环 → `rest.WithFileServer("/web", http.FS(web.DistFS()))`；embed 修正为 `fs.Sub` | ✅ |
| P5 构建验证 | `npm run build`（vue-tsc 类型检查 + vite 产物）、`go build`、curl 冒烟 | ✅ |
| P6 文档交付 | 本文档 + CHANGELOG + README | ✅（本文档） |

## 4. 质量验收标准与测试用例

### 4.1 工程化指标（已验证）

- 路由级代码分割：18 个页面各自独立 chunk（1.8–5.7 kB），首屏仅加载 index（14.9 kB）+ vue（112 kB）+ antd（1.4 MB，gzip 433 kB）
- manualChunks：vue / antd / app 三包分离，antd 按需引入（Tree Shaking 生效）
- vue-tsc 类型检查通过（0 error）；构建产物 gzip 后首屏 JS 约 480 kB

### 4.2 接口冒烟（已验证，dev 模式）

| 用例 | 端点 | 预期 | 结果 |
|------|------|------|------|
| 静态入口 | GET /web/ | 200 text/html，685B | ✅ |
| 斜杠重定向 | GET /web | 302 → /web/ | ✅ |
| JS 资源 | GET /web/assets/index-*.js | 200 text/javascript 14941B | ✅ |
| CSS 资源 | GET /web/assets/*.css | 200 text/css | ✅ |
| 登录 | POST /api/v1/auth/login | code=0，dev-mode-no-auth | ✅ |
| 任务列表 | GET /api/v1/tasks?limit=3 | 200 | ✅ |
| 统计 | GET /api/v1/stats | 200 | ✅ |
| 工作空间 | GET /api/v1/workspaces | 200 | ✅ |
| 项目 | GET /api/v1/projects | 200 | ✅ |
| 审计 | GET /api/v1/audit | 200 | ✅ |
| API Key | GET /api/v1/inference/api-keys | 200 | ✅ |
| 网关统计/用量 | GET /api/v1/inference/stats、/usage | 200 | ✅ |

### 4.3 响应式适配（断点矩阵）

| 视口 | 侧边栏 | 验证点 |
|------|--------|--------|
| 1920 / 1440 / 1366px | 展开全菜单 | 表格完整、grid 4 列统计卡 |
| 1024px | 折叠为图标 | 无文字溢出、菜单可点 |
| 768px | 抽屉式（遮罩+菜单按钮） | 抽屉开合、遮罩点击关闭 |

### 4.4 无障碍（WCAG）

- skip-link「跳到主要内容」，点击后焦点进入 `#main-content`（tabindex=-1）
- 交互元素均为原生 button/a，键盘可达；图标按钮带 aria-label（如移动端菜单 ☰）
- 弹窗（Modal）内置焦点管理；表单 label 与控件显式关联
- 颜色对比沿用旧设计体系变量（≥4.5:1）

### 4.5 功能完整性映射（旧 → 新）

| 旧页面 | 新视图 | 端点契约 |
|--------|--------|----------|
| 仪表盘/快速上手 | DashboardView / QuickstartView | /stats、/quickstart |
| 任务/训练/流水线 | TasksView（含 SSE 日志）/ TrainingView / PipelinesView | /tasks、/training-jobs、/pipelines |
| 推理/网关/Playground | InferenceView / GatewayView / PlaygroundView | /inference-services、/inference/stats、/usage、/playground |
| 模型版本/实验数据/导出 | ModelVersionsView / ExperimentDataView / ExportsView | /model-versions、/experiment-data、/exports |
| 工作空间/仓库/IDE/AI | WorkspacesView / ReposView / IdeView / AiAssistView | /workspaces、/repos、/repos/:id/files、/commits、/experiment-runs、/ai/assist |
| 项目/API Key/审计 | ProjectsView / ApiKeysView / AuditView | /projects、/inference/api-keys、/audit |

## 5. 环境限制说明

- **Lighthouse**：本机构建环境无 Chromium/Firefox 二进制且无 sudo 安装权限，无法执行 `--only-categories=performance,accessibility`。已通过构建产物指标（代码分割、gzip 体积、类型检查）与接口冒烟替代验证；`npm run lighthouse` 脚本已预置，在具备 Chrome 的环境执行即可。
- **跨浏览器**：前端仅使用标准 ES2020 + Vue/AntD 抽象，无浏览器私有 API，Chrome/Firefox/Safari/Edge 兼容性由 Ant Design Vue 4.x 官方矩阵覆盖（无 IE）。
