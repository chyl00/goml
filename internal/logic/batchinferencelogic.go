package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"base/internal/model"
	"base/internal/types"
)

// BatchInference 异步批量推理：落库 pending 后立即返回 batch_id，后台 goroutine 逐条调用 PlaygroundCall
func (l *InferenceLogic) BatchInference(req *types.BatchInferenceReq) (*types.BatchInferenceResp, error) {
	if req == nil || len(req.Items) == 0 {
		return nil, fmt.Errorf("%w: items is required", ErrInvalidArgument)
	}
	if l.svcCtx.Gateway == nil {
		return nil, fmt.Errorf("gateway not initialized")
	}
	itemsJSON, err := json.Marshal(req.Items)
	if err != nil {
		return nil, fmt.Errorf("marshal batch items: %w", err)
	}
	batchID := newGovernanceID("batch")
	b := &model.BatchInference{
		ID:     batchID,
		Items:  itemsJSON,
		Status: "pending",
	}
	if err := l.svcCtx.Store.SaveBatchInference(l.ctx, b); err != nil {
		return nil, err
	}

	items := req.Items
	modelName := ""
	if len(items) > 0 {
		modelName = items[0].Model
	}
	go l.runBatch(batchID, items, modelName)
	return &types.BatchInferenceResp{BatchID: batchID, Count: len(items)}, nil
}

// runBatch 后台执行批量推理：逐条调用 PlaygroundCall，回填结果
func (l *InferenceLogic) runBatch(batchID string, items []types.PlaygroundReq, modelName string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Minute)
	defer cancel()

	results := make([]types.BatchResult, 0, len(items))
	completed := 0
	for i, item := range items {
		resp, err := l.svcCtx.Gateway.PlaygroundCall(ctx, item)
		br := types.BatchResult{Index: i, Model: item.Model}
		if err != nil {
			br.Status = 502
			br.Error = err.Error()
		} else {
			br.Status = 200
			br.Provider = resp.Provider
			br.Content = resp.Content
			br.LatencyMs = resp.LatencyMs
			br.PromptTokens = resp.PromptTokens
			br.CompletionTokens = resp.CompletionTokens
			completed++
		}
		results = append(results, br)
	}
	resultsJSON, _ := json.Marshal(results)
	_ = l.svcCtx.Store.SaveBatchInference(ctx, &model.BatchInference{
		ID:      batchID,
		Items:   json.RawMessage("[]"),
		Status:  "completed",
		Results: resultsJSON,
	})
	log.Printf("batch inference %s completed: %d/%d succeeded (model=%s)", batchID, completed, len(items), modelName)
}

// GetBatchInferenceStatus 查询批量推理任务状态
func (l *InferenceLogic) GetBatchInferenceStatus(id string) (*types.BatchInferenceStatus, error) {
	b, err := l.svcCtx.Store.GetBatchInference(l.ctx, id)
	if err != nil {
		return nil, err
	}
	status := &types.BatchInferenceStatus{BatchID: b.ID, Status: b.Status, CreatedAt: b.CreatedAt}
	var items []types.PlaygroundReq
	if err := json.Unmarshal(b.Items, &items); err == nil {
		status.Total = len(items)
	}
	if len(b.Results) > 0 {
		_ = json.Unmarshal(b.Results, &status.Results)
	}
	completed := 0
	for _, r := range status.Results {
		if r.Status >= 200 && r.Status < 300 {
			completed++
		}
	}
	status.Completed = completed
	if status.Status == "pending" && status.Total > 0 && completed > 0 {
		status.Status = "running"
	}
	return status, nil
}
