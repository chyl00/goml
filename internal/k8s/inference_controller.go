package k8s // k8s 层：Inference Controller —— InferenceService CRD → Deployment + Service + 自定义弹性伸缩

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"base/internal/util"
)

const (
	annotationSpecHash     = "serving.compute.io/spec-hash"
	annotationDesiredRepl  = "serving.compute.io/desired-replicas"
	annotationModelVersion = "serving.compute.io/model-version"
	defaultInferencePort   = 8000
)

// ModelTrafficStats 网关侧采集的最近流量指标（供自定义 HPA 决策）
type ModelTrafficStats struct {
	Inflight      int
	P95LatencyMs  float64
	LastRequestAt time.Time
	Requests      int64
}

// TrafficStatsProvider 由网关实现（main 注入适配器，避免 k8s 包反向依赖 gateway）；
// 传入控制器 ctx 便于在取消/超时时及时中断跨副本统计查询。
type TrafficStatsProvider func(ctx context.Context, modelName string) (ModelTrafficStats, bool)

type inferenceScaleState struct {
	lastScale map[string]time.Time
}

// RunInferenceController 启动推理服务调和循环（每 3s 一轮，level-triggered）
func RunInferenceController(ctx context.Context, c *Client, namespace string, stats TrafficStatsProvider) {
	interval := 3 * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	state := &inferenceScaleState{lastScale: map[string]time.Time{}}
	log.Printf("inference controller started (tick=%v, namespace=%s)", interval, namespace)
	for {
		select {
		case <-ctx.Done():
			log.Println("inference controller stopped")
			return
		case <-ticker.C:
			reconcileInferenceServices(ctx, c, namespace, stats, state)
		}
	}
}

func reconcileInferenceServices(ctx context.Context, c *Client, namespace string, stats TrafficStatsProvider, state *inferenceScaleState) {
	// 顶层 recover：控制器在独立 goroutine 的 for 循环里执行，panic 会终止整个进程
	defer func() {
		if r := recover(); r != nil {
			log.Printf("inference controller panic recovered: %v", r)
		}
	}()
	crds, err := c.ListInferenceServiceCRDs(ctx, namespace)
	if err != nil {
		log.Printf("inference controller: list crds: %v", err)
		return
	}
	for i := range crds {
		isvc := &crds[i]
		if err := reconcileInferenceOne(ctx, c, namespace, isvc, stats, state); err != nil {
			log.Printf("inference controller: reconcile %s: %v", isvc.Name, err)
		}
	}
}

func reconcileInferenceOne(ctx context.Context, c *Client, namespace string, isvc *InferenceService, stats TrafficStatsProvider, state *inferenceScaleState) error {
	id := InferenceIDOf(isvc)
	if id == "" {
		return fmt.Errorf("missing %s label", labelInferenceID)
	}
	healthPath := isvc.Spec.HealthPath
	if healthPath == "" {
		healthPath = defaultInferenceHealthPath(isvc.Spec.Engine)
	}
	if isvc.Spec.Backend == "external" {
		return reconcileExternalInference(ctx, c, namespace, isvc, healthPath)
	}
	status, err := reconcileK8sInference(ctx, c, namespace, isvc, healthPath, stats, state)
	if err != nil {
		return err
	}
	status.ObservedGeneration = isvc.Generation
	if status.Phase == isvc.Status.Phase &&
		status.Endpoint == isvc.Status.Endpoint &&
		status.ReadyReplicas == isvc.Status.ReadyReplicas &&
		status.CurrentReplicas == isvc.Status.CurrentReplicas &&
		status.Message == isvc.Status.Message &&
		status.LastScaleReason == isvc.Status.LastScaleReason {
		return nil
	}
	return c.UpdateInferenceServiceCRDStatus(ctx, namespace, isvc.Name, status)
}

// reconcileExternalInference 探测外部推理端点（例如宿主机 GPU 上的真实 vLLM）
func reconcileExternalInference(ctx context.Context, c *Client, namespace string, isvc *InferenceService, healthPath string) error {
	endpoint := strings.TrimRight(isvc.Spec.Endpoint, "/")
	status := InferenceServiceStatus{
		Endpoint:           endpoint,
		ObservedGeneration: isvc.Generation,
	}
	if endpoint == "" {
		status.Phase = "Failed"
		status.Message = "external backend requires spec.endpoint"
	} else if err := probeHTTP(ctx, endpoint+healthPath, 1500*time.Millisecond); err != nil {
		status.Phase = "Degraded"
		status.Message = fmt.Sprintf("health check failed: %v", err)
	} else {
		status.Phase = "Running"
		status.ReadyReplicas = 1
		status.CurrentReplicas = 1
		status.Message = fmt.Sprintf("external endpoint healthy (version=%s, engine=%s)", isvc.Spec.ModelVersion, isvc.Spec.Engine)
	}
	if status.Phase == isvc.Status.Phase && status.Endpoint == isvc.Status.Endpoint &&
		status.ReadyReplicas == isvc.Status.ReadyReplicas && status.CurrentReplicas == isvc.Status.CurrentReplicas &&
		status.Message == isvc.Status.Message {
		return nil
	}
	return c.UpdateInferenceServiceCRDStatus(ctx, namespace, isvc.Name, &status)
}

func probeHTTP(ctx context.Context, url string, timeout time.Duration) error {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	// 集群内探针允许私网地址（Pod/Node/Service 均为私网），但仍拒绝链路本地/元数据与重定向
	resp, err := util.NewSafeHTTPClient(timeout, true).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func reconcileK8sInference(ctx context.Context, c *Client, namespace string, isvc *InferenceService, healthPath string, stats TrafficStatsProvider, state *inferenceScaleState) (*InferenceServiceStatus, error) {
	id := InferenceIDOf(isvc)
	name := isvc.Name
	port := isvc.Spec.Port
	if port <= 0 {
		port = defaultInferencePort
	}
	port = normalizePort(port)

	// 1) 确保 Service（NodePort 便于宿主机网关访问 kind 内推理 Pod；ClusterIP 供集群内访问）
	svc, err := c.ensureInferenceService(ctx, namespace, isvc, name, port)
	if err != nil {
		return nil, err
	}
	// 2) 确保 Deployment（模板 hash 变化触发滚动更新）
	deploy, err := c.ensureInferenceDeployment(ctx, namespace, isvc, name, id, port, healthPath)
	if err != nil {
		return nil, err
	}
	// 3) 自定义弹性伸缩：基于网关延迟/并发 + 推理引擎 `/metrics` 的 KV Cache/显存信号
	if isvc.Spec.Autoscaling.Enabled {
		if err := c.applyInferenceAutoscaling(ctx, namespace, isvc, deploy, stats, state); err != nil {
			log.Printf("inference controller: autoscale %s: %v", isvc.Name, err)
		} else {
			deploy, _ = c.clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		}
	} else {
		// 非自动伸缩：spec.replicas 变更时同步副本数（用 annotation 记录上次应用的期望值）
		desired := clampReplicas(isvc.Spec.Replicas, isvc.Spec.MinReplicas, isvc.Spec.MaxReplicas)
		if deploy.Annotations[annotationDesiredRepl] != strconv.Itoa(int(desired)) {
			updated := deploy.DeepCopy()
			if deploy.Spec.Replicas == nil || *deploy.Spec.Replicas != desired {
				updated.Spec.Replicas = &desired
			}
			if updated.Annotations == nil {
				updated.Annotations = map[string]string{}
			}
			updated.Annotations[annotationDesiredRepl] = strconv.Itoa(int(desired))
			if newDeploy, err := c.clientset.AppsV1().Deployments(namespace).Update(ctx, updated, metav1.UpdateOptions{}); err == nil {
				deploy = newDeploy
			}
		}
	}

	// 4) 端点解析：NodePort 用节点 InternalIP（宿主机可达），ClusterIP 用集群 DNS
	endpoint := ""
	if svc.Spec.Type == corev1.ServiceTypeNodePort {
		nodePort := actualNodePort(svc, port)
		nodeIP := firstNodeInternalIP(ctx, c)
		if nodeIP == "" {
			nodeIP = "127.0.0.1"
		}
		endpoint = fmt.Sprintf("http://%s:%d", nodeIP, nodePort)
	} else {
		endpoint = fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", svc.Name, namespace, svc.Spec.Ports[0].Port)
	}

	ready := deploy.Status.ReadyReplicas
	current := int32(1)
	if deploy.Spec.Replicas != nil {
		current = *deploy.Spec.Replicas
	}
	phase := "Pending"
	message := fmt.Sprintf("deployment %s: ready %d/%d, version %s", name, ready, current, isvc.Spec.ModelVersion)
	if ready > 0 {
		phase = "Running"
	} else if deploy.Status.UnavailableReplicas > 0 && deploy.Status.Replicas > 0 {
		phase = "Degraded"
	}
	if phase != "Running" && isvc.Status.Phase == "Running" && ready == 0 {
		phase = "Degraded"
	}
	status := &InferenceServiceStatus{
		Phase:              phase,
		Endpoint:           endpoint,
		ReadyReplicas:      ready,
		CurrentReplicas:    current,
		Message:            message,
		LastScaleReason:    isvc.Status.LastScaleReason,
		ObservedGeneration: isvc.Generation,
	}
	return status, nil
}

// defaultInferenceHealthPath 按推理引擎选择默认就绪/存活探针路径：
// Triton/MLP 服务使用 v2 就绪探针，vLLM/OpenAI 兼容服务保持 /health 兼容既有服务。
func defaultInferenceHealthPath(engine string) string {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "triton", "mlp", "pytorch_mlp":
		return "/v2/health/ready"
	default:
		return "/health"
	}
}

func normalizePort(p int32) int32 {
	if p <= 0 || p > 65535 {
		return defaultInferencePort
	}
	return p
}

func clampReplicas(desired, min, max int32) int32 {
	if min < 1 {
		min = 1
	}
	if max < min {
		max = min
	}
	if desired <= 0 {
		desired = min
	}
	if desired < min {
		desired = min
	}
	if desired > max {
		desired = max
	}
	return desired
}

func actualNodePort(svc *corev1.Service, containerPort int32) int32 {
	for _, p := range svc.Spec.Ports {
		if p.NodePort > 0 {
			return p.NodePort
		}
	}
	_ = containerPort
	return 0
}

func firstNodeInternalIP(ctx context.Context, c *Client) string {
	nodes, err := c.clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil || len(nodes.Items) == 0 {
		return ""
	}
	for _, addr := range nodes.Items[0].Status.Addresses {
		if addr.Type == corev1.NodeInternalIP && addr.Address != "" {
			return addr.Address
		}
	}
	return ""
}

func inferenceLabels(id string) map[string]string {
	return map[string]string{
		"app":            appInferenceService,
		labelInferenceID: id,
	}
}

func (c *Client) ensureInferenceService(ctx context.Context, namespace string, isvc *InferenceService, name string, port int32) (*corev1.Service, error) {
	svcType := corev1.ServiceTypeClusterIP
	if isvc.Spec.ServiceType == "NodePort" || isvc.Spec.ServiceType == "" {
		svcType = corev1.ServiceTypeNodePort
	}
	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    inferenceLabels(InferenceIDOf(isvc)),
		},
		Spec: corev1.ServiceSpec{
			Type:     svcType,
			Selector: inferenceLabels(InferenceIDOf(isvc)),
			Ports: []corev1.ServicePort{{
				Name:       "http",
				Port:       port,
				TargetPort: intstr.FromInt32(port),
				Protocol:   corev1.ProtocolTCP,
				NodePort:   isvc.Spec.NodePort,
			}},
		},
	}
	existing, err := c.clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		// 类型或端口变化时更新
		if existing.Spec.Type != desired.Spec.Type || len(existing.Spec.Ports) == 0 || existing.Spec.Ports[0].Port != port {
			existing.Spec.Type = desired.Spec.Type
			existing.Spec.Selector = desired.Spec.Selector
			existing.Spec.Ports[0].Port = port
			existing.Spec.Ports[0].TargetPort = intstr.FromInt32(port)
			if desired.Spec.Type == corev1.ServiceTypeNodePort && desired.Spec.Ports[0].NodePort > 0 {
				existing.Spec.Ports[0].NodePort = desired.Spec.Ports[0].NodePort
			}
			return c.clientset.CoreV1().Services(namespace).Update(ctx, existing, metav1.UpdateOptions{})
		}
		return existing, nil
	}
	created, err := c.clientset.CoreV1().Services(namespace).Create(ctx, desired, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("create inference service %s: %w", name, err)
	}
	return created, nil
}

func specHash(isvc *InferenceService, port int32, healthPath string) string {
	payload := map[string]any{
		"image":        isvc.Spec.Image,
		"command":      isvc.Spec.Command,
		"args":         isvc.Spec.Args,
		"env":          isvc.Spec.Env,
		"resources":    isvc.Spec.Resources,
		"gpu":          isvc.Spec.GPUPerReplica,
		"port":         port,
		"healthPath":   healthPath,
		"modelName":    isvc.Spec.ModelName,
		"modelVersion": isvc.Spec.ModelVersion,
		"engine":       isvc.Spec.Engine,
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (c *Client) buildInferenceDeployment(ctx context.Context, namespace string, isvc *InferenceService, name, id string, port int32, healthPath string) *appsv1.Deployment {
	container := corev1.Container{
		Name:            "inference",
		Image:           isvc.Spec.Image,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Ports:           []corev1.ContainerPort{{Name: "http", ContainerPort: port, Protocol: corev1.ProtocolTCP}},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(port)}},
			InitialDelaySeconds: 2,
			PeriodSeconds:       3,
			TimeoutSeconds:      2,
			FailureThreshold:    6,
		},
		LivenessProbe: &corev1.Probe{
			ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(port)}},
			InitialDelaySeconds: 5,
			PeriodSeconds:       10,
			TimeoutSeconds:      2,
			FailureThreshold:    3,
		},
	}
	if len(isvc.Spec.Command) > 0 {
		container.Command = isvc.Spec.Command
	}
	if len(isvc.Spec.Args) > 0 {
		container.Args = isvc.Spec.Args
	}
	env := map[string]string{
		"MODEL_NAME":    isvc.Spec.ModelName,
		"MODEL_VERSION": isvc.Spec.ModelVersion,
		"PORT":          strconv.Itoa(int(port)),
	}
	for k, v := range isvc.Spec.Env {
		env[k] = v
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		container.Env = append(container.Env, corev1.EnvVar{Name: k, Value: env[k]})
	}
	requests := corev1.ResourceList{}
	limits := corev1.ResourceList{}
	for k, v := range isvc.Spec.Resources {
		q, err := resource.ParseQuantity(v)
		if err != nil {
			continue
		}
		switch k {
		case "cpu", "memory":
			requests[corev1.ResourceName(k)] = q
			limits[corev1.ResourceName(k)] = q
		case "nvidia.com/gpu":
			limits[corev1.ResourceName(k)] = q
		}
	}
	if isvc.Spec.GPUPerReplica > 0 {
		limits["nvidia.com/gpu"] = *resource.NewQuantity(int64(isvc.Spec.GPUPerReplica), resource.DecimalSI)
	}
	if len(requests) > 0 {
		container.Resources.Requests = requests
	}
	if len(limits) > 0 {
		container.Resources.Limits = limits
	}

	labels := inferenceLabels(id)
	replicas := clampReplicas(isvc.Spec.Replicas, isvc.Spec.MinReplicas, isvc.Spec.MaxReplicas)
	h := specHash(isvc, port, healthPath)
	annotations := map[string]string{
		annotationSpecHash:     h,
		annotationDesiredRepl:  strconv.Itoa(int(replicas)),
		annotationModelVersion: isvc.Spec.ModelVersion,
	}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   namespace,
			Labels:      labels,
			Annotations: annotations,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Strategy: appsv1.DeploymentStrategy{
				Type: appsv1.RollingUpdateDeploymentStrategyType,
				RollingUpdate: &appsv1.RollingUpdateDeployment{
					MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 0},
					MaxSurge:       &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: annotations},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{container}},
			},
		},
	}
}

func (c *Client) ensureInferenceDeployment(ctx context.Context, namespace string, isvc *InferenceService, name, id string, port int32, healthPath string) (*appsv1.Deployment, error) {
	desired := c.buildInferenceDeployment(ctx, namespace, isvc, name, id, port, healthPath)
	existing, err := c.clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		created, createErr := c.clientset.AppsV1().Deployments(namespace).Create(ctx, desired, metav1.CreateOptions{})
		if createErr != nil {
			return nil, fmt.Errorf("create inference deployment %s: %w", name, createErr)
		}
		return created, nil
	}
	// 模板 hash 变化（镜像/版本/参数/env 等）→ 滚动更新；保留当前副本数（由 separate scale 逻辑管理）
	if existing.Annotations[annotationSpecHash] != desired.Annotations[annotationSpecHash] || existing.Annotations[annotationModelVersion] != isvc.Spec.ModelVersion {
		updated := existing.DeepCopy()
		updated.Labels = desired.Labels
		if updated.Annotations == nil {
			updated.Annotations = map[string]string{}
		}
		updated.Annotations[annotationSpecHash] = desired.Annotations[annotationSpecHash]
		updated.Annotations[annotationModelVersion] = isvc.Spec.ModelVersion
		updated.Annotations[annotationDesiredRepl] = desired.Annotations[annotationDesiredRepl]
		updated.Spec.Template = desired.Spec.Template
		// spec.replicas 变化同时生效；否则保留自动伸缩当前副本数
		if existing.Annotations[annotationDesiredRepl] != desired.Annotations[annotationDesiredRepl] || !isvc.Spec.Autoscaling.Enabled {
			updated.Spec.Replicas = desired.Spec.Replicas
		}
		result, updateErr := c.clientset.AppsV1().Deployments(namespace).Update(ctx, updated, metav1.UpdateOptions{})
		if updateErr != nil {
			return nil, fmt.Errorf("update inference deployment %s: %w", name, updateErr)
		}
		return result, nil
	}
	return existing, nil
}

// applyInferenceAutoscaling 自定义 HPA：
// 扩容信号：p95 延迟 > targetLatencyMs、入口并发 > targetConcurrency*当前副本、或 KV Cache/显存使用率 > targetGpuCacheUsage
// 缩容信号：空闲超过 scaleDownAfterSeconds
func (c *Client) applyInferenceAutoscaling(ctx context.Context, namespace string, isvc *InferenceService, deploy *appsv1.Deployment, stats TrafficStatsProvider, state *inferenceScaleState) error {
	a := isvc.Spec.Autoscaling
	min := isvc.Spec.MinReplicas
	if min < 1 {
		min = 1
	}
	max := isvc.Spec.MaxReplicas
	if max < min {
		max = min
	}
	current := int32(1)
	if deploy.Spec.Replicas != nil {
		current = *deploy.Spec.Replicas
	}
	if current < min {
		current = min
	}
	if current > max {
		current = max
	}
	now := time.Now()
	lastScale := state.lastScale[isvc.Name]
	cooldownUp := time.Duration(a.ScaleUpCooldownSeconds) * time.Second
	if cooldownUp <= 0 {
		cooldownUp = 5 * time.Second
	}
	cooldownDown := cooldownUp
	scaleDownAfter := time.Duration(a.ScaleDownAfterSeconds) * time.Second
	if scaleDownAfter <= 0 {
		scaleDownAfter = 30 * time.Second
	}

	// 采集网关侧流量指标
	var st ModelTrafficStats
	var hasStats bool
	if stats != nil {
		st, hasStats = stats(ctx, isvc.Spec.ModelName)
	}
	// 采集推理引擎 /metrics 的 KV Cache/显存使用率（best-effort）
	gpuUsage := scrapeGPUCacheUsage(ctx, deploy, namespace, c)

	desired := current
	reason := ""
	// 扩容判断
	if current < max && now.Sub(lastScale) >= cooldownUp {
		switch {
		case a.TargetLatencyMs > 0 && hasStats && st.P95LatencyMs > float64(a.TargetLatencyMs) && st.Inflight > 0:
			desired = current + 1
			reason = fmt.Sprintf("scale up: p95=%.0fms > target=%dms (inflight=%d)", st.P95LatencyMs, a.TargetLatencyMs, st.Inflight)
		case a.TargetConcurrency > 0 && hasStats && st.Inflight > int(a.TargetConcurrency*current):
			desired = current + 1
			reason = fmt.Sprintf("scale up: inflight=%d > targetConcurrency*replicas=%d", st.Inflight, int(a.TargetConcurrency*current))
		case a.TargetGPUCacheUsage > 0 && gpuUsage > a.TargetGPUCacheUsage:
			desired = current + 1
			reason = fmt.Sprintf("scale up: gpu_cache_usage=%.2f > target=%.2f", gpuUsage, a.TargetGPUCacheUsage)
		}
	}
	// 缩容判断：空闲（无 inflight 且最近一次请求距今超过 scaleDownAfter）
	if desired == current && current > min && now.Sub(lastScale) >= cooldownDown {
		idleLongEnough := true
		if hasStats && st.Inflight > 0 {
			idleLongEnough = false
		} else if hasStats && !st.LastRequestAt.IsZero() && now.Sub(st.LastRequestAt) < scaleDownAfter {
			idleLongEnough = false
		}
		if idleLongEnough && now.Sub(lastScale) >= cooldownDown {
			desired = current - 1
			reason = fmt.Sprintf("scale down: idle for %ds, replicas %d -> %d", int(scaleDownAfter.Seconds()), current, desired)
		}
	}
	if desired == current {
		return nil
	}
	scale, err := c.clientset.AppsV1().Deployments(namespace).GetScale(ctx, deploy.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	scale.Spec.Replicas = desired
	if _, err := c.clientset.AppsV1().Deployments(namespace).UpdateScale(ctx, deploy.Name, scale, metav1.UpdateOptions{}); err != nil {
		return err
	}
	state.lastScale[isvc.Name] = now
	log.Printf("inference autoscaler: %s %s", isvc.Name, reason)
	// 记录最近一次伸缩原因：直接基于当前对象状态副本写回，UpdateInferenceServiceCRDStatus
	// 内部已做 Get 合并，无需在此重复 GetInferenceServiceCRD。
	statusCopy := isvc.Status
	statusCopy.LastScaleReason = reason
	_ = c.UpdateInferenceServiceCRDStatus(ctx, namespace, isvc.Name, &statusCopy)
	return nil
}

// scrapeGPUCacheUsage 从推理引擎 /metrics 读取 vllm:gpu_cache_usage_perc（无指标返回 0）
// NodePort 模式：节点 IP + NodePort 直连（集群内可访问）
// ClusterIP 模式：Pod IP 直连（ClusterIP 不可经节点 IP 直连，需通过 Pod IP 访问）
func scrapeGPUCacheUsage(ctx context.Context, deploy *appsv1.Deployment, namespace string, c *Client) float64 {
	svcName := deploy.Name
	svc, err := c.clientset.CoreV1().Services(namespace).Get(ctx, svcName, metav1.GetOptions{})
	if err != nil || len(svc.Spec.Ports) == 0 {
		return 0
	}
	port := svc.Spec.Ports[0].Port

	var host string
	if svc.Spec.Type == corev1.ServiceTypeNodePort {
		// NodePort：节点 IP + NodePort
		port = svc.Spec.Ports[0].NodePort
		host = firstNodeInternalIP(ctx, c)
	} else {
		// ClusterIP：通过 Pod IP 直连（ListPods 按 deployment label 反查）
		pods, err := c.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: "app=" + deploy.Name,
		})
		if err != nil || len(pods.Items) == 0 {
			return 0
		}
		host = pods.Items[0].Status.PodIP
	}
	if host == "" || port <= 0 {
		return 0
	}
	url := fmt.Sprintf("http://%s:%d/metrics", host, port)
	return fetchGauge(ctx, url, "vllm:gpu_cache_usage_perc")
}

func fetchGauge(ctx context.Context, url, metric string) float64 {
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return 0
	}
	resp, err := util.NewSafeHTTPClient(1500*time.Millisecond, true).Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0
	}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		if idx := strings.IndexByte(name, '{'); idx >= 0 {
			name = name[:idx]
		}
		if name == metric {
			v, err := strconv.ParseFloat(fields[1], 64)
			if err == nil {
				return v
			}
		}
	}
	return 0
}
