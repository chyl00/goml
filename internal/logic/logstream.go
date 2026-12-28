// 日志流业务逻辑：handler 不直接访问 K8s 客户端，由 logic 统一处理预检与流式转发。
package logic

import (
	"errors"
	"io"

	"base/internal/k8s"
)

// 日志流领域错误（handler 据此映射 HTTP 状态码）。
var (
	ErrK8sUnavailable    = errors.New("k8s not connected")
	ErrTaskNotDispatched = errors.New("task has no k8s job (not dispatched)")
	ErrRankOutOfRange    = errors.New("rank out of range")
)

// ResolveLogJob 校验任务存在、已下发且 K8s 可用，返回任务对应的 K8s Job 名。
func (l *TaskLogic) ResolveLogJob(id string) (string, error) {
	t, err := l.svcCtx.Store.Get(l.ctx, id)
	if err != nil {
		return "", err
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "task "+id); err != nil {
		return "", err
	}
	if t.JobName == "" {
		return "", ErrTaskNotDispatched
	}
	if l.svcCtx.K8s == nil {
		return "", ErrK8sUnavailable
	}
	return t.JobName, nil
}

// StreamLogs 将指定 K8s Job 的日志流式写入 w。
func (l *TaskLogic) StreamLogs(jobName string, w io.Writer) error {
	if l.svcCtx.K8s == nil {
		return ErrK8sUnavailable
	}
	return l.svcCtx.K8s.StreamLogs(l.ctx, jobName, w)
}

// ResolveWorkerLogJob 校验训练任务存在、rank 合法且 K8s 可用，返回 worker Job 名。
func (l *TrainingLogic) ResolveWorkerLogJob(id string, rank int) (string, error) {
	t, err := l.svcCtx.Store.GetTrainingJob(l.ctx, id)
	if err != nil {
		return "", err
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "training job "+id); err != nil {
		return "", err
	}
	if l.svcCtx.K8s == nil {
		return "", ErrK8sUnavailable
	}
	if rank < 0 || rank >= t.Workers {
		return "", ErrRankOutOfRange
	}
	return k8s.TrainingWorkerJobName(id, rank), nil
}

// StreamLogs 将指定训练 worker Job 的日志流式写入 w。
func (l *TrainingLogic) StreamLogs(jobName string, w io.Writer) error {
	if l.svcCtx.K8s == nil {
		return ErrK8sUnavailable
	}
	return l.svcCtx.K8s.StreamLogs(l.ctx, jobName, w)
}
