package logic

import (
	"context"
	"errors"
	"sync"
	"testing"

	"base/internal/k8s/k8stest"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type fakeProjectStore struct {
	store.Store
	mu        sync.Mutex
	projects  map[string]*model.Project
	members   map[string]map[string]string // projectID -> username -> role
	createErr error
}

func newFakeProjectStore(seed ...*model.Project) *fakeProjectStore {
	f := &fakeProjectStore{projects: map[string]*model.Project{}, members: map[string]map[string]string{}}
	for _, p := range seed {
		cp := *p
		f.projects[cp.ID] = &cp
	}
	return f
}

func (f *fakeProjectStore) AddProjectMember(_ context.Context, projectID, username, role string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.members == nil {
		f.members = map[string]map[string]string{}
	}
	if f.members[projectID] == nil {
		f.members[projectID] = map[string]string{}
	}
	f.members[projectID][username] = role
	return nil
}

func (f *fakeProjectStore) RemoveProjectMember(_ context.Context, projectID, username string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.members[projectID], username)
	return nil
}

func (f *fakeProjectStore) ListProjectMembers(_ context.Context, projectID string) ([]*model.ProjectMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.ProjectMember, 0, len(f.members[projectID]))
	for username, role := range f.members[projectID] {
		out = append(out, &model.ProjectMember{ProjectID: projectID, Username: username, Role: role})
	}
	return out, nil
}

func (f *fakeProjectStore) IsProjectMember(_ context.Context, projectID, username string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.members[projectID][username]
	return ok, nil
}

func (f *fakeProjectStore) GetProjectMemberRole(_ context.Context, projectID, username string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	role, ok := f.members[projectID][username]
	if !ok {
		return "", store.ErrNotFound
	}
	return role, nil
}

func (f *fakeProjectStore) CreateProject(_ context.Context, p *model.Project) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	if _, ok := f.projects[p.ID]; ok {
		return nil
	}
	if p.Enabled {
		for _, existing := range f.projects {
			if existing.Enabled && existing.Namespace == p.Namespace {
				return errors.New("duplicate namespace")
			}
		}
	}
	cp := *p
	f.projects[p.ID] = &cp
	return nil
}

func (f *fakeProjectStore) GetProject(_ context.Context, id string) (*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.projects[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *p
	return &cp, nil
}

func (f *fakeProjectStore) GetProjectByName(_ context.Context, name string) (*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.projects {
		if p.Name == name {
			cp := *p
			return &cp, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeProjectStore) GetProjectByNamespace(_ context.Context, namespace string) (*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.projects {
		if p.Enabled && p.Namespace == namespace {
			cp := *p
			return &cp, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeProjectStore) ListProjects(_ context.Context, _, _ int) ([]*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.Project, 0, len(f.projects))
	for _, p := range f.projects {
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}

func (f *fakeProjectStore) ListProjectsByOwner(_ context.Context, owner string, _, _ int) ([]*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.Project, 0)
	for _, p := range f.projects {
		if p.Owner == owner {
			cp := *p
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (f *fakeProjectStore) ListProjectsForUser(_ context.Context, username string, _, _ int) ([]*model.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.Project, 0)
	for _, p := range f.projects {
		_, isMember := f.members[p.ID][username]
		if p.Owner == username || isMember {
			cp := *p
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (f *fakeProjectStore) UpdateProject(_ context.Context, p *model.Project) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.projects[p.ID]; !ok {
		return store.ErrNotFound
	}
	cp := *p
	f.projects[p.ID] = &cp
	return nil
}

func (f *fakeProjectStore) DeleteProject(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.projects[id]
	if !ok {
		return store.ErrNotFound
	}
	p.Enabled = false
	return nil
}

func TestP0ProjectNamespaceConflictAndOwnership(t *testing.T) {
	ctx := context.Background()
	fs := newFakeProjectStore(&model.Project{
		ID: "proj-a", Name: "proj-a", Namespace: "ns-a", Owner: "alice", Enabled: true,
	})

	// 1) 非 admin 不能占用其它项目已使用的 namespace（409 冲突），不创建项目
	ctxBob := p0ClaimsCtx("bob", false)
	lb := NewProjectLogic(ctxBob, &svc.ServiceContext{Store: fs})
	if _, err := lb.Create(types.CreateProjectReq{ID: "proj-b", Name: "proj-b", Namespace: "ns-a"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("create with taken namespace = %v, want ErrConflict", err)
	}
	if _, err := fs.GetProject(ctx, "proj-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("conflicting project must not be persisted, got err=%v", err)
	}

	// 2) 同 ID 重试：归属不同用户必须拒绝；归属本人幂等返回既有项目
	if _, err := lb.Create(types.CreateProjectReq{ID: "proj-a", Name: "proj-a", Namespace: "ns-a"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-user same-ID create = %v, want ErrForbidden", err)
	}
	ctxAlice := p0ClaimsCtx("alice", false)
	la := NewProjectLogic(ctxAlice, &svc.ServiceContext{Store: fs})
	got, err := la.Create(types.CreateProjectReq{ID: "proj-a", Name: "proj-a", Namespace: "ns-a"})
	if err != nil || got.ID != "proj-a" || got.Owner != "alice" {
		t.Fatalf("idempotent create by owner = %+v err=%v", got, err)
	}

	// 3) 非 admin 不能通过 Update 把项目 owner 改给别人；admin 可以
	if _, err := la.Update(types.UpdateProjectReq{ID: "proj-a", Owner: "bob"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-admin change owner = %v, want ErrForbidden", err)
	}
	ladm := NewProjectLogic(p0ClaimsCtx("root", true), &svc.ServiceContext{Store: fs})
	if p, err := ladm.Update(types.UpdateProjectReq{ID: "proj-a", Owner: "alice", CPURequest: 2000}); err != nil || p.CPURequest != 2000 {
		t.Fatalf("admin update project = %+v err=%v", p, err)
	}
}

func TestP0ProjectK8sOwnershipAndDelete(t *testing.T) {
	ctx := context.Background()
	// 预置一个归属其它 project 的 namespace
	cluster := k8stest.NewCluster(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "ns-taken",
		Labels: map[string]string{
			"app.kubernetes.io/managed-by":     "mini-compute-platform",
			"mini-compute-platform/project-id": "proj-owner",
		},
	}})
	kc := cluster.Client()
	fs := newFakeProjectStore()
	svcCtx := &svc.ServiceContext{Store: fs, K8s: kc}
	l := NewProjectLogic(p0ClaimsCtx("alice", false), svcCtx)

	// 1) K8s namespace 已被其它 project 占用：拒绝创建且不落 PG
	if _, err := l.Create(types.CreateProjectReq{ID: "proj-new", Name: "proj-new", Namespace: "ns-taken"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("create on foreign k8s namespace = %v, want ErrConflict", err)
	}
	if _, err := fs.GetProject(ctx, "proj-new"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("project must not be persisted when namespace ownership fails")
	}

	// 2) 正常创建：namespace 打上 project-id 标签并落 PG
	if _, err := l.Create(types.CreateProjectReq{ID: "proj-ok", Name: "proj-ok", Namespace: "ns-ok", CPURequest: 1000}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	ns, ok := cluster.Namespace("ns-ok")
	if !ok || ns.Labels["mini-compute-platform/project-id"] != "proj-ok" {
		t.Fatalf("created namespace labels = %+v ok=%v", ns, ok)
	}

	// 3) 落 PG 失败时回滚本次新建的 namespace（不留下孤儿 namespace）
	fs.createErr = errors.New("db write failed")
	if _, err := l.Create(types.CreateProjectReq{ID: "proj-fail", Name: "proj-fail", Namespace: "ns-fail"}); err == nil {
		t.Fatal("expected create failure when PG write fails")
	}
	if _, ok := cluster.Namespace("ns-fail"); ok {
		t.Fatal("newly created namespace should be rolled back after PG failure")
	}
	fs.createErr = nil

	// 4) 删除项目：namespace 归属其它 project 时拒绝且不逻辑删除 PG
	if err := fs.CreateProject(ctx, &model.Project{ID: "proj-mismatch", Name: "proj-mismatch", Namespace: "ns-taken", Owner: "alice", Enabled: true}); err != nil {
		t.Fatalf("seed mismatch project: %v", err)
	}
	if err := l.Delete("proj-mismatch"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete project with foreign namespace = %v, want ErrConflict", err)
	}
	if p, err := fs.GetProject(ctx, "proj-mismatch"); err != nil || !p.Enabled {
		t.Fatalf("mismatch project should stay enabled after refused delete: %+v err=%v", p, err)
	}
	if _, ok := cluster.Namespace("ns-taken"); !ok {
		t.Fatal("foreign namespace must not be deleted")
	}

	// 5) 正常删除：先删归属 namespace 再逻辑删除 PG
	if err := l.Delete("proj-ok"); err != nil {
		t.Fatalf("delete own project: %v", err)
	}
	if _, ok := cluster.Namespace("ns-ok"); ok {
		t.Fatal("owned namespace should be deleted")
	}
	if p, err := fs.GetProject(ctx, "proj-ok"); err != nil || p.Enabled {
		t.Fatalf("project should be logically deleted: %+v err=%v", p, err)
	}
	// 删除后 namespace 可复用
	if _, err := l.Create(types.CreateProjectReq{ID: "proj-reuse", Name: "proj-reuse", Namespace: "ns-ok"}); err != nil {
		t.Fatalf("reuse namespace after delete: %v", err)
	}
}
