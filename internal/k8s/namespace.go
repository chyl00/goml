package k8s

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	namespaceManagedByLabel = "app.kubernetes.io/managed-by"
	namespaceManagedByValue = "mini-compute-platform"
	namespaceProjectIDLabel = "mini-compute-platform/project-id"
)

// ErrNamespaceNotOwned 表示目标 namespace 不是由本平台为当前 project 创建/托管，
// 拒绝复用、覆盖 ResourceQuota 或级联删除（防止跨项目误删/配额篡改）。
var ErrNamespaceNotOwned = errors.New("namespace not owned by project")

// EnsureNamespace 确保 K8s namespace 存在且归属指定 projectID，并同步 ResourceQuota/LimitRange。
// 返回值 created 表示 namespace 是否为本次新建（调用方在后续落库失败时仅可回滚本次新建的 namespace）。
// ownership 规则：
//   - 不存在：创建并打上 managed-by=mini-compute-platform + project-id=<projectID> 标签；
//   - 已存在且 project-id 匹配：允许更新 ResourceQuota；
//   - 已存在为平台历史遗留 namespace（managed-by 正确但暂无 project-id）：补打 project-id 标签后接管；
//   - 已存在但非本平台托管或归属其它 project：返回 ErrNamespaceNotOwned，绝不覆盖。
func (c *Client) EnsureNamespace(ctx context.Context, name, projectID string, cpuQuota, gpuQuota int64) (bool, error) {
	name = strings.TrimSpace(name)
	projectID = strings.TrimSpace(projectID)
	if name == "" || projectID == "" {
		return false, fmt.Errorf("ensure namespace: name and projectID are required")
	}
	ns, err := c.clientset.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if err := c.claimNamespaceOwnership(ctx, ns, projectID); err != nil {
			return false, err
		}
		if err := c.ensureResourceQuota(ctx, name, cpuQuota, gpuQuota); err != nil {
			return false, err
		}
		return false, nil
	}
	if !apierrors.IsNotFound(err) {
		return false, fmt.Errorf("get namespace %s: %w", name, err)
	}

	ns = &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				namespaceManagedByLabel: namespaceManagedByValue,
				namespaceProjectIDLabel: projectID,
			},
		},
	}
	if _, err := c.clientset.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return false, fmt.Errorf("%w: namespace %q was created concurrently", ErrNamespaceNotOwned, name)
		}
		return false, fmt.Errorf("create namespace %s: %w", name, err)
	}
	if err := c.ensureResourceQuota(ctx, name, cpuQuota, gpuQuota); err != nil {
		return true, err
	}
	return true, nil
}

// claimNamespaceOwnership 校验既有 namespace 归属并在遗留场景补打 project-id 标签。
func (c *Client) claimNamespaceOwnership(ctx context.Context, ns *corev1.Namespace, projectID string) error {
	labels := ns.Labels
	managedBy := ""
	ownerID := ""
	if labels != nil {
		managedBy = strings.TrimSpace(labels[namespaceManagedByLabel])
		ownerID = strings.TrimSpace(labels[namespaceProjectIDLabel])
	}
	if managedBy != namespaceManagedByValue {
		return fmt.Errorf("%w: namespace %q is managed-by=%q, not %q", ErrNamespaceNotOwned, ns.Name, managedBy, namespaceManagedByValue)
	}
	if ownerID == projectID {
		return nil
	}
	if ownerID == "" {
		// 兼容历史版本创建的 namespace：仅当 managed-by 正确且 DB namespace 唯一约束保证无冲突时补标签接管。
		cp := ns.DeepCopy()
		if cp.Labels == nil {
			cp.Labels = map[string]string{}
		}
		cp.Labels[namespaceProjectIDLabel] = projectID
		if _, err := c.clientset.CoreV1().Namespaces().Update(ctx, cp, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("label namespace %s ownership: %w", ns.Name, err)
		}
		ns.Labels = cp.Labels
		return nil
	}
	return fmt.Errorf("%w: namespace %q belongs to project %q, not %q", ErrNamespaceNotOwned, ns.Name, ownerID, projectID)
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
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create resource quota %s: %w", rqName, err)
		}
		// 已存在则更新
		existing, getErr := c.clientset.CoreV1().ResourceQuotas(ns).Get(ctx, rqName, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("get resource quota %s: %w", rqName, getErr)
		}
		existing.Spec.Hard = hard
		if _, err = c.clientset.CoreV1().ResourceQuotas(ns).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update resource quota %s: %w", rqName, err)
		}
	}
	return nil
}

// DeleteNamespace 删除归属指定 projectID 的 K8s namespace（级联删除全部资源）。
// 归属标签不匹配时返回 ErrNamespaceNotOwned；namespace 不存在视为幂等成功。
func (c *Client) DeleteNamespace(ctx context.Context, name, projectID string) error {
	name = strings.TrimSpace(name)
	projectID = strings.TrimSpace(projectID)
	if name == "" || projectID == "" {
		return fmt.Errorf("delete namespace: name and projectID are required")
	}
	ns, err := c.clientset.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("get namespace %s: %w", name, err)
	}
	managedBy := ""
	ownerID := ""
	if ns.Labels != nil {
		managedBy = strings.TrimSpace(ns.Labels[namespaceManagedByLabel])
		ownerID = strings.TrimSpace(ns.Labels[namespaceProjectIDLabel])
	}
	if managedBy != namespaceManagedByValue || ownerID != projectID {
		return fmt.Errorf("%w: namespace %q is managed-by=%q project-id=%q, not project %q", ErrNamespaceNotOwned, name, managedBy, ownerID, projectID)
	}
	background := metav1.DeletePropagationBackground
	if err := c.clientset.CoreV1().Namespaces().Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &background}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete namespace %s: %w", name, err)
	}
	return nil
}
