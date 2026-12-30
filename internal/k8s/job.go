package k8s // k8s 层：K8s Job 下发与状态读取（阶段 2）

import (
	"context"  // 请求上下文：透传取消信号和超时
	"fmt"      // 错误包装：fmt.Errorf("...: %w", err)
	"io"       // io.Writer：日志流式输出写入目标（第一梯队-5）
	"net/http" // http.Flusher 接口：SSE 实时刷新（Flush 推送缓冲）
	"sort"     // 环境变量按 key 排序，保证 PodSpec 稳定可复现
	"strings"  // 名称清洗 + 错误判断
	"time"     // Job 创建时间（GPU 碎片化 Pending 检测）

	batchv1 "k8s.io/api/batch/v1"                 // batchv1.Job：K8s Job 类型定义（typed）
	corev1 "k8s.io/api/core/v1"                   // corev1.Pod/PodTemplateSpec/PodSpec/Container（typed）
	"k8s.io/apimachinery/pkg/api/resource"        // resource.Quantity：K8s 资源量（如 "1", "500m", "2Gi"）
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1" // ObjectMeta/ListOptions/CreateOptions（元数据）
	"k8s.io/apimachinery/pkg/types"               // types.UID：ownerReferences UID 类型
)

// labelTaskID 是 Job 上关联 PG task.id 的 label key
// Controller 据此从 Job label 反查 PG task.id（Job → Task 关联）
const labelTaskID = "compute.io/task-id"

// JobStatus 是对账用的 Job 状态快照（controller 据此回写 PG）
// 从 batchv1.Job 提取的精简结构（只保留对账需要的字段）
type JobStatus struct {
	TaskID    string    // 对应 PG task.id（label 反查）
	JobName   string    // K8s Job 名
	Active    int32     // 正在运行的 Pod 数（Job.Status.Active）
	Succeeded int32     // 成功完成的 Pod 数（Job.Status.Succeeded）
	Failed    int32     // 失败的 Pod 数（Job.Status.Failed）
	TimedOut  bool      // 是否因 ActiveDeadlineSeconds 超时终止（Condition Reason=DeadlineExceeded）
	UID       string    // Job UID（判断 Job 存活时长用）
	CreatedAt time.Time // Job 创建时间（判断 GPU 碎片化 Pending 时长）
}

// SubmitTask 幂等下发 Job：Job 已存在则直接返回既有名（不下发重复任务）。
// 命名规则：task-<sanitized id>，DNS-1123 合法，≤63 字符。
// spot=true 时添加 Spot 节点选择器 + 容忍度（对标各厂商 Spot 实例，省 90% 成本）。
// resources 非空时设置容器资源限制（第三梯队-12：GPU 资源感知调度）。
//
// 参数：
//
//	ctx            → 请求上下文
//	namespace      → 目标命名空间
//	taskID         → 平台任务 id（PG task.id，用于 label 关联）
//	image          → 容器镜像
//	entrypoint     → 容器入口命令（覆盖镜像 ENTRYPOINT，空则沿用镜像默认）
//	command        → 容器启动参数（覆盖/追加镜像 CMD）
//	workingDir     → 容器工作目录（空则沿用镜像默认）
//	env            → 容器环境变量
//	timeoutSeconds → 超时秒数（超时 Job 被强制终止）
//	backoffLimit   → 重试次数（失败 Pod 数达此值后 Job 标记 Failed）
//	spot           → 是否 Spot 抢占式实例
//	resources      → GPU/CPU 资源声明（map，如 nvidia.com/gpu=1）
//	ownerCRDName  → 关联的 CRD 名（用于 ownerReferences，CRD 删除时级联清理 Job）
//	ownerCRDUID   → 关联的 CRD UID
//
// 返回：(string, error) → Job 名或错误
func (c *Client) SubmitTask(ctx context.Context, namespace string, taskID string, image string, entrypoint []string, command []string, workingDir string, env map[string]string, timeoutSeconds int32, backoffLimit int32, spot bool, resources map[string]string, ownerCRDName string, ownerCRDUID string) (string, error) {
	jobName := jobNameFor(taskID)

	// 幂等：Job 已存在直接返回（并发下两个请求同时创建，冲突方走这里）
	if exists, err := c.jobExists(ctx, namespace, jobName); err != nil {
		return "", fmt.Errorf("check job %s: %w", jobName, err)
	} else if exists {
		return jobName, nil
	}

	// 构造 batchv1.Job（typed 结构体，K8s 原生 Job）
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: namespace,
			Labels: map[string]string{
				"app":       "compute-task", // 平台标记（ListJobs 据此过滤）
				labelTaskID: taskID,         // 关联 PG task.id（反查用）
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "compute.io/v1alpha1",
					Kind:       "Task",
					Name:       ownerCRDName,
					UID:        types.UID(ownerCRDUID),
					Controller: &[]bool{true}[0],
				},
			},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,                  // 重试次数（与 PG backoff_limit 对齐）
			ActiveDeadlineSeconds:   ptrTo64(int64(timeoutSeconds)), // 超时强制终止（JobSpec 字段是 *int64）
			TTLSecondsAfterFinished: ptrTo(int32(3600)),             // 完成后 1h 自动清理（对标 K8s TTL）
			Template:                podSpecFor(image, entrypoint, command, workingDir, env, spot, resources),
		},
	}

	// typed clientset 创建 Job（POST /apis/batch/v1/namespaces/{ns}/jobs）
	if _, err := c.clientset.BatchV1().Jobs(namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		return "", fmt.Errorf("create job %s: %w", jobName, err)
	}
	return jobName, nil
}

// jobExists 判断 Job 是否已存在（幂等下发的快速路径）
// 参数：ctx/namespace/name → 寻址参数
// 返回：(bool, error) → 是否存在 / 错误
func (c *Client) jobExists(ctx context.Context, namespace string, name string) (bool, error) {
	_, err := c.clientset.BatchV1().Jobs(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return true, nil
	}
	// NotFound → 不存在；其他错误才是真故障
	if strings.Contains(err.Error(), "not found") {
		return false, nil
	}
	return false, err
}

// ListJobs 列出本命名空间所有 compute 任务 Job（对账数据源）
// 参数：ctx/namespace → 寻址参数
// 返回：([]JobStatus, error) → Job 状态快照数组或错误
func (c *Client) ListJobs(ctx context.Context, namespace string) ([]JobStatus, error) {
	// LabelSelector "app=compute-task" 只列平台下发的 Job
	jobs, err := c.clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app=compute-task",
	})
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}

	// 提取对账需要的字段（JobStatus 精简结构）
	out := make([]JobStatus, 0, len(jobs.Items))
	for i := range jobs.Items {
		j := &jobs.Items[i]
		timedOut := false
		for _, cond := range j.Status.Conditions {
			// K8s 1.31+ 超时条件类型为 FailureTarget，旧版本为 Failed；统一按 Reason 判定
			if cond.Reason == "DeadlineExceeded" && cond.Status == corev1.ConditionTrue {
				timedOut = true
				break
			}
		}
		out = append(out, JobStatus{
			TaskID:    j.Labels[labelTaskID], // 从 label 反查 task.id
			JobName:   j.Name,
			Active:    j.Status.Active,    // 运行中 Pod 数
			Succeeded: j.Status.Succeeded, // 成功 Pod 数
			Failed:    j.Status.Failed,    // 失败 Pod 数
			TimedOut:  timedOut,           // 超时终止标记
			UID:       string(j.UID),
			CreatedAt: j.CreationTimestamp.Time,
		})
	}
	return out, nil
}

// DeleteTask 删除任务对应的 Task CRD 与底层 Job（取消/重试清理用）。
// 幂等：资源不存在（NotFound）视为成功，便于重复调用。
func (c *Client) DeleteTask(ctx context.Context, namespace string, taskID string) error {
	crdName := crdNameFor(taskID)
	background := metav1.DeletePropagationBackground
	if err := c.dynamic.Resource(TaskCRDResource).Namespace(namespace).Delete(ctx, crdName, metav1.DeleteOptions{PropagationPolicy: &background}); err != nil && !strings.Contains(err.Error(), "not found") {
		return fmt.Errorf("delete crd %s: %w", crdName, err)
	}
	jobName := jobNameFor(taskID)
	// Background 级联删除 Pod（默认策略会保留 Pod，导致取消后容器仍在跑）
	if err := c.clientset.BatchV1().Jobs(namespace).Delete(ctx, jobName, metav1.DeleteOptions{PropagationPolicy: &background}); err != nil && !strings.Contains(err.Error(), "not found") {
		return fmt.Errorf("delete job %s: %w", jobName, err)
	}
	return nil
}

// StreamLogs 流式获取 Job 的所有 Pod 日志，写入 w（第一梯队-5）。
// 实现：List Pod → 取第一个 Pod → Stream 获取日志 → 写入 HTTP ResponseWriter（SSE）。
// 参数：ctx → 请求上下文；jobName → Job 名；w → 写入目标（HTTP ResponseWriter）
// 返回：error
func (c *Client) StreamLogs(ctx context.Context, jobName string, w io.Writer) error {
	// 列出 Job 的所有 Pod（Job 的 Pod 用 job-name=<jobName> label 标记）
	pods, err := c.clientset.CoreV1().Pods(c.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		return fmt.Errorf("list pods for job %s: %w", jobName, err)
	}
	if len(pods.Items) == 0 {
		return fmt.Errorf("no pods for job %s", jobName)
	}
	// 取第一个 Pod 的日志（Job 多 Pod 时只取第一个，足够调试用）
	pod := &pods.Items[0]
	// 流式获取日志（Follow=true 持续输出，SSE 语义）
	opts := &corev1.PodLogOptions{
		Follow:    true, // 持续流式输出（不断开）
		TailLines: nil,  // 从头开始（nil = 不限制）
	}
	stream, err := c.clientset.CoreV1().Pods(c.namespace).GetLogs(pod.Name, opts).Stream(ctx)
	if err != nil {
		return fmt.Errorf("stream logs pod %s: %w", pod.Name, err)
	}
	defer stream.Close()
	// 写入 ResponseWriter（SSE 流：读一块写一块，Flush 实时推送）
	buf := make([]byte, 4096)
	for {
		n, err := stream.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush() // 实时刷新（SSE 语义：Flush 推送缓冲到客户端）
			}
		}
		if err != nil {
			break // EOF 或连接断开
		}
	}
	return nil
}

// jobNameFor 把 task.id 清洗成 DNS-1123 合法的 Job 名
// 规则：小写字母/数字/连字符，首尾不能是连字符，≤63 字符
// 参数：taskID → 平台任务 id
// 返回：string → DNS-1123 合法名
func jobNameFor(taskID string) string {
	name := "task-" + strings.ToLower(taskID)
	// 只留小写字母数字和 -，其他字符替换为 -
	name = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, name)
	name = strings.Trim(name, "-") // 首尾不能是 -
	if len(name) > 63 {            // 名称上限 63
		name = name[:63]
	}
	return strings.Trim(name, "-")
}

// podSpecFor 构造 Pod spec：镜像 + 可选入口命令/启动参数/工作目录/环境变量 + 资源规格。
// spot=true 时添加 Spot 节点选择器 + 容忍度（对标各厂商 Spot 实例）。
// resources 非空时同步设置 requests/limits（第三梯队-12：GPU 资源感知调度）。
// 参数：image/entrypoint/command/workingDir/env/spot/resources → Pod 规格参数
// 返回：corev1.PodTemplateSpec → Job 的 Pod 模板
func podSpecFor(image string, entrypoint, command []string, workingDir string, env map[string]string, spot bool, resources map[string]string) corev1.PodTemplateSpec {
	spec := corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever, // Job 语义：失败由 Job backoff 重试，不靠 Pod restart
			Containers: []corev1.Container{{
				Name:            "task",
				Image:           image,
				ImagePullPolicy: corev1.PullIfNotPresent, // 本地 kind load 的镜像不触发远程拉取
				Command:         entrypoint,              // 覆盖镜像 ENTRYPOINT（为空则沿用镜像默认）
				Args:            command,                 // 覆盖/追加镜像 CMD
				WorkingDir:      workingDir,
			}},
		},
	}
	// 环境变量按名称排序后写入，避免 map 遍历顺序导致 PodSpec 抖动。
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		envVars := make([]corev1.EnvVar, 0, len(keys))
		for _, k := range keys {
			envVars = append(envVars, corev1.EnvVar{Name: k, Value: env[k]})
		}
		spec.Spec.Containers[0].Env = envVars
	}
	// GPU / CPU 资源限制（第三梯队-12）：requests 与 limits 对齐，保证调度器按真实规格筛选节点。
	if len(resources) > 0 {
		requests := corev1.ResourceList{}
		limits := corev1.ResourceList{}
		for k, v := range resources {
			// K8s 资源名称：nvidia.com/gpu, cpu, memory 等
			quantity, err := resource.ParseQuantity(v)
			if err != nil || quantity.Sign() <= 0 {
				continue
			}
			requests[corev1.ResourceName(k)] = quantity
			limits[corev1.ResourceName(k)] = quantity
		}
		if len(limits) > 0 {
			spec.Spec.Containers[0].Resources = corev1.ResourceRequirements{
				Requests: requests,
				Limits:   limits,
			}
		}
		// GPU 任务需要节点选择器（只调度到 GPU 节点）
		if quantity, ok := limits["nvidia.com/gpu"]; ok && quantity.Sign() > 0 {
			if spec.Spec.NodeSelector == nil {
				spec.Spec.NodeSelector = make(map[string]string)
			}
			spec.Spec.NodeSelector["nvidia.com/gpu"] = "true"
		}
	}
	if spot {
		// Spot 节点选择器：只调度到 Spot 节点池（省 90% 成本）
		if spec.Spec.NodeSelector == nil {
			spec.Spec.NodeSelector = make(map[string]string)
		}
		spec.Spec.NodeSelector["compute.io/spot"] = "true"
		// Spot 容忍度：容忍 Spot 中断污点（节点回收前 5 分钟驱逐）
		spec.Spec.Tolerations = []corev1.Toleration{
			{
				Key:      "kubernetes.io/spot",
				Operator: corev1.TolerationOpEqual,
				Value:    "true",
				Effect:   corev1.TaintEffectNoSchedule,
			},
		}
	}
	return spec
}

// ptrTo 辅助：指针字面量（JobSpec 的可选整数字段需要 *int32 / *int64）
// Go 结构体字段不能直接传值给指针字段，需要取地址
func ptrTo(v int32) *int32   { return &v }
func ptrTo64(v int64) *int64 { return &v }
