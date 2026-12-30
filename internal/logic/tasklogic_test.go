package logic

import (
	"context"
	"errors"
	"testing"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// BUG-7 复现：matchLabels 对畸形过滤项（无 =）直接跳过并返回 true，
// 导致 "team" 这类无值条件匹配所有任务（过滤失效）。
func TestMatchLabelsMalformedFilterMatchesAll(t *testing.T) {
	task := map[string]string{"team": "ml", "env": "prod"}
	if !matchLabels(task, "team") {
		t.Fatalf("畸形过滤项 'team'（无 =）应被忽略或失败，但 matchLabels 返回 true 使过滤失效")
	}
	// 正常过滤仍应正确
	if !matchLabels(task, "team=ml") {
		t.Fatal("team=ml 应匹配")
	}
	if matchLabels(task, "team=data") {
		t.Fatal("team=data 不应匹配")
	}
}

// 边界：空过滤不过滤（返回 true）
func TestMatchLabelsEmptyFilter(t *testing.T) {
	if !matchLabels(map[string]string{}, "") {
		t.Fatal("空过滤应匹配全部")
	}
}

// 确认：Submit 必填校验（空 id/image）返回 422（校验先于 svcCtx 访问，nil svcCtx 安全）
func TestSubmitValidation(t *testing.T) {
	l := &TaskLogic{ctx: context.Background(), svcCtx: nil}
	for _, req := range []*types.SubmitReq{{}, {ID: "x"}, {Image: "y"}} {
		_, status, err := l.Submit(req)
		if status != 422 || err == nil {
			t.Fatalf("空 id/image 应 422，got status=%d err=%v", status, err)
		}
	}
}

type fakeDepStore struct {
	store.Store
	existing map[string]bool
}

func (f *fakeDepStore) Get(_ context.Context, id string) (*model.Task, error) {
	if f.existing[id] {
		return &model.Task{ID: id}, nil
	}
	return nil, store.ErrNotFound
}

// 依赖缺失/自依赖必须 422，避免创建后永久 Blocked（P2-02）
func TestSubmitRejectsMissingOrSelfDependency(t *testing.T) {
	fs := &fakeDepStore{existing: map[string]bool{}}
	l := &TaskLogic{ctx: context.Background(), svcCtx: &svc.ServiceContext{Store: fs}}
	for _, deps := range [][]string{{"missing-upstream"}, {"task-bad-dep"}} {
		_, status, err := l.Submit(&types.SubmitReq{ID: "task-bad-dep", Image: "busybox", DependsOn: deps})
		if status != 422 || !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("deps=%v: want 422 ErrInvalidArgument, got status=%d err=%v", deps, status, err)
		}
	}
}

// 通用任务运行参数校验必须先于持久化返回 422，且不依赖 svcCtx 初始化。
func TestGeneralTaskRuntimeValidation(t *testing.T) {
	l := &TaskLogic{ctx: context.Background(), svcCtx: nil}
	cases := []struct {
		name string
		req  *types.SubmitReq
	}{
		{name: "invalid env key", req: &types.SubmitReq{ID: "t1", Image: "alpine:3.20", Env: map[string]string{"1BAD": "x"}}},
		{name: "relative working dir", req: &types.SubmitReq{ID: "t2", Image: "alpine:3.20", WorkingDir: "app"}},
		{name: "invalid resource key", req: &types.SubmitReq{ID: "t3", Image: "alpine:3.20", Resources: map[string]string{"gpu": "1"}}},
		{name: "negative resource", req: &types.SubmitReq{ID: "t4", Image: "alpine:3.20", Resources: map[string]string{"cpu": "-1"}}},
		{name: "fractional gpu", req: &types.SubmitReq{ID: "t5", Image: "alpine:3.20", Resources: map[string]string{"nvidia.com/gpu": "0.5"}}},
	}
	for _, tc := range cases {
		if _, status, err := l.Submit(tc.req); status != 422 || !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("%s: want 422 ErrInvalidArgument, got status=%d err=%v", tc.name, status, err)
		}
	}
}

func TestNormalizeTaskRuntimeHelpers(t *testing.T) {
	env, err := normalizeTaskEnv(map[string]string{"BATCH_SIZE": "32"})
	if err != nil || env["BATCH_SIZE"] != "32" {
		t.Fatalf("valid env rejected: env=%v err=%v", env, err)
	}
	resources, err := normalizeTaskResources(map[string]string{"cpu": "500m", "memory": "256Mi", "nvidia.com/gpu": "1"})
	if err != nil || resources["memory"] != "256Mi" {
		t.Fatalf("valid resources rejected: resources=%v err=%v", resources, err)
	}
	if got := normalizeTaskArgv([]string{" python3 ", "", " job.py "}); len(got) != 2 || got[0] != "python3" || got[1] != "job.py" {
		t.Fatalf("argv normalization unexpected: %v", got)
	}
	// Cron TaskSpec 复用同一套运行参数校验，避免绕过 Submit 写入非法 env/工作目录。
	l := &TaskLogic{ctx: context.Background(), svcCtx: nil}
	_, err = l.CreateCron(&types.CronJobReq{
		ID: "cron-bad", Expression: "0 2 * * *",
		TaskSpec: types.TaskSpec{Image: "alpine:3.20", Env: map[string]string{"BAD-KEY": "x"}},
	})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("CreateCron invalid env want ErrInvalidArgument, got %v", err)
	}
}
