# 重复代码扫描报告

## web（54 个源文件）

### 重复代码块
- 未发现 >= 阈值的重复块

### 高频模式计数
- 状态色映射定义 (phaseColor/statusColor): **0** 处（）
- 独立 modalOpen 状态: **1** 处（useFormModal.ts=1）
- 重复 openModal/重置表单: **3** 处（ApiKeysView.vue=1, ReposView.vue=1, TrainingView.vue=1）
- Object.assign 表单重置: **0** 处（）
- 模板刷新按钮 @click="reload": **0** 处（）
- scoped .toolbar 样式: **1** 处（ListPage.vue=1）
- 重复错误消息 fallback: **2** 处（useCrud.ts=1, error.ts=1）
- a-modal 弹窗: **7** 处（IdeView.vue=2, UsersView.vue=2, FormModal.vue=1, TasksView.vue=1, TrainingView.vue=1）
- a-table row-key="id": **16** 处（DashboardView.vue=2, ApiKeysView.vue=1, AuditView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, GatewayView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, PipelinesView.vue=1, ProjectsView.vue=1）

## go（127 个源文件）

### 重复代码块
- 23 行: `internal/model/inference.go:118` ↔ `internal/types/types.go:598`

### 高频模式计数
- 错误码写出 errcode.WriteError: **131** 处（taskhandler.go=37, traininghandler.go=17, authhandler.go=15, governancehandler.go=11, errorx.go=10, userhandler.go=7, inferencehandler.go=5, iderepositoryhandler.go=4, pipelinehandler.go=4, experimentdatahandler.go=3）
- WriteLogicError 调用: **86** 处（governancehandler.go=13, iderepositoryhandler.go=13, traininghandler.go=13, inferencehandler.go=6, projecthandler.go=5, experimentdatahandler.go=4, ideworkspacehandler.go=4, modelversionhandler.go=4, pipelinehandler.go=4, exporthandler.go=3）
- decodeJSONBody 调用: **10** 处（iderepositoryhandler.go=4, aiassisthandler.go=1, experimentdatahandler.go=1, exporthandler.go=1, ideworkspacehandler.go=1, jsonbody.go=1, modelversionhandler.go=1）
- NormalizeListLimit 调用: **28** 处（experiment.go=5, ide.go=4, project.go=4, governance.go=3, governance_logic.go=2, inference.go=2, task.go=2, pipelinelogic.go=1, tasklogic.go=1, traininglogic.go=1）
- inference CRD spec 转换: **0** 处（）
