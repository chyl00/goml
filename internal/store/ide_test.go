package store

import (
	"context"
	"testing"

	"base/internal/model"
)

func TestWorkspaceCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	ws := &model.Workspace{
		ID:          "ws-test-001",
		UserID:      "alice",
		Name:        "my-workspace",
		Description: "test workspace",
		Config:      map[string]any{"gpu": "A100"},
	}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	// Idempotent
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("idempotent create: %v", err)
	}

	got, err := s.GetWorkspace(ctx, "ws-test-001")
	if err != nil {
		t.Fatalf("get workspace: %v", err)
	}
	if got.Name != "my-workspace" {
		t.Errorf("unexpected workspace: %+v", got)
	}

	items, err := s.ListWorkspaces(ctx, "alice", 0, 0)
	if err != nil {
		t.Fatalf("list workspaces: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("expected 1 item, got %d", len(items))
	}

	if err := s.DeleteWorkspace(ctx, "ws-test-001"); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if _, err := s.GetWorkspace(ctx, "ws-test-001"); err != ErrNotFound {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRepoCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	// Create workspace first
	ws := &model.Workspace{ID: "ws-001", UserID: "bob", Name: "ws"}
	_ = s.CreateWorkspace(ctx, ws)

	repo := &model.Repository{
		ID:          "repo-test-001",
		WorkspaceID: "ws-001",
		Name:        "train-repo",
		Language:    "python",
		Config:      map[string]any{"framework": "pytorch"},
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("create repo: %v", err)
	}

	got, err := s.GetRepository(ctx, "repo-test-001")
	if err != nil {
		t.Fatalf("get repo: %v", err)
	}
	if got.Name != "train-repo" || got.Language != "python" {
		t.Errorf("unexpected repo: %+v", got)
	}

	items, err := s.ListRepositories(ctx, "ws-001", 0, 0)
	if err != nil {
		t.Fatalf("list repos: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("expected 1 item, got %d", len(items))
	}

	if err := s.DeleteRepository(ctx, "repo-test-001"); err != nil {
		t.Fatalf("delete repo: %v", err)
	}
}

func TestRepoFileCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	repo := &model.Repository{ID: "repo-001", WorkspaceID: "ws-001", Name: "r"}
	_ = s.CreateRepository(ctx, repo)

	// Save file
	if err := s.SaveRepoFile(ctx, "repo-001", "train.py", "print('hello')", false); err != nil {
		t.Fatalf("save file: %v", err)
	}
	// Update file
	if err := s.SaveRepoFile(ctx, "repo-001", "train.py", "print('hello world')", false); err != nil {
		t.Fatalf("update file: %v", err)
	}

	f, err := s.GetRepoFile(ctx, "repo-001", "train.py")
	if err != nil {
		t.Fatalf("get file: %v", err)
	}
	if f.Content != "print('hello world')" {
		t.Errorf("unexpected content: %s", f.Content)
	}

	files, err := s.ListRepoFiles(ctx, "repo-001")
	if err != nil {
		t.Fatalf("list files: %v", err)
	}
	if len(files) != 1 {
		t.Errorf("expected 1 file, got %d", len(files))
	}

	if err := s.DeleteRepoFile(ctx, "repo-001", "train.py"); err != nil {
		t.Fatalf("delete file: %v", err)
	}
}

func TestCommitCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	repo := &model.Repository{ID: "repo-001", WorkspaceID: "ws-001", Name: "r"}
	_ = s.CreateRepository(ctx, repo)

	files := []map[string]any{
		{"path": "train.py", "action": "added"},
		{"path": "config.yaml", "action": "modified"},
	}
	c, err := s.CreateCommit(ctx, "repo-001", "initial commit", "alice", files)
	if err != nil {
		t.Fatalf("create commit: %v", err)
	}
	if c.Hash == "" {
		t.Error("hash is empty")
	}
	if c.ParentHash != "" {
		t.Errorf("expected empty parent hash for first commit, got %s", c.ParentHash)
	}

	// Second commit should have parent
	c2, err := s.CreateCommit(ctx, "repo-001", "second commit", "alice", files)
	if err != nil {
		t.Fatalf("create second commit: %v", err)
	}
	if c2.ParentHash != c.Hash {
		t.Errorf("expected parent hash %s, got %s", c.Hash, c2.ParentHash)
	}

	commits, err := s.ListCommits(ctx, "repo-001", 0, 0)
	if err != nil {
		t.Fatalf("list commits: %v", err)
	}
	if len(commits) != 2 {
		t.Errorf("expected 2 commits, got %d", len(commits))
	}

	diff, err := s.GetCommitDiff(ctx, "repo-001", c.Hash)
	if err != nil {
		t.Fatalf("get diff: %v", err)
	}
	if len(diff) != 2 {
		t.Errorf("expected 2 diff files, got %d", len(diff))
	}
}

func TestExperimentRunCRUD(t *testing.T) {
	s := setupTestDB(t)
	ctx := context.Background()

	er := &model.ExperimentRun{
		ID:          "run-001",
		RepoID:      "repo-001",
		Type:        "training",
		ModelWeight: "s3://models/v1/model.pt",
		Params:      map[string]any{"lr": 0.001},
		EnvConfig:   map[string]any{"gpu": "A100"},
		Status:      "pending",
	}
	if err := s.SaveExperimentRun(ctx, er); err != nil {
		t.Fatalf("save experiment run: %v", err)
	}

	got, err := s.GetExperimentRun(ctx, "run-001")
	if err != nil {
		t.Fatalf("get experiment run: %v", err)
	}
	if got.Type != "training" || got.Status != "pending" {
		t.Errorf("unexpected run: %+v", got)
	}

	if err := s.UpdateExperimentRunStatus(ctx, "run-001", "completed", map[string]any{"accuracy": 0.95}); err != nil {
		t.Fatalf("update status: %v", err)
	}

	items, err := s.ListExperimentRuns(ctx, "repo-001", 0, 0)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("expected 1 item, got %d", len(items))
	}
}
