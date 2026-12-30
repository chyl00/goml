package logic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
)

type fakeModelVersionDeleteStore struct {
	store.Store
	mv        *model.ModelVersion
	refs      int
	expRefs   []*model.ExperimentData
	deletedID string
}

func (f *fakeModelVersionDeleteStore) GetModelVersion(_ context.Context, id string) (*model.ModelVersion, error) {
	if f.mv == nil || f.mv.ID != id {
		return nil, store.ErrNotFound
	}
	return f.mv, nil
}

func (f *fakeModelVersionDeleteStore) CountInferenceServicesByModelVersion(_ context.Context, _, _, _ string) (int, error) {
	return f.refs, nil
}

func (f *fakeModelVersionDeleteStore) FindExperimentDataByModelVersion(_ context.Context, _ string, _ int) ([]*model.ExperimentData, error) {
	return f.expRefs, nil
}

func (f *fakeModelVersionDeleteStore) DeleteModelVersion(_ context.Context, id string) error {
	f.deletedID = id
	return nil
}

func TestModelVersionDeleteCleansArchivedWeightAndGuardsInferenceRefs(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("MODEL_ARCHIVE_DIR", tmp)
	weightDir := filepath.Join(tmp, "mlp", "v1")
	if err := os.MkdirAll(weightDir, 0o750); err != nil {
		t.Fatal(err)
	}
	weightPath := filepath.Join(weightDir, "model.pt")
	if err := os.WriteFile(weightPath, []byte("weights"), 0o640); err != nil {
		t.Fatal(err)
	}
	fs := &fakeModelVersionDeleteStore{mv: &model.ModelVersion{
		ID: "mv-1", ModelName: "mlp", Version: "v1", CreatedBy: "alice",
		WeightArchivePath: weightPath, ArchiveStatus: "archived",
	}}
	logic := NewModelVersionLogic(auth.WithInternal(context.Background()), &svc.ServiceContext{Store: fs})

	// 仍被推理服务引用：409 语义错误，且不删权重/记录
	fs.refs = 2
	if err := logic.Delete("mv-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("in-use delete err = %v, want ErrConflict", err)
	}
	if _, err := os.Stat(weightPath); err != nil {
		t.Fatalf("weight should remain when in use: %v", err)
	}
	if fs.deletedID != "" {
		t.Fatalf("store delete should not be called, got %q", fs.deletedID)
	}

	// 仍被实验数据引用：拒绝删除，保留归档权重与版本记录（避免清空实验血缘）
	fs.refs = 0
	fs.expRefs = []*model.ExperimentData{{ID: "ed-1", ModelVersionID: "mv-1"}}
	if err := logic.Delete("mv-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("experiment-referenced delete err = %v, want ErrConflict", err)
	}
	if fs.deletedID != "" {
		t.Fatalf("store delete should not be called for experiment-referenced version, got %q", fs.deletedID)
	}
	if _, err := os.Stat(weightPath); err != nil {
		t.Fatalf("weight should remain when referenced by experiment data: %v", err)
	}

	// 无引用：删除归档权重并清理数据库索引
	fs.expRefs = nil
	if err := logic.Delete("mv-1"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if fs.deletedID != "mv-1" {
		t.Fatalf("deletedID = %q, want mv-1", fs.deletedID)
	}
	if _, err := os.Stat(weightPath); !os.IsNotExist(err) {
		t.Fatalf("archived weight should be removed, stat err = %v", err)
	}
}

func TestRemoveArchivedModelWeightRejectsOutsideRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("MODEL_ARCHIVE_DIR", root)
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "model.pt")
	if err := os.WriteFile(outside, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := removeArchivedModelWeight(outside); err == nil {
		t.Fatalf("expected outside archive root to be rejected")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file must not be removed: %v", err)
	}
}
