// Package routing 定义 BFF / 领域微服务的路由归属，是网关代理与各服务路由注册的唯一事实源。
package routing

import "strings"

const (
	RoleAll        = "all"
	RoleBFF        = "bff"
	RoleIdentity   = "identity"
	RoleTask       = "task"
	RoleTraining   = "training"
	RoleModelAsset = "modelasset"
	RoleInference  = "inference"
	RoleIDE        = "ide"
	RoleGovernance = "governance"
	RoleGateway    = "gateway"
	RoleWorker     = "worker"
)

// DomainRoles 是 7 个业务领域服务（gateway 是 inference 域的数据面角色，worker 是后台任务角色）。
var DomainRoles = []string{
	RoleIdentity, RoleTask, RoleTraining, RoleModelAsset, RoleInference, RoleIDE, RoleGovernance,
}

// RuntimeRoles 是全部可启动的运行角色。
var RuntimeRoles = append([]string{RoleAll, RoleBFF, RoleGateway, RoleWorker}, DomainRoles...)

// IsValidRole 判断角色是否合法。
func IsValidRole(role string) bool {
	for _, r := range RuntimeRoles {
		if r == role {
			return true
		}
	}
	return false
}

// RouteOwner 返回一条注册路由（支持 :param 占位符）所属的服务角色；未知路径返回空串。
func RouteOwner(method, path string) string {
	return ClassifyPath(path)
}

// OwnsRoute 判断 role 是否负责该路由；RoleAll 拥有全部路由。
func OwnsRoute(role, method, path string) bool {
	if role == RoleAll {
		return true
	}
	return ClassifyPath(path) == role
}

// ClassifyPath 按 URL 路径归类到负责该请求的服务角色。
// 注意：只使用稳定前缀，因此同时适用于路由模式（/tasks/:id）和真实请求路径（/tasks/abc）。
func ClassifyPath(rawPath string) string {
	path := rawPath
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if path == "" {
		return ""
	}
	if path == "/v1" || strings.HasPrefix(path, "/v1/") || path == "/v2" || strings.HasPrefix(path, "/v2/") {
		return RoleGateway
	}
	if !strings.HasPrefix(path, "/api/v1/") {
		return ""
	}
	rest := strings.TrimPrefix(path, "/api/v1/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return ""
	}
	parts := strings.Split(rest, "/")
	resource := parts[0]

	switch resource {
	case "auth", "users", "roles", "permissions":
		return RoleIdentity
	case "tasks", "cron", "templates", "clusters", "cluster", "stats", "form-options", "quickstart":
		return RoleTask
	case "training", "training-jobs", "pipelines":
		return RoleTraining
	case "workspaces", "repos", "ai":
		return RoleIDE
	case "audit", "dashboards", "favorites", "webhook-templates", "projects":
		return RoleGovernance
	case "experiments", "runs", "experiment-data", "exports", "datasets", "model-versions":
		return RoleModelAsset
	case "models":
		// 模型版本发布实例化推理服务，归 inference 控制面；其余模型/版本查询和注册归资产域。
		if len(parts) >= 2 && parts[len(parts)-1] == "deploy" {
			return RoleInference
		}
		return RoleModelAsset
	case "inference-services":
		return RoleInference
	case "inference":
		if len(parts) >= 2 && parts[1] == "evaluations" {
			return RoleGovernance
		}
		return RoleInference
	case "llm":
		return RoleInference
	}
	return ""
}
