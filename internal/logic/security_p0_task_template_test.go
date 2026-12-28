package logic

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// fakeCronTemplateStore 仅覆盖 Cron/Template 存储方法，其余由内嵌 store.Store 占位。
type fakeCronTemplateStore struct {
	store.Store
	mu        sync.Mutex
	crons     map[string]store.CronJobRow
	templates map[string]store.TemplateRow
}

func newFakeCronTemplateStore() *fakeCronTemplateStore {
	return &fakeCronTemplateStore{
		crons:     map[string]store.CronJobRow{},
		templates: map[string]store.TemplateRow{},
	}
}

func (f *fakeCronTemplateStore) CreateCronJob(_ context.Context, id, name, expression, submitter string, spec any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.crons[id]; ok {
		return nil
	}
	raw, _ := json.Marshal(spec)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	f.crons[id] = store.CronJobRow{
		ID: id, Name: name, Expression: expression, TaskSpec: raw,
		Submitter: submitter, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}
	return nil
}

func (f *fakeCronTemplateStore) GetCronJob(_ context.Context, id string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cj, ok := f.crons[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return cj, nil
}

func (f *fakeCronTemplateStore) ListCronJobs(_ context.Context) ([]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]any, 0, len(f.crons))
	for _, cj := range f.crons {
		out = append(out, cj)
	}
	return out, nil
}

func (f *fakeCronTemplateStore) ListCronJobsBySubmitter(_ context.Context, submitter string) ([]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []any{}
	for _, cj := range f.crons {
		if cj.Submitter == submitter {
			out = append(out, cj)
		}
	}
	return out, nil
}

func (f *fakeCronTemplateStore) DeleteCronJob(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.crons, id)
	return nil
}

func (f *fakeCronTemplateStore) CreateTemplate(_ context.Context, t any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := t.(*types.TemplateReq)
	if !ok {
		return errors.New("unexpected template request type")
	}
	if _, exists := f.templates[req.ID]; exists {
		return nil
	}
	raw, _ := json.Marshal(req.Command)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	f.templates[req.ID] = store.TemplateRow{
		ID: req.ID, Name: req.Name, Image: req.Image, Command: raw,
		TimeoutSeconds: req.TimeoutSeconds, BackoffLimit: req.BackoffLimit,
		ConcurrencyGroup: req.ConcurrencyGroup, Submitter: req.Submitter,
		CreatedAt: now, UpdatedAt: now,
	}
	return nil
}

func (f *fakeCronTemplateStore) GetTemplate(_ context.Context, id string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tr, ok := f.templates[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return tr, nil
}

func (f *fakeCronTemplateStore) ListTemplates(_ context.Context) ([]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]any, 0, len(f.templates))
	for _, tr := range f.templates {
		out = append(out, tr)
	}
	return out, nil
}

func (f *fakeCronTemplateStore) ListTemplatesBySubmitter(_ context.Context, submitter string) ([]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []any{}
	for _, tr := range f.templates {
		if tr.Submitter == submitter {
			out = append(out, tr)
		}
	}
	return out, nil
}

func (f *fakeCronTemplateStore) DeleteTemplate(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.templates, id)
	return nil
}

func TestP0CronAndTemplateOwnership(t *testing.T) {
	fs := newFakeCronTemplateStore()
	svcCtx := &svc.ServiceContext{Store: fs}
	ctxAlice := p0ClaimsCtx("alice", false)
	ctxBob := p0ClaimsCtx("bob", false)
	ctxAdmin := p0ClaimsCtx("root", true)
	la := NewTaskLogic(ctxAlice, svcCtx)
	lb := NewTaskLogic(ctxBob, svcCtx)
	ladm := NewTaskLogic(ctxAdmin, svcCtx)

	// Alice 创建 Cron 与模板
	if _, err := la.CreateCron(&types.CronJobReq{
		ID: "cron-alice", Name: "alice-job", Expression: "*/5 * * * *",
		TaskSpec: types.TaskSpec{Image: "busybox:latest"},
	}); err != nil {
		t.Fatalf("alice create cron: %v", err)
	}
	// 模板请求体伪造 submitter 必须被忽略，强制写为 JWT subject
	if _, err := la.CreateTemplate(&types.TemplateReq{
		ID: "tpl-alice", Name: "alice-tpl", Image: "busybox:latest", Submitter: "bob",
	}); err != nil {
		t.Fatalf("alice create template: %v", err)
	}
	if got := fs.templates["tpl-alice"].Submitter; got != "alice" {
		t.Fatalf("template submitter must be forced to JWT subject, got %q", got)
	}

	// Bob 列表看不到 Alice 的资源
	bobCrons, err := lb.ListCron()
	if err != nil || len(bobCrons) != 0 {
		t.Fatalf("bob list cron = %+v, err=%v; want empty", bobCrons, err)
	}
	bobTpls, err := lb.ListTemplate()
	if err != nil || len(bobTpls) != 0 {
		t.Fatalf("bob list templates = %+v, err=%v; want empty", bobTpls, err)
	}
	// Bob 读取/删除/同 ID 覆盖 Alice 的 Cron 与模板均应 403
	if _, err := lb.GetCron("cron-alice"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob get alice cron = %v, want ErrForbidden", err)
	}
	if err := lb.DeleteCron("cron-alice"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob delete alice cron = %v, want ErrForbidden", err)
	}
	if _, err := lb.CreateCron(&types.CronJobReq{
		ID: "cron-alice", Expression: "* * * * *", TaskSpec: types.TaskSpec{Image: "evil"},
	}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob overwrite same-id cron = %v, want ErrForbidden", err)
	}
	if _, err := lb.GetTemplate("tpl-alice"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob get alice template = %v, want ErrForbidden", err)
	}
	if err := lb.DeleteTemplate("tpl-alice"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob delete alice template = %v, want ErrForbidden", err)
	}
	if _, err := lb.CreateTemplate(&types.TemplateReq{
		ID: "tpl-alice", Name: "hijack", Image: "evil",
	}); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob overwrite same-id template = %v, want ErrForbidden", err)
	}

	// Alice 可管理自己的资源
	if _, err := la.GetCron("cron-alice"); err != nil {
		t.Fatalf("alice get own cron: %v", err)
	}
	if _, err := la.GetTemplate("tpl-alice"); err != nil {
		t.Fatalf("alice get own template: %v", err)
	}

	// 历史无归属数据：非 admin 不可见/不可读；admin 可列表、读取、删除
	fs.crons["cron-legacy"] = store.CronJobRow{ID: "cron-legacy", Submitter: "", Enabled: true}
	fs.templates["tpl-legacy"] = store.TemplateRow{ID: "tpl-legacy", Submitter: ""}
	if _, err := lb.GetCron("cron-legacy"); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin get legacy cron = %v, want ErrForbidden", err)
	}
	if _, err := lb.GetTemplate("tpl-legacy"); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin get legacy template = %v, want ErrForbidden", err)
	}
	adminCrons, err := ladm.ListCron()
	if err != nil || len(adminCrons) != 2 {
		t.Fatalf("admin list cron len=%d err=%v, want 2", len(adminCrons), err)
	}
	adminTpls, err := ladm.ListTemplate()
	if err != nil || len(adminTpls) != 2 {
		t.Fatalf("admin list templates len=%d err=%v, want 2", len(adminTpls), err)
	}
	if err := ladm.DeleteCron("cron-legacy"); err != nil {
		t.Fatalf("admin delete legacy cron: %v", err)
	}
	if err := ladm.DeleteTemplate("tpl-legacy"); err != nil {
		t.Fatalf("admin delete legacy template: %v", err)
	}
}
