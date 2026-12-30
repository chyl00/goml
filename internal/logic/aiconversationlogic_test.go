package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"base/internal/auth"
	"base/internal/config"
	"base/internal/domainerr"
	"base/internal/model"
	"base/internal/provider"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

type fakeAIUsageStore struct {
	store.Store
	mu     sync.Mutex
	usages []*model.InferenceUsage
}

func (f *fakeAIUsageStore) SaveInferenceUsage(_ context.Context, u *model.InferenceUsage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := *u
	f.usages = append(f.usages, &copied)
	return nil
}

type fakeAIConvStore struct {
	mu     sync.Mutex
	convs  map[string]*store.AIConversationRow
	msgs   map[string][]store.AIMessageRow
	nextID int64
}

func newFakeAIConvStore() *fakeAIConvStore {
	return &fakeAIConvStore{convs: map[string]*store.AIConversationRow{}, msgs: map[string][]store.AIMessageRow{}}
}

func (f *fakeAIConvStore) CreateAIConversation(_ context.Context, conv *store.AIConversationRow, messages []store.AIMessageRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	cp := *conv
	cp.CreatedAt, cp.UpdatedAt = now, now
	f.convs[conv.ID] = &cp
	conv.CreatedAt, conv.UpdatedAt = now, now
	for _, m := range messages {
		f.nextID++
		m.ID = f.nextID
		m.ConversationID = conv.ID
		m.CreatedAt = now
		f.msgs[conv.ID] = append(f.msgs[conv.ID], m)
	}
	return nil
}

func (f *fakeAIConvStore) GetAIConversation(_ context.Context, id, owner string) (*store.AIConversationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.convs[id]
	if c == nil || c.Owner != owner {
		return nil, store.ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (f *fakeAIConvStore) ListAIConversations(_ context.Context, owner, repoID string, _ int) ([]store.AIConversationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.AIConversationRow, 0)
	for _, c := range f.convs {
		if c.Owner == owner && (repoID == "" || c.RepoID == repoID) {
			out = append(out, *c)
		}
	}
	return out, nil
}

func (f *fakeAIConvStore) RenameAIConversation(_ context.Context, id, owner, title string) (*store.AIConversationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.convs[id]
	if c == nil || c.Owner != owner {
		return nil, store.ErrNotFound
	}
	c.Title = title
	cp := *c
	return &cp, nil
}

func (f *fakeAIConvStore) DeleteAIConversation(_ context.Context, id, owner string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.convs[id]
	if c == nil || c.Owner != owner {
		return store.ErrNotFound
	}
	delete(f.convs, id)
	delete(f.msgs, id)
	return nil
}

func (f *fakeAIConvStore) AppendAIMessages(_ context.Context, id, owner string, messages []store.AIMessageRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.convs[id]
	if c == nil || c.Owner != owner {
		return store.ErrNotFound
	}
	now := time.Now()
	c.UpdatedAt = now
	for _, m := range messages {
		f.nextID++
		m.ID = f.nextID
		m.ConversationID = id
		m.CreatedAt = now
		f.msgs[id] = append(f.msgs[id], m)
	}
	return nil
}

func (f *fakeAIConvStore) ListAIMessages(_ context.Context, id, owner string) ([]store.AIMessageRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.convs[id]
	if c == nil || c.Owner != owner {
		return nil, nil
	}
	out := make([]store.AIMessageRow, len(f.msgs[id]))
	copy(out, f.msgs[id])
	return out, nil
}

func TestAIStandalonePersistenceAndUsageRecording(t *testing.T) {
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-plus"}},
		resp: &types.PlaygroundResp{
			Content: "answer-1", Model: "qwen-plus", Provider: "vllm",
			PromptTokens: 12, CompletionTokens: 8, LatencyMs: 33,
		},
	}
	convStore := newFakeAIConvStore()
	usageStore := &fakeAIUsageStore{}
	svcCtx := &svc.ServiceContext{
		Config:          config.Config{AI: config.AIConfig{AssistModel: "qwen-plus", PerUserRPM: 100}},
		Gateway:         gw,
		Store:           usageStore,
		AIConversations: convStore,
	}
	aliceCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "alice"})

	first, err := NewAIAssistLogic(aliceCtx, svcCtx).Assist(types.AIAssistReq{
		Action: "chat", Prompt: "你好", UserMessage: "你好", RepoID: "repo-1",
	})
	if err != nil {
		t.Fatalf("first assist: %v", err)
	}
	if first.ConversationID == "" || first.Suggestion != "answer-1" {
		t.Fatalf("first response unexpected: %+v", first)
	}
	if len(gw.calls) != 1 {
		t.Fatalf("gateway calls=%d, want 1", len(gw.calls))
	}
	convID := first.ConversationID
	if len(convStore.convs) != 1 || convStore.convs[convID].Title != "你好" || convStore.convs[convID].Owner != "alice" {
		t.Fatalf("conversation not persisted correctly: %+v", convStore.convs[convID])
	}
	if got := len(convStore.msgs[convID]); got != 2 {
		t.Fatalf("first turn messages=%d, want 2", got)
	}
	if convStore.msgs[convID][1].Role != "assistant" || convStore.msgs[convID][1].Content != "answer-1" {
		t.Fatalf("assistant message unexpected: %+v", convStore.msgs[convID][1])
	}
	var assistantMeta map[string]any
	if err := json.Unmarshal(convStore.msgs[convID][1].Meta, &assistantMeta); err != nil || assistantMeta["suggestion"] != "answer-1" {
		t.Fatalf("assistant meta unexpected: %s err=%v", convStore.msgs[convID][1].Meta, err)
	}
	if len(usageStore.usages) != 1 {
		t.Fatalf("usage rows=%d, want 1", len(usageStore.usages))
	}
	u := usageStore.usages[0]
	if u.Source != "ai-assist" || u.Provider != "vllm" || u.Model != "qwen-plus" || u.Owner != "alice" ||
		u.PromptTokens != 12 || u.CompletionTokens != 8 || u.Status != 200 {
		t.Fatalf("usage row unexpected: %+v", u)
	}

	// 第二轮：按 conversationId 自动续会话，并把服务端持久化历史带入模型上下文。
	gw.resp.Content = "answer-2"
	second, err := NewAIAssistLogic(aliceCtx, svcCtx).Assist(types.AIAssistReq{
		Action: "chat", Prompt: "继续", UserMessage: "继续", RepoID: "repo-1", ConversationID: convID,
		// 即使前端仍携带 history，也应被服务端持久化历史覆盖。
		History: []types.ChatMessage{{Role: "user", Content: "前端伪造历史"}},
	})
	if err != nil {
		t.Fatalf("second assist: %v", err)
	}
	if second.ConversationID != convID {
		t.Fatalf("second conversationId=%q, want %q", second.ConversationID, convID)
	}
	if len(gw.calls) != 2 {
		t.Fatalf("gateway calls=%d, want 2", len(gw.calls))
	}
	var sawStored, sawForged bool
	for _, m := range gw.calls[1].Messages {
		if m.Role == "user" && m.Content == "你好" {
			sawStored = true
		}
		if m.Content == "前端伪造历史" {
			sawForged = true
		}
	}
	if !sawStored || sawForged {
		t.Fatalf("second call messages should use stored history: %+v", gw.calls[1].Messages)
	}
	if got := len(convStore.msgs[convID]); got != 4 {
		t.Fatalf("second turn messages=%d, want 4", got)
	}
	if len(usageStore.usages) != 2 || usageStore.usages[1].Source != "ai-assist" {
		t.Fatalf("usage rows after second call unexpected: %+v", usageStore.usages)
	}

	// 会话管理 API 逻辑：列表 / 消息 / 重命名 / 删除，并校验跨用户隔离。
	convLogic := NewAIConversationLogic(aliceCtx, svcCtx)
	list, err := convLogic.List("repo-1")
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != convID {
		t.Fatalf("list conversations: %+v err=%v", list, err)
	}
	detail, err := convLogic.Messages(convID)
	if err != nil || len(detail.Items) != 4 || detail.Conversation.ID != convID {
		t.Fatalf("conversation messages: %+v err=%v", detail, err)
	}
	renamed, err := convLogic.Rename(convID, types.AIConversationRenameReq{Title: "  新标题  "})
	if err != nil || renamed.Title != "新标题" {
		t.Fatalf("rename: %+v err=%v", renamed, err)
	}

	bobCtx := auth.WithClaims(context.Background(), &auth.Claims{Subject: "bob"})
	if _, err := NewAIAssistLogic(bobCtx, svcCtx).Assist(types.AIAssistReq{
		Action: "chat", Prompt: "越权", ConversationID: convID,
	}); !errors.Is(err, domainerr.ErrNotFound) {
		t.Fatalf("cross-user assist err=%v, want ErrNotFound", err)
	}
	if _, err := NewAIConversationLogic(bobCtx, svcCtx).Messages(convID); !errors.Is(err, domainerr.ErrNotFound) {
		t.Fatalf("cross-user messages err=%v, want ErrNotFound", err)
	}
	if err := NewAIConversationLogic(aliceCtx, svcCtx).Delete(convID); err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
	if _, err := convLogic.Messages(convID); !errors.Is(err, domainerr.ErrNotFound) {
		t.Fatalf("messages after delete err=%v, want ErrNotFound", err)
	}
}

func TestAIStandaloneConversationTitleValidation(t *testing.T) {
	svcCtx := &svc.ServiceContext{AIConversations: newFakeAIConvStore()}
	ctx := auth.WithClaims(context.Background(), &auth.Claims{Subject: fmt.Sprintf("tester-%d", time.Now().UnixNano())})
	l := NewAIConversationLogic(ctx, svcCtx)
	if _, err := l.Rename("missing", types.AIConversationRenameReq{Title: "x"}); !errors.Is(err, domainerr.ErrNotFound) {
		t.Fatalf("missing rename err=%v, want ErrNotFound", err)
	}
	if _, err := l.List(""); err != nil {
		t.Fatalf("empty list: %v", err)
	}
}
