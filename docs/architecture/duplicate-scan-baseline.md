# 重复代码扫描报告

## web（48 个源文件）

### 重复代码块
- 14 行: `web/src/views/TasksView.vue:23` ↔ `web/src/views/TrainingView.vue:31`
- 14 行: `web/src/views/auth/LoginView.vue:64` ↔ `web/src/views/auth/RegisterView.vue:74`
- 12 行: `web/src/views/auth/ForbiddenView.vue:14` ↔ `web/src/views/auth/NotFoundView.vue:11`
- 12 行: `web/src/views/auth/ForgotPasswordView.vue:68` ↔ `web/src/views/auth/LoginView.vue:66`
- 12 行: `web/src/views/auth/ForgotPasswordView.vue:68` ↔ `web/src/views/auth/RegisterView.vue:76`
- 9 行: `web/src/views/admin/RolesView.vue:112` ↔ `web/src/views/admin/UsersView.vue:143`
- 8 行: `web/src/views/DashboardView.vue:41` ↔ `web/src/views/QuickstartView.vue:18`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/ExperimentDataView.vue:79`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/ExportsView.vue:72`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/InferenceView.vue:89`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/ModelVersionsView.vue:83`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/ProjectsView.vue:78`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/ReposView.vue:95`
- 7 行: `web/src/views/ApiKeysView.vue:94` ↔ `web/src/views/WorkspacesView.vue:73`
- 7 行: `web/src/views/DashboardView.vue:48` ↔ `web/src/views/GatewayView.vue:50`
- 7 行: `web/src/views/DashboardView.vue:59` ↔ `web/src/views/TasksView.vue:97`
- 7 行: `web/src/views/ExperimentDataView.vue:40` ↔ `web/src/views/ModelVersionsView.vue:41`
- 7 行: `web/src/views/ExperimentDataView.vue:79` ↔ `web/src/views/ExportsView.vue:72`
- 7 行: `web/src/views/ExperimentDataView.vue:79` ↔ `web/src/views/InferenceView.vue:89`
- 7 行: `web/src/views/ExperimentDataView.vue:79` ↔ `web/src/views/ModelVersionsView.vue:83`
- 7 行: `web/src/views/ExperimentDataView.vue:79` ↔ `web/src/views/ProjectsView.vue:78`
- 7 行: `web/src/views/ExperimentDataView.vue:79` ↔ `web/src/views/ReposView.vue:95`
- 7 行: `web/src/views/ExperimentDataView.vue:79` ↔ `web/src/views/WorkspacesView.vue:73`
- 7 行: `web/src/views/ExportsView.vue:72` ↔ `web/src/views/InferenceView.vue:89`
- 7 行: `web/src/views/ExportsView.vue:72` ↔ `web/src/views/ModelVersionsView.vue:83`

### 高频模式计数
- 状态色映射定义 (phaseColor/statusColor): **6** 处（DashboardView.vue=1, ExportsView.vue=1, InferenceView.vue=1, PipelinesView.vue=1, TasksView.vue=1, TrainingView.vue=1）
- 独立 modalOpen 状态: **11** 处（useFormModal.ts=1, ApiKeysView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, ProjectsView.vue=1, ReposView.vue=1, TasksView.vue=1, TrainingView.vue=1）
- 重复 openModal/重置表单: **10** 处（ApiKeysView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, ProjectsView.vue=1, ReposView.vue=1, TasksView.vue=1, TrainingView.vue=1, WorkspacesView.vue=1）
- Object.assign 表单重置: **11** 处（TrainingView.vue=2, ApiKeysView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, ProjectsView.vue=1, ReposView.vue=1, TasksView.vue=1, WorkspacesView.vue=1）
- 模板刷新按钮 @click="reload": **9** 处（ApiKeysView.vue=1, AuditView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, PipelinesView.vue=1, ProjectsView.vue=1, WorkspacesView.vue=1）
- scoped .toolbar 样式: **15** 处（ListPage.vue=1, ApiKeysView.vue=1, AuditView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, PipelinesView.vue=1, ProjectsView.vue=1, ReposView.vue=1）
- 重复错误消息 fallback: **21** 处（IdeView.vue=4, UsersView.vue=3, useCrud.ts=2, PlaygroundView.vue=2, AiAssistView.vue=1, DashboardView.vue=1, GatewayView.vue=1, QuickstartView.vue=1, ReposView.vue=1, RolesView.vue=1）
- a-modal 弹窗: **16** 处（IdeView.vue=2, TasksView.vue=2, TrainingView.vue=2, UsersView.vue=2, ApiKeysView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, ProjectsView.vue=1）
- a-table row-key="id": **16** 处（DashboardView.vue=2, ApiKeysView.vue=1, AuditView.vue=1, ExperimentDataView.vue=1, ExportsView.vue=1, GatewayView.vue=1, InferenceView.vue=1, ModelVersionsView.vue=1, PipelinesView.vue=1, ProjectsView.vue=1）

## go（125 个源文件）

### 重复代码块
- 23 行: `internal/model/inference.go:118` ↔ `internal/types/types.go:598`
- 14 行: `internal/logic/inferencelogic.go:73` ↔ `internal/worker/worker.go:963`
- 14 行: `internal/model/inference.go:73` ↔ `internal/types/types.go:537`
- 11 行: `internal/handler/favoritehandler.go:1` ↔ `internal/handler/projecthandler.go:1`
- 11 行: `internal/handler/iderepositoryhandler.go:1` ↔ `internal/handler/ideworkspacehandler.go:1`
- 11 行: `internal/model/inference.go:34` ↔ `internal/types/types.go:467`
- 10 行: `internal/handler/experimentdatahandler.go:1` ↔ `internal/handler/exporthandler.go:1`
- 10 行: `internal/handler/experimentdatahandler.go:1` ↔ `internal/handler/modelversionhandler.go:1`
- 10 行: `internal/handler/exporthandler.go:1` ↔ `internal/handler/modelversionhandler.go:1`
- 10 行: `internal/logic/pipelinelogic.go:57` ↔ `internal/logic/traininglogic.go:77`
- 10 行: `internal/store/governance.go:3` ↔ `internal/store/inference.go:3`
- 10 行: `internal/store/governance.go:3` ↔ `internal/store/project.go:3`
- 10 行: `internal/store/governance.go:3` ↔ `internal/store/training.go:3`
- 10 行: `internal/store/inference.go:3` ↔ `internal/store/project.go:3`
- 10 行: `internal/store/inference.go:3` ↔ `internal/store/training.go:3`
- 10 行: `internal/store/inference.go:119` ↔ `internal/store/training.go:88`
- 10 行: `internal/store/project.go:3` ↔ `internal/store/training.go:3`
- 9 行: `internal/handler/authhandler.go:102` ↔ `internal/handler/userhandler.go:44`
- 9 行: `internal/handler/costestimatehandler.go:1` ↔ `internal/handler/pipelinehandler.go:2`
- 9 行: `internal/handler/costestimatehandler.go:1` ↔ `internal/handler/playgroundhandler.go:1`
- 9 行: `internal/handler/costestimatehandler.go:1` ↔ `internal/handler/quickstarthandler.go:1`
- 9 行: `internal/handler/costestimatehandler.go:1` ↔ `internal/handler/templategalleryhandler.go:1`
- 9 行: `internal/handler/costestimatehandler.go:1` ↔ `internal/handler/webhooktemplatehandler.go:1`
- 9 行: `internal/handler/favoritehandler.go:4` ↔ `internal/handler/traininghandler.go:8`
- 9 行: `internal/handler/pipelinehandler.go:2` ↔ `internal/handler/playgroundhandler.go:1`

### 高频模式计数
- 错误码写出 errcode.WriteError: **134** 处（taskhandler.go=37, authhandler.go=18, traininghandler.go=17, governancehandler.go=11, userhandler.go=10, errorx.go=7, inferencehandler.go=5, iderepositoryhandler.go=4, pipelinehandler.go=4, experimentdatahandler.go=3）
- WriteLogicError 调用: **86** 处（governancehandler.go=13, iderepositoryhandler.go=13, traininghandler.go=13, inferencehandler.go=6, projecthandler.go=5, experimentdatahandler.go=4, ideworkspacehandler.go=4, modelversionhandler.go=4, pipelinehandler.go=4, exporthandler.go=3）
- decodeJSONBody 调用: **10** 处（iderepositoryhandler.go=4, aiassisthandler.go=1, experimentdatahandler.go=1, exporthandler.go=1, ideworkspacehandler.go=1, jsonbody.go=1, modelversionhandler.go=1）
- NormalizeListLimit 调用: **28** 处（experiment.go=5, ide.go=4, project.go=4, governance.go=3, governance_logic.go=2, inference.go=2, task.go=2, pipelinelogic.go=1, tasklogic.go=1, traininglogic.go=1）
- inference CRD spec 转换: **5** 处（inferencelogic.go=2, worker.go=2, governance_logic.go=1）
