package auth

// PermissionDef 描述一个可分配的权限码（RBAC 的最小授权单元）。
// Key 形如 "<资源>:<动作>"，Group 用于角色权限管理页的分组展示。
type PermissionDef struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Group       string `json:"group"`
	Description string `json:"description,omitempty"`
}

// PermissionCatalog 是系统全部可分配权限的单一事实来源。
// 路由权限表（RoutePermissions）只能引用本目录中的 key；"*" 为保留通配符（仅表示已登录即可访问）。
var PermissionCatalog = []PermissionDef{
	// 分组名与前端侧边栏（web/src/shared/auth/permission.ts）保持一致，避免管理员配置角色时“菜单分组 vs 权限分组”对不上。
	// ---- 工作台 ----
	{Key: "dashboard:view", Label: "仪表盘查看", Group: "工作台", Description: "查看平台统计、最近任务与仪表盘"},
	{Key: "dashboard:write", Label: "仪表盘与收藏管理", Group: "工作台", Description: "创建自定义仪表盘、添加/删除收藏"},
	{Key: "quickstart:view", Label: "快速上手查看", Group: "工作台", Description: "查看新手引导步骤"},

	// ---- 模型中心 ----
	{Key: "playground:view", Label: "在线试用查看", Group: "模型中心", Description: "进入在线试用页面并查看模型状态"},
	{Key: "playground:use", Label: "在线试用调用", Group: "模型中心", Description: "调用在线试用接口发送测试请求"},
	{Key: "models:view", Label: "模型版本查看", Group: "模型中心", Description: "查看模型、模型版本、对比与消融分组"},
	{Key: "models:write", Label: "模型版本管理", Group: "模型中心", Description: "创建/归档模型版本、注册与部署模型"},
	{Key: "models:admin", Label: "模型阶段流转", Group: "模型中心", Description: "变更模型版本生命周期阶段"},

	// ---- 训练与推理 ----
	{Key: "tasks:view", Label: "任务查看", Group: "训练与推理", Description: "查询任务列表、详情、日志、DAG 与进度"},
	{Key: "tasks:write", Label: "任务提交与管理", Group: "训练与推理", Description: "提交/取消任务，创建定时任务与任务模板"},
	{Key: "tasks:admin", Label: "定时任务与模板删除", Group: "训练与推理", Description: "删除 Cron 定时任务与任务模板"},
	{Key: "training:view", Label: "训练作业查看", Group: "训练与推理", Description: "查看训练作业、日志与成本预估"},
	{Key: "training:write", Label: "训练作业管理", Group: "训练与推理", Description: "提交、克隆、取消、重试训练作业"},
	{Key: "pipelines:view", Label: "流水线查看", Group: "训练与推理", Description: "查看训练流水线列表与详情"},
	{Key: "pipelines:write", Label: "流水线管理", Group: "训练与推理", Description: "提交流水线、重试失败流水线"},
	{Key: "inference:view", Label: "推理服务查看", Group: "训练与推理", Description: "查看推理服务、统计、请求记录与血缘"},
	{Key: "inference:write", Label: "推理服务管理", Group: "训练与推理", Description: "创建/更新/扩缩容/发布/回滚推理服务"},
	{Key: "inference:admin", Label: "推理服务删除", Group: "训练与推理", Description: "删除推理服务"},

	// ---- 数据与资产 ----
	{Key: "experiments:view", Label: "实验数据查看", Group: "数据与资产", Description: "查看 MLflow 实验、运行与实验数据血缘"},
	{Key: "experiments:write", Label: "实验数据写入", Group: "数据与资产", Description: "创建实验数据记录"},
	{Key: "exports:view", Label: "导出任务查看", Group: "数据与资产", Description: "查看导出任务与下载导出包"},
	{Key: "exports:write", Label: "导出任务创建", Group: "数据与资产", Description: "创建导出任务"},
	{Key: "datasets:view", Label: "数据集查看", Group: "数据与资产", Description: "查看数据集、版本快照与样本预览"},
	{Key: "datasets:write", Label: "数据集管理", Group: "数据与资产", Description: "注册数据集、上传数据版本、删除本人未绑定项目的私有数据集"},
	{Key: "datasets:admin", Label: "数据集删除", Group: "数据与资产", Description: "删除任意数据集及其对象存储内容（含项目绑定数据集）"},
	{Key: "projects:view", Label: "项目查看", Group: "数据与资产", Description: "查看多租户项目列表与详情"},
	{Key: "projects:write", Label: "项目管理", Group: "数据与资产", Description: "创建、更新、删除项目"},

	// ---- 开发工具 ----
	{Key: "workspaces:view", Label: "工作空间查看", Group: "开发工具", Description: "查看工作空间列表与详情"},
	{Key: "repos:view", Label: "代码仓库查看", Group: "开发工具", Description: "查看仓库、文件树与提交历史"},
	{Key: "ide:view", Label: "代码编辑查看", Group: "开发工具", Description: "进入代码编辑器读取文件与实验运行"},
	{Key: "ide:write", Label: "在线 IDE 写入", Group: "开发工具", Description: "创建/修改/删除工作空间、仓库、文件、提交与实验运行"},
	{Key: "ai:view", Label: "AI 辅助查看", Group: "开发工具", Description: "查看 AI 辅助配置与页面"},
	{Key: "ai:use", Label: "AI 辅助调用", Group: "开发工具", Description: "调用 AI 代码辅助接口"},

	// ---- 访问治理 ----
	{Key: "apikeys:view", Label: "API Key 查看", Group: "访问治理", Description: "查看推理 API Key 列表"},
	{Key: "apikeys:write", Label: "API Key 创建", Group: "访问治理", Description: "创建推理 API Key"},
	{Key: "apikeys:admin", Label: "API Key 吊销", Group: "访问治理", Description: "吊销推理 API Key"},
	{Key: "gateway:view", Label: "网关用量查看", Group: "访问治理", Description: "查看 LLM 供应商、网关用量、金丝雀与评测"},
	{Key: "gateway:write", Label: "网关评测与治理", Group: "访问治理", Description: "创建推理评测、Webhook 模板等网关治理资源"},
	{Key: "audit:view", Label: "审计日志查看", Group: "访问治理", Description: "查看审计日志与通知来源"},

	// ---- 系统管理 ----
	{Key: "users:view", Label: "用户查看", Group: "系统管理", Description: "查看用户列表"},
	{Key: "users:write", Label: "用户与角色分配", Group: "系统管理", Description: "创建用户、分配用户角色"},
	{Key: "roles:view", Label: "角色查看", Group: "系统管理", Description: "查看角色列表与权限配置"},
	{Key: "roles:write", Label: "角色与权限管理", Group: "系统管理", Description: "创建/编辑/删除角色并分配权限"},
	{Key: "clusters:view", Label: "集群查看", Group: "系统管理", Description: "查看已注册 K8s 集群"},
	{Key: "clusters:manage", Label: "集群管理", Group: "系统管理", Description: "注册/注销 K8s 集群"},
	{Key: "clusters:nodes:view", Label: "算力节点查看", Group: "系统管理", Description: "查看算力节点及各 GPU 算力卡实时状态"},
}

// permissionIndex 权限码索引：用于合法性校验与 O(1) 查询。
var permissionIndex = func() map[string]PermissionDef {
	idx := make(map[string]PermissionDef, len(PermissionCatalog))
	for _, p := range PermissionCatalog {
		idx[p.Key] = p
	}
	return idx
}()

// ValidPermission 判断权限码是否在目录中（不含保留通配符 "*"）。
func ValidPermission(key string) bool {
	_, ok := permissionIndex[key]
	return ok
}

// AllPermissionKeys 返回目录中全部权限码（按目录顺序复制，调用方修改不影响全局）。
func AllPermissionKeys() []string {
	out := make([]string, 0, len(PermissionCatalog))
	for _, p := range PermissionCatalog {
		out = append(out, p.Key)
	}
	return out
}
