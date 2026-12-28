package logic

import (
	"errors"
	"testing"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

func TestProjectMembersLifecycleAndAuthorization(t *testing.T) {
	fs := newFakeProjectStore(&model.Project{
		ID: "proj-a", Name: "proj-a", Namespace: "ns-a", Owner: "alice", Enabled: true,
	})
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxBob := p0ClaimsCtx("bob", false)
	ctxCarol := p0ClaimsCtx("carol", false)
	la := NewProjectLogic(ctxAlice, &svc.ServiceContext{Store: fs})
	lb := NewProjectLogic(ctxBob, &svc.ServiceContext{Store: fs})
	lc := NewProjectLogic(ctxCarol, &svc.ServiceContext{Store: fs})

	// owner adds bob as developer
	m, err := la.AddMember("proj-a", "bob", "developer")
	if err != nil || m.Username != "bob" || m.Role != "developer" {
		t.Fatalf("owner add member = %+v err=%v", m, err)
	}
	// bob (member) can read project + members, but cannot add/remove members
	if _, err := lb.Get("proj-a"); err != nil {
		t.Fatalf("member should access project: %v", err)
	}
	// shared projects must appear in member's project list and pass project-name checks
	if list, err := lb.List(20, 0); err != nil || len(list) != 1 || list[0].ID != "proj-a" {
		t.Fatalf("member project list = %+v err=%v, want proj-a", list, err)
	}
	if p, err := requireProjectAccessByName(ctxBob, fs, "proj-a"); err != nil || p == nil || p.ID != "proj-a" {
		t.Fatalf("member project-by-name access = %+v err=%v", p, err)
	}
	if list, err := lc.List(20, 0); err != nil || len(list) != 0 {
		t.Fatalf("non-member project list = %+v err=%v, want empty", list, err)
	}
	names, err := accessibleProjectNames(ctxBob, fs)
	if err != nil || len(names) != 1 || names[0] != "proj-a" {
		t.Fatalf("member accessible project names = %v err=%v", names, err)
	}
	if members, err := lb.ListMembers("proj-a"); err != nil || len(members) != 1 {
		t.Fatalf("member list = %+v err=%v", members, err)
	}
	if _, err := lb.AddMember("proj-a", "carol", "viewer"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member add member = %v, want ErrForbidden", err)
	}
	if err := lb.RemoveMember("proj-a", "bob"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member remove member = %v, want ErrForbidden", err)
	}
	// carol (non-member) cannot read project or members
	if _, err := lc.Get("proj-a"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member get project = %v, want ErrForbidden", err)
	}
	if _, err := lc.ListMembers("proj-a"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member list members = %v, want ErrForbidden", err)
	}
	// owner cannot remove self/owner
	if err := la.RemoveMember("proj-a", "alice"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("owner remove self = %v, want ErrInvalidArgument", err)
	}
	// invalid role rejected
	if _, err := la.AddMember("proj-a", "carol", "superuser"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("invalid role = %v, want ErrInvalidArgument", err)
	}
	// owner removes bob; bob loses access
	if err := la.RemoveMember("proj-a", "bob"); err != nil {
		t.Fatalf("owner remove member: %v", err)
	}
	if _, err := lb.Get("proj-a"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("removed member get project = %v, want ErrForbidden", err)
	}
	if list, err := lb.List(20, 0); err != nil || len(list) != 0 {
		t.Fatalf("removed member project list = %+v err=%v, want empty", list, err)
	}
	if _, err := requireProjectAccessByName(ctxBob, fs, "proj-a"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("removed member project-by-name = %v, want ErrForbidden", err)
	}
	// admin can manage members even not owner
	ladm := NewProjectLogic(p0ClaimsCtx("root", true), &svc.ServiceContext{Store: fs})
	if _, err := ladm.AddMember("proj-a", "carol", "viewer"); err != nil {
		t.Fatalf("admin add member: %v", err)
	}
	if err := ladm.RemoveMember("proj-a", "carol"); err != nil {
		t.Fatalf("admin remove member: %v", err)
	}
}

func TestProjectMemberRoleCapabilityMatrix(t *testing.T) {
	fs := newFakeProjectStore(&model.Project{
		ID: "proj-r", Name: "proj-r", Namespace: "ns-r", Owner: "alice", Enabled: true,
	})
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxViewer := p0ClaimsCtx("vera", false)
	ctxDev := p0ClaimsCtx("dave", false)
	ctxProjAdmin := p0ClaimsCtx("pam", false)
	owner := NewProjectLogic(ctxAlice, &svc.ServiceContext{Store: fs})
	for _, m := range []struct{ user, role string }{{"vera", "viewer"}, {"dave", "developer"}, {"pam", "admin"}} {
		if _, err := owner.AddMember("proj-r", m.user, m.role); err != nil {
			t.Fatalf("seed member %s/%s: %v", m.user, m.role, err)
		}
	}
	lViewer := NewProjectLogic(ctxViewer, &svc.ServiceContext{Store: fs})
	lDev := NewProjectLogic(ctxDev, &svc.ServiceContext{Store: fs})
	lProjAdmin := NewProjectLogic(ctxProjAdmin, &svc.ServiceContext{Store: fs})

	// 项目内 admin 可管理成员与配置；viewer/developer 不可。
	if _, err := lProjAdmin.AddMember("proj-r", "newbie", "viewer"); err != nil {
		t.Fatalf("project admin add member: %v", err)
	}
	for name, l := range map[string]*ProjectLogic{"viewer": lViewer, "developer": lDev} {
		if _, err := l.AddMember("proj-r", "x", "viewer"); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s add member = %v, want ErrForbidden", name, err)
		}
		if err := l.RemoveMember("proj-r", "newbie"); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s remove member = %v, want ErrForbidden", name, err)
		}
		if _, err := l.Update(types.UpdateProjectReq{ID: "proj-r", TokenBudget: 999}); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s update project = %v, want ErrForbidden", name, err)
		}
		if err := l.Delete("proj-r"); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s delete project = %v, want ErrForbidden", name, err)
		}
	}

	// 项目内 admin 可通过项目写校验；viewer 只读被拒；developer 允许创建项目域资源。
	if err := requireProjectScope(ctxProjAdmin, fs, "proj-r"); err != nil {
		t.Fatalf("project admin project write scope: %v", err)
	}
	if err := requireProjectScope(ctxDev, fs, "proj-r"); err != nil {
		t.Fatalf("developer project write scope: %v", err)
	}
	if err := requireProjectScope(ctxViewer, fs, "proj-r"); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer create resource in project = %v, want ErrForbidden", err)
	}

	// 写资源校验：资源创建者/owner/developer 放行，viewer 拒绝；读访问仍放行。
	if err := requireResourceWrite(ctxViewer, fs, "alice", "proj-r", "model version mv-1"); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer resource write = %v, want ErrForbidden", err)
	}
	if err := requireResourceAccess(ctxViewer, fs, "alice", "proj-r", "model version mv-1"); err != nil {
		t.Errorf("viewer resource read should stay allowed: %v", err)
	}
	if err := requireResourceWrite(ctxDev, fs, "alice", "proj-r", "model version mv-1"); err != nil {
		t.Errorf("developer resource write: %v", err)
	}

	// 项目 viewer 不能在该项目下创建新 API Key（写权限校验先于落库）。
	infViewer := NewInferenceLogic(ctxViewer, &svc.ServiceContext{Store: fs})
	if _, err := infViewer.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-viewer", Project: "proj-r"}, "vera"); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer create api key = %v, want ErrForbidden", err)
	}
}
