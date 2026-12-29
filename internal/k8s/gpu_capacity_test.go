package k8s_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"base/internal/k8s"
	"base/internal/k8s/k8stest"
)

func testGPUNode(name string, gpus int64) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{
				k8s.GPUResource: *resource.NewQuantity(gpus, resource.DecimalSI),
			},
		},
	}
}

func testGPUPod(namespace, name string, phase corev1.PodPhase, requests ...int64) *corev1.Pod {
	containers := make([]corev1.Container, 0, len(requests))
	for _, n := range requests {
		containers = append(containers, corev1.Container{
			Name: "c",
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					k8s.GPUResource: *resource.NewQuantity(n, resource.DecimalSI),
				},
			},
		})
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       corev1.PodSpec{Containers: containers},
		Status:     corev1.PodStatus{Phase: phase},
	}
}

func TestGPUCapacityAggregatesNodesAndActivePods(t *testing.T) {
	cluster := k8stest.NewCluster()
	cluster.SeedNode(testGPUNode("gpu-1", 4))
	cluster.SeedNode(testGPUNode("gpu-2", 4))
	cluster.SeedPod(testGPUPod("ml-training", "running-a", corev1.PodRunning, 1, 1))
	cluster.SeedPod(testGPUPod("ml-training", "pending-a", corev1.PodPending, 2))
	cluster.SeedPod(testGPUPod("other", "running-b", corev1.PodRunning, 2))
	podWithInit := testGPUPod("other", "init-heavy", corev1.PodRunning, 1)
	podWithInit.Spec.InitContainers = []corev1.Container{{
		Name: "init",
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{k8s.GPUResource: *resource.NewQuantity(3, resource.DecimalSI)},
		},
	}}
	cluster.SeedPod(podWithInit)
	cluster.SeedPod(testGPUPod("ml-training", "done", corev1.PodSucceeded, 4))
	cluster.SeedPod(testGPUPod("ml-training", "failed", corev1.PodFailed, 3))

	got, err := cluster.Client().GPUCapacity(context.Background(), "ml-training")
	if err != nil {
		t.Fatalf("GPUCapacity error: %v", err)
	}
	// total=8; used=2+2+2+3(init max)=9 -> available=0; nsUsed=4
	if got.TotalGPUs != 8 || got.UsedGPUs != 9 || got.AvailableGPUs != 0 {
		t.Fatalf("cluster capacity = %+v", got)
	}
	if got.Namespace != "ml-training" || got.NamespaceUsedGPUs != 4 {
		t.Fatalf("namespace fields = %+v", got)
	}
	if got.NamespaceQuotaGPUs != 0 || got.MyRemainingGPUs != 0 || got.MaxGPUPerWorker != 0 {
		t.Fatalf("unexpected quota fallback = %+v", got)
	}
}

func TestGPUCapacityWithLimitOnlyAndResourceQuota(t *testing.T) {
	cluster := k8stest.NewCluster()
	cluster.SeedNode(testGPUNode("gpu-1", 4))
	cluster.SeedPod(testGPUPod("ml-training", "running-a", corev1.PodRunning, 2))
	limitOnly := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml-training", Name: "limit-only"},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "c",
			Resources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{k8s.GPUResource: *resource.NewQuantity(2, resource.DecimalSI)},
			},
		}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	cluster.SeedPod(limitOnly)
	cluster.SeedPod(testGPUPod("other", "running-b", corev1.PodRunning, 1))
	// 通过 ResourceQuota 预置：直接构造一个自定义 fake 集群较繁琐，这里用 SeedQuota 辅助
	cluster.SeedResourceQuota(&corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml-training", Name: "gpu-quota"},
		Status: corev1.ResourceQuotaStatus{
			Hard: corev1.ResourceList{k8s.GPUResource: *resource.NewQuantity(6, resource.DecimalSI)},
			Used: corev1.ResourceList{k8s.GPUResource: *resource.NewQuantity(3, resource.DecimalSI)},
		},
	})
	got, err := cluster.Client().GPUCapacity(context.Background(), "ml-training")
	if err != nil {
		t.Fatalf("GPUCapacity error: %v", err)
	}
	// total=4; used=5 -> cluster avail 0; quota avail=6-3=3
	if got.TotalGPUs != 4 || got.UsedGPUs != 5 || got.AvailableGPUs != 0 {
		t.Fatalf("cluster capacity = %+v", got)
	}
	if got.NamespaceQuotaGPUs != 6 || got.NamespaceUsedGPUs != 4 || got.NamespaceAvailableGPUs != 3 {
		t.Fatalf("quota capacity = %+v", got)
	}
	if got.MyRemainingGPUs != 0 || got.MaxGPUPerWorker != 0 {
		t.Fatalf("my remaining should be bounded by cluster available = %+v", got)
	}
}

func TestGPUCapacityQuotaAndClusterMin(t *testing.T) {
	cluster := k8stest.NewCluster()
	cluster.SeedNode(testGPUNode("n1", 8))
	cluster.SeedPod(testGPUPod("ns", "p1", corev1.PodRunning, 1))
	cluster.SeedResourceQuota(&corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "quota"},
		Status: corev1.ResourceQuotaStatus{
			Hard: corev1.ResourceList{k8s.GPUResource: *resource.NewQuantity(3, resource.DecimalSI)},
			Used: corev1.ResourceList{k8s.GPUResource: *resource.NewQuantity(1, resource.DecimalSI)},
		},
	})
	got, err := cluster.Client().GPUCapacity(context.Background(), "ns")
	if err != nil {
		t.Fatalf("GPUCapacity error: %v", err)
	}
	// total=8, used=1 -> avail=7; quota avail=3-1=2 -> remaining=2
	if got.AvailableGPUs != 7 || got.NamespaceQuotaGPUs != 3 || got.NamespaceAvailableGPUs != 2 {
		t.Fatalf("capacity = %+v", got)
	}
	if got.MyRemainingGPUs != 2 || got.MaxGPUPerWorker != 2 {
		t.Fatalf("remaining should min(cluster, quota)=2: %+v", got)
	}
}

func TestGPUCapacityNilClient(t *testing.T) {
	var c *k8s.Client
	if _, err := c.GPUCapacity(context.Background(), "default"); err == nil {
		t.Fatal("expected error for nil client")
	}
}
