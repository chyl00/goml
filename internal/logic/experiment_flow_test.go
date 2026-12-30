package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// fakeExperimentStore 仅实现本测试用到的实验管理相关存储方法，其余接口方法由内嵌的 store.Store 占位。
type fakeExperimentStore struct {
	store.Store
	mu          sync.Mutex
	seq         int
	models      map[string]*model.ModelVersion
	modelOrder  []string
	edata       map[string]*model.ExperimentData
	edataOrder  []string
	lineage     []*model.ExperimentLineageEdge
	lineageSeq  int64
	exports     map[string]*model.ExportJob
	exportOrder []string
	// S-03/S-05 测试支撑：评测任务、项目与成员关系
	evaluations map[string]*model.InferenceEvaluation
	evalOrder   []string
	projects    map[string]*model.Project
	members     map[string]map[string]bool
	// 数据集版本管理：实验数据来源校验测试支撑
	datasets        map[string]*model.Dataset
	datasetVersions map[string]map[string]*model.DatasetVersion
}

func newFakeExperimentStore() *fakeExperimentStore {
	return &fakeExperimentStore{
		models:          map[string]*model.ModelVersion{},
		edata:           map[string]*model.ExperimentData{},
		exports:         map[string]*model.ExportJob{},
		evaluations:     map[string]*model.InferenceEvaluation{},
		projects:        map[string]*model.Project{},
		members:         map[string]map[string]bool{},
		datasets:        map[string]*model.Dataset{},
		datasetVersions: map[string]map[string]*model.DatasetVersion{},
	}
}

func (f *fakeExperimentStore) GetDataset(_ context.Context, id string) (*model.Dataset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.datasets[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	c := *d
	return &c, nil
}

func (f *fakeExperimentStore) GetDatasetVersion(_ context.Context, datasetID, version string) (*model.DatasetVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.datasetVersions[datasetID][version]
	if !ok {
		return nil, store.ErrNotFound
	}
	c := *v
	return &c, nil
}

// canAccessLocked 模拟 SQL resourceAccessSQL 的可见性判断（调用方需持有 f.mu）。
func (f *fakeExperimentStore) canAccessLocked(subject, owner, projectID string) bool {
	if subject == "" {
		return true
	}
	if owner == subject {
		return true
	}
	if projectID == "" {
		return false
	}
	if p := f.projects[projectID]; p != nil && p.Owner == subject {
		return true
	}
	return f.members[projectID][subject]
}

func (f *fakeExperimentStore) GetProject(_ context.Context, id string) (*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.projects[id]
	if p == nil {
		return nil, store.ErrNotFound
	}
	c := *p
	return &c, nil
}

func (f *fakeExperimentStore) IsProjectMember(_ context.Context, projectID, username string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.members[projectID][username], nil
}

func (f *fakeExperimentStore) GetProjectMemberRole(_ context.Context, projectID, username string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.members[projectID][username] {
		return "developer", nil
	}
	return "", store.ErrNotFound
}

func (f *fakeExperimentStore) CreateInferenceEvaluation(_ context.Context, e *model.InferenceEvaluation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.evaluations[e.ID]; ok {
		return nil
	}
	c := *e
	c.CreatedAt = f.nextTimeLocked()
	c.UpdatedAt = c.CreatedAt
	c.Result = append(json.RawMessage(nil), e.Result...)
	f.evaluations[c.ID] = &c
	f.evalOrder = append(f.evalOrder, c.ID)
	return nil
}

func (f *fakeExperimentStore) UpdateInferenceEvaluation(_ context.Context, e *model.InferenceEvaluation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	existing, ok := f.evaluations[e.ID]
	if !ok {
		return store.ErrNotFound
	}
	c := *existing
	c.Status = e.Status
	c.PassedSamples = e.PassedSamples
	c.PassRate = e.PassRate
	c.AvgScore = e.AvgScore
	c.AvgLatencyMs = e.AvgLatencyMs
	c.TotalCost = e.TotalCost
	c.Error = e.Error
	c.Result = append(json.RawMessage(nil), e.Result...)
	c.UpdatedAt = f.nextTimeLocked()
	f.evaluations[e.ID] = &c
	return nil
}

func (f *fakeExperimentStore) GetInferenceEvaluation(_ context.Context, id string) (*model.InferenceEvaluation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.evaluations[id]
	if e == nil {
		return nil, store.ErrNotFound
	}
	c := *e
	c.Result = append(json.RawMessage(nil), e.Result...)
	return &c, nil
}

func (f *fakeExperimentStore) ListInferenceEvaluations(ctx context.Context, modelName string, limit int) ([]*model.InferenceEvaluation, error) {
	return f.ListInferenceEvaluationsScoped(ctx, modelName, "", limit)
}

func (f *fakeExperimentStore) ListInferenceEvaluationsScoped(_ context.Context, modelName, subject string, limit int) ([]*model.InferenceEvaluation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.InferenceEvaluation{}
	for i := len(f.evalOrder) - 1; i >= 0; i-- {
		e := f.evaluations[f.evalOrder[i]]
		if modelName != "" && e.Model != modelName {
			continue
		}
		if !f.canAccessLocked(subject, e.CreatedBy, e.ProjectID) {
			continue
		}
		c := *e
		c.Result = append(json.RawMessage(nil), e.Result...)
		out = append(out, &c)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeExperimentStore) CreateAuditLog(_ context.Context, _, _, _, _ string, _ any, _ string) error {
	return nil
}

func (f *fakeExperimentStore) nextTimeLocked() time.Time {
	f.seq++
	return time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC).Add(time.Duration(f.seq) * time.Second)
}

func copyMV(mv *model.ModelVersion) *model.ModelVersion {
	if mv == nil {
		return nil
	}
	c := *mv
	return &c
}

func copyED(ed *model.ExperimentData) *model.ExperimentData {
	if ed == nil {
		return nil
	}
	c := *ed
	c.ModelVersion = nil
	return &c
}

func copyJob(ej *model.ExportJob) *model.ExportJob {
	if ej == nil {
		return nil
	}
	c := *ej
	c.TargetIDs = append([]string(nil), toStringSlice(ej.TargetIDs)...)
	return &c
}

func (f *fakeExperimentStore) CreateModelVersion(_ context.Context, mv *model.ModelVersion) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if existing, ok := f.models[mv.ID]; ok {
		_ = existing
		return nil
	}
	for _, existing := range f.models {
		if existing.ModelName == mv.ModelName && existing.Version == mv.Version {
			return fmt.Errorf("duplicate key model_version unique (model_name, version)")
		}
	}
	c := copyMV(mv)
	if c.CreatedAt.IsZero() {
		c.CreatedAt = f.nextTimeLocked()
	}
	f.models[c.ID] = c
	f.modelOrder = append(f.modelOrder, c.ID)
	return nil
}

func (f *fakeExperimentStore) GetModelVersion(_ context.Context, id string) (*model.ModelVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mv, ok := f.models[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return copyMV(mv), nil
}

func (f *fakeExperimentStore) GetModelVersionByModelAndVersion(_ context.Context, modelName, version string) (*model.ModelVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, mv := range f.models {
		if mv.ModelName == modelName && mv.Version == version {
			return copyMV(mv), nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeExperimentStore) GetModelVersionsByIDs(_ context.Context, ids []string) (map[string]*model.ModelVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]*model.ModelVersion{}
	for _, id := range ids {
		if mv, ok := f.models[id]; ok {
			out[id] = copyMV(mv)
		}
	}
	return out, nil
}

func (f *fakeExperimentStore) ListModelVersions(ctx context.Context, modelName string, limit, offset int) ([]*model.ModelVersion, error) {
	return f.ListModelVersionsFiltered(ctx, model.ModelVersionFilter{ModelName: modelName, Limit: limit, Offset: offset})
}

func (f *fakeExperimentStore) ListModelVersionsFiltered(_ context.Context, filter model.ModelVersionFilter) ([]*model.ModelVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.ModelVersion{}
	for i := len(f.modelOrder) - 1; i >= 0; i-- {
		mv := f.models[f.modelOrder[i]]
		if filter.AccessSubject != "" && !f.canAccessLocked(filter.AccessSubject, mv.CreatedBy, mv.ProjectID) {
			continue
		}
		if filter.ModelName != "" && mv.ModelName != filter.ModelName {
			continue
		}
		if filter.AblationGroup != "" && mv.AblationGroup != filter.AblationGroup {
			continue
		}
		if filter.ExperimentBatch != "" && mv.ExperimentBatch != filter.ExperimentBatch {
			continue
		}
		if filter.ArchiveStatus != "" && mv.ArchiveStatus != filter.ArchiveStatus {
			continue
		}
		if filter.IterationMin != nil && mv.Iteration < *filter.IterationMin {
			continue
		}
		if filter.IterationMax != nil && mv.Iteration > *filter.IterationMax {
			continue
		}
		if filter.MetricName != "" {
			val, ok := metricFloat64(jsonToMap(mv.Metrics)[filter.MetricName])
			if !ok {
				continue
			}
			if filter.MetricMin != nil && val < *filter.MetricMin {
				continue
			}
			if filter.MetricMax != nil && val > *filter.MetricMax {
				continue
			}
		}
		out = append(out, copyMV(mv))
	}
	return out, nil
}

func (f *fakeExperimentStore) ListModelVersionsByAblationGroup(_ context.Context, group string, limit int) ([]*model.ModelVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.ModelVersion{}
	for _, id := range f.modelOrder {
		mv := f.models[id]
		if mv.AblationGroup == group {
			out = append(out, copyMV(mv))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeExperimentStore) ListAblationGroups(ctx context.Context, modelName string, limit int) ([]*model.AblationGroupSummary, error) {
	return f.ListAblationGroupsScoped(ctx, modelName, "", limit)
}

func (f *fakeExperimentStore) ListAblationGroupsScoped(_ context.Context, modelName, subject string, limit int) ([]*model.AblationGroupSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	groups := map[string]*model.AblationGroupSummary{}
	for _, id := range f.modelOrder {
		mv := f.models[id]
		if mv.AblationGroup == "" || (modelName != "" && mv.ModelName != modelName) {
			continue
		}
		if !f.canAccessLocked(subject, mv.CreatedBy, mv.ProjectID) {
			continue
		}
		g, ok := groups[mv.AblationGroup]
		if !ok {
			g = &model.AblationGroupSummary{Group: mv.AblationGroup, ModelName: mv.ModelName, LatestCreatedAt: mv.CreatedAt}
			groups[mv.AblationGroup] = g
		}
		g.VersionCount++
		if mv.CreatedAt.After(g.LatestCreatedAt) {
			g.LatestCreatedAt = mv.CreatedAt
		}
		if mv.BaselineVersionID == "" {
			g.BaselineVersionID = mv.ID
		}
	}
	out := make([]*model.AblationGroupSummary, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LatestCreatedAt.After(out[j].LatestCreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeExperimentStore) GetAblationBaseline(_ context.Context, group string) (*model.ModelVersion, error) {
	items, _ := f.ListModelVersionsByAblationGroup(context.Background(), group, 1)
	if len(items) == 0 {
		return nil, store.ErrNotFound
	}
	return items[0], nil
}

func (f *fakeExperimentStore) NextModelVersionNumber(_ context.Context, modelName string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	max := 0
	for _, mv := range f.models {
		if mv.ModelName != modelName {
			continue
		}
		v := strings.TrimPrefix(strings.ToLower(mv.Version), "v")
		if n, err := strconv.Atoi(v); err == nil && n > max {
			max = n
		}
	}
	return max + 1, nil
}

func (f *fakeExperimentStore) UpdateModelVersionArchive(_ context.Context, id, archivePath, sha256, status string, size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	mv, ok := f.models[id]
	if !ok {
		return store.ErrNotFound
	}
	mv.WeightArchivePath = archivePath
	mv.WeightSHA256 = sha256
	mv.ArchiveStatus = status
	mv.WeightSize = size
	return nil
}

func (f *fakeExperimentStore) CreateExperimentData(_ context.Context, ed *model.ExperimentData) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.edata[ed.ID]; ok {
		return nil
	}
	for _, existing := range f.edata {
		if existing.DataVersion == ed.DataVersion {
			return fmt.Errorf("duplicate key value violates unique constraint %q", "uq_experiment_data_version")
		}
	}
	c := copyED(ed)
	if c.CreatedAt.IsZero() {
		c.CreatedAt = f.nextTimeLocked()
	}
	f.edata[c.ID] = c
	f.edataOrder = append(f.edataOrder, c.ID)
	return nil
}

func (f *fakeExperimentStore) GetExperimentData(_ context.Context, id string) (*model.ExperimentData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ed, ok := f.edata[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return copyED(ed), nil
}

func (f *fakeExperimentStore) GetExperimentDataByIDs(_ context.Context, ids []string) (map[string]*model.ExperimentData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]*model.ExperimentData{}
	for _, id := range ids {
		if ed, ok := f.edata[id]; ok {
			out[id] = copyED(ed)
		}
	}
	return out, nil
}

func (f *fakeExperimentStore) ListExperimentData(ctx context.Context, experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error) {
	return f.ListExperimentDataFiltered(ctx, model.ExperimentDataFilter{Experimenter: experimenter, ModelVersionID: modelVersionID, Limit: limit, Offset: offset})
}

func (f *fakeExperimentStore) ListExperimentDataFiltered(_ context.Context, filter model.ExperimentDataFilter) ([]*model.ExperimentData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.ExperimentData{}
	for i := len(f.edataOrder) - 1; i >= 0; i-- {
		ed := f.edata[f.edataOrder[i]]
		if filter.AccessSubject != "" && !f.canAccessLocked(filter.AccessSubject, ed.CreatedBy, ed.ProjectID) {
			continue
		}
		if filter.DataVersion != "" && ed.DataVersion != filter.DataVersion {
			continue
		}
		if filter.SourceDataset != "" && !strings.Contains(strings.ToLower(ed.SourceDataset), strings.ToLower(filter.SourceDataset)) {
			continue
		}
		if filter.SourceDatasetVersion != "" && ed.SourceDatasetVersion != filter.SourceDatasetVersion {
			continue
		}
		if filter.ModelVersionID != "" && ed.ModelVersionID != filter.ModelVersionID {
			continue
		}
		if filter.ModelName != "" {
			mv := f.models[ed.ModelVersionID]
			if mv == nil || mv.ModelName != filter.ModelName {
				continue
			}
		}
		if filter.Experimenter != "" && ed.Experimenter != filter.Experimenter {
			continue
		}
		if filter.ExperimentBatch != "" && ed.ExperimentBatch != filter.ExperimentBatch {
			continue
		}
		if filter.TrainingJobID != "" && ed.TrainingJobID != filter.TrainingJobID {
			continue
		}
		if filter.Keyword != "" {
			kw := strings.ToLower(filter.Keyword)
			joined := strings.ToLower(strings.Join([]string{ed.ID, ed.DataVersion, ed.SourceDataset, ed.Description, ed.ModelVersionID}, " "))
			if !strings.Contains(joined, kw) {
				continue
			}
		}
		if filter.HyperparamName != "" {
			val, ok := metricFloat64(jsonToMap(ed.Hyperparams)[filter.HyperparamName])
			if !ok {
				continue
			}
			if filter.HyperparamMin != nil && val < *filter.HyperparamMin {
				continue
			}
			if filter.HyperparamMax != nil && val > *filter.HyperparamMax {
				continue
			}
		}
		if filter.MetricName != "" {
			val, ok := metricFloat64(jsonToMap(ed.Metrics)[filter.MetricName])
			if !ok {
				continue
			}
			if filter.MetricMin != nil && val < *filter.MetricMin {
				continue
			}
			if filter.MetricMax != nil && val > *filter.MetricMax {
				continue
			}
		}
		out = append(out, copyED(ed))
	}
	return out, nil
}

func (f *fakeExperimentStore) FindExperimentDataByModelVersion(ctx context.Context, modelVersionID string, limit int) ([]*model.ExperimentData, error) {
	return f.ListExperimentDataFiltered(ctx, model.ExperimentDataFilter{ModelVersionID: modelVersionID, Limit: limit})
}

func (f *fakeExperimentStore) NextExperimentDataNumber(_ context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	max := 0
	for _, ed := range f.edata {
		v := strings.TrimPrefix(ed.DataVersion, "dv-")
		if n, err := strconv.Atoi(v); err == nil && n > max {
			max = n
		}
	}
	return max + 1, nil
}

func (f *fakeExperimentStore) CreateExperimentLineage(_ context.Context, edges []*model.ExperimentLineageEdge) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, edge := range edges {
		dup := false
		for _, existing := range f.lineage {
			if existing.SourceType == edge.SourceType && existing.SourceID == edge.SourceID &&
				existing.TargetType == edge.TargetType && existing.TargetID == edge.TargetID && existing.Relation == edge.Relation {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		f.lineageSeq++
		c := *edge
		c.ID = f.lineageSeq
		c.CreatedAt = f.nextTimeLocked()
		f.lineage = append(f.lineage, &c)
	}
	return nil
}

func (f *fakeExperimentStore) ListExperimentLineage(_ context.Context, targetID string) ([]*model.ExperimentLineageEdge, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.ExperimentLineageEdge{}
	for _, edge := range f.lineage {
		if edge.TargetType == "experiment_data" && edge.TargetID == targetID {
			c := *edge
			out = append(out, &c)
		}
	}
	return out, nil
}

func (f *fakeExperimentStore) SaveExportJob(_ context.Context, ej *model.ExportJob) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := copyJob(ej)
	if existing, ok := f.exports[c.ID]; ok {
		c.CreatedAt = existing.CreatedAt
	} else {
		c.CreatedAt = f.nextTimeLocked()
		f.exportOrder = append(f.exportOrder, c.ID)
	}
	c.UpdatedAt = f.nextTimeLocked()
	f.exports[c.ID] = c
	return nil
}

func (f *fakeExperimentStore) GetExportJob(_ context.Context, id string) (*model.ExportJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ej, ok := f.exports[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return copyJob(ej), nil
}

func (f *fakeExperimentStore) ListExportJobs(ctx context.Context, limit, offset int) ([]*model.ExportJob, error) {
	return f.ListExportJobsScoped(ctx, "", limit, offset)
}

func (f *fakeExperimentStore) ListExportJobsScoped(_ context.Context, subject string, limit, offset int) ([]*model.ExportJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.ExportJob{}
	for i := len(f.exportOrder) - 1; i >= 0; i-- {
		ej := f.exports[f.exportOrder[i]]
		if subject != "" && !f.canAccessLocked(subject, ej.CreatedBy, ej.ProjectID) {
			continue
		}
		out = append(out, copyJob(ej))
	}
	if offset > 0 {
		if offset >= len(out) {
			return []*model.ExportJob{}, nil
		}
		out = out[offset:]
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func waitExportJob(t *testing.T, l *ExportLogic, id string) *model.ExportJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ej, err := l.Get(id)
		if err != nil {
			t.Fatalf("get export job %s: %v", id, err)
		}
		if ej.Status == "completed" || ej.Status == "failed" {
			return ej
		}
		if time.Now().After(deadline) {
			t.Fatalf("export job %s timeout, status=%s", id, ej.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExperimentManagementFullFlow(t *testing.T) {
	archiveRoot := t.TempDir()
	exportRoot := t.TempDir()
	t.Setenv("MODEL_ARCHIVE_DIR", archiveRoot)
	t.Setenv("EXPORT_ROOT_DIR", exportRoot)
	weightRoot := t.TempDir()
	t.Setenv("MODEL_WEIGHT_ROOT", weightRoot)

	fs := newFakeExperimentStore()
	svcCtx := &svc.ServiceContext{Store: fs}
	ctx := auth.WithInternal(context.Background())

	srcDir := weightRoot
	writeWeight := func(name, content string) string {
		p := filepath.Join(srcDir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	w1 := writeWeight("v1/model.pt", "weights-v1")
	w2 := writeWeight("v2/model.pt", "weights-v2")

	// 1. 模型版本：自动 ID / vN / 权重归档 / 消融基线自动差异
	mvLogic := NewModelVersionLogic(ctx, svcCtx)
	base, err := mvLogic.Create(types.CreateModelVersionReq{
		ModelName: "gpr-net", WeightPath: w1,
		Metrics:       map[string]any{"psnr": 31.0, "ssim": 0.90},
		Hyperparams:   map[string]any{"lr": 0.001, "batch_size": 16},
		AblationGroup: "lr-ablation", ExperimentBatch: "batch-1227", Iteration: 100, Experimenter: "cyl",
	})
	if err != nil {
		t.Fatalf("create baseline: %v", err)
	}
	if !strings.HasPrefix(base.ID, "mv-") || base.Version != "v1" {
		t.Fatalf("unexpected auto id/version: %s %s", base.ID, base.Version)
	}
	if base.ArchiveStatus != "archived" || base.WeightArchivePath == "" || base.WeightSHA256 == "" || base.WeightSize != int64(len("weights-v1")) {
		t.Fatalf("weight archive failed: %+v", base)
	}
	if _, err := os.Stat(base.WeightArchivePath); err != nil {
		t.Fatalf("archived weight missing: %v", err)
	}
	if base.BaselineVersionID != "" {
		t.Fatalf("baseline version should have empty baselineVersionId, got %s", base.BaselineVersionID)
	}

	second, err := mvLogic.Create(types.CreateModelVersionReq{
		ModelName: "gpr-net", WeightPath: w2,
		Metrics:       map[string]any{"psnr": 31.8, "ssim": 0.92},
		Hyperparams:   map[string]any{"lr": 0.01, "batch_size": 16},
		AblationGroup: "lr-ablation", ExperimentBatch: "batch-1227", Iteration: 120, Experimenter: "cyl",
	})
	if err != nil {
		t.Fatalf("create ablation variant: %v", err)
	}
	if second.Version != "v2" || second.BaselineVersionID != base.ID {
		t.Fatalf("unexpected second version baseline: %+v", second)
	}
	diffMap := jsonToMap(second.AblationVars)
	if diffMap["lr"] != "0.001 → 0.01" {
		t.Fatalf("expected auto ablation diff for lr, got %v", second.AblationVars)
	}

	// 显式重复 model+version 应被拒绝；显式同 ID 幂等返回
	if _, err := mvLogic.Create(types.CreateModelVersionReq{ModelName: "gpr-net", Version: "v1"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected duplicate model/version invalid argument, got %v", err)
	}
	if again, err := mvLogic.Create(types.CreateModelVersionReq{ID: base.ID, ModelName: "gpr-net", Version: "ignored"}); err != nil || again.ID != base.ID {
		t.Fatalf("expected idempotent by id, got %+v %v", again, err)
	}

	// 外部 URI / 缺失权重
	ext, err := mvLogic.Create(types.CreateModelVersionReq{ModelName: "gpr-net", Version: "v3-ext", WeightPath: "s3://bucket/model.pt"})
	if err != nil || ext.ArchiveStatus != "external" {
		t.Fatalf("expected external archive: %+v %v", ext, err)
	}
	missing, err := mvLogic.Create(types.CreateModelVersionReq{ModelName: "gpr-net", Version: "v4-missing", WeightPath: filepath.Join(srcDir, "nope.pt")})
	if err != nil || missing.ArchiveStatus != "missing" {
		t.Fatalf("expected missing archive: %+v %v", missing, err)
	}

	// 缺失权重补归档：文件补齐后可归档，并记录 SHA256
	if err := os.WriteFile(filepath.Join(srcDir, "nope.pt"), []byte("weights-missing-backfilled"), 0600); err != nil {
		t.Fatal(err)
	}
	backfilled, err := mvLogic.Archive(missing.ID)
	if err != nil || backfilled.ArchiveStatus != "archived" || backfilled.WeightArchivePath == "" || backfilled.WeightSHA256 == "" {
		t.Fatalf("missing weight backfill archive failed: %+v %v", backfilled, err)
	}
	if got, err := os.ReadFile(backfilled.WeightArchivePath); err != nil || string(got) != "weights-missing-backfilled" {
		t.Fatalf("backfilled archive content wrong: %q %v", got, err)
	}

	// 已归档版本不可变：源文件内容变化后重新归档被拒绝，归档文件与版本元数据保持原快照
	if err := os.WriteFile(w1, []byte("weights-v1-refreshed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := mvLogic.Archive(base.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("re-archive changed source err = %v, want ErrConflict", err)
	}
	stillBase, err := mvLogic.Get(base.ID)
	if err != nil || stillBase.WeightSize != int64(len("weights-v1")) || stillBase.WeightSHA256 != base.WeightSHA256 {
		t.Fatalf("archived version mutated after rejected re-archive: %+v %v", stillBase, err)
	}
	if got, err := os.ReadFile(stillBase.WeightArchivePath); err != nil || string(got) != "weights-v1" {
		t.Fatalf("archived weight file mutated: %q %v", got, err)
	}
	// 源内容一致的重复归档是幂等操作
	if same, err := mvLogic.Archive(second.ID); err != nil || same.WeightSHA256 != second.WeightSHA256 {
		t.Fatalf("idempotent archive failed: %+v %v", same, err)
	}

	// 筛选 + 消融组 + 对比
	filtered, err := mvLogic.ListFiltered(model.ModelVersionFilter{
		ModelName: "gpr-net", AblationGroup: "lr-ablation",
		MetricName: "psnr", MetricMin: floatPtr(31.5), MetricMax: floatPtr(32.0),
	})
	if err != nil || len(filtered) != 1 || filtered[0].ID != second.ID {
		t.Fatalf("filter metric range failed: %+v %v", filtered, err)
	}
	if _, err := mvLogic.ListFiltered(model.ModelVersionFilter{MetricMin: floatPtr(1)}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected metricName required error, got %v", err)
	}
	groups, err := mvLogic.ListAblationGroups("gpr-net", 10)
	if err != nil || len(groups) != 1 || groups[0].Group != "lr-ablation" || groups[0].VersionCount != 2 {
		t.Fatalf("list ablation groups failed: %+v %v", groups, err)
	}
	compare, err := mvLogic.CompareAblationGroup("lr-ablation", 10)
	if err != nil || compare.BaselineID != base.ID || len(compare.Comparisons) != 2 {
		t.Fatalf("compare ablation failed: %+v %v", compare, err)
	}
	if !compare.Comparisons[0].IsBaseline || len(compare.Comparisons[0].Diffs) != 0 {
		t.Fatalf("baseline comparison wrong: %+v", compare.Comparisons[0])
	}
	if len(compare.Comparisons[1].Diffs) != 1 || compare.Comparisons[1].Diffs[0].Field != "lr" {
		t.Fatalf("variant comparison diff wrong: %+v", compare.Comparisons[1].Diffs)
	}
	if delta := compare.Comparisons[1].MetricDeltas["psnr"]; delta < 0.79 || delta > 0.81 {
		t.Fatalf("unexpected psnr delta: %v", delta)
	}

	// 2. 实验数据：自动版本 / 继承模型元数据 / 关系映射 / 反向查询 / 血缘
	edLogic := NewExperimentDataLogic(ctx, svcCtx)
	ed1, err := edLogic.Create(types.CreateExperimentDataReq{
		SourceDataset: "gpr-degraded", SourceDatasetVersion: "v2.1", ModelVersionID: base.ID,
		Metrics:       map[string]any{"psnr": 31.0},
		TrainingEnv:   map[string]any{"gpu": "RTX 5090 D"},
		TrainingJobID: "train-001", CodeVersion: "abc123", Description: "baseline experiment",
	})
	if err != nil {
		t.Fatalf("create ed1: %v", err)
	}
	if !strings.HasPrefix(ed1.ID, "ed-") || ed1.DataVersion != "dv-1" {
		t.Fatalf("unexpected ed auto id/version: %s %s", ed1.ID, ed1.DataVersion)
	}
	if ed1.WeightPath != base.WeightArchivePath || ed1.Experimenter != "cyl" || ed1.ExperimentBatch != "batch-1227" {
		t.Fatalf("ed1 did not inherit model metadata: %+v", ed1)
	}
	if hp := jsonToMap(ed1.Hyperparams); hp["lr"] != 0.001 {
		t.Fatalf("ed1 did not inherit hyperparams: %v", ed1.Hyperparams)
	}
	if ed1.ModelVersion == nil || ed1.ModelVersion.ID != base.ID {
		t.Fatalf("ed1 missing nested modelVersion: %+v", ed1.ModelVersion)
	}

	ed2, err := edLogic.Create(types.CreateExperimentDataReq{
		SourceDataset: "gpr-degraded", SourceDatasetVersion: "v2.1", ModelVersionID: second.ID,
		Metrics: map[string]any{"psnr": 31.8}, ExperimentBatch: "batch-1227", Description: "lr=0.01 experiment",
	})
	if err != nil {
		t.Fatalf("create ed2: %v", err)
	}
	if ed2.DataVersion != "dv-2" {
		t.Fatalf("expected dv-2, got %s", ed2.DataVersion)
	}
	if hp := jsonToMap(ed2.Hyperparams); hp["lr"] != 0.01 {
		t.Fatalf("ed2 did not inherit v2 hyperparams: %v", ed2.Hyperparams)
	}

	lineage, err := edLogic.Lineage(ed1.ID)
	if err != nil {
		t.Fatalf("lineage: %v", err)
	}
	if len(lineage.Relations) != 4 {
		t.Fatalf("expected 4 lineage relations, got %d: %+v", len(lineage.Relations), lineage.Relations)
	}
	if lineage.ModelVersion == nil || lineage.ModelVersion.ID != base.ID {
		t.Fatalf("lineage missing model version")
	}
	// ed1 与 ed2 同批次，ed2 关联不同模型版本，因此 relatedData 应包含 ed2（同批次）
	if len(lineage.RelatedData) != 1 || lineage.RelatedData[0].ID != ed2.ID {
		t.Fatalf("unexpected relatedData: %+v", lineage.RelatedData)
	}

	// 多维反向查询
	byModelName, err := edLogic.Search(model.ExperimentDataFilter{ModelName: "gpr-net"})
	if err != nil || len(byModelName) != 2 {
		t.Fatalf("search by model name failed: %+v %v", byModelName, err)
	}
	byHyper, err := edLogic.Search(model.ExperimentDataFilter{HyperparamName: "lr", HyperparamMin: floatPtr(0.005), HyperparamMax: floatPtr(0.02)})
	if err != nil || len(byHyper) != 1 || byHyper[0].ID != ed2.ID {
		t.Fatalf("search by hyperparam range failed: %+v %v", byHyper, err)
	}
	byMetric, err := edLogic.Search(model.ExperimentDataFilter{MetricName: "psnr", MetricMin: floatPtr(31.5)})
	if err != nil || len(byMetric) != 1 || byMetric[0].ID != ed2.ID {
		t.Fatalf("search by metric range failed: %+v %v", byMetric, err)
	}
	byKeyword, err := edLogic.Search(model.ExperimentDataFilter{Keyword: "baseline"})
	if err != nil || len(byKeyword) != 1 || byKeyword[0].ID != ed1.ID {
		t.Fatalf("search by keyword failed: %+v %v", byKeyword, err)
	}
	if _, err := edLogic.Search(model.ExperimentDataFilter{MetricName: "psnr", MetricMin: floatPtr(2), MetricMax: floatPtr(1)}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected range validation error, got %v", err)
	}
	if _, err := edLogic.Search(model.ExperimentDataFilter{HyperparamMax: floatPtr(1)}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected hyperparamName required error, got %v", err)
	}

	// 3. 导出：批量混合 tar.gz + 自定义目录 + 权重/元数据/关系映射
	expLogic := NewExportLogic(ctx, svcCtx)
	batchJob, err := expLogic.Create(types.CreateExportJobReq{
		Type: "batch", TargetIDs: []string{base.ID, second.ID, ed1.ID}, Format: "tar.gz", DestPath: "batch-1227/gpr",
	})
	if err != nil {
		t.Fatalf("create batch export: %v", err)
	}
	if !strings.HasPrefix(batchJob.ID, "export-") {
		t.Fatalf("expected auto export id, got %s", batchJob.ID)
	}
	done := waitExportJob(t, expLogic, batchJob.ID)
	if done.Status != "completed" {
		t.Fatalf("batch export failed: %s", done.Error)
	}
	expectedArchive := filepath.Join(exportRoot, "batch-1227", "gpr", batchJob.ID+".tar.gz")
	if done.ResultPath != expectedArchive {
		t.Fatalf("resultPath=%s want %s", done.ResultPath, expectedArchive)
	}
	if _, err := os.Stat(done.ResultPath); err != nil {
		t.Fatalf("export archive missing: %v", err)
	}
	entries := readArchiveEntries(t, "tar.gz", done.ResultPath)
	metaRaw, ok := entries["metadata.json"]
	if !ok {
		t.Fatalf("metadata.json missing from archive; entries=%v", entryKeys(entries))
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatalf("invalid metadata.json: %v", err)
	}
	if meta["schemaVersion"] != "2.0" || meta["type"] != "batch" {
		t.Fatalf("unexpected metadata header: %v", meta["schemaVersion"])
	}
	items, _ := meta["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("expected 3 exported items, got %d", len(items))
	}
	relationRows, _ := meta["relationMap"].([]any)
	if len(relationRows) != 1 {
		t.Fatalf("expected 1 relation row, got %d", len(relationRows))
	}
	relRaw, ok := entries["relation_map.json"]
	if !ok || !strings.Contains(relRaw, "dv-1") || !strings.Contains(relRaw, "gpr-net") {
		t.Fatalf("relation_map.json missing or incomplete")
	}
	// 注意 base 重新归档后归档内容为 refreshed
	if got := entries["weights/models/gpr-net/v1/model.pt"]; got != "weights-v1" {
		t.Fatalf("v1 weight missing/wrong in archive: %q", got)
	}
	if got := entries["weights/models/gpr-net/v2/model.pt"]; got != "weights-v2" {
		t.Fatalf("v2 weight missing/wrong in archive: %q", got)
	}
	// 实验数据权重复用关联模型版本（同一路径）
	ed1Item := items[2].(map[string]any)
	if ed1Item["type"] != "experiment_data" || ed1Item["weightIncluded"] != true {
		t.Fatalf("unexpected experiment_data item: %+v", ed1Item)
	}
	if _, ok := entries["experiment-data/dv-1/hyperparams.json"]; !ok {
		t.Fatalf("dv-1 hyperparams.json missing")
	}
	if _, ok := entries["README.md"]; !ok {
		t.Fatalf("README.md missing")
	}

	// 下载路径校验
	dlPath, dlName, err := expLogic.DownloadPath(batchJob.ID)
	if err != nil || dlPath != expectedArchive || dlName != batchJob.ID+".tar.gz" {
		t.Fatalf("download path failed: %s %s %v", dlPath, dlName, err)
	}

	// 4. 实验数据单独导出 zip（关联模型信息 + 权重）
	edJob, err := expLogic.Create(types.CreateExportJobReq{
		Type: "experiment_data", TargetIDs: []string{ed2.ID}, Format: "zip",
	})
	if err != nil {
		t.Fatalf("create ed export: %v", err)
	}
	edDone := waitExportJob(t, expLogic, edJob.ID)
	if edDone.Status != "completed" {
		t.Fatalf("ed export failed: %s", edDone.Error)
	}
	edEntries := readArchiveEntries(t, "zip", edDone.ResultPath)
	edMetaRaw := edEntries["metadata.json"]
	var edMeta map[string]any
	if err := json.Unmarshal([]byte(edMetaRaw), &edMeta); err != nil {
		t.Fatal(err)
	}
	linked, _ := edMeta["linkedModelVersions"].([]any)
	if len(linked) != 1 {
		t.Fatalf("expected 1 linked model version in ed export, got %d", len(linked))
	}
	if _, ok := edEntries["weights/models/gpr-net/v2/model.pt"]; !ok {
		t.Fatalf("linked model weight missing from ed export: %v", entryKeys(edEntries))
	}
	if _, ok := edEntries["weights/experiment-data/dv-2/model.pt"]; !ok {
		// 实验数据 weightPath 继承模型归档路径，本地可读，会复制到实验数据权重目录
		t.Fatalf("ed weight missing from ed export: %v", entryKeys(edEntries))
	}

	// 5. 参数校验与路径安全
	if _, err := expLogic.Create(types.CreateExportJobReq{Type: "model_version", TargetIDs: []string{base.ID}, DestPath: "../escape"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected destPath escape rejected, got %v", err)
	}
	if _, err := expLogic.Create(types.CreateExportJobReq{Type: "model_version", TargetIDs: []string{base.ID}, ID: "../bad"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected bad id rejected, got %v", err)
	}
	if _, err := expLogic.Create(types.CreateExportJobReq{Type: "unknown", TargetIDs: []string{base.ID}}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected bad type rejected, got %v", err)
	}
	if _, err := expLogic.Create(types.CreateExportJobReq{Type: "model_version", TargetIDs: []string{base.ID}, Format: "rar"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected bad format rejected, got %v", err)
	}
	failedJob, err := expLogic.Create(types.CreateExportJobReq{Type: "model_version", TargetIDs: []string{"not-exist"}})
	if err != nil {
		t.Fatalf("create missing-target export: %v", err)
	}
	failed := waitExportJob(t, expLogic, failedJob.ID)
	if failed.Status != "failed" || failed.Error == "" {
		t.Fatalf("expected failed job for missing targets, got %+v", failed)
	}
	if _, _, err := expLogic.DownloadPath(failedJob.ID); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected download rejected for failed job, got %v", err)
	}
}

func TestExperimentDataSourceDatasetVersionValidation(t *testing.T) {
	fs := newFakeExperimentStore()
	fs.datasets["ds-1"] = &model.Dataset{ID: "ds-1", Name: "gpr-degraded", LatestVersion: "v2"}
	fs.datasetVersions["ds-1"] = map[string]*model.DatasetVersion{
		"v1": {ID: "dsv-1", DatasetID: "ds-1", Version: "v1", Status: "failed"},
		"v2": {ID: "dsv-2", DatasetID: "ds-1", Version: "v2", Status: "ready"},
	}
	l := NewExperimentDataLogic(auth.WithInternal(context.Background()), &svc.ServiceContext{Store: fs})

	// 未填版本时回填数据集最新版本；平台数据集引用校验版本存在且 ready
	ed, err := l.Create(types.CreateExperimentDataReq{SourceDataset: "ds-1"})
	if err != nil || ed.SourceDatasetVersion != "v2" {
		t.Fatalf("source dataset latest version not resolved: %+v %v", ed, err)
	}
	if _, err := l.Create(types.CreateExperimentDataReq{SourceDataset: "ds-1", SourceDatasetVersion: "v9"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("missing dataset version err = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Create(types.CreateExperimentDataReq{SourceDataset: "ds-1", SourceDatasetVersion: "v1"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("failed dataset version err = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Create(types.CreateExperimentDataReq{SourceDatasetVersion: "v2"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("version without dataset err = %v, want ErrInvalidArgument", err)
	}

	// 显式 dataVersion 必须全局唯一；显式高位 dv-N 不影响后续自动版本分配
	custom, err := l.Create(types.CreateExperimentDataReq{DataVersion: "custom-v1", SourceDataset: "ds-1", SourceDatasetVersion: "v2"})
	if err != nil || custom.DataVersion != "custom-v1" {
		t.Fatalf("create custom dataVersion failed: %+v %v", custom, err)
	}
	if _, err := l.Create(types.CreateExperimentDataReq{DataVersion: "custom-v1"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate dataVersion err = %v, want ErrConflict", err)
	}
	if _, err := l.Create(types.CreateExperimentDataReq{DataVersion: "dv-100"}); err != nil {
		t.Fatalf("create explicit dv-100 failed: %v", err)
	}
	auto, err := l.Create(types.CreateExperimentDataReq{SourceDataset: "ds-1"})
	if err != nil || auto.DataVersion != "dv-101" {
		t.Fatalf("auto dataVersion after explicit dv-100 = %+v %v, want dv-101", auto, err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func entryKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
