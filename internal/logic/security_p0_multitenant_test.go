package logic

import (
	"context"
	"errors"
	"testing"
	"time"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

func p0ClaimsCtx(user string, admin bool) context.Context {
	roles := []string{"submit"}
	if admin {
		roles = []string{"admin"}
	}
	return auth.WithClaims(context.Background(), &auth.Claims{Subject: user, Roles: roles})
}

// TestP0ModelAndExperimentOwnershipIsolation 覆盖 S-04：
// 模型版本与实验数据的 Get/List/Archive/消融对比/关联创建/幂等重试必须按归属隔离。
func TestP0ModelAndExperimentOwnershipIsolation(t *testing.T) {
	fs := newFakeExperimentStore()
	svcCtx := &svc.ServiceContext{Store: fs}
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxBob := p0ClaimsCtx("bob", false)
	ctxAdmin := p0ClaimsCtx("root", true)

	la := NewModelVersionLogic(ctxAlice, svcCtx)
	lb := NewModelVersionLogic(ctxBob, svcCtx)

	// 请求体自报 experimenter=bob 不得影响创建者归属（强制取 JWT subject）。
	mvA, err := la.Create(types.CreateModelVersionReq{
		ID: "mv-a", ModelName: "model-a", Version: "v1",
		AblationGroup: "group-a", Experimenter: "bob",
	})
	if err != nil {
		t.Fatalf("alice create model version: %v", err)
	}
	if mvA.CreatedBy != "alice" {
		t.Fatalf("CreatedBy = %q, want alice (JWT subject must override experimenter)", mvA.CreatedBy)
	}
	if _, err := la.Create(types.CreateModelVersionReq{
		ID: "mv-a2", ModelName: "model-a", Version: "v2",
		AblationGroup: "group-a", BaselineVersionID: "mv-a",
	}); err != nil {
		t.Fatalf("alice create second model version: %v", err)
	}

	// bob 读取/归档/列举/消融对比均被拒绝或为空。
	if _, err := lb.Get("mv-a"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob Get(alice model) = %v, want ErrForbidden", err)
	}
	if _, err := lb.Archive("mv-a"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob Archive(alice model) = %v, want ErrForbidden", err)
	}
	// 幂等路径复用他人 ID 不得返回他人记录。
	if _, err := lb.Create(types.CreateModelVersionReq{ID: "mv-a", ModelName: "model-a", Version: "v1"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob idempotent Create(alice ID) = %v, want ErrForbidden", err)
	}
	// 显式把他人版本设为基线必须拒绝。
	if _, err := lb.Create(types.CreateModelVersionReq{
		ID: "mv-b-baseline", ModelName: "model-b", Version: "v1",
		AblationGroup: "group-b", BaselineVersionID: "mv-a",
	}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob baseline pointing to alice version = %v, want ErrForbidden", err)
	}
	// 自动基线发现同组但不可见的记录时不得采用（不泄露），创建仍可成功且无基线。
	mvBAuto, err := lb.Create(types.CreateModelVersionReq{
		ID: "mv-b2", ModelName: "model-b", Version: "v2", AblationGroup: "group-a",
	})
	if err != nil {
		t.Fatalf("bob create with colliding ablation group: %v", err)
	}
	if mvBAuto.BaselineVersionID != "" {
		t.Errorf("bob auto baseline leaked foreign version: %q", mvBAuto.BaselineVersionID)
	}

	bobList, err := lb.ListFiltered(model.ModelVersionFilter{ModelName: "model-a"})
	if err != nil {
		t.Fatalf("bob list model versions: %v", err)
	}
	if len(bobList) != 0 {
		t.Errorf("bob list should not contain alice versions, got %d", len(bobList))
	}
	if groups, err := lb.ListAblationGroups("", 20); err != nil || len(groups) != 1 || groups[0].VersionCount != 1 {
		t.Errorf("bob ListAblationGroups = %+v, err=%v; want only own mv-b2 (count=1)", groups, err)
	}
	cmp, err := lb.CompareAblationGroup("group-a", 20)
	if err != nil {
		t.Fatalf("bob compare ablation group: %v", err)
	}
	if len(cmp.Versions) != 1 || cmp.Versions[0].ID != "mv-b2" || cmp.BaselineID != "mv-b2" {
		t.Errorf("bob ablation compare should contain only own mv-b2, got baseline=%q versions=%+v", cmp.BaselineID, cmp.Versions)
	}

	// 实验数据：不能读取/列举他人记录，也不能关联他人模型版本。
	eda := NewExperimentDataLogic(ctxAlice, svcCtx)
	edb := NewExperimentDataLogic(ctxBob, svcCtx)
	if _, err := eda.Create(types.CreateExperimentDataReq{ID: "ed-a", ModelVersionID: "mv-a", Experimenter: "alice"}); err != nil {
		t.Fatalf("alice create experiment data: %v", err)
	}
	if _, err := edb.Get("ed-a"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob Get(alice experiment data) = %v, want ErrForbidden", err)
	}
	if _, err := edb.Create(types.CreateExperimentDataReq{ID: "ed-a", Description: "overwrite"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob idempotent Create(alice experiment data) = %v, want ErrForbidden", err)
	}
	if _, err := edb.Create(types.CreateExperimentDataReq{ID: "ed-b", ModelVersionID: "mv-a"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob link alice model version = %v, want ErrForbidden", err)
	}
	bobEDs, err := edb.Search(model.ExperimentDataFilter{})
	if err != nil {
		t.Fatalf("bob search experiment data: %v", err)
	}
	if len(bobEDs) != 0 {
		t.Errorf("bob search leaked alice experiment data: %d", len(bobEDs))
	}

	// 所有者与管理员可见，且列表不丢失关联模型。
	aliceEDs, err := eda.Search(model.ExperimentDataFilter{})
	if err != nil || len(aliceEDs) != 1 || aliceEDs[0].ModelVersion == nil {
		t.Fatalf("alice should see own experiment data with linked model, got %+v err=%v", aliceEDs, err)
	}
	laAdmin := NewModelVersionLogic(ctxAdmin, svcCtx)
	adminList, err := laAdmin.ListFiltered(model.ModelVersionFilter{ModelName: "model-a"})
	if err != nil || len(adminList) != 2 {
		t.Errorf("admin should list all model versions, got %d err=%v", len(adminList), err)
	}
	if _, err := NewModelVersionLogic(ctxAdmin, svcCtx).Get("mv-a"); err != nil {
		t.Errorf("admin Get should succeed: %v", err)
	}

	// 历史无归属数据：非 admin 默认拒绝，admin 可访问。
	fs.mu.Lock()
	fs.models["mv-legacy"] = &model.ModelVersion{ID: "mv-legacy", ModelName: "legacy", Version: "v1", CreatedAt: time.Now()}
	fs.modelOrder = append(fs.modelOrder, "mv-legacy")
	fs.mu.Unlock()
	if _, err := la.Get("mv-legacy"); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice Get(legacy unowned) = %v, want ErrForbidden", err)
	}
	if _, err := NewModelVersionLogic(ctxAdmin, svcCtx).Get("mv-legacy"); err != nil {
		t.Errorf("admin Get(legacy unowned) = %v, want nil", err)
	}
}

// TestP0ExportOwnershipIsolation 覆盖 S-02：
// 导出任务创建/复用/查询/列表/下载均按归属隔离，批量导出目标须可见。
func TestP0ExportOwnershipIsolation(t *testing.T) {
	fs := newFakeExperimentStore()
	svcCtx := &svc.ServiceContext{Store: fs}
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxBob := p0ClaimsCtx("bob", false)
	ctxAdmin := p0ClaimsCtx("root", true)

	if _, err := NewModelVersionLogic(ctxAlice, svcCtx).Create(types.CreateModelVersionReq{
		ID: "mv-a", ModelName: "model-a", Version: "v1",
	}); err != nil {
		t.Fatalf("alice create model version: %v", err)
	}
	la := NewExportLogic(ctxAlice, svcCtx)
	job, err := la.Create(types.CreateExportJobReq{
		ID: "exp-a", Type: "model_version", TargetIDs: []string{"mv-a"}, Format: "zip",
	})
	if err != nil {
		t.Fatalf("alice create export: %v", err)
	}
	if job.CreatedBy != "alice" {
		t.Errorf("export CreatedBy = %q, want alice", job.CreatedBy)
	}
	waitExportJob(t, la, "exp-a")

	lb := NewExportLogic(ctxBob, svcCtx)
	if _, err := lb.Get("exp-a"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob Get(alice export) = %v, want ErrForbidden", err)
	}
	if _, _, err := lb.DownloadPath("exp-a"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob DownloadPath(alice export) = %v, want ErrForbidden", err)
	}
	if jobs, err := lb.List(20, 0); err != nil || len(jobs) != 0 {
		t.Errorf("bob List exports = %d err=%v, want 0", len(jobs), err)
	}
	if _, err := lb.Create(types.CreateExportJobReq{
		ID: "exp-b", Type: "model_version", TargetIDs: []string{"mv-a"}, Format: "zip",
	}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob export alice target = %v, want ErrForbidden", err)
	}
	if _, err := lb.Create(types.CreateExportJobReq{
		ID: "exp-a", Type: "model_version", TargetIDs: []string{"mv-a"}, Format: "zip",
	}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob reuse alice export ID = %v, want ErrForbidden", err)
	}

	// 管理员与显式内部服务主体不受过滤影响。
	laAdmin := NewExportLogic(ctxAdmin, svcCtx)
	if _, err := laAdmin.Get("exp-a"); err != nil {
		t.Errorf("admin Get export: %v", err)
	}
	if jobs, err := laAdmin.List(20, 0); err != nil || len(jobs) != 1 {
		t.Errorf("admin List exports = %d err=%v, want 1", len(jobs), err)
	}
	if jobs, err := NewExportLogic(auth.WithInternal(context.Background()), svcCtx).List(20, 0); err != nil || len(jobs) != 1 {
		t.Errorf("internal List exports = %d err=%v, want 1", len(jobs), err)
	}
	if _, err := NewExportLogic(context.Background(), svcCtx).List(20, 0); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("no-claims List exports err=%v, want ErrUnauthorized", err)
	}
}

// TestP0EvaluationIsolation 覆盖 S-03：评测创建者归属、Get 403、List 过滤与项目域校验。
func TestP0EvaluationIsolation(t *testing.T) {
	fs := newFakeExperimentStore()
	fs.projects["proj-a"] = &model.Project{ID: "proj-a", Name: "proj-a", Owner: "alice"}
	svcCtx := &svc.ServiceContext{Store: fs}
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxBob := p0ClaimsCtx("bob", false)
	ctxAdmin := p0ClaimsCtx("root", true)

	la := NewInferenceLogic(ctxAlice, svcCtx)
	created, err := la.CreateEvaluation(&types.CreateInferenceEvaluationReq{
		Model:   "demo-model",
		Samples: []types.InferenceEvalSampleReq{{Input: "hello", Expected: "world"}},
	}, "alice")
	if err != nil {
		t.Fatalf("alice create evaluation: %v", err)
	}
	if created.CreatedBy != "alice" {
		t.Fatalf("evaluation CreatedBy = %q, want alice", created.CreatedBy)
	}
	// 等待异步失败落库（Gateway 为 nil），确保并发写不会影响隔离断言。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if e, err := la.GetEvaluation(created.ID); err == nil && e.Status == "Failed" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	lb := NewInferenceLogic(ctxBob, svcCtx)
	if _, err := lb.GetEvaluation(created.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob Get(alice evaluation) = %v, want ErrForbidden", err)
	}
	if list, err := lb.ListEvaluations("", "20"); err != nil || len(list) != 0 {
		t.Errorf("bob List evaluations = %d err=%v, want 0", len(list), err)
	}
	// 不能把评测挂到他人项目下。
	_, err = lb.CreateEvaluation(&types.CreateInferenceEvaluationReq{
		Model:     "demo-model",
		Samples:   []types.InferenceEvalSampleReq{{Input: "x"}},
		ProjectID: "proj-a",
	}, "bob")
	if !errors.Is(err, ErrForbidden) {
		t.Errorf("bob create evaluation in alice project = %v, want ErrForbidden", err)
	}
	// 未知项目返回参数错误。
	_, err = lb.CreateEvaluation(&types.CreateInferenceEvaluationReq{
		Model:     "demo-model",
		Samples:   []types.InferenceEvalSampleReq{{Input: "x"}},
		ProjectID: "no-such-project",
	}, "bob")
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("bob create evaluation in unknown project = %v, want ErrInvalidArgument", err)
	}

	if _, err := NewInferenceLogic(ctxAdmin, svcCtx).GetEvaluation(created.ID); err != nil {
		t.Errorf("admin Get evaluation: %v", err)
	}
	if list, err := NewInferenceLogic(ctxAdmin, svcCtx).ListEvaluations("", "20"); err != nil || len(list) != 1 {
		t.Errorf("admin List evaluations = %d err=%v, want 1", len(list), err)
	}
}

// TestP0ProjectScopeAndMembership 覆盖 S-05：projectId 归属校验、项目成员共享读取、非成员隔离。
func TestP0ProjectScopeAndMembership(t *testing.T) {
	fs := newFakeExperimentStore()
	fs.projects["proj-a"] = &model.Project{ID: "proj-a", Name: "proj-a", Owner: "alice"}
	fs.members["proj-a"] = map[string]bool{"bob": true}
	svcCtx := &svc.ServiceContext{Store: fs}
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxBob := p0ClaimsCtx("bob", false)
	ctxCarol := p0ClaimsCtx("carol", false)

	mv, err := NewModelVersionLogic(ctxAlice, svcCtx).Create(types.CreateModelVersionReq{
		ID: "mv-proj", ModelName: "model-p", Version: "v1", ProjectID: "proj-a",
	})
	if err != nil {
		t.Fatalf("alice create project model version: %v", err)
	}
	if mv.ProjectID != "proj-a" || mv.CreatedBy != "alice" {
		t.Fatalf("unexpected ownership fields: %+v", mv)
	}
	// 项目成员 bob 可读、可列出、可在项目下创建。
	lb := NewModelVersionLogic(ctxBob, svcCtx)
	if _, err := lb.Get("mv-proj"); err != nil {
		t.Errorf("project member bob Get: %v", err)
	}
	if items, err := lb.ListFiltered(model.ModelVersionFilter{ModelName: "model-p"}); err != nil || len(items) != 1 {
		t.Errorf("project member bob list = %d err=%v, want 1", len(items), err)
	}
	if _, err := lb.Create(types.CreateModelVersionReq{
		ID: "mv-proj-bob", ModelName: "model-p", Version: "v2", ProjectID: "proj-a",
	}); err != nil {
		t.Errorf("project member bob create in project: %v", err)
	}

	// 非成员 carol 全部拒绝。
	lc := NewModelVersionLogic(ctxCarol, svcCtx)
	if _, err := lc.Get("mv-proj"); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-member carol Get = %v, want ErrForbidden", err)
	}
	if items, err := lc.ListFiltered(model.ModelVersionFilter{ModelName: "model-p"}); err != nil || len(items) != 0 {
		t.Errorf("non-member carol list = %d err=%v, want 0", len(items), err)
	}
	if _, err := lc.Create(types.CreateModelVersionReq{
		ID: "mv-carol", ModelName: "model-p", Version: "v3", ProjectID: "proj-a",
	}); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-member carol create in project = %v, want ErrForbidden", err)
	}
}
