package logic

import (
	"context"
	"errors"
	"testing"

	"base/internal/auth"
	"base/internal/config"
	"base/internal/model"
	"base/internal/svc"
)

func TestResolveTrainingDataset(t *testing.T) {
	fs := newFakeDatasetStore()
	fs.datasets["ds-1"] = &model.Dataset{ID: "ds-1", Name: "demo", CreatedBy: "alice", LatestVersion: "v2"}
	fs.versions["ds-1"] = []*model.DatasetVersion{
		{DatasetID: "ds-1", Version: "v1", Status: "ready", ObjectKey: "projects/p/datasets/ds-1/v1/data.jsonl", SHA256: "sha-v1"},
		{DatasetID: "ds-1", Version: "v2", Status: "ready", ObjectKey: "projects/p/datasets/ds-1/v2/data.csv", SHA256: "sha-v2"},
		{DatasetID: "ds-1", Version: "v3", Status: "failed", ObjectKey: "projects/p/datasets/ds-1/v3/data.csv"},
	}
	ctx := auth.WithInternal(context.Background())
	svcCtx := &svc.ServiceContext{Store: fs, Config: config.Config{Training: config.TrainingConfig{DatasetBucket: "my-datasets"}}}

	// 未选数据集：返回 nil，不影响合成数据/仓库默认路径
	snap, err := resolveTrainingDataset(ctx, svcCtx, nil, "", "")
	if err != nil || snap != nil {
		t.Fatalf("empty dataset = %+v, err=%v", snap, err)
	}

	// 只选数据集：自动取最新 ready 版本并解析对象路径与 bucket
	snap, err = resolveTrainingDataset(ctx, svcCtx, nil, "ds-1", "")
	if err != nil {
		t.Fatalf("resolve latest failed: %v", err)
	}
	if snap.Version != "v2" || snap.Bucket != "my-datasets" || snap.ObjectKey != "projects/p/datasets/ds-1/v2/data.csv" || snap.SHA256 != "sha-v2" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// 显式指定版本且兼容 config.dataset_id/dataset_version
	snap, err = resolveTrainingDataset(ctx, svcCtx, map[string]any{"dataset_id": "ds-1", "dataset_version": "v1"}, "", "")
	if err != nil {
		t.Fatalf("resolve config fallback failed: %v", err)
	}
	if snap.Version != "v1" || snap.ObjectKey != "projects/p/datasets/ds-1/v1/data.jsonl" {
		t.Fatalf("unexpected explicit snapshot: %+v", snap)
	}

	// 未注册数据集 / 非 ready 版本 / 只有版本没数据集均返回可读 422 错误
	if _, err := resolveTrainingDataset(ctx, svcCtx, nil, "ds-missing", ""); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("missing dataset err = %v, want ErrInvalidArgument", err)
	}
	if _, err := resolveTrainingDataset(ctx, svcCtx, nil, "ds-1", "v3"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("unready version err = %v, want ErrInvalidArgument", err)
	}
	if _, err := resolveTrainingDataset(ctx, svcCtx, nil, "", "v1"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("version without dataset err = %v, want ErrInvalidArgument", err)
	}
}
