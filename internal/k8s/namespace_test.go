package k8s_test

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"base/internal/k8s"
	"base/internal/k8s/k8stest"
)

func TestEnsureNamespaceOwnershipAndQuota(t *testing.T) {
	ctx := context.Background()
	cluster := k8stest.NewCluster()
	c := cluster.Client()

	// 1) 新建 namespace：带 managed-by + project-id 标签与初始配额
	created, err := c.EnsureNamespace(ctx, "proj-a-ns", "proj-a", 2000, 1)
	if err != nil || !created {
		t.Fatalf("EnsureNamespace create: created=%v err=%v", created, err)
	}
	ns, ok := cluster.Namespace("proj-a-ns")
	if !ok {
		t.Fatal("created namespace not found")
	}
	if ns.Labels["app.kubernetes.io/managed-by"] != "mini-compute-platform" ||
		ns.Labels["mini-compute-platform/project-id"] != "proj-a" {
		t.Fatalf("unexpected namespace labels: %+v", ns.Labels)
	}
	rq, ok := cluster.ResourceQuota("proj-a-ns", "proj-a-ns-quota")
	if !ok {
		t.Fatal("quota not created")
	}
	if got := rq.Spec.Hard[corev1.ResourceCPU]; got.String() != "2" {
		t.Fatalf("initial cpu quota = %s, want 2", got.String())
	}

	// 2) 同 project 幂等更新配额
	created, err = c.EnsureNamespace(ctx, "proj-a-ns", "proj-a", 4000, 2)
	if err != nil || created {
		t.Fatalf("EnsureNamespace update: created=%v err=%v", created, err)
	}
	rq, _ = cluster.ResourceQuota("proj-a-ns", "proj-a-ns-quota")
	if got := rq.Spec.Hard[corev1.ResourceCPU]; got.String() != "4" {
		t.Fatalf("updated cpu quota = %s, want 4", got.String())
	}

	// 3) 其它项目尝试复用同一 namespace：拒绝且不覆盖配额
	created, err = c.EnsureNamespace(ctx, "proj-a-ns", "proj-b", 64000, 8)
	if created || !errors.Is(err, k8s.ErrNamespaceNotOwned) {
		t.Fatalf("foreign project EnsureNamespace: created=%v err=%v, want ErrNamespaceNotOwned", created, err)
	}
	rq, _ = cluster.ResourceQuota("proj-a-ns", "proj-a-ns-quota")
	if got := rq.Spec.Hard[corev1.ResourceCPU]; got.String() != "4" {
		t.Fatalf("foreign project overwrote quota: cpu=%s, want 4", got.String())
	}

	// 4) 非平台托管 namespace（无 managed-by 标签）：拒绝复用/删除
	external := k8stest.NewCluster(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "external-ns"}})
	extClient := external.Client()
	if created, err := extClient.EnsureNamespace(ctx, "external-ns", "proj-x", 1000, 0); created || !errors.Is(err, k8s.ErrNamespaceNotOwned) {
		t.Fatalf("external ns EnsureNamespace: created=%v err=%v, want ErrNamespaceNotOwned", created, err)
	}
	if err := extClient.DeleteNamespace(ctx, "external-ns", "proj-x"); !errors.Is(err, k8s.ErrNamespaceNotOwned) {
		t.Fatalf("external ns DeleteNamespace = %v, want ErrNamespaceNotOwned", err)
	}
	if _, ok := external.Namespace("external-ns"); !ok {
		t.Fatal("external namespace must not be deleted")
	}
	// 其它项目也不能删除 proj-a 的 namespace
	if err := c.DeleteNamespace(ctx, "proj-a-ns", "proj-b"); !errors.Is(err, k8s.ErrNamespaceNotOwned) {
		t.Fatalf("foreign DeleteNamespace = %v, want ErrNamespaceNotOwned", err)
	}
	if _, ok := cluster.Namespace("proj-a-ns"); !ok {
		t.Fatal("proj-a namespace must not be deleted by proj-b")
	}
}

func TestEnsureNamespaceAdoptsLegacyPlatformNamespace(t *testing.T) {
	ctx := context.Background()
	// 旧版本 EnsureNamespace 只打 managed-by 标签，没有 project-id
	cluster := k8stest.NewCluster(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "legacy-ns",
		Labels: map[string]string{
			"app.kubernetes.io/managed-by": "mini-compute-platform",
		},
	}})
	c := cluster.Client()

	created, err := c.EnsureNamespace(ctx, "legacy-ns", "proj-legacy", 1000, 1)
	if err != nil || created {
		t.Fatalf("adopt legacy namespace: created=%v err=%v", created, err)
	}
	ns, _ := cluster.Namespace("legacy-ns")
	if ns.Labels["mini-compute-platform/project-id"] != "proj-legacy" {
		t.Fatalf("legacy namespace not labeled with project-id: %+v", ns.Labels)
	}
	// 已接管的 namespace 不允许其它 project 使用
	if _, err := c.EnsureNamespace(ctx, "legacy-ns", "proj-other", 1000, 1); !errors.Is(err, k8s.ErrNamespaceNotOwned) {
		t.Fatalf("other project on adopted namespace = %v, want ErrNamespaceNotOwned", err)
	}
	// 归属 project 可删除，缺失 namespace 幂等成功
	if err := c.DeleteNamespace(ctx, "legacy-ns", "proj-legacy"); err != nil {
		t.Fatalf("delete legacy namespace: %v", err)
	}
	if err := c.DeleteNamespace(ctx, "legacy-ns", "proj-legacy"); err != nil {
		t.Fatalf("delete missing namespace should be idempotent: %v", err)
	}
}
