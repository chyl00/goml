package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"base/internal/store"
	"base/internal/svc"
)

// trainingDatasetSnapshot 训练任务提交时固化的数据集版本快照。
// 提交后即使数据集后续发布新版本，作业重试/克隆仍使用同一对象路径与 SHA-256。
type trainingDatasetSnapshot struct {
	ID        string
	Version   string
	Bucket    string
	ObjectKey string
	SHA256    string
}

// resolveTrainingDataset 解析训练请求的数据集与版本：
//   - 优先使用显式 datasetId/datasetVersion，其次兼容 config YAML 中的 dataset_id/dataset_version；
//   - 未指定版本时取数据集的最新版本（latestVersion）；
//   - 只接受平台已登记且状态为 ready 的数据集版本，返回对象路径快照供 worker 注入容器环境变量。
func resolveTrainingDataset(ctx context.Context, svcCtx *svc.ServiceContext, cfg map[string]any, datasetID, datasetVersion string) (*trainingDatasetSnapshot, error) {
	datasetID = strings.TrimSpace(datasetID)
	datasetVersion = strings.TrimSpace(datasetVersion)
	if datasetID == "" {
		datasetID = strings.TrimSpace(configStringValue(cfg, "dataset_id"))
	}
	if datasetVersion == "" {
		datasetVersion = strings.TrimSpace(configStringValue(cfg, "dataset_version"))
	}
	if datasetID == "" {
		if datasetVersion != "" {
			return nil, fmt.Errorf("%w: datasetVersion requires datasetId", ErrInvalidArgument)
		}
		return nil, nil
	}
	d, err := svcCtx.Store.GetDataset(ctx, datasetID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: dataset %q not found; 请从「数据集管理」选择已注册数据集", ErrInvalidArgument, datasetID)
	}
	if err != nil {
		return nil, err
	}
	if err := requireResourceAccess(ctx, svcCtx.Store, d.CreatedBy, d.ProjectID, "dataset "+d.ID); err != nil {
		return nil, err
	}
	if datasetVersion == "" {
		datasetVersion = strings.TrimSpace(d.LatestVersion)
	}
	if datasetVersion == "" {
		return nil, fmt.Errorf("%w: dataset %s has no uploaded version", ErrInvalidArgument, d.ID)
	}
	v, err := svcCtx.Store.GetDatasetVersion(ctx, d.ID, datasetVersion)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: dataset %s version %q not found", ErrInvalidArgument, d.ID, datasetVersion)
	}
	if err != nil {
		return nil, err
	}
	if v.Status != "ready" {
		return nil, fmt.Errorf("%w: dataset %s version %s is not ready (status=%s)", ErrInvalidArgument, d.ID, datasetVersion, v.Status)
	}
	if strings.TrimSpace(v.ObjectKey) == "" {
		return nil, fmt.Errorf("%w: dataset %s version %s has empty object key", ErrInvalidArgument, d.ID, datasetVersion)
	}
	return &trainingDatasetSnapshot{
		ID:        d.ID,
		Version:   v.Version,
		Bucket:    trainingDatasetBucket(svcCtx.Config),
		ObjectKey: v.ObjectKey,
		SHA256:    v.SHA256,
	}, nil
}

// configStringValue 从已解析的 YAML map 中取字符串/标量值（nil 或空返回空串）。
func configStringValue(cfg map[string]any, key string) string {
	if len(cfg) == 0 {
		return ""
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
