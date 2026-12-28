package gateway

import "base/internal/gateway/stats"

// 类型别名保持 gateway 包对外 API 兼容（gateway.Snapshot / gateway.Stats / NewStats）。
type Snapshot = stats.Snapshot
type Stats = stats.Stats

// NewStats 创建滑动窗口统计器（实现位于子包 gateway/stats，便于独立测试与复用）。
func NewStats() *Stats { return stats.NewStats() }
