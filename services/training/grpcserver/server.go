// Package grpcserver 实现 training-service 的 gRPC 服务端（注册到 base/gen/training/v1）。
package grpcserver

import (
	"context"
	"strconv"

	"google.golang.org/grpc"

	commonv1 "base/gen/common/v1"
	trainingv1 "base/gen/training/v1"
	"base/internal/auth"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpcutil"
)

type Server struct {
	trainingv1.UnimplementedTrainingServiceServer
	svcCtx *svc.ServiceContext
}

func New(svcCtx *svc.ServiceContext) *Server { return &Server{svcCtx: svcCtx} }

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, _ *auth.Service) {
	trainingv1.RegisterTrainingServiceServer(s, New(svcCtx))
}

func trainingToProto(t *types.TrainingJobResp) *trainingv1.TrainingJob {
	if t == nil {
		return nil
	}
	out := &trainingv1.TrainingJob{
		Id: t.ID, Name: t.Name, Image: t.Image, Command: t.Command, Config: t.Config,
		Workers: int32(t.Workers), GpuPerWorker: int32(t.GPUPerWorker), Resources: t.Resources,
		TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
		Resume: t.Resume, Spot: t.Spot, CheckpointS3Uri: t.CheckpointS3URI,
		ExperimentName: t.ExperimentName, MlflowExperimentId: t.MLflowExperimentID, MlflowRunId: t.MLflowRunID,
		ModelName: t.ModelName, ModelVersion: t.ModelVersion, Phase: t.Phase, Attempt: t.Attempt,
		Message: t.Message, JobName: t.JobName, CancelRequested: t.CancelRequested, Submitter: t.Submitter,
		CreatedAt: rpcutil.Timestamp(t.CreatedAt), UpdatedAt: rpcutil.Timestamp(t.UpdatedAt),
	}
	if t.Diagnosis != nil {
		out.Diagnosis = &trainingv1.TrainingDiagnosis{
			LikelyCause: t.Diagnosis.LikelyCause, Suggestion: t.Diagnosis.Suggestion, MatchedKeywords: t.Diagnosis.MatchedKeywords,
		}
	}
	return out
}

func (s *Server) GetTraining(ctx context.Context, req *trainingv1.GetTrainingRequest) (*trainingv1.TrainingJob, error) {
	out, err := logic.NewTrainingLogic(ctx, s.svcCtx).GetTrainingJob(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return trainingToProto(out), nil
}

func (s *Server) ListTrainings(ctx context.Context, req *trainingv1.ListTrainingsRequest) (*trainingv1.ListTrainingsResponse, error) {
	limit, offset := 50, 0
	if req.GetPage() != nil {
		limit = int(req.GetPage().GetLimit())
		offset = int(req.GetPage().GetOffset())
	}
	items, err := logic.NewTrainingLogic(ctx, s.svcCtx).ListTrainingJobs("", strconv.Itoa(limit), strconv.Itoa(offset))
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &trainingv1.ListTrainingsResponse{Items: make([]*trainingv1.TrainingJob, 0, len(items)), Page: &commonv1.PageResponse{Total: int32(len(items))}}
	for _, item := range items {
		resp.Items = append(resp.Items, trainingToProto(item))
	}
	return resp, nil
}

func (s *Server) CancelTraining(ctx context.Context, req *trainingv1.CancelTrainingRequest) (*trainingv1.TrainingJob, error) {
	out, err := logic.NewTrainingLogic(ctx, s.svcCtx).CancelTrainingJob(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return trainingToProto(out), nil
}

func (s *Server) RetryTraining(ctx context.Context, req *trainingv1.RetryTrainingRequest) (*trainingv1.TrainingJob, error) {
	out, err := logic.NewTrainingLogic(ctx, s.svcCtx).RetryTrainingJob(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return trainingToProto(out), nil
}
