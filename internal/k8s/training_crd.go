package k8s // k8s 层：TrainingJob CRD 下发/查询/清理（dynamic client）

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// TrainingJobCRDResource 是 TrainingJob CRD 的 dynamic resource 引用
var TrainingJobCRDResource = schema.GroupVersion{Group: "compute.io", Version: "v1alpha1"}.WithResource("trainingjobs")

const (
	labelTrainingID = "compute.io/training-id" // 关联 PG training_job.id
	labelWorkerIdx  = "compute.io/worker-index"
	appTrainingJob  = "training-job" // CRD label
	appTrainingTask = "training-task"
)

// 训练配置挂载路径常量：Training Controller 与 worker 注入共享同一份定义，避免路径漂移。
const (
	TrainingConfigMountPath         = "/config"
	TrainingConfigFileName          = "training.yaml"
	TrainingConfigPath              = TrainingConfigMountPath + "/" + TrainingConfigFileName
	TrainingHyperparametersFileName = "hyperparameters.json"
	TrainingHyperparametersPath     = TrainingConfigMountPath + "/" + TrainingHyperparametersFileName
)

// trainingNameFor 把训练任务 id 清洗为 DNS-1123 合法名（预留 worker 后缀空间）
func trainingNameFor(id string) string {
	return sanitizeName("train-"+strings.ToLower(id), 54)
}

// TrainingIDOf 从 TrainingJob CRD labels 取平台任务 id（关联 PG training_job.id）
func TrainingIDOf(tj *TrainingJob) string {
	if tj == nil {
		return ""
	}
	return tj.Labels[labelTrainingID]
}

// TrainingWorkerJobName 返回某个 worker 的 K8s Job 名（同时用于日志查询）
func TrainingWorkerJobName(id string, rank int) string {
	return fmt.Sprintf("%s-w%d", trainingNameFor(id), rank)
}

// trainingWorkerServiceName 返回某个 worker 的 headless Service 名
func trainingWorkerServiceName(id string, rank int) string {
	return TrainingWorkerJobName(id, rank) + "-svc"
}

// trainingConfigMapName 返回训练配置 ConfigMap 名
func trainingConfigMapName(id string) string {
	return trainingNameFor(id) + "-config"
}

// sanitizeName 清洗成 DNS-1123 合法名：小写字母/数字/连字符，最长 maxLen
func sanitizeName(raw string, maxLen int) string {
	name := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, raw)
	name = strings.Trim(name, "-")
	if len(name) > maxLen {
		name = strings.Trim(name[:maxLen], "-")
	}
	return name
}

// SubmitTrainingJobCRD 幂等下发 TrainingJob CRD（已存在则直接返回）
func (c *Client) SubmitTrainingJobCRD(ctx context.Context, namespace, jobID string, spec *TrainingJobSpec) (string, error) {
	crdName := trainingNameFor(jobID)
	if exists, err := c.trainingCRDExists(ctx, namespace, crdName); err != nil {
		return "", fmt.Errorf("check training crd %s: %w", crdName, err)
	} else if exists {
		return crdName, nil
	}
	tj := &TrainingJob{
		TypeMeta: metav1.TypeMeta{
			APIVersion: TaskCRDGroupVersion.String(),
			Kind:       "TrainingJob",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      crdName,
			Namespace: namespace,
			Labels: map[string]string{
				"app":           appTrainingJob,
				labelTrainingID: jobID,
			},
		},
		Spec:   *spec,
		Status: TrainingJobStatus{Phase: "Pending"},
	}
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(tj)
	if err != nil {
		return "", fmt.Errorf("convert training crd: %w", err)
	}
	result, err := c.dynamic.Resource(TrainingJobCRDResource).Namespace(namespace).Create(ctx, &unstructured.Unstructured{Object: obj}, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("create training crd %s: %w", crdName, err)
	}
	return result.GetName(), nil
}

func (c *Client) trainingCRDExists(ctx context.Context, namespace, name string) (bool, error) {
	_, err := c.dynamic.Resource(TrainingJobCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "not found") {
		return false, nil
	}
	return false, err
}

// ListTrainingJobCRDs 列出平台下发的全部 TrainingJob CRD
func (c *Client) ListTrainingJobCRDs(ctx context.Context, namespace string) ([]TrainingJob, error) {
	list, err := c.dynamic.Resource(TrainingJobCRDResource).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + appTrainingJob,
	})
	if err != nil {
		return nil, fmt.Errorf("list training crds: %w", err)
	}
	out := make([]TrainingJob, 0, len(list.Items))
	for i := range list.Items {
		var tj TrainingJob
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(list.Items[i].Object, &tj); err != nil {
			continue
		}
		out = append(out, tj)
	}
	return out, nil
}

// UpdateTrainingJobCRDStatus 回写 TrainingJob CRD status
func (c *Client) UpdateTrainingJobCRDStatus(ctx context.Context, namespace, name string, status *TrainingJobStatus) error {
	item, err := c.dynamic.Resource(TrainingJobCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get training crd %s: %w", name, err)
	}
	var tj TrainingJob
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, &tj); err != nil {
		return fmt.Errorf("unmarshal training crd %s: %w", name, err)
	}
	tj.Status = *status
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&tj)
	if err != nil {
		return err
	}
	_, err = c.dynamic.Resource(TrainingJobCRDResource).Namespace(namespace).Update(ctx, &unstructured.Unstructured{Object: obj}, metav1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("update training crd status %s: %w", name, err)
	}
	return nil
}

// DeleteTrainingJobResources 清理训练任务的全部 K8s 资源：
// worker Job（级联删除 Pod）→ headless Service → ConfigMap → TrainingJob CRD。
// 幂等：资源不存在视为成功。
func (c *Client) DeleteTrainingJobResources(ctx context.Context, namespace, jobID string) error {
	selector := labelTrainingID + "=" + jobID
	background := metav1.DeletePropagationBackground

	// 0. 先删除 CRD：阻止 Training Controller 在清理过程中重建 worker Job
	crdName := trainingNameFor(jobID)
	if err := c.dynamic.Resource(TrainingJobCRDResource).Namespace(namespace).Delete(ctx, crdName, metav1.DeleteOptions{}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
		return fmt.Errorf("delete training crd %s: %w", crdName, err)
	}

	// 1. 删除 worker Jobs（Background 级联删除 Pod）
	jobs, err := c.clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err == nil {
		for i := range jobs.Items {
			name := jobs.Items[i].Name
			if err := c.clientset.BatchV1().Jobs(namespace).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &background}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
				return fmt.Errorf("delete training worker job %s: %w", name, err)
			}
		}
	}

	// 2. 删除 headless Services
	svcs, err := c.clientset.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err == nil {
		for i := range svcs.Items {
			name := svcs.Items[i].Name
			if err := c.clientset.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
				return fmt.Errorf("delete training service %s: %w", name, err)
			}
		}
	}

	// 3. 删除 ConfigMap
	cmName := trainingConfigMapName(jobID)
	if err := c.clientset.CoreV1().ConfigMaps(namespace).Delete(ctx, cmName, metav1.DeleteOptions{}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
		return fmt.Errorf("delete training configmap %s: %w", cmName, err)
	}
	return nil
}
