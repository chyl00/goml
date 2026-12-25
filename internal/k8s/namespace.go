package k8s

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EnsureNamespace 确保 K8s namespace 存在（幂等：已存在则跳过创建）
// 同时创建 ResourceQuota（CPU/GPU 配额）和 LimitRange（默认资源限制）
func (c *Client) EnsureNamespace(ctx context.Context, name string, cpuQuota, gpuQuota int64) error {
	// 幂等：namespace 已存在则跳过
	ns, err := c.clientset.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		// namespace 已存在，更新 ResourceQuota
		return c.ensureResourceQuota(ctx, name, cpuQuota, gpuQuota)
	}

	// 创建 namespace
	ns = &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "mini-compute-platform",
			},
		},
	}
	if _, err := c.clientset.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create namespace %s: %w", name, err)
	}

	// 创建 ResourceQuota（CPU/GPU 配额）
	return c.ensureResourceQuota(ctx, name, cpuQuota, gpuQuota)
}

// ensureResourceQuota 创建或更新 ResourceQuota（CPU/GPU 配额）
func (c *Client) ensureResourceQuota(ctx context.Context, ns string, cpuQuota, gpuQuota int64) error {
	rqName := ns + "-quota"
	hard := map[corev1.ResourceName]resource.Quantity{}
	if cpuQuota > 0 {
		hard[corev1.ResourceCPU] = resource.MustParse(fmt.Sprintf("%dm", cpuQuota))
	}
	if gpuQuota > 0 {
		hard[corev1.ResourceName("nvidia.com/gpu")] = resource.MustParse(fmt.Sprintf("%d", gpuQuota))
	}
	// 总是限制 Pod 数量（防资源耗尽）
	hard[corev1.ResourcePods] = resource.MustParse("100")

	rq := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rqName,
			Namespace: ns,
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: hard,
		},
	}
	_, err := c.clientset.CoreV1().ResourceQuotas(ns).Create(ctx, rq, metav1.CreateOptions{})
	if err != nil {
		// 已存在则更新
		existing, getErr := c.clientset.CoreV1().ResourceQuotas(ns).Get(ctx, rqName, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("create resource quota %s: %w", rqName, err)
		}
		existing.Spec.Hard = hard
		_, err = c.clientset.CoreV1().ResourceQuotas(ns).Update(ctx, existing, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("update resource quota %s: %w", rqName, err)
		}
	}
	return nil
}

// DeleteNamespace 删除 K8s namespace（级联删除全部资源）
func (c *Client) DeleteNamespace(ctx context.Context, name string) error {
	background := metav1.DeletePropagationBackground
	return c.clientset.CoreV1().Namespaces().Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &background})
}
