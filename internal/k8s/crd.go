package k8s // k8s 层：Task CRD 的下发/删除/列表操作（dynamic client 操作 CRD）

import (
	"context" // 请求上下文：透传取消信号和超时到 K8s API Server
	"fmt"     // 错误包装：fmt.Errorf("...: %w", err) 保留错误链
	"strings" // 名称清洗：判断 "not found" 错误 + 清洗 CRD 名

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1" // K8s 元数据：GetOptions/CreateOptions/ListOptions
	"k8s.io/apimachinery/pkg/runtime/schema"      // GroupVersionResource：CRD 寻址三元组
)

// TaskCRDGroupVersion 是 Task CRD 的 GroupVersion（API 寻址：compute.io/v1alpha1）
// GroupVersion = Group + Version，对应 URL 路径 /apis/compute.io/v1alpha1
var TaskCRDGroupVersion = schema.GroupVersion{
	Group:   "compute.io", // API 组：隔离不同项目的 CRD（避免命名冲突）
	Version: "v1alpha1",   // API 版本：演进用（alpha → beta → GA）
}

// TaskCRDResource 是 Task CRD 的 dynamic resource 引用
// GroupVersionResource = Group + Version + Resource(plural)
// 对应 URL 路径 /apis/compute.io/v1alpha1/tasks
var TaskCRDResource = TaskCRDGroupVersion.WithResource("tasks")

// SubmitCRD 幂等下发 Task CRD：CRD 已存在则直接返回（不下发重复任务）。
// 参数：
//
//	ctx        → 请求上下文（取消/超时透传）
//	namespace  → 目标命名空间（如 "default"）
//	taskID     → 平台任务 id（PG task.id，用于 label 关联）
//	spec       → 任务规格（镜像/命令/超时等）
//
// 返回：
//
//	(string, error) → CRD 名（task-<sanitized id>）或错误
//
// 【为什么用 dynamic client】CRD 不在 typed clientset 中（typed 只有内置资源），
// dynamic client 按 GroupVersion 操作任意 CRD，只认 unstructured。
func (c *Client) SubmitCRD(ctx context.Context, namespace string, taskID string, spec *TaskSpec) (string, error) {
	crdName := crdNameFor(taskID) // task-demo-1 → task-demo-1（DNS-1123 清洗）

	// 幂等：CRD 已存在直接返回（并发下两个请求同时创建，冲突方走这里）
	if exists, err := c.crdExists(ctx, namespace, crdName); err != nil {
		return "", fmt.Errorf("check crd %s: %w", crdName, err)
	} else if exists {
		return crdName, nil
	}

	// 构造 Task CRD 对象（typed Go 结构体）
	task := &Task{
		TypeMeta: metav1.TypeMeta{
			APIVersion: TaskCRDGroupVersion.String(), // "compute.io/v1alpha1"
			Kind:       "Task",                       // 资源类型名
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      crdName,   // CRD 名（DNS-1123 合法）
			Namespace: namespace, // 命名空间
			Labels: map[string]string{
				"app":       "compute-task", // 平台标记（ListCRDs 据此过滤）
				labelTaskID: taskID,         // 关联 PG task.id（反查用）
			},
		},
		Spec: *spec, // 用户声明的期望状态
		Status: TaskStatus{
			Phase: "Pending", // 初始状态：等待 Controller 调和
		},
	}

	// typed → unstructured（K8s API 只认 unstructured，即 map[string]any）
	unstructuredObj, err := runtimeToUnstructured(task)
	if err != nil {
		return "", fmt.Errorf("convert to unstructured: %w", err)
	}
	// dynamic client 创建 CRD（POST /apis/compute.io/v1alpha1/tasks）
	result, err := c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Create(ctx, unstructuredObj, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("create crd %s: %w", crdName, err)
	}
	return result.GetName(), nil
}

// crdExists 判断 Task CRD 是否已存在（幂等下发的快速路径）
// 参数：ctx/namespace/name → 寻址参数
// 返回：(bool, error) → 是否存在 / 错误
func (c *Client) crdExists(ctx context.Context, namespace string, name string) (bool, error) {
	_, err := c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return true, nil // 存在
	}
	if strings.Contains(err.Error(), "not found") {
		return false, nil // NotFound → 不存在（不是真故障）
	}
	return false, err // 其他错误才是真故障
}

// ListCRDs 列出本命名空间所有 Task CRD（Controller 调和数据源）
// 参数：ctx/namespace → 寻址参数
// 返回：([]Task, error) → Task 数组或错误
func (c *Client) ListCRDs(ctx context.Context, namespace string) ([]Task, error) {
	// LabelSelector "app=compute-task" 只列平台下发的 CRD（排除用户手动创建的）
	list, err := c.dynamic.Resource(TaskCRDResource).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app=compute-task",
	})
	if err != nil {
		return nil, fmt.Errorf("list crds: %w", err)
	}

	// unstructured → typed 转换（逐条反序列化）
	out := make([]Task, 0, len(list.Items))
	for i := range list.Items {
		var t Task
		if err := runtimeUnmarshal(&list.Items[i], &t); err != nil {
			continue // 单条转换失败跳过（不阻塞其他 CRD）
		}
		out = append(out, t)
	}
	return out, nil
}

// GetCRD 按名称获取单个 Task CRD
// 参数：ctx/namespace/name → 寻址参数
// 返回：(*Task, error) → Task 指针或错误
func (c *Client) GetCRD(ctx context.Context, namespace string, name string) (*Task, error) {
	item, err := c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get crd %s: %w", name, err)
	}
	var t Task
	if err := runtimeUnmarshal(item, &t); err != nil {
		return nil, fmt.Errorf("unmarshal crd %s: %w", name, err)
	}
	return &t, nil
}

// UpdateCRDStatus 更新 Task CRD 的 status 子资源（Controller 调和回写）
// 参数：ctx/namespace/name → 寻址参数；status → 新的状态
// 返回：error
//
// 【为什么用 Get + Update 而非 Patch】dynamic client 的 Update 需要传入完整对象，
// 所以先 Get 当前对象，修改 Status 字段，再整体 Update（简化实现，生产可用 Patch 减少冲突）。
func (c *Client) UpdateCRDStatus(ctx context.Context, namespace string, name string, status *TaskStatus) error {
	// 1. Get 当前 CRD（拿到最新 spec + status）
	item, err := c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get crd for update %s: %w", name, err)
	}

	// 2. 反序列化为 typed Task
	var t Task
	if err := runtimeUnmarshal(item, &t); err != nil {
		return fmt.Errorf("unmarshal crd for update %s: %w", name, err)
	}
	t.Status = *status // 覆盖 status（spec 保持不变）

	// 3. typed → unstructured → Update
	unstructuredObj, err := runtimeToUnstructured(&t)
	if err != nil {
		return fmt.Errorf("convert to unstructured %s: %w", name, err)
	}
	_, err = c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Update(ctx, unstructuredObj, metav1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("update crd status %s: %w", name, err)
	}
	return nil
}

// DeleteCRD 删除 Task CRD（级联删除底层 Job 由 Controller 感知）
// 参数：ctx/namespace/name → 寻址参数
// 返回：error
func (c *Client) DeleteCRD(ctx context.Context, namespace string, name string) error {
	return c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// crdNameFor 把 task.id 清洗成 DNS-1123 合法的 CRD 名
// 规则：小写字母/数字/连字符，首尾不能是连字符，≤63 字符
func crdNameFor(taskID string) string {
	return jobNameFor(taskID) // 复用相同的清洗逻辑（与 Job 名一致）
}
