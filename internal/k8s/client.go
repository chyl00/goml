// Package k8s 封装 Kubernetes client-go：向集群下发 Task CRD，Controller 回写同步。
// 阶段 2 骨架：client 初始化 + CRD 类型定义 + 下发/对账接口。
package k8s // k8s 层：K8s 交互的唯一入口，上层不直接碰 client-go

import (
	"fmt"           // 错误包装：fmt.Errorf("...: %w", err) 保留错误链
	"os"            // 读环境变量 KUBECONFIG
	"path/filepath" // 拼接 kubeconfig 路径（~/.kube/config）

	"k8s.io/client-go/dynamic"         // dynamic client：操作 CRD（非 typed client，只认 unstructured）
	"k8s.io/client-go/kubernetes"      // typed clientset：操作内置资源（Pod/Job/Service，有 Go 类型）
	"k8s.io/client-go/rest"            // rest.Config：K8s 连接配置（地址/证书/token）
	"k8s.io/client-go/tools/clientcmd" // clientcmd.BuildConfigFromFlags：从 kubeconfig 文件加载配置
	"k8s.io/client-go/util/homedir"    // home 目录：定位 ~/.kube/config
)

// Client 是 K8s 交互的封装（阶段 2 填充下发/对账逻辑）
// 持有两个客户端：clientset（内置资源）+ dynamic（CRD）
type Client struct {
	clientset kubernetes.Interface   // typed clientset 接口：生产为 *kubernetes.Clientset，单测可注入 fake.Clientset
	dynamic   *dynamic.DynamicClient // dynamic client：CRD 资源操作（无类型，运行时检查）
	namespace string                 // 默认命名空间（从 config.yml 注入）
}

// New 创建 K8s Client
// 优先级：KUBECONFIG 环境变量 > ~/.kube/config > in-cluster config
// 参数：namespace → 默认命名空间
// 返回：(*Client, error)
//
// 【三种配置来源】
//  1. KUBECONFIG 环境变量：CI/CD 或多集群场景（指向任意 kubeconfig 文件）
//  2. ~/.kube/config：本地开发（kubectl config use-context 生成）
//  3. in-cluster config：Pod 内运行（ServiceAccount 自动注入，生产部署用）
//
// NewWithClientset 使用给定 typed clientset 构造 Client（主要供单元测试注入 fake.Clientset；
// 仅操作内置资源的命名空间/配额等能力可用，dynamic 客户端为 nil）。
func NewWithClientset(clientset kubernetes.Interface) *Client {
	return &Client{clientset: clientset}
}

func New(namespace string) (*Client, error) {
	config, err := loadConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}

	// typed clientset：操作内置资源（Pod/Job/Service 等）
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create clientset: %w", err)
	}

	// dynamic client：操作 CRD（Task CRD 不在 typed clientset 中）
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create dynamic client: %w", err)
	}

	return &Client{clientset: clientset, dynamic: dynamicClient, namespace: namespace}, nil
}

// loadConfig 按优先级加载 K8s 配置
// 返回：(*rest.Config, error) → 连接配置或错误
func loadConfig() (*rest.Config, error) {
	// 1. KUBECONFIG 环境变量（CI/CD 或多集群场景）
	if kubeconfig := os.Getenv("KUBECONFIG"); kubeconfig != "" {
		return clientcmd.BuildConfigFromFlags("", kubeconfig)
	}

	// 2. ~/.kube/config（本地开发）
	home := homedir.HomeDir()
	kubeconfigPath := filepath.Join(home, ".kube", "config")
	if _, err := os.Stat(kubeconfigPath); err == nil {
		return clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	}

	// 3. in-cluster config（Pod 内运行，生产部署用）
	if config, err := rest.InClusterConfig(); err == nil {
		return config, nil
	}

	return nil, fmt.Errorf("no kubeconfig found: set KUBECONFIG or ensure ~/.kube/config exists")
}

// SubmitTask / ListJobs 见 job.go：Job 下发与对账数据源
