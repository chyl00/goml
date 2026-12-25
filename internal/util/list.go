// Package util 公共工具函数：跨层复用的无业务耦合基础能力。
// 边界：仅依赖标准库 + errcode；不依赖 store/model/gateway 等业务包（避免循环依赖）。
package util

// 列表分页默认值（全平台统一，store 层 List 系列共用）
const (
	DefaultListLimit = 50  // limit <= 0 时的默认值
	MaxListLimit     = 200 // limit 上限（防滥用大查询）
)

// NormalizeListLimit 归一化列表分页参数：limit<=0 或超上限回落默认值。
// 所有 store 层 List 系列方法统一调用，替换散落各文件的重复判断。
func NormalizeListLimit(limit int) int {
	if limit <= 0 || limit > MaxListLimit {
		return DefaultListLimit
	}
	return limit
}
