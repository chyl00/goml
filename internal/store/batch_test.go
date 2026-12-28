package store

import (
	"context"
	"encoding/json"
	"testing"

	"base/internal/model"
)

// TestCompleteBatchInferencePreservesItems 验证批量推理完成回写只更新 status/results，
// 不清空创建时保存的 items（否则 GetBatchInferenceStatus 的 total 会变成 0）。
func TestCompleteBatchInferencePreservesItems(t *testing.T) {
	st := setupTestDB(t)
	ctx := context.Background()

	const batchID = "batch-test-preserve-items"
	items := json.RawMessage(`[{"model":"m","messages":[{"role":"user","content":"hi"}]},{"model":"m","messages":[{"role":"user","content":"bye"}]}]`)
	if err := st.SaveBatchInference(ctx, &model.BatchInference{
		ID:     batchID,
		Items:  items,
		Status: "pending",
		Owner:  "key-test",
	}); err != nil {
		t.Fatalf("save batch inference: %v", err)
	}

	results := json.RawMessage(`[{"index":0,"model":"m","status":200,"content":"ok"},{"index":1,"model":"m","status":200,"content":"ok"}]`)
	if err := st.CompleteBatchInference(ctx, batchID, "completed", results); err != nil {
		t.Fatalf("complete batch inference: %v", err)
	}

	got, err := st.GetBatchInference(ctx, batchID)
	if err != nil {
		t.Fatalf("get batch inference: %v", err)
	}
	if got.Status != "completed" {
		t.Fatalf("status = %q, want completed", got.Status)
	}
	var gotItems []map[string]any
	if err := json.Unmarshal(got.Items, &gotItems); err != nil {
		t.Fatalf("unmarshal items: %v (raw=%s)", err, string(got.Items))
	}
	if len(gotItems) != 2 {
		t.Fatalf("items len = %d, want 2", len(gotItems))
	}
	var gotResults []map[string]any
	if err := json.Unmarshal(got.Results, &gotResults); err != nil {
		t.Fatalf("unmarshal results: %v", err)
	}
	if len(gotResults) != 2 {
		t.Fatalf("results len = %d, want 2", len(gotResults))
	}

	// 不存在的 batch 应返回 ErrNotFound，而不是静默成功
	if err := st.CompleteBatchInference(ctx, "batch-test-missing", "completed", results); err != ErrNotFound {
		t.Fatalf("missing batch err = %v, want ErrNotFound", err)
	}
}
