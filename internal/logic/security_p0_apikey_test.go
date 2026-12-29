package logic

import (
	"context"
	"errors"
	"testing"

	"base/internal/auth"
	"base/internal/config"
	"base/internal/gateway"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

type p0APIKeyStore struct {
	store.Store
	created  *model.InferenceAPIKey
	audits   int
	projects map[string]*model.Project
}

func (f *p0APIKeyStore) CreateInferenceAPIKey(_ context.Context, k *model.InferenceAPIKey) error {
	cp := *k
	f.created = &cp
	return nil
}
func (f *p0APIKeyStore) CreateAuditLog(_ context.Context, _, _, _, _ string, _ any, _ string) error {
	f.audits++
	return nil
}
func (f *p0APIKeyStore) GetProjectByName(_ context.Context, name string) (*model.Project, error) {
	if p, ok := f.projects[name]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, store.ErrNotFound
}
func (f *p0APIKeyStore) IsProjectMember(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}
func (f *p0APIKeyStore) GetProjectMemberRole(_ context.Context, _, _ string) (string, error) {
	return "", store.ErrNotFound
}

func TestP0CreateAPIKeyValidatesAndNormalizesScopes(t *testing.T) {
	st := &p0APIKeyStore{projects: map[string]*model.Project{}}
	ctx := auth.WithInternal(context.Background())
	l := NewInferenceLogic(ctx, &svc.ServiceContext{Store: st, Config: config.Config{}})

	// 缺省 scope -> 默认最小权限集合
	resp, err := l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-default"}, "alice")
	if err != nil {
		t.Fatalf("create default key: %v", err)
	}
	if st.created == nil || len(st.created.Scopes) != 2 || st.created.Scopes[0] != ports.ScopeInferenceInvoke || st.created.Scopes[1] != ports.ScopeModelsList {
		t.Fatalf("expected default scopes, got %+v", st.created)
	}
	if resp.Project != "default" || resp.APIKey == "" {
		t.Fatalf("unexpected resp: %+v", resp)
	}

	// 去空白/去重/规范化 AllowedModels
	_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{
		Name: "k-normalized", Project: "default",
		Scopes:        []string{" models:list ", "models:list", "inference:invoke"},
		AllowedModels: []string{" m1 ", "m1", "m2"},
	}, "alice")
	if err != nil {
		t.Fatalf("create normalized key: %v", err)
	}
	if len(st.created.Scopes) != 2 || len(st.created.AllowedModels) != 2 {
		t.Fatalf("expected deduped scopes/models, got scopes=%v models=%v", st.created.Scopes, st.created.AllowedModels)
	}

	// 未知 / 过时 scope 拒绝（不静默接受）
	for _, bad := range [][]string{{"inference:read"}, {"inference:admin"}, {"models:list", ""}} {
		_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-bad", Scopes: bad}, "alice")
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("scopes=%v want ErrInvalidArgument, got %v", bad, err)
		}
	}

	// AllowedModels 空元素拒绝
	_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-empty-model", AllowedModels: []string{"m1", " "}}, "alice")
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("empty allowedModels entry want ErrInvalidArgument, got %v", err)
	}

	// 非 default 项目不存在 / 停用 -> 拒绝
	_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-missing-proj", Project: "ghost"}, "alice")
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("missing project want ErrInvalidArgument, got %v", err)
	}
	st.projects["team-a"] = &model.Project{ID: "p1", Name: "team-a", Owner: "alice", Enabled: true}
	_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-team-a", Project: "team-a", AllowedProjects: []string{"team-a"}}, "alice")
	if err != nil {
		t.Fatalf("valid project key: %v", err)
	}
	_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-team-a-bad-allow", Project: "team-a", AllowedProjects: []string{"other"}}, "alice")
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("allowedProjects excluding key project want ErrInvalidArgument, got %v", err)
	}
	st.projects["disabled"] = &model.Project{ID: "p2", Name: "disabled", Owner: "alice", Enabled: false}
	_, err = l.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-disabled", Project: "disabled"}, "alice")
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("disabled project want ErrInvalidArgument, got %v", err)
	}

	// 非 admin 不能绑定他人项目
	otherCtx := p0ClaimsCtx("bob", false)
	lOther := NewInferenceLogic(otherCtx, &svc.ServiceContext{Store: st, Config: config.Config{}})
	_, err = lOther.CreateAPIKey(&types.CreateInferenceAPIKeyReq{Name: "k-steal", Project: "team-a"}, "bob")
	if !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin binding another project want ErrForbidden, got %v", err)
	}
}

func TestP0BatchInferenceRequiresInvokeScope(t *testing.T) {
	ctx := context.Background()
	gw := gateway.New(config.GatewayConfig{}, nil)
	l := NewInferenceLogic(ctx, &svc.ServiceContext{Gateway: gw, Config: config.Config{}})
	req := &types.BatchInferenceReq{Items: []types.PlaygroundReq{{Model: "m1", Messages: []types.ChatMessage{{Role: "user", Content: "hi"}}}}}
	ident := ports.Identity{APIKeyID: "key-models", Project: "default", Scopes: []string{ports.ScopeModelsList}}
	_, err := l.BatchInference(req, ident, "127.0.0.1")
	if !errors.Is(err, ports.ErrScopeNotAllowed) {
		t.Fatalf("batch without invoke scope want ErrScopeNotAllowed, got %v", err)
	}
}
