package logic

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// ErrObjectStorageUnavailable 对象存储未配置或不可用（数据集上传/预览降级，元数据操作不受影响）。
var ErrObjectStorageUnavailable = errors.New("object storage unavailable")

// 数据集支持的训练数据格式（JSONL/CSV 标准库解析；Parquet 待 parquet 依赖引入后支持）。
const (
	datasetFormatJSONL = "jsonl"
	datasetFormatCSV   = "csv"
	datasetFormatParq  = "parquet"
)

// 统计解析软上限：Schema 推断采样行数 / 坏行样本条数。
const (
	schemaSampleRows = 100
	invalidRowsCap   = 10
	previewMaxLimit  = 100
	csvSampleRows    = 20
)

// DatasetLogic 数据集管理业务逻辑：注册 → 上传版本（流式入库 + 解析统计）→ 版本快照 → 分页预览。
type DatasetLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewDatasetLogic 创建 DatasetLogic。
func NewDatasetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DatasetLogic {
	return &DatasetLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 注册数据集：项目 scope 校验（requireProjectScope）→ 名称非空 → 落库。
// 格式由首个上传版本推断，format 显式指定时校验取值。
func (l *DatasetLogic) Create(req types.CreateDatasetReq) (*model.Dataset, error) {
	projectID := strings.TrimSpace(req.ProjectID)
	if err := requireProjectScope(l.ctx, l.svcCtx.Store, projectID); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	format := strings.TrimSpace(strings.ToLower(req.Format))
	if format != "" && !isKnownDatasetFormat(format) {
		return nil, fmt.Errorf("%w: unsupported format %q (jsonl|csv|parquet)", ErrInvalidArgument, format)
	}
	d := &model.Dataset{
		ID:          strings.TrimSpace(req.ID),
		Name:        name,
		ProjectID:   projectID,
		Format:      format,
		Description: strings.TrimSpace(req.Description),
		Status:      "active",
		CreatedBy:   ownershipActor(l.ctx, ""),
	}
	if d.ID == "" {
		d.ID = generateResourceID("ds")
	}
	if err := l.svcCtx.Store.CreateDataset(l.ctx, d); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			return nil, fmt.Errorf("%w: 数据集 ID %s 已存在", ErrConflict, d.ID)
		}
		return nil, err
	}
	return l.Get(d.ID)
}

// List 分页查询数据集（subject 由认证身份注入：仅返回创建者/所属项目 owner/成员可见的资源）。
func (l *DatasetLogic) List(projectID string, limit, offset int) ([]*model.Dataset, error) {
	subject, _, ok := actorIdentity(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	return l.svcCtx.Store.ListDatasetsScoped(l.ctx, subject, strings.TrimSpace(projectID), limit, offset)
}

// Get 数据集详情（S-04：访问权校验，他人数据集 404 由 store 层 ErrNotFound 兜底语义）。
func (l *DatasetLogic) Get(id string) (*model.Dataset, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	d, err := l.svcCtx.Store.GetDataset(l.ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: dataset %s", store.ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	if err := requireResourceAccess(l.ctx, l.svcCtx.Store, d.CreatedBy, d.ProjectID, "dataset "+d.ID); err != nil {
		return nil, err
	}
	return d, nil
}

// Delete 删除数据集：归属校验（管理员任意；普通用户仅限本人创建且未绑定项目的私有数据集）
// → 对象前缀清理（MinIO）→ DB 删除（版本行级联）。
func (l *DatasetLogic) Delete(id string) error {
	d, err := l.Get(id)
	if err != nil {
		return err
	}
	if !datasetDeleteAllowed(l.ctx, d) {
		return fmt.Errorf("%w: 仅创建者可删除未绑定项目的私有数据集，已绑定项目的数据集需管理员删除", ErrForbidden)
	}
	// 保护：数据集仍被非终态训练作业引用时禁止删除，避免对象前缀清理后活动任务取不到数据形成孤儿作业。
	active, err := l.svcCtx.Store.HasActiveTrainingJobsByDataset(l.ctx, d.ID)
	if err != nil {
		return fmt.Errorf("check active training jobs of dataset %s: %w", d.ID, err)
	}
	if active {
		return fmt.Errorf("%w: 数据集 %s 仍被进行中的训练作业引用，请先取消或等待作业结束", ErrConflict, d.ID)
	}
	// 保护版本血缘：实验数据版本已固化来源数据集/版本，删除数据集会让实验记录指向不存在的来源，禁止删除。
	expRefs, err := l.svcCtx.Store.CountExperimentDataByDataset(l.ctx, d.ID)
	if err != nil {
		return fmt.Errorf("check experiment data references of dataset %s: %w", d.ID, err)
	}
	if expRefs > 0 {
		return fmt.Errorf("%w: 数据集 %s 仍被 %d 条实验数据引用，为保留版本血缘不可删除", ErrConflict, d.ID, expRefs)
	}
	if l.svcCtx.ObjectStore != nil {
		if err := l.svcCtx.ObjectStore.DeletePrefix(l.ctx, datasetObjectPrefix(d.ProjectID, d.ID)); err != nil {
			return fmt.Errorf("clean objects of dataset %s: %w", d.ID, err)
		}
	}
	if err := l.svcCtx.Store.DeleteDataset(l.ctx, d.ID); err != nil {
		return err
	}
	return nil
}

// datasetDeleteAllowed 数据集删除授权：admin/内部主体可删任意数据集；
// 普通用户仅可删除本人创建且未绑定项目的私有数据集（避免误删他人或项目共享资产）。
func datasetDeleteAllowed(ctx context.Context, d *model.Dataset) bool {
	if d == nil {
		return false
	}
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return false
	}
	if admin {
		return true
	}
	return strings.TrimSpace(d.ProjectID) == "" &&
		strings.TrimSpace(subject) != "" &&
		strings.TrimSpace(d.CreatedBy) == strings.TrimSpace(subject)
}

// UploadVersion 上传新版本（multipart file 字段）：
// 访问权校验 → 格式推断 → 版本号递增 → 流式写入 MinIO（边传边算 SHA-256）
// → 二次读取流式解析统计（Schema/行数/标签分布/坏行样本）→ 落版本快照并推进 latest 指针。
// 解析失败仍保留版本记录（status=failed + error），便于定位导入问题，不静默丢弃。
func (l *DatasetLogic) UploadVersion(datasetID, filename, changeSummary string, r io.Reader, contentType string) (*model.DatasetVersion, error) {
	d, err := l.Get(datasetID)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.ObjectStore == nil {
		return nil, ErrObjectStorageUnavailable
	}
	format := detectDatasetFormat(filename, d.Format)
	if format == "" {
		return nil, fmt.Errorf("%w: cannot infer format from %q (use jsonl/csv file name)", ErrInvalidArgument, filename)
	}
	if format == datasetFormatParq {
		return nil, fmt.Errorf("%w: parquet parsing not supported in current build (jsonl/csv supported)", ErrInvalidArgument)
	}

	next, err := l.svcCtx.Store.NextDatasetVersionNumber(l.ctx, d.ID)
	if err != nil {
		return nil, err
	}
	version := fmt.Sprintf("v%d", next)
	key := datasetObjectKey(d.ProjectID, d.ID, version, filename)
	if err := validateObjectKey(key); err != nil {
		return nil, err
	}

	info, err := l.svcCtx.ObjectStore.PutObject(l.ctx, key, r, contentType)
	if err != nil {
		return nil, err
	}

	v := &model.DatasetVersion{
		ID:            generateResourceID("dsv"),
		DatasetID:     d.ID,
		Version:       version,
		Format:        format,
		ObjectKey:     key,
		SHA256:        info.SHA256,
		SizeBytes:     info.Size,
		ChangeSummary: strings.TrimSpace(changeSummary),
		Status:        "ready",
		CreatedBy:     ownershipActor(l.ctx, ""),
	}

	// 二次读取对象做统计解析（MinIO 场景为一次额外 GET；内存实现零拷贝）
	reader, err := l.svcCtx.ObjectStore.GetObject(l.ctx, key)
	if err != nil {
		v.Status = "failed"
		v.Error = err.Error()
	} else {
		stats, schema, parseErr := parseDatasetStats(format, reader)
		reader.Close()
		if parseErr != nil {
			v.Status = "failed"
			v.Error = parseErr.Error()
		} else {
			v.Schema = schema
			v.Stats = stats
			v.RowCount = stats.RowCount
		}
	}
	if err := l.svcCtx.Store.CreateDatasetVersion(l.ctx, v); err != nil {
		// 版本落库失败时清理刚上传的对象，避免对象存储残留无元数据引用的孤儿文件。
		if l.svcCtx.ObjectStore != nil {
			_ = l.svcCtx.ObjectStore.DeleteObject(l.ctx, key)
		}
		if strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			return nil, fmt.Errorf("%w: 数据集 %s 版本号 %s 冲突，请重试", ErrConflict, d.ID, version)
		}
		return nil, err
	}
	if v.Status == "ready" {
		if err := l.svcCtx.Store.UpdateDatasetLatest(l.ctx, d.ID, version, v.RowCount, format); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// ListVersions 数据集全部版本（倒序）。
func (l *DatasetLogic) ListVersions(datasetID string, limit int) ([]*model.DatasetVersion, error) {
	if _, err := l.Get(datasetID); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.ListDatasetVersions(l.ctx, datasetID, limit)
}

// GetVersion 单个版本详情。
func (l *DatasetLogic) GetVersion(datasetID, version string) (*model.DatasetVersion, error) {
	if _, err := l.Get(datasetID); err != nil {
		return nil, err
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return nil, fmt.Errorf("%w: version is required", ErrInvalidArgument)
	}
	v, err := l.svcCtx.Store.GetDatasetVersion(l.ctx, datasetID, version)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: dataset version %s/%s", store.ErrNotFound, datasetID, version)
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// Preview 分页预览版本样本：从对象流式解析，跳过 offset 行取 limit 行（数据源为版本统计中的行数）。
func (l *DatasetLogic) Preview(datasetID, version string, offset, limit int) (*types.DatasetPreviewResp, error) {
	v, err := l.GetVersion(datasetID, version)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.ObjectStore == nil {
		return nil, ErrObjectStorageUnavailable
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > previewMaxLimit {
		limit = 20
	}
	reader, err := l.svcCtx.ObjectStore.GetObject(l.ctx, v.ObjectKey)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	rows, parseErr := readDatasetRows(v.Format, reader, offset, limit)
	resp := &types.DatasetPreviewResp{
		Total:  v.RowCount,
		Offset: offset,
		Limit:  limit,
		Rows:   rows,
	}
	if parseErr != nil {
		return nil, parseErr
	}
	// 列 Schema：优先用上传时推断结果；解析失败的历史版本回退为空列（行数据仍可展示）
	resp.Columns = make([]types.DatasetColumnDTO, 0, len(v.Schema))
	for _, c := range v.Schema {
		resp.Columns = append(resp.Columns, types.DatasetColumnDTO{Name: c.Name, Type: c.Type})
	}
	return resp, nil
}

// ---- 格式检测与对象键 ----

func isKnownDatasetFormat(format string) bool {
	switch format {
	case datasetFormatJSONL, datasetFormatCSV, datasetFormatParq:
		return true
	}
	return false
}

// detectDatasetFormat 由文件扩展名推断格式；扩展名不可识别时回退数据集已登记的格式。
func detectDatasetFormat(filename, registered string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(path.Base(filename)), "."))
	switch ext {
	case "jsonl", "json":
		return datasetFormatJSONL
	case "csv":
		return datasetFormatCSV
	case "parquet", "pq":
		return datasetFormatParq
	}
	return strings.ToLower(strings.TrimSpace(registered))
}

// datasetObjectPrefix 数据集对象键前缀（项目隔离：projects/{projectId}/datasets/{datasetId}/）
func datasetObjectPrefix(projectID, datasetID string) string {
	return fmt.Sprintf("projects/%s/datasets/%s/", pathProjectSegment(projectID), pathProjectSegment(datasetID))
}

// datasetObjectPrefix 已由上方定义占位（编译期防重复声明由编译器保证）
func datasetObjectKey(projectID, datasetID, version, filename string) string {
	return datasetObjectPrefix(projectID, datasetID) + pathSegment(version) + "/" + pathSegment(sanitizeObjectFilename(filename))
}

// validateObjectKey 校验对象键不含路径穿越（防 ../ 逃逸项目前缀）。
func validateObjectKey(key string) error {
	if strings.Contains(key, "..") || strings.HasPrefix(key, "/") {
		return fmt.Errorf("%w: invalid object key", ErrInvalidArgument)
	}
	return nil
}

// pathProjectSegment 清洗项目/数据集 ID 段：仅保留安全字符，防键注入。
func pathProjectSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "_"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

func pathSegment(s string) string { return pathProjectSegment(s) }

// sanitizeObjectFilename 对象键文件名段：取 basename 并仅保留安全字符。
func sanitizeObjectFilename(filename string) string {
	name := path.Base(strings.TrimSpace(filename))
	if name == "" || name == "." || name == "/" {
		return "data"
	}
	out := strings.Builder{}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == '~' {
			out.WriteRune(r)
		}
	}
	if out.Len() == 0 {
		return "data"
	}
	return out.String()
}

// ---- 统计解析（上传时一次写入；预览时按行流式读取）----

// labelColumnNames 常见标签列名（小写匹配第一个命中列）。
var labelColumnNames = map[string]bool{"label": true, "y": true, "target": true, "class": true, "tag": true}

// parseDatasetStats 流式解析统计：行数/列 Schema 推断/标签分布/缺失单元格/坏行样本。
func parseDatasetStats(format string, r io.Reader) (model.DatasetStats, []model.DatasetColumn, error) {
	switch format {
	case datasetFormatJSONL:
		return parseJSONLStats(r)
	case datasetFormatCSV:
		return parseCSVStats(r)
	}
	return model.DatasetStats{}, nil, fmt.Errorf("%w: unsupported format %q", ErrInvalidArgument, format)
}

// readDatasetRows 预览用：按行流式读取，跳过 offset 行取 limit 行（JSONL/CSV 统一行语义）。
func readDatasetRows(format string, r io.Reader, offset, limit int) ([]map[string]any, error) {
	switch format {
	case datasetFormatJSONL:
		return readJSONLRows(r, offset, limit)
	case datasetFormatCSV:
		return readCSVRows(r, offset, limit)
	}
	return nil, fmt.Errorf("%w: unsupported format %q", ErrInvalidArgument, format)
}

// parseJSONLStats 逐行 JSON 对象解析：坏行记样本（最多 invalidRowsCap），Schema 取首 N 行键并集推断类型。
func parseJSONLStats(r io.Reader) (model.DatasetStats, []model.DatasetColumn, error) {
	stats := model.DatasetStats{LabelDistribution: map[string]int{}}
	columns := []model.DatasetColumn{}
	states := map[string]*colTypeCount{}
	order := []string{}
	sampled := 0
	labelCol := "" // 首个命中的标签列名（空 = 无标签列）
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		trimmed := strings.TrimSpace(scanner.Text())
		if trimmed == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(trimmed), &row); err != nil {
			stats.InvalidRows = appendInvalidRow(stats.InvalidRows, line, "invalid json: "+err.Error())
			if len(stats.InvalidRows) >= invalidRowsCap {
				continue
			}
			continue
		}
		stats.RowCount++
		// 标签分布：首个命中的标签列（label/y/target/class/tag），全量行统计
		if labelCol == "" {
			if name, ok := firstLabelColumn(row); ok {
				labelCol = name
			}
		}
		if labelCol != "" {
			if v, ok := row[labelCol]; ok && !isNullish(v) {
				stats.LabelDistribution[stringify(v)]++
			}
		}
		if sampled < schemaSampleRows {
			sampled++
			// JSON 对象反序列化到 map 会丢失键顺序，按列名排序保证 Schema 顺序确定
			// （否则 map 遍历随机性会导致同一文件每次上传得到不同列序，预览/导出不稳定）。
			keys := make([]string, 0, len(row))
			for k := range row {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				v := row[k]
				st := states[k]
				if st == nil {
					st = &colTypeCount{}
					states[k] = st
					order = append(order, k)
					columns = append(columns, model.DatasetColumn{Name: k})
				}
				switch v.(type) {
				case float64, json.Number:
					st.number++
				case bool:
					st.boolT++
				case nil:
					st.nullT++
				default:
					st.strT++
				}
				if isNullish(v) {
					stats.MissingCount++
				}
			}
		} else {
			// 采样窗口外：仅累计缺失单元格（标签分布已在上方全量统计）
			for _, v := range row {
				if isNullish(v) {
					stats.MissingCount++
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return stats, columns, fmt.Errorf("read jsonl: %w", err)
	}
	// 空文件：无 Schema 可推断
	if len(order) == 0 {
		return stats, columns, nil
	}
	for i, name := range order {
		columns[i].Type = inferColumnType(states[name])
	}
	stats.ColumnCount = len(columns)
	return stats, columns, nil
}

// readJSONLRows 预览：跳过 offset 行取 limit 行。
func readJSONLRows(r io.Reader, offset, limit int) ([]map[string]any, error) {
	out := []map[string]any{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(scanner.Text()), &row); err != nil {
			return out, fmt.Errorf("line %d: invalid json: %w", len(out)+offset+1, err)
		}
		out = append(out, row)
		if len(out) >= limit {
			break
		}
	}
	return out, scanner.Err()
}

// parseCSVStats 表头 + 数据行：类型按首 N 行推断，坏行（字段数不齐）记样本。
func parseCSVStats(r io.Reader) (model.DatasetStats, []model.DatasetColumn, error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1 // 允许变长行，坏行由字段数不齐判定
	reader.LazyQuotes = true
	reader.ReuseRecord = false

	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return model.DatasetStats{}, nil, fmt.Errorf("%w: empty csv file", ErrInvalidArgument)
		}
		return model.DatasetStats{}, nil, fmt.Errorf("read csv header: %w", err)
	}
	stats := model.DatasetStats{LabelDistribution: map[string]int{}}
	columns := make([]model.DatasetColumn, 0, len(header))
	for _, h := range header {
		columns = append(columns, model.DatasetColumn{Name: strings.TrimSpace(h)})
	}
	states := make([]*colTypeCount, len(columns))
	sampled := 0
	labelIdx := -1 // 首个命中的标签列下标（-1 = 无标签列，仅采样窗口内探测）
	line := 1      // 表头占第 1 行
	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			stats.InvalidRows = appendInvalidRow(stats.InvalidRows, line+1, err.Error())
			if len(stats.InvalidRows) >= invalidRowsCap {
				break
			}
			continue
		}
		line++
		if len(rec) != len(columns) {
			stats.InvalidRows = appendInvalidRow(stats.InvalidRows, line,
				fmt.Sprintf("field count %d != header %d", len(rec), len(columns)))
			if len(stats.InvalidRows) >= invalidRowsCap {
				break
			}
			continue
		}
		stats.RowCount++
		if sampled < csvSampleRows {
			sampled++
			for i, cell := range rec {
				v := strings.TrimSpace(cell)
				if v == "" {
					stats.MissingCount++
					if states[i] == nil {
						states[i] = &colTypeCount{}
					}
					states[i].nullT++
					continue
				}
				if states[i] == nil {
					states[i] = &colTypeCount{}
				}
				st := states[i]
				switch {
				case isNumberString(v):
					st.number++
				case v == "true" || v == "false":
					st.boolT++
				default:
					st.strT++
				}
			}
			if labelIdx < 0 {
				if idx, ok := firstLabelColumnIndex(header); ok {
					labelIdx = idx
				}
			}
			if labelIdx >= 0 {
				if v := strings.TrimSpace(rec[labelIdx]); v != "" {
					stats.LabelDistribution[v]++
				}
			}
		}
	}
	for i := range columns {
		columns[i].Type = inferColumnType(states[i])
	}
	stats.ColumnCount = len(columns)
	return stats, columns, nil
}

// readCSVRows 预览：跳过 offset 数据行取 limit 行（表头不占行号）。
func readCSVRows(r io.Reader, offset, limit int) ([]map[string]any, error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read csv header: %w", err)
	}
	out := []map[string]any{}
	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		if offset > 0 {
			offset--
			continue
		}
		row := map[string]any{}
		for i, h := range header {
			if i < len(rec) {
				row[strings.TrimSpace(h)] = rec[i]
			}
		}
		out = append(out, row)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// colTypeCount 列类型采样计数（Schema 推断用）
type colTypeCount struct {
	number, boolT, nullT, strT int
}

// inferColumnType 由采样计数推断列类型：number > boolean > null(全空) > string。
func inferColumnType(st *colTypeCount) string {
	if st == nil {
		return "string"
	}
	total := st.number + st.boolT + st.nullT + st.strT
	if total == 0 {
		return "null"
	}
	switch {
	case st.number == total:
		return "number"
	case st.boolT == total:
		return "boolean"
	case st.nullT == total:
		return "null"
	default:
		return "string"
	}
}

func isNumberString(s string) bool {
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	return false
}

func isNullish(v any) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) == ""
}

func stringify(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func firstLabelColumn(row map[string]any) (string, bool) {
	for k := range row {
		if labelColumnNames[strings.ToLower(k)] {
			return k, true
		}
	}
	return "", false
}

func firstLabelColumnIndex(header []string) (int, bool) {
	for i, h := range header {
		if labelColumnNames[strings.ToLower(strings.TrimSpace(h))] {
			return i, true
		}
	}
	return -1, false
}

func appendInvalidRow(rows []model.DatasetInvalidRow, line int, reason string) []model.DatasetInvalidRow {
	if len(rows) >= invalidRowsCap {
		return rows
	}
	return append(rows, model.DatasetInvalidRow{Line: line, Reason: reason})
}
