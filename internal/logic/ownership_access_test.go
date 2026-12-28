package logic

import (
	"context"
	"errors"
	"testing"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

type fakeOwnerTaskStore struct {
	store.Store
	tasks []*model.Task
}

func (f *fakeOwnerTaskStore) Get(_ context.Context, id string) (*model.Task, error) {
	for _, t := range f.tasks {
		if t.ID == id {
			c := *t
			return &c, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeOwnerTaskStore) List(_ context.Context, _ string, _, _ int) ([]*model.Task, error) {
	out := make([]*model.Task, 0, len(f.tasks))
	for _, t := range f.tasks {
		c := *t
		out = append(out, &c)
	}
	return out, nil
}

type fakeOwnerTrainingStore struct {
	store.Store
	jobs []*model.TrainingJob
}

func (f *fakeOwnerTrainingStore) GetTrainingJob(_ context.Context, id string) (*model.TrainingJob, error) {
	for _, j := range f.jobs {
		if j.ID == id {
			c := *j
			return &c, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeOwnerTrainingStore) ListTrainingJobs(_ context.Context, _ string, _, _ int) ([]*model.TrainingJob, error) {
	out := make([]*model.TrainingJob, 0, len(f.jobs))
	for _, j := range f.jobs {
		c := *j
		out = append(out, &c)
	}
	return out, nil
}

type fakeOwnerPipelineStore struct {
	store.Store
	pipes []*model.Pipeline
}

func (f *fakeOwnerPipelineStore) GetPipeline(_ context.Context, id string) (*model.Pipeline, error) {
	for _, p := range f.pipes {
		if p.ID == id {
			c := *p
			return &c, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeOwnerPipelineStore) ListPipelines(_ context.Context, _, _ int) ([]*model.Pipeline, error) {
	out := make([]*model.Pipeline, 0, len(f.pipes))
	for _, p := range f.pipes {
		c := *p
		out = append(out, &c)
	}
	return out, nil
}

func (f *fakeOwnerPipelineStore) ListPipelineSteps(_ context.Context, _ string) ([]*model.PipelineStep, error) {
	return nil, nil
}

func (f *fakeOwnerPipelineStore) ListPipelineStepsBatch(_ context.Context, _ []string) (map[string][]*model.PipelineStep, error) {
	return map[string][]*model.PipelineStep{}, nil
}

func TestTaskOwnershipIsolation(t *testing.T) {
	fs := &fakeOwnerTaskStore{tasks: []*model.Task{
		{ID: "t-alice", Submitter: "alice", Phase: model.PhaseQueued},
		{ID: "t-bob", Submitter: "bob", Phase: model.PhaseQueued},
		{ID: "t-legacy", Submitter: ""},
	}}
	ctxAlice := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	ctxBob := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob", Roles: []string{"submit"}})
	svcCtx := &svc.ServiceContext{Store: fs}
	la := NewTaskLogic(ctxAlice, svcCtx)
	lb := NewTaskLogic(ctxBob, svcCtx)

	if _, err := la.GetTask("t-alice"); err != nil {
		t.Fatalf("owner should read own task: %v", err)
	}
	for _, id := range []string{"t-bob", "t-legacy"} {
		if _, err := la.GetTask(id); !errors.Is(err, ErrForbidden) {
			t.Errorf("GetTask(%s) = %v, want ErrForbidden", id, err)
		}
	}
	if _, err := la.CancelTask("t-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("CancelTask foreign = %v, want ErrForbidden", err)
	}
	items, err := lb.ListTasks("", "", "", "")
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(items) != 1 || items[0].ID != "t-bob" {
		t.Fatalf("bob list should only contain own task, got %+v", items)
	}
	// 跨用户依赖不应被接受，避免泄露/阻塞在他人任务上
	_, status, err := la.Submit(&types.SubmitReq{ID: "t-new", Image: "busybox", DependsOn: []string{"t-bob"}})
	if status != 422 || !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("foreign dependency should be rejected with 422, got status=%d err=%v", status, err)
	}
	if _, err := la.ResolveLogJob("t-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("ResolveLogJob foreign = %v, want ErrForbidden", err)
	}
}

func TestTrainingOwnershipIsolation(t *testing.T) {
	fs := &fakeOwnerTrainingStore{jobs: []*model.TrainingJob{
		{ID: "train-alice", Submitter: "alice", Phase: model.PhaseRunning},
		{ID: "train-bob", Submitter: "bob", Phase: model.PhaseFailed},
	}}
	ctxAlice := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	ctxBob := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob", Roles: []string{"submit"}})
	svcCtx := &svc.ServiceContext{Store: fs}
	la := NewTrainingLogic(ctxAlice, svcCtx)
	lb := NewTrainingLogic(ctxBob, svcCtx)

	if _, err := la.GetTrainingJob("train-alice"); err != nil {
		t.Fatalf("owner should read own training job: %v", err)
	}
	if _, err := la.GetTrainingJob("train-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("GetTrainingJob foreign = %v, want ErrForbidden", err)
	}
	if _, err := la.CancelTrainingJob("train-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("CancelTrainingJob foreign = %v, want ErrForbidden", err)
	}
	if _, err := la.RetryTrainingJob("train-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("RetryTrainingJob foreign = %v, want ErrForbidden", err)
	}
	items, err := lb.ListTrainingJobs("", "", "")
	if err != nil {
		t.Fatalf("list training jobs: %v", err)
	}
	if len(items) != 1 || items[0].ID != "train-bob" {
		t.Fatalf("bob list should only contain own training job, got %+v", items)
	}
	if _, err := la.ResolveWorkerLogJob("train-bob", 0); !errors.Is(err, ErrForbidden) {
		t.Errorf("ResolveWorkerLogJob foreign = %v, want ErrForbidden", err)
	}
}

func TestPipelineOwnershipIsolation(t *testing.T) {
	fs := &fakeOwnerPipelineStore{pipes: []*model.Pipeline{
		{ID: "pipe-alice", Submitter: "alice", Phase: model.PhaseRunning},
		{ID: "pipe-bob", Submitter: "bob", Phase: model.PhaseFailed},
	}}
	ctxAlice := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	ctxBob := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob", Roles: []string{"submit"}})
	svcCtx := &svc.ServiceContext{Store: fs}
	la := NewPipelineLogic(ctxAlice, svcCtx)
	lb := NewPipelineLogic(ctxBob, svcCtx)

	if _, err := la.GetPipeline("pipe-alice"); err != nil {
		t.Fatalf("owner should read own pipeline: %v", err)
	}
	if _, err := la.GetPipeline("pipe-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("GetPipeline foreign = %v, want ErrForbidden", err)
	}
	if _, err := la.RetryPipeline("pipe-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("RetryPipeline foreign = %v, want ErrForbidden", err)
	}
	items, err := lb.ListPipelines("", "")
	if err != nil {
		t.Fatalf("list pipelines: %v", err)
	}
	if len(items) != 1 || items[0].ID != "pipe-bob" {
		t.Fatalf("bob list should only contain own pipeline, got %+v", items)
	}
}

func TestInferenceOwnershipIsolation(t *testing.T) {
	fs := &fakeInferenceStore{created: &model.InferenceService{
		ID: "svc-alice", ModelName: "m1", Backend: "external", Endpoint: "http://127.0.0.1:8000",
		Submitter: "alice", Port: 8000, MaxConcurrency: 8, HealthPath: "/health",
	}}
	ctxAlice := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	ctxBob := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob", Roles: []string{"submit"}})
	svcCtx := &svc.ServiceContext{Store: fs}
	la := NewInferenceLogic(ctxAlice, svcCtx)
	lb := NewInferenceLogic(ctxBob, svcCtx)

	if _, err := la.Get("svc-alice"); err != nil {
		t.Fatalf("owner should read own inference service: %v", err)
	}
	if _, err := lb.Get("svc-alice"); !errors.Is(err, ErrForbidden) {
		t.Errorf("Get foreign = %v, want ErrForbidden", err)
	}
	if _, err := lb.Update("svc-alice", &types.UpdateInferenceServiceReq{Name: "hijack"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("Update foreign = %v, want ErrForbidden", err)
	}
	if _, err := lb.Scale("svc-alice", 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("Scale foreign = %v, want ErrForbidden", err)
	}
	if err := lb.Delete("svc-alice"); !errors.Is(err, ErrForbidden) {
		t.Errorf("Delete foreign = %v, want ErrForbidden", err)
	}
}
