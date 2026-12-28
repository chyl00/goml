# 公共模块变更记录

遵循文档 `SHARED_MODULE_GUIDELINES.md` 中的版本语义：新增能力为 MINOR，向后兼容缺陷修复为 PATCH，破坏性变更需 MAJOR + 迁移说明。

## 1.0.0 - 2026-12-27

初始版本（代码架构梳理与公共组件抽离第一批）：

- 前端目录收敛到 `web/src/shared/{api,auth,components,composables,constants,types,utils}`，页面/布局/路由/Store 保留在应用层。
- 新增 `shared/constants/status.ts`：统一状态色、终态判断；`StatusTag.vue` 复用。
- 新增 `shared/utils/error.ts`：统一错误消息提取；新增 `shared/utils/format.ts`：列表/JSON 单元格格式化。
- 重构 `shared/composables/useFormModal.ts` 为默认值工厂 + `open(patch)` + `submit`。
- 新增 `useAsyncData.ts`、`useLogStream.ts`；新增 `ListPage.vue` 页面骨架与 `FormModal.vue` 弹窗包装。
- 后端新增 `internal/mapping/inference.go`（推理 CRD Spec 映射）、`internal/logic/training_defaults.go`（训练/流水线默认值）、`internal/handler/errorx.go:writeUserCreateError`。
- 新增 `scripts/architecture/check_architecture.py`、`duplicate_scan.py` 与 `make arch-check` CI 门禁。