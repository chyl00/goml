package store

import (
	"context"
	"encoding/json"
	"testing"

	"base/internal/model"
)

func TestModelVersionCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	mv := &model.ModelVersion{
		ID:            "mv-test-001",
		ModelName:     "test-model",
		Version:       "v1",
		TrainingJobID: "train-001",
		WeightPath:    "s3://checkpoints/test-model/v1/model.pt",
		Metrics:       map[string]any{"accuracy": 0.95, "loss": 0.05},
		Hyperparams:   map[string]any{"lr": 0.001, "epochs": 10},
		AblationGroup: "ablation-lr",
		AblationVars:  map[string]any{"lr": "0.001 → 0.01"},
		Experimenter:  "alice",
		Description:   "baseline model",
	}

	// Create
	if err := s.CreateModelVersion(ctx, mv); err != nil {
		t.Fatalf("create model version: %v", err)
	}

	// Idempotent create (should not error)
	if err := s.CreateModelVersion(ctx, mv); err != nil {
		t.Fatalf("idempotent create: %v", err)
	}

	// Get
	got, err := s.GetModelVersion(ctx, "mv-test-001")
	if err != nil {
		t.Fatalf("get model version: %v", err)
	}
	if got.ModelName != "test-model" || got.Version != "v1" {
		t.Errorf("unexpected model version: %+v", got)
	}
	if got.Metrics == nil || got.Metrics.(map[string]any)["accuracy"] != 0.95 {
		t.Errorf("metrics not unmarshalled: %v", got.Metrics)
	}

	// List by model name
	items, err := s.ListModelVersions(ctx, "test-model", 0, 0)
	if err != nil {
		t.Fatalf("list model versions: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("expected 1 item, got %d", len(items))
	}

	// List by ablation group
	ablationItems, err := s.ListModelVersionsByAblationGroup(ctx, "ablation-lr", 0)
	if err != nil {
		t.Fatalf("list by ablation group: %v", err)
	}
	if len(ablationItems) != 1 {
		t.Errorf("expected 1 ablation item, got %d", len(ablationItems))
	}

	// Not found
	if _, err := s.GetModelVersion(ctx, "nonexistent"); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestExperimentDataCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	ed := &model.ExperimentData{
		ID:             "ed-test-001",
		DataVersion:    "data-v1",
		SourceDataset:  "s3://datasets/mnist",
		ModelVersionID: "mv-test-001",
		WeightPath:     "s3://checkpoints/test-model/v1/model.pt",
		Hyperparams:    map[string]any{"lr": 0.001, "batch_size": 32},
		TrainingEnv:    map[string]any{"gpu": "A100", "k8s": "gpu-node-1"},
		Experimenter:   "bob",
		Metrics:        map[string]any{"accuracy": 0.92},
		Description:    "first experiment",
	}

	// Create
	if err := s.CreateExperimentData(ctx, ed); err != nil {
		t.Fatalf("create experiment data: %v", err)
	}

	// Idempotent
	if err := s.CreateExperimentData(ctx, ed); err != nil {
		t.Fatalf("idempotent create: %v", err)
	}

	// Get
	got, err := s.GetExperimentData(ctx, "ed-test-001")
	if err != nil {
		t.Fatalf("get experiment data: %v", err)
	}
	if got.DataVersion != "data-v1" || got.Experimenter != "bob" {
		t.Errorf("unexpected experiment data: %+v", got)
	}

	// List by experimenter
	items, err := s.ListExperimentData(ctx, "bob", "", 0, 0)
	if err != nil {
		t.Fatalf("list by experimenter: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("expected 1 item, got %d", len(items))
	}

	// Find by model version
	found, err := s.FindExperimentDataByModelVersion(ctx, "mv-test-001", 0)
	if err != nil {
		t.Fatalf("find by model version: %v", err)
	}
	if len(found) != 1 {
		t.Errorf("expected 1 found item, got %d", len(found))
	}

	// Not found
	if _, err := s.GetExperimentData(ctx, "nonexistent"); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestExportJobCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	ej := &model.ExportJob{
		ID:        "export-test-001",
		Type:      "batch",
		TargetIDs: []string{"mv-test-001", "ed-test-001"},
		Format:    "zip",
		DestPath:  "/tmp/exports",
		Status:    "pending",
	}

	// Create
	if err := s.SaveExportJob(ctx, ej); err != nil {
		t.Fatalf("save export job: %v", err)
	}

	// Get
	got, err := s.GetExportJob(ctx, "export-test-001")
	if err != nil {
		t.Fatalf("get export job: %v", err)
	}
	if got.Type != "batch" || got.Status != "pending" {
		t.Errorf("unexpected export job: %+v", got)
	}

	// Verify TargetIDs unmarshalled (JSONB → []any)
	ids, ok := got.TargetIDs.([]any)
	if !ok || len(ids) != 2 {
		t.Errorf("target IDs not unmarshalled correctly: %v", got.TargetIDs)
	}

	// Update status
	got.Status = "completed"
	got.ResultPath = "/tmp/exports/export-test-001"
	if err := s.SaveExportJob(ctx, got); err != nil {
		t.Fatalf("update export job: %v", err)
	}

	// List
	items, err := s.ListExportJobs(ctx, 0, 0)
	if err != nil {
		t.Fatalf("list export jobs: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("expected 1 item, got %d", len(items))
	}

	// Not found
	if _, err := s.GetExportJob(ctx, "nonexistent"); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestExportMetadataJSON(t *testing.T) {
	// 验证元数据 JSON 结构完整性
	meta := map[string]any{
		"type":      "model_version",
		"targetIds": []string{"mv-001"},
		"items": []map[string]any{
			{"id": "mv-001", "modelName": "test", "version": "v1"},
		},
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if len(raw) == 0 {
		t.Error("metadata is empty")
	}
}
