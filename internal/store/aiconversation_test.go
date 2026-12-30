package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"base/internal/model"
)

func TestAIConversationStoreCRUDAndOwnership(t *testing.T) {
	if !dockerOK || sharedDB == nil {
		t.Skip("docker unavailable: store integration tests skipped")
	}
	ctx := context.Background()
	st := NewAIConversationStore(sharedDB)
	suffix := time.Now().UnixNano()
	owner := fmt.Sprintf("ai-conv-owner-%d", suffix)
	other := fmt.Sprintf("ai-conv-other-%d", suffix)
	convID := fmt.Sprintf("conv-test-%d", suffix)
	t.Cleanup(func() {
		_, _ = sharedDB.ExecContext(ctx, `DELETE FROM ai_conversations WHERE owner IN ($1, $2)`, owner, other)
	})

	conv := &AIConversationRow{ID: convID, Owner: owner, RepoID: "repo-test", Title: "首个对话"}
	msgs := []AIMessageRow{
		{Role: "user", Content: "解释 main.go", Meta: json.RawMessage(`{"action":"explain"}`)},
		{Role: "assistant", Content: "这是解释", Meta: json.RawMessage(`{"action":"explain","suggestion":"这是解释"}`)},
	}
	if err := st.CreateAIConversation(ctx, conv, msgs); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if conv.CreatedAt.IsZero() || conv.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not populated: %+v", conv)
	}
	if msgs[0].ID == 0 || msgs[1].ID == 0 || msgs[0].ConversationID != convID {
		t.Fatalf("message rows not populated: %+v", msgs)
	}

	got, err := st.GetAIConversation(ctx, convID, owner)
	if err != nil || got.Title != "首个对话" || got.RepoID != "repo-test" {
		t.Fatalf("get conversation: %+v err=%v", got, err)
	}
	if _, err := st.GetAIConversation(ctx, convID, other); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner get err=%v, want ErrNotFound", err)
	}

	list, err := st.ListAIConversations(ctx, owner, "repo-test", 10)
	if err != nil || len(list) != 1 || list[0].ID != convID {
		t.Fatalf("list conversations: %+v err=%v", list, err)
	}
	if list, err = st.ListAIConversations(ctx, owner, "other-repo", 10); err != nil || len(list) != 0 {
		t.Fatalf("list other repo: %+v err=%v", list, err)
	}

	renamed, err := st.RenameAIConversation(ctx, convID, owner, "重命名后的对话")
	if err != nil || renamed.Title != "重命名后的对话" {
		t.Fatalf("rename conversation: %+v err=%v", renamed, err)
	}
	if _, err := st.RenameAIConversation(ctx, convID, other, "越权"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner rename err=%v, want ErrNotFound", err)
	}

	next := []AIMessageRow{
		{Role: "user", Content: "继续追问", Meta: json.RawMessage(`{}`)},
		{Role: "assistant", Content: "继续回答", Meta: json.RawMessage(`{}`)},
	}
	if err := st.AppendAIMessages(ctx, convID, owner, next); err != nil {
		t.Fatalf("append messages: %v", err)
	}
	if next[0].ID == 0 || next[1].ID == 0 {
		t.Fatalf("appended message ids not populated: %+v", next)
	}
	stored, err := st.ListAIMessages(ctx, convID, owner)
	if err != nil || len(stored) != 4 {
		t.Fatalf("list messages: len=%d err=%v", len(stored), err)
	}
	if stored[0].Role != "user" || stored[3].Role != "assistant" || stored[2].Content != "继续追问" {
		t.Fatalf("message order/content unexpected: %+v", stored)
	}
	if cross, err := st.ListAIMessages(ctx, convID, other); err != nil || len(cross) != 0 {
		t.Fatalf("cross-owner list messages: %+v err=%v", cross, err)
	}
	if err := st.AppendAIMessages(ctx, convID, other, []AIMessageRow{{Role: "user", Content: "越权"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner append err=%v, want ErrNotFound", err)
	}

	if err := st.DeleteAIConversation(ctx, convID, other); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner delete err=%v, want ErrNotFound", err)
	}
	if err := st.DeleteAIConversation(ctx, convID, owner); err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
	if _, err := st.GetAIConversation(ctx, convID, owner); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted err=%v, want ErrNotFound", err)
	}
	var left int
	if err := sharedDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_messages WHERE conversation_id = $1`, convID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("cascade delete left %d messages err=%v", left, err)
	}
}

func TestInferenceUsageSourceAndListAll(t *testing.T) {
	if !dockerOK || sharedDB == nil {
		t.Skip("docker unavailable: store integration tests skipped")
	}
	ctx := context.Background()
	pg := New(sharedDB)
	suffix := time.Now().UnixNano()
	modelName := fmt.Sprintf("usage-source-model-%d", suffix)
	reqAI := fmt.Sprintf("usage-ai-%d", suffix)
	reqGW := fmt.Sprintf("usage-gw-%d", suffix)
	t.Cleanup(func() {
		_, _ = sharedDB.ExecContext(ctx, `DELETE FROM inference_usage WHERE request_id IN ($1, $2)`, reqAI, reqGW)
	})

	if err := pg.SaveInferenceUsage(ctx, &model.InferenceUsage{
		RequestID: reqAI, Provider: "vllm", Model: modelName, PromptTokens: 10, CompletionTokens: 5,
		LatencyMs: 12.5, Status: 200, Source: "ai-assist", Owner: "alice",
	}); err != nil {
		t.Fatalf("save ai usage: %v", err)
	}
	if err := pg.SaveInferenceUsage(ctx, &model.InferenceUsage{
		RequestID: reqGW, Provider: "vllm", Model: modelName, PromptTokens: 3, CompletionTokens: 2,
		LatencyMs: 4.2, Status: 200,
	}); err != nil {
		t.Fatalf("save gateway usage: %v", err)
	}

	rows, err := pg.ListAllInferenceUsage(ctx, modelName, 10)
	if err != nil {
		t.Fatalf("list all usage: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("list all usage len=%d, want 2", len(rows))
	}
	byReq := map[string]*model.InferenceUsage{}
	for _, r := range rows {
		byReq[r.RequestID] = r
	}
	if byReq[reqAI] == nil || byReq[reqAI].Source != "ai-assist" || byReq[reqAI].Owner != "alice" {
		t.Fatalf("ai usage row unexpected: %+v", byReq[reqAI])
	}
	if byReq[reqGW] == nil || byReq[reqGW].Source != "gateway" || byReq[reqGW].Owner != "" {
		t.Fatalf("gateway usage row default source unexpected: %+v", byReq[reqGW])
	}

	ownRows, err := pg.ListInferenceUsageByOwner(ctx, "alice", modelName, 10)
	if err != nil || len(ownRows) != 1 || ownRows[0].RequestID != reqAI || ownRows[0].Owner != "alice" {
		t.Fatalf("list by owner: rows=%+v err=%v", ownRows, err)
	}
	allSums, err := pg.SummarizeAllInferenceUsage(ctx)
	if err != nil {
		t.Fatalf("summarize all usage: %v", err)
	}
	var foundAll bool
	for _, s := range allSums {
		if s.Model == modelName && s.RequestCount == 2 && s.TotalCost >= 0 {
			foundAll = true
		}
	}
	if !foundAll {
		t.Fatalf("summarize all missing model %s: %+v", modelName, allSums)
	}
	ownerSums, err := pg.SummarizeInferenceUsageByOwner(ctx, "alice")
	if err != nil {
		t.Fatalf("summarize owner usage: %v", err)
	}
	var foundOwner bool
	for _, s := range ownerSums {
		if s.Model == modelName && s.RequestCount == 1 && s.PromptTokens == 10 && s.CompletionTok == 5 {
			foundOwner = true
		}
	}
	if !foundOwner {
		t.Fatalf("summarize owner missing model %s: %+v", modelName, ownerSums)
	}
}
