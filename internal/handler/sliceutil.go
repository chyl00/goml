package handler

// nonNilSlice 保证 JSON 列表接口在空结果时返回 [] 而不是 null，
// 避免前端把 null 当作数组访问 .length/[0] 时抛错白屏。
func nonNilSlice[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}
