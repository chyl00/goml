package bootstrap

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"base/internal/auth"
)

// grpcMethodPermissions 是 gRPC 方法级 RBAC 表：full method -> 任一命中即放行的权限码。
// 未登记的 gRPC 方法默认拒绝（fail-closed），避免绕过 HTTP 入口的动态权限校验。
// 内部服务调用使用 x-internal-token 显式 Internal 主体，在 authorizeGRPC 中直接放行。
var grpcMethodPermissions = map[string][]string{
	// identity
	"/identity.v1.IdentityService/ValidateToken": {"*"},

	// governance
	"/governance.v1.GovernanceService/GetProject":    {"projects:view"},
	"/governance.v1.GovernanceService/ListProjects":  {"projects:view", "dashboard:view"},
	"/governance.v1.GovernanceService/GetQuickStart": {"quickstart:view", "dashboard:view"},

	// ide
	"/ide.v1.IdeService/GetWorkspace":   {"workspaces:view", "ide:view"},
	"/ide.v1.IdeService/ListWorkspaces": {"workspaces:view", "ide:view"},

	// inference control plane
	"/inference.v1.InferenceService/GetInferenceService":   {"inference:view"},
	"/inference.v1.InferenceService/ListInferenceServices": {"inference:view", "dashboard:view"},
	"/inference.v1.InferenceService/GetInferenceLineage":   {"inference:view"},

	// gateway data/governance plane
	"/inference.v1.GatewayService/Models":          {"inference:view", "gateway:view"},
	"/inference.v1.GatewayService/GetGatewayStats": {"gateway:view", "inference:view", "dashboard:view"},

	// modelasset
	"/modelasset.v1.ModelAssetService/RegisterModelFromRun":        {"models:write"},
	"/modelasset.v1.ModelAssetService/GetModelVersion":             {"models:view"},
	"/modelasset.v1.ModelAssetService/ListModelVersions":           {"models:view"},
	"/modelasset.v1.ModelAssetService/ListRegisteredModels":        {"models:view"},
	"/modelasset.v1.ModelAssetService/ListRegisteredModelVersions": {"models:view"},
	"/modelasset.v1.ModelAssetService/TransitionModelStage":        {"models:admin"},

	// task
	"/task.v1.TaskService/GetTask":       {"tasks:view"},
	"/task.v1.TaskService/ListTasks":     {"tasks:view", "dashboard:view"},
	"/task.v1.TaskService/CancelTask":    {"tasks:write"},
	"/task.v1.TaskService/GetTaskStats":  {"tasks:view", "dashboard:view"},
	"/task.v1.TaskService/ListClusters":  {"clusters:view"},
	"/task.v1.TaskService/CreateCluster": {"clusters:manage"},
	"/task.v1.TaskService/DeleteCluster": {"clusters:manage"},

	// training
	"/training.v1.TrainingService/GetTraining":    {"training:view"},
	"/training.v1.TrainingService/ListTrainings":  {"training:view", "dashboard:view"},
	"/training.v1.TrainingService/CancelTraining": {"training:write"},
	"/training.v1.TrainingService/RetryTraining":  {"training:write"},
}

func authorizeGRPC(ctx context.Context, authSvc *auth.Service, fullMethod string) error {
	claims := auth.FromContext(ctx)
	if claims == nil {
		return status.Error(codes.Unauthenticated, "missing grpc principal")
	}
	if claims.Internal {
		return nil
	}
	required := grpcMethodPermissions[fullMethod]
	if len(required) == 0 {
		return status.Error(codes.PermissionDenied, "grpc method not permitted")
	}
	for _, p := range required {
		if p == "*" {
			return nil
		}
	}
	if authSvc == nil {
		return status.Error(codes.PermissionDenied, "permission resolver unavailable")
	}
	perms, err := authSvc.ResolvePermissions(ctx, claims.Roles)
	if err != nil {
		return status.Error(codes.PermissionDenied, "permission lookup failed")
	}
	allowed := make(map[string]struct{}, len(perms))
	for _, p := range perms {
		allowed[p] = struct{}{}
	}
	for _, req := range required {
		if _, ok := allowed[req]; ok {
			return nil
		}
	}
	return status.Error(codes.PermissionDenied, "permission denied for grpc method")
}
