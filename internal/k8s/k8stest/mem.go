// Package k8stest 提供不依赖外部集群/未 vendored fake 包的最小内存 K8s 客户端，
// 仅实现命名空间与 ResourceQuota 的 Get/Create/Update/Delete，供 P0 安全回归测试使用。
package k8stest

import (
	"context"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"

	"base/internal/k8s"
)

type Cluster struct {
	mu         sync.Mutex
	namespaces map[string]*corev1.Namespace
	quotas     map[string]map[string]*corev1.ResourceQuota
}

// NewCluster 创建内存集群，可预置 Namespace 对象（带标签）。
func NewCluster(seedNamespaces ...*corev1.Namespace) *Cluster {
	c := &Cluster{
		namespaces: map[string]*corev1.Namespace{},
		quotas:     map[string]map[string]*corev1.ResourceQuota{},
	}
	for _, ns := range seedNamespaces {
		if ns == nil {
			continue
		}
		c.namespaces[ns.Name] = ns.DeepCopy()
	}
	return c
}

// Client 返回操作该内存集群的 k8s.Client。
func (c *Cluster) Client() *k8s.Client {
	return k8s.NewWithClientset(&fakeClientset{core: &fakeCoreV1{cluster: c}})
}

func (c *Cluster) Namespace(name string) (*corev1.Namespace, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ns, ok := c.namespaces[name]
	if !ok {
		return nil, false
	}
	return ns.DeepCopy(), true
}

func (c *Cluster) ResourceQuota(namespace, name string) (*corev1.ResourceQuota, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	nsQuotas := c.quotas[namespace]
	if nsQuotas == nil {
		return nil, false
	}
	rq, ok := nsQuotas[name]
	if !ok {
		return nil, false
	}
	return rq.DeepCopy(), true
}

type fakeClientset struct {
	kubernetes.Interface
	core *fakeCoreV1
}

func (f *fakeClientset) CoreV1() corev1client.CoreV1Interface { return f.core }

type fakeCoreV1 struct {
	corev1client.CoreV1Interface
	cluster *Cluster
}

func (f *fakeCoreV1) Namespaces() corev1client.NamespaceInterface {
	return &fakeNamespaces{cluster: f.cluster}
}

func (f *fakeCoreV1) ResourceQuotas(namespace string) corev1client.ResourceQuotaInterface {
	return &fakeResourceQuotas{cluster: f.cluster, namespace: namespace}
}

type fakeNamespaces struct {
	corev1client.NamespaceInterface
	cluster *Cluster
}

func (f *fakeNamespaces) Get(_ context.Context, name string, _ metav1.GetOptions) (*corev1.Namespace, error) {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	ns, ok := c.namespaces[name]
	if !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, name)
	}
	return ns.DeepCopy(), nil
}

func (f *fakeNamespaces) Create(_ context.Context, ns *corev1.Namespace, _ metav1.CreateOptions) (*corev1.Namespace, error) {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.namespaces[ns.Name]; ok {
		return nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "namespaces"}, ns.Name)
	}
	cp := ns.DeepCopy()
	c.namespaces[cp.Name] = cp
	return cp.DeepCopy(), nil
}

func (f *fakeNamespaces) Update(_ context.Context, ns *corev1.Namespace, _ metav1.UpdateOptions) (*corev1.Namespace, error) {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.namespaces[ns.Name]; !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, ns.Name)
	}
	cp := ns.DeepCopy()
	c.namespaces[cp.Name] = cp
	return cp.DeepCopy(), nil
}

func (f *fakeNamespaces) Delete(_ context.Context, name string, _ metav1.DeleteOptions) error {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.namespaces[name]; !ok {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, name)
	}
	delete(c.namespaces, name)
	delete(c.quotas, name)
	return nil
}

type fakeResourceQuotas struct {
	corev1client.ResourceQuotaInterface
	cluster   *Cluster
	namespace string
}

func (f *fakeResourceQuotas) Get(_ context.Context, name string, _ metav1.GetOptions) (*corev1.ResourceQuota, error) {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	rq, ok := c.quotas[f.namespace][name]
	if !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "resourcequotas"}, name)
	}
	return rq.DeepCopy(), nil
}

func (f *fakeResourceQuotas) Create(_ context.Context, rq *corev1.ResourceQuota, _ metav1.CreateOptions) (*corev1.ResourceQuota, error) {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.quotas[f.namespace] == nil {
		c.quotas[f.namespace] = map[string]*corev1.ResourceQuota{}
	}
	if _, ok := c.quotas[f.namespace][rq.Name]; ok {
		return nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "resourcequotas"}, rq.Name)
	}
	cp := rq.DeepCopy()
	c.quotas[f.namespace][cp.Name] = cp
	return cp.DeepCopy(), nil
}

func (f *fakeResourceQuotas) Update(_ context.Context, rq *corev1.ResourceQuota, _ metav1.UpdateOptions) (*corev1.ResourceQuota, error) {
	c := f.cluster
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.quotas[f.namespace][rq.Name]; !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "resourcequotas"}, rq.Name)
	}
	cp := rq.DeepCopy()
	c.quotas[f.namespace][cp.Name] = cp
	return cp.DeepCopy(), nil
}
