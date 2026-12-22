// Package model 定义平台领域模型：任务状态机的业务视角。
// 与项目根的 Task.go（CRD 类型）对应，但这里多了业务字段（submitter 等）。
package model // model 层：纯数据结构 + 状态机规则，不依赖任何 IO（PG/K8s/HTTP）

import "time" // 时间戳字段

// Phase 是状态机的合法阶段（与 CRD 的 TaskPhase 一一对应）
type Phase string

const (
	PhasePending   Phase = "Pending"   // 已提交，等待调度（初始态）
	PhaseRunning   Phase = "Running"   // 底层 Job 执行中
	PhaseQueued    Phase = "Queued"    // 并发分组名额已满，排队等待（调度器轮询重试 AcquireSlot）
	PhaseBlocked   Phase = "Blocked"   // 依赖的上游任务尚未全部 Succeeded，阻塞等待
	PhaseSucceeded Phase = "Succeeded" // 终态：成功
	PhaseFailed    Phase = "Failed"    // 终态：失败且重试耗尽
	PhaseCancelled Phase = "Cancelled" // 终态：被取消
	PhaseTimedOut  Phase = "TimedOut"  // 终态：超时
)

// IsTerminal 判断是否为终态：终态不可逆，所有 UPDATE 条件都拦不住它再跳变。
func (p Phase) IsTerminal() bool {
	switch p {
	case PhaseSucceeded, PhaseFailed, PhaseCancelled, PhaseTimedOut:
		return true
	}
	return false
}

// IsValidTransition 校验状态转移合法性（写入前的业务闸门）。
// 注意：并发安全不靠它，靠 store 层 UPDATE 的 WHERE 条件兜底。
func IsValidTransition(from, to Phase) bool {
	switch from {
	case PhasePending:
		// Pending 可直接进入 Running（无依赖），也可直接失败/超时（Job 快速失败，对账未观测到 Running）
		return to == PhaseRunning || to == PhaseCancelled || to == PhaseFailed || to == PhaseTimedOut
	case PhaseQueued:
		// Queued 被调度器 AcquireSlot 成功后进入 Running，也可取消/失败/超时
		return to == PhaseRunning || to == PhaseCancelled || to == PhaseFailed || to == PhaseTimedOut
	case PhaseBlocked:
		// Blocked 依赖满足后进入 Queued（等名额）或直接 Running（无并发限制时）
		return to == PhaseQueued || to == PhaseRunning || to == PhaseCancelled
	case PhaseRunning:
		switch to {
		case PhaseSucceeded, PhaseFailed, PhaseTimedOut, PhaseCancelled:
			return true
		}
	}
	return false
}

// Task 是 PG task 表的领域模型（业务视角：多了 submitter 等业务字段）
type Task struct {
	ID               string            `json:"id"`                         // 业务侧任务 ID（幂等键，客户端生成）
	UID              string            `json:"uid,omitempty"`              // 阶段 2：K8s 分配的 UID（对账用）
	JobName          string            `json:"jobName,omitempty"`          // 阶段 2：底层 K8s Job 名
	QueueID          string            `json:"queueId,omitempty"`          // 绑定队列（第二梯队-8）
	Phase            Phase             `json:"phase"`                      // 状态机当前阶段
	Attempt          int32             `json:"attempt"`                    // 已尝试次数（达 BackoffLimit 后不再重试）
	Message          string            `json:"message"`                    // 最近错误/原因摘要
	Priority         int               `json:"priority"`                   // 优先级：越大越先被调度（调度器排序用）
	DependsOn        []string          `json:"dependsOn"`                  // 依赖的上游任务 id 数组（DAG 边）
	Image            string            `json:"image"`                      // spec 快照：容器镜像
	Command          []string          `json:"command"`                    // spec 快照：启动命令
	TimeoutSeconds   int32             `json:"timeoutSeconds"`             // spec 快照：超时秒数
	BackoffLimit     int32             `json:"backoffLimit"`               // spec 快照：最大重试次数
	ConcurrencyGroup string            `json:"concurrencyGroup,omitempty"` // spec 快照：并发分组（阶段 3 限流用）
	Spot             bool              `json:"spot,omitempty"`             // spec 快照：Spot 抢占式实例
	CallbackURL      string            `json:"callbackUrl,omitempty"`      // 终态 Webhook 回调 URL（第一梯队-3）
	Labels           map[string]string `json:"labels,omitempty"`           // 任务标签（第一梯队-4）
	GangSize         int               `json:"gangSize,omitempty"`         // Gang Scheduling 大小（第二梯队-6）
	Resources        map[string]string `json:"resources,omitempty"`        // GPU/CPU 资源声明（第三梯队-12）
	CancelRequested  bool              `json:"cancelRequested"`            // 取消标记（Controller 感知后收尾）
	Submitter        string            `json:"submitter"`                  // 业务字段：提交人（审计/配额）
	CreatedAt        time.Time         `json:"createdAt"`                  // 创建时间（列表排序）
	UpdatedAt        time.Time         `json:"updatedAt"`                  // 最后变更时间
}

// SubmitRequest 是 POST /tasks 的请求体（客户端声明）
type SubmitRequest struct {
	ID               string            `json:"id"`                         // 幂等键：客户端生成，重复提交返回同一任务
	Image            string            `json:"image"`                      // 必填：容器镜像
	Command          []string          `json:"command,omitempty"`          // 可选：启动命令
	TimeoutSeconds   int32             `json:"timeoutSeconds,omitempty"`   // 可选：0 时 handler 补默认 600
	BackoffLimit     int32             `json:"backoffLimit,omitempty"`     // 可选：0 时 handler 补默认 2
	ConcurrencyGroup string            `json:"concurrencyGroup,omitempty"` // 可选：并发分组
	Priority         int               `json:"priority,omitempty"`         // 可选：优先级，默认 0
	DependsOn        []string          `json:"dependsOn,omitempty"`        // 可选：依赖的上游任务 id 数组
	Spot             bool              `json:"spot,omitempty"`             // 可选：Spot 抢占式实例
	CallbackURL      string            `json:"callbackUrl,omitempty"`      // 可选：终态 Webhook 回调 URL
	Labels           map[string]string `json:"labels,omitempty"`           // 可选：任务标签
	GangSize         int               `json:"gangSize,omitempty"`         // 可选：Gang Scheduling 大小
	Resources        map[string]string `json:"resources,omitempty"`        // 可选：GPU/CPU 资源声明（第三梯队-12）
	Submitter        string            `json:"submitter"`                  // 提交人（阶段 2 鉴权后从 JWT 取）
}
