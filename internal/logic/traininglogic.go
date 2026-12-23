// 阶段 B：ML 工作负载平台业务逻辑 —— 训练任务 + MLflow 实验/模型元数据
package logic

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// ErrMLflowUnavailable MLflow 未配置或不可达（handler 映射 503）
var ErrMLflowUnavailable = errors.New("mlflow unavailable")

// ErrInvalidArgument 参数校验失败（handler 映射 422）
var ErrInvalidArgument = errors.New("invalid argument")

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
	if req.Image == "" {
		req.Image = l.svcCtx.Config.Training.Image
	}
	if req.Image == "" {
		req.Image = l.svcCtx.Config.Training.Image
		if req.Image == "" {
			req.Image = "mini-ml-trainer:latest"
		}
	}
	if req.Workers <= 0 {
		req.Workers = 1
	}
	if req.TimeoutSeconds == 0 {
		req.TimeoutSeconds = l.svcCtx.Config.Training.TimeoutSeconds
		if req.TimeoutSeconds == 0 {
			req.TimeoutSeconds = 3600
		}
	}
	if req.TimeoutSeconds < 0 || req.TimeoutSeconds > 86400 {
		return nil, 422, fmt.Errorf("%w: timeoutSeconds must be in [0, 86400]", ErrInvalidArgument)
	}
	if req.BackoffLimit == 0 {
		req.BackoffLimit = l.svcCtx.Config.Training.DefaultBackoffLimit
		if req.BackoffLimit == 0 {
			req.BackoffLimit = 2
		}
	}
	if req.ExperimentName == "" {
		req.ExperimentName = l.svcCtx.Config.Training.ExperimentName
		if req.ExperimentName == "" {
			req.ExperimentName = "ml-platform"
		}
	}
	if req.GPUPerWorker < 0 {
		req.GPUPerWorker = 0
	}

	// 幂等快速路径：已存在直接返回（HTTP 200）
	if existing, err := l.svcCtx.Store.GetTrainingJob(l.ctx, req.ID); err == nil {
		return convertTrainingJob(existing), 200, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, 500, err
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
			id, err := l.svcCtx.MLflow.CreateRun(l.ctx, expID, runName, map[string]string{
				"training_job_id": req.ID,
				"submitter":       req.Submitter,
				"workers":         strconv.Itoa(req.Workers),
				"experiment_name": req.ExperimentName,
			})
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
	return convertTrainingJob(t), nil
}

// ListTrainingJobs 分页列表（phase 过滤）
func (l *TrainingLogic) ListTrainingJobs(phase, limitStr, offsetStr string) ([]*types.TrainingJobResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 || limit > 100 {
		limit = 20
	}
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
	if t.Phase.IsTerminal() {
		return convertTrainingJob(t), nil
	}
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.DeleteTrainingJobResources(l.ctx, l.trainingNamespace(), t.ID); err != nil {
			log.Printf("training cancel %s: cleanup k8s resources: %v", t.ID, err)
		}
	}
	// cancel_requested 标志必须先落库：对账循环按它扫描未清理的取消任务。
	// 失败时不得置终态，否则产生"终态但未标记取消"的脏数据，对账漏扫、资源泄漏。
	if err := l.svcCtx.Store.RequestCancelTrainingJob(l.ctx, id); err != nil {
		return nil, fmt.Errorf("request cancel training job %s: %w", id, err)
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
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.DeleteTrainingJobResources(l.ctx, l.trainingNamespace(), t.ID); err != nil {
			log.Printf("training retry %s: cleanup k8s resources: %v", t.ID, err)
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

// ListExperiments 列出 MLflow 实验
func (l *TrainingLogic) ListExperiments() ([]mlflow.Experiment, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	return l.svcCtx.MLflow.ListExperiments(l.ctx)
}

// ListRuns 列出实验下的运行（实验对比入口）
func (l *TrainingLogic) ListRuns(expID, limitStr string) ([]mlflow.Run, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	return l.svcCtx.MLflow.SearchRuns(l.ctx, expID, limit)
}

// GetRun 查询单个 Run 详情 + 指标历史曲线
func (l *TrainingLogic) GetRun(runID string) (*types.RunDetailResp, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	run, err := l.svcCtx.MLflow.GetRun(l.ctx, runID)
	if err != nil {
		return nil, err
	}
	resp := &types.RunDetailResp{Run: *run, History: map[string][]mlflow.MetricPoint{}}
	for key := range run.Metrics {
		pts, err := l.svcCtx.MLflow.GetMetricHistory(l.ctx, runID, key)
		if err != nil {
			log.Printf("run %s: metric history %s: %v", runID, key, err)
			continue
		}
		resp.History[key] = pts
	}
	return resp, nil
}

// CompareRuns 对比实验下的多个 Run（runIDs 逗号分隔；为空则取实验最近 20 个 Run）
func (l *TrainingLogic) CompareRuns(expID, runIDs string) ([]mlflow.Run, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(runIDs) == "" {
		return l.svcCtx.MLflow.SearchRuns(l.ctx, expID, 20)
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
		out = append(out, *run)
	}
	if len(out) == 0 {
		return nil, store.ErrNotFound
	}
	return out, nil
}

// ---- MLflow Model Registry（模型元数据）----

// RegisterModel 从训练 Run 注册模型版本
func (l *TrainingLogic) RegisterModel(req *types.RegisterModelReq) (*mlflow.ModelVersion, error) {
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

// ListModels 列出注册模型（name 可选过滤）
func (l *TrainingLogic) ListModels(name string) ([]mlflow.RegisteredModel, error) {
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	return l.svcCtx.MLflow.SearchRegisteredModels(l.ctx, name)
}

// ListModelVersions 查询某个模型的全部版本（可按 stage 过滤：Staging/Production/Archived/None）
func (l *TrainingLogic) ListModelVersions(name, stage string) ([]mlflow.ModelVersion, error) {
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

// TransitionStage 模型版本生命周期流转（Staging / Production / Archived / None）
func (l *TrainingLogic) TransitionStage(name, version string, body *types.TransitionStageBody) (*mlflow.ModelVersion, error) {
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
		Resume: t.Resume, CheckpointS3URI: t.CheckpointS3URI,
		ExperimentName: t.ExperimentName, MLflowExperimentID: t.MLflowExperimentID,
		MLflowRunID: t.MLflowRunID, ModelName: t.ModelName, ModelVersion: t.ModelVersion,
		Phase: string(t.Phase), Attempt: t.Attempt, Message: t.Message, JobName: t.JobName,
		CancelRequested: t.CancelRequested,
		Submitter:       t.Submitter, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}
