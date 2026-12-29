package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// ExportLogic 导出工具集业务逻辑（批量/单独导出模型权重 + 实验数据 + 完整元数据/关系映射/归档包）
type ExportLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewExportLogic 创建 ExportLogic
func NewExportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExportLogic {
	return &ExportLogic{ctx: ctx, svcCtx: svcCtx}
}

// exportIDPattern 导出任务 ID 白名单：防止路径穿越（审计 P0-2）
var exportIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// exportRootDir 导出根目录：所有导出产物必须落在该目录下，可通过 EXPORT_ROOT_DIR 自定义。
func exportRootDir() string {
	if dir := strings.TrimSpace(os.Getenv("EXPORT_ROOT_DIR")); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
		return dir
	}
	root := filepath.Join(os.TempDir(), "mini-compute-exports")
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

// safeJoin 把用户提供的相对路径安全地拼到 root 下；拒绝绝对路径、空段与任何逃逸 root 的路径。
func safeJoin(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("empty path")
	}
	if strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("invalid NUL byte in path")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute path is not allowed")
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes export root")
	}
	full := filepath.Join(root, cleaned)
	r, err := filepath.Rel(root, full)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes export root")
	}
	return full, nil
}

// resolveExportPath 解析导出目标路径：允许导出根目录下的相对路径，或位于导出根目录内的绝对路径。
func resolveExportPath(root, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty path")
	}
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("invalid NUL byte in path")
	}
	if filepath.IsAbs(raw) {
		cleaned := filepath.Clean(raw)
		r, err := filepath.Rel(root, cleaned)
		if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("path escapes export root")
		}
		return cleaned, nil
	}
	return safeJoin(root, raw)
}

// Create 创建导出任务并异步执行
func (l *ExportLogic) Create(req types.CreateExportJobReq) (*model.ExportJob, error) {
	if len(req.TargetIDs) == 0 {
		return nil, fmt.Errorf("%w: targetIds is required", ErrInvalidArgument)
	}
	exportType := strings.ToLower(strings.TrimSpace(req.Type))
	if exportType != "model_version" && exportType != "experiment_data" && exportType != "batch" {
		return nil, fmt.Errorf("%w: type must be model_version, experiment_data or batch", ErrInvalidArgument)
	}
	format, _, err := normalizeExportFormat(req.Format)
	if err != nil {
		return nil, err
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if err := requireProjectScope(l.ctx, l.svcCtx.Store, projectID); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = generateResourceID("export")
	}
	if !exportIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: id must match [A-Za-z0-9_-]{1,64}", ErrInvalidArgument)
	}
	// S-02：复用已有导出任务 ID 时必须是调用方可访问的记录（SaveExportJob 为 upsert，不能覆盖他人任务）。
	if existing, err := l.svcCtx.Store.GetExportJob(l.ctx, id); err == nil && existing != nil {
		if err := requireResourceAccess(l.ctx, l.svcCtx.Store, existing.CreatedBy, existing.ProjectID, "export job "+id); err != nil {
			return nil, err
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if req.DestPath != "" {
		if _, err := resolveExportPath(exportRootDir(), req.DestPath); err != nil {
			return nil, fmt.Errorf("%w: destPath: %v", ErrInvalidArgument, err)
		}
	}
	// 去重并保序，限制单次导出目标数量，避免一次导出占用过多资源。
	targetIDs := make([]string, 0, len(req.TargetIDs))
	seen := map[string]struct{}{}
	for _, raw := range req.TargetIDs {
		tid := strings.TrimSpace(raw)
		if tid == "" {
			continue
		}
		if _, ok := seen[tid]; ok {
			continue
		}
		seen[tid] = struct{}{}
		targetIDs = append(targetIDs, tid)
	}
	if len(targetIDs) == 0 {
		return nil, fmt.Errorf("%w: targetIds is required", ErrInvalidArgument)
	}
	if len(targetIDs) > 200 {
		return nil, fmt.Errorf("%w: too many export targets (max 200)", ErrInvalidArgument)
	}
	// S-02：导出前逐一校验目标资源归属，禁止导出他人模型权重/实验数据。
	if err := l.requireExportTargetsAccess(exportType, targetIDs); err != nil {
		return nil, err
	}

	ej := &model.ExportJob{
		ID:        id,
		Type:      exportType,
		TargetIDs: targetIDs,
		Format:    format,
		DestPath:  strings.TrimSpace(req.DestPath),
		Status:    "pending",
		ProjectID: projectID,
		CreatedBy: ownershipActor(l.ctx, ""),
	}
	if err := l.svcCtx.Store.SaveExportJob(l.ctx, ej); err != nil {
		return nil, err
	}
	// 异步执行导出：复制快照避免与 handler 序列化产生数据竞争，使用独立 ctx 防止请求取消后任务中断（审计 P1-11）
	job := *ej
	job.TargetIDs = append([]string(nil), targetIDs...)
	baseCtx := context.WithoutCancel(l.ctx)
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 10*time.Minute)
		defer cancel()
		// P1-09：后台导出 goroutine 必须兜底 recover，panic 不能拖垮进程且要把失败落库
		defer func() {
			if r := recover(); r != nil {
				log.Printf("export job %s panic: %v", job.ID, r)
				job.Status = "failed"
				job.Error = fmt.Sprintf("export panic: %v", r)
				job.UpdatedAt = time.Now()
				if saveErr := l.saveExportState(ctx, &job); saveErr != nil {
					log.Printf("export job %s: save panic state: %v", job.ID, saveErr)
				}
			}
		}()
		l.executeExport(ctx, &job)
	}()
	return ej, nil
}

// requireExportTargetsAccess 校验导出目标对调用方可见（S-02）。不存在目标保持旧行为（任务执行期标记 missing），
// 存在但归属他人的目标直接 403，避免借导出读取跨租户模型权重/实验数据。
func (l *ExportLogic) requireExportTargetsAccess(exportType string, targetIDs []string) error {
	_, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if !restricted {
		return nil
	}
	var mvs map[string]*model.ModelVersion
	var eds map[string]*model.ExperimentData
	var err error
	switch exportType {
	case "model_version":
		mvs, err = l.svcCtx.Store.GetModelVersionsByIDs(l.ctx, targetIDs)
	case "experiment_data":
		eds, err = l.svcCtx.Store.GetExperimentDataByIDs(l.ctx, targetIDs)
	case "batch":
		mvs, err = l.svcCtx.Store.GetModelVersionsByIDs(l.ctx, targetIDs)
		if err == nil {
			eds, err = l.svcCtx.Store.GetExperimentDataByIDs(l.ctx, targetIDs)
		}
	}
	if err != nil {
		return err
	}
	for _, tid := range targetIDs {
		if mv := mvs[tid]; mv != nil {
			if err := requireResourceAccess(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID, "model version "+tid); err != nil {
				return err
			}
		}
		if ed := eds[tid]; ed != nil {
			if err := requireResourceAccess(l.ctx, l.svcCtx.Store, ed.CreatedBy, ed.ProjectID, "experiment data "+tid); err != nil {
				return err
			}
		}
	}
	return nil
}

// Get 按 id 查导出任务（S-02：校验归属/项目成员权限）
func (l *ExportLogic) Get(id string) (*model.ExportJob, error) {
	ej, err := l.svcCtx.Store.GetExportJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireResourceAccess(l.ctx, l.svcCtx.Store, ej.CreatedBy, ej.ProjectID, "export job "+id); err != nil {
		return nil, err
	}
	return ej, nil
}

// List 分页查询导出任务列表（S-02：非 admin 仅返回自己或所属项目下的任务）
func (l *ExportLogic) List(limit, offset int) ([]*model.ExportJob, error) {
	subject, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if restricted {
		return l.svcCtx.Store.ListExportJobsScoped(l.ctx, subject, limit, offset)
	}
	return l.svcCtx.Store.ListExportJobs(l.ctx, limit, offset)
}

// DownloadPath 返回已完成的导出归档文件路径与下载文件名（校验路径必须位于导出根目录内）。
func (l *ExportLogic) DownloadPath(id string) (string, string, error) {
	ej, err := l.Get(id)
	if err != nil {
		return "", "", err
	}
	if ej.Status != "completed" || strings.TrimSpace(ej.ResultPath) == "" {
		return "", "", fmt.Errorf("%w: export job is not completed", ErrInvalidArgument)
	}
	root := exportRootDir()
	abs, err := filepath.Abs(ej.ResultPath)
	if err != nil {
		return "", "", fmt.Errorf("%w: invalid export result path", ErrInvalidArgument)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("%w: export result path escapes export root", ErrInvalidArgument)
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return "", "", fmt.Errorf("%w: export archive file not found", store.ErrNotFound)
	}
	return abs, filepath.Base(abs), nil
}

// saveExportState 使用独立短超时上下文落库任务状态：即使导出主 ctx 已超时/取消，
// 最终状态（failed/completed）仍能写回，避免任务永久停留在 running（P1-09）。
func (l *ExportLogic) saveExportState(ctx context.Context, ej *model.ExportJob) error {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return l.svcCtx.Store.SaveExportJob(persistCtx, ej)
}

// executeExport 异步执行导出任务（生成元数据说明文件 + 归档权重 + 打包）
func (l *ExportLogic) executeExport(ctx context.Context, ej *model.ExportJob) {
	ej.Status = "running"
	if err := l.saveExportState(ctx, ej); err != nil {
		log.Printf("export job %s: save running state: %v", ej.ID, err)
	}

	resultPath, err := l.doExport(ctx, ej)
	if err != nil {
		ej.Status = "failed"
		ej.Error = err.Error()
		log.Printf("export job %s failed: %v", ej.ID, err)
	} else {
		ej.Status = "completed"
		ej.ResultPath = resultPath
		ej.Error = ""
	}
	ej.UpdatedAt = time.Now()
	if err := l.saveExportState(ctx, ej); err != nil {
		log.Printf("export job %s: save final state: %v", ej.ID, err)
	}
}

// exportBundle 导出数据集合（所有唯一模型版本、实验数据及关系边）。
type exportBundle struct {
	ModelsByID    map[string]*model.ModelVersion
	ModelOrder    []*model.ModelVersion
	EDByID        map[string]*model.ExperimentData
	EDOrder       []*model.ExperimentData
	RelationsByED map[string][]*model.ExperimentLineageEdge
	MissingIDs    []string
}

type exportWeightInfo struct {
	Included bool
	File     string
	Note     string
}

// doExport 执行实际导出逻辑：收集全链路元数据、复制权重、生成关系映射表并打包为 zip/tar/tar.gz。
func (l *ExportLogic) doExport(ctx context.Context, ej *model.ExportJob) (string, error) {
	root := exportRootDir()
	exportDir, err := safeJoin(root, ej.ID)
	if err != nil {
		return "", fmt.Errorf("invalid export id: %w", err)
	}
	if err := os.MkdirAll(exportDir, 0750); err != nil {
		return "", fmt.Errorf("create export dir: %w", err)
	}
	// 清理上一次同 ID 的临时打包目录，避免旧文件混入新归档。
	stagingDir := filepath.Join(exportDir, "package")
	if err := os.RemoveAll(stagingDir); err != nil {
		return "", fmt.Errorf("clean staging dir: %w", err)
	}
	if err := os.MkdirAll(stagingDir, 0750); err != nil {
		return "", fmt.Errorf("create staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	bundle, err := l.collectExportBundle(ctx, ej)
	if err != nil {
		return "", err
	}
	if len(bundle.ModelsByID) == 0 && len(bundle.EDByID) == 0 {
		return "", fmt.Errorf("no export target found for ids: %s", strings.Join(toStringSlice(ej.TargetIDs), ", "))
	}

	// 1. 复制模型权重与实验数据权重到打包目录。
	modelWeights := map[string]exportWeightInfo{}
	for _, mv := range bundle.ModelOrder {
		info := copyWeightIntoStaging(mv.WeightArchivePath, mv.WeightPath, filepath.Join("weights", "models", sanitizePathSegment(mv.ModelName), sanitizePathSegment(mv.Version)), stagingDir)
		modelWeights[mv.ID] = info
	}
	edWeights := map[string]exportWeightInfo{}
	for _, ed := range bundle.EDOrder {
		linkedWeight, hasLinked := exportWeightInfo{}, false
		if ed.ModelVersionID != "" {
			linkedWeight, hasLinked = modelWeights[ed.ModelVersionID]
		}
		if strings.TrimSpace(ed.WeightPath) != "" && localWeightPath(ed.WeightPath) != "" {
			info := copyWeightIntoStaging("", ed.WeightPath, filepath.Join("weights", "experiment-data", sanitizePathSegment(ed.DataVersion)), stagingDir)
			edWeights[ed.ID] = info
			continue
		}
		if hasLinked && linkedWeight.Included {
			edWeights[ed.ID] = exportWeightInfo{Included: true, File: linkedWeight.File, Note: "复用关联模型版本权重"}
			continue
		}
		note := "实验数据未提供可读取的本地权重路径"
		if isExternalWeightPath(ed.WeightPath) {
			note = "权重为外部 URI，导出包仅记录路径引用：" + ed.WeightPath
		}
		edWeights[ed.ID] = exportWeightInfo{Included: false, Note: note}
	}

	// 2. 构建 metadata.json / relation_map.json / README.md / 单实验配置目录。
	metadata := l.buildExportMetadata(ej, bundle, modelWeights, edWeights)
	metaJSON, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal metadata: %w", err)
	}
	metaPath := filepath.Join(stagingDir, "metadata.json")
	if err := os.WriteFile(metaPath, metaJSON, 0600); err != nil {
		return "", fmt.Errorf("write metadata: %w", err)
	}
	// 在导出任务目录保留一份 metadata.json 方便不下载归档也能快速查看。
	if err := os.WriteFile(filepath.Join(exportDir, "metadata.json"), metaJSON, 0600); err != nil {
		return "", fmt.Errorf("write export metadata copy: %w", err)
	}

	relationRows := l.buildRelationRows(bundle)
	relationJSON, err := json.MarshalIndent(map[string]any{
		"schemaVersion": "2.0",
		"exportId":      ej.ID,
		"generatedAt":   time.Now().Format(time.RFC3339),
		"relations":     relationRows,
	}, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal relation map: %w", err)
	}
	if err := os.WriteFile(filepath.Join(stagingDir, "relation_map.json"), relationJSON, 0600); err != nil {
		return "", fmt.Errorf("write relation map: %w", err)
	}
	if err := os.WriteFile(filepath.Join(stagingDir, "README.md"), []byte(buildExportReadme(ej, bundle, modelWeights, edWeights)), 0600); err != nil {
		return "", fmt.Errorf("write export readme: %w", err)
	}
	for _, ed := range bundle.EDOrder {
		dir := filepath.Join(stagingDir, "experiment-data", sanitizePathSegment(ed.DataVersion))
		if err := writeJSONFile(filepath.Join(dir, "hyperparams.json"), ed.Hyperparams); err != nil {
			return "", err
		}
		if err := writeJSONFile(filepath.Join(dir, "training_env.json"), ed.TrainingEnv); err != nil {
			return "", err
		}
		if err := writeJSONFile(filepath.Join(dir, "metrics.json"), ed.Metrics); err != nil {
			return "", err
		}
	}

	// 3. 打包为指定格式。
	_, ext, _ := normalizeExportFormat(ej.Format)
	archiveName := ej.ID + ext
	archivePath := filepath.Join(exportDir, archiveName)
	if err := createExportArchive(ej.Format, stagingDir, archivePath); err != nil {
		return "", err
	}

	// 4. 指定自定义输出目录时，把归档复制到导出根目录下的目标子目录。
	resultPath := archivePath
	if strings.TrimSpace(ej.DestPath) != "" {
		destPath, err := resolveExportPath(root, ej.DestPath)
		if err != nil {
			return "", fmt.Errorf("invalid destPath: %w", err)
		}
		if err := os.MkdirAll(destPath, 0750); err != nil {
			return "", fmt.Errorf("create dest dir: %w", err)
		}
		finalArchive := filepath.Join(destPath, archiveName)
		if err := copyFileAtomic(archivePath, finalArchive); err != nil {
			return "", fmt.Errorf("copy export archive to destPath: %w", err)
		}
		if err := os.WriteFile(filepath.Join(destPath, ej.ID+".metadata.json"), metaJSON, 0600); err != nil {
			return "", fmt.Errorf("copy metadata to destPath: %w", err)
		}
		resultPath = finalArchive
	}
	return resultPath, nil
}

func (l *ExportLogic) collectExportBundle(ctx context.Context, ej *model.ExportJob) (*exportBundle, error) {
	ids := toStringSlice(ej.TargetIDs)
	b := &exportBundle{
		ModelsByID:    map[string]*model.ModelVersion{},
		EDByID:        map[string]*model.ExperimentData{},
		RelationsByED: map[string][]*model.ExperimentLineageEdge{},
	}
	addModel := func(mv *model.ModelVersion) {
		if mv == nil {
			return
		}
		if _, exists := b.ModelsByID[mv.ID]; !exists {
			b.ModelsByID[mv.ID] = mv
			b.ModelOrder = append(b.ModelOrder, mv)
		}
	}
	addED := func(ed *model.ExperimentData) {
		if ed == nil {
			return
		}
		if _, exists := b.EDByID[ed.ID]; !exists {
			b.EDByID[ed.ID] = ed
			b.EDOrder = append(b.EDOrder, ed)
		}
	}
	switch ej.Type {
	case "model_version":
		mvs, err := l.svcCtx.Store.GetModelVersionsByIDs(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("get model versions for export: %w", err)
		}
		for _, id := range ids {
			if mv := mvs[id]; mv != nil {
				addModel(mv)
			} else {
				b.MissingIDs = append(b.MissingIDs, id)
			}
		}
	case "experiment_data":
		eds, err := l.svcCtx.Store.GetExperimentDataByIDs(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("get experiment data for export: %w", err)
		}
		for _, id := range ids {
			if ed := eds[id]; ed != nil {
				addED(ed)
			} else {
				b.MissingIDs = append(b.MissingIDs, id)
			}
		}
	case "batch":
		mvs, err := l.svcCtx.Store.GetModelVersionsByIDs(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("get model versions for batch export: %w", err)
		}
		eds, err := l.svcCtx.Store.GetExperimentDataByIDs(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("get experiment data for batch export: %w", err)
		}
		for _, id := range ids {
			if mv := mvs[id]; mv != nil {
				addModel(mv)
				continue
			}
			if ed := eds[id]; ed != nil {
				addED(ed)
				continue
			}
			b.MissingIDs = append(b.MissingIDs, id)
		}
	default:
		return nil, fmt.Errorf("unknown export type: %s", ej.Type)
	}

	// 关联模型版本（实验数据导出/批量导出时补齐 modelVersion 完整信息）。
	linkedIDs := []string{}
	for _, ed := range b.EDOrder {
		if ed.ModelVersionID == "" {
			continue
		}
		if _, ok := b.ModelsByID[ed.ModelVersionID]; !ok {
			linkedIDs = append(linkedIDs, ed.ModelVersionID)
		}
	}
	if len(linkedIDs) > 0 {
		mvs, err := l.svcCtx.Store.GetModelVersionsByIDs(ctx, linkedIDs)
		if err != nil {
			log.Printf("export %s: get linked model versions: %v", ej.ID, err)
		} else {
			for _, id := range linkedIDs {
				mv := mvs[id]
				if mv == nil {
					continue
				}
				// S-02：关联模型补全也需遵守租户可见性，避免历史跨租户关联借导出包泄露他人模型信息/权重。
				if allowed, accessErr := actorCanAccessResource(ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID); accessErr != nil || !allowed {
					log.Printf("export %s: skip linked model version %s due to access check (err=%v)", ej.ID, id, accessErr)
					continue
				}
				addModel(mv)
			}
		}
	}
	// 查询实验数据关系映射边。
	for _, ed := range b.EDOrder {
		edges, err := l.svcCtx.Store.ListExperimentLineage(ctx, ed.ID)
		if err != nil {
			log.Printf("export %s: list lineage for %s: %v", ej.ID, ed.ID, err)
			continue
		}
		b.RelationsByED[ed.ID] = edges
	}
	return b, nil
}

func (l *ExportLogic) buildExportMetadata(ej *model.ExportJob, b *exportBundle, modelWeights map[string]exportWeightInfo, edWeights map[string]exportWeightInfo) map[string]any {
	items := []map[string]any{}
	for _, rawID := range toStringSlice(ej.TargetIDs) {
		if mv := b.ModelsByID[rawID]; mv != nil {
			if ej.Type == "batch" || ej.Type == "model_version" {
				// 批量/模型导出：按目标 ID 顺序输出模型条目；实验数据导出时为关联模型，不放入 items。
				if ej.Type == "model_version" || ej.Type == "batch" {
					items = append(items, buildModelMetadata(mv, modelWeights[mv.ID]))
					continue
				}
			}
		}
		if ed := b.EDByID[rawID]; ed != nil {
			linked := b.ModelsByID[ed.ModelVersionID]
			var linkedMeta map[string]any
			if linked != nil {
				linkedMeta = buildModelMetadata(linked, modelWeights[linked.ID])
			}
			items = append(items, buildExperimentDataMetadata(ed, linkedMeta, b.RelationsByED[ed.ID], edWeights[ed.ID]))
		}
	}
	// 实验数据导出时，把关联模型版本也作为附属清单输出，方便接收方核对模型信息。
	linkedModels := []map[string]any{}
	if ej.Type == "experiment_data" {
		seen := map[string]struct{}{}
		for _, ed := range b.EDOrder {
			if ed.ModelVersionID == "" {
				continue
			}
			if _, ok := seen[ed.ModelVersionID]; ok {
				continue
			}
			seen[ed.ModelVersionID] = struct{}{}
			if mv := b.ModelsByID[ed.ModelVersionID]; mv != nil {
				linkedModels = append(linkedModels, buildModelMetadata(mv, modelWeights[mv.ID]))
			}
		}
	}
	meta := map[string]any{
		"schemaVersion": "2.0",
		"exportId":      ej.ID,
		"type":          ej.Type,
		"targetIds":     toStringSlice(ej.TargetIDs),
		"format":        ej.Format,
		"exportedAt":    time.Now().Format(time.RFC3339),
		"summary": map[string]any{
			"exportedItemCount":   len(items),
			"modelVersionCount":   len(b.ModelsByID),
			"experimentDataCount": len(b.EDByID),
			"missingTargetIds":    b.MissingIDs,
		},
		"items":       items,
		"relationMap": l.buildRelationRows(b),
		"archiveLayout": map[string]any{
			"metadata":    "metadata.json",
			"relationMap": "relation_map.json",
			"weights":     "weights/（本地可读取权重自动复制；外部 URI 仅保留元数据引用）",
			"experiments": "experiment-data/<dataVersion>/（hyperparams/training_env/metrics）",
		},
	}
	if len(linkedModels) > 0 {
		meta["linkedModelVersions"] = linkedModels
	}
	if len(b.MissingIDs) > 0 {
		meta["missingTargetIds"] = b.MissingIDs
	}
	return meta
}

func buildModelMetadata(mv *model.ModelVersion, winfo exportWeightInfo) map[string]any {
	return map[string]any{
		"type":              "model_version",
		"id":                mv.ID,
		"modelName":         mv.ModelName,
		"version":           mv.Version,
		"trainingJobId":     mv.TrainingJobID,
		"weightPath":        mv.WeightPath,
		"weightArchivePath": mv.WeightArchivePath,
		"weightSha256":      mv.WeightSHA256,
		"weightSize":        mv.WeightSize,
		"archiveStatus":     mv.ArchiveStatus,
		"metrics":           mv.Metrics,
		"hyperparams":       mv.Hyperparams,
		"ablationGroup":     mv.AblationGroup,
		"ablationVars":      mv.AblationVars,
		"baselineVersionId": mv.BaselineVersionID,
		"experimentBatch":   mv.ExperimentBatch,
		"iteration":         mv.Iteration,
		"experimenter":      mv.Experimenter,
		"description":       mv.Description,
		"createdAt":         mv.CreatedAt,
		"weightIncluded":    winfo.Included,
		"weightFile":        winfo.File,
		"weightNote":        winfo.Note,
	}
}

func buildExperimentDataMetadata(ed *model.ExperimentData, linkedModel map[string]any, edges []*model.ExperimentLineageEdge, winfo exportWeightInfo) map[string]any {
	relations := []map[string]any{}
	for _, e := range edges {
		relations = append(relations, map[string]any{
			"sourceType": e.SourceType,
			"sourceId":   e.SourceID,
			"relation":   e.Relation,
			"metadata":   e.Metadata,
		})
	}
	return map[string]any{
		"type":                 "experiment_data",
		"id":                   ed.ID,
		"dataVersion":          ed.DataVersion,
		"sourceDataset":        ed.SourceDataset,
		"sourceDatasetVersion": ed.SourceDatasetVersion,
		"modelVersionId":       ed.ModelVersionID,
		"weightPath":           ed.WeightPath,
		"hyperparams":          ed.Hyperparams,
		"trainingEnv":          ed.TrainingEnv,
		"experimenter":         ed.Experimenter,
		"metrics":              ed.Metrics,
		"experimentBatch":      ed.ExperimentBatch,
		"trainingJobId":        ed.TrainingJobID,
		"codeVersion":          ed.CodeVersion,
		"description":          ed.Description,
		"createdAt":            ed.CreatedAt,
		"modelVersion":         linkedModel,
		"lineage":              relations,
		"weightIncluded":       winfo.Included,
		"weightFile":           winfo.File,
		"weightNote":           winfo.Note,
	}
}

// buildRelationRows 构建实验数据关系映射表（每行对应一份实验数据版本及其全链路关联）。
func (l *ExportLogic) buildRelationRows(b *exportBundle) []map[string]any {
	rows := []map[string]any{}
	for _, ed := range b.EDOrder {
		mv := b.ModelsByID[ed.ModelVersionID]
		row := map[string]any{
			"experimentDataId":     ed.ID,
			"dataVersion":          ed.DataVersion,
			"sourceDataset":        ed.SourceDataset,
			"sourceDatasetVersion": ed.SourceDatasetVersion,
			"modelVersionId":       ed.ModelVersionID,
			"weightPath":           ed.WeightPath,
			"hyperparams":          ed.Hyperparams,
			"trainingEnv":          ed.TrainingEnv,
			"experimenter":         ed.Experimenter,
			"metrics":              ed.Metrics,
			"experimentBatch":      ed.ExperimentBatch,
			"trainingJobId":        ed.TrainingJobID,
			"codeVersion":          ed.CodeVersion,
		}
		if mv != nil {
			row["modelName"] = mv.ModelName
			row["modelVersion"] = mv.Version
			row["modelWeightPath"] = mv.WeightPath
			row["modelWeightArchivePath"] = mv.WeightArchivePath
			row["modelMetrics"] = mv.Metrics
			row["modelHyperparams"] = mv.Hyperparams
		}
		relations := []map[string]any{}
		for _, e := range b.RelationsByED[ed.ID] {
			relations = append(relations, map[string]any{
				"sourceType": e.SourceType, "sourceId": e.SourceID, "relation": e.Relation,
			})
		}
		row["lineage"] = relations
		rows = append(rows, row)
	}
	return rows
}

func buildExportReadme(ej *model.ExportJob, b *exportBundle, modelWeights map[string]exportWeightInfo, edWeights map[string]exportWeightInfo) string {
	includedModels := 0
	for _, info := range modelWeights {
		if info.Included {
			includedModels++
		}
	}
	includedED := 0
	for _, info := range edWeights {
		if info.Included {
			includedED++
		}
	}
	var sb strings.Builder
	sb.WriteString("# 实验与模型导出包说明\n\n")
	sb.WriteString(fmt.Sprintf("- 导出任务 ID：`%s`\n", ej.ID))
	sb.WriteString(fmt.Sprintf("- 导出类型：`%s`\n", ej.Type))
	sb.WriteString(fmt.Sprintf("- 归档格式：`%s`\n", ej.Format))
	sb.WriteString(fmt.Sprintf("- 模型版本数：%d（其中包含本地权重文件 %d 个）\n", len(b.ModelsByID), includedModels))
	sb.WriteString(fmt.Sprintf("- 实验数据版本数：%d（其中包含本地权重文件 %d 个）\n\n", len(b.EDByID), includedED))
	sb.WriteString("## 目录结构\n\n")
	sb.WriteString("- `metadata.json`：完整元数据（模型版本、实验数据、超参数、训练环境、指标、权重归档/包含情况）。\n")
	sb.WriteString("- `relation_map.json`：实验关系映射表（数据版本 ↔ 来源数据集 ↔ 模型版本 ↔ 权重 ↔ 超参数 ↔ 实验批次/人员）。\n")
	sb.WriteString("- `weights/models/<模型名>/<版本>/`：本地可读取的模型权重归档文件。\n")
	sb.WriteString("- `weights/experiment-data/<数据版本>/`：实验数据自带的本地权重文件。\n")
	sb.WriteString("- `experiment-data/<数据版本>/`：该版本实验的超参数、训练环境与指标 JSON。\n\n")
	sb.WriteString("## 说明\n\n")
	sb.WriteString("- 若权重为 `s3://` / `http://` 等外部 URI，或原始本地路径在导出机上不存在，则不会复制权重文件，`metadata.json` 中 `weightIncluded=false` 且保留原始路径与说明。\n")
	sb.WriteString("- 同一导出任务中未找到的目标 ID 记录在 `metadata.json` 的 `missingTargetIds` 中。\n")
	return sb.String()
}

func isExternalWeightPath(p string) bool {
	low := strings.ToLower(strings.TrimSpace(p))
	return strings.HasPrefix(low, "s3://") || strings.HasPrefix(low, "http://") ||
		strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "minio://")
}

// localWeightPath 返回可读取的本地权重绝对路径；外部 URI、越权路径、符号链接、
// 非法后缀或文件不存在时返回空（与归档逻辑共用同一沙箱校验，防止导出泄漏任意文件）。
func localWeightPath(raw string) string {
	abs, err := resolveSafeLocalWeightPath(raw)
	if err != nil {
		return ""
	}
	return abs
}

// copyWeightIntoStaging 优先使用归档路径，其次原始路径，把可读取权重复制到打包目录。
func copyWeightIntoStaging(archivePath, weightPath, relDir, stagingDir string) exportWeightInfo {
	for _, candidate := range []string{archivePath, weightPath} {
		local := localWeightPath(candidate)
		if local == "" {
			continue
		}
		name := sanitizePathSegment(filepath.Base(local))
		relFile := filepath.ToSlash(filepath.Join(relDir, name))
		dst := filepath.Join(stagingDir, filepath.FromSlash(relFile))
		if err := copyFileAtomic(local, dst); err != nil {
			log.Printf("copy weight %s to export: %v", candidate, err)
			continue
		}
		return exportWeightInfo{Included: true, File: relFile}
	}
	if isExternalWeightPath(weightPath) || isExternalWeightPath(archivePath) {
		src := weightPath
		if strings.TrimSpace(src) == "" {
			src = archivePath
		}
		return exportWeightInfo{Included: false, Note: "权重为外部 URI，导出包仅记录路径引用：" + src}
	}
	if strings.TrimSpace(weightPath) != "" || strings.TrimSpace(archivePath) != "" {
		src := weightPath
		if strings.TrimSpace(src) == "" {
			src = archivePath
		}
		return exportWeightInfo{Included: false, Note: "权重文件在导出机上不可读取：" + src}
	}
	return exportWeightInfo{Included: false, Note: "未提供权重路径"}
}

func writeJSONFile(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return fmt.Errorf("create json dir: %w", err)
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", path, err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// toStringSlice 将 any 类型的 TargetIDs 转为 []string
func toStringSlice(v any) []string {
	if v == nil {
		return nil
	}
	if ids, ok := v.([]string); ok {
		return ids
	}
	if ids, ok := v.([]any); ok {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if s, ok := id.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	// 尝试 JSON 反序列化
	raw, _ := json.Marshal(v)
	var ids []string
	if err := json.Unmarshal(raw, &ids); err == nil {
		return ids
	}
	return nil
}
