package logic

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/objectstore"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// fakeDatasetStore 仅实现数据集链路用到的 store.Store 方法（嵌入接口兜底其余方法）。
type fakeDatasetStore struct {
	store.Store // 嵌入接口：未实现的方法 panic（本测试链路不会触达）

	mu       sync.Mutex
	datasets map[string]*model.Dataset
	versions map[string][]*model.DatasetVersion
	nextVer  map[string]int
	expRefs  map[string]int
}

func newFakeDatasetStore() *fakeDatasetStore {
	return &fakeDatasetStore{
		datasets: map[string]*model.Dataset{},
		versions: map[string][]*model.DatasetVersion{},
		nextVer:  map[string]int{},
		expRefs:  map[string]int{},
	}
}

func (f *fakeDatasetStore) CreateDataset(_ context.Context, d *model.Dataset) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.datasets[d.ID]; exists {
		return errors.New("duplicate key dataset")
	}
	f.datasets[d.ID] = d
	return nil
}

func (f *fakeDatasetStore) GetDataset(_ context.Context, id string) (*model.Dataset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.datasets[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	c := *d
	return &c, nil
}

func (f *fakeDatasetStore) ListDatasetsScoped(_ context.Context, _, _ string, _, _ int) ([]*model.Dataset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.Dataset, 0, len(f.datasets))
	for _, d := range f.datasets {
		c := *d
		out = append(out, &c)
	}
	return out, nil
}

func (f *fakeDatasetStore) HasActiveTrainingJobsByDataset(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (f *fakeDatasetStore) CountExperimentDataByDataset(_ context.Context, datasetID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.expRefs[datasetID], nil
}

func (f *fakeDatasetStore) DeleteDataset(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.datasets, id)
	delete(f.versions, id)
	return nil
}

func (f *fakeDatasetStore) CreateDatasetVersion(_ context.Context, v *model.DatasetVersion) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.versions[v.DatasetID] {
		if existing.Version == v.Version {
			return errors.New("duplicate key dataset_version")
		}
	}
	f.versions[v.DatasetID] = append(f.versions[v.DatasetID], v)
	return nil
}

func (f *fakeDatasetStore) GetDatasetVersion(_ context.Context, datasetID, version string) (*model.DatasetVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.versions[datasetID] {
		if v.Version == version {
			c := *v
			return &c, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeDatasetStore) ListDatasetVersions(_ context.Context, datasetID string, _ int) ([]*model.DatasetVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all := f.versions[datasetID]
	out := make([]*model.DatasetVersion, 0, len(all))
	for _, v := range all {
		out = append(out, v)
	}
	// 按版本号倒序（与 PG ORDER BY created_at DESC 语义一致）
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if versionNo(out[j].Version) > versionNo(out[i].Version) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func versionNo(v string) int {
	n := 0
	for _, r := range strings.TrimPrefix(v, "v") {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func (f *fakeDatasetStore) NextDatasetVersionNumber(_ context.Context, datasetID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	max := f.nextVer[datasetID]
	for _, v := range f.versions[datasetID] {
		if n := versionNo(v.Version); n > max {
			max = n
		}
	}
	f.nextVer[datasetID] = max + 1
	return f.nextVer[datasetID], nil
}

func (f *fakeDatasetStore) UpdateDatasetLatest(_ context.Context, datasetID, version string, rowCount int64, format string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.datasets[datasetID]
	if d.LatestVersion == "" || versionNo(version) >= versionNo(d.LatestVersion) {
		d.LatestVersion = version
		d.RowCount = rowCount
		d.Format = format
	}
	return nil
}

// newDatasetLogic 构造挂内存对象存储 + fake 仓储的 DatasetLogic（显式内部服务主体语义）。
func newDatasetLogic(t *testing.T) *DatasetLogic {
	t.Helper()
	return NewDatasetLogic(auth.WithInternal(context.Background()), &svc.ServiceContext{
		Store:       newFakeDatasetStore(),
		ObjectStore: objectstore.NewMemory(),
	})
}

// createDatasetReq 构造注册请求（名称必填）。
func createDatasetReq(name string) types.CreateDatasetReq {
	return types.CreateDatasetReq{Name: name}
}

// TestDatasetCreateListGet 注册 → 列表 → 详情闭环。
func TestDatasetCreateListGet(t *testing.T) {
	l := newDatasetLogic(t)
	d, err := l.Create(createDatasetReq("train-set"))
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if d.ID == "" || d.Name != "train-set" {
		t.Fatalf("unexpected dataset: %+v", d)
	}
	if d.Format != "" {
		t.Fatalf("format should be empty until first upload, got %q", d.Format)
	}
	items, err := l.List("", 10, 0)
	if err != nil || len(items) != 1 {
		t.Fatalf("list = %v err=%v", items, err)
	}
	got, err := l.Get(d.ID)
	if err != nil || got.Name != "train-set" {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if _, err := l.Get("ds-missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing dataset err = %v, want ErrNotFound", err)
	}
}

// TestDatasetUploadJSONLVersion JSONL 上传：版本号递增 + Schema/行数/标签分布统计 + latest 指针推进。
func TestDatasetUploadJSONLVersion(t *testing.T) {
	l := newDatasetLogic(t)
	d, _ := l.Create(createDatasetReq("jsonl-set"))

	v1, err := l.UploadVersion(d.ID, "train.jsonl", "first upload", strings.NewReader(
		`{"label":1,"x":"a"}`+"\n"+`{"label":2,"x":"b"}`+"\n"+`{"label":1,"x":"c"}`+"\n"), "text/plain")
	if err != nil {
		t.Fatalf("upload v1 failed: %v", err)
	}
	if v1.Version != "v1" || v1.Status != "ready" {
		t.Fatalf("unexpected version: %+v", v1)
	}
	if v1.RowCount != 3 {
		t.Fatalf("rowCount = %d, want 3", v1.RowCount)
	}
	if v1.SHA256 == "" || v1.SizeBytes != 60 {
		t.Fatalf("content addressing broken: sha=%q size=%d", v1.SHA256, v1.SizeBytes)
	}
	// Schema 推断：label=number，x=string
	if len(v1.Schema) != 2 || v1.Schema[0].Name != "label" || v1.Schema[0].Type != "number" ||
		v1.Schema[1].Name != "x" || v1.Schema[1].Type != "string" {
		t.Fatalf("schema inference wrong: %+v", v1.Schema)
	}
	// 标签分布全量统计
	if v1.Stats.LabelDistribution["1"] != 2 || v1.Stats.LabelDistribution["2"] != 1 {
		t.Fatalf("label distribution wrong: %+v", v1.Stats.LabelDistribution)
	}

	// 第二次上传 → v2，latest 指针推进
	v2, err := l.UploadVersion(d.ID, "train.jsonl", "second upload", strings.NewReader(`{"label":3,"x":"d"}`+"\n"), "")
	if err != nil || v2.Version != "v2" {
		t.Fatalf("upload v2 failed: %v v=%+v", err, v2)
	}
	updated, _ := l.Get(d.ID)
	if updated.LatestVersion != "v2" || updated.RowCount != 1 || updated.Format != "jsonl" {
		t.Fatalf("latest pointer not advanced: %+v", updated)
	}
	versions, _ := l.ListVersions(d.ID, 10)
	if len(versions) != 2 || versions[0].Version != "v2" {
		t.Fatalf("versions = %+v", versions)
	}
}

// TestDatasetUploadCSVVersion CSV 上传：表头 Schema + 类型推断 + 坏行（字段数不齐）记录。
func TestDatasetUploadCSVVersion(t *testing.T) {
	l := newDatasetLogic(t)
	d, _ := l.Create(createDatasetReq("csv-set"))

	v, err := l.UploadVersion(d.ID, "data.csv", "", strings.NewReader(
		"label,x\n1,a\n2,b\n3,c\n1,d\n"), "text/csv")
	if err != nil {
		t.Fatalf("upload csv failed: %v", err)
	}
	if v.RowCount != 4 || v.Format != "csv" {
		t.Fatalf("csv stats wrong: %+v", v)
	}
	if len(v.Schema) != 2 || v.Schema[0].Type != "number" || v.Schema[1].Type != "string" {
		t.Fatalf("csv schema wrong: %+v", v.Schema)
	}
	if v.Stats.MissingCount != 0 {
		t.Fatalf("missing count = %d, want 0", v.Stats.MissingCount)
	}
	// 坏行：字段数不齐 → 记入 stats，版本仍 ready（导入问题可定位）
	v2, err := l.UploadVersion(d.ID, "ragged.csv", "", strings.NewReader("a,b\n1\n2,3\n"), "")
	if err != nil {
		t.Fatalf("upload ragged csv failed: %v", err)
	}
	if v2.Status != "ready" || len(v2.Stats.InvalidRows) != 1 {
		t.Fatalf("ragged rows should be recorded as samples: %+v", v2.Stats)
	}
	if v2.RowCount != 1 {
		t.Fatalf("ragged csv rowCount = %d, want 1", v2.RowCount)
	}
}

// TestDatasetPreview 分页预览：offset 跳过、limit 截断、列 Schema 回填。
func TestDatasetPreview(t *testing.T) {
	l := newDatasetLogic(t)
	d, _ := l.Create(createDatasetReq("preview-set"))

	var sb strings.Builder
	for i := 0; i < 5; i++ {
		sb.WriteString(`{"label":` + strconv.Itoa(i) + `,"x":"r"}` + "\n")
	}
	if _, err := l.UploadVersion(d.ID, "data.jsonl", "", strings.NewReader(sb.String()), ""); err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	page, err := l.Preview(d.ID, "v1", 2, 2)
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if page.Total != 5 || len(page.Rows) != 2 || page.Offset != 2 || page.Limit != 2 {
		t.Fatalf("preview page wrong: total=%d rows=%d offset=%d limit=%d", page.Total, len(page.Rows), page.Offset, page.Limit)
	}
	if page.Rows[0]["label"] != float64(2) {
		t.Fatalf("first row after offset = %v, want label 2", page.Rows[0])
	}
	if len(page.Columns) != 2 || page.Columns[0].Name != "label" {
		t.Fatalf("preview columns wrong: %+v", page.Columns)
	}
}

// TestDatasetDelete 删除数据集：对象前缀清理 + DB 删除。
func TestDatasetDelete(t *testing.T) {
	l := newDatasetLogic(t)
	d, _ := l.Create(createDatasetReq("doomed"))
	if _, err := l.UploadVersion(d.ID, "data.jsonl", "", strings.NewReader(`{"label":1}`+"\n"), ""); err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	if err := l.Delete(d.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if _, err := l.Get(d.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("dataset should be gone, err=%v", err)
	}
}

// TestDatasetDeleteCreatorPrivateAllowed 普通用户可删除自己创建且未绑定项目的私有草稿数据集。
func TestDatasetDeleteCreatorPrivateAllowed(t *testing.T) {
	st := newFakeDatasetStore()
	aliceCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	l := NewDatasetLogic(aliceCtx, &svc.ServiceContext{Store: st, ObjectStore: objectstore.NewMemory()})
	d, err := l.Create(createDatasetReq("alice-draft"))
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if d.CreatedBy != "alice" || d.ProjectID != "" {
		t.Fatalf("unexpected dataset ownership: %+v", d)
	}
	if err := l.Delete(d.ID); err != nil {
		t.Fatalf("creator delete private draft failed: %v", err)
	}
	if _, ok := st.datasets[d.ID]; ok {
		t.Fatal("dataset should be removed from store")
	}
}

// TestDatasetDeleteCreatorProjectBoundDenied 已绑定项目的数据集不允许普通创建者直接删除，需管理员处理。
func TestDatasetDeleteCreatorProjectBoundDenied(t *testing.T) {
	st := newFakeDatasetStore()
	st.datasets["ds-project"] = &model.Dataset{ID: "ds-project", Name: "shared", ProjectID: "proj-1", CreatedBy: "alice"}
	aliceCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	l := NewDatasetLogic(aliceCtx, &svc.ServiceContext{Store: st, ObjectStore: objectstore.NewMemory()})
	err := l.Delete("ds-project")
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("project-bound dataset delete err = %v, want ErrForbidden", err)
	}
	if !strings.Contains(err.Error(), "仅创建者") {
		t.Fatalf("expected actionable Chinese detail, got %q", err.Error())
	}
	if _, ok := st.datasets["ds-project"]; !ok {
		t.Fatal("project-bound dataset should not be deleted by non-admin creator")
	}
}

// TestDatasetDeleteNonCreatorDenied 非创建者不能删除他人在未绑定项目下的私有数据集。
func TestDatasetDeleteNonCreatorDenied(t *testing.T) {
	st := newFakeDatasetStore()
	st.datasets["ds-private"] = &model.Dataset{ID: "ds-private", Name: "alice-draft", CreatedBy: "alice"}
	bobCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob", Roles: []string{"submit"}})
	l := NewDatasetLogic(bobCtx, &svc.ServiceContext{Store: st, ObjectStore: objectstore.NewMemory()})
	if err := l.Delete("ds-private"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-creator delete err = %v, want ErrForbidden", err)
	}
	if _, ok := st.datasets["ds-private"]; !ok {
		t.Fatal("private dataset should remain after non-creator delete attempt")
	}
}

// TestDatasetDeleteAdminAllowed 管理员可删除任意数据集（含项目绑定/他人创建的数据集）。
func TestDatasetDeleteAdminAllowed(t *testing.T) {
	st := newFakeDatasetStore()
	st.datasets["ds-project"] = &model.Dataset{ID: "ds-project", Name: "shared", ProjectID: "proj-1", CreatedBy: "alice"}
	adminCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "root", Roles: []string{"admin"}})
	l := NewDatasetLogic(adminCtx, &svc.ServiceContext{Store: st, ObjectStore: objectstore.NewMemory()})
	if err := l.Delete("ds-project"); err != nil {
		t.Fatalf("admin delete failed: %v", err)
	}
	if _, ok := st.datasets["ds-project"]; ok {
		t.Fatal("admin delete should remove dataset")
	}
}

// TestDatasetDeleteGuardsExperimentDataReferences 被实验数据引用的数据集禁止删除，保留版本血缘。
func TestDatasetDeleteGuardsExperimentDataReferences(t *testing.T) {
	st := newFakeDatasetStore()
	st.datasets["ds-used"] = &model.Dataset{ID: "ds-used", Name: "used", CreatedBy: "alice"}
	st.expRefs["ds-used"] = 2
	aliceCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice", Roles: []string{"submit"}})
	l := NewDatasetLogic(aliceCtx, &svc.ServiceContext{Store: st, ObjectStore: objectstore.NewMemory()})
	if err := l.Delete("ds-used"); !errors.Is(err, ErrConflict) {
		t.Fatalf("experiment-referenced dataset delete err = %v, want ErrConflict", err)
	}
	if _, ok := st.datasets["ds-used"]; !ok {
		t.Fatal("referenced dataset should remain after rejected delete")
	}
}

// TestDatasetConcurrentUploadsAllocateUniqueVersions 并发上传应各自分配不同版本号，且 latest 单调指向最大版本。
func TestDatasetConcurrentUploadsAllocateUniqueVersions(t *testing.T) {
	l := newDatasetLogic(t)
	d, err := l.Create(createDatasetReq("concurrent-set"))
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := `{"label":` + strconv.Itoa(i) + `,"x":"row"}` + "\n"
			if _, err := l.UploadVersion(d.ID, "train.jsonl", "", strings.NewReader(body), ""); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent upload failed: %v", err)
	}
	versions, err := l.ListVersions(d.ID, 20)
	if err != nil {
		t.Fatalf("list versions failed: %v", err)
	}
	if len(versions) != n {
		t.Fatalf("version count = %d, want %d", len(versions), n)
	}
	seen := map[string]bool{}
	for _, v := range versions {
		if seen[v.Version] {
			t.Fatalf("duplicate version allocated: %s", v.Version)
		}
		seen[v.Version] = true
	}
	got, err := l.Get(d.ID)
	if err != nil || got.LatestVersion != "v8" {
		t.Fatalf("latest version = %+v err=%v, want monotonic v8", got, err)
	}
}

// TestDatasetUploadWithoutObjectStore 对象存储未配置：上传降级 503 语义（ErrObjectStorageUnavailable）。
func TestDatasetUploadWithoutObjectStore(t *testing.T) {
	l := newDatasetLogic(t)
	l.svcCtx.ObjectStore = nil
	d, _ := l.Create(createDatasetReq("no-store"))
	if _, err := l.UploadVersion(d.ID, "data.jsonl", "", strings.NewReader(`{"label":1}`+"\n"), ""); !errors.Is(err, ErrObjectStorageUnavailable) {
		t.Fatalf("err = %v, want ErrObjectStorageUnavailable", err)
	}
}

// TestDetectDatasetFormat 格式推断：扩展名优先，未识别回退数据集登记格式。
func TestDetectDatasetFormat(t *testing.T) {
	if detectDatasetFormat("a.jsonl", "") != "jsonl" {
		t.Fatal("jsonl detection failed")
	}
	if detectDatasetFormat("a.JSON", "") != "jsonl" {
		t.Fatal("json extension detection failed")
	}
	if detectDatasetFormat("a.csv", "") != "csv" {
		t.Fatal("csv detection failed")
	}
	if detectDatasetFormat("a.parquet", "") != "parquet" {
		t.Fatal("parquet detection failed")
	}
	if detectDatasetFormat("data", "csv") != "csv" {
		t.Fatal("fallback to registered format failed")
	}
	if detectDatasetFormat("data", "") != "" {
		t.Fatal("unknown file with no registered format should be empty")
	}
}

// TestSanitizeObjectFilename 对象键文件名段清洗（basename + 安全字符）。
func TestSanitizeObjectFilename(t *testing.T) {
	if got := sanitizeObjectFilename("../etc/passwd"); got != "passwd" {
		t.Fatalf("sanitize = %q, want passwd", got)
	}
	if got := sanitizeObjectFilename("/var/tmp/a b.jsonl"); got != "ab.jsonl" {
		t.Fatalf("sanitize = %q, want ab.jsonl", got)
	}
	if got := sanitizeObjectFilename("   "); got != "data" {
		t.Fatalf("empty filename should fallback to data, got %q", got)
	}
}

// TestValidateObjectKey 对象键防路径穿越。
func TestValidateObjectKey(t *testing.T) {
	if err := validateObjectKey("projects/p1/datasets/ds1/v1/data.jsonl"); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if err := validateObjectKey("projects/p1/../../etc/passwd"); err == nil {
		t.Fatal("path traversal key accepted")
	}
	if err := validateObjectKey("/absolute/key"); err == nil {
		t.Fatal("absolute key accepted")
	}
}

// TestInferColumnType 列类型推断优先级。
func TestInferColumnType(t *testing.T) {
	if got := inferColumnType(&colTypeCount{number: 3}); got != "number" {
		t.Fatalf("number got %q", got)
	}
	if got := inferColumnType(&colTypeCount{boolT: 2}); got != "boolean" {
		t.Fatalf("boolean got %q", got)
	}
	if got := inferColumnType(&colTypeCount{nullT: 2}); got != "null" {
		t.Fatalf("null got %q", got)
	}
	if got := inferColumnType(&colTypeCount{strT: 1, number: 1}); got != "string" {
		t.Fatalf("mixed got %q", got)
	}
}

// TestReadDatasetRowsBadJSON 预览遇坏行：返回已读行 + 错误（定位问题）。
func TestReadDatasetRowsBadJSON(t *testing.T) {
	rows, err := readJSONLRows(strings.NewReader("not-json\n"+`{"a":1}`+"\n"), 0, 10)
	if err == nil {
		t.Fatal("bad json line should error")
	}
	if len(rows) != 0 {
		t.Fatalf("rows = %+v, want empty on first-line error", rows)
	}
}
