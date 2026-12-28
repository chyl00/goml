package logic

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"base/internal/model"
)

func TestGenerateResourceID(t *testing.T) {
	a := generateResourceID("mv")
	b := generateResourceID("mv")
	if !strings.HasPrefix(a, "mv-") {
		t.Fatalf("expected mv- prefix, got %s", a)
	}
	if a == b {
		t.Fatalf("expected unique ids, got duplicated %s", a)
	}
	if len(a) > 64 {
		t.Fatalf("id too long: %s", a)
	}
	// 导出 ID 白名单需要接受自动生成的 ID
	if !exportIDPattern.MatchString(generateResourceID("export")) {
		t.Fatalf("generated export id must match export id pattern")
	}
}

func TestSanitizePathSegment(t *testing.T) {
	cases := map[string]string{
		"":                 "unnamed",
		"../":              "unnamed",
		"../../etc/passwd": "etc_passwd",
		"model v1/../x":    "model_v1_.._x",
		"gpr-net":          "gpr-net",
		"..":               "unnamed",
	}
	for in, want := range cases {
		if got := sanitizePathSegment(in); got != want {
			t.Errorf("sanitizePathSegment(%q)=%q want %q", in, got, want)
		}
	}
	long := strings.Repeat("a", 120)
	if got := sanitizePathSegment(long); len(got) != 80 {
		t.Errorf("expected truncated length 80, got %d", len(got))
	}
}

func TestArchiveModelWeight(t *testing.T) {
	archiveRoot := t.TempDir()
	srcDir := t.TempDir()
	t.Setenv("MODEL_ARCHIVE_DIR", archiveRoot)
	t.Setenv("MODEL_WEIGHT_ROOT", srcDir)

	content := []byte("fake-model-weights-v1")
	src := filepath.Join(srcDir, "model.pt")
	if err := os.WriteFile(src, content, 0600); err != nil {
		t.Fatal(err)
	}

	archivePath, sha, status, size := archiveModelWeight("gpr-net", "v1", src)
	if status != "archived" {
		t.Fatalf("expected archived status, got %s", status)
	}
	if size != int64(len(content)) {
		t.Fatalf("expected size %d, got %d", len(content), size)
	}
	sum := sha256.Sum256(content)
	if sha != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha mismatch: %s", sha)
	}
	if !strings.HasPrefix(archivePath, archiveRoot) {
		t.Fatalf("archive path %s not under root %s", archivePath, archiveRoot)
	}
	got, err := os.ReadFile(archivePath)
	if err != nil || string(got) != string(content) {
		t.Fatalf("archived content mismatch: %v", err)
	}

	// 非法模型名/版本不能穿越归档根目录
	traversalPath, _, traversalStatus, _ := archiveModelWeight("../../escape", "../v1", src)
	if traversalStatus != "archived" {
		t.Fatalf("expected archived for traversal input, got %s", traversalStatus)
	}
	rel, err := filepath.Rel(archiveRoot, traversalPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("archive escaped root: %s (%v)", traversalPath, err)
	}

	if _, _, st, _ := archiveModelWeight("m", "v1", "s3://bucket/model.pt"); st != "external" {
		t.Fatalf("expected external, got %s", st)
	}
	if _, _, st, _ := archiveModelWeight("m", "v1", "https://example.com/model.pt"); st != "external" {
		t.Fatalf("expected external for http, got %s", st)
	}
	if _, _, st, _ := archiveModelWeight("m", "v1", filepath.Join(srcDir, "not-exist.pt")); st != "missing" {
		t.Fatalf("expected missing, got %s", st)
	}
	if _, _, st, _ := archiveModelWeight("m", "v1", "   "); st != "missing" {
		t.Fatalf("expected missing for empty path, got %s", st)
	}
}

func TestComputeAblationDiff(t *testing.T) {
	base := map[string]any{"lr": 0.001, "batch_size": 32, "optimizer": "adam"}
	current := map[string]any{"lr": 0.01, "batch_size": 32, "amp": true}
	diff := computeAblationDiff(base, current)
	if len(diff) != 3 {
		t.Fatalf("expected 3 diff fields, got %v", diff)
	}
	if diff["lr"] != "0.001 → 0.01" {
		t.Errorf("unexpected lr diff: %v", diff["lr"])
	}
	if diff["amp"] != "(未设置) → true" {
		t.Errorf("unexpected amp diff: %v", diff["amp"])
	}
	if diff["optimizer"] != "adam → (未设置)" {
		t.Errorf("unexpected optimizer diff: %v", diff["optimizer"])
	}
	if _, ok := diff["batch_size"]; ok {
		t.Errorf("unchanged field should not appear in diff")
	}
	if empty := computeAblationDiff(nil, nil); len(empty) != 0 {
		t.Errorf("expected empty diff, got %v", empty)
	}
}

func TestComputeMetricDeltas(t *testing.T) {
	base := map[string]any{"accuracy": 0.8, "psnr": 30.0, "loss": 0.5, "tag": "a"}
	current := map[string]any{"accuracy": 0.85, "psnr": 30.0, "loss": 0.4, "tag": "b"}
	deltas, changed := computeMetricDeltas(base, current)
	if len(changed) != 2 || changed[0] != "accuracy" || changed[1] != "loss" {
		t.Fatalf("unexpected changed metrics: %v", changed)
	}
	if d := deltas["accuracy"]; d < 0.049 || d > 0.051 {
		t.Errorf("unexpected accuracy delta: %v", d)
	}
	if d := deltas["loss"]; d > -0.099 || d < -0.101 {
		t.Errorf("unexpected loss delta: %v", d)
	}
	if _, ok := deltas["psnr"]; ok {
		t.Errorf("unchanged metric should be excluded")
	}
	if _, ok := deltas["tag"]; ok {
		t.Errorf("non-numeric metric should be excluded")
	}
}

func TestDiffModelVersions(t *testing.T) {
	a := &model.ModelVersion{ID: "a", Version: "v1", Hyperparams: map[string]any{"lr": 0.01, "optimizer": "adam"}}
	b := &model.ModelVersion{ID: "b", Version: "v2", Hyperparams: map[string]any{"lr": 0.001, "optimizer": "adam", "amp": true}}
	diffs := diffModelVersions(a, b)
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %+v", diffs)
	}
	if diffs[0].Field != "amp" || diffs[1].Field != "lr" {
		t.Fatalf("expected sorted fields amp, lr, got %+v", diffs)
	}
	if diffs[1].Value1 != 0.01 || diffs[1].Value2 != 0.001 {
		t.Fatalf("unexpected lr values: %+v", diffs[1])
	}
	if same := diffModelVersions(a, a); same == nil || len(same) != 0 {
		t.Fatalf("expected empty non-nil diff, got %#v", same)
	}
}

func TestBuildExperimentLineageEdges(t *testing.T) {
	ed := &model.ExperimentData{
		ID: "ed-1", DataVersion: "dv-3", SourceDataset: "gpr-v2", SourceDatasetVersion: "2.1",
		ModelVersionID: "mv-1", WeightPath: "/archive/w.pt", TrainingJobID: "job-9",
		Experimenter: "cyl", ExperimentBatch: "b1", CodeVersion: "abc123",
	}
	mv := &model.ModelVersion{ID: "mv-1", ModelName: "gpr-net", Version: "v2", AblationGroup: "g1"}
	edges := buildExperimentLineageEdges(ed, mv)
	if len(edges) != 4 {
		t.Fatalf("expected 4 edges, got %d", len(edges))
	}
	relations := map[string]string{}
	for _, e := range edges {
		if e.TargetID != "ed-1" || e.TargetType != "experiment_data" {
			t.Errorf("unexpected target: %+v", e)
		}
		relations[e.SourceType] = e.Relation
	}
	if relations["dataset"] != "derived_from" || relations["model_version"] != "used_model" ||
		relations["training_job"] != "produced_by" || relations["code"] != "used_code" {
		t.Fatalf("unexpected relations: %v", relations)
	}
	// 空字段不生成冗余边
	empty := buildExperimentLineageEdges(&model.ExperimentData{ID: "ed-2"}, nil)
	if len(empty) != 0 {
		t.Fatalf("expected no edges for empty data, got %d", len(empty))
	}
}

func TestNormalizeExportFormat(t *testing.T) {
	cases := []struct {
		in, format, ext string
		wantErr         bool
	}{
		{"", "zip", ".zip", false},
		{"zip", "zip", ".zip", false},
		{"TAR", "tar", ".tar", false},
		{"tar.gz", "tar.gz", ".tar.gz", false},
		{"tgz", "tar.gz", ".tar.gz", false},
		{"rar", "", "", true},
	}
	for _, c := range cases {
		f, e, err := normalizeExportFormat(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("normalizeExportFormat(%q) expected error", c.in)
			}
			continue
		}
		if err != nil || f != c.format || e != c.ext {
			t.Errorf("normalizeExportFormat(%q)=(%q,%q,%v), want (%q,%q,nil)", c.in, f, e, err, c.format, c.ext)
		}
	}
}

func TestSafeJoinAndResolveExportPath(t *testing.T) {
	root := t.TempDir()
	if p, err := safeJoin(root, "batch/a"); err != nil || !strings.HasPrefix(p, root) {
		t.Fatalf("safeJoin valid failed: %s %v", p, err)
	}
	for _, bad := range []string{"", ".", "..", "../escape", "a/../../escape", "/etc/passwd"} {
		if _, err := safeJoin(root, bad); err == nil {
			t.Errorf("safeJoin(%q) should be rejected", bad)
		}
	}
	inside := filepath.Join(root, "inside", "dir")
	if p, err := resolveExportPath(root, inside); err != nil || p != inside {
		t.Fatalf("resolve inside absolute failed: %s %v", p, err)
	}
	if _, err := resolveExportPath(root, filepath.Join(filepath.Dir(root), "outside")); err == nil {
		t.Fatalf("absolute path outside root should be rejected")
	}
	if p, err := resolveExportPath(root, "sub/dir"); err != nil || p != filepath.Join(root, "sub", "dir") {
		t.Fatalf("resolve relative failed: %s %v", p, err)
	}
}

func readArchiveEntries(t *testing.T, format, archivePath string) map[string]string {
	t.Helper()
	out := map[string]string{}
	switch format {
	case "zip":
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			t.Fatalf("open zip: %v", err)
		}
		defer zr.Close()
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open zip entry %s: %v", f.Name, err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			out[f.Name] = string(b)
		}
	default:
		raw, err := os.Open(archivePath)
		if err != nil {
			t.Fatalf("open archive: %v", err)
		}
		defer raw.Close()
		var r io.Reader = raw
		if format == "tar.gz" {
			gz, err := gzip.NewReader(raw)
			if err != nil {
				t.Fatalf("gzip reader: %v", err)
			}
			defer gz.Close()
			r = gz
		}
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("read tar: %v", err)
			}
			b, _ := io.ReadAll(tr)
			out[h.Name] = string(b)
		}
	}
	return out
}

func TestCreateExportArchive(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "weights", "gpr-net", "v1"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "metadata.json"), []byte(`{"ok":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "weights", "gpr-net", "v1", "model.pt"), []byte("weights"), 0600); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	for _, format := range []string{"zip", "tar", "tar.gz"} {
		_, ext, err := normalizeExportFormat(format)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(outDir, "export-1"+ext)
		if err := createExportArchive(format, src, dest); err != nil {
			t.Fatalf("create %s archive: %v", format, err)
		}
		info, err := os.Stat(dest)
		if err != nil || info.Size() == 0 {
			t.Fatalf("%s archive missing or empty: %v", format, err)
		}
		entries := readArchiveEntries(t, format, dest)
		if entries["metadata.json"] != `{"ok":true}` {
			t.Errorf("%s missing metadata.json: %v", format, entries)
		}
		if entries["weights/gpr-net/v1/model.pt"] != "weights" {
			t.Errorf("%s missing weight entry: %v", format, entries)
		}
	}
	if err := createExportArchive("rar", src, filepath.Join(outDir, "bad.rar")); err == nil {
		t.Fatalf("expected invalid format error")
	}
}

func TestExportPathHelpers(t *testing.T) {
	if !isExternalWeightPath("s3://a/b") || !isExternalWeightPath("https://x/y") {
		t.Fatalf("external weight detection failed")
	}
	if isExternalWeightPath("/tmp/model.pt") {
		t.Fatalf("local path misclassified as external")
	}
	if localWeightPath("s3://a/b") != "" {
		t.Fatalf("external uri should not be treated as local weight")
	}
	dir := t.TempDir()
	t.Setenv("MODEL_WEIGHT_ROOT", dir)
	file := filepath.Join(dir, "w.bin")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := localWeightPath(file); got != file {
		t.Fatalf("localWeightPath=%q want %q", got, file)
	}
	if got := localWeightPath(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("missing local weight should return empty, got %q", got)
	}
}

func TestCopyWeightIntoStaging(t *testing.T) {
	staging := t.TempDir()
	localDir := t.TempDir()
	t.Setenv("MODEL_WEIGHT_ROOT", localDir)
	src := filepath.Join(localDir, "model.pt")
	if err := os.WriteFile(src, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	info := copyWeightIntoStaging("", src, filepath.Join("weights", "models", "m", "v1"), staging)
	if !info.Included {
		t.Fatalf("expected weight included: %+v", info)
	}
	if info.File != "weights/models/m/v1/model.pt" {
		t.Fatalf("unexpected rel file: %s", info.File)
	}
	if got, err := os.ReadFile(filepath.Join(staging, filepath.FromSlash(info.File))); err != nil || string(got) != "abc" {
		t.Fatalf("staged weight content mismatch: %v", err)
	}
	ext := copyWeightIntoStaging("", "s3://bucket/w.pt", "weights/x", staging)
	if ext.Included || !strings.Contains(ext.Note, "s3://bucket/w.pt") {
		t.Fatalf("expected external note, got %+v", ext)
	}
	missing := copyWeightIntoStaging("", filepath.Join(localDir, "no.pt"), "weights/x", staging)
	if missing.Included || !strings.Contains(missing.Note, "不可读取") {
		t.Fatalf("expected missing note, got %+v", missing)
	}
	empty := copyWeightIntoStaging("", "", "weights/x", staging)
	if empty.Included || empty.Note == "" {
		t.Fatalf("expected empty note, got %+v", empty)
	}
}

func TestWeightPathSandboxRejectsEscapeAndSymlink(t *testing.T) {
	archiveRoot := t.TempDir()
	weightRoot := t.TempDir()
	outside := t.TempDir()
	t.Setenv("MODEL_ARCHIVE_DIR", archiveRoot)
	t.Setenv("MODEL_WEIGHT_ROOT", weightRoot)

	// 1. 根目录外的合法后缀文件不可读取
	outsideFile := filepath.Join(outside, "secret.pt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if p := localWeightPath(outsideFile); p != "" {
		t.Fatalf("outside root file must be rejected, got %q", p)
	}
	if _, _, status, _ := archiveModelWeight("m", "v", outsideFile); status != "missing" {
		t.Fatalf("outside root archive status=%s want missing", status)
	}

	// 2. .. 路径穿越不可读取
	traversal := filepath.Join(weightRoot, "..", filepath.Base(outside), "secret.pt")
	if p := localWeightPath(traversal); p != "" {
		t.Fatalf("traversal path must be rejected, got %q", p)
	}

	// 3. 指向根目录外的符号链接不可读取
	link := filepath.Join(weightRoot, "link.pt")
	if err := os.Symlink(outsideFile, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if p := localWeightPath(link); p != "" {
		t.Fatalf("symlink escaping root must be rejected, got %q", p)
	}

	// 4. 未授权后缀（如 /etc/passwd 无后缀 / .txt）不可读取
	txt := filepath.Join(weightRoot, "notes.txt")
	if err := os.WriteFile(txt, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if p := localWeightPath(txt); p != "" {
		t.Fatalf("disallowed extension must be rejected, got %q", p)
	}

	// 5. 根目录内普通权重文件可正常读取
	okFile := filepath.Join(weightRoot, "ok.safetensors")
	if err := os.WriteFile(okFile, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if p := localWeightPath(okFile); p == "" {
		t.Fatalf("valid weight inside root should be readable")
	}
}
