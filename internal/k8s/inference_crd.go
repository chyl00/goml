package k8s // k8s 层：InferenceService CRD 下发/更新/状态回写/清理

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// InferenceServiceCRDResource 是 InferenceService CRD 的 dynamic resource 引用
var InferenceServiceCRDResource = schema.GroupVersion{Group: "serving.compute.io", Version: "v1alpha1"}.WithResource("inferenceservices")

const (
	labelInferenceID     = "serving.compute.io/service-id"
	appInferenceService  = "inference-service"
	inferenceCRDGroupVer = "serving.compute.io/v1alpha1"
)

// inferenceNameFor 把服务 id 清洗为 DNS-1123 名称（同时作为 CRD/Deployment/Service 名）
func inferenceNameFor(id string) string {
	return sanitizeName("isvc-"+strings.ToLower(id), 58)
}

// InferenceIDOf 从 CRD labels 取平台服务 id
func InferenceIDOf(isvc *InferenceService) string {
	if isvc == nil {
		return ""
	}
	return isvc.Labels[labelInferenceID]
}

// SubmitInferenceServiceCRD 幂等下发 InferenceService CRD
func (c *Client) SubmitInferenceServiceCRD(ctx context.Context, namespace, serviceID string, spec *InferenceServiceSpec) (string, error) {
	crdName := inferenceNameFor(serviceID)
	if exists, err := c.inferenceCRDExists(ctx, namespace, crdName); err != nil {
		return "", fmt.Errorf("check inference crd %s: %w", crdName, err)
	} else if exists {
		return crdName, nil
	}
	isvc := &InferenceService{
		TypeMeta: metav1.TypeMeta{
			APIVersion: inferenceCRDGroupVer,
			Kind:       "InferenceService",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      crdName,
			Namespace: namespace,
			Labels: map[string]string{
				"app":            appInferenceService,
				labelInferenceID: serviceID,
			},
		},
		Spec:   *spec,
		Status: InferenceServiceStatus{Phase: "Pending"},
	}
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(isvc)
	if err != nil {
		return "", fmt.Errorf("convert inference crd: %w", err)
	}
	result, err := c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).Create(ctx, &unstructured.Unstructured{Object: obj}, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("create inference crd %s: %w", crdName, err)
	}
	return result.GetName(), nil
}

func (c *Client) inferenceCRDExists(ctx context.Context, namespace, name string) (bool, error) {
	_, err := c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "not found") {
		return false, nil
	}
	return false, err
}

// GetInferenceServiceCRD 查询单个 InferenceService CRD
func (c *Client) GetInferenceServiceCRD(ctx context.Context, namespace, name string) (*InferenceService, error) {
	obj, err := c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	var isvc InferenceService
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &isvc); err != nil {
		return nil, fmt.Errorf("decode inference crd %s: %w", name, err)
	}
	return &isvc, nil
}

// ListInferenceServiceCRDs 列出平台下发的全部 InferenceService CRD
func (c *Client) ListInferenceServiceCRDs(ctx context.Context, namespace string) ([]InferenceService, error) {
	list, err := c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + appInferenceService,
	})
	if err != nil {
		return nil, fmt.Errorf("list inference crds: %w", err)
	}
	out := make([]InferenceService, 0, len(list.Items))
	for i := range list.Items {
		var isvc InferenceService
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(list.Items[i].Object, &isvc); err != nil {
			continue
		}
		out = append(out, isvc)
	}
	return out, nil
}

// UpdateInferenceServiceCRDSpec 更新 CRD spec（PUT / scale 触发滚动更新或副本变更）
func (c *Client) UpdateInferenceServiceCRDSpec(ctx context.Context, namespace, name string, spec *InferenceServiceSpec) error {
	existing, err := c.GetInferenceServiceCRD(ctx, namespace, name)
	if err != nil {
		return err
	}
	existing.Spec = *spec
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(existing)
	if err != nil {
		return fmt.Errorf("convert inference crd: %w", err)
	}
	_, err = c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).Update(ctx, &unstructured.Unstructured{Object: obj}, metav1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("update inference crd %s: %w", name, err)
	}
	return nil
}

// UpdateInferenceServiceCRDStatus 回写 CRD status
func (c *Client) UpdateInferenceServiceCRDStatus(ctx context.Context, namespace, name string, status *InferenceServiceStatus) error {
	existing, err := c.GetInferenceServiceCRD(ctx, namespace, name)
	if err != nil {
		return err
	}
	existing.Status = *status
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(existing)
	if err != nil {
		return fmt.Errorf("convert inference crd: %w", err)
	}
	_, err = c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).UpdateStatus(ctx, &unstructured.Unstructured{Object: obj}, metav1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("update inference crd status %s: %w", name, err)
	}
	return nil
}

// DeleteInferenceServiceCRD 删除 CRD 及其托管的 Deployment/Service（幂等）
func (c *Client) DeleteInferenceServiceCRD(ctx context.Context, namespace, name string) error {
	err := c.dynamic.Resource(InferenceServiceCRDResource).Namespace(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
		return fmt.Errorf("delete inference crd %s: %w", name, err)
	}
	_ = c.clientset.AppsV1().Deployments(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	_ = c.clientset.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	return nil
}
