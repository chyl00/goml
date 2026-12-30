package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"base/internal/domainerr"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

const (
	maxAIConversationIDLen    = 128
	maxAIRepoIDLen            = 256
	maxAIConversationTitle    = 100
	maxAIAutoTitleRunes       = 48
	maxAIUserMessageBytes     = 16 * 1024
	maxAIStoredHistoryRunes   = 4000
	defaultAIConversationName = "AI 对话"
)

// AIConversationLogic IDE AI 助手历史会话管理（按当前登录用户隔离）。
type AIConversationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAIConversationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AIConversationLogic {
	return &AIConversationLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *AIConversationLogic) ownerAndStore() (string, store.AIConversationStore, error) {
	owner := aiAssistUser(l.ctx)
	if owner == "" || owner == "anonymous" {
		return "", nil, fmt.Errorf("%w: 请先登录", ErrUnauthorized)
	}
	if l.svcCtx == nil || l.svcCtx.AIConversations == nil {
		return "", nil, fmt.Errorf("%w: ai conversation store not initialized", ErrAIUnavailable)
	}
	return owner, l.svcCtx.AIConversations, nil
}

func aiConversationNotFound() error {
	return fmt.Errorf("%w: 对话不存在或已被删除", domainerr.ErrNotFound)
}

// List 列出当前用户的历史会话（可按代码仓库过滤）。
func (l *AIConversationLogic) List(repoID string) (*types.AIConversationListResp, error) {
	owner, st, err := l.ownerAndStore()
	if err != nil {
		return nil, err
	}
	repoID = strings.TrimSpace(repoID)
	if len(repoID) > maxAIRepoIDLen {
		return nil, fmt.Errorf("%w: repoId too long", ErrInvalidArgument)
	}
	rows, err := st.ListAIConversations(l.ctx, owner, repoID, 100)
	if err != nil {
		return nil, err
	}
	items := make([]types.AIConversationResp, 0, len(rows))
	for i := range rows {
		items = append(items, aiConversationResp(&rows[i]))
	}
	return &types.AIConversationListResp{Items: items}, nil
}

// Messages 返回指定会话的完整消息记录。
func (l *AIConversationLogic) Messages(id string) (*types.AIConversationMessagesResp, error) {
	owner, st, err := l.ownerAndStore()
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" || len(id) > maxAIConversationIDLen {
		return nil, aiConversationNotFound()
	}
	conv, err := st.GetAIConversation(l.ctx, id, owner)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, aiConversationNotFound()
		}
		return nil, err
	}
	rows, err := st.ListAIMessages(l.ctx, id, owner)
	if err != nil {
		return nil, err
	}
	items := make([]types.AIConversationMessageResp, 0, len(rows))
	for i := range rows {
		meta := rows[i].Meta
		if len(meta) == 0 {
			meta = json.RawMessage("{}")
		}
		items = append(items, types.AIConversationMessageResp{
			ID: rows[i].ID, Role: rows[i].Role, Content: rows[i].Content, Meta: meta, CreatedAt: rows[i].CreatedAt,
		})
	}
	return &types.AIConversationMessagesResp{Conversation: aiConversationResp(conv), Items: items}, nil
}

// Rename 重命名当前用户的会话。
func (l *AIConversationLogic) Rename(id string, req types.AIConversationRenameReq) (*types.AIConversationResp, error) {
	owner, st, err := l.ownerAndStore()
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	title := normalizeAIConversationTitle(req.Title)
	if title == "" || len([]rune(title)) > maxAIConversationTitle {
		return nil, fmt.Errorf("%w: 会话标题不能为空且不超过 %d 个字符", ErrInvalidArgument, maxAIConversationTitle)
	}
	row, err := st.RenameAIConversation(l.ctx, id, owner, title)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, aiConversationNotFound()
		}
		return nil, err
	}
	resp := aiConversationResp(row)
	return &resp, nil
}

// Delete 删除当前用户的会话（消息随外键级联删除）。
func (l *AIConversationLogic) Delete(id string) error {
	owner, st, err := l.ownerAndStore()
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if err := st.DeleteAIConversation(l.ctx, id, owner); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return aiConversationNotFound()
		}
		return err
	}
	return nil
}

func aiConversationResp(row *store.AIConversationRow) types.AIConversationResp {
	return types.AIConversationResp{
		ID: row.ID, RepoID: row.RepoID, Title: row.Title, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func normalizeAIConversationTitle(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	return strings.Join(fields, " ")
}

func autoAIConversationTitle(req types.AIAssistReq) string {
	seed := strings.TrimSpace(req.UserMessage)
	if seed == "" {
		seed = strings.TrimSpace(req.Prompt)
	}
	if seed == "" {
		seed = strings.TrimSpace(req.Context)
	}
	if seed == "" && strings.TrimSpace(req.FileName) != "" {
		seed = strings.TrimSpace(req.FileName)
	}
	for _, line := range strings.Split(seed, "\n") {
		if title := normalizeAIConversationTitle(line); title != "" {
			return truncateRunes(title, maxAIAutoTitleRunes)
		}
	}
	return defaultAIConversationName
}

func truncateRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return strings.TrimSpace(string(runes[:max])) + "…"
}

// deriveAIUserMessage 在前端未提供展示文本时生成可读的用户消息。
func deriveAIUserMessage(action string, req types.AIAssistReq) string {
	if msg := strings.TrimSpace(req.UserMessage); msg != "" {
		return truncateRunes(msg, maxAIStoredHistoryRunes)
	}
	if p := strings.TrimSpace(req.Prompt); p != "" {
		return truncateRunes(p, maxAIStoredHistoryRunes)
	}
	if c := strings.TrimSpace(req.Context); c != "" {
		return truncateRunes(c, maxAIStoredHistoryRunes)
	}
	label := map[string]string{
		"complete": "补全代码", "fix": "修复代码", "generate": "生成代码",
		"explain": "解释代码", "review": "审查代码", "chat": "对话", "search": "联网检索",
	}[action]
	if label == "" {
		label = "AI 请求"
	}
	if f := strings.TrimSpace(req.FileName); f != "" {
		return label + "：" + f
	}
	return label
}

// historyFromStoredMessages 将持久化消息还原为模型历史上下文（保留最近 N 条并控制总字节）。
func historyFromStoredMessages(rows []store.AIMessageRow) []types.ChatMessage {
	if len(rows) == 0 {
		return nil
	}
	if len(rows) > maxAIAssistHistoryMessages {
		rows = rows[len(rows)-maxAIAssistHistoryMessages:]
	}
	out := make([]types.ChatMessage, 0, len(rows))
	for _, m := range rows {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := truncateRunes(strings.TrimSpace(m.Content), maxAIStoredHistoryRunes)
		if content == "" {
			continue
		}
		out = append(out, types.ChatMessage{Role: role, Content: content})
	}
	total := 0
	for _, m := range out {
		total += len(m.Content)
	}
	for len(out) > 1 && total > maxAIAssistHistoryBytes {
		total -= len(out[0].Content)
		out = out[1:]
	}
	return out
}
