// Package mlflow 封装 MLflow Tracking Server 的 REST API 2.0 客户端。
// 职责：平台侧创建实验/Run 并注入训练 Pod、查询实验对比、模型注册与版本生命周期。
// 设计：只依赖标准库 HTTP；未配置 TrackingURI 时 Client 为 nil，调用方按降级处理。
package mlflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// Client 是 MLflow REST 客户端
type Client struct {
	baseURL string
	http    *http.Client
}

// New 创建客户端；baseURL 为空返回 nil（降级为不追踪）
func New(baseURL string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil
	}
	return &Client{baseURL: baseURL, http: &http.Client{
		Timeout:   15 * time.Second,
		Transport: otelhttp.NewTransport(http.DefaultTransport),
	}}
}

// BaseURL 返回 Tracking Server 地址
func (c *Client) BaseURL() string { return c.baseURL }

// APIError 表示 MLflow 返回的非 2xx 错误
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("mlflow api error (%d): %s", e.StatusCode, e.Message)
}

// do 发起请求并解析 JSON
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("mlflow request %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			ErrorCode string `json:"error_code"`
			Message   string `json:"message"`
		}
		_ = json.Unmarshal(data, &errResp)
		msg := errResp.Message
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		return &APIError{StatusCode: resp.StatusCode, Message: msg}
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode mlflow response: %w", err)
		}
	}
	return nil
}

// ---- 类型定义（简化 DTO，便于平台 API 直接返回）----

// Experiment 实验
type Experiment struct {
	ExperimentID     string `json:"experimentId"`
	Name             string `json:"name"`
	LifecycleStage   string `json:"lifecycleStage"`
	ArtifactLocation string `json:"artifactLocation,omitempty"`
	CreationTime     int64  `json:"creationTime,omitempty"`
	LastUpdateTime   int64  `json:"lastUpdateTime,omitempty"`
}

// Run 运行（参数/指标/标签已转为 map）
type Run struct {
	RunID        string             `json:"runId"`
	RunName      string             `json:"runName"`
	ExperimentID string             `json:"experimentId"`
	Status       string             `json:"status"`
	StartTime    int64              `json:"startTime"`
	EndTime      int64              `json:"endTime,omitempty"`
	ArtifactURI  string             `json:"artifactUri,omitempty"`
	Params       map[string]string  `json:"params"`
	Metrics      map[string]float64 `json:"metrics"`
	Tags         map[string]string  `json:"tags,omitempty"`
}

// MetricPoint 指标历史点
type MetricPoint struct {
	Key       string  `json:"key"`
	Value     float64 `json:"value"`
	Step      int64   `json:"step"`
	Timestamp int64   `json:"timestamp"`
}

// ModelVersion 模型版本
type ModelVersion struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Stage       string `json:"stage"`
	Status      string `json:"status,omitempty"`
	RunID       string `json:"runId,omitempty"`
	Source      string `json:"source,omitempty"`
	Description string `json:"description,omitempty"`
	CreatedAt   int64  `json:"createdAt,omitempty"`
	UpdatedAt   int64  `json:"updatedAt,omitempty"`
}

// RegisteredModel 注册模型（含最新版本）
type RegisteredModel struct {
	Name           string         `json:"name"`
	Description    string         `json:"description,omitempty"`
	CreatedAt      int64          `json:"createdAt,omitempty"`
	UpdatedAt      int64          `json:"updatedAt,omitempty"`
	LatestVersions []ModelVersion `json:"latestVersions"`
}

// ---- REST 原始响应结构 ----

type rawExperiment struct {
	ExperimentID     string `json:"experiment_id"`
	Name             string `json:"name"`
	LifecycleStage   string `json:"lifecycle_stage"`
	ArtifactLocation string `json:"artifact_location"`
	CreationTime     int64  `json:"creation_time"`
	LastUpdateTime   int64  `json:"last_update_time"`
}

type rawKeyValue struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

type rawRun struct {
	Info struct {
		RunID        string `json:"run_id"`
		RunName      string `json:"run_name"`
		ExperimentID string `json:"experiment_id"`
		Status       string `json:"status"`
		StartTime    int64  `json:"start_time"`
		EndTime      int64  `json:"end_time"`
		ArtifactURI  string `json:"artifact_uri"`
	} `json:"info"`
	Data struct {
		Metrics []rawKeyValue `json:"metrics"`
		Params  []rawKeyValue `json:"params"`
		Tags    []rawKeyValue `json:"tags"`
	} `json:"data"`
}

func (r rawRun) toRun() Run {
	out := Run{
		RunID:        r.Info.RunID,
		RunName:      r.Info.RunName,
		ExperimentID: r.Info.ExperimentID,
		Status:       r.Info.Status,
		StartTime:    r.Info.StartTime,
		EndTime:      r.Info.EndTime,
		ArtifactURI:  r.Info.ArtifactURI,
		Params:       map[string]string{},
		Metrics:      map[string]float64{},
		Tags:         map[string]string{},
	}
	for _, p := range r.Data.Params {
		if s, ok := p.Value.(string); ok {
			out.Params[p.Key] = s
		} else if p.Value != nil {
			out.Params[p.Key] = fmt.Sprint(p.Value)
		}
	}
	for _, m := range r.Data.Metrics {
		if f, ok := m.Value.(float64); ok {
			out.Metrics[m.Key] = f
		}
	}
	for _, t := range r.Data.Tags {
		if s, ok := t.Value.(string); ok {
			out.Tags[t.Key] = s
		} else if t.Value != nil {
			out.Tags[t.Key] = fmt.Sprint(t.Value)
		}
	}
	return out
}

func (r rawExperiment) toExperiment() Experiment {
	return Experiment{
		ExperimentID:     r.ExperimentID,
		Name:             r.Name,
		LifecycleStage:   r.LifecycleStage,
		ArtifactLocation: r.ArtifactLocation,
		CreationTime:     r.CreationTime,
		LastUpdateTime:   r.LastUpdateTime,
	}
}

type rawModelVersion struct {
	Name                 string `json:"name"`
	Version              string `json:"version"`
	CurrentStage         string `json:"current_stage"`
	Status               string `json:"status"`
	RunID                string `json:"run_id"`
	Source               string `json:"source"`
	Description          string `json:"description"`
	CreationTimestamp    int64  `json:"creation_timestamp"`
	LastUpdatedTimestamp int64  `json:"last_updated_timestamp"`
}

func (m rawModelVersion) toModelVersion() ModelVersion {
	return ModelVersion{
		Name: m.Name, Version: m.Version, Stage: m.CurrentStage, Status: m.Status,
		RunID: m.RunID, Source: m.Source, Description: m.Description,
		CreatedAt: m.CreationTimestamp, UpdatedAt: m.LastUpdatedTimestamp,
	}
}

// ---- Experiments ----

// GetOrCreateExperiment 按名称查询实验，不存在则创建
func (c *Client) GetOrCreateExperiment(ctx context.Context, name string) (*Experiment, error) {
	var resp struct {
		Experiment rawExperiment `json:"experiment"`
	}
	q := url.Values{}
	q.Set("experiment_name", name)
	err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/experiments/get-by-name", q, nil, &resp)
	if err == nil {
		exp := resp.Experiment.toExperiment()
		return &exp, nil
	}
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.StatusCode != http.StatusNotFound {
		return nil, err
	}
	var created struct {
		ExperimentID string `json:"experiment_id"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/2.0/mlflow/experiments/create", nil, map[string]any{"name": name}, &created); err != nil {
		return nil, err
	}
	// MLflow 2.x 返回 experiment_id，补一次查询拿完整字段
	var getResp struct {
		Experiment rawExperiment `json:"experiment"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/experiments/get", url.Values{"experiment_id": {created.ExperimentID}}, nil, &getResp); err == nil && getResp.Experiment.ExperimentID != "" {
		exp := getResp.Experiment.toExperiment()
		return &exp, nil
	}
	return &Experiment{ExperimentID: created.ExperimentID, Name: name, LifecycleStage: "active"}, nil
}

// ListExperiments 列出全部实验
func (c *Client) ListExperiments(ctx context.Context) ([]Experiment, error) {
	var resp struct {
		Experiments []rawExperiment `json:"experiments"`
	}
	q := url.Values{}
	q.Set("max_results", "200")
	q.Set("view_type", "ALL")
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/experiments/search", q, nil, &resp); err != nil {
		// 兼容旧接口
		var listResp struct {
			Experiments []rawExperiment `json:"experiments"`
		}
		if err2 := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/experiments/list", q, nil, &listResp); err2 != nil {
			return nil, err
		}
		resp.Experiments = listResp.Experiments
	}
	out := make([]Experiment, 0, len(resp.Experiments))
	for _, e := range resp.Experiments {
		out = append(out, e.toExperiment())
	}
	return out, nil
}

// ---- Runs ----

// CreateRun 在指定实验下创建 Run（开始时间 now），返回 run_id
func (c *Client) CreateRun(ctx context.Context, experimentID, runName string, tags map[string]string) (string, error) {
	kv := make([]map[string]string, 0, len(tags)+1)
	for k, v := range tags {
		kv = append(kv, map[string]string{"key": k, "value": v})
	}
	if runName != "" {
		kv = append(kv, map[string]string{"key": "mlflow.runName", "value": runName})
	}
	body := map[string]any{
		"experiment_id": experimentID,
		"start_time":    time.Now().UnixMilli(),
		"tags":          kv,
	}
	var resp struct {
		Run rawRun `json:"run"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/2.0/mlflow/runs/create", nil, body, &resp); err != nil {
		return "", err
	}
	return resp.Run.Info.RunID, nil
}

// SetRunTag 设置 Run 标签（用于记录训练镜像、checkpoint URI 等元数据）
func (c *Client) SetRunTag(ctx context.Context, runID, key, value string) error {
	body := map[string]any{
		"run_id": runID,
		"key":    key,
		"value":  value,
	}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/runs/set-tag", nil, body, nil)
}

// LogMetric 向指定 Run 写入指标（用于推理评测结果归档/跨厂商对比）
func (c *Client) LogMetric(ctx context.Context, runID, key string, value float64, step int64, timestampMs int64) error {
	if timestampMs <= 0 {
		timestampMs = time.Now().UnixMilli()
	}
	body := map[string]any{
		"run_id":    runID,
		"key":       key,
		"value":     value,
		"timestamp": timestampMs,
		"step":      step,
	}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/runs/log-metric", nil, body, nil)
}

// GetRun 查询 Run 详情（参数/指标/标签）
func (c *Client) GetRun(ctx context.Context, runID string) (*Run, error) {
	var resp struct {
		Run rawRun `json:"run"`
	}
	q := url.Values{}
	q.Set("run_id", runID)
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/runs/get", q, nil, &resp); err != nil {
		return nil, err
	}
	r := resp.Run.toRun()
	return &r, nil
}

// SearchRuns 查询实验下的 Run 列表（按最新指标排序）
func (c *Client) SearchRuns(ctx context.Context, experimentID string, maxResults int) ([]Run, error) {
	if maxResults <= 0 || maxResults > 1000 {
		maxResults = 100
	}
	body := map[string]any{
		"experiment_ids": []string{experimentID},
		"max_results":    maxResults,
		"order_by":       []string{"attributes.start_time DESC"},
	}
	var resp struct {
		Runs []rawRun `json:"runs"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/2.0/mlflow/runs/search", nil, body, &resp); err != nil {
		return nil, err
	}
	out := make([]Run, 0, len(resp.Runs))
	for _, r := range resp.Runs {
		out = append(out, r.toRun())
	}
	return out, nil
}

// GetMetricHistory 查询某指标的历史序列（训练曲线/实验对比）
func (c *Client) GetMetricHistory(ctx context.Context, runID, metricKey string) ([]MetricPoint, error) {
	q := url.Values{}
	q.Set("run_id", runID)
	q.Set("metric_key", metricKey)
	var resp struct {
		Metrics []struct {
			Key       string  `json:"key"`
			Value     float64 `json:"value"`
			Timestamp int64   `json:"timestamp"`
			Step      int64   `json:"step"`
		} `json:"metrics"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/metrics/get-history", q, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]MetricPoint, 0, len(resp.Metrics))
	for _, m := range resp.Metrics {
		out = append(out, MetricPoint{Key: m.Key, Value: m.Value, Step: m.Step, Timestamp: m.Timestamp})
	}
	return out, nil
}

// ---- Model Registry ----

// SearchRegisteredModels 列出注册模型（name 非空时模糊过滤）
func (c *Client) SearchRegisteredModels(ctx context.Context, name string) ([]RegisteredModel, error) {
	q := url.Values{}
	q.Set("max_results", "200")
	if name != "" {
		q.Set("model_name", name)
	}
	var resp struct {
		RegisteredModels []struct {
			Name                 string            `json:"name"`
			Description          string            `json:"description"`
			CreationTimestamp    int64             `json:"creation_timestamp"`
			LastUpdatedTimestamp int64             `json:"last_updated_timestamp"`
			LatestVersions       []rawModelVersion `json:"latest_versions"`
		} `json:"registered_models"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/registered-models/search", q, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]RegisteredModel, 0, len(resp.RegisteredModels))
	for _, m := range resp.RegisteredModels {
		rm := RegisteredModel{
			Name: m.Name, Description: m.Description,
			CreatedAt: m.CreationTimestamp, UpdatedAt: m.LastUpdatedTimestamp,
			LatestVersions: make([]ModelVersion, 0, len(m.LatestVersions)),
		}
		for _, v := range m.LatestVersions {
			rm.LatestVersions = append(rm.LatestVersions, v.toModelVersion())
		}
		out = append(out, rm)
	}
	return out, nil
}

// CreateModelVersion 从 Run 产物注册新模型版本（source 为空时默认 runs:/<runID>/model）。
// 若注册模型名尚不存在，先自动创建 Registered Model 再创建版本（MLflow 首次注册必经路径）。
func (c *Client) CreateModelVersion(ctx context.Context, name, runID, source, description string) (*ModelVersion, error) {
	if source == "" && runID != "" {
		source = "runs:/" + runID + "/model"
	}
	body := map[string]any{"name": name, "source": source}
	if runID != "" {
		body["run_id"] = runID
	}
	if description != "" {
		body["description"] = description
	}
	var resp struct {
		ModelVersion rawModelVersion `json:"model_version"`
	}
	err := c.do(ctx, http.MethodPost, "/api/2.0/mlflow/model-versions/create", nil, body, &resp)
	if err != nil {
		apiErr, ok := err.(*APIError)
		if !ok || (apiErr.StatusCode != http.StatusNotFound && !strings.Contains(strings.ToLower(apiErr.Message), "not found")) {
			return nil, err
		}
		if createErr := c.CreateRegisteredModel(ctx, name, description); createErr != nil {
			if ce, ok := createErr.(*APIError); !ok || ce.StatusCode != http.StatusConflict {
				return nil, fmt.Errorf("create registered model %s: %w (original: %v)", name, createErr, err)
			}
		}
		resp.ModelVersion = rawModelVersion{}
		if err := c.do(ctx, http.MethodPost, "/api/2.0/mlflow/model-versions/create", nil, body, &resp); err != nil {
			return nil, err
		}
	}
	v := resp.ModelVersion.toModelVersion()
	return &v, nil
}

// CreateRegisteredModel 创建 Registered Model（模型名已存在由调用方按 409 处理）
func (c *Client) CreateRegisteredModel(ctx context.Context, name, description string) error {
	body := map[string]any{"name": name}
	if description != "" {
		body["description"] = description
	}
	return c.do(ctx, http.MethodPost, "/api/2.0/mlflow/registered-models/create", nil, body, nil)
}

// SearchModelVersions 按 filter 查询模型版本（如 name='m' / run_id='xxx'）
func (c *Client) SearchModelVersions(ctx context.Context, filter string, maxResults int) ([]ModelVersion, error) {
	if maxResults <= 0 || maxResults > 200 {
		maxResults = 100
	}
	q := url.Values{}
	q.Set("max_results", strconv.Itoa(maxResults))
	if filter != "" {
		q.Set("filter", filter)
	}
	q.Set("order_by", "version_number DESC")
	var resp struct {
		ModelVersions []rawModelVersion `json:"model_versions"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/2.0/mlflow/model-versions/search", q, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]ModelVersion, 0, len(resp.ModelVersions))
	for _, v := range resp.ModelVersions {
		out = append(out, v.toModelVersion())
	}
	return out, nil
}

// TransitionModelVersionStage 模型版本生命周期流转（Staging / Production / Archived / None）
func (c *Client) TransitionModelVersionStage(ctx context.Context, name, version, stage string, archiveExisting bool) (*ModelVersion, error) {
	body := map[string]any{
		"name":                      name,
		"version":                   version,
		"stage":                     stage,
		"archive_existing_versions": archiveExisting,
	}
	var resp struct {
		ModelVersion rawModelVersion `json:"model_version"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/2.0/mlflow/model-versions/transition-stage", nil, body, &resp); err != nil {
		return nil, err
	}
	v := resp.ModelVersion.toModelVersion()
	return &v, nil
}
