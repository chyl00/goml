// Package grpcserver 实现 modelasset-service 的 gRPC 服务端（注册到 base/gen/modelasset/v1）。
package grpcserver

import (
	"context"

	"google.golang.org/grpc"

	modelassetv1 "base/gen/modelasset/v1"
	"base/internal/auth"
	"base/internal/logic"
	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpcutil"
)

type Server struct {
	modelassetv1.UnimplementedModelAssetServiceServer
	svcCtx *svc.ServiceContext
}

func New(svcCtx *svc.ServiceContext) *Server { return &Server{svcCtx: svcCtx} }

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, _ *auth.Service) {
	modelassetv1.RegisterModelAssetServiceServer(s, New(svcCtx))
}

func localVersionToProto(mv *model.ModelVersion) *modelassetv1.ModelVersion {
	if mv == nil {
		return nil
	}
	return &modelassetv1.ModelVersion{
		Id: mv.ID, ModelName: mv.ModelName, Version: mv.Version, TrainingJobId: mv.TrainingJobID,
		WeightPath: mv.WeightPath, WeightArchivePath: mv.WeightArchivePath, WeightSha256: mv.WeightSHA256,
		WeightSize: mv.WeightSize, ArchiveStatus: mv.ArchiveStatus,
		Metrics: rpcutil.Struct(mv.Metrics), Hyperparams: rpcutil.Struct(mv.Hyperparams),
		AblationGroup: mv.AblationGroup, AblationVars: rpcutil.Struct(mv.AblationVars),
		BaselineVersionId: mv.BaselineVersionID, ExperimentBatch: mv.ExperimentBatch,
		Iteration: int32(mv.Iteration), Experimenter: mv.Experimenter, Description: mv.Description,
		CreatedAt: rpcutil.Timestamp(mv.CreatedAt),
	}
}

func mlflowVersionToProto(mv *mlflow.ModelVersion) *modelassetv1.RegisteredModelVersion {
	if mv == nil {
		return nil
	}
	return &modelassetv1.RegisteredModelVersion{
		Name: mv.Name, Version: mv.Version, RunId: mv.RunID, Stage: mv.Stage,
		Source: mv.Source, Description: mv.Description, Status: mv.Status,
	}
}

// RegisterModelFromRun 内部接口：worker 训练流水线完成后注册 MLflow 模型版本。
func (s *Server) RegisterModelFromRun(ctx context.Context, req *modelassetv1.RegisterModelFromRunRequest) (*modelassetv1.RegisteredModelVersion, error) {
	out, err := logic.NewModelRegistryLogic(ctx, s.svcCtx).RegisterModel(&types.RegisterModelReq{
		Name: req.GetName(), RunID: req.GetRunId(), Source: req.GetSource(), Description: req.GetDescription(),
	})
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return mlflowVersionToProto(out), nil
}

func (s *Server) GetModelVersion(ctx context.Context, req *modelassetv1.GetModelVersionRequest) (*modelassetv1.ModelVersion, error) {
	out, err := logic.NewModelVersionLogic(ctx, s.svcCtx).Get(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return localVersionToProto(out), nil
}

func (s *Server) ListModelVersions(ctx context.Context, req *modelassetv1.ListModelVersionsRequest) (*modelassetv1.ListModelVersionsResponse, error) {
	limit, offset := 50, 0
	if req.GetPage() != nil {
		limit = int(req.GetPage().GetLimit())
		offset = int(req.GetPage().GetOffset())
	}
	filter := model.ModelVersionFilter{
		ModelName: req.GetModelName(), AblationGroup: req.GetAblationGroup(),
		ExperimentBatch: req.GetExperimentBatch(), Experimenter: req.GetExperimenter(),
		TrainingJobID: req.GetTrainingJobId(), ArchiveStatus: req.GetArchiveStatus(),
		Limit: limit, Offset: offset,
	}
	items, err := logic.NewModelVersionLogic(ctx, s.svcCtx).ListFiltered(filter)
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &modelassetv1.ListModelVersionsResponse{Items: make([]*modelassetv1.ModelVersion, 0, len(items))}
	for _, item := range items {
		resp.Items = append(resp.Items, localVersionToProto(item))
	}
	return resp, nil
}

func (s *Server) ListRegisteredModels(ctx context.Context, _ *modelassetv1.ListRegisteredModelsRequest) (*modelassetv1.ListRegisteredModelsResponse, error) {
	items, err := logic.NewModelRegistryLogic(ctx, s.svcCtx).ListModels("")
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &modelassetv1.ListRegisteredModelsResponse{Items: make([]*modelassetv1.RegisteredModel, 0, len(items))}
	for _, item := range items {
		rm := &modelassetv1.RegisteredModel{Name: item.Name, Description: item.Description}
		for i := range item.LatestVersions {
			rm.LatestVersions = append(rm.LatestVersions, mlflowVersionToProto(&item.LatestVersions[i]))
		}
		resp.Items = append(resp.Items, rm)
	}
	return resp, nil
}

func (s *Server) ListRegisteredModelVersions(ctx context.Context, req *modelassetv1.ListRegisteredModelVersionsRequest) (*modelassetv1.ListRegisteredModelVersionsResponse, error) {
	items, err := logic.NewModelRegistryLogic(ctx, s.svcCtx).ListModelVersions(req.GetName(), "")
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &modelassetv1.ListRegisteredModelVersionsResponse{Items: make([]*modelassetv1.RegisteredModelVersion, 0, len(items))}
	for i := range items {
		resp.Items = append(resp.Items, mlflowVersionToProto(&items[i]))
	}
	return resp, nil
}

func (s *Server) TransitionModelStage(ctx context.Context, req *modelassetv1.TransitionModelStageRequest) (*modelassetv1.RegisteredModelVersion, error) {
	out, err := logic.NewModelRegistryLogic(ctx, s.svcCtx).TransitionStage(req.GetName(), req.GetVersion(), &types.TransitionStageBody{
		Stage: req.GetStage(), ArchiveExisting: req.GetArchiveExisting(),
	})
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return mlflowVersionToProto(out), nil
}
