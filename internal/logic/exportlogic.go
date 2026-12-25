package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// ExportLogic 导出工具集业务逻辑（批量/单独导出模型权重 + 实验数据）
type ExportLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewExportLogic 创建 ExportLogic
func NewExportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExportLogic {
	return &ExportLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建导出任务并异步执行
func (l *ExportLogic) Create(req types.CreateExportJobReq) (*model.ExportJob, error) {
	if req.ID == "" || req.Type == "" || len(req.TargetIDs) == 0 {
		return nil, fmt.Errorf("id, type and targetIds are required")
	}
	format := req.Format
	if format == "" {
		format = "zip"
	}
	ej := &model.ExportJob{
		ID:        req.ID,
		Type:      req.Type,
		TargetIDs: req.TargetIDs,
		Format:    format,
		DestPath:  req.DestPath,
		Status:    "pending",
	}
	if err := l.svcCtx.Store.SaveExportJob(l.ctx, ej); err != nil {
		return nil, err
	}
	// 异步执行导出
	go l.executeExport(ej)
	return ej, nil
}

// Get 按 id 查导出任务
func (l *ExportLogic) Get(id string) (*model.ExportJob, error) {
	return l.svcCtx.Store.GetExportJob(l.ctx, id)
}

// List 分页查询导出任务列表
func (l *ExportLogic) List(limit, offset int) ([]*model.ExportJob, error) {
	return l.svcCtx.Store.ListExportJobs(l.ctx, limit, offset)
}

// executeExport 异步执行导出任务（生成元数据说明文件 + 打包）
func (l *ExportLogic) executeExport(ej *model.ExportJob) {
	ej.Status = "running"
	_ = l.svcCtx.Store.SaveExportJob(l.ctx, ej)

	resultPath, err := l.doExport(ej)
	if err != nil {
		ej.Status = "failed"
		ej.Error = err.Error()
		log.Printf("export job %s failed: %v", ej.ID, err)
	} else {
		ej.Status = "completed"
		ej.ResultPath = resultPath
	}
	ej.UpdatedAt = time.Now()
	_ = l.svcCtx.Store.SaveExportJob(l.ctx, ej)
}

// doExport 执行实际导出逻辑
func (l *ExportLogic) doExport(ej *model.ExportJob) (string, error) {
	// 确定导出目录
	exportDir := filepath.Join(os.TempDir(), "mini-compute-exports", ej.ID)
	if err := os.MkdirAll(exportDir, 0755); err != nil {
		return "", fmt.Errorf("create export dir: %w", err)
	}

	// 根据类型收集元数据
	metadata := map[string]any{
		"type":       ej.Type,
		"targetIds":  ej.TargetIDs,
		"format":     ej.Format,
		"exportedAt": time.Now().Format(time.RFC3339),
	}

	switch ej.Type {
	case "model_version":
		ids := toStringSlice(ej.TargetIDs)
		metadata["items"] = l.collectModelVersionMetadata(ids)
	case "experiment_data":
		ids := toStringSlice(ej.TargetIDs)
		metadata["items"] = l.collectExperimentDataMetadata(ids)
	case "batch":
		ids := toStringSlice(ej.TargetIDs)
		metadata["items"] = l.collectBatchMetadata(ids)
	default:
		return "", fmt.Errorf("unknown export type: %s", ej.Type)
	}

	// 写入元数据说明文件
	metaPath := filepath.Join(exportDir, "metadata.json")
	metaJSON, _ := json.MarshalIndent(metadata, "", "  ")
	if err := os.WriteFile(metaPath, metaJSON, 0644); err != nil {
		return "", fmt.Errorf("write metadata: %w", err)
	}

	// 如果有目标路径，使用它；否则用临时目录
	resultPath := exportDir
	if ej.DestPath != "" {
		resultPath = ej.DestPath
		if err := os.MkdirAll(resultPath, 0755); err != nil {
			return "", fmt.Errorf("create dest dir: %w", err)
		}
		// 复制元数据文件到目标路径
		copyPath := filepath.Join(resultPath, "metadata.json")
		if err := os.WriteFile(copyPath, metaJSON, 0644); err != nil {
			return "", fmt.Errorf("copy metadata: %w", err)
		}
	}

	return resultPath, nil
}

// collectModelVersionMetadata 收集模型版本元数据
func (l *ExportLogic) collectModelVersionMetadata(ids []string) []map[string]any {
	items := []map[string]any{}
	for _, id := range ids {
		mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, id)
		if err != nil {
			log.Printf("get model version %s for export: %v", id, err)
			continue
		}
		items = append(items, map[string]any{
			"id":            mv.ID,
			"modelName":     mv.ModelName,
			"version":       mv.Version,
			"weightPath":    mv.WeightPath,
			"metrics":       mv.Metrics,
			"hyperparams":   mv.Hyperparams,
			"ablationGroup": mv.AblationGroup,
			"experimenter":  mv.Experimenter,
			"description":   mv.Description,
			"createdAt":     mv.CreatedAt,
		})
	}
	return items
}

// collectExperimentDataMetadata 收集实验数据元数据
func (l *ExportLogic) collectExperimentDataMetadata(ids []string) []map[string]any {
	items := []map[string]any{}
	for _, id := range ids {
		ed, err := l.svcCtx.Store.GetExperimentData(l.ctx, id)
		if err != nil {
			log.Printf("get experiment data %s for export: %v", id, err)
			continue
		}
		items = append(items, map[string]any{
			"id":             ed.ID,
			"dataVersion":    ed.DataVersion,
			"sourceDataset":  ed.SourceDataset,
			"modelVersionId": ed.ModelVersionID,
			"weightPath":     ed.WeightPath,
			"hyperparams":    ed.Hyperparams,
			"trainingEnv":    ed.TrainingEnv,
			"experimenter":   ed.Experimenter,
			"metrics":        ed.Metrics,
			"description":    ed.Description,
			"createdAt":      ed.CreatedAt,
		})
	}
	return items
}

// collectBatchMetadata 收集批量导出元数据（混合类型）
func (l *ExportLogic) collectBatchMetadata(ids []string) []map[string]any {
	items := []map[string]any{}
	for _, id := range ids {
		// 先尝试模型版本
		if mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, id); err == nil {
			items = append(items, map[string]any{
				"type":        "model_version",
				"id":          mv.ID,
				"modelName":   mv.ModelName,
				"version":     mv.Version,
				"weightPath":  mv.WeightPath,
				"metrics":     mv.Metrics,
				"hyperparams": mv.Hyperparams,
			})
			continue
		}
		// 再尝试实验数据
		if ed, err := l.svcCtx.Store.GetExperimentData(l.ctx, id); err == nil {
			items = append(items, map[string]any{
				"type":           "experiment_data",
				"id":             ed.ID,
				"dataVersion":    ed.DataVersion,
				"modelVersionId": ed.ModelVersionID,
				"weightPath":     ed.WeightPath,
				"hyperparams":    ed.Hyperparams,
				"metrics":        ed.Metrics,
			})
			continue
		}
		log.Printf("export target %s not found in any type", id)
	}
	return items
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
