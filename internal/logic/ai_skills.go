package logic

import "base/internal/types"

// builtinAISkills 返回 IDE AI 助手内置技能目录。
// 解释代码/审查代码/修复错误/生成代码作为内置技能由前端直接展示并调用；
// 代码补全内置于编辑器（complete 动作仅供编辑器补全调用，不作为技能展示），
// 联网检索是请求开关（webSearch）而不是独立动作。
func builtinAISkills() []types.AISkillOption {
	return []types.AISkillOption{
		{
			ID:          "explain",
			Name:        "解释代码",
			Description: "逐段讲解当前代码或选中片段的逻辑、流程与潜在问题",
			Action:      "explain",
			Builtin:     true,
		},
		{
			ID:          "review",
			Name:        "审查代码",
			Description: "检查正确性、边界条件、性能与安全风险，并给出可执行的修复建议",
			Action:      "review",
			Builtin:     true,
		},
		{
			ID:          "fix",
			Name:        "修复错误",
			Description: "结合报错信息或上下文定位错误，并输出修正后的代码",
			Action:      "fix",
			Builtin:     true,
		},
		{
			ID:          "generate",
			Name:        "生成代码",
			Description: "按自然语言需求生成可直接使用的代码",
			Action:      "generate",
			NeedsPrompt: true,
			Builtin:     true,
		},
	}
}
