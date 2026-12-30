# Mini ML Platform 公共模块使用规范与架构治理流程

> 版本：v1.1（2026-12-29）
>
> 配套文档：[微服务拆分与数据归属方案](../microservice-split.md)、[web 前端说明](../../web/README.md)、[CHANGELOG](../../CHANGELOG.md)

## 1. 适用范围与核心原则

适用于 `web/src/`、`internal/`、`scripts/architecture/` 下的所有新增与修改代码。核心原则：

1. **单一职责**：一个公共模块只解决一类稳定问题；不把“页面专属流程”包装成公共模块。
2. **无业务强耦合**：`shared/` 不导入 `views/stores/layouts/router`，不读取全局单例或路由；业务组件放 `layouts/` 或 `views/`。
3. **可配置而非分叉复制**：通过 props、options、默认值工厂适配差异，禁止复制改一行形成第二份实现。
4. **先有消费方再抽象**：至少 2 处真实消费或存在明确状态机/协议要复用时才抽离；禁止为假想复用建抽象层。
5. **可验证**：公共模块必须可单测，修改后必须通过架构门禁与全套构建测试。

---

## 2. 公共模块边界判定

| 代码类型 | 放置位置 | 判定标准 | 禁止事项 |
|---|---|---|---|
| 纯函数工具 | `shared/utils/` | 无 Vue/DOM/路由依赖，输入输出确定 | 导入 api/client、stores、router |
| 常量/枚举映射 | `shared/constants/` | 跨页面共享的状态色、终态集合、枚举标签 | 在视图重复定义同一映射 |
| 全局共享类型 | `shared/types/` | API DTO、公共实体类型 | 依赖 stores/views |
| HTTP 客户端与接口契约 | `shared/api/` | 统一请求/错误模型/SSE 封装、接口路径与参数封装 | 封装页面业务状态、弹窗开关 |
| 权限判定与工具 | `shared/auth/` | 权限判定、`MENU` 派生与菜单过滤 | 直接操作 DOM 或页面状态；手写重复菜单树 |
| 模块注册表 | `shared/modules/` | 模块/分组元数据、`core`/`extension` 分层、路径与权限码单一事实源 | 依赖 `shared/api`、`stores`、`views` 等上层；在页面内硬编码模块清单 |
| 通用 Composable | `shared/composables/` | 可复用状态机与交互逻辑（列表/表单/异步/日志流） | 依赖特定页面文案或路由名 |
| 通用 UI 组件 | `shared/components/` | 展示/交互与具体业务解耦，通过 props/slots 配置 | 直接调用业务接口（通用容器除外） |
| 应用壳组件 | `layouts/` | 侧栏、顶栏、通知铃铛等壳层业务 | 放进 `shared/components` |
| 页面组件 | `views/` | 单页业务编排与页面专属状态 | 被其他 view 互相导入 |
| 全局状态 | `stores/` | 跨页面会话、全局配置 | 依赖 views/layouts/router |

**三振出局规则**：同一逻辑第一次写好；第二次出现时在 PR 中标注候选；第三次出现，或第二次出现但属于状态机/错误语义/默认值协议时，必须抽为公共模块并补测试。抽离前先在 `web/src/shared/README.md` 与目录中检索是否已有等价能力。

**后端对应位置**：

- 领域模型 ↔ 外部协议转换：`internal/mapping/`（纯函数 + 表驱动测试）。
- 跨业务复用的默认值/解析规则：`internal/logic/<topic>_defaults.go`（仅在 logic 包内复用，不向上依赖 handler）。
- handler 通用错误映射：`internal/handler/errorx.go`（保持响应 JSON 与错误码不变）。
- 通用基础设施工具：`internal/util/`；不要在 handler 内重复实现字符串/分页/JSON 解析逻辑。

---

## 3. 前端公共模块使用规范

### 3.1 导入规则

```ts
// 正确：别名 + 按层导入
import { statusColor, isTerminalPhase } from '@/shared/constants/status'
import { getErrorMessage } from '@/shared/utils/error'
import { useFormModal } from '@/shared/composables/useFormModal'
import type { Task } from '@/shared/types'

// 禁止：跨层相对路径、shared 反向依赖
import ListPage from '../../shared/components/ListPage.vue'
import { useAppStore } from '@/stores/app' // 若位于 shared 内则禁止
```

类型导入使用 `import type`；工具与 composable 使用具名导出；Vue SFC 使用 `<script setup lang="ts">`。

### 3.2 常用模块用法

**状态展示**：优先使用 `StatusTag`，需要自定义位置或纯文本着色时使用统一函数：

```vue
<StatusTag :phase="row.phase" />
<span :style="{ color: statusColor(row.phase) }">{{ row.phase }}</span>
```

禁止在页面里重新定义 `phaseColor` / `statusColor`；终态判断统一用 `isTerminalPhase()`，避免轮询/日志流各自维护终态列表。

**错误提示**：统一 `getErrorMessage(err, fallback)`，禁止在视图写 `err instanceof ApiError ? err.message : ...`：

```ts
try {
  await apiPost.save(payload)
} catch (err) {
  message.error(getErrorMessage(err, '保存失败'))
}
```

**表单弹窗**：默认值必须用工厂函数返回新对象；打开时通过 `open(patch)` 合并预填值，禁止 `Object.assign(form, ...)`：

```ts
const { form, modalOpen, submitting, open, close, submit } = useFormModal(
  () => ({ name: '', description: '' }),
  async (f) => { await apiPost.create(f) },
)

function openEdit(row?: Item) {
  open(row ? { name: row.name, description: row.description } : undefined)
}
```

规则：`form` 字段必须与默认值工厂返回结构一致；提交成功默认关闭弹窗，需要保留弹窗（如连续创建/展示结果）显式传 `{ closeOnSuccess: false }`；提交失败由 `useFormModal` 统一报错，不要把 `try/catch` 重复写进页面。

**列表页**：统一使用 `ListPage`，不要复制页面标题、工具栏、刷新/重试条与表格骨架：

```vue
<ListPage :data-source="rows" :loading="loading" :error="error" @retry="reload">
  <template #toolbar>
    <a-button type="primary" @click="openCreate">新建</a-button>
  </template>
  <a-table-column title="名称" data-index="name" />
</ListPage>
```

`ListPage` 必填 `dataSource`，可选 `loading`、`error`、`rowKey`（默认 `'id'`）、`pagination`（默认 `{ pageSize: 20 }`）；提供 `toolbar`、`before-table`、默认列插槽与 `extra` 四个插槽，错误重试触发 `retry` 事件。

列表加载优先 `useCrud`（自动处理分页、刷新、错误与通知）；非列表异步页面（Dashboard/网关/Quickstart 等）使用 `useAsyncData`，不要各自复制 `loading/error/reload` 三件套；需要静默刷新传 `{ notify: false }`。

**SSE 日志流**：使用 `useLogStream`（任务日志、训练日志统一入口）：

```ts
const {
  logs, loading, error,
  open: logsOpen,
  start, close, retry,
} = useLogStream()

function viewLogs(url: string) {
  // start 内部置 logsOpen=true、清理上次日志并建立新的 SSE 连接
  start(url)
}
```

页面只负责拼 URL 与控制弹窗显隐；`logsOpen` 绑定 `a-modal` 的 `v-model:open`，`@cancel="close"`，错误条重试按钮调用 `retry()`。连接关闭、重试、错误态、日志累积由 composable 管理。

**样式**：页面标题/工具栏/认证链接/错误页使用 `styles/global.css` 中的 `.page-title`、`.page-sub`、`.toolbar`、`.toolbar-spread`、`.auth-links`、`.auth-links-center`、`.error-page`；禁止在 scoped style 中再次定义同义样式。

**表单弹窗组件**：优先 `FormModal.vue` 包装通用表单弹窗；`IdeView`、`UsersView` 等尚未迁移的原生 `a-modal` 已列入路线图 P1，新增功能必须使用 `FormModal` 或 `useFormModal`。

**格式展示**：多值/JSON 单元格使用 `joinList`、`formatJsonCell`，不要重复写 `Array.isArray(v) ? v.join(', ') : ...` 与 `JSON.stringify` try/catch。

**模块注册与收敛**：新增或调整业务页面必须先在 `shared/modules/registry.ts` 注册模块元数据（分组、`core`/`extension`、路径、权限码），再在 `router/index.ts` 的 `MODULE_VIEW_LOADERS` 登记页面组件；禁止绕过注册表直接向 `router/index.ts` 或 `permission.ts` 追加硬编码菜单/路由。扩展能力默认归入 `extension`，收敛与晋升规则见 [docs/module-convergence.md](../module-convergence.md)。

### 3.3 前端禁止事项清单

- 在 `shared/` 中导入 `views`、`stores`、`layouts`、`router`。
- 未在 `shared/modules/registry.ts` 登记就直接新增菜单/路由或手写第二份 `MENU`。
- 新增第二个 `phaseColor/statusColor` 定义或 `const modalOpen = ref(false)` 而不复用 `useFormModal`。
- 在视图中复制 `openModal + Object.assign(form, ...)` 模板。
- 重复写 `@click="reload"` 刷新按钮与错误重试条，改为 `ListPage` 统一能力。
- 把调用业务 API 的壳层组件放进 `shared/components`（应放 `layouts/`）。
- 在公共模块硬编码页面路由名、业务标题或特定接口字段。

---

## 4. 后端公共模块使用规范

1. **模型到 K8s/外部协议转换**统一放 `internal/mapping/`，函数签名只接收领域模型、返回外部 Spec/指针，不访问数据库与全局变量；修改映射必须同时更新 `internal/mapping/*_test.go`。
2. **训练/流水线默认值**统一收敛在 `internal/logic/training_defaults.go`；新增默认字段遵循“显式输入优先 → 平台默认 → 返回错误”顺序，禁止在 handler 或 worker 内重新写默认字符串/超时常量。
3. **handler 错误写出**：普通业务错误使用 `errcode.WriteError` / `WriteLogicError`；同类多 handler 重复的错误映射抽到 `internal/handler/errorx.go` 并补单测；响应结构、HTTP 状态码与错误码不得变化。
4. **分页与列表参数**统一使用 `NormalizeListLimit`；后续 store 分页/过滤 helper 收敛后不得绕过 helper 直接拼 SQL 分页。
5. **依赖方向**：保持 `handler → logic → store/model/mapping/k8s`，不得在 `model`/`types`/`store`/`util` 中反向导入 `handler`、`logic`、`worker`。新增跨层依赖需先更新 `scripts/architecture/check_architecture.py` 白名单并登记理由。
6. **测试**：新增/修改公共映射、默认值、handler helper 必须在对应包补 `*_test.go`；`make test-unit` 已覆盖 mapping/handler/logic/k8s。

---

## 5. 公共模块迭代流程

```text
需求/重复信号 → 提案登记 → 边界评审 → 设计 API 与测试 → 实现 + 单测
→ 逐处迁移调用方 → 门禁与全量验证 → 更新 CHANGELOG/文档 → 观察与废弃清理
```

每个阶段要求：

| 阶段 | 动作 | 产出/门槛 |
|---|---|---|
| 1. 发起 | 说明重复位置（`duplicate_scan.py` 或代码审查链接）、消费方数量、现状问题 | 提案最少包含：问题、边界、API 草案、测试计划、迁移清单 |
| 2. 评审 | 确认归属层（utils/constants/api/composables/components/mapping/logic helper），检查是否已有等价模块 | 不满足“≥2 消费方或稳定状态机协议”不进入实现 |
| 3. 实现 | 单一职责、无业务单例依赖、默认值/配置显式化、补齐 `*.test.ts` / `*_test.go` | `vue-tsc` / `go test -race` 通过 |
| 4. 迁移 | 按调用方逐个替换，保留相同用户可见行为；破坏性变更保留 `@deprecated` 过渡期 | 每次提交只做一类迁移，便于回滚 |
| 5. 验收 | 运行 `make arch-check`、前端构建/单测、后端 build/vet/race/test | CI 全绿；重复扫描无新增超阈值块 |
| 6. 记录 | 更新 `CHANGELOG.md`；涉及分层/例外时同步更新本规范与脚本注释 | 文档与代码同步提交 |
| 7. 废弃 | 旧 API 零调用后删除；清理白名单例外与过时文档 | grep 全仓无引用 + 门禁通过 |

**破坏性变更**：先新增替代 API 并迁移调用方；旧 API 至少保留一个迭代周期并标注废弃原因/替代项；删除前全仓检索确认零引用，并在 CHANGELOG 标注 MAJOR 与迁移方法。公共模块禁止在同一 PR 中同时改默认行为与大规模迁移。

---

## 6. 代码复用审核机制

### 6.1 PR / 提交前检查清单

作者提交前逐项确认：

- [ ] 新逻辑是否先检索 `web/src/shared/` 与 `internal/{mapping,util,logic}`，不存在等价实现？
- [ ] 新增公共模块是否有明确消费方（≥2 处或有状态机/协议复用价值）？
- [ ] 是否满足职责与依赖边界（shared 不依赖应用层；后端不反向依赖）？
- [ ] 可配置项是否通过 props/options/默认值工厂暴露，而非复制分叉？
- [ ] 是否补齐单元测试，且测试覆盖错误/关闭/重试/空值等边界？
- [ ] 是否更新了 CHANGELOG / 架构文档 / 例外登记（如适用）？
- [ ] 本地已通过对应验证命令（见 6.2）？

### 6.2 自动化门禁

| 门禁 | 命令/位置 | 规则 |
|---|---|---|
| 分层依赖 | `python3 scripts/architecture/check_architecture.py --verbose` | 前端分层白名单矩阵（8 个 shared 层 + 应用层）+ 分层循环检测；Go 包依赖方向白名单 |
| 重复代码 | `python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2` | ≥14 行跨文件重复块超过 2 组失败（当前仅 `model↔types` DTO 边界 1 组） |
| 聚合入口 | `make arch-check` | 本地提交前/CI 执行上述两项 |
| 后端单测 | `make test-unit`（`go test -race ./internal/util/ ... ./internal/mapping/ ./internal/handler/ ./internal/logic/ ./internal/k8s/`） | 新公共包纳入单测集合 |
| CI | `.github/workflows/ci.yml` 的 `backend-lint` 与测试步骤 | 架构/重复门禁与新增包测试随 PR 执行 |
| 前端验证 | `cd web && vue-tsc -b && vitest run && vite build` | 类型、单测、构建全绿 |

### 6.3 评审角色与例外处理

- **公共模块改动**：需要模块维护者评审；涉及分层规则、公共 API 签名或默认行为变更时，需架构负责人（可由项目维护者兼任）确认并在 PR 描述中记录决策理由。
- **业务页面改动**：至少一名非作者评审（小团队可由维护者交叉复核），重点检查是否绕过公共模块重新造轮子。
- **例外登记**：确需突破依赖矩阵时，在 `check_architecture.py` 白名单旁注释“原因 / 维护人 / 退出条件”，并在 `CHANGELOG.md` 记录；例外不得无期限堆积，每季度复盘一次。
- **重复阈值调整**：修改 `--min-lines` / `--fail-above` 必须走架构评审并在 CHANGELOG 记录，禁止为通过 CI 临时放宽后不恢复。
- **复用度量**：每月运行一次 `duplicate_scan.py --area all --min-lines 6 --json`，跟踪重复块数量、模式计数与例外数量；新增共享模块数与被消费次数纳入架构健康度复盘。

### 6.4 定期清理

- 每季度检查 `shared/` 中零消费模块、已废弃 API、白名单例外与 `@deprecated` 标记。
- 连续两个迭代周期无消费方且非规划的公共模块，移回最近使用页面或删除。
- 重复扫描用于当次评审即可，不在 `docs/` 长期保留一次性扫描/审计报告；需要对比时在重构前后临时保存命令输出。

---

## 7. 快速命令卡

```bash
# 仓库根目录（WSL）
make arch-check
python3 scripts/architecture/check_architecture.py --verbose
python3 scripts/architecture/duplicate_scan.py --area all --min-lines 6 --json
python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2

# 后端
gofmt -l . && go build ./... && go vet ./internal/... && go test -race ./internal/... && go test ./tests/...

# 前端（Node 由 nvm 提供）
cd web && export PATH="$HOME/.nvm/versions/node/v24.18.1/bin:$PATH"
./node_modules/.bin/vue-tsc -b && ./node_modules/.bin/vitest run && ./node_modules/.bin/vite build
```