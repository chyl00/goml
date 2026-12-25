package util

import "encoding/json"

// MarshalJSON 序列化 v；失败或空结果时返回 fallback（store 层 JSONB 列写入统一入口）。
// 替代 store 包内重复定义的 mustJSON。
func MarshalJSON(v any, fallback string) []byte {
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 {
		return []byte(fallback)
	}
	return b
}
