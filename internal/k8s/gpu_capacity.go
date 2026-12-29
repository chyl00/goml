package k8s

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GPUResource 是 Kubernetes 中 GPU 扩展资源的标准名称。
const GPUResource corev1.ResourceName = "nvidia.com/gpu"

// GPUCapacity 描述集群与目标训练命名空间的实时 GPU 容量。
type GPUCapacity struct {
	Namespace              string `json:"namespace"`
	TotalGPUs              int    `json:"totalGpus"`
	UsedGPUs               int    `json:"usedGpus"`
	AvailableGPUs          int    `json:"availableGpus"`
	NamespaceQuotaGPUs     int    `json:"namespaceQuotaGpus"`
	NamespaceUsedGPUs      int    `json:"namespaceUsedGpus"`
	NamespaceAvailableGPUs int    `json:"namespaceAvailableGpus"`
	MyRemainingGPUs        int    `json:"myRemainingGpus"`
	MaxGPUPerWorker        int    `json:"maxGpuPerWorker"`
}

// GPUCapacity 从 K8s Node allocatable 汇总总 GPU，扣除活跃 Pod 的 requests 得可用量，
// 并叠加目标命名空间 ResourceQuota 约束，得到当前提交者可用的 GPU 配额。
func (c *Client) GPUCapacity(ctx context.Context, namespace string) (*GPUCapacity, error) {
	if c == nil || c.clientset == nil {
		return nil, fmt.Errorf("kubernetes client is not configured")
	}
	if namespace == "" {
		namespace = "default"
	}
	nodes, err := c.clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	total := 0
	for i := range nodes.Items {
		if q, ok := nodes.Items[i].Status.Allocatable[GPUResource]; ok {
			total += int(q.Value())
		}
	}

	pods, err := c.clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	used, nsUsed := 0, 0
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !podActive(pod) {
			continue
		}
		req := podGPURequest(pod)
		used += req
		if pod.Namespace == namespace {
			nsUsed += req
		}
	}
	available := total - used
	if available < 0 {
		available = 0
	}

	quotaHard, quotaUsed, hasQuota := namespaceGPUQuota(ctx, c, namespace, nsUsed)
	nsAvailable := available
	if hasQuota {
		nsAvailable = quotaHard - quotaUsed
		if nsAvailable < 0 {
			nsAvailable = 0
		}
	}
	remaining := available
	if hasQuota && nsAvailable < remaining {
		remaining = nsAvailable
	}
	maxPerWorker := remaining
	if maxPerWorker > 8 {
		maxPerWorker = 8
	}
	return &GPUCapacity{
		Namespace:              namespace,
		TotalGPUs:              total,
		UsedGPUs:               used,
		AvailableGPUs:          available,
		NamespaceQuotaGPUs:     quotaHard,
		NamespaceUsedGPUs:      nsUsed,
		NamespaceAvailableGPUs: nsAvailable,
		MyRemainingGPUs:        remaining,
		MaxGPUPerWorker:        maxPerWorker,
	}, nil
}

func podActive(pod *corev1.Pod) bool {
	if pod == nil {
		return false
	}
	switch pod.Status.Phase {
	case corev1.PodSucceeded, corev1.PodFailed:
		return false
	default:
		return true
	}
}

func podGPURequest(pod *corev1.Pod) int {
	sum := 0
	for i := range pod.Spec.Containers {
		sum += containerGPURequest(&pod.Spec.Containers[i])
	}
	initMax := 0
	for i := range pod.Spec.InitContainers {
		if req := containerGPURequest(&pod.Spec.InitContainers[i]); req > initMax {
			initMax = req
		}
	}
	if initMax > sum {
		sum = initMax
	}
	return sum
}

func containerGPURequest(c *corev1.Container) int {
	if q, ok := c.Resources.Requests[GPUResource]; ok && q.Value() > 0 {
		return int(q.Value())
	}
	// Kubernetes 对扩展资源默认 limits=requests；仅填写 limits 时同样占用调度资源。
	if q, ok := c.Resources.Limits[GPUResource]; ok && q.Value() > 0 {
		return int(q.Value())
	}
	return 0
}

func namespaceGPUQuota(ctx context.Context, c *Client, namespace string, nsUsed int) (hard, used int, ok bool) {
	quotas, err := c.clientset.CoreV1().ResourceQuotas(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, 0, false
	}
	bestRemaining := -1
	for i := range quotas.Items {
		q := &quotas.Items[i]
		hardQ, exists := q.Status.Hard[GPUResource]
		if !exists || hardQ.Value() <= 0 {
			hardQ, exists = q.Spec.Hard[GPUResource]
			if !exists || hardQ.Value() <= 0 {
				continue
			}
		}
		usedVal := nsUsed
		if u, hasUsed := q.Status.Used[GPUResource]; hasUsed {
			usedVal = int(u.Value())
		}
		remaining := int(hardQ.Value()) - usedVal
		if remaining < 0 {
			remaining = 0
		}
		if bestRemaining < 0 || remaining < bestRemaining {
			bestRemaining = remaining
			hard = int(hardQ.Value())
			used = usedVal
			ok = true
		}
	}
	return hard, used, ok
}
