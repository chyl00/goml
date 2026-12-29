package logic

import (
	"context"
	"slices"
	"testing"

	"base/internal/config"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
)

type listAPIKeysTestStore struct {
	store.Store
	allKeys       []*model.InferenceAPIKey
	keysByProject map[string][]*model.InferenceAPIKey
	projects      []*model.Project
	allCalled     int
	scopedCalls   []string
}

func (f *listAPIKeysTestStore) ListAllInferenceAPIKeys(_ context.Context, limit int) ([]*model.InferenceAPIKey, error) {
	f.allCalled++
	if limit > 0 && limit < len(f.allKeys) {
		return f.allKeys[:limit], nil
	}
	return f.allKeys, nil
}

func (f *listAPIKeysTestStore) ListInferenceAPIKeys(_ context.Context, project string, _ int) ([]*model.InferenceAPIKey, error) {
	f.scopedCalls = append(f.scopedCalls, project)
	return f.keysByProject[project], nil
}

func (f *listAPIKeysTestStore) ListProjectsForUser(_ context.Context, _ string, _, _ int) ([]*model.Project, error) {
	return f.projects, nil
}

func TestListAPIKeysAdminEmptyProjectReturnsAllProjects(t *testing.T) {
	all := []*model.InferenceAPIKey{
		{ID: "k-default", Name: "default-key", Project: "default", KeyPrefix: "sk-def"},
		{ID: "k-team", Name: "team-key", Project: "team-a", KeyPrefix: "sk-team"},
	}
	st := &listAPIKeysTestStore{
		allKeys: all,
		keysByProject: map[string][]*model.InferenceAPIKey{
			"team-a": {all[1]},
		},
	}
	l := NewInferenceLogic(p0ClaimsCtx("root", true), &svc.ServiceContext{Store: st, Config: config.Config{}})

	got, err := l.ListAPIKeys("", "20")
	if err != nil {
		t.Fatalf("admin list all: %v", err)
	}
	if len(got) != 2 || got[0].ID != "k-default" || got[1].ID != "k-team" {
		t.Fatalf("expected keys across all projects, got %+v", got)
	}
	if st.allCalled != 1 || len(st.scopedCalls) != 0 {
		t.Fatalf("expected ListAll only, allCalled=%d scoped=%v", st.allCalled, st.scopedCalls)
	}

	got, err = l.ListAPIKeys("team-a", "20")
	if err != nil {
		t.Fatalf("admin list project: %v", err)
	}
	if len(got) != 1 || got[0].ID != "k-team" {
		t.Fatalf("expected team-a key only, got %+v", got)
	}
	if st.allCalled != 1 || !slices.Equal(st.scopedCalls, []string{"team-a"}) {
		t.Fatalf("expected scoped query for project, allCalled=%d scoped=%v", st.allCalled, st.scopedCalls)
	}
}

func TestListAPIKeysNonAdminNeverUsesCrossProjectQuery(t *testing.T) {
	st := &listAPIKeysTestStore{
		allKeys: []*model.InferenceAPIKey{{ID: "k-secret", Project: "other"}},
		keysByProject: map[string][]*model.InferenceAPIKey{
			"team-a": {{ID: "k-team", Project: "team-a"}},
		},
		projects: []*model.Project{{ID: "p1", Name: "team-a", Owner: "alice"}},
	}
	l := NewInferenceLogic(p0ClaimsCtx("alice", false), &svc.ServiceContext{Store: st, Config: config.Config{}})

	got, err := l.ListAPIKeys("", "20")
	if err != nil {
		t.Fatalf("non-admin list: %v", err)
	}
	if len(got) != 1 || got[0].ID != "k-team" {
		t.Fatalf("expected only accessible project key, got %+v", got)
	}
	if st.allCalled != 0 {
		t.Fatalf("non-admin must never call ListAllInferenceAPIKeys")
	}
	if !slices.Equal(st.scopedCalls, []string{"team-a"}) {
		t.Fatalf("expected scoped project queries only, got %v", st.scopedCalls)
	}
}
