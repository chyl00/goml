package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// 通用任务 Pod 规格：入口命令/参数/工作目录/环境变量/资源规格必须全部落到容器上，
// 且环境变量排序稳定、requests 与 limits 对齐（便于 K8s 调度）。
func TestPodSpecForGeneralTaskRuntime(t *testing.T) {
	spec := podSpecFor(
		"python:3.12-slim",
		[]string{"/bin/sh"},
		[]string{"-c", "echo hi"},
		"/app",
		map[string]string{"B": "two", "A": "one"},
		false,
		map[string]string{"cpu": "500m", "memory": "256Mi", "nvidia.com/gpu": "1"},
	)
	c := spec.Spec.Containers[0]
	if got, want := c.Image, "python:3.12-slim"; got != want {
		t.Fatalf("image=%q want %q", got, want)
	}
	if len(c.Command) != 1 || c.Command[0] != "/bin/sh" {
		t.Fatalf("entrypoint not mapped to container command: %v", c.Command)
	}
	if len(c.Args) != 2 || c.Args[0] != "-c" || c.Args[1] != "echo hi" {
		t.Fatalf("command not mapped to container args: %v", c.Args)
	}
	if c.WorkingDir != "/app" {
		t.Fatalf("workingDir=%q want /app", c.WorkingDir)
	}
	if len(c.Env) != 2 || c.Env[0].Name != "A" || c.Env[1].Name != "B" {
		t.Fatalf("env not sorted/mapped: %+v", c.Env)
	}
	for _, key := range []corev1.ResourceName{"cpu", "memory", "nvidia.com/gpu"} {
		req := c.Resources.Requests[key]
		lim := c.Resources.Limits[key]
		if req.Sign() == 0 || lim.Sign() == 0 {
			t.Fatalf("resource %s requests/limits missing: %+v", key, c.Resources)
		}
	}
	if spec.Spec.NodeSelector["nvidia.com/gpu"] != "true" {
		t.Fatalf("gpu node selector missing: %+v", spec.Spec.NodeSelector)
	}
}

func TestPodSpecForIgnoresInvalidResources(t *testing.T) {
	spec := podSpecFor("alpine:3.20", nil, []string{"echo", "hi"}, "", nil, false, map[string]string{
		"cpu": "not-a-quantity",
	})
	c := spec.Spec.Containers[0]
	if len(c.Resources.Limits) != 0 || len(c.Resources.Requests) != 0 {
		t.Fatalf("invalid resources should be ignored, got %+v", c.Resources)
	}
	if len(c.Command) != 0 || len(c.Args) != 2 {
		t.Fatalf("default entrypoint / args mismatch: command=%v args=%v", c.Command, c.Args)
	}
}
