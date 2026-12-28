package mlflow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// InputTag 是 MLflow dataset input 的附加标签。
type InputTag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// DatasetInput 对应 MLflow 2.17 runs/log-inputs 的 dataset 描述（用于记录训练数据血缘）。
type DatasetInput struct {
	Name       string     `json:"name"`
	Digest     string     `json:"digest"`
	SourceType string     `json:"source_type"`
	Source     string     `json:"source"`
	Tags       []InputTag `json:"tags,omitempty"`
}

// LogInputs 向指定 Run 记录数据集输入（MLflow 2.17: POST /api/2.0/mlflow/runs/log-inputs）。
func (c *Client) LogInputs(ctx context.Context, runID string, datasets []DatasetInput) error {
	if runID == "" {
		return errors.New("run_id is required")
	}
	if len(datasets) == 0 {
		return errors.New("datasets must not be empty")
	}
	payload := make([]map[string]any, 0, len(datasets))
	for _, ds := range datasets {
		if ds.Name == "" || ds.Digest == "" || ds.SourceType == "" || ds.Source == "" {
			return errors.New("dataset input requires name, digest, source_type and source")
		}
		entry := map[string]any{
			"name":        ds.Name,
			"digest":      ds.Digest,
			"source_type": ds.SourceType,
			"source":      ds.Source,
		}
		if len(ds.Tags) > 0 {
			tags := make([]map[string]string, 0, len(ds.Tags))
			for _, tag := range ds.Tags {
				tags = append(tags, map[string]string{"key": tag.Key, "value": tag.Value})
			}
			entry["tags"] = tags
		}
		payload = append(payload, entry)
	}
	body := map[string]any{"run_id": runID, "datasets": payload}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/runs/log-inputs", nil, body, nil)
}

// LogParam 写入 Run 参数（MLflow 2.17: POST /api/2.0/mlflow/runs/log-parameter）。
func (c *Client) LogParam(ctx context.Context, runID, key, value string) error {
	if runID == "" || key == "" {
		return errors.New("run_id and key are required")
	}
	body := map[string]any{"run_id": runID, "key": key, "value": value}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/runs/log-parameter", nil, body, nil)
}

// SetModelVersionTag 为模型版本打标签（用于绑定代码版本、数据哈希、签名摘要等血缘信息）。
func (c *Client) SetModelVersionTag(ctx context.Context, name, version, key, value string) error {
	if name == "" || version == "" || key == "" {
		return errors.New("name, version and key are required")
	}
	body := map[string]any{"name": name, "version": version, "key": key, "value": value}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/model-versions/set-tag", nil, body, nil)
}

// SetRegisteredModelTag 为注册模型打标签。
func (c *Client) SetRegisteredModelTag(ctx context.Context, name, key, value string) error {
	if name == "" || key == "" {
		return errors.New("name and key are required")
	}
	body := map[string]any{"name": name, "key": key, "value": value}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/registered-models/set-tag", nil, body, nil)
}

// GetModelVersion 查询单个模型版本（GET /api/2.0/mlflow/model-versions/get）。
func (c *Client) GetModelVersion(ctx context.Context, name, version string) (*ModelVersion, error) {
	if name == "" || version == "" {
		return nil, errors.New("name and version are required")
	}
	q := url.Values{}
	q.Set("name", name)
	q.Set("version", version)
	var resp struct {
		ModelVersion rawModelVersion `json:"model_version"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/model-versions/get", q, nil, &resp); err != nil {
		return nil, err
	}
	if resp.ModelVersion.Name == "" || resp.ModelVersion.Version == "" {
		return nil, fmt.Errorf("mlflow returned empty model version for %s/%s", name, version)
	}
	mv := resp.ModelVersion.toModelVersion()
	return &mv, nil
}
