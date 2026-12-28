// 阶段 B：ML 工作负载平台业务逻辑 —— 训练任务 + MLflow 实验/模型元数据
package logic

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v2"

	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/internal/util"
)

// ErrMLflowUnavailable MLflow 未配置或不可达（handler 映射 503）
var ErrMLflowUnavailable = errors.New("mlflow unavailable")

// ErrInvalidArgument 参数校验失败（handler 映射 422）
var ErrInvalidArgument = errors.New("invalid argument")

// validateTrainingConfig 校验训练 YAML 超参与微调协议字段范围（dry-run，提交即拒绝非法配置）。
// 支持 finetune_type: full | sft | lora | qlora | rlhf；lora_rank/lora_alpha 仅 LoRA/QLoRA 使用。
func validateTrainingConfig(cfg map[string]any) error {
	if v, ok := cfg["lr"]; ok {
		lr, ok := toFloat64(v)
		if !ok || lr <= 0 || lr > 1 {
			return fmt.Errorf("%w: lr must be in (0, 1], got %v", ErrInvalidArgument, v)
		}
	}
	if v, ok := cfg["epochs"]; ok {
		epochs, ok := toInt64(v)
		if !ok || epochs < 1 || epochs > 1000 {
			return fmt.Errorf("%w: epochs must be in [1, 1000], got %v", ErrInvalidArgument, v)
		}
	}
	if v, ok := cfg["batch_size"]; ok {
		bs, ok := toInt64(v)
		if !ok || bs < 1 || bs > 65536 {
			return fmt.Errorf("%w: batch_size must be in [1, 65536], got %v", ErrInvalidArgument, v)
		}
	}
	if v, ok := cfg["finetune_type"]; ok {
		ft := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
		switch ft {
		case "full", "sft", "lora", "qlora", "rlhf":
		default:
			return fmt.Errorf("%w: finetune_type must be one of full/sft/lora/qlora/rlhf, got %v", ErrInvalidArgument, v)
		}
	}
	if v, ok := cfg["lora_rank"]; ok {
		rank, ok := toInt64(v)
		if !ok || rank < 1 || rank > 1024 {
			return fmt.Errorf("%w: lora_rank must be in [1, 1024], got %v", ErrInvalidArgument, v)
		}
	}
	if v, ok := cfg["lora_alpha"]; ok {
		alpha, ok := toInt64(v)
		if !ok || alpha < 1 || alpha > 4096 {
			return fmt.Errorf("%w: lora_alpha must be in [1, 4096], got %v", ErrInvalidArgument, v)
		}
	}
	return nil
}

// TrainingLogic 封装训练任务与 MLflow 元数据相关业务方法
type TrainingLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewTrainingLogic 构造 TrainingLogic
func NewTrainingLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TrainingLogic {
	return &TrainingLogic{ctx: ctx, svcCtx: svcCtx}
}

// trainingNamespace 训练 CRD 目标命名空间：training.namespace 优先，空则复用 k8s.namespace
func (l *TrainingLogic) trainingNamespace() string {
	if ns := l.svcCtx.Config.Training.Namespace; ns != "" {
		return ns
	}
	if ns := l.svcCtx.Config.K8s.Namespace; ns != "" {
		return ns
	}
	return "default"
}

// Submit 提交训练任务：
// 1) 参数默认值收敛 2) MLflow 创建实验/Run（失败降级）3) 落 PG Pending（幂等）
// 4) 后台 dispatch 循环下发 TrainingJob CRD → Training Controller 创建 worker Jobs
func (l *TrainingLogic) Submit(req *types.SubmitTrainingReq) (*types.TrainingJobResp, int, error) {
	if req.ID == "" {
		return nil, 422, errors.New("id is required")
	}
	req.Submitter = actorSubmitter(l.ctx, req.Submitter)
	// 幂等快速路径：已存在直接返回（HTTP 200）；须在配额/配置校验前，
	// 避免重复提交已存在任务时被配额或变更后的配置误拒。
	if existing, err := l.svcCtx.Store.GetTrainingJob(l.ctx, req.ID); err == nil {
		if !actorCanAccessOwner(l.ctx, existing.Submitter) {
			return nil, 403, fmt.Errorf("%w: training job %s belongs to another submitter", ErrForbidden, req.ID)
		}
		return convertTrainingJob(existing), 200, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, 500, err
	}
	req.Image = defaultTrainingImageFor(l.svcCtx.Config, req.Image)
	if req.Workers <= 0 {
		req.Workers = 1
	}
	if req.Workers > 100 {
		return nil, 422, fmt.Errorf("%w: workers must be <= 100", ErrInvalidArgument)
	}
	timeout, err := resolveTrainingTimeout(l.svcCtx.Config, req.TimeoutSeconds)
	if err != nil {
		return nil, 422, err
	}
	req.TimeoutSeconds = timeout
	req.BackoffLimit = resolveTrainingBackoff(l.svcCtx.Config, req.BackoffLimit)
	req.ExperimentName = defaultTrainingExperimentName(l.svcCtx.Config, req.ExperimentName)
	if req.GPUPerWorker < 0 {
		req.GPUPerWorker = 0
	}

	// 租户配额检查：submitter 的 Running 训练任务数不超过配额
	if l.svcCtx.Config.Quota.SubmitQuota != nil {
		if limit, ok := l.svcCtx.Config.Quota.SubmitQuota[req.Submitter]; ok && limit > 0 {
			if err := l.checkTrainingQuota(l.ctx, req.Submitter, limit); err != nil {
				return nil, 429, fmt.Errorf("quota exceeded: %w", err)
			}
		}
	}

	// 提交前配置校验（dry-run）：解析 YAML config，校验关键字段范围
	var cfg map[string]any
	if req.Config != "" {
		if err := yaml.Unmarshal([]byte(req.Config), &cfg); err != nil {
			return nil, 422, fmt.Errorf("%w: config YAML parse error: %v", ErrInvalidArgument, err)
		}
		if err := validateTrainingConfig(cfg); err != nil {
			return nil, 422, err
		}
	}

	// MLflow：预创建实验与 Run，Run ID 注入训练 Pod，实现平台任务 ↔ 实验追踪关联
	expID, runID := "", ""
	if l.svcCtx.MLflow != nil {
		exp, err := l.svcCtx.MLflow.GetOrCreateExperiment(l.ctx, req.ExperimentName)
		if err != nil {
			log.Printf("training %s: mlflow experiment failed (degraded): %v", req.ID, err)
		} else {
			expID = exp.ExperimentID
			runName := req.Name
			if runName == "" {
				runName = req.ID
			}
			tags := map[string]string{
				"training_job_id": req.ID,
				"submitter":       req.Submitter,
				"workers":         strconv.Itoa(req.Workers),
				"experiment_name": req.ExperimentName,
			}
			// 把微调类型/基座/数据集写入 MLflow tags，便于按微调协议筛选与对比 Run。
			for _, key := range []string{"finetune_type", "base_model", "dataset_id"} {
				if v, ok := cfg[key]; ok && fmt.Sprint(v) != "" {
					tags[key] = fmt.Sprint(v)
				}
			}
			id, err := l.svcCtx.MLflow.CreateRun(l.ctx, expID, runName, tags)
			if err != nil {
				log.Printf("training %s: mlflow create run failed (degraded): %v", req.ID, err)
			} else {
				runID = id
			}
		}
	}

	t := &model.TrainingJob{
		ID:                 req.ID,
		Name:               req.Name,
		Image:              req.Image,
		Command:            req.Command,
		Config:             req.Config,
		Workers:            req.Workers,
		GPUPerWorker:       req.GPUPerWorker,
		Resources:          req.Resources,
		TimeoutSeconds:     req.TimeoutSeconds,
		BackoffLimit:       req.BackoffLimit,
		Resume:             req.Resume,
		Spot:               req.Spot,
		CheckpointS3URI:    req.CheckpointS3URI,
		ExperimentName:     req.ExperimentName,
		MLflowExperimentID: expID,
		MLflowRunID:        runID,
		ModelName:          req.ModelName,
		Phase:              model.PhasePending,
		Submitter:          req.Submitter,
	}
	if err := l.svcCtx.Store.CreateTrainingJob(l.ctx, t); err != nil {
		return nil, 500, err
	}
	created, err := l.svcCtx.Store.GetTrainingJob(l.ctx, req.ID)
	if err != nil {
		return nil, 500, err
	}
	return convertTrainingJob(created), 201, nil
}

// GetTrainingJob 查训练任务详情
func (l *TrainingLogic) GetTrainingJob(id string) (*types.TrainingJobResp, error) {
	t, err := l.svcCtx.Store.GetTrainingJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "training job "+id); err != nil {
		return nil, err
	}
	resp := convertTrainingJob(t)
	// 错误自动诊断：phase=Failed 时解析 message 匹配诊断规则
	if t.Phase == "Failed" && t.Message != "" {
		resp.Diagnosis = diagnoseTrainingError(t.Message, t.Config)
	}
	return resp, nil
}

// checkTrainingQuota 检查 submitter 的 Running 训练任务数是否超过配额。
// 分页遍历全部 Running 任务（单页 limit 归一化上限 200），避免大表下截断漏计（审计 P1-5）。
func (l *TrainingLogic) checkTrainingQuota(ctx context.Context, submitter string, limit int) error {
	const pageSize = 200
	const maxScan = 1000000
	count := 0
	for offset := 0; offset < maxScan; offset += pageSize {
		jobs, err := l.svcCtx.Store.ListTrainingJobs(ctx, "Running", pageSize, offset)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			if j.Submitter == submitter {
				count++
			}
		}
		if len(jobs) < pageSize {
			break
		}
	}
	if count >= limit {
		return fmt.Errorf("submitter %s has %d running training jobs, quota limit is %d", submitter, count, limit)
	}
	return nil
}

// diagnoseTrainingError 从失败 message + config 匹配诊断规则
func diagnoseTrainingError(message, config string) *types.TrainingDiagnosis {
	d := &types.TrainingDiagnosis{}
	msg := strings.ToLower(message)

	// GPU OOM
	if strings.Contains(msg, "out of memory") || strings.Contains(msg, "oom") ||
		strings.Contains(msg, "cuda error") {
		d.LikelyCause = "GPU memory exceeded (OOM)"
		d.Suggestion = "Reduce batch_size, reduce model hidden size, or enable gradient checkpointing"
		d.MatchedKeywords = []string{"oom", "out of memory", "cuda error"}
		return d
	}
	// NCCL timeout
	if strings.Contains(msg, "nccl") || strings.Contains(msg, "timeout") ||
		strings.Contains(msg, "connection refused") {
		d.LikelyCause = "NCCL communication timeout (DDP worker 间通信失败)"
		d.Suggestion = "Check worker Pod network; ensure podAffinity keeps workers on same node; verify MASTER_ADDR is reachable"
		d.MatchedKeywords = []string{"nccl", "timeout", "connection refused"}
		return d
	}
	// 数据加载失败
	if strings.Contains(msg, "no such file") || strings.Contains(msg, "not found") ||
		strings.Contains(msg, "dataset") {
		d.LikelyCause = "Dataset not found or corrupted"
		d.Suggestion = "Verify data_prepare step completed; check MinIO bucket/key path in config"
		d.MatchedKeywords = []string{"no such file", "not found", "dataset"}
		return d
	}
	// 配置错误
	if strings.Contains(msg, "config") || strings.Contains(msg, "yaml") ||
		strings.Contains(msg, "parse") {
		d.LikelyCause = "Training config YAML parse error"
		d.Suggestion = "Check config syntax; validate lr/epochs/batch_size ranges before submit"
		d.MatchedKeywords = []string{"config", "yaml", "parse"}
		return d
	}
	// 默认
	d.LikelyCause = "Unknown failure"
	d.Suggestion = "Check K8s Job logs for detailed error: kubectl logs <pod-name>"
	d.MatchedKeywords = []string{message}
	return d
}

// ListTrainingJobs 分页列表（phase 过滤）
func (l *TrainingLogic) ListTrainingJobs(phase, limitStr, offsetStr string) ([]*types.TrainingJobResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	limit = util.NormalizeListLimit(limit)
	offset, _ := strconv.Atoi(offsetStr)
	if offset < 0 {
		offset = 0
	}
	jobs, err := l.svcCtx.Store.ListTrainingJobs(l.ctx, phase, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*types.TrainingJobResp, 0, len(jobs))
	for _, j := range jobs {
		if !actorCanAccessOwner(l.ctx, j.Submitter) {
			continue
		}
		out = append(out, convertTrainingJob(j))
	}
	return out, nil
}

// CancelTrainingJob 取消训练任务：清理 K8s 资源 + 状态置 Cancelled（幂等）
func (l *TrainingLogic) CancelTrainingJob(id string) (*types.TrainingJobResp, error) {
	t, err := l.svcCtx.Store.GetTrainingJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "training job "+id); err != nil {
		return nil, err
	}
	if t.Phase.IsTerminal() {
		return convertTrainingJob(t), nil
	}
	// cancel_requested 标志必须先落库：对账循环按它扫描未清理的取消任务。
	// 失败时不得置终态，否则产生"终态但未标记取消"的脏数据，对账漏扫、资源泄漏。
	if err := l.svcCtx.Store.RequestCancelTrainingJob(l.ctx, id); err != nil {
		return nil, fmt.Errorf("request cancel training job %s: %w", id, err)
	}
	// 落库成功后再清理 K8s 资源：清理失败时保留非终态 + cancel_requested=true 并返回错误，
	// 由对账循环扫描 ListCancellingTrainingJobs 重试清理，避免"终态但资源残留"。
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.DeleteTrainingJobResources(l.ctx, l.trainingNamespace(), t.ID); err != nil {
			return nil, fmt.Errorf("cleanup training job resources before cancel: %w", err)
		}
	}
	if _, err := l.svcCtx.Store.UpdateTrainingJobStatus(l.ctx, id, model.PhaseCancelled, "cancelled by user"); err != nil {
		return nil, err
	}
	updated, err := l.svcCtx.Store.GetTrainingJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return convertTrainingJob(updated), nil
}

// RetryTrainingJob 手动重试失败任务：清理旧资源，重置 Pending（复用同一 MLflow Run，配合 checkpoint 续训）
func (l *TrainingLogic) RetryTrainingJob(id string) (*types.TrainingJobResp, error) {
	t, err := l.svcCtx.Store.GetTrainingJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "training job "+id); err != nil {
		return nil, err
	}
	// 先校验状态：仅 Failed/Cancelled/TimedOut 可重试。store.RetryTrainingJob 内部也校验，
	// 但必须先于 K8s 资源清理——否则对 Running/Pending 任务先删资源再校验失败，资源丢失且状态卡死。
	if t.Phase != model.PhaseFailed && t.Phase != model.PhaseCancelled && t.Phase != model.PhaseTimedOut {
		return nil, fmt.Errorf("training job %s phase=%s: only Failed/Cancelled/TimedOut can retry", id, t.Phase)
	}
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.DeleteTrainingJobResources(l.ctx, l.trainingNamespace(), t.ID); err != nil {
			return nil, fmt.Errorf("cleanup training job resources before retry: %w", err)
		}
	}
	if err := l.svcCtx.Store.RetryTrainingJob(l.ctx, id); err != nil {
		return nil, err
	}
	updated, err := l.svcCtx.Store.GetTrainingJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return convertTrainingJob(updated), nil
}

// ---- MLflow 实验追踪（平台 API 代理）----

func (l *TrainingLogic) requireMLflow() error {
	if l.svcCtx.MLflow == nil {
		return ErrMLflowUnavailable
	}
	return nil
}

// requireMLflowAdmin MLflow 全局 Registry 元数据属于平台级共享资产，仅 admin 可读写
// （短期 P0 止血：防止通过共享 Registry 跨租户读取/篡改他人模型版本；租户级 Registry 归 P1）。
func (l *TrainingLogic) requireMLflowAdmin(action string) error {
	if !isAdminRequest(l.ctx) {
		return fmt.Errorf("%w: mlflow %s requires admin", ErrForbidden, action)
	}
	return nil
}

// mlflowActorScope 是 MLflow 代理接口的租户归属视图：
//   - 无 claims 内部调用 / admin：unrestricted=true 全量放行；
//   - 普通用户：仅允许其 TrainingJob 绑定的实验/Run，或 Run 标签 submitter 等于自身 subject 的 Run。
//     历史无归属/标签不匹配的运行默认拒绝（fail-closed）。
type mlflowActorScope struct {
	unrestricted bool
	subject      string
	expIDs       map[string]bool
	runIDs       map[string]bool
}

func (l *TrainingLogic) mlflowScope() (*mlflowActorScope, error) {
	subject, admin, ok := actorIdentity(l.ctx)
	scope := &mlflowActorScope{
		unrestricted: !ok || admin,
		subject:      strings.TrimSpace(subject),
		expIDs:       map[string]bool{},
		runIDs:       map[string]bool{},
	}
	if scope.unrestricted {
		return scope, nil
	}
	if l.svcCtx.Store == nil || scope.subject == "" {
		return scope, nil
	}
	const pageSize = 200
	for offset := 0; offset < 1000000; offset += pageSize {
		jobs, err := l.svcCtx.Store.ListTrainingJobs(l.ctx, "", pageSize, offset)
		if err != nil {
			return nil, err
		}
		for _, j := range jobs {
			if j == nil || strings.TrimSpace(j.Submitter) != scope.subject {
				continue
			}
			if id := strings.TrimSpace(j.MLflowExperimentID); id != "" {
				scope.expIDs[id] = true
			}
			if id := strings.TrimSpace(j.MLflowRunID); id != "" {
				scope.runIDs[id] = true
			}
		}
		if len(jobs) < pageSize {
			break
		}
	}
	return scope, nil
}

func (s *mlflowActorScope) allowsExperiment(expID string) bool {
	if s == nil || s.unrestricted {
		return true
	}
	return s.expIDs[strings.TrimSpace(expID)]
}

func (s *mlflowActorScope) allowsRun(run *mlflow.Run) bool {
	if s == nil || s.unrestricted {
		return true
	}
	if run == nil {
		return false
	}
	if s.runIDs[strings.TrimSpace(run.RunID)] {
		return true
	}
	return s.subject != "" && strings.TrimSpace(run.Tags["submitter"]) == s.subject
}

// ListExperiments 列出 MLflow 实验（普通用户仅返回自己训练任务关联的实验）
func (l *TrainingLogic) ListExperiments() ([]mlflow.Experiment, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	scope, err := l.mlflowScope()
	if err != nil {
		return nil, err
	}
	exps, err := l.svcCtx.MLflow.ListExperiments(l.ctx)
	if err != nil {
		return nil, err
	}
	if scope.unrestricted {
		return exps, nil
	}
	out := make([]mlflow.Experiment, 0)
	for _, e := range exps {
		if scope.allowsExperiment(e.ExperimentID) {
			out = append(out, e)
		}
	}
	return out, nil
}

// ListRuns 列出实验下的运行（普通用户需实验归属自身，并过滤掉混入同实验的他人 Run）
func (l *TrainingLogic) ListRuns(expID, limitStr string) ([]mlflow.Run, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	scope, err := l.mlflowScope()
	if err != nil {
		return nil, err
	}
	if !scope.allowsExperiment(expID) {
		return nil, fmt.Errorf("%w: mlflow experiment %s belongs to another user", ErrForbidden, expID)
	}
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	runs, err := l.svcCtx.MLflow.SearchRuns(l.ctx, expID, limit)
	if err != nil {
		return nil, err
	}
	if scope.unrestricted {
		return runs, nil
	}
	out := make([]mlflow.Run, 0, len(runs))
	for i := range runs {
		if scope.allowsRun(&runs[i]) {
			out = append(out, runs[i])
		}
	}
	return out, nil
}

// GetRun 查询单个 Run 详情 + 指标历史曲线（归属校验通过后才拉取指标历史，避免跨租户泄露）
func (l *TrainingLogic) GetRun(runID string) (*types.RunDetailResp, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	scope, err := l.mlflowScope()
	if err != nil {
		return nil, err
	}
	run, err := l.svcCtx.MLflow.GetRun(l.ctx, runID)
	if err != nil {
		return nil, err
	}
	if !scope.allowsRun(run) {
		return nil, fmt.Errorf("%w: mlflow run %s belongs to another user", ErrForbidden, runID)
	}
	resp := &types.RunDetailResp{Run: *run, History: map[string][]mlflow.MetricPoint{}}
	// 各指标历史相互独立：有界并发拉取（最多 6 个在途），显著缩短多指标 Run 的详情延迟。
	const maxConcurrentHistory = 6
	keys := make([]string, 0, len(run.Metrics))
	for key := range run.Metrics {
		keys = append(keys, key)
	}
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		sem = make(chan struct{}, maxConcurrentHistory)
	)
	for _, key := range keys {
		wg.Add(1)
		go func(metricKey string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			pts, err := l.svcCtx.MLflow.GetMetricHistory(l.ctx, runID, metricKey)
			if err != nil {
				log.Printf("run %s: metric history %s: %v", runID, metricKey, err)
				return
			}
			mu.Lock()
			resp.History[metricKey] = pts
			mu.Unlock()
		}(key)
	}
	wg.Wait()
	return resp, nil
}

// CompareRuns 对比实验下的多个 Run（runIDs 逗号分隔；为空则取实验最近 20 个 Run）。
// 普通用户要求实验属于自身且每个显式请求的 Run 均归属自身，否则 403；空 runIDs 时过滤他人 Run。
func (l *TrainingLogic) CompareRuns(expID, runIDs string) ([]mlflow.Run, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	scope, err := l.mlflowScope()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(runIDs) == "" {
		if !scope.allowsExperiment(expID) {
			return nil, fmt.Errorf("%w: mlflow experiment %s belongs to another user", ErrForbidden, expID)
		}
		runs, err := l.svcCtx.MLflow.SearchRuns(l.ctx, expID, 20)
		if err != nil {
			return nil, err
		}
		if scope.unrestricted {
			return runs, nil
		}
		out := make([]mlflow.Run, 0, len(runs))
		for i := range runs {
			if scope.allowsRun(&runs[i]) {
				out = append(out, runs[i])
			}
		}
		return out, nil
	}
	if expID != "" && !scope.allowsExperiment(expID) {
		return nil, fmt.Errorf("%w: mlflow experiment %s belongs to another user", ErrForbidden, expID)
	}
	out := make([]mlflow.Run, 0)
	for _, id := range strings.Split(runIDs, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		run, err := l.svcCtx.MLflow.GetRun(l.ctx, id)
		if err != nil {
			log.Printf("compare run %s: %v", id, err)
			continue
		}
		if !scope.allowsRun(run) {
			return nil, fmt.Errorf("%w: mlflow run %s belongs to another user", ErrForbidden, id)
		}
		out = append(out, *run)
	}
	if len(out) == 0 {
		return nil, store.ErrNotFound
	}
	return out, nil
}

// ---- MLflow Model Registry（模型元数据）----

// RegisterModel 从训练 Run 注册模型版本（MLflow 共享 Registry 仅 admin 可写）
func (l *TrainingLogic) RegisterModel(req *types.RegisterModelReq) (*mlflow.ModelVersion, error) {
	if err := l.requireMLflowAdmin("register model"); err != nil {
		return nil, err
	}
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	if req.Name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	if req.RunID == "" && req.Source == "" {
		return nil, fmt.Errorf("%w: runId or source is required", ErrInvalidArgument)
	}
	return l.svcCtx.MLflow.CreateModelVersion(l.ctx, req.Name, req.RunID, req.Source, req.Description)
}

// ListModels 列出注册模型（name 可选过滤；共享 Registry 仅 admin 可读）
func (l *TrainingLogic) ListModels(name string) ([]mlflow.RegisteredModel, error) {
	if err := l.requireMLflowAdmin("list registered models"); err != nil {
		return nil, err
	}
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	return l.svcCtx.MLflow.SearchRegisteredModels(l.ctx, name)
}

// ListModelVersions 查询某个模型的全部版本（可按 stage 过滤：Staging/Production/Archived/None；仅 admin）
func (l *TrainingLogic) ListModelVersions(name, stage string) ([]mlflow.ModelVersion, error) {
	if err := l.requireMLflowAdmin("list model versions"); err != nil {
		return nil, err
	}
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	filter := fmt.Sprintf("name='%s'", strings.ReplaceAll(name, "'", "\\'"))
	if stage != "" {
		if !validModelStage(stage) {
			return nil, fmt.Errorf("%w: invalid stage", ErrInvalidArgument)
		}
		filter += fmt.Sprintf(" and current_stage='%s'", stage)
	}
	return l.svcCtx.MLflow.SearchModelVersions(l.ctx, filter, 100)
}

// TransitionStage 模型版本生命周期流转（Staging / Production / Archived / None；仅 admin）
func (l *TrainingLogic) TransitionStage(name, version string, body *types.TransitionStageBody) (*mlflow.ModelVersion, error) {
	if err := l.requireMLflowAdmin("transition model stage"); err != nil {
		return nil, err
	}
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	if name == "" || version == "" || body == nil || body.Stage == "" {
		return nil, fmt.Errorf("%w: name, version and stage are required", ErrInvalidArgument)
	}
	if !validModelStage(body.Stage) {
		return nil, fmt.Errorf("%w: stage must be one of Staging/Production/Archived/None", ErrInvalidArgument)
	}
	return l.svcCtx.MLflow.TransitionModelVersionStage(l.ctx, name, version, body.Stage, body.ArchiveExisting)
}

func validModelStage(stage string) bool {
	switch stage {
	case "Staging", "Production", "Archived", "None":
		return true
	}
	return false
}

func convertTrainingJob(t *model.TrainingJob) *types.TrainingJobResp {
	if t == nil {
		return nil
	}
	return &types.TrainingJobResp{
		ID: t.ID, Name: t.Name, Image: t.Image, Command: t.Command, Config: t.Config,
		Workers: t.Workers, GPUPerWorker: t.GPUPerWorker, Resources: t.Resources,
		TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
		Resume: t.Resume, Spot: t.Spot, CheckpointS3URI: t.CheckpointS3URI,
		ExperimentName: t.ExperimentName, MLflowExperimentID: t.MLflowExperimentID,
		MLflowRunID: t.MLflowRunID, ModelName: t.ModelName, ModelVersion: t.ModelVersion,
		Phase: string(t.Phase), Attempt: t.Attempt, Message: t.Message, JobName: t.JobName,
		CancelRequested: t.CancelRequested,
		Submitter:       t.Submitter, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

// toFloat64 把 YAML 解析出的 any 转为 float64（支持 int/float/string）
func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return f, err == nil
	}
	return 0, false
}

// toInt64 把 YAML 解析出的 any 转为 int64
func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		return i, err == nil
	}
	return 0, false
}

// Clone 一键克隆历史训练任务：从源任务拉全部配置，覆盖 overrides 中的差异字段
func (l *TrainingLogic) Clone(req *types.CloneTrainingReq) (*types.TrainingJobResp, int, error) {
	if req == nil || strings.TrimSpace(req.From) == "" {
		return nil, 422, fmt.Errorf("%w: from is required", ErrInvalidArgument)
	}
	src, err := l.svcCtx.Store.GetTrainingJob(l.ctx, req.From)
	if err != nil {
		return nil, 404, err
	}
	// 从源任务构造新请求
	newReq := &types.SubmitTrainingReq{
		ID:              req.ID,
		Name:            req.Name,
		Image:           src.Image,
		Command:         src.Command,
		Config:          src.Config,
		Workers:         src.Workers,
		GPUPerWorker:    src.GPUPerWorker,
		Resources:       src.Resources,
		TimeoutSeconds:  src.TimeoutSeconds,
		BackoffLimit:    src.BackoffLimit,
		Resume:          src.Resume,
		Spot:            src.Spot,
		CheckpointS3URI: src.CheckpointS3URI,
		ExperimentName:  src.ExperimentName,
		ModelName:       src.ModelName,
		Submitter:       src.Submitter,
	}
	// 覆盖 overrides 中的字段
	if req.Overrides != nil {
		if v, ok := req.Overrides["image"]; ok {
			newReq.Image = toString(v)
		}
		if v, ok := req.Overrides["command"]; ok {
			newReq.Command = toStrSlice(v)
		}
		if v, ok := req.Overrides["config"]; ok {
			newReq.Config = toString(v)
		}
		if v, ok := req.Overrides["workers"]; ok {
			if n, ok := toInt64(v); ok {
				newReq.Workers = int(n)
			}
		}
		if v, ok := req.Overrides["gpuPerWorker"]; ok {
			if n, ok := toInt64(v); ok {
				newReq.GPUPerWorker = int(n)
			}
		}
		if v, ok := req.Overrides["timeoutSeconds"]; ok {
			if n, ok := toInt64(v); ok {
				newReq.TimeoutSeconds = int32(n)
			}
		}
		if v, ok := req.Overrides["experimentName"]; ok {
			newReq.ExperimentName = toString(v)
		}
		if v, ok := req.Overrides["modelName"]; ok {
			newReq.ModelName = toString(v)
		}
	}
	return l.Submit(newReq)
}

// toString 把 any 转为 string
func toString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// toStrSlice 把 any 转为 []string
func toStrSlice(v any) []string {
	if v == nil {
		return nil
	}
	if s, ok := v.([]string); ok {
		return s
	}
	if s, ok := v.([]any); ok {
		out := make([]string, 0, len(s))
		for _, item := range s {
			out = append(out, toString(item))
		}
		return out
	}
	return nil
}
