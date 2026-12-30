package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"base/internal/auth"
	"base/internal/metrics"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/internal/util"
)

const (
	maxAIAssistCodeBytes         = 64 * 1024 // 单次代码片段上限 64KB
	maxAIAssistContextBytes      = 8 * 1024  // 上下文/提示词上限 8KB
	maxAIAssistReferenceFiles    = 8         // 单次请求最多引用文件数
	maxAIAssistReferenceBytes    = 48 * 1024 // 引用文件内容总字节上限
	maxAIAssistReferencePath     = 512       // 单个引用文件路径字节上限
	maxAIAssistHistoryMessages   = 12        // 多轮对话最多携带 12 条历史
	maxAIAssistHistoryBytes      = 32 * 1024 // 历史消息总字节上限
	maxAIAssistTokens            = 8192      // 单次输出 token 硬上限
	defaultAIAssistTokens        = 2048
	defaultAIAssistModel         = "qwen-7b" // 免费 AI 辅助默认走本地 vLLM
	defaultAIAssistContextWindow = 8192      // 与 vLLM --max-model-len 保持同步
	defaultAIAssistTimeoutSec    = 90
)

// ErrAIUnavailable AI 辅助依赖不可用（网关未初始化/上游 vLLM 不可达/超时/熔断），handler 映射 503。
var ErrAIUnavailable = errors.New("ai assist unavailable")

// ErrAIQuotaExceeded 免费 AI 辅助超过每用户限流/并发/日 token 配额，handler 映射 429。
var ErrAIQuotaExceeded = errors.New("ai assist quota exceeded")

// ErrAIContextExceeded 模型上下文窗口不足，handler 映射 422 并提示用户精简输入。
var ErrAIContextExceeded = errors.New("ai assist context exceeded")

// AIAssistLogic AI 智能辅助编辑（代码补全/错误修复/逻辑生成/解释/审查/对话/联网检索）
// 复用推理网关 PlaygroundCall 走真实 LLM 调用；支持模型选择与可选联网检索增强。
type AIAssistLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAIAssistLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AIAssistLogic {
	return &AIAssistLogic{ctx: ctx, svcCtx: svcCtx}
}

// ConfigInfo 返回 AI 助手配置目录（可选模型/供应商/联网检索开关/免费额度限制），密钥脱敏。
func (l *AIAssistLogic) ConfigInfo() *types.AIAssistConfigResp {
	resp := &types.AIAssistConfigResp{
		DefaultModel:       l.assistModel(),
		Skills:             builtinAISkills(),
		WebSearchEnabled:   l.svcCtx.Config.AI.WebSearchEnabled,
		WebSearchEndpoint:  strings.TrimSpace(l.svcCtx.Config.AI.WebSearchEndpoint),
		MaxCodeBytes:       maxAIAssistCodeBytes,
		MaxContextBytes:    maxAIAssistContextBytes,
		MaxReferenceFiles:  maxAIAssistReferenceFiles,
		MaxReferenceBytes:  maxAIAssistReferenceBytes,
		PerUserRPM:         l.svcCtx.Config.AI.PerUserRPM,
		PerUserConcurrency: l.svcCtx.Config.AI.PerUserConcurrency,
		PerUserDailyTokens: l.svcCtx.Config.AI.PerUserDailyTokens,
		RequestTimeoutSec:  l.requestTimeout(),
		Models:             []types.AIModelOption{},
		Providers:          []types.AIProviderOption{},
	}
	if resp.WebSearchEndpoint == "" {
		resp.WebSearchEndpoint = defaultWebSearchEndpoint
	}
	if l.svcCtx.Gateway != nil {
		models := l.svcCtx.Gateway.ModelCatalog()
		allowed := l.allowedModelSet()
		hasDefault := false
		for _, m := range models {
			if allowed != nil {
				if _, ok := allowed[m.Alias]; !ok {
					continue
				}
			}
			if m.Alias == resp.DefaultModel {
				hasDefault = true
			}
			resp.Models = append(resp.Models, types.AIModelOption{
				ID:            m.Alias,
				Label:         modelLabel(m.Alias, m.Alias),
				Source:        "platform",
				Capabilities:  m.Capabilities,
				ContextWindow: m.ContextWindow,
				Providers:     m.Providers,
				HasLocal:      m.HasLocal,
			})
		}
		if !hasDefault && resp.DefaultModel != "" {
			resp.Models = append([]types.AIModelOption{{ID: resp.DefaultModel, Label: modelLabel(resp.DefaultModel, resp.DefaultModel), Source: "platform"}}, resp.Models...)
		}
		for _, p := range l.svcCtx.Gateway.ProviderCatalog() {
			resp.Providers = append(resp.Providers, types.AIProviderOption{
				Name:     p.Name,
				Type:     p.Type,
				BaseURL:  p.BaseURL,
				HasKey:   p.HasKey,
				Disabled: p.Disabled,
				Healthy:  p.Healthy,
			})
		}
	} else if resp.DefaultModel != "" {
		resp.Models = append(resp.Models, types.AIModelOption{ID: resp.DefaultModel, Label: modelLabel(resp.DefaultModel, resp.DefaultModel), Source: "platform"})
	}
	// 用户自己接入的 OpenAI 兼容 API 模型：仅返回当前登录用户自己的、已启用的配置（密钥不回传）。
	if l.svcCtx.AIProviders != nil {
		user := aiAssistUser(l.ctx)
		if user != "" && user != "anonymous" {
			if rows, listErr := l.svcCtx.AIProviders.ListAIProviders(l.ctx, user); listErr == nil {
				for i := range rows {
					if !rows[i].Enabled {
						continue
					}
					resp.Models = append(resp.Models, types.AIModelOption{
						ID:           fmt.Sprintf("custom:%d", rows[i].ID),
						Label:        fmt.Sprintf("%s（%s）", rows[i].Name, rows[i].Model),
						Source:       "custom",
						Capabilities: []string{"chat"},
						Providers:    []string{"custom-api"},
					})
				}
			}
		}
	}
	return resp
}

func modelLabel(id, label string) string {
	if strings.EqualFold(id, "qwen-7b") {
		return "Qwen-7B（平台内置）"
	}
	if label != "" {
		return label
	}
	return id
}

// Assist AI 辅助：校验参数、可选联网检索、组装上下文并调用真实 LLM。
// 免费本地模型路径内置每用户配额护栏、降级计数与端到端可观测指标。
func (l *AIAssistLogic) Assist(req types.AIAssistReq) (resp *types.AIAssistResp, err error) {
	started := time.Now()
	metricsAction := "invalid"
	metricsModel := "unknown"
	inflightModel := ""
	defer func() {
		if inflightModel != "" {
			metrics.DecAIAssistInflight(inflightModel)
		}
		status := "ok"
		switch {
		case err == nil && resp != nil && len(resp.Warnings) > 0:
			status = "degraded"
		case err == nil:
			status = "ok"
		case errors.Is(err, ErrInvalidArgument), errors.Is(err, ErrAIContextExceeded):
			status = "invalid"
		case errors.Is(err, ErrAIQuotaExceeded):
			status = "rate_limited"
		case errors.Is(err, ErrAIUnavailable):
			status = "unavailable"
		default:
			status = "error"
		}
		var promptTokens, completionTokens int
		if resp != nil {
			promptTokens, completionTokens = resp.PromptTokens, resp.CompletionTokens
			if resp.Model != "" {
				metricsModel = resp.Model
			}
		}
		metrics.ObserveAIAssistRequest(metricsAction, metricsModel, status, time.Since(started).Seconds(), promptTokens, completionTokens)
	}()

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "complete", "fix", "generate", "explain", "chat", "review", "search":
		metricsAction = action
	default:
		return nil, fmt.Errorf("%w: unsupported action %q", ErrInvalidArgument, req.Action)
	}
	user := aiAssistUser(l.ctx)
	usageOwner := usageOwnerFromContext(l.ctx)
	persistConversation := l.svcCtx.AIConversations != nil && user != "" && user != "anonymous"
	conversationID := strings.TrimSpace(req.ConversationID)
	repoID := strings.TrimSpace(req.RepoID)
	if len(conversationID) > maxAIConversationIDLen {
		return nil, fmt.Errorf("%w: conversationId too long", ErrInvalidArgument)
	}
	if len(repoID) > maxAIRepoIDLen {
		return nil, fmt.Errorf("%w: repoId too long", ErrInvalidArgument)
	}
	if len(req.UserMessage) > maxAIUserMessageBytes {
		return nil, fmt.Errorf("%w: userMessage exceeds %d bytes", ErrInvalidArgument, maxAIUserMessageBytes)
	}
	if action != "generate" && action != "chat" && action != "search" && strings.TrimSpace(req.Code) == "" && len(req.References) == 0 {
		return nil, fmt.Errorf("%w: code is required for action %q", ErrInvalidArgument, action)
	}
	if action == "search" && strings.TrimSpace(req.Prompt) == "" && strings.TrimSpace(req.Context) == "" {
		return nil, fmt.Errorf("%w: prompt is required for web search", ErrInvalidArgument)
	}
	if len(req.Code) > maxAIAssistCodeBytes {
		return nil, fmt.Errorf("%w: code exceeds %d bytes", ErrInvalidArgument, maxAIAssistCodeBytes)
	}
	if refErr := validateAssistReferences(req.References); refErr != nil {
		return nil, refErr
	}
	if len(req.Context) > maxAIAssistContextBytes {
		return nil, fmt.Errorf("%w: context exceeds %d bytes", ErrInvalidArgument, maxAIAssistContextBytes)
	}
	if len(req.Prompt) > maxAIAssistContextBytes {
		return nil, fmt.Errorf("%w: prompt exceeds %d bytes", ErrInvalidArgument, maxAIAssistContextBytes)
	}
	if len(req.Language) > 32 {
		return nil, fmt.Errorf("%w: language name too long", ErrInvalidArgument)
	}
	if len(req.FileName) > 256 {
		return nil, fmt.Errorf("%w: fileName too long", ErrInvalidArgument)
	}
	if len(req.Model) > 64 {
		return nil, fmt.Errorf("%w: model name too long", ErrInvalidArgument)
	}
	if req.Temperature != nil && (*req.Temperature < 0 || *req.Temperature > 2) {
		return nil, fmt.Errorf("%w: temperature must be in [0, 2]", ErrInvalidArgument)
	}
	if req.MaxTokens < 0 || req.MaxTokens > maxAIAssistTokens {
		return nil, fmt.Errorf("%w: maxTokens must be in [0, %d]", ErrInvalidArgument, maxAIAssistTokens)
	}
	history, err := validateAssistHistory(req.History)
	if err != nil {
		return nil, err
	}
	var existingConv *store.AIConversationRow
	if persistConversation && conversationID != "" {
		conv, getErr := l.svcCtx.AIConversations.GetAIConversation(l.ctx, conversationID, user)
		if getErr != nil {
			if errors.Is(getErr, store.ErrNotFound) {
				return nil, aiConversationNotFound()
			}
			return nil, fmt.Errorf("%w: load conversation failed: %v", ErrAIUnavailable, getErr)
		}
		if repoID != "" && conv.RepoID != "" && conv.RepoID != repoID {
			return nil, aiConversationNotFound()
		}
		rows, listErr := l.svcCtx.AIConversations.ListAIMessages(l.ctx, conv.ID, user)
		if listErr != nil {
			return nil, fmt.Errorf("%w: load conversation messages failed: %v", ErrAIUnavailable, listErr)
		}
		// 已有会话以服务端持久化历史为准，避免前端重复/漂移携带 history。
		if storedHistory := historyFromStoredMessages(rows); len(storedHistory) > 0 {
			history = storedHistory
		}
		existingConv = conv
	}
	var customProvider *store.AIProviderRow
	modelName := ""
	requestedModel := strings.TrimSpace(req.Model)
	if customID, isCustom, parseErr := parseCustomAIProviderID(requestedModel); isCustom {
		if parseErr != nil {
			metrics.IncAIAssistRejected("invalid_model")
			return nil, fmt.Errorf("%w: %v", ErrInvalidArgument, parseErr)
		}
		if l.svcCtx.AIProviders == nil {
			return nil, fmt.Errorf("%w: ai provider store not initialized", ErrAIUnavailable)
		}
		owner := aiAssistUser(l.ctx)
		if owner == "" || owner == "anonymous" {
			return nil, fmt.Errorf("%w: 用户身份无效", ErrInvalidArgument)
		}
		row, getErr := l.svcCtx.AIProviders.GetAIProvider(l.ctx, customID, owner)
		if getErr != nil {
			metrics.IncAIAssistRejected("invalid_model")
			return nil, fmt.Errorf("%w: 自定义模型不存在或无权访问", ErrInvalidArgument)
		}
		if !row.Enabled {
			metrics.IncAIAssistRejected("invalid_model")
			return nil, fmt.Errorf("%w: 自定义模型已停用", ErrInvalidArgument)
		}
		customProvider = row
		modelName = fmt.Sprintf("custom:%d", row.ID)
	} else {
		if l.svcCtx.Gateway == nil {
			return nil, fmt.Errorf("%w: gateway not initialized", ErrAIUnavailable)
		}
		var resolveErr error
		modelName, resolveErr = l.resolveModel(requestedModel)
		if resolveErr != nil {
			metrics.IncAIAssistRejected("invalid_model")
			return nil, resolveErr
		}
	}
	metricsModel = modelName

	// 免费 AI 辅助护栏：在任何联网检索/LLM 调用之前占用配额，避免被脚本刷爆共享 GPU。
	aiCfg := l.svcCtx.Config.AI
	if reason := aiAssistGuardDefault.acquire(user, aiCfg.PerUserRPM, aiCfg.PerUserConcurrency, aiCfg.PerUserDailyTokens, time.Now()); reason != "" {
		metrics.IncAIAssistRejected(reason)
		return nil, fmt.Errorf("%w: %s", ErrAIQuotaExceeded, aiAssistLimitMessage(reason))
	}
	defer aiAssistGuardDefault.release(user)
	inflightModel = modelName
	metrics.IncAIAssistInflight(modelName)

	warnings := make([]string, 0)
	sources := make([]types.AISource, 0)
	if req.WebSearch || action == "search" {
		query := strings.TrimSpace(req.Prompt)
		if query == "" {
			query = strings.TrimSpace(req.Context)
		}
		if len([]rune(query)) > 300 {
			query = string([]rune(query)[:300])
		}
		if !l.svcCtx.Config.AI.WebSearchEnabled {
			warnings = append(warnings, "联网检索已被服务端配置禁用，已仅使用模型知识回答")
			metrics.IncAIAssistDegradation("websearch_disabled")
		} else {
			timeout := l.svcCtx.Config.AI.WebSearchTimeoutSeconds
			if timeout <= 0 {
				timeout = 8
			}
			searchStart := time.Now()
			searchCtx, cancel := context.WithTimeout(l.ctx, time.Duration(timeout)*time.Second)
			found, searchErr := webSearchFunc(searchCtx, l.svcCtx.Config.AI.WebSearchEndpoint, query, defaultWebSearchResults)
			cancel()
			elapsed := time.Since(searchStart).Seconds()
			if searchErr != nil {
				metrics.ObserveAIAssistWebSearch("error", elapsed)
				metrics.IncAIAssistDegradation("websearch_failed")
				warnings = append(warnings, fmt.Sprintf("联网检索失败，已降级为模型知识回答：%v", searchErr))
			} else if len(found) == 0 {
				metrics.ObserveAIAssistWebSearch("empty", elapsed)
				metrics.IncAIAssistDegradation("websearch_empty")
				warnings = append(warnings, "联网检索未返回结果，已降级为模型知识回答")
			} else {
				metrics.ObserveAIAssistWebSearch("ok", elapsed)
				sources = found
			}
		}
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = l.svcCtx.Config.AI.AssistMaxTokens
		if maxTokens <= 0 {
			maxTokens = defaultAIAssistTokens
		}
	}
	if maxTokens > maxAIAssistTokens {
		maxTokens = maxAIAssistTokens
	}
	fitReq, fitHistory, promptSources, fitMaxTokens, budgetWarnings := l.fitAssistContext(
		action, req, history, sources, maxTokens, l.modelContextWindow(modelName),
	)
	if len(budgetWarnings) > 0 {
		warnings = append(warnings, budgetWarnings...)
		metrics.IncAIAssistDegradation("context_compressed")
	}
	messages := l.buildMessages(action, fitReq, fitHistory, promptSources)
	start := time.Now()
	requestID := util.NewRequestID("ai")
	playgroundReq := types.PlaygroundReq{
		Model:       modelName,
		Messages:    messages,
		Temperature: req.Temperature,
		MaxTokens:   intPtr(fitMaxTokens),
	}
	callCtx := l.ctx
	cancelCall := func() {}
	if timeout := l.requestTimeout(); timeout > 0 {
		callCtx, cancelCall = context.WithTimeout(l.ctx, time.Duration(timeout)*time.Second)
	}
	usageModel := modelName
	usageProvider := "gateway"
	if customProvider != nil {
		usageModel = customProvider.Model
		usageProvider = "custom-api"
	}
	var callResp *types.PlaygroundResp
	if customProvider != nil {
		customResp, callErr := l.callCustomProvider(callCtx, customProvider, messages, req.Temperature, fitMaxTokens)
		cancelCall()
		if callErr != nil {
			recordInferenceUsage(l.ctx, l.svcCtx.Store, "ai-assist", usageOwner, requestID, usageProvider, usageModel,
				0, 0, float64(time.Since(start).Microseconds())/1000, 0, 502, callErr.Error())
			return nil, classifyAIAssistCallError(callErr)
		}
		if customResp == nil {
			recordInferenceUsage(l.ctx, l.svcCtx.Store, "ai-assist", usageOwner, requestID, usageProvider, usageModel,
				0, 0, float64(time.Since(start).Microseconds())/1000, 0, 502, "empty custom model response")
			return nil, fmt.Errorf("%w: AI assist call failed: empty custom model response", ErrAIUnavailable)
		}
		callResp = &types.PlaygroundResp{
			Content:          customResp.Content,
			Model:            customResp.Model,
			Provider:         "custom-api",
			LatencyMs:        customResp.LatencyMs,
			PromptTokens:     customResp.PromptTokens,
			CompletionTokens: customResp.CompletionTokens,
		}
	} else {
		var callErr error
		callResp, callErr = l.svcCtx.Gateway.PlaygroundCall(callCtx, playgroundReq)
		cancelCall()
		if callErr != nil {
			recordInferenceUsage(l.ctx, l.svcCtx.Store, "ai-assist", usageOwner, requestID, usageProvider, usageModel,
				0, 0, float64(time.Since(start).Microseconds())/1000, 0, 502, callErr.Error())
			return nil, classifyAIAssistCallError(callErr)
		}
		if callResp == nil {
			recordInferenceUsage(l.ctx, l.svcCtx.Store, "ai-assist", usageOwner, requestID, usageProvider, usageModel,
				0, 0, float64(time.Since(start).Microseconds())/1000, 0, 502, "empty gateway response")
			return nil, fmt.Errorf("%w: AI assist call failed: empty gateway response", ErrAIUnavailable)
		}
	}
	aiAssistGuardDefault.addTokens(user, callResp.PromptTokens+callResp.CompletionTokens, time.Now())
	latency := callResp.LatencyMs
	if latency <= 0 {
		latency = float64(time.Since(start).Milliseconds())
	}
	if callResp.Model != "" {
		usageModel = callResp.Model
	}
	usageProvider = callResp.Provider
	if usageProvider == "" {
		usageProvider = "gateway"
	}
	recordInferenceUsage(l.ctx, l.svcCtx.Store, "ai-assist", usageOwner, requestID, usageProvider, usageModel,
		callResp.PromptTokens, callResp.CompletionTokens, latency, callResp.TotalCost, 200, "")
	explanation := fmt.Sprintf("由 %s 模型生成（provider: %s，延迟 %.0fms，token: %d+%d）",
		callResp.Model, callResp.Provider, latency, callResp.PromptTokens, callResp.CompletionTokens)
	if len(sources) > 0 {
		explanation += fmt.Sprintf("，已检索 %d 条网络资料", len(sources))
	}
	resp = &types.AIAssistResp{
		Action:           action,
		Suggestion:       callResp.Content,
		Explanation:      explanation,
		Model:            callResp.Model,
		Provider:         callResp.Provider,
		LatencyMs:        latency,
		PromptTokens:     callResp.PromptTokens,
		CompletionTokens: callResp.CompletionTokens,
		TotalCost:        callResp.TotalCost,
		Sources:          sources,
		Warnings:         warnings,
	}
	if persistConversation {
		convID, saveErr := l.persistAssistTurn(user, existingConv, repoID, action, req, modelName, resp)
		if saveErr != nil {
			warnings = append(warnings, "本轮对话记录保存失败，回答仍可正常查看")
		}
		resp.ConversationID = convID
		resp.Warnings = warnings
	}
	return resp, nil
}

// persistAssistTurn 将一轮用户消息与助手回答落库；新会话首次调用自动创建。
func (l *AIAssistLogic) persistAssistTurn(user string, existing *store.AIConversationRow, repoID, action string,
	req types.AIAssistReq, modelName string, resp *types.AIAssistResp) (string, error) {
	st := l.svcCtx.AIConversations
	if st == nil {
		return "", nil
	}
	userMetaObj := map[string]any{
		"action":    action,
		"fileName":  strings.TrimSpace(req.FileName),
		"webSearch": req.WebSearch,
		"model":     modelName,
	}
	if len(req.References) > 0 {
		paths := make([]string, 0, len(req.References))
		for _, ref := range req.References {
			if p := strings.TrimSpace(ref.Path); p != "" {
				paths = append(paths, p)
			}
		}
		userMetaObj["references"] = paths
	}
	userMeta, err := json.Marshal(userMetaObj)
	if err != nil {
		userMeta = []byte("{}")
	}
	assistantMeta, err := json.Marshal(resp)
	if err != nil {
		assistantMeta = []byte("{}")
	}
	messages := []store.AIMessageRow{
		{Role: "user", Content: deriveAIUserMessage(action, req), Meta: userMeta},
		{Role: "assistant", Content: resp.Suggestion, Meta: assistantMeta},
	}
	if existing == nil {
		conv := &store.AIConversationRow{
			ID: util.NewRequestID("conv"), Owner: user, RepoID: repoID, Title: autoAIConversationTitle(req),
		}
		if createErr := st.CreateAIConversation(l.ctx, conv, messages); createErr != nil {
			return "", createErr
		}
		return conv.ID, nil
	}
	if appendErr := st.AppendAIMessages(l.ctx, existing.ID, user, messages); appendErr != nil {
		return existing.ID, appendErr
	}
	return existing.ID, nil
}

func validateAssistReferences(refs []types.AIReference) error {
	if len(refs) > maxAIAssistReferenceFiles {
		return fmt.Errorf("%w: references exceeds %d files", ErrInvalidArgument, maxAIAssistReferenceFiles)
	}
	total := 0
	for _, ref := range refs {
		path := strings.TrimSpace(ref.Path)
		if path == "" {
			return fmt.Errorf("%w: reference path is required", ErrInvalidArgument)
		}
		if len(path) > maxAIAssistReferencePath {
			return fmt.Errorf("%w: reference path too long", ErrInvalidArgument)
		}
		if len(ref.Language) > 32 {
			return fmt.Errorf("%w: reference language too long", ErrInvalidArgument)
		}
		total += len(ref.Content)
		if total > maxAIAssistReferenceBytes {
			return fmt.Errorf("%w: references exceed %d bytes", ErrInvalidArgument, maxAIAssistReferenceBytes)
		}
	}
	return nil
}

func validateAssistHistory(history []types.ChatMessage) ([]types.ChatMessage, error) {
	if len(history) == 0 {
		return nil, nil
	}
	if len(history) > maxAIAssistHistoryMessages {
		history = history[len(history)-maxAIAssistHistoryMessages:]
	}
	total := 0
	out := make([]types.ChatMessage, 0, len(history))
	for _, m := range history {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			return nil, fmt.Errorf("%w: history role must be user or assistant", ErrInvalidArgument)
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		total += len(content)
		if total > maxAIAssistHistoryBytes {
			return nil, fmt.Errorf("%w: history exceeds %d bytes", ErrInvalidArgument, maxAIAssistHistoryBytes)
		}
		out = append(out, types.ChatMessage{Role: role, Content: content})
	}
	return out, nil
}

// classifyAIAssistCallError 区分“上下文超长”与真正的上游不可用，避免把用户输入问题误报成服务故障。
func classifyAIAssistCallError(callErr error) error {
	if isAssistContextLengthError(callErr) {
		return fmt.Errorf("%w: 输入内容超过模型上下文窗口，请减少引用文件或缩短代码后重试", ErrAIContextExceeded)
	}
	return fmt.Errorf("%w: AI assist call failed: %v", ErrAIUnavailable, callErr)
}

func isAssistContextLengthError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"maximum context length", "context length", "context window", "max_model_len",
		"input length", "too many tokens", "prompt is too long", "input is too long",
		"token limit", "exceeds the maximum", "上下文窗口", "上下文长度", "超出最大",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (l *AIAssistLogic) resolveModel(requested string) (string, error) {
	defaultModel := l.assistModel()
	modelName := strings.TrimSpace(requested)
	allowed := l.allowedModelSet()
	if modelName == "" {
		return defaultModel, nil
	}
	models := l.svcCtx.Gateway.ModelCatalog()
	if len(models) == 0 {
		if allowed != nil {
			if _, ok := allowed[modelName]; !ok {
				return "", fmt.Errorf("%w: model %q is not allowed for AI assist (available: %s)", ErrInvalidArgument, modelName, strings.Join(l.allowedModelList(), ", "))
			}
		}
		return modelName, nil
	}
	ids := make([]string, 0, len(models))
	inCatalog := false
	allowedSet := map[string]struct{}{}
	for _, m := range models {
		if m.Alias == modelName {
			inCatalog = true
		}
		if allowed != nil {
			if _, ok := allowed[m.Alias]; !ok {
				continue
			}
			allowedSet[m.Alias] = struct{}{}
		}
		ids = append(ids, m.Alias)
	}
	if allowed != nil {
		if _, ok := allowedSet[modelName]; ok {
			return modelName, nil
		}
		if inCatalog {
			return "", fmt.Errorf("%w: model %q is not allowed for AI assist (available: %s)", ErrInvalidArgument, modelName, strings.Join(ids, ", "))
		}
	} else if inCatalog {
		return modelName, nil
	}
	return "", fmt.Errorf("%w: unknown model %q (available: %s)", ErrInvalidArgument, modelName, strings.Join(ids, ", "))
}

func (l *AIAssistLogic) buildMessages(action string, req types.AIAssistReq, history []types.ChatMessage, sources []types.AISource) []types.ChatMessage {
	systemPrompt := l.buildSystemPrompt(action, req.Language)
	if len(sources) > 0 {
		systemPrompt += "\n\n以下是实时联网检索到的参考资料，请优先结合资料回答，并用 [编号] 标注引用来源；资料不足时明确说明。\n" +
			formatWebSourcesForPrompt(sources)
	}
	messages := make([]types.ChatMessage, 0, len(history)+2)
	messages = append(messages, types.ChatMessage{Role: "system", Content: systemPrompt})
	messages = append(messages, history...)
	messages = append(messages, types.ChatMessage{Role: "user", Content: l.buildUserPrompt(action, req)})
	return messages
}

// buildSystemPrompt 按 action 构建 system prompt（默认使用简体中文，避免本地模型被英文提示词带偏）
func (l *AIAssistLogic) buildSystemPrompt(action, language string) string {
	base := "你是内嵌在在线 IDE 中的资深 AI 编程助手，回答需准确、简洁且达到生产可用标准。除非用户明确要求使用其他语言，否则请始终使用简体中文回答；代码、命令和专有名词可保留英文。"
	switch action {
	case "complete":
		return base + " 你的任务：根据上下文补全接下来的代码（如 import、函数签名、缺失逻辑）。只输出补全的代码本身，不要加 markdown 代码块围栏，也不要写解释。"
	case "fix":
		return base + " 你的任务：定位代码中的错误并给出修正后的完整版本。只输出修正后的代码本身，不要加 markdown 代码块围栏，也不要写解释。"
	case "generate":
		return base + " 你的任务：根据用户需求生成代码。只输出生成的代码本身，不要加 markdown 代码块围栏，也不要写解释。"
	case "explain":
		return base + " 你的任务：用清晰简洁的中文 Markdown 解释代码的功能、逻辑流程以及潜在问题。"
	case "review":
		return base + " 你的任务：进行严格的代码审查，用简洁的中文 Markdown 列出具体缺陷或风险（正确性、边界条件、性能、安全）及可执行的修复建议。"
	case "search":
		return base + " 你的任务：结合提供的联网检索结果用简体中文回答技术问题，并用 [n] 标注引用来源；若检索结果不足，请明确说明并给出尽量可靠的中文建议。"
	case "chat":
		return base + " 你是一个擅长协作的编程助手，帮助用户理解、修改、调试和扩展当前文件。请优先给出具体代码和简短的中文 Markdown 说明。"
	}
	return base
}

// buildUserPrompt 按 action 构建 user prompt，并附加 AI 输入框引用的代码文件作为模型输入。
func (l *AIAssistLogic) buildUserPrompt(action string, req types.AIAssistReq) string {
	return l.buildActionUserPrompt(action, req) + formatAssistReferences(req.References)
}

func formatAssistReferences(refs []types.AIReference) string {
	if len(refs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n以下是用户引用的代码文件，请结合这些文件内容回答：\n")
	for _, ref := range refs {
		lang := strings.TrimSpace(ref.Language)
		if lang == "" {
			lang = "text"
		}
		b.WriteString(fmt.Sprintf("文件: %s\n```%s\n%s\n```\n", strings.TrimSpace(ref.Path), lang, ref.Content))
	}
	return b.String()
}

func (l *AIAssistLogic) buildActionUserPrompt(action string, req types.AIAssistReq) string {
	lang := req.Language
	if lang == "" {
		lang = "text"
	}
	header := ""
	if req.FileName != "" {
		header += fmt.Sprintf("文件: %s\n", req.FileName)
	}
	switch action {
	case "complete":
		return fmt.Sprintf("%s语言: %s\n上下文: %s\n\n代码:\n```%s\n%s\n```\n\n请根据上下文补全接下来的合理代码。",
			header, lang, req.Context, lang, req.Code)
	case "fix":
		if strings.TrimSpace(req.Code) == "" {
			return fmt.Sprintf("%s语言: %s\n报错/上下文: %s\n\n请修复下面引用代码中的错误并输出修正后的代码。",
				header, lang, req.Context)
		}
		return fmt.Sprintf("%s语言: %s\n报错/上下文: %s\n\n代码:\n```%s\n%s\n```\n\n请修复所有错误并输出修正后的代码。",
			header, lang, req.Context, lang, req.Code)
	case "generate":
		b := fmt.Sprintf("%s语言: %s\n需求: %s\n", header, lang, req.Prompt)
		if req.Context != "" {
			b += fmt.Sprintf("上下文: %s\n", req.Context)
		}
		if strings.TrimSpace(req.Code) != "" {
			b += fmt.Sprintf("已有代码:\n```%s\n%s\n```\n", lang, req.Code)
		}
		return b + "\n请按以上需求生成生产可用的代码。"
	case "explain":
		if strings.TrimSpace(req.Code) == "" {
			return fmt.Sprintf("%s语言: %s\n\n请用简体中文解释下面引用代码的功能、逻辑流程及潜在问题。", header, lang)
		}
		return fmt.Sprintf("%s语言: %s\n\n代码:\n```%s\n%s\n```\n\n请用简体中文解释这段代码的功能、逻辑流程及潜在问题。",
			header, lang, lang, req.Code)
	case "review":
		if strings.TrimSpace(req.Code) == "" {
			return fmt.Sprintf("%s语言: %s\n关注点: %s\n\n请用简体中文审查下面引用的代码，列出具体问题及修复建议。",
				header, lang, req.Context)
		}
		return fmt.Sprintf("%s语言: %s\n关注点: %s\n\n代码:\n```%s\n%s\n```\n\n请用简体中文审查这段代码，列出具体问题及修复建议。",
			header, lang, req.Context, lang, req.Code)
	case "search":
		return fmt.Sprintf("%s问题: %s\n上下文: %s\n%s\n\n请使用简体中文回答。", header, req.Prompt, req.Context, req.Code)
	case "chat":
		b := fmt.Sprintf("%s用户请求: %s\n", header, req.Prompt)
		if req.Context != "" {
			b += fmt.Sprintf("上下文: %s\n", req.Context)
		}
		if req.Code != "" {
			b += fmt.Sprintf("当前代码 (%s):\n```%s\n%s\n```\n", lang, lang, req.Code)
		}
		return b + "\n请使用简体中文回答。"
	}
	return req.Code
}

// assistModel 返回 AI 辅助使用的默认模型名（配置优先，默认 qwen-7b 免费本地模型）
func (l *AIAssistLogic) assistModel() string {
	if l.svcCtx.Config.AI.AssistModel != "" {
		return l.svcCtx.Config.AI.AssistModel
	}
	return defaultAIAssistModel
}

// allowedModelSet 返回免费 AI 辅助模型白名单（nil 表示不限制）。
func (l *AIAssistLogic) allowedModelSet() map[string]struct{} {
	allowed := l.svcCtx.Config.AI.AllowedModels
	if len(allowed) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(allowed))
	for _, m := range allowed {
		if m = strings.TrimSpace(m); m != "" {
			set[m] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

func (l *AIAssistLogic) allowedModelList() []string {
	out := make([]string, 0, len(l.svcCtx.Config.AI.AllowedModels))
	for _, m := range l.svcCtx.Config.AI.AllowedModels {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

func (l *AIAssistLogic) requestTimeout() int {
	if l.svcCtx.Config.AI.RequestTimeoutSeconds > 0 {
		return l.svcCtx.Config.AI.RequestTimeoutSeconds
	}
	return defaultAIAssistTimeoutSec
}

// aiAssistUser 从已鉴权 JWT claims 取用户名作为配额键；dev/测试无 claims 时归入 anonymous。
func aiAssistUser(ctx context.Context) string {
	if claims := auth.FromContext(ctx); claims != nil {
		if sub := strings.TrimSpace(claims.Subject); sub != "" {
			return sub
		}
	}
	return "anonymous"
}

// intPtr 辅助：指针构造
func intPtr(v int) *int { return &v }

// parseCustomAIProviderID 解析 "custom:<id>" 引用；非 custom 前缀返回 isCustom=false。
func parseCustomAIProviderID(requested string) (id int64, isCustom bool, err error) {
	s := strings.TrimSpace(requested)
	if !strings.HasPrefix(strings.ToLower(s), "custom:") {
		return 0, false, nil
	}
	raw := strings.TrimSpace(s[len("custom:"):])
	id, err = strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, true, fmt.Errorf("invalid custom model reference")
	}
	return id, true, nil
}
