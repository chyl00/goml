package logic

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// ExperimentDataLogic 实验数据全链路关联业务逻辑
type ExperimentDataLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewExperimentDataLogic 创建 ExperimentDataLogic
func NewExperimentDataLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExperimentDataLogic {
	return &ExperimentDataLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建实验数据记录：
//   - 缺省 ID 由服务端生成，缺省 dataVersion 自动生成 dv-N；
//   - 关联模型版本时自动补齐权重路径/超参数/训练任务/批次/实验人员等全链路元数据；
//   - 自动写入 dataset / model_version / training_job / code → experiment_data 的关系映射边。
func (l *ExperimentDataLogic) Create(req types.CreateExperimentDataReq) (*model.ExperimentData, error) {
	projectID := strings.TrimSpace(req.ProjectID)
	if err := requireProjectScope(l.ctx, l.svcCtx.Store, projectID); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ID)
	if id != "" {
		if existing, err := l.svcCtx.Store.GetExperimentData(l.ctx, id); err == nil {
			// S-04：幂等重试不能越权返回/补齐他人实验记录。
			if err := requireResourceAccess(l.ctx, l.svcCtx.Store, existing.CreatedBy, existing.ProjectID, "experiment data "+existing.ID); err != nil {
				return nil, err
			}
			// P2-06：重试幂等创建时补齐可能缺失的关系边（首次写入失败后不再永久丢血缘）
			var linkedModel *model.ModelVersion
			if existing.ModelVersionID != "" {
				if mv, mvErr := l.svcCtx.Store.GetModelVersion(l.ctx, existing.ModelVersionID); mvErr == nil {
					linkedModel = mv
				}
			}
			if edges := buildExperimentLineageEdges(existing, linkedModel); len(edges) > 0 {
				if err := l.svcCtx.Store.CreateExperimentLineage(l.ctx, edges); err != nil {
					return nil, fmt.Errorf("supplement experiment lineage for %s: %w", existing.ID, err)
				}
			}
			return l.enrichOne(existing), nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	} else {
		id = generateResourceID("ed")
	}
	dataVersion := strings.TrimSpace(req.DataVersion)
	ed := &model.ExperimentData{
		ID:                   id,
		DataVersion:          dataVersion,
		SourceDataset:        strings.TrimSpace(req.SourceDataset),
		SourceDatasetVersion: strings.TrimSpace(req.SourceDatasetVersion),
		ModelVersionID:       strings.TrimSpace(req.ModelVersionID),
		WeightPath:           strings.TrimSpace(req.WeightPath),
		Hyperparams:          req.Hyperparams,
		TrainingEnv:          req.TrainingEnv,
		Experimenter:         strings.TrimSpace(req.Experimenter),
		Metrics:              req.Metrics,
		ExperimentBatch:      strings.TrimSpace(req.ExperimentBatch),
		TrainingJobID:        strings.TrimSpace(req.TrainingJobID),
		CodeVersion:          strings.TrimSpace(req.CodeVersion),
		Description:          req.Description,
		ProjectID:            projectID,
		CreatedBy:            ownershipActor(l.ctx, req.Experimenter),
	}
	// 来源数据集若命中平台数据集 ID，则校验版本存在且 ready（未填版本时回填最新版本）；
	// 未命中的自由文本视为历史/外部数据集标识，保持兼容。
	if err := l.resolveExperimentSourceDataset(ed); err != nil {
		return nil, err
	}
	autoDataVersion := dataVersion == ""
	if autoDataVersion {
		next, err := l.svcCtx.Store.NextExperimentDataNumber(l.ctx)
		if err != nil {
			return nil, err
		}
		ed.DataVersion = fmt.Sprintf("dv-%d", next)
	}

	var linkedModel *model.ModelVersion
	if ed.ModelVersionID != "" {
		mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, ed.ModelVersionID)
		if err == nil {
			// S-04：禁止关联/继承他人模型版本的权重路径与超参数。
			if accessErr := requireResourceAccess(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID, "model version "+ed.ModelVersionID); accessErr != nil {
				return nil, accessErr
			}
			linkedModel = mv
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		// 模型版本不存在时保留手填关联 ID（兼容历史数据/跨系统导入），不阻断创建。
	}
	if linkedModel != nil {
		if ed.WeightPath == "" {
			if linkedModel.WeightArchivePath != "" {
				ed.WeightPath = linkedModel.WeightArchivePath
			} else {
				ed.WeightPath = linkedModel.WeightPath
			}
		}
		if isEmptyJSONValue(ed.Hyperparams) {
			ed.Hyperparams = linkedModel.Hyperparams
		}
		if ed.TrainingJobID == "" {
			ed.TrainingJobID = linkedModel.TrainingJobID
		}
		if ed.ExperimentBatch == "" {
			ed.ExperimentBatch = linkedModel.ExperimentBatch
		}
		if ed.Experimenter == "" {
			ed.Experimenter = linkedModel.Experimenter
		}
	}

	for attempt := 0; ; attempt++ {
		err := l.svcCtx.Store.CreateExperimentData(l.ctx, ed)
		if err == nil {
			break
		}
		lower := strings.ToLower(err.Error())
		dupDataVersion := strings.Contains(lower, "uq_experiment_data_version") || (strings.Contains(lower, "duplicate key") && strings.Contains(lower, "data_version"))
		if dupDataVersion && autoDataVersion && attempt < 2 {
			// 自动 dv-N 与并发显式版本号碰撞时重新取号，避免把内部版本碰撞暴露给用户。
			next, nextErr := l.svcCtx.Store.NextExperimentDataNumber(l.ctx)
			if nextErr != nil {
				return nil, nextErr
			}
			ed.DataVersion = fmt.Sprintf("dv-%d", next)
			continue
		}
		if dupDataVersion {
			return nil, fmt.Errorf("%w: 数据版本 %s 已存在，请更换 dataVersion 或留空自动生成", ErrConflict, ed.DataVersion)
		}
		return nil, err
	}
	edges := buildExperimentLineageEdges(ed, linkedModel)
	if len(edges) > 0 {
		if err := l.svcCtx.Store.CreateExperimentLineage(l.ctx, edges); err != nil {
			// 返回错误让调用方重试：同一 ID 重跑幂等快速路径会补齐关系边，避免静默丢血缘（P2-06）。
			return nil, fmt.Errorf("create experiment lineage for %s: %w", ed.ID, err)
		}
	}
	return l.Get(id)
}

// resolveExperimentSourceDataset 校验实验数据来源数据集版本（仅当 SourceDataset 命中平台数据集 ID 时生效）。
func (l *ExperimentDataLogic) resolveExperimentSourceDataset(ed *model.ExperimentData) error {
	if ed.SourceDatasetVersion != "" && ed.SourceDataset == "" {
		return fmt.Errorf("%w: 指定 sourceDatasetVersion 时必须同时填写 sourceDataset", ErrInvalidArgument)
	}
	if ed.SourceDataset == "" {
		return nil
	}
	ds, err := l.svcCtx.Store.GetDataset(l.ctx, ed.SourceDataset)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := requireResourceAccess(l.ctx, l.svcCtx.Store, ds.CreatedBy, ds.ProjectID, "dataset "+ds.ID); err != nil {
		return err
	}
	if ed.SourceDatasetVersion == "" {
		if strings.TrimSpace(ds.LatestVersion) == "" {
			return fmt.Errorf("%w: 数据集 %s 尚未上传可用版本", ErrInvalidArgument, ds.ID)
		}
		ed.SourceDatasetVersion = strings.TrimSpace(ds.LatestVersion)
	}
	v, err := l.svcCtx.Store.GetDatasetVersion(l.ctx, ds.ID, ed.SourceDatasetVersion)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: 数据集 %s 不存在版本 %s", ErrInvalidArgument, ds.ID, ed.SourceDatasetVersion)
	}
	if err != nil {
		return err
	}
	if v.Status != "ready" {
		return fmt.Errorf("%w: 数据集 %s 版本 %s 状态为 %s，不可作为实验数据来源", ErrInvalidArgument, ds.ID, v.Version, v.Status)
	}
	return nil
}

func buildExperimentLineageEdges(ed *model.ExperimentData, linkedModel *model.ModelVersion) []*model.ExperimentLineageEdge {
	edges := []*model.ExperimentLineageEdge{}
	if ed.SourceDataset != "" {
		edges = append(edges, &model.ExperimentLineageEdge{
			SourceType: "dataset",
			SourceID:   ed.SourceDataset,
			TargetType: "experiment_data",
			TargetID:   ed.ID,
			Relation:   "derived_from",
			Metadata: map[string]any{
				"datasetVersion": ed.SourceDatasetVersion,
				"dataVersion":    ed.DataVersion,
			},
		})
	}
	if ed.ModelVersionID != "" {
		meta := map[string]any{
			"weightPath": ed.WeightPath,
		}
		if linkedModel != nil {
			meta["modelName"] = linkedModel.ModelName
			meta["version"] = linkedModel.Version
			meta["ablationGroup"] = linkedModel.AblationGroup
		}
		edges = append(edges, &model.ExperimentLineageEdge{
			SourceType: "model_version",
			SourceID:   ed.ModelVersionID,
			TargetType: "experiment_data",
			TargetID:   ed.ID,
			Relation:   "used_model",
			Metadata:   meta,
		})
	}
	if ed.TrainingJobID != "" {
		edges = append(edges, &model.ExperimentLineageEdge{
			SourceType: "training_job",
			SourceID:   ed.TrainingJobID,
			TargetType: "experiment_data",
			TargetID:   ed.ID,
			Relation:   "produced_by",
			Metadata: map[string]any{
				"experimenter":    ed.Experimenter,
				"experimentBatch": ed.ExperimentBatch,
			},
		})
	}
	if ed.CodeVersion != "" {
		edges = append(edges, &model.ExperimentLineageEdge{
			SourceType: "code",
			SourceID:   ed.CodeVersion,
			TargetType: "experiment_data",
			TargetID:   ed.ID,
			Relation:   "used_code",
			Metadata:   map[string]any{},
		})
	}
	return edges
}

// Get 按 id 查实验数据（回填关联模型版本信息）
func (l *ExperimentDataLogic) Get(id string) (*model.ExperimentData, error) {
	ed, err := l.svcCtx.Store.GetExperimentData(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireResourceAccess(l.ctx, l.svcCtx.Store, ed.CreatedBy, ed.ProjectID, "experiment data "+id); err != nil {
		return nil, err
	}
	return l.enrichOne(ed), nil
}

// List 分页查询实验数据列表（兼容旧调用）
func (l *ExperimentDataLogic) List(experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error) {
	return l.Search(model.ExperimentDataFilter{
		Experimenter: experimenter, ModelVersionID: modelVersionID, Limit: limit, Offset: offset,
	})
}

// Search 按数据版本/来源数据集/模型版本/模型名/批次/超参范围/指标范围/实验人等任意维度反向查询。
func (l *ExperimentDataLogic) Search(filter model.ExperimentDataFilter) ([]*model.ExperimentData, error) {
	if filter.HyperparamName == "" && (filter.HyperparamMin != nil || filter.HyperparamMax != nil) {
		return nil, fmt.Errorf("%w: hyperparamName is required when hyperparam range is set", ErrInvalidArgument)
	}
	if filter.HyperparamMin != nil && filter.HyperparamMax != nil && *filter.HyperparamMin > *filter.HyperparamMax {
		return nil, fmt.Errorf("%w: hyperparamMin must be <= hyperparamMax", ErrInvalidArgument)
	}
	if filter.MetricName == "" && (filter.MetricMin != nil || filter.MetricMax != nil) {
		return nil, fmt.Errorf("%w: metricName is required when metric range is set", ErrInvalidArgument)
	}
	if filter.MetricMin != nil && filter.MetricMax != nil && *filter.MetricMin > *filter.MetricMax {
		return nil, fmt.Errorf("%w: metricMin must be <= metricMax", ErrInvalidArgument)
	}
	// S-04：非 admin 用户只能查询自己创建或所属项目下的实验数据。
	subject, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if restricted {
		filter.AccessSubject = subject
	}
	items, err := l.svcCtx.Store.ListExperimentDataFiltered(l.ctx, filter)
	if err != nil {
		return nil, err
	}
	return l.enrichMany(items), nil
}

// FindByModelVersion 按模型版本 ID 反向查询关联的所有实验记录
func (l *ExperimentDataLogic) FindByModelVersion(modelVersionID string, limit int) ([]*model.ExperimentData, error) {
	return l.Search(model.ExperimentDataFilter{ModelVersionID: modelVersionID, Limit: limit})
}

// Lineage 返回某条实验数据的完整链路：基础信息 + 模型版本 + 关系映射边 + 同模型/同批次关联实验。
func (l *ExperimentDataLogic) Lineage(id string) (*types.ExperimentLineageResp, error) {
	ed, err := l.Get(id)
	if err != nil {
		return nil, err
	}
	resp := &types.ExperimentLineageResp{
		ExperimentData: toExperimentDataResp(ed),
		Relations:      []types.ExperimentLineageEdgeResp{},
		RelatedData:    []*types.ExperimentDataResp{},
	}
	if ed.ModelVersion != nil {
		resp.ModelVersion = toModelVersionResp(ed.ModelVersion)
	}
	edges, err := l.svcCtx.Store.ListExperimentLineage(l.ctx, id)
	if err != nil {
		return nil, err
	}
	for _, e := range edges {
		meta := e.Metadata
		if meta == nil {
			meta = map[string]any{}
		}
		resp.Relations = append(resp.Relations, types.ExperimentLineageEdgeResp{
			ID: e.ID, SourceType: e.SourceType, SourceID: e.SourceID,
			TargetType: e.TargetType, TargetID: e.TargetID,
			Relation: e.Relation, Metadata: meta, CreatedAt: e.CreatedAt,
		})
	}

	relatedIDs := map[string]struct{}{}
	related := []*model.ExperimentData{}
	collect := func(items []*model.ExperimentData) {
		for _, item := range items {
			if item == nil || item.ID == ed.ID {
				continue
			}
			if _, seen := relatedIDs[item.ID]; seen {
				continue
			}
			relatedIDs[item.ID] = struct{}{}
			related = append(related, item)
		}
	}
	if ed.ModelVersionID != "" {
		if items, err := l.Search(model.ExperimentDataFilter{ModelVersionID: ed.ModelVersionID, Limit: 20}); err == nil {
			collect(items)
		}
	}
	if ed.ExperimentBatch != "" {
		if items, err := l.Search(model.ExperimentDataFilter{ExperimentBatch: ed.ExperimentBatch, Limit: 20}); err == nil {
			collect(items)
		}
	}
	for _, item := range related {
		resp.RelatedData = append(resp.RelatedData, toExperimentDataResp(item))
	}
	return resp, nil
}

func (l *ExperimentDataLogic) enrichOne(ed *model.ExperimentData) *model.ExperimentData {
	if ed == nil || ed.ModelVersionID == "" {
		return ed
	}
	mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, ed.ModelVersionID)
	if err != nil {
		return ed
	}
	// 历史数据可能跨租户关联模型版本：仅回填调用方可见的模型信息。
	allowed, accessErr := actorCanAccessResource(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID)
	if accessErr != nil {
		log.Printf("check model version access for experiment data %s: %v", ed.ID, accessErr)
		return ed
	}
	if allowed {
		ed.ModelVersion = mv
	}
	return ed
}

func (l *ExperimentDataLogic) enrichMany(items []*model.ExperimentData) []*model.ExperimentData {
	ids := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, ed := range items {
		if ed == nil || ed.ModelVersionID == "" {
			continue
		}
		if _, ok := seen[ed.ModelVersionID]; ok {
			continue
		}
		seen[ed.ModelVersionID] = struct{}{}
		ids = append(ids, ed.ModelVersionID)
	}
	if len(ids) == 0 {
		return items
	}
	versions, err := l.svcCtx.Store.GetModelVersionsByIDs(l.ctx, ids)
	if err != nil {
		log.Printf("enrich experiment data model versions: %v", err)
		return items
	}
	allowed := make(map[string]bool, len(versions))
	for id, mv := range versions {
		ok, accessErr := actorCanAccessResource(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID)
		if accessErr != nil {
			log.Printf("check model version %s access for experiment data enrich: %v", id, accessErr)
			continue
		}
		allowed[id] = ok
	}
	for _, ed := range items {
		if ed != nil && allowed[ed.ModelVersionID] {
			ed.ModelVersion = versions[ed.ModelVersionID]
		}
	}
	return items
}

func toExperimentDataResp(ed *model.ExperimentData) *types.ExperimentDataResp {
	if ed == nil {
		return nil
	}
	resp := &types.ExperimentDataResp{
		ID:                   ed.ID,
		DataVersion:          ed.DataVersion,
		SourceDataset:        ed.SourceDataset,
		SourceDatasetVersion: ed.SourceDatasetVersion,
		ModelVersionID:       ed.ModelVersionID,
		WeightPath:           ed.WeightPath,
		Hyperparams:          ed.Hyperparams,
		TrainingEnv:          ed.TrainingEnv,
		Experimenter:         ed.Experimenter,
		Metrics:              ed.Metrics,
		ExperimentBatch:      ed.ExperimentBatch,
		TrainingJobID:        ed.TrainingJobID,
		CodeVersion:          ed.CodeVersion,
		Description:          ed.Description,
		ProjectID:            ed.ProjectID,
		CreatedBy:            ed.CreatedBy,
		CreatedAt:            ed.CreatedAt,
	}
	if ed.ModelVersion != nil {
		resp.ModelVersion = toModelVersionResp(ed.ModelVersion)
	}
	return resp
}
