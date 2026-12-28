package logic

import (
	"context"
	"errors"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

type rotateAPIKeyStore struct {
	store.Store
	keys         map[string]*model.InferenceAPIKey
	audits       int
	projects     map[string]*model.Project
	failRevoke   bool
	failExpire   bool
	createCount  int
	revokeCount  int
	expireCalled int
}

func (f *rotateAPIKeyStore) GetInferenceAPIKey(_ context.Context, id string) (*model.InferenceAPIKey, error) {
	k, ok := f.keys[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *k
	return &cp, nil
}

func (f *rotateAPIKeyStore) CreateInferenceAPIKey(_ context.Context, k *model.InferenceAPIKey) error {
	f.createCount++
	cp := *k
	f.keys[k.ID] = &cp
	return nil
}

func (f *rotateAPIKeyStore) RevokeInferenceAPIKey(_ context.Context, id string) error {
	f.revokeCount++
	if f.failRevoke {
		return errors.New("db down")
	}
	k, ok := f.keys[id]
	if !ok {
		return store.ErrNotFound
	}
	k.Enabled = false
	return nil
}

func (f *rotateAPIKeyStore) SetInferenceAPIKeyExpiresAt(_ context.Context, id string, expiresAt *time.Time) error {
	f.expireCalled++
	if f.failExpire {
		return errors.New("db down")
	}
	k, ok := f.keys[id]
	if !ok {
		return store.ErrNotFound
	}
	if expiresAt != nil {
		t := *expiresAt
		k.ExpiresAt = &t
	} else {
		k.ExpiresAt = nil
	}
	return nil
}

func (f *rotateAPIKeyStore) CreateAuditLog(_ context.Context, _, _, _, _ string, _ any, _ string) error {
	f.audits++
	return nil
}

func (f *rotateAPIKeyStore) GetProjectByName(_ context.Context, name string) (*model.Project, error) {
	if p, ok := f.projects[name]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, store.ErrNotFound
}

func newRotateFixture() (*rotateAPIKeyStore, *model.InferenceAPIKey) {
	future := time.Now().Add(24 * time.Hour)
	old := &model.InferenceAPIKey{
		ID: "key-old", Name: "ci-key", KeyPrefix: "sk-old", KeyHash: "old-hash",
		Project: "team-a", Scopes: []string{"inference:invoke", "models:list"},
		AllowedModels: []string{"qwen-plus"}, AllowedProjects: []string{"team-a"},
		RPMLimit: 120, TPMLimit: 50000, TokenBudget: 100000, Enabled: true,
		ExpiresAt: &future, CreatedBy: "alice",
	}
	st := &rotateAPIKeyStore{
		keys:     map[string]*model.InferenceAPIKey{old.ID: old},
		projects: map[string]*model.Project{"team-a": {ID: "p1", Name: "team-a", Owner: "alice", Enabled: true}},
	}
	return st, old
}

func TestRotateAPIKeyImmediateRevokeInheritsPolicy(t *testing.T) {
	st, old := newRotateFixture()
	ctx := p0ClaimsCtx("alice", false)
	l := NewInferenceLogic(ctx, &svc.ServiceContext{Store: st, Config: config.Config{}})

	resp, err := l.RotateAPIKey(old.ID, nil, "alice")
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if resp.APIKey == "" || resp.RotatedFrom != old.ID || resp.ID == "" || resp.ID == old.ID {
		t.Fatalf("unexpected rotate response: %+v", resp)
	}
	if resp.Name != old.Name || resp.Project != old.Project || resp.RPMLimit != 120 || resp.TPMLimit != 50000 || resp.TokenBudget != 100000 {
		t.Fatalf("new key did not inherit policy: %+v", resp)
	}
	if len(resp.Scopes) != 2 || len(resp.AllowedModels) != 1 || len(resp.AllowedProjects) != 1 || resp.AllowedModels[0] != "qwen-plus" {
		t.Fatalf("new key did not inherit scopes/allowlists: %+v", resp)
	}
	if resp.ExpiresAt == nil || !resp.ExpiresAt.Equal(*old.ExpiresAt) {
		t.Fatalf("expected expiry inherited, got %v want %v", resp.ExpiresAt, old.ExpiresAt)
	}
	if st.keys[old.ID].Enabled {
		t.Fatalf("old key should be revoked immediately")
	}
	newKey := st.keys[resp.ID]
	if newKey == nil || !newKey.Enabled || newKey.CreatedBy != "alice" || newKey.KeyHash == old.KeyHash || newKey.KeyPrefix != resp.KeyPrefix {
		t.Fatalf("new key persisted incorrectly: %+v", newKey)
	}
	if st.audits != 1 || st.createCount != 1 || st.revokeCount != 1 || st.expireCalled != 0 {
		t.Fatalf("unexpected store calls: %+v", st)
	}
}

func TestRotateAPIKeyGracePeriodKeepsOldKeyUntilDeadline(t *testing.T) {
	st, old := newRotateFixture()
	old.ExpiresAt = nil // 无过期时间，宽限期生效
	l := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st, Config: config.Config{}})

	before := time.Now()
	resp, err := l.RotateAPIKey(old.ID, &types.RotateInferenceAPIKeyReq{GraceSeconds: 3600}, "")
	if err != nil {
		t.Fatalf("rotate with grace: %v", err)
	}
	after := time.Now()
	if resp.ExpiresAt != nil {
		t.Fatalf("new key should have no expiry when old has none and expiresAt omitted: %v", resp.ExpiresAt)
	}
	got := st.keys[old.ID]
	if !got.Enabled {
		t.Fatalf("old key should stay enabled during grace period")
	}
	if got.ExpiresAt == nil || got.ExpiresAt.Before(before.Add(3600*time.Second)) || got.ExpiresAt.After(after.Add(3600*time.Second)) {
		t.Fatalf("unexpected old key grace deadline: %v", got.ExpiresAt)
	}
	if st.revokeCount != 0 || st.expireCalled != 1 || st.audits != 1 {
		t.Fatalf("unexpected store calls: revoke=%d expire=%d audits=%d", st.revokeCount, st.expireCalled, st.audits)
	}
}

func TestRotateAPIKeyGraceDoesNotExtendEarlierOldExpiry(t *testing.T) {
	st, old := newRotateFixture()
	earlier := time.Now().Add(10 * time.Minute)
	old.ExpiresAt = &earlier
	l := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st, Config: config.Config{}})

	if _, err := l.RotateAPIKey(old.ID, &types.RotateInferenceAPIKeyReq{GraceSeconds: 3600}, ""); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	got := st.keys[old.ID].ExpiresAt
	if got == nil || !got.Before(earlier.Add(time.Second)) {
		t.Fatalf("old key expiry must not be extended past original deadline: got %v want <= %v", got, earlier)
	}
}

func TestRotateAPIKeyValidationAndAuthorization(t *testing.T) {
	st, old := newRotateFixture()
	ownCtx := p0ClaimsCtx("alice", false)
	otherCtx := p0ClaimsCtx("bob", false)
	adminCtx := p0ClaimsCtx("root", true)

	for _, grace := range []int{-1, 7*24*3600 + 1} {
		l := NewInferenceLogic(ownCtx, &svc.ServiceContext{Store: st, Config: config.Config{}})
		if _, err := l.RotateAPIKey(old.ID, &types.RotateInferenceAPIKeyReq{GraceSeconds: grace}, ""); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("grace=%d want ErrInvalidArgument, got %v", grace, err)
		}
	}

	lOther := NewInferenceLogic(otherCtx, &svc.ServiceContext{Store: st, Config: config.Config{}})
	if _, err := lOther.RotateAPIKey(old.ID, nil, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("other user rotate want ErrForbidden, got %v", err)
	}

	if _, err := lOther.RotateAPIKey("missing", nil, ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing key want ErrNotFound, got %v", err)
	}

	disabled := *old
	disabled.ID, disabled.Enabled = "key-disabled", false
	st.keys[disabled.ID] = &disabled
	lOwn := NewInferenceLogic(ownCtx, &svc.ServiceContext{Store: st, Config: config.Config{}})
	if _, err := lOwn.RotateAPIKey(disabled.ID, nil, ""); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("disabled key rotate want ErrInvalidArgument, got %v", err)
	}

	// 项目 owner 可轮转成员创建的 Key；admin 可轮转任意 Key
	memberKey := *old
	memberKey.ID, memberKey.CreatedBy = "key-member", "bob"
	st.keys[memberKey.ID] = &memberKey
	if _, err := lOwn.RotateAPIKey(memberKey.ID, nil, ""); err != nil {
		t.Errorf("project owner rotate member key: %v", err)
	}
	adminKey := *old
	adminKey.ID, adminKey.CreatedBy, adminKey.Project = "key-admin-target", "bob", "other"
	st.keys[adminKey.ID] = &adminKey
	lAdmin := NewInferenceLogic(adminCtx, &svc.ServiceContext{Store: st, Config: config.Config{}})
	if _, err := lAdmin.RotateAPIKey(adminKey.ID, nil, "root"); err != nil {
		t.Errorf("admin rotate arbitrary key: %v", err)
	}

	// 自定义 expiresAt 覆盖旧过期时间
	custom := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)
	resp, err := lOwn.RotateAPIKey(old.ID, &types.RotateInferenceAPIKeyReq{ExpiresAt: &custom}, "")
	if err != nil {
		t.Fatalf("rotate custom expiry: %v", err)
	}
	if resp.ExpiresAt == nil || !resp.ExpiresAt.Equal(custom) {
		t.Fatalf("custom expiry not honored: got %v want %v", resp.ExpiresAt, custom)
	}
}

func TestRotateAPIKeyCompensatesWhenRetiringOldKeyFails(t *testing.T) {
	st, old := newRotateFixture()
	st.failRevoke = true
	l := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st, Config: config.Config{}})

	if _, err := l.RotateAPIKey(old.ID, nil, ""); err == nil {
		t.Fatal("expected error when old key revoke fails")
	}
	if st.createCount != 1 {
		t.Fatalf("expected one new key created, got %d", st.createCount)
	}
	// 新 Key 应被补偿吊销（revoke 调用第 2 次）
	if st.revokeCount != 2 {
		t.Fatalf("expected compensating revoke of new key, revoke calls=%d", st.revokeCount)
	}
	if st.audits != 0 {
		t.Fatalf("failed rotation must not write audit log, got %d", st.audits)
	}

	st2, old2 := newRotateFixture()
	st2.failExpire = true
	l2 := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st2, Config: config.Config{}})
	if _, err := l2.RotateAPIKey(old2.ID, &types.RotateInferenceAPIKeyReq{GraceSeconds: 60}, ""); err == nil {
		t.Fatal("expected error when setting grace expiry fails")
	}
	if st2.revokeCount != 1 || st2.audits != 0 {
		t.Fatalf("expected compensation revoke without audit, revoke=%d audits=%d", st2.revokeCount, st2.audits)
	}
}
