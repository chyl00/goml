package auth

// RoutePermissions 路由 pattern → 所需权限码（任一命中即放行；"*" 表示仅需已登录）。
// key 与 handler.RoleTable 完全一致："METHOD /api/v1/path"，路径参数使用 go-zero 的 :id 语法。
//
// 约定：
//   - 只读接口映射到 <页面>:view；写接口映射到对应的管理权限；
//   - 跨页面复用的数据接口允许任一相关页面权限（如仪表盘需要任务/训练概览数据）；
//   - admin 角色在中间件内直接放行，不依赖本表；
//   - 新增业务路由必须同时登记 RoleTable、RoutePermissions 与 swagger.Catalog（由一致性测试保障）。
var RoutePermissions = map[string][]string{
	// ---- 任务（核心资源）----
	"POST /api/v1/tasks":            {"tasks:write"},
	"GET /api/v1/tasks":             {"tasks:view", "dashboard:view"},
	"GET /api/v1/tasks/:id":         {"tasks:view"},
	"POST /api/v1/tasks/:id/cancel": {"tasks:write"},
	"GET /api/v1/tasks/:id/logs":    {"tasks:view"},
	"GET /api/v1/stats":             {"dashboard:view"},
	"GET /api/v1/form-options":      {"*"},
	// ---- Cron 定时任务 ----
	"POST /api/v1/cron":       {"tasks:write"},
	"GET /api/v1/cron":        {"tasks:view"},
	"GET /api/v1/cron/:id":    {"tasks:view"},
	"DELETE /api/v1/cron/:id": {"tasks:admin"},
	// ---- 任务模板 ----
	"POST /api/v1/templates":        {"tasks:write"},
	"GET /api/v1/templates":         {"tasks:view"},
	"GET /api/v1/templates/:id":     {"tasks:view"},
	"DELETE /api/v1/templates/:id":  {"tasks:admin"},
	"GET /api/v1/templates/gallery": {"tasks:view"},
	// ---- 审计日志 ----
	"GET /api/v1/audit": {"audit:view"},
	// ---- DAG / 进度 ----
	"GET /api/v1/tasks/:id/dag":      {"tasks:view"},
	"GET /api/v1/tasks/:id/progress": {"tasks:view"},
	// ---- 多集群 ----
	"POST /api/v1/clusters":            {"clusters:manage"},
	"GET /api/v1/clusters":             {"clusters:view"},
	"DELETE /api/v1/clusters/:id":      {"clusters:manage"},
	"GET /api/v1/cluster/gpu-capacity": {"*"},
	"GET /api/v1/cluster/nodes":        {"clusters:nodes:view"},
	// ---- 训练作业 ----
	"POST /api/v1/training-jobs":            {"training:write"},
	"POST /api/v1/training-jobs/clone":      {"training:write"},
	"GET /api/v1/training-jobs":             {"training:view", "dashboard:view"},
	"GET /api/v1/training-jobs/:id":         {"training:view"},
	"POST /api/v1/training-jobs/:id/cancel": {"training:write"},
	"POST /api/v1/training-jobs/:id/retry":  {"training:write"},
	"GET /api/v1/training-jobs/:id/logs":    {"training:view"},
	"GET /api/v1/training/cost-estimate":    {"training:view"},
	// ---- MLflow 实验 / 模型注册 ----
	"GET /api/v1/experiments":                            {"experiments:view"},
	"GET /api/v1/experiments/:id/runs":                   {"experiments:view"},
	"GET /api/v1/experiments/:id/compare":                {"experiments:view"},
	"GET /api/v1/runs/:runId":                            {"experiments:view"},
	"POST /api/v1/models/register":                       {"models:write"},
	"GET /api/v1/models":                                 {"models:view"},
	"GET /api/v1/models/:name/versions":                  {"models:view"},
	"GET /api/v1/models/:name/versions/compare":          {"models:view"},
	"POST /api/v1/models/:name/versions/:version/stage":  {"models:admin"},
	"POST /api/v1/models/:name/versions/:version/deploy": {"models:write"},
	// ---- 训练流水线 ----
	"POST /api/v1/pipelines":           {"pipelines:write"},
	"GET /api/v1/pipelines":            {"pipelines:view"},
	"GET /api/v1/pipelines/:id":        {"pipelines:view"},
	"POST /api/v1/pipelines/:id/retry": {"pipelines:write"},
	// ---- 推理服务 ----
	"POST /api/v1/inference-services":              {"inference:write"},
	"GET /api/v1/inference-services":               {"inference:view"},
	"GET /api/v1/inference-services/:id":           {"inference:view"},
	"PUT /api/v1/inference-services/:id":           {"inference:write"},
	"DELETE /api/v1/inference-services/:id":        {"inference:admin"},
	"POST /api/v1/inference-services/:id/scale":    {"inference:write"},
	"POST /api/v1/inference-services/:id/release":  {"inference:write"},
	"POST /api/v1/inference-services/:id/rollback": {"inference:write"},
	"GET /api/v1/inference-services/:id/lineage":   {"inference:view"},
	"GET /api/v1/inference/stats":                  {"inference:view", "playground:view", "gateway:view"},
	"GET /api/v1/inference/requests":               {"inference:view"},
	// ---- 网关治理 ----
	"GET /api/v1/llm/providers":                  {"gateway:view", "inference:view", "playground:view"},
	"GET /api/v1/llm/models":                     {"gateway:view", "inference:view", "playground:view", "dashboard:view"},
	"GET /api/v1/inference/api-keys":             {"apikeys:view"},
	"POST /api/v1/inference/api-keys":            {"apikeys:write"},
	"DELETE /api/v1/inference/api-keys/:id":      {"apikeys:admin"},
	"POST /api/v1/inference/api-keys/:id/rotate": {"apikeys:write"},
	"GET /api/v1/inference/usage":                {"gateway:view"},
	"GET /api/v1/inference/usage/summary":        {"gateway:view"},
	"GET /api/v1/inference/canary/stats":         {"gateway:view"},
	"POST /api/v1/inference/evaluations":         {"gateway:write"},
	"GET /api/v1/inference/evaluations":          {"gateway:view"},
	"GET /api/v1/inference/evaluations/:id":      {"gateway:view"},
	"GET /api/v1/webhook-templates":              {"gateway:view"},
	"POST /api/v1/webhook-templates":             {"gateway:write"},
	// ---- 在线试用 / 快速上手 ----
	"POST /api/v1/inference/playground":        {"playground:use"},
	"POST /api/v1/inference/playground/stream": {"playground:use"},
	"GET /api/v1/quickstart":                   {"quickstart:view", "dashboard:view"},
	// ---- 自定义仪表盘 / 收藏 ----
	"POST /api/v1/dashboards":      {"dashboard:write"},
	"GET /api/v1/dashboards":       {"dashboard:view"},
	"POST /api/v1/favorites":       {"dashboard:write"},
	"GET /api/v1/favorites":        {"dashboard:view"},
	"DELETE /api/v1/favorites/:id": {"dashboard:write"},
	// ---- 多租户项目 ----
	"POST /api/v1/projects":                         {"projects:write"},
	"GET /api/v1/projects":                          {"projects:view"},
	"GET /api/v1/projects/:id":                      {"projects:view"},
	"PUT /api/v1/projects/:id":                      {"projects:write"},
	"DELETE /api/v1/projects/:id":                   {"projects:write"},
	"GET /api/v1/projects/:id/members":              {"projects:view"},
	"POST /api/v1/projects/:id/members":             {"projects:write"},
	"DELETE /api/v1/projects/:id/members/:username": {"projects:write"},
	// ---- 模型版本管理 ----
	"POST /api/v1/model-versions":                {"models:write"},
	"GET /api/v1/model-versions":                 {"models:view", "ide:view"},
	"GET /api/v1/model-versions/compare":         {"models:view"},
	"GET /api/v1/model-versions/ablation-groups": {"models:view"},
	"POST /api/v1/model-versions/:id/archive":    {"models:write"},
	"GET /api/v1/model-versions/:id":             {"models:view"},
	"DELETE /api/v1/model-versions/:id":          {"models:write"},
	// ---- 实验数据 ----
	"POST /api/v1/experiment-data":            {"experiments:write"},
	"GET /api/v1/experiment-data":             {"experiments:view"},
	"GET /api/v1/experiment-data/by-model":    {"experiments:view", "models:view"},
	"GET /api/v1/experiment-data/:id/lineage": {"experiments:view"},
	"GET /api/v1/experiment-data/:id":         {"experiments:view"},
	// ---- 导出任务 ----
	"POST /api/v1/exports":             {"exports:write", "models:write", "experiments:write"},
	"GET /api/v1/exports":              {"exports:view"},
	"GET /api/v1/exports/:id":          {"exports:view"},
	"GET /api/v1/exports/:id/download": {"exports:view"},
	// ---- 数据集管理 ----
	"POST /api/v1/datasets":    {"datasets:write"},
	"GET /api/v1/datasets":     {"datasets:view"},
	"GET /api/v1/datasets/:id": {"datasets:view"},
	// 数据集删除：datasets:write 仅允许创建者删除未绑定项目的私有数据集（logic 层二次校验归属与项目绑定）；
	// 管理员用 datasets:admin 可删除任意数据集及项目绑定数据集。
	"DELETE /api/v1/datasets/:id":                        {"datasets:write", "datasets:admin"},
	"POST /api/v1/datasets/:id/versions":                 {"datasets:write"},
	"GET /api/v1/datasets/:id/versions":                  {"datasets:view"},
	"GET /api/v1/datasets/:id/versions/:version":         {"datasets:view"},
	"GET /api/v1/datasets/:id/versions/:version/preview": {"datasets:view"},
	// ---- IDE：工作空间 / 仓库 / 文件 / 版本控制 / 实验运行 ----
	"POST /api/v1/workspaces":                              {"ide:write"},
	"GET /api/v1/workspaces":                               {"workspaces:view", "repos:view", "ide:view"},
	"GET /api/v1/workspaces/:id":                           {"workspaces:view", "repos:view", "ide:view"},
	"PUT /api/v1/workspaces/:id":                           {"ide:write"},
	"DELETE /api/v1/workspaces/:id":                        {"ide:write"},
	"POST /api/v1/workspaces/:id/repos":                    {"ide:write"},
	"GET /api/v1/workspaces/:id/repos":                     {"workspaces:view", "repos:view", "ide:view"},
	"GET /api/v1/repos/:id":                                {"repos:view", "ide:view"},
	"PUT /api/v1/repos/:id":                                {"ide:write"},
	"DELETE /api/v1/repos/:id":                             {"ide:write"},
	"PUT /api/v1/repos/:id/files/:path":                    {"ide:write"},
	"GET /api/v1/repos/:id/files/:path":                    {"repos:view", "ide:view"},
	"GET /api/v1/repos/:id/files":                          {"repos:view", "ide:view"},
	"DELETE /api/v1/repos/:id/files/:path":                 {"ide:write"},
	"GET /api/v1/repos/:id/file":                           {"repos:view", "ide:view"},
	"PUT /api/v1/repos/:id/file":                           {"ide:write"},
	"DELETE /api/v1/repos/:id/file":                        {"ide:write"},
	"POST /api/v1/repos/:id/fs/mkdir":                      {"ide:write"},
	"POST /api/v1/repos/:id/fs/move":                       {"ide:write"},
	"POST /api/v1/repos/:id/commits":                       {"ide:write"},
	"GET /api/v1/repos/:id/commits":                        {"repos:view", "ide:view"},
	"GET /api/v1/repos/:id/commits/:hash":                  {"repos:view", "ide:view"},
	"GET /api/v1/repos/:id/commits/:hash/diff":             {"repos:view", "ide:view"},
	"POST /api/v1/repos/:id/commits/:hash/rollback":        {"ide:write"},
	"POST /api/v1/repos/:id/experiment-runs":               {"ide:write"},
	"GET /api/v1/repos/:id/experiment-runs":                {"ide:view"},
	"GET /api/v1/repos/:id/experiment-runs/:runId":         {"ide:view"},
	"POST /api/v1/repos/:id/experiment-runs/:runId/cancel": {"ide:write"},
	// ---- AI 辅助 ----
	"POST /api/v1/ai/assist":                    {"ai:use"},
	"GET /api/v1/ai/assist/config":              {"ai:view", "ide:view"},
	"GET /api/v1/ai/conversations":              {"ai:view", "ide:view"},
	"GET /api/v1/ai/conversations/:id/messages": {"ai:view", "ide:view"},
	"PUT /api/v1/ai/conversations/:id":          {"ai:use", "ide:write"},
	"DELETE /api/v1/ai/conversations/:id":       {"ai:use", "ide:write"},
	"GET /api/v1/ai/providers":                  {"ai:view", "ide:view"},
	"POST /api/v1/ai/providers":                 {"ai:use", "ide:write"},
	"PUT /api/v1/ai/providers/:id":              {"ai:use", "ide:write"},
	"DELETE /api/v1/ai/providers/:id":           {"ai:use", "ide:write"},
	// ---- 鉴权扩展：当前用户 / 用户管理 / 角色与权限 ----
	"GET /api/v1/auth/me":         {"*"},
	"GET /api/v1/users":           {"users:view"},
	"POST /api/v1/users":          {"users:write"},
	"PUT /api/v1/users/:id":       {"users:write"},
	"DELETE /api/v1/users/:id":    {"users:write"},
	"PUT /api/v1/users/:id/roles": {"users:write"},
	"GET /api/v1/roles":           {"roles:view", "users:view"},
	"GET /api/v1/permissions":     {"roles:view", "roles:write"},
	"POST /api/v1/roles":          {"roles:write"},
	"PUT /api/v1/roles/:name":     {"roles:write"},
	"DELETE /api/v1/roles/:name":  {"roles:write"},
}

// RoutePermission 返回路由所需权限码列表（未登记返回 nil，由中间件 fail-closed）。
func RoutePermission(routeKey string) []string {
	return RoutePermissions[routeKey]
}
