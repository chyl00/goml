// Package util 公共工具函数：跨层复用的无业务耦合基础能力。
// 边界：仅依赖标准库 + errcode；不依赖 store/model/gateway 等业务包（避免循环依赖）。
package util

// 列表分页默认值（全平台统一，store 层 List 系列共用）
const (
	DefaultListLimit = 50  // limit <= 0 时的默认值
	MaxListLimit     = 200 // limit 上限（防滥用大查询）
)

// NormalizeListLimit 归一化列表分页参数：limit<=0 回落默认值，超过上限则截断为上限。
// 注意：不要把「超过上限」回落为默认值 50 —— 调用方显式要求大页（如配额统计、DAG）
// 时会被静默缩成 50 条，导致配额绕过 / 数据截断（审计 P1-5）。
// 所有 store 层 List 系列方法统一调用。
func NormalizeListLimit(limit int) int {
	if limit <= 0 {
		return DefaultListLimit
	}
	if limit > MaxListLimit {
		return MaxListLimit
	}
	return limit
}
