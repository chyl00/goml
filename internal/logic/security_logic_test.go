package logic

import (
	"context"
	"errors"
	"strings"
	"testing"

	"base/internal/auth"
	"base/internal/config"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

func TestActorSubmitterAndOwnerAccess(t *testing.T) {
	plain := context.Background()
	if got := actorSubmitter(plain, " legacy "); got != "" {
		t.Fatalf("no claims must not trust requested submitter, got %q", got)
	}
	if actorCanAccessOwner(plain, "bob") {
		t.Fatal("no claims must be denied by default")
	}
	ctxInternal := auth.WithInternal(plain)
	if got := actorSubmitter(ctxInternal, " legacy "); got != "legacy" {
		t.Fatalf("explicit internal subject should fallback to requested submitter, got %q", got)
	}
	if !actorCanAccessOwner(ctxInternal, "bob") {
		t.Fatal("explicit internal subject should access any resource")
	}
	ctxAlice := auth.WithClaims(plain, &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	if got := actorSubmitter(ctxAlice, "attacker"); got != "alice" {
		t.Fatalf("authenticated request must override submitter, got %q", got)
	}
	if !actorCanAccessOwner(ctxAlice, "alice") {
		t.Fatal("owner should access own resource")
	}
	if actorCanAccessOwner(ctxAlice, "bob") {
		t.Fatal("non-admin must not access other user's resource")
	}
	ctxAdmin := auth.WithClaims(plain, &auth.Claims{Subject: "root", Roles: []string{"admin"}})
	if !actorCanAccessOwner(ctxAdmin, "bob") {
		t.Fatal("admin should access any resource")
	}
}

func TestValidateInferenceServiceSSRF(t *testing.T) {
	l := &InferenceLogic{ctx: context.Background(), svcCtx: &svc.ServiceContext{
		Config: config.Config{Gateway: config.GatewayConfig{AllowPrivateEndpoints: false}},
	}}
	base := func() *model.InferenceService {
		return &model.InferenceService{
			ID: "isvc-1", ModelName: "m", Backend: "external", Endpoint: "http://8.8.8.8:8000",
			Port: 8000, MaxConcurrency: 8, HealthPath: "/health",
		}
	}
	if err := l.validateInferenceService(base()); err != nil {
		t.Fatalf("public endpoint should pass: %v", err)
	}
	for _, endpoint := range []string{
		"http://169.254.169.254/latest/meta-data",
		"http://127.0.0.1:8000",
		"http://10.0.0.5:8000",
		"file:///etc/passwd",
		"",
	} {
		s := base()
		s.Endpoint = endpoint
		if err := l.validateInferenceService(s); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("endpoint %q should be rejected with invalid argument, got %v", endpoint, err)
		}
	}
	// allowPrivate=true 时本地 vLLM 私网端点允许，但元数据地址仍拒绝
	l.svcCtx.Config.Gateway.AllowPrivateEndpoints = true
	local := base()
	local.Endpoint = "http://127.0.0.1:8000"
	if err := l.validateInferenceService(local); err != nil {
		t.Fatalf("loopback endpoint should pass when allowPrivateEndpoints=true: %v", err)
	}
	meta := base()
	meta.Endpoint = "http://169.254.169.254"
	if err := l.validateInferenceService(meta); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("link-local metadata must always be rejected, got %v", err)
	}
	// k8s 模式下副本数/NodePort 上限校验（Update 与 Submit 共用）
	k := &model.InferenceService{
		Backend: "k8s", Image: "vllm:latest", ServiceType: "NodePort", Port: 8000,
		Replicas: 101, MinReplicas: 1, MaxReplicas: 101, HealthPath: "/health",
	}
	if err := l.validateInferenceService(k); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("replicas>100 should be rejected, got %v", err)
	}
	k.Replicas, k.MaxReplicas = 1, 2
	k.NodePort = 80
	if err := l.validateInferenceService(k); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("invalid nodePort should be rejected, got %v", err)
	}
	k.NodePort = 30080
	if err := l.validateInferenceService(k); err != nil {
		t.Fatalf("valid k8s service config should pass: %v", err)
	}
	k.HealthPath = "//evil"
	if err := l.validateInferenceService(k); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("bad healthPath should be rejected, got %v", err)
	}
	_ = strings.TrimSpace("")
}

type fakeInferenceStore struct {
	store.Store
	created *model.InferenceService
}

func (f *fakeInferenceStore) GetInferenceService(_ context.Context, id string) (*model.InferenceService, error) {
	if f.created != nil && f.created.ID == id {
		c := *f.created
		return &c, nil
	}
	return nil, store.ErrNotFound
}

func (f *fakeInferenceStore) GetInferenceServiceByModel(_ context.Context, modelName string) (*model.InferenceService, error) {
	if f.created != nil && f.created.ModelName == modelName {
		c := *f.created
		return &c, nil
	}
	return nil, store.ErrNotFound
}

func (f *fakeInferenceStore) CreateInferenceService(_ context.Context, svc *model.InferenceService) error {
	c := *svc
	f.created = &c
	return nil
}

func TestInferenceSubmitForcesJWTSubmitterAndRejectsForeignID(t *testing.T) {
	fs := &fakeInferenceStore{}
	svcCtx := &svc.ServiceContext{
		Store: fs,
		Config: config.Config{Gateway: config.GatewayConfig{
			DefaultMaxConcurrency: 8, AllowPrivateEndpoints: true,
		}},
	}
	ctx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	l := NewInferenceLogic(ctx, svcCtx)
	resp, status, err := l.Submit(&types.SubmitInferenceServiceReq{
		ID: "svc-a", ModelName: "m1", Backend: "external", Endpoint: "http://127.0.0.1:8000",
		Submitter: "attacker",
	})
	if err != nil || status != 201 || resp.Submitter != "alice" {
		t.Fatalf("submit should force jwt subject: resp=%+v status=%d err=%v", resp, status, err)
	}
	// 外部端点默认策略（allowPrivate=false）拒绝本地地址
	svcCtx.Config.Gateway.AllowPrivateEndpoints = false
	l2 := NewInferenceLogic(ctx, svcCtx)
	_, status, err = l2.Submit(&types.SubmitInferenceServiceReq{
		ID: "svc-b", ModelName: "m2", Backend: "external", Endpoint: "http://127.0.0.1:8000", Submitter: "alice",
	})
	if err == nil || status != 422 {
		t.Fatalf("private endpoint should be rejected when not allowed: status=%d err=%v", status, err)
	}
	// 其他用户重复提交同一 ID 应返回 403，而不是泄露/覆盖已有服务
	ctxBob := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob", Roles: []string{"submit"}})
	l3 := NewInferenceLogic(ctxBob, svcCtx)
	svcCtx.Config.Gateway.AllowPrivateEndpoints = true
	_, status, err = l3.Submit(&types.SubmitInferenceServiceReq{
		ID: "svc-a", ModelName: "m3", Backend: "external", Endpoint: "http://127.0.0.1:8000", Submitter: "bob",
	})
	if !errors.Is(err, ErrForbidden) || status != 403 {
		t.Fatalf("foreign id submit should be forbidden: status=%d err=%v", status, err)
	}
}

func TestExperimentLineageRepairedOnIdempotentRetry(t *testing.T) {
	fs := newFakeExperimentStore()
	l := &ExperimentDataLogic{ctx: auth.WithInternal(context.Background()), svcCtx: &svc.ServiceContext{Store: fs}}
	req := types.CreateExperimentDataReq{
		ID: "ed-retry-lineage", SourceDataset: "ds-1", TrainingJobID: "job-1", CodeVersion: "git-abc",
	}
	if _, err := l.Create(req); err != nil {
		t.Fatalf("initial create: %v", err)
	}
	fs.mu.Lock()
	initial := len(fs.lineage)
	fs.lineage = nil // 模拟首次关系边写入失败/丢失
	fs.mu.Unlock()
	if initial != 3 {
		t.Fatalf("expected 3 initial lineage edges, got %d", initial)
	}
	if _, err := l.Create(req); err != nil {
		t.Fatalf("idempotent retry: %v", err)
	}
	fs.mu.Lock()
	repaired := len(fs.lineage)
	fs.mu.Unlock()
	if repaired != 3 {
		t.Fatalf("idempotent retry should repair lineage edges, got %d", repaired)
	}
}

func TestAuthzNoClaimsDefaultDeny(t *testing.T) {
	plain := context.Background()
	fs := newFakeProjectStore(&model.Project{ID: "p1", Name: "team-a", Owner: "alice", Enabled: true})

	if isAdminRequest(plain) {
		t.Fatal("no claims must not be treated as admin")
	}
	if _, err := requireProjectAccessByName(plain, fs, "team-a"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("requireProjectAccessByName no claims err=%v, want ErrUnauthorized", err)
	}
	if _, err := accessibleProjectNames(plain, fs); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("accessibleProjectNames no claims err=%v, want ErrUnauthorized", err)
	}
	if _, _, ok := accessFilterSubject(plain); ok {
		t.Fatal("accessFilterSubject no claims must report unauthenticated")
	}
	if err := requireProjectScope(plain, fs, "p1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("requireProjectScope no claims err=%v, want ErrUnauthorized", err)
	}
	if err := requireResourceAccess(plain, fs, "alice", "", "resource"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("requireResourceAccess no claims err=%v, want ErrUnauthorized", err)
	}

	alice := auth.WithClaims(plain, &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	if _, err := requireProjectAccessByName(alice, fs, "team-a"); err != nil {
		t.Fatalf("project owner should have access: %v", err)
	}
	internal := auth.WithInternal(plain)
	if !isAdminRequest(internal) {
		t.Fatal("explicit internal subject should be privileged")
	}
	if err := requireProjectScope(internal, fs, "p1"); err != nil {
		t.Fatalf("explicit internal subject should pass project scope: %v", err)
	}
}
