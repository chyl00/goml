package logic

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"base/internal/model"
	"base/internal/types"
)

func TestNormalizeRepoPath(t *testing.T) {
	valid := []string{
		"train.py",
		"src/models/net.py",
		"configs/train-config_v1.2@dev+exp.yaml",
		"中文目录/模型.py",
		"a\\b\\c.py",
		"dir/",
	}
	want := map[string]string{
		"train.py":   "train.py",
		"a\\b\\c.py": "a/b/c.py",
		"dir/":       "dir",
		"中文目录/模型.py": "中文目录/模型.py",
	}
	for _, raw := range valid {
		got, err := normalizeRepoPath(raw)
		if err != nil {
			t.Fatalf("normalizeRepoPath(%q) unexpected error: %v", raw, err)
		}
		if expected, ok := want[raw]; ok && got != expected {
			t.Fatalf("normalizeRepoPath(%q) = %q, want %q", raw, got, expected)
		}
	}

	invalid := []string{
		"",
		"   ",
		"/etc/passwd",
		"/src/a.py",
		"../secret",
		"src/../../etc/passwd",
		"a/./b",
		"a//b",
		"a b.py",
		"a;rm -rf .py",
		"a$(whoami).py",
		"a\x00b.py",
		"a\nb.py",
		"a\tb.py",
		"src/" + strings.Repeat("x", 129) + ".py",
		strings.Repeat("dir/", 140) + "a.py",
	}
	for _, raw := range invalid {
		if _, err := normalizeRepoPath(raw); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("normalizeRepoPath(%q) error = %v, want ErrInvalidArgument", raw, err)
		}
	}
}

func TestMergeRepoSnapshot(t *testing.T) {
	snap := mergeRepoSnapshot([]*model.RepoFile{
		{Path: "a.py", Content: "a"},
		{Path: "src", IsDir: true},
		nil,
		{Path: "src/b.py", Content: ""},
	})
	if len(snap) != 2 || snap["a.py"] != "a" || snap["src/b.py"] != "" {
		t.Fatalf("unexpected snapshot: %#v", snap)
	}
	if _, ok := snap["src"]; ok {
		t.Fatalf("directories must be ignored: %#v", snap)
	}
}

func TestSplitFileLines(t *testing.T) {
	if got := splitFileLines(""); got != nil {
		t.Fatalf("empty content should return nil, got %#v", got)
	}
	cases := []struct {
		in   string
		want []string
	}{
		{"a\nb\n", []string{"a", "b"}},
		{"a\r\nb", []string{"a", "b"}},
		{"a\nb", []string{"a", "b"}},
		{"\n", []string{""}},
		{"a", []string{"a"}},
	}
	for _, tc := range cases {
		got := splitFileLines(tc.in)
		if len(got) != len(tc.want) {
			t.Fatalf("splitFileLines(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("splitFileLines(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		}
	}
}

func applyDiffLines(lines []types.DiffLine) (oldText, newText string) {
	var oldOut, newOut []string
	for _, l := range lines {
		if l.Type == "equal" || l.Type == "del" {
			oldOut = append(oldOut, l.Content)
		}
		if l.Type == "equal" || l.Type == "add" {
			newOut = append(newOut, l.Content)
		}
	}
	return strings.Join(oldOut, "\n"), strings.Join(newOut, "\n")
}

func TestDiffFileLines(t *testing.T) {
	t.Run("identical", func(t *testing.T) {
		lines, add, del := diffFileLines("a\nb\n", "a\nb\n")
		if add != 0 || del != 0 || len(lines) != 2 {
			t.Fatalf("got lines=%d add=%d del=%d", len(lines), add, del)
		}
		for _, l := range lines {
			if l.Type != "equal" {
				t.Fatalf("expected equal line, got %#v", l)
			}
		}
	})

	t.Run("modify add delete", func(t *testing.T) {
		oldText := "def a():\n    return 1\n\ndef b():\n    return 2"
		newText := "def a():\n    return 10\n\ndef b():\n    return 2\nprint(a())"
		lines, add, del := diffFileLines(oldText, newText)
		if add != 2 || del != 1 {
			t.Fatalf("add=%d del=%d, want 2/1; lines=%#v", add, del, lines)
		}
		gotOld, gotNew := applyDiffLines(lines)
		if gotOld != "def a():\n    return 1\n\ndef b():\n    return 2" {
			t.Fatalf("old reconstruction mismatch: %q", gotOld)
		}
		if gotNew != "def a():\n    return 10\n\ndef b():\n    return 2\nprint(a())" {
			t.Fatalf("new reconstruction mismatch: %q", gotNew)
		}
		counts := map[string]int{}
		for _, l := range lines {
			counts[l.Type]++
		}
		if counts["add"] != 2 || counts["del"] != 1 {
			t.Fatalf("type counts mismatch: %#v", counts)
		}
	})

	t.Run("create and delete file", func(t *testing.T) {
		lines, add, del := diffFileLines("", "x\ny\n")
		if add != 2 || del != 0 || len(lines) != 2 {
			t.Fatalf("create: add=%d del=%d lines=%#v", add, del, lines)
		}
		lines, add, del = diffFileLines("x\ny", "")
		if add != 0 || del != 2 || len(lines) != 2 {
			t.Fatalf("delete: add=%d del=%d lines=%#v", add, del, lines)
		}
		for _, l := range lines {
			if l.Type != "del" {
				t.Fatalf("expected del line, got %#v", l)
			}
		}
	})

	t.Run("large file falls back to full replace", func(t *testing.T) {
		oldLines := make([]string, 1500)
		newLines := make([]string, 1500)
		for i := range oldLines {
			oldLines[i] = "old-line"
			newLines[i] = "new-line"
		}
		lines, add, del := diffFileLines(strings.Join(oldLines, "\n"), strings.Join(newLines, "\n"))
		if add != 1500 || del != 1500 || len(lines) != 3000 {
			t.Fatalf("fallback stats add=%d del=%d len=%d", add, del, len(lines))
		}
		for i := 0; i < 1500; i++ {
			if lines[i].Type != "del" || lines[i].OldLine != i+1 {
				t.Fatalf("expected del line at %d, got %#v", i, lines[i])
			}
			if lines[1500+i].Type != "add" || lines[1500+i].NewLine != i+1 {
				t.Fatalf("expected add line at %d, got %#v", 1500+i, lines[1500+i])
			}
		}
	})
}

func TestBuildFileDiff(t *testing.T) {
	d := buildFileDiff("src/a.py", "modified", "a\nb\n", "a\nB\nc\n")
	if d.Path != "src/a.py" || d.Action != "modified" {
		t.Fatalf("unexpected header: %#v", d)
	}
	if d.OldLine != 2 || d.NewLine != 3 || d.Additions != 2 || d.Deletions != 1 {
		t.Fatalf("unexpected stats: %#v", d)
	}
	if d.OldContent != "a\nb\n" || d.NewContent != "a\nB\nc\n" || len(d.Lines) == 0 {
		t.Fatalf("unexpected content/lines: %#v", d)
	}
}

func TestCollectChangedPathsAndAction(t *testing.T) {
	oldSnap := map[string]string{"keep.py": "1", "mod.py": "1", "gone.py": "1"}
	newSnap := map[string]string{"keep.py": "1", "mod.py": "2", "new.py": "3"}
	declared := []map[string]any{
		{"path": "new.py", "action": "added"},
		{"path": "", "action": "modified"},
	}
	got := collectChangedPaths(declared, oldSnap, newSnap)
	want := []string{"gone.py", "mod.py", "new.py"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("collectChangedPaths = %v, want %v", got, want)
	}
	if a := actionForSnapshotPath("new.py", oldSnap, newSnap, "added"); a != "added" {
		t.Fatalf("new.py action = %s", a)
	}
	if a := actionForSnapshotPath("gone.py", oldSnap, newSnap, ""); a != "deleted" {
		t.Fatalf("gone.py action = %s", a)
	}
	if a := actionForSnapshotPath("mod.py", oldSnap, newSnap, ""); a != "modified" {
		t.Fatalf("mod.py action = %s", a)
	}
	if a := actionForSnapshotPath("keep.py", oldSnap, newSnap, "modified"); a != "modified" {
		t.Fatalf("keep.py declared modified action = %s", a)
	}
	if a := actionForSnapshotPath("keep.py", oldSnap, newSnap, ""); a != "" {
		t.Fatalf("keep.py unchanged action = %q", a)
	}
}

func TestHelperConversions(t *testing.T) {
	if m := asStringMap(nil); len(m) != 0 {
		t.Fatalf("nil map expected empty, got %#v", m)
	}
	if m := asStringMap(map[string]any{"a": 1}); m["a"] != 1 {
		t.Fatalf("direct map conversion failed: %#v", m)
	}
	type params struct {
		LR    float64 `json:"lr"`
		Epoch int     `json:"epoch"`
	}
	m := asStringMap(params{LR: 0.01, Epoch: 3})
	if m["lr"] != 0.01 || m["epoch"] != float64(3) {
		t.Fatalf("struct to map failed: %#v", m)
	}
	if asIntValue("42", 7) != 42 || asIntValue(3.9, 7) != 3 || asIntValue("bad", 7) != 7 || asIntValue(nil, 7) != 7 {
		t.Fatalf("asIntValue conversion mismatch")
	}
	if got := shellQuote("a'b c"); got != `'a'\''b c'` {
		t.Fatalf("shellQuote = %s", got)
	}
	if !isValidEnvKey("CUDA_VISIBLE_DEVICES") || !isValidEnvKey("_seed2") {
		t.Fatalf("expected valid env keys")
	}
	for _, bad := range []string{"", "1ABC", "A-B", "A B", "中文"} {
		if isValidEnvKey(bad) {
			t.Fatalf("env key %q should be invalid", bad)
		}
	}
	if id, err := sanitizeExperimentID(" run-1_a.b@c "); err != nil || id != "run-1_a.b@c" {
		t.Fatalf("sanitizeExperimentID valid = %q, %v", id, err)
	}
	for _, bad := range []string{"", "run 1", "run/1", "run;id", strings.Repeat("a", 129)} {
		if _, err := sanitizeExperimentID(bad); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("sanitizeExperimentID(%q) err = %v", bad, err)
		}
	}
}

func TestExperimentJobID(t *testing.T) {
	if got := experimentJobID("Run_ABC-123"); got != "ide-run-abc-123" {
		t.Fatalf("experimentJobID = %q", got)
	}
	if got := experimentJobID("!!!"); got != "ide-run" {
		t.Fatalf("empty slug fallback = %q", got)
	}
	long := strings.Repeat("exp_", 30)
	got1 := experimentJobID(long)
	got2 := experimentJobID(long)
	if len(got1) > 63 || got1 != got2 || !strings.HasPrefix(got1, "ide-") {
		t.Fatalf("long id should hash deterministically <=63 chars: %q (%d)", got1, len(got1))
	}
}

func TestChooseExperimentEntry(t *testing.T) {
	cases := []struct {
		name     string
		snapshot map[string]string
		lang     string
		runType  string
		wantCmd  string
		wantEnt  string
	}{
		{"python train prefers train.py", map[string]string{"main.py": "", "train.py": ""}, "python", "training", "python", "train.py"},
		{"python inference prefers infer.py", map[string]string{"train.py": "", "infer.py": ""}, "python", "inference", "python", "infer.py"},
		{"python fallback main.py", map[string]string{"main.py": ""}, "", "training", "python", "main.py"},
		{"js node", map[string]string{"index.js": "", "train.js": ""}, "javascript", "training", "node", "index.js"},
		{"ts node", map[string]string{"main.ts": ""}, "typescript", "training", "node", "main.ts"},
		{"shell", map[string]string{"train.sh": ""}, "shell", "training", "bash", "train.sh"},
		{"go", map[string]string{"main.go": ""}, "go", "training", "go", "run ."},
		{"no entry", map[string]string{"README.md": ""}, "python", "training", "", ""},
	}
	for _, tc := range cases {
		cmd, ent := chooseExperimentEntry(tc.snapshot, tc.lang, tc.runType)
		if cmd != tc.wantCmd || ent != tc.wantEnt {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", tc.name, cmd, ent, tc.wantCmd, tc.wantEnt)
		}
	}
}

func newLaunchFixture() (*model.ExperimentRun, *model.Repository, map[string]string) {
	er := &model.ExperimentRun{
		ID:          "run-1",
		RepoID:      "repo-1",
		Type:        "training",
		ModelWeight: "s3://bucket/models/best.pt",
		Params: map[string]any{
			"name":    "exp-a",
			"command": "python train.py --fast",
			"lr":      0.001,
			"epochs":  5,
		},
		EnvConfig: map[string]any{
			"image":          "img:1",
			"workers":        2,
			"gpuPerWorker":   1,
			"timeoutSeconds": 600,
			"experimentName": "mlflow-exp",
			"modelName":      "gpr-net",
			"spot":           true,
			"resume":         true,
			"env": map[string]any{
				"CUDA_VISIBLE_DEVICES": "0",
				"SEED":                 42,
			},
		},
	}
	repo := &model.Repository{ID: "repo-1", Name: "demo", Language: "python"}
	snap := map[string]string{"train.py": "print('hi')\n", "src/util.py": "x = 1\n"}
	return er, repo, snap
}

func TestBuildExperimentLaunchCustomCommand(t *testing.T) {
	er, repo, snap := newLaunchFixture()
	launch, err := buildExperimentLaunch(er, repo, snap, "alice")
	if err != nil {
		t.Fatalf("buildExperimentLaunch error: %v", err)
	}
	req := launch.Req
	if req.ID != "ide-run-1" || req.Name != "exp-a" || req.Image != "img:1" {
		t.Fatalf("unexpected basic fields: %#v", req)
	}
	if req.Workers != 2 || req.GPUPerWorker != 1 || req.TimeoutSeconds != 600 || req.ExperimentName != "mlflow-exp" || req.ModelName != "gpr-net" {
		t.Fatalf("unexpected env fields: %#v", req)
	}
	if !req.Spot || !req.Resume || req.Submitter != "alice" {
		t.Fatalf("unexpected flags/submitter: %#v", req)
	}
	if len(req.Command) != 3 || req.Command[0] != "sh" || req.Command[1] != "-c" {
		t.Fatalf("unexpected command: %#v", req.Command)
	}
	script := req.Command[2]
	for _, want := range []string{
		"mkdir -p /workspace",
		base64.StdEncoding.EncodeToString([]byte("print('hi')\n")),
		"export MODEL_WEIGHT='s3://bucket/models/best.pt'",
		"export IDE_RUN_ID='run-1'",
		"export IDE_REPO_ID='repo-1'",
		"export CUDA_VISIBLE_DEVICES='0'",
		"export SEED='42'",
		"python train.py --fast",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q:\n%s", want, script)
		}
	}
	if launch.DisplayCommand != "python train.py --fast" || launch.CodeFiles != 2 || launch.CodeBytes != len("print('hi')\n")+len("x = 1\n") {
		t.Fatalf("unexpected launch metadata: %#v", launch)
	}
	for _, want := range []string{"lr: 0.001", "epochs: 5"} {
		if !strings.Contains(req.Config, want) {
			t.Errorf("config YAML missing %q:\n%s", want, req.Config)
		}
	}
	if strings.Contains(req.Config, "command:") || strings.Contains(req.Config, "name:") {
		t.Errorf("command/name should not be part of training YAML config:\n%s", req.Config)
	}
}

func TestBuildExperimentLaunchDefaultEntryAndArrayCommand(t *testing.T) {
	er := &model.ExperimentRun{ID: "run-2", RepoID: "repo-2", Type: "inference", Params: map[string]any{}, EnvConfig: map[string]any{}}
	repo := &model.Repository{Name: "demo", Language: "python"}
	launch, err := buildExperimentLaunch(er, repo, map[string]string{"infer.py": "print(1)\n", "util.py": "y=2\n"}, "bob")
	if err != nil {
		t.Fatalf("default entry error: %v", err)
	}
	if launch.Entrypoint != "infer.py" {
		t.Fatalf("entrypoint = %q, want infer.py", launch.Entrypoint)
	}
	if launch.Req.ID != "ide-run-2" || launch.Req.Name != "demo (inference)" || launch.Req.ExperimentName != "ide-demo" {
		t.Fatalf("unexpected defaults: %#v", launch.Req)
	}
	if launch.Req.Workers != 1 || launch.Req.GPUPerWorker != 0 || launch.Req.TimeoutSeconds != 0 {
		t.Fatalf("unexpected env defaults: %#v", launch.Req)
	}
	if !strings.Contains(launch.Req.Command[2], "'infer.py'") {
		t.Fatalf("script should invoke infer.py: %s", launch.Req.Command[2])
	}
	if launch.Req.Config != "" {
		t.Fatalf("empty params should produce empty YAML config, got %q", launch.Req.Config)
	}

	// []any 数组命令（JSON 反序列化后的形态）
	er2 := &model.ExperimentRun{
		ID: "run-3", RepoID: "repo-3", Type: "training",
		Params:    map[string]any{"command": []any{"python", "main.py", "--epochs", "3"}},
		EnvConfig: map[string]any{"env": map[string]any{"FOO": "bar"}},
	}
	launch2, err := buildExperimentLaunch(er2, &model.Repository{Name: "demo", Language: "python"}, map[string]string{"main.py": ""}, "")
	if err != nil {
		t.Fatalf("array command error: %v", err)
	}
	if launch2.DisplayCommand != "'python' 'main.py' '--epochs' '3'" {
		t.Fatalf("display command = %q", launch2.DisplayCommand)
	}
	if !strings.Contains(launch2.Req.Command[2], "'python' 'main.py' '--epochs' '3'") {
		t.Fatalf("script missing array command: %s", launch2.Req.Command[2])
	}
}

func TestBuildExperimentLaunchValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(er *model.ExperimentRun, repo *model.Repository, snap map[string]string)
	}{
		{"workers zero", func(er *model.ExperimentRun, _ *model.Repository, _ map[string]string) {
			er.EnvConfig = map[string]any{"workers": 0}
		}},
		{"workers too large", func(er *model.ExperimentRun, _ *model.Repository, _ map[string]string) {
			er.EnvConfig = map[string]any{"workers": 101}
		}},
		{"gpu negative", func(er *model.ExperimentRun, _ *model.Repository, _ map[string]string) {
			er.EnvConfig = map[string]any{"gpuPerWorker": -1}
		}},
		{"timeout negative", func(er *model.ExperimentRun, _ *model.Repository, _ map[string]string) {
			er.EnvConfig = map[string]any{"timeoutSeconds": -1}
		}},
		{"timeout too large", func(er *model.ExperimentRun, _ *model.Repository, _ map[string]string) {
			er.EnvConfig = map[string]any{"timeoutSeconds": 86401}
		}},
		{"cannot determine entrypoint", func(er *model.ExperimentRun, _ *model.Repository, snap map[string]string) {
			er.Params = map[string]any{}
			er.EnvConfig = map[string]any{}
			delete(snap, "train.py")
		}},
		{"invalid env key", func(er *model.ExperimentRun, _ *model.Repository, _ map[string]string) {
			er.EnvConfig = map[string]any{"env": map[string]any{"BAD-KEY": "x"}}
		}},
		{"invalid snapshot path", func(_ *model.ExperimentRun, _ *model.Repository, snap map[string]string) {
			snap["../escape.py"] = "x"
		}},
		{"single file too large", func(_ *model.ExperimentRun, _ *model.Repository, snap map[string]string) {
			snap["big.py"] = strings.Repeat("a", maxExperimentSnapshotFile+1)
		}},
		{"total code too large", func(_ *model.ExperimentRun, _ *model.Repository, snap map[string]string) {
			chunk := strings.Repeat("b", 100*1024)
			snap["f1.py"] = chunk
			snap["f2.py"] = chunk
			snap["f3.py"] = chunk
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			er, repo, snap := newLaunchFixture()
			tc.mutate(er, repo, snap)
			if _, err := buildExperimentLaunch(er, repo, snap, "alice"); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("expected ErrInvalidArgument, got %v", err)
			}
		})
	}
}

func TestMapTrainingPhaseToRunStatus(t *testing.T) {
	cases := map[string]string{
		"Pending":   "pending",
		"Queued":    "pending",
		"Blocked":   "pending",
		"Running":   "running",
		"Succeeded": "completed",
		"completed": "completed",
		"Failed":    "failed",
		"Cancelled": "cancelled",
		"canceled":  "cancelled",
		"TimedOut":  "failed",
		"timed_out": "failed",
		"":          "pending",
	}
	for phase, want := range cases {
		if got := mapTrainingPhaseToRunStatus(phase); got != want {
			t.Errorf("mapTrainingPhaseToRunStatus(%q) = %q, want %q", phase, got, want)
		}
	}
}

func TestBuildExperimentLaunchMergesRepoEnvAndRejectsReservedKeys(t *testing.T) {
	er := &model.ExperimentRun{
		ID: "run-env", RepoID: "repo-1", Type: "training",
		Params: map[string]any{"command": "python train.py"},
		EnvConfig: map[string]any{"env": map[string]any{
			"SHARED": "from-run", "RUN_ONLY": "1", "API_TOKEN": "secret-token",
		}},
	}
	repo := &model.Repository{
		Name: "demo", Language: "python",
		Config: map[string]any{"env": map[string]any{
			"SHARED": "from-repo", "REPO_ONLY": "yes",
		}},
	}
	launch, err := buildExperimentLaunch(er, repo, map[string]string{"train.py": "print(1)\n"}, "alice")
	if err != nil {
		t.Fatalf("buildExperimentLaunch error: %v", err)
	}
	script := launch.Req.Command[2]
	for _, want := range []string{
		"export SHARED='from-run'",
		"export REPO_ONLY='yes'",
		"export RUN_ONLY='1'",
		"export API_TOKEN='secret-token'",
		"export IDE_RUN_ID='run-env'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q:\n%s", want, script)
		}
	}
	if strings.Index(script, "export SHARED='from-run'") > strings.Index(script, "export IDE_RUN_ID='run-env'") {
		t.Errorf("platform reserved vars must be injected after user env:\n%s", script)
	}

	for _, key := range []string{"PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "HOME", "MODEL_WEIGHT", "IDE_RUN_ID", "IDE_CUSTOM"} {
		t.Run("reserved-"+key, func(t *testing.T) {
			er := &model.ExperimentRun{
				ID: "run-env", RepoID: "repo-1", Type: "training",
				Params:    map[string]any{"command": "python train.py"},
				EnvConfig: map[string]any{"env": map[string]any{key: "bad"}},
			}
			if _, err := buildExperimentLaunch(er, &model.Repository{Name: "demo", Language: "python"}, map[string]string{"train.py": ""}, "alice"); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("reserved key %q should be rejected, got %v", key, err)
			}
		})
	}
	// 仓库配置中的保留变量同样拒绝
	er2 := &model.ExperimentRun{
		ID: "run-env", RepoID: "repo-1", Type: "training",
		Params: map[string]any{"command": "python train.py"}, EnvConfig: map[string]any{},
	}
	repo2 := &model.Repository{Name: "demo", Language: "python", Config: map[string]any{"env": map[string]any{"PATH": "/bad"}}}
	if _, err := buildExperimentLaunch(er2, repo2, map[string]string{"train.py": ""}, "alice"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("repo reserved env key should be rejected, got %v", err)
	}
}

func TestBuildExperimentLaunchDependencies(t *testing.T) {
	er := &model.ExperimentRun{
		ID: "run-deps", RepoID: "repo-1", Type: "training",
		Params: map[string]any{"command": "python train.py"}, EnvConfig: map[string]any{},
	}
	t.Run("config dependencies only", func(t *testing.T) {
		repo := &model.Repository{Name: "demo", Language: "python", Config: map[string]any{
			"dependencies": []any{"torch>=2.0", "numpy", "torch>=2.0", "# comment", ""},
		}}
		launch, err := buildExperimentLaunch(er, repo, map[string]string{"train.py": ""}, "alice")
		if err != nil {
			t.Fatalf("buildExperimentLaunch error: %v", err)
		}
		script := launch.Req.Command[2]
		if !strings.Contains(script, "pip install --no-cache-dir -r '.ide-requirements.txt'") {
			t.Fatalf("expected pip install of generated requirements:\n%s", script)
		}
		encoded := base64.StdEncoding.EncodeToString([]byte("torch>=2.0\nnumpy\n"))
		if !strings.Contains(script, encoded) {
			t.Fatalf("script missing encoded combined requirements:\n%s", script)
		}
	})
	t.Run("snapshot requirements only", func(t *testing.T) {
		repo := &model.Repository{Name: "demo", Language: "python"}
		launch, err := buildExperimentLaunch(er, repo, map[string]string{"train.py": "", "requirements.txt": "pandas\n"}, "alice")
		if err != nil {
			t.Fatalf("buildExperimentLaunch error: %v", err)
		}
		script := launch.Req.Command[2]
		if !strings.Contains(script, "pip install --no-cache-dir -r 'requirements.txt'") {
			t.Fatalf("expected pip install requirements.txt:\n%s", script)
		}
		if strings.Contains(script, ".ide-requirements.txt") {
			t.Fatalf("should not generate .ide-requirements.txt when snapshot is authoritative:\n%s", script)
		}
	})
	t.Run("merge snapshot and config deps", func(t *testing.T) {
		repo := &model.Repository{Name: "demo", Language: "python", Config: map[string]any{
			"dependencies": []string{"pandas", "torch"},
		}}
		launch, err := buildExperimentLaunch(er, repo, map[string]string{"train.py": "", "requirements.txt": "numpy\npandas\n"}, "alice")
		if err != nil {
			t.Fatalf("buildExperimentLaunch error: %v", err)
		}
		script := launch.Req.Command[2]
		encoded := base64.StdEncoding.EncodeToString([]byte("numpy\npandas\ntorch\n"))
		if !strings.Contains(script, "pip install --no-cache-dir -r '.ide-requirements.txt'") || !strings.Contains(script, encoded) {
			t.Fatalf("expected merged requirements install:\n%s", script)
		}
	})
	t.Run("non-python repo skips requirements", func(t *testing.T) {
		repo := &model.Repository{Name: "demo", Language: "go"}
		launch, err := buildExperimentLaunch(er, repo, map[string]string{"main.go": "package main\n", "requirements.txt": "pandas\n"}, "alice")
		if err != nil {
			t.Fatalf("buildExperimentLaunch error: %v", err)
		}
		if strings.Contains(launch.Req.Command[2], "pip install") {
			t.Fatalf("non-python repo should not run pip:\n%s", launch.Req.Command[2])
		}
	})
}

func TestRedactExperimentRunEnv(t *testing.T) {
	er := &model.ExperimentRun{EnvConfig: map[string]any{
		"image": "img:1",
		"env": map[string]any{
			"API_TOKEN": "abc", "DB_PASSWORD": "p@ss", "MY_SECRET": "s", "SAFE": "ok",
		},
	}}
	redactExperimentRunEnv(er)
	cfg := asStringMap(er.EnvConfig)
	env := asStringMap(cfg["env"])
	for _, k := range []string{"API_TOKEN", "DB_PASSWORD", "MY_SECRET"} {
		if env[k] != "******" {
			t.Fatalf("sensitive key %s not redacted: %#v", k, env)
		}
	}
	if env["SAFE"] != "ok" || cfg["image"] != "img:1" {
		t.Fatalf("non-sensitive config should remain intact: %#v", cfg)
	}
}
