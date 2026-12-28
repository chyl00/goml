package k8s // k8s 层：Training Controller —— TrainingJob CRD → ConfigMap + N 个 headless Service + N 个 worker Job

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v2"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const trainingMasterPort = 29500

// RunTrainingController 启动 TrainingJob 调和循环（每 5s 一轮，level-triggered）
func RunTrainingController(ctx context.Context, c *Client, namespace string) {
	interval := 5 * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	log.Printf("training controller started (tick=%v, namespace=%s)", interval, namespace)
	for {
		select {
		case <-ctx.Done():
			log.Println("training controller stopped")
			return
		case <-ticker.C:
			reconcileTraining(ctx, c, namespace)
		}
	}
}

// reconcileTraining 单轮调和：确保每个非终态 TrainingJob 的底层资源存在，并聚合 worker 状态回写 CRD
func reconcileTraining(ctx context.Context, c *Client, namespace string) {
	// 顶层 recover：控制器在独立 goroutine 的 for 循环里执行，panic 会终止整个进程
	defer func() {
		if r := recover(); r != nil {
			log.Printf("training controller panic recovered: %v", r)
		}
	}()
	crds, err := c.ListTrainingJobCRDs(ctx, namespace)
	if err != nil {
		log.Printf("training controller: list crds: %v", err)
		return
	}
	for i := range crds {
		tj := &crds[i]
		if isTerminalTrainingPhase(tj.Status.Phase) {
			continue // 终态不再重建资源；由平台对账循环决定重试或清理
		}
		if err := reconcileTrainingOne(ctx, c, namespace, tj); err != nil {
			log.Printf("training controller: reconcile %s: %v", tj.Name, err)
		}
	}
}

func isTerminalTrainingPhase(phase string) bool {
	switch phase {
	case "Succeeded", "Failed", "Cancelled", "TimedOut":
		return true
	}
	return false
}

// reconcileTrainingOne 调和单个 TrainingJob：
// 1) 确保 ConfigMap / headless Service / worker Job 存在（幂等）
// 2) 聚合 worker Job 状态 → CRD status
func reconcileTrainingOne(ctx context.Context, c *Client, namespace string, tj *TrainingJob) error {
	id := tj.Labels[labelTrainingID]
	if id == "" {
		return fmt.Errorf("missing %s label", labelTrainingID)
	}
	workers := tj.Spec.Workers
	if workers <= 0 {
		workers = 1
	}

	if err := c.ensureTrainingConfigMap(ctx, namespace, id, tj.Spec.Config); err != nil {
		return err
	}
	for rank := 0; rank < workers; rank++ {
		if err := c.ensureTrainingWorkerService(ctx, namespace, id, rank); err != nil {
			return err
		}
		if err := c.ensureTrainingWorkerJob(ctx, namespace, id, tj, rank, workers); err != nil {
			return err
		}
	}

	status, err := c.aggregateTrainingStatus(ctx, namespace, id, workers, tj.Status)
	if err != nil {
		return err
	}
	if status.Phase == tj.Status.Phase &&
		status.SucceededWorkers == tj.Status.SucceededWorkers &&
		status.FailedWorkers == tj.Status.FailedWorkers &&
		status.Message == tj.Status.Message &&
		status.JobName == tj.Status.JobName {
		return nil
	}
	return c.UpdateTrainingJobCRDStatus(ctx, namespace, tj.Name, &status)
}

// trainingHyperparametersJSON 将训练 YAML 转为 SageMaker 超参文件 JSON（SM_HYPERPARAMETERS）。
// 转换失败会返回错误而不是静默写入空对象，避免训练 Pod 在错误超参下运行。
func trainingHyperparametersJSON(config string) (string, error) {
	if strings.TrimSpace(config) == "" {
		return "{}", nil
	}
	var raw any
	if err := yaml.Unmarshal([]byte(config), &raw); err != nil {
		return "", err
	}
	normalized, err := normalizeYAMLValue(raw)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func normalizeYAMLValue(v any) (any, error) {
	switch val := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			key, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("training config contains non-string mapping key: %v", k)
			}
			norm, err := normalizeYAMLValue(item)
			if err != nil {
				return nil, err
			}
			out[key] = norm
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			norm, err := normalizeYAMLValue(item)
			if err != nil {
				return nil, err
			}
			out[k] = norm
		}
		return out, nil
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			norm, err := normalizeYAMLValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = norm
		}
		return out, nil
	default:
		return val, nil
	}
}

// trainingConfigMapData 构造 ConfigMap data：key 必须是合法文件名（training.yaml / hyperparameters.json），
// 容器内挂载路径由 TrainingConfigPath/TrainingHyperparametersPath 单独定义，二者不能混用。
func trainingConfigMapData(config string) (map[string]string, error) {
	if config == "" {
		config = "{}"
	}
	hyperparameters, err := trainingHyperparametersJSON(config)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		TrainingConfigFileName:          config,
		TrainingHyperparametersFileName: hyperparameters,
	}, nil
}

// ensureTrainingConfigMap 创建训练配置 ConfigMap（挂载到 /config/training.yaml 与 /config/hyperparameters.json）
func (c *Client) ensureTrainingConfigMap(ctx context.Context, namespace, id, config string) error {
	name := trainingConfigMapName(id)
	data, err := trainingConfigMapData(config)
	if err != nil {
		return fmt.Errorf("parse training config %s: %w", id, err)
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				"app":           appTrainingTask,
				labelTrainingID: id,
			},
		},
		Data: data,
	}
	existing, err := c.clientset.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		// 已存在：数据漂移时收敛更新（训练配置修改后 reconcile 必须生效，否则跑旧配置）
		if existing.Data != nil &&
			existing.Data[TrainingConfigFileName] == data[TrainingConfigFileName] &&
			existing.Data[TrainingHyperparametersFileName] == data[TrainingHyperparametersFileName] {
			return nil
		}
		existing.Data = cm.Data
		if _, err := c.clientset.CoreV1().ConfigMaps(namespace).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update training configmap: %w", err)
		}
		return nil
	}
	if apierrors.IsNotFound(err) {
		if _, err := c.clientset.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
			if apierrors.IsAlreadyExists(err) {
				return nil // 幂等：上一次 reconcile 半途中断残留，视为已创建
			}
			return fmt.Errorf("create training configmap: %w", err)
		}
		return nil
	}
	return fmt.Errorf("get training configmap: %w", err)
}

// ensureTrainingWorkerService 为每个 worker 创建 headless Service：
// rank0 的 DNS（train-<id>-w0-svc.<ns>.svc.cluster.local）作为 DDP MASTER_ADDR
func (c *Client) ensureTrainingWorkerService(ctx context.Context, namespace, id string, rank int) error {
	name := trainingWorkerServiceName(id, rank)
	if _, err := c.clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
		return nil
	}
	labels := trainingLabels(id, rank)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			Selector: map[string]string{
				labelTrainingID: id,
				labelWorkerIdx:  strconv.Itoa(rank),
			},
			Ports: []corev1.ServicePort{{
				Name:       "master",
				Port:       trainingMasterPort,
				TargetPort: intstr.FromInt(trainingMasterPort),
			}},
		},
	}
	if _, err := c.clientset.CoreV1().Services(namespace).Create(ctx, svc, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return nil // 幂等：上一次 reconcile 半途中断残留，视为已创建
		}
		return fmt.Errorf("create training service %s: %w", name, err)
	}
	return nil
}

func trainingLabels(id string, rank int) map[string]string {
	return map[string]string{
		"app":           appTrainingTask,
		labelTrainingID: id,
		labelWorkerIdx:  strconv.Itoa(rank),
	}
}

// ensureTrainingWorkerJob 创建某个 worker 的 K8s Job（每个 Job 1 个 Pod，Gang 同时启动）
func (c *Client) ensureTrainingWorkerJob(ctx context.Context, namespace, id string, tj *TrainingJob, rank, workers int) error {
	jobName := TrainingWorkerJobName(id, rank)
	if _, err := c.clientset.BatchV1().Jobs(namespace).Get(ctx, jobName, metav1.GetOptions{}); err == nil {
		return nil
	}

	zero := int32(0)
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: namespace,
			Labels:    trainingLabels(id, rank),
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &zero, // 失败由平台整任务重试（配合 checkpoint 续训），不让单 worker 偷偷重启
			TTLSecondsAfterFinished: ptrTo(1800),
			Template:                c.trainingPodTemplate(namespace, id, tj, rank, workers),
		},
	}
	if tj.Spec.TimeoutSeconds > 0 {
		job.Spec.ActiveDeadlineSeconds = ptrTo64(int64(tj.Spec.TimeoutSeconds))
	}
	if _, err := c.clientset.BatchV1().Jobs(namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return nil // 幂等：上一次 reconcile 半途中断残留，视为已创建
		}
		return fmt.Errorf("create training worker job %s: %w", jobName, err)
	}
	log.Printf("training controller: created worker job %s (%d/%d)", jobName, rank+1, workers)
	return nil
}

// trainingPodTemplate 组装训练 Pod：镜像 + 配置挂载 + 平台环境变量 + DDP 拓扑环境变量 + 资源限制
func (c *Client) trainingPodTemplate(namespace, id string, tj *TrainingJob, rank, workers int) corev1.PodTemplateSpec {
	masterAddr := fmt.Sprintf("%s.%s.svc.cluster.local", trainingWorkerServiceName(id, 0), namespace)

	// 平台环境变量（来自 spec.Env，排序保证确定性）
	env := make([]corev1.EnvVar, 0, len(tj.Spec.Env)+6)
	keys := make([]string, 0, len(tj.Spec.Env))
	for k := range tj.Spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, corev1.EnvVar{Name: k, Value: tj.Spec.Env[k]})
	}
	env = append(env,
		corev1.EnvVar{Name: "TRAIN_CONFIG", Value: TrainingConfigPath},
		corev1.EnvVar{Name: "WORLD_SIZE", Value: strconv.Itoa(workers)},
		corev1.EnvVar{Name: "RANK", Value: strconv.Itoa(rank)},
		corev1.EnvVar{Name: "LOCAL_RANK", Value: "0"},
		corev1.EnvVar{Name: "MASTER_ADDR", Value: masterAddr},
		corev1.EnvVar{Name: "MASTER_PORT", Value: strconv.Itoa(trainingMasterPort)},
		corev1.EnvVar{Name: "TRAINING_JOB_ID", Value: id},
	)

	container := corev1.Container{
		Name:            "trainer",
		Image:           tj.Spec.Image,
		ImagePullPolicy: corev1.PullIfNotPresent, // 本地 kind load 的镜像不触发远程拉取
		Env:             env,
		VolumeMounts: []corev1.VolumeMount{{
			Name:      "config",
			MountPath: TrainingConfigMountPath,
			ReadOnly:  true,
		}},
	}
	if len(tj.Spec.Command) > 0 {
		container.Command = tj.Spec.Command
	} else {
		// 使用镜像 ENTRYPOINT（python /app/train.py）追加 --config
		container.Args = []string{"--config", TrainingConfigPath}
	}

	// 资源限制：spec.Resources + GPU 数量
	limits := corev1.ResourceList{}
	requests := corev1.ResourceList{}
	for k, v := range tj.Spec.Resources {
		if q, err := resource.ParseQuantity(v); err == nil {
			limits[corev1.ResourceName(k)] = q
			requests[corev1.ResourceName(k)] = q
		}
	}
	if tj.Spec.GPUPerWorker > 0 {
		gpuQ := resource.MustParse(strconv.Itoa(tj.Spec.GPUPerWorker))
		limits[corev1.ResourceName("nvidia.com/gpu")] = gpuQ
		requests[corev1.ResourceName("nvidia.com/gpu")] = gpuQ // K8s 调度器按 Requests 分配 GPU
	}
	if len(limits) > 0 {
		container.Resources = corev1.ResourceRequirements{Limits: limits, Requests: requests}
	}

	podSpec := corev1.PodSpec{
		RestartPolicy: corev1.RestartPolicyNever,
		Containers:    []corev1.Container{container},
		Volumes: []corev1.Volume{{
			Name: "config",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: trainingConfigMapName(id)},
				},
			},
		}},
	}
	if tj.Spec.GPUPerWorker > 0 {
		podSpec.NodeSelector = map[string]string{"nvidia.com/gpu": "true"}
	}

	// Spot 抢占式 GPU：节点选择器 + 容忍度（省 90% 成本，依赖 checkpoint 续训）
	if tj.Spec.Spot {
		if podSpec.NodeSelector == nil {
			podSpec.NodeSelector = make(map[string]string)
		}
		podSpec.NodeSelector["compute.io/spot"] = "true"
		podSpec.Tolerations = []corev1.Toleration{
			{Key: "kubernetes.io/spot", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule},
			{Key: "kubernetes.io/arch", Operator: corev1.TolerationOpEqual, Value: "true", Effect: corev1.TaintEffectNoSchedule},
		}
	}

	// GPU 拓扑感知：DDP 多 worker 时同节点（NVLink/NVSwitch 高速互联）
	// 单 worker 无需 affinity；workers>1 + GPU 时用 Required 保证同节点
	if workers > 1 && tj.Spec.GPUPerWorker > 0 {
		podSpec.Affinity = &corev1.Affinity{
			PodAffinity: &corev1.PodAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{
					{
						LabelSelector: &metav1.LabelSelector{
							MatchLabels: trainingLabels(id, 0), // 与 rank=0 worker 同节点
						},
						TopologyKey: "kubernetes.io/hostname",
					},
				},
			},
		}
	}

	// Gang 调度：DDP 多 worker 时用 volcano 调度器，确保所有 worker 同时调度
	// （避免 GPU 不足时部分 worker 永久 Pending，DDP 初始化卡死）
	if workers > 1 {
		podSpec.SchedulerName = "volcano"
	}

	return corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: trainingLabels(id, rank)},
		Spec:       podSpec,
	}
}

// aggregateTrainingStatus 聚合所有 worker Job 的状态 → TrainingJob CRD status。
// Gang 语义：任一 worker 失败/超时即整任务失败，同时清理其余仍运行的 worker Job。
func (c *Client) aggregateTrainingStatus(ctx context.Context, namespace, id string, workers int, oldStatus TrainingJobStatus) (TrainingJobStatus, error) {
	jobs, err := c.clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelTrainingID + "=" + id,
	})
	if err != nil {
		return TrainingJobStatus{}, fmt.Errorf("list training worker jobs: %w", err)
	}

	succeeded, failed, active, timedOut := 0, 0, 0, 0
	failedJobs := map[string]bool{}
	timedOutJobs := map[string]bool{}
	for i := range jobs.Items {
		j := &jobs.Items[i]
		complete, fail, timeout := jobOutcome(j)
		switch {
		case timeout:
			timedOut++
			timedOutJobs[j.Name] = true
		case fail:
			failed++
			failedJobs[j.Name] = true
		case complete:
			succeeded++
		case j.Status.Active > 0:
			active++
		}
	}

	phase := "Pending"
	message := ""
	switch {
	case failed > 0:
		phase = "Failed"
		message = fmt.Sprintf("%d/%d worker(s) failed", failed, workers)
	case timedOut > 0:
		phase = "TimedOut"
		message = fmt.Sprintf("%d/%d worker(s) timed out", timedOut, workers)
	case succeeded >= workers:
		phase = "Succeeded"
		message = fmt.Sprintf("%d/%d worker(s) succeeded", succeeded, workers)
	case active > 0 || succeeded > 0:
		phase = "Running"
	}

	// Gang 失败清理：保留失败/超时的 worker Job（便于看日志），删除其余仍在跑的 worker
	// 同时清理 ConfigMap 和全部 worker headless Service（防超重试上限后永久泄漏）
	if phase == "Failed" || phase == "TimedOut" {
		background := metav1.DeletePropagationBackground
		for i := range jobs.Items {
			j := &jobs.Items[i]
			if failedJobs[j.Name] || timedOutJobs[j.Name] {
				continue
			}
			_ = c.clientset.BatchV1().Jobs(namespace).Delete(ctx, j.Name, metav1.DeleteOptions{PropagationPolicy: &background})
		}
		// 清理 ConfigMap
		_ = c.clientset.CoreV1().ConfigMaps(namespace).Delete(ctx, trainingConfigMapName(id), metav1.DeleteOptions{PropagationPolicy: &background})
		// 清理全部 worker headless Service
		for rank := 0; rank < workers; rank++ {
			_ = c.clientset.CoreV1().Services(namespace).Delete(ctx, trainingWorkerServiceName(id, rank), metav1.DeleteOptions{PropagationPolicy: &background})
		}
	}

	status := TrainingJobStatus{
		Phase:            phase,
		JobName:          trainingNameFor(id),
		SucceededWorkers: succeeded,
		FailedWorkers:    failed + timedOut,
		Message:          message,
		Conditions:       oldStatus.Conditions,
	}
	if phase != oldStatus.Phase {
		status.Conditions = append(status.Conditions, Condition{
			Type:               phase,
			Status:             "True",
			LastTransitionTime: metav1.Now(),
			Reason:             "Training" + phase,
			Message:            message,
		})
		if len(status.Conditions) > 20 {
			status.Conditions = status.Conditions[len(status.Conditions)-20:]
		}
	}
	return status, nil
}

// jobOutcome 判定一个 worker Job 的终态：complete / failed / timedOut
func jobOutcome(j *batchv1.Job) (complete, failed, timedOut bool) {
	for _, cond := range j.Status.Conditions {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		switch string(cond.Type) {
		case "Complete":
			complete = true
		case "Failed":
			if cond.Reason == "DeadlineExceeded" {
				timedOut = true
			}
			failed = true
		}
	}
	if !complete && j.Status.Succeeded > 0 {
		complete = true
	}
	if !failed && !timedOut && j.Status.Failed > 0 && j.Status.Active == 0 {
		failed = true
	}
	return
}
