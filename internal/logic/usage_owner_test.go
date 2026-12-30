package logic

import (
	"context"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
)

type usageOwnerTestStore struct {
	store.Store
	projects        []*model.Project
	projectRows     map[string][]*model.InferenceUsage
	ownerRows       map[string][]*model.InferenceUsage
	allUsageCalled  int
	allSummaryCalls int
	ownerListCalls  []string
	ownerSumCalls   []string
	projectSums     map[string][]*store.InferenceUsageSummary
	ownerSums       map[string][]*store.InferenceUsageSummary
}

func (f *usageOwnerTestStore) ListProjectsForUser(_ context.Context, _ string, _, _ int) ([]*model.Project, error) {
	return f.projects, nil
}

func (f *usageOwnerTestStore) ListInferenceUsage(_ context.Context, _ string, project string, _ int) ([]*model.InferenceUsage, error) {
	return f.projectRows[project], nil
}

func (f *usageOwnerTestStore) ListInferenceUsageByOwner(_ context.Context, owner, _ string, _ int) ([]*model.InferenceUsage, error) {
	f.ownerListCalls = append(f.ownerListCalls, owner)
	return f.ownerRows[owner], nil
}

func (f *usageOwnerTestStore) ListAllInferenceUsage(_ context.Context, _ string, _ int) ([]*model.InferenceUsage, error) {
	f.allUsageCalled++
	return nil, nil
}

func (f *usageOwnerTestStore) SummarizeInferenceUsage(_ context.Context, project string) ([]*store.InferenceUsageSummary, error) {
	return f.projectSums[project], nil
}

func (f *usageOwnerTestStore) SummarizeAllInferenceUsage(_ context.Context) ([]*store.InferenceUsageSummary, error) {
	f.allSummaryCalls++
	return []*store.InferenceUsageSummary{{Model: "all-model", Provider: "vllm", RequestCount: 3, TotalCost: 9}}, nil
}

func (f *usageOwnerTestStore) SummarizeInferenceUsageByOwner(_ context.Context, owner string) ([]*store.InferenceUsageSummary, error) {
	f.ownerSumCalls = append(f.ownerSumCalls, owner)
	return f.ownerSums[owner], nil
}

func TestUsageNonAdminIncludesOwnAIAssistantUsage(t *testing.T) {
	now := time.Now()
	st := &usageOwnerTestStore{
		projects: []*model.Project{{ID: "p1", Name: "team-a", Owner: "alice"}},
		projectRows: map[string][]*model.InferenceUsage{
			"team-a": {{ID: 1, RequestID: "req-project", Project: "team-a", Source: "gateway", CreatedAt: now}},
		},
		ownerRows: map[string][]*model.InferenceUsage{
			"alice": {{ID: 2, RequestID: "req-ai", Owner: "alice", Source: "ai-assist", CreatedAt: now.Add(time.Second)}},
		},
	}
	l := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st, Config: config.Config{}})

	got, err := l.Usage("", "", "20")
	if err != nil {
		t.Fatalf("Usage error: %v", err)
	}
	if len(got) != 2 || got[0].RequestID != "req-ai" || got[1].RequestID != "req-project" {
		t.Fatalf("expected own AI usage plus accessible project usage, got %+v", got)
	}
	if got[0].Source != "ai-assist" || got[0].Owner != "alice" {
		t.Fatalf("expected owner/source preserved on AI usage, got %+v", got[0])
	}
	if len(st.ownerListCalls) != 1 || st.ownerListCalls[0] != "alice" {
		t.Fatalf("expected owner query for alice, got %v", st.ownerListCalls)
	}
	if st.allUsageCalled != 0 {
		t.Fatalf("non-admin must not call cross-project usage query")
	}
}

func TestSummarizeUsageAdminEmptyProjectUsesCrossProjectAndNonAdminMergesOwnUsage(t *testing.T) {
	st := &usageOwnerTestStore{
		projects: []*model.Project{{ID: "p1", Name: "team-a", Owner: "alice"}},
		projectSums: map[string][]*store.InferenceUsageSummary{
			"team-a": {{Model: "m1", Provider: "vllm", RequestCount: 1, PromptTokens: 10, CompletionTok: 5, TotalCost: 2, AvgLatencyMs: 100}},
		},
		ownerSums: map[string][]*store.InferenceUsageSummary{
			"alice": {{Model: "m1", Provider: "vllm", RequestCount: 1, PromptTokens: 20, CompletionTok: 10, TotalCost: 3, AvgLatencyMs: 300}},
		},
	}

	admin := NewInferenceLogic(p0ClaimsCtx("root", true), &svc.ServiceContext{Store: st, Config: config.Config{}})
	all, err := admin.SummarizeUsage("")
	if err != nil {
		t.Fatalf("admin SummarizeUsage error: %v", err)
	}
	if st.allSummaryCalls != 1 || len(all) != 1 || all[0].Model != "all-model" {
		t.Fatalf("admin empty project should use cross-project summary, calls=%d out=%+v", st.allSummaryCalls, all)
	}

	alice := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st, Config: config.Config{}})
	own, err := alice.SummarizeUsage("")
	if err != nil {
		t.Fatalf("non-admin SummarizeUsage error: %v", err)
	}
	if len(st.ownerSumCalls) != 1 || st.ownerSumCalls[0] != "alice" {
		t.Fatalf("expected owner summary query, got %v", st.ownerSumCalls)
	}
	if len(own) != 1 {
		t.Fatalf("expected merged summary, got %+v", own)
	}
	s := own[0]
	if s.RequestCount != 2 || s.PromptTokens != 30 || s.CompletionTok != 15 || s.TotalCost != 5 || s.AvgLatencyMs != 200 {
		t.Fatalf("unexpected merged summary: %+v", s)
	}
}
