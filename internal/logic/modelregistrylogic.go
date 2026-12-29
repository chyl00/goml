package logic

import (
	"context"
	"fmt"
	"strings"

	"base/internal/mlflow"
	"base/internal/svc"
	"base/internal/types"
)

// ModelRegistryLogic 承载模型资产域（modelasset-service）的 MLflow Model Registry 业务：
// 模型注册、注册模型/版本列表与 Stage 生命周期流转。
// 从 TrainingLogic 拆出，使 modelasset 角色不依赖训练任务编排逻辑。
type ModelRegistryLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewModelRegistryLogic 构造 ModelRegistryLogic
func NewModelRegistryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ModelRegistryLogic {
	return &ModelRegistryLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ModelRegistryLogic) requireMLflow() error {
	if l.svcCtx.MLflow == nil {
		return ErrMLflowUnavailable
	}
	return nil
}

// requireMLflowAdmin MLflow 全局 Registry 元数据属于平台级共享资产，仅 admin 可读写
func (l *ModelRegistryLogic) requireMLflowAdmin(action string) error {
	if !isAdminRequest(l.ctx) {
		return fmt.Errorf("%w: mlflow %s requires admin", ErrForbidden, action)
	}
	return nil
}

// ---- MLflow Model Registry（模型元数据）----

// RegisterModel 从训练 Run 注册模型版本（MLflow 共享 Registry 仅 admin 可写）
func (l *ModelRegistryLogic) RegisterModel(req *types.RegisterModelReq) (*mlflow.ModelVersion, error) {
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
func (l *ModelRegistryLogic) ListModels(name string) ([]mlflow.RegisteredModel, error) {
	if err := l.requireMLflowAdmin("list registered models"); err != nil {
		return nil, err
	}
	if err := l.requireMLflow(); err != nil {
		return nil, err
	}
	return l.svcCtx.MLflow.SearchRegisteredModels(l.ctx, name)
}

// ListModelVersions 查询某个模型的全部版本（可按 stage 过滤：Staging/Production/Archived/None；仅 admin）
func (l *ModelRegistryLogic) ListModelVersions(name, stage string) ([]mlflow.ModelVersion, error) {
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
func (l *ModelRegistryLogic) TransitionStage(name, version string, body *types.TransitionStageBody) (*mlflow.ModelVersion, error) {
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
