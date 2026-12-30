package logic

import (
	"fmt"
	"strings"

	"base/internal/types"
)

const (
	aiContextSafetyTokens = 128
	aiMinOutputTokens     = 128
	aiContextTrimMarker   = "\n…（已截断）…"
)

// estimateAssistTextTokens 保守估算文本 token 数：ASCII 约 3 字符/token，非 ASCII 约 1 字符/token。
// 本地 vLLM 的真实 tokenizer 不在进程内可用，这里宁可略微高估，避免触发上游上下文超限。
func estimateAssistTextTokens(text string) int {
	if text == "" {
		return 0
	}
	ascii, nonASCII := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
		} else {
			nonASCII++
		}
	}
	tokens := ascii / 3
	if ascii%3 != 0 {
		tokens++
	}
	return tokens + nonASCII
}

func estimateAssistChatTokens(messages []types.ChatMessage) int {
	total := 16
	for _, m := range messages {
		total += 4 + estimateAssistTextTokens(m.Content)
	}
	return total
}

// modelContextWindow 返回目标模型的上下文窗口；目录未声明时对默认本地模型使用 8192 兜底。
func (l *AIAssistLogic) modelContextWindow(modelName string) int {
	if l != nil && l.svcCtx != nil && l.svcCtx.Gateway != nil {
		for _, m := range l.svcCtx.Gateway.ModelCatalog() {
			if m.Alias == modelName && m.ContextWindow > 0 {
				return m.ContextWindow
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(modelName), defaultAIAssistModel) {
		return defaultAIAssistContextWindow
	}
	return 0
}

// fitAssistContext 按模型 contextWindow 分层压缩上下文，按低优先级 → 高优先级依次处理：
// 联网检索结果 → 早期对话历史 → 引用文件 → 当前代码 → 上下文说明 → 最大输出 token 兜底。
func (l *AIAssistLogic) fitAssistContext(action string, req types.AIAssistReq, history []types.ChatMessage, sources []types.AISource, maxTokens, contextWindow int) (types.AIAssistReq, []types.ChatMessage, []types.AISource, int, []string) {
	outReq := req
	outReq.References = append([]types.AIReference(nil), req.References...)
	outHistory := append([]types.ChatMessage(nil), history...)
	outSources := append([]types.AISource(nil), sources...)
	outMaxTokens := maxTokens
	warnings := make([]string, 0)
	if contextWindow <= aiContextSafetyTokens+aiMinOutputTokens {
		return outReq, outHistory, outSources, outMaxTokens, warnings
	}
	budget := contextWindow - aiContextSafetyTokens
	if outMaxTokens > budget-aiMinOutputTokens {
		outMaxTokens = budget - aiMinOutputTokens
	}
	promptTokens := func() int {
		return estimateAssistChatTokens(l.buildMessages(action, outReq, outHistory, outSources))
	}
	over := func() bool { return promptTokens()+outMaxTokens > budget }
	if !over() {
		return outReq, outHistory, outSources, outMaxTokens, warnings
	}

	// 第一层：联网检索结果（低优先级，可先截短、减条数、必要时舍弃）。
	if len(outSources) > 0 {
		changed := false
		for i := range outSources {
			before := outSources[i].Snippet
			outSources[i].Snippet = truncateAssistRunes(before, 200, "…")
			if outSources[i].Snippet != before {
				changed = true
			}
		}
		if over() && len(outSources) > 2 {
			outSources = outSources[:2]
			changed = true
		}
		if over() && len(outSources) > 0 {
			outSources = nil
			changed = true
		}
		if changed {
			warnings = append(warnings, "已自动压缩联网检索结果以适应模型上下文窗口")
		}
	}

	// 第二层：早期对话历史。先规则压缩更早轮次，再逐条/逐轮丢弃最老的消息。
	if over() && len(outHistory) > 0 {
		changed := 0
		if len(outHistory) > 4 {
			for i := 0; i < len(outHistory)-4; i++ {
				before := outHistory[i].Content
				if outHistory[i].Role == "assistant" {
					outHistory[i].Content = truncateAssistRunes(stripAssistFencedCodeBlocks(before), 800, aiContextTrimMarker)
				} else {
					outHistory[i].Content = truncateAssistRunes(before, 800, aiContextTrimMarker)
				}
				if outHistory[i].Content != before {
					changed++
				}
			}
		}
		for over() && len(outHistory) > 2 {
			outHistory = outHistory[2:]
			changed += 2
			if changed > len(history)+len(history) {
				break
			}
		}
		if over() && len(outHistory) > 0 {
			for i := range outHistory {
				if outHistory[i].Role == "assistant" {
					before := outHistory[i].Content
					outHistory[i].Content = truncateAssistRunes(stripAssistFencedCodeBlocks(before), 800, aiContextTrimMarker)
					if outHistory[i].Content != before {
						changed++
					}
				}
			}
		}
		for over() && len(outHistory) > 0 {
			outHistory = outHistory[1:]
			changed++
		}
		if changed > 0 {
			warnings = append(warnings, fmt.Sprintf("已自动压缩 %d 条早期对话以适应模型上下文窗口", changed))
		}
	}

	// 第三层：引用文件内容，从最长文件开始二分截断；仍超限时从末尾减少引用文件。
	if over() && len(outReq.References) > 0 {
		changed := false
		for over() && len(outReq.References) > 0 {
			idx, maxLen := -1, -1
			for i := range outReq.References {
				n := len([]rune(outReq.References[i].Content))
				if n > maxLen {
					maxLen = n
					idx = i
				}
			}
			if idx < 0 {
				break
			}
			if maxLen <= 80 {
				outReq.References = outReq.References[:len(outReq.References)-1]
				changed = true
				continue
			}
			nextLen := maxLen / 2
			if nextLen < 64 {
				nextLen = 64
			}
			outReq.References[idx].Content = truncateAssistRunes(outReq.References[idx].Content, nextLen, aiContextTrimMarker)
			changed = true
		}
		if changed {
			warnings = append(warnings, "引用文件内容已自动截断以适应模型上下文窗口")
		}
	}

	// 第四层：当前代码，尽量保留靠前内容并在结果中显式标注截断。
	if over() && strings.TrimSpace(outReq.Code) != "" {
		changed := false
		for over() && strings.TrimSpace(outReq.Code) != "" {
			runes := []rune(outReq.Code)
			if len(runes) <= 80 {
				outReq.Code = ""
				changed = true
				break
			}
			nextLen := len(runes) / 2
			if nextLen < 64 {
				nextLen = 64
			}
			outReq.Code = truncateAssistRunes(outReq.Code, nextLen, aiContextTrimMarker)
			changed = true
		}
		if changed {
			warnings = append(warnings, "当前代码已自动截断以适应模型上下文窗口")
		}
	}

	// 第五层：上下文说明（保留用户问题 Prompt，最后才压缩 Context）。
	if promptTokens()+aiMinOutputTokens > budget && strings.TrimSpace(outReq.Context) != "" {
		changed := false
		for promptTokens()+aiMinOutputTokens > budget && strings.TrimSpace(outReq.Context) != "" {
			runes := []rune(outReq.Context)
			if len(runes) <= 40 {
				outReq.Context = ""
			} else {
				outReq.Context = truncateAssistRunes(outReq.Context, len(runes)/2, aiContextTrimMarker)
			}
			changed = true
		}
		if changed {
			warnings = append(warnings, "上下文说明已自动截断以适应模型上下文窗口")
		}
	}
	if promptTokens()+aiMinOutputTokens > budget && strings.TrimSpace(outReq.Prompt) != "" {
		changed := false
		for promptTokens()+aiMinOutputTokens > budget && strings.TrimSpace(outReq.Prompt) != "" {
			runes := []rune(outReq.Prompt)
			if len(runes) <= 40 {
				outReq.Prompt = ""
			} else {
				outReq.Prompt = truncateAssistRunes(outReq.Prompt, len(runes)/2, aiContextTrimMarker)
			}
			changed = true
		}
		if changed {
			warnings = append(warnings, "用户输入已自动截断以适应模型上下文窗口")
		}
	}

	// 最后兜底：钳制 maxTokens，保证 promptTokens + maxTokens <= contextWindow - 128。
	if allowed := budget - promptTokens(); outMaxTokens > allowed {
		if allowed < aiMinOutputTokens {
			allowed = aiMinOutputTokens
		}
		if allowed < 1 {
			allowed = 1
		}
		if allowed != outMaxTokens {
			outMaxTokens = allowed
			warnings = append(warnings, "已自动缩减最大输出 token 以适应模型上下文窗口")
		}
	}
	return outReq, outHistory, outSources, outMaxTokens, warnings
}

func truncateAssistRunes(text string, maxRunes int, marker string) string {
	if text == "" {
		return text
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	markerRunes := []rune(marker)
	keep := maxRunes - len(markerRunes)
	if keep <= 0 {
		return marker
	}
	if keep >= len(runes) {
		return text
	}
	return string(runes[:keep]) + marker
}

func stripAssistFencedCodeBlocks(text string) string {
	for {
		start := strings.Index(text, "```")
		if start < 0 {
			break
		}
		rest := text[start+3:]
		endRel := strings.Index(rest, "```")
		if endRel < 0 {
			return strings.TrimSpace(text[:start] + "[代码已省略]")
		}
		text = text[:start] + "[代码已省略]" + rest[endRel+3:]
	}
	return strings.TrimSpace(text)
}
