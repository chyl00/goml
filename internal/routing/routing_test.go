package routing

import "testing"

func TestClassifyPathCoreRoutes(t *testing.T) {
	cases := map[string]string{
		"/api/v1/auth/login":                     RoleIdentity,
		"/api/v1/users":                          RoleIdentity,
		"/api/v1/tasks/:id/logs":                 RoleTask,
		"/api/v1/form-options":                   RoleTask,
		"/api/v1/cluster/gpu-capacity":           RoleTask,
		"/api/v1/training-jobs/:id/cancel":       RoleTraining,
		"/api/v1/pipelines/:id/retry":            RoleTraining,
		"/api/v1/models/register":                RoleModelAsset,
		"/api/v1/datasets/:id/versions":          RoleModelAsset,
		"/api/v1/models/qwen/versions/v1/deploy": RoleInference,
		"/api/v1/inference-services/:id/scale":   RoleInference,
		"/api/v1/inference/playground/stream":    RoleInference,
		"/api/v1/inference/evaluations":          RoleGovernance,
		"/api/v1/inference/evaluations/:id":      RoleGovernance,
		"/api/v1/repos/:id/files":                RoleIDE,
		"/api/v1/ai/providers":                   RoleIDE,
		"/api/v1/projects/:id/members":           RoleGovernance,
		"/api/v1/audit":                          RoleGovernance,
		"/v1/chat/completions":                   RoleGateway,
		"/v2/models/qwen/infer":                  RoleGateway,
		"/unknown":                               "",
	}
	for path, want := range cases {
		if got := ClassifyPath(path); got != want {
			t.Errorf("ClassifyPath(%q) = %q, want %q", path, got, want)
		}
	}
}
