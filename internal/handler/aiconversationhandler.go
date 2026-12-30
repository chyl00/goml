package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// AIConversationListHandler GET /api/v1/ai/conversations —— 当前用户的 AI 历史会话列表
func AIConversationListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := logic.NewAIConversationLogic(r.Context(), svcCtx).List(r.URL.Query().Get("repoId"))
		if err != nil {
			WriteLogicError(w, err, "获取对话列表失败", "ai conversation logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// AIConversationMessagesHandler GET /api/v1/ai/conversations/:id/messages —— 获取会话消息
func AIConversationMessagesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		resp, err := logic.NewAIConversationLogic(r.Context(), svcCtx).Messages(id)
		if err != nil {
			WriteLogicError(w, err, "对话不存在或已被删除", "ai conversation logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// AIConversationRenameHandler PUT /api/v1/ai/conversations/:id —— 重命名会话
func AIConversationRenameHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AIConversationRenameReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		id := pathvar.Vars(r)["id"]
		resp, err := logic.NewAIConversationLogic(r.Context(), svcCtx).Rename(id, req)
		if err != nil {
			WriteLogicError(w, err, "对话不存在或已被删除", "ai conversation logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// AIConversationDeleteHandler DELETE /api/v1/ai/conversations/:id —— 删除会话
func AIConversationDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if err := logic.NewAIConversationLogic(r.Context(), svcCtx).Delete(id); err != nil {
			WriteLogicError(w, err, "对话不存在或已被删除", "ai conversation logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}
