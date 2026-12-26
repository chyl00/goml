package util

import "time"

// Backoff 指数退避时长：2^attempt 秒（attempt 从 1 起）。
// 统一 scheduler/main 中重复的 time.Duration(1<<uint(attempt)) * time.Second 计算。
func Backoff(attempt int) time.Duration {
	return time.Duration(int64(1)<<uint(attempt)) * time.Second
}
