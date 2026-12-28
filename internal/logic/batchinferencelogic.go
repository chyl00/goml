package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"base/internal/model"
	"base/internal/ports"
	"base/internal/store"
	"base/internal/types"
)

// maxBatchInferenceItems 单次批量推理最大条目数（防止超大请求耗尽内存/上游配额，审计 P0-1）
const maxBatchInferenceItems = 200

// BatchInference 异步批量推理：落库 pending 后立即返回 batch_id，后台 goroutine 逐条调用受控推理入口。
// ident 为已通过 API Key 鉴权的调用方身份：用于模型白名单、配额与用量台账；owner 用于结果归属校验。
func (l *InferenceLogic) BatchInference(req *types.BatchInferenceReq, ident ports.Identity, clientIP string) (*types.BatchInferenceResp, error) {
	if req == nil || len(req.Items) == 0 {
		return nil, fmt.Errorf("%w: items is required", ErrInvalidArgument)
	}
	if len(req.Items) > maxBatchInferenceItems {
		return nil, fmt.Errorf("%w: too many items (max %d)", ErrInvalidArgument, maxBatchInferenceItems)
	}
	if l.svcCtx.Gateway == nil {
		return nil, errors.New("gateway not initialized")
	}
	if !ident.AllowsScope(ports.ScopeInferenceInvoke) {
		return nil, fmt.Errorf("%w: %s required", ports.ErrScopeNotAllowed, ports.ScopeInferenceInvoke)
	}
	// 提交时即校验每一项的模型白名单与必填字段，避免异步任务全部失败
	for i := range req.Items {
		item := &req.Items[i]
		modelName := strings.TrimSpace(item.Model)
		if modelName == "" {
			return nil, fmt.Errorf("%w: items[%d].model is required", ErrInvalidArgument, i)
		}
		if len(item.Messages) == 0 {
			return nil, fmt.Errorf("%w: items[%d].messages is required", ErrInvalidArgument, i)
		}
		if !ident.AllowsModel(modelName) {
			return nil, fmt.Errorf("%w: model %q not allowed for this api key", ports.ErrModelNotAllowed, modelName)
		}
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
		Owner:  ident.APIKeyID,
	}
	if err := l.svcCtx.Store.SaveBatchInference(l.ctx, b); err != nil {
		return nil, err
	}

	items := append([]types.PlaygroundReq(nil), req.Items...)
	modelName := ""
	if len(items) > 0 {
		modelName = items[0].Model
	}
	// 复制身份与参数，独立 goroutine 不共享请求上下文
	identCopy := ident
	go l.runBatch(batchID, items, modelName, identCopy, clientIP)
	return &types.BatchInferenceResp{BatchID: batchID, Count: len(items)}, nil
}

// completeBatch 使用独立短超时上下文回写批量推理最终状态（任务 ctx 超时后仍可写回，P1-09）。
func (l *InferenceLogic) completeBatch(ctx context.Context, batchID, status string, resultsJSON json.RawMessage) error {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return l.svcCtx.Store.CompleteBatchInference(persistCtx, batchID, status, resultsJSON)
}

// runBatch 后台执行批量推理：逐条调用带身份的 PlaygroundCallWithIdentity，回填结果
func (l *InferenceLogic) runBatch(batchID string, items []types.PlaygroundReq, modelName string, ident ports.Identity, clientIP string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Minute)
	defer cancel()
	// P1-09：后台 goroutine panic 防护，panic 时把 batch 置 failed 而非永远 pending
	defer func() {
		if r := recover(); r != nil {
			log.Printf("batch inference %s panic: %v", batchID, r)
			if err := l.completeBatch(ctx, batchID, "failed", json.RawMessage("[]")); err != nil {
				log.Printf("batch inference %s: save failed state after panic: %v", batchID, err)
			}
		}
	}()

	results := make([]types.BatchResult, 0, len(items))
	completed := 0
	for i, item := range items {
		resp, err := l.svcCtx.Gateway.PlaygroundCallWithIdentity(ctx, ident, clientIP, item)
		br := types.BatchResult{Index: i, Model: item.Model}
		if err != nil {
			switch {
			case errors.Is(err, ports.ErrQuotaExceeded):
				br.Status = http.StatusTooManyRequests
			case errors.Is(err, ports.ErrScopeNotAllowed), errors.Is(err, ports.ErrModelNotAllowed):
				br.Status = http.StatusForbidden
			default:
				br.Status = http.StatusBadGateway
			}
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
	resultsJSON, err := json.Marshal(results)
	if err != nil {
		log.Printf("batch inference %s: marshal results: %v", batchID, err)
		resultsJSON = json.RawMessage("[]")
	}
	if err := l.completeBatch(ctx, batchID, "completed", resultsJSON); err != nil {
		log.Printf("batch inference %s: save completed state: %v", batchID, err)
	}
	log.Printf("batch inference %s completed: %d/%d succeeded (model=%s)", batchID, completed, len(items), modelName)
}

// GetBatchInferenceStatus 查询批量推理任务状态；owner 非空时校验归属，防止跨 Key IDOR（审计 P0-1）
func (l *InferenceLogic) GetBatchInferenceStatus(id, owner string) (*types.BatchInferenceStatus, error) {
	b, err := l.svcCtx.Store.GetBatchInference(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != "" && b.Owner != owner {
		return nil, store.ErrNotFound
	}
	status := &types.BatchInferenceStatus{BatchID: b.ID, Status: b.Status, CreatedAt: b.CreatedAt}
	var items []types.PlaygroundReq
	if err := json.Unmarshal(b.Items, &items); err == nil {
		status.Total = len(items)
	}
	if len(b.Results) > 0 {
		if err := json.Unmarshal(b.Results, &status.Results); err != nil {
			log.Printf("batch inference %s: unmarshal results: %v", id, err)
		}
	}
	completed, succeeded, failed := summarizeBatchResults(status.Results)
	status.Completed = completed
	status.Succeeded = succeeded
	status.Failed = failed
	if status.Status == "pending" && status.Total > 0 && completed > 0 {
		status.Status = "running"
	}
	return status, nil
}

// summarizeBatchResults 汇总批量结果：completed=已处理总数，succeeded=2xx，failed=非 2xx。
func summarizeBatchResults(results []types.BatchResult) (completed, succeeded, failed int) {
	for _, r := range results {
		completed++
		if r.Status >= 200 && r.Status < 300 {
			succeeded++
		} else {
			failed++
		}
	}
	return completed, succeeded, failed
}
