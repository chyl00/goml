// Package k8s 封装 Kubernetes client-go：向集群下发 Task CRD，Controller 回写同步。
// 阶段 2 骨架：client 初始化 + CRD 类型定义 + 下发/对账接口。
//
// 【本包职责】
//   - Client：封装 K8s 连接（clientset + dynamic client），是上层唯一 K8s 入口
//   - Task CRD 类型定义（crd_types.go）：Go 结构体描述 CRD 形状
//   - CRD 操作（crd.go）：SubmitCRD/ListCRDs/UpdateCRDStatus（dynamic client）
//   - Job 操作（job.go）：SubmitTask/ListJobs/StreamLogs（typed clientset）
//   - Controller（controller.go）：调和循环（CRD → 底层 Job → 回写 status）
//   - 互转辅助（unstructured_helper.go）：typed ↔ unstructured 转换
package k8s // k8s 层：K8s 交互的唯一入口，上层不直接碰 client-go

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1" // K8s 资源元数据（ObjectMeta/TypeMeta/ListMeta）
)

// +groupName=compute.io   ← kubebuilder 注解：声明 CRD 的 API 组（生成 CRD YAML 用）
// +version=v1alpha1       ← kubebuilder 注解：API 版本
// +kubebuilder:object:root=true   ← 声明这是根对象（可单独创建）
// +kubebuilder:subresource:status ← 声明启用 /status 子资源（允许单独更新 status）
// +kubebuilder:resource:shortName=ctask ← 声明短名（kubectl get ct）

// Task 是平台的核心 CRD：声明式定义一个计算任务，
// Controller 调和 CRD 状态与实际 K8s Job 执行状态。
// 设计对标原生 batchv1.Job，但增加了平台语义（concurrencyGroup / labels / webhook 等）。
//
// 【CRD 三段式结构】（K8s 所有资源的标准结构）
//
//	TypeMeta   → apiVersion + kind（"compute.io/v1alpha1" + "Task"）
//	ObjectMeta → name + namespace + labels（资源标识）
//	Spec       → 期望状态（用户写："我想跑什么"）
//	Status     → 实际状态（Controller 写："实际发生了什么"）
type Task struct {
	metav1.TypeMeta   `json:",inline"`            // 内联：apiVersion + kind（无需单独声明字段）
	metav1.ObjectMeta `json:"metadata,omitempty"` // 资源元数据：name/namespace/labels/annotations

	Spec   TaskSpec   `json:"spec,omitempty"`   // 期望状态：用户声明的任务规格
	Status TaskStatus `json:"status,omitempty"` // 实际状态：Controller 回写
}

// TaskSpec 是 Task CRD 的期望状态（用户声明的"我想跑什么"）
// 对标 batchv1.JobSpec，但字段名更贴近平台语义
type TaskSpec struct {
	Image            string            `json:"image"`                      // 必填：容器镜像（如 busybox:latest）
	Name             string            `json:"name,omitempty"`             // 可选：用户可读任务名称（仅展示）
	Entrypoint       []string          `json:"entrypoint,omitempty"`       // 可选：覆盖镜像 ENTRYPOINT
	Command          []string          `json:"command,omitempty"`          // 可选：容器入口参数（args 形式，镜像 CMD 之后追加）
	WorkingDir       string            `json:"workingDir,omitempty"`       // 可选：容器工作目录
	Env              map[string]string `json:"env,omitempty"`              // 可选：容器环境变量
	TimeoutSeconds   int32             `json:"timeoutSeconds,omitempty"`   // 可选：超时秒数（超时 Job 被强制终止）
	BackoffLimit     int32             `json:"backoffLimit,omitempty"`     // 可选：重试次数（失败 Pod 数达此值后 Job 标记 Failed）
	ConcurrencyGroup string            `json:"concurrencyGroup,omitempty"` // 可选：并发分组（同组任务受并发上限约束）
	Priority         int               `json:"priority,omitempty"`         // 可选：优先级（越大越先被调度，0 为默认）
	DependsOn        []string          `json:"dependsOn,omitempty"`        // 可选：依赖的上游任务 id 数组（DAG 边）
	Spot             bool              `json:"spot,omitempty"`             // 可选：Spot 抢占式实例（省 90% 成本，可能被回收）
	WebhookURL       string            `json:"webhookUrl,omitempty"`       // 可选：终态回调 URL（任务完成 POST 通知）
	Labels           map[string]string `json:"labels,omitempty"`           // 可选：任务标签（用于过滤/分组/路由）
	GangSize         int               `json:"gangSize,omitempty"`         // 可选：Gang Scheduling 大小（全有或全无）
	Resources        map[string]string `json:"resources,omitempty"`        // 可选：GPU/CPU 资源声明（如 nvidia.com/gpu=1）
	QueueID          string            `json:"queueId,omitempty"`          // 可选：绑定队列（层级队列路由）
}

// TaskStatus 是 Task CRD 的实际状态（Controller 回写的"实际发生了什么"）
// 用户不可写，只能由 Controller 调和后回写
type TaskStatus struct {
	Phase      string      `json:"phase,omitempty"`      // 当前阶段（Pending/Running/Succeeded/Failed/Cancelled/TimedOut）
	JobName    string      `json:"jobName,omitempty"`    // Controller 创建的底层 K8s Job 名（关联 PG job_name）
	Conditions []Condition `json:"conditions,omitempty"` // 事件条件（时间线，对标 K8s Job Condition）
}

// Condition 是 Task CRD 上的事件条件（对标 K8s Job Condition）
// 记录状态变化的时间线，用于排障和审计
type Condition struct {
	Type               string      `json:"type"`               // 事件类型（Scheduled / Running / Complete / Failed）
	Status             string      `json:"status"`             // True / False / Unknown（条件是否满足）
	LastTransitionTime metav1.Time `json:"lastTransitionTime"` // 最近一次状态变化时间（K8s 时间戳类型）
	Reason             string      `json:"reason,omitempty"`   // 原因摘要（如 "JobCompleted"）
	Message            string      `json:"message,omitempty"`  // 详细信息（如 "pod exited 0"）
}

// TaskList 是 Task CRD 列表类型（List 操作返回）
// kubectl get tasks 返回的就是 TaskList
type TaskList struct {
	metav1.TypeMeta `json:",inline"`            // 内联：apiVersion + kind（"TaskList"）
	metav1.ListMeta `json:"metadata,omitempty"` // 列表元数据：resourceVersion / continue（分页游标）
	Items           []Task                      `json:"items"` // 列表中的 Task 数组
}
