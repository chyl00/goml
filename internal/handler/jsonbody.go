package handler

import (
	"encoding/json"
	"io"
	"net/http"
)

// decodeJSONBody 用标准库解析 JSON 请求体。
//
// 为什么不用 go-zero 的 httpx.Parse：
//  1. httpx.Parse 基于 mapping，无法解析 any 字段（如 config/metrics/hyperparams/params），
//     对含 JSON 自由结构的请求体会直接返回 invalid json body；
//  2. httpx.Parse 将未标注 `,optional` 的字段视为必填，而本项目的既有契约是
//     「缺省字段走 logic 默认值、必填校验由 logic 统一负责」，两者行为不一致。
//
// 标准库 json.Decode 会忽略缺失/未知字段并原生支持 any，必填校验统一交由 logic 层，
// 与既有业务语义保持一致。
func decodeJSONBody(r *http.Request, dst any) error {
	if r.Body == nil {
		return io.EOF
	}
	// 统一限制 JSON 请求体大小（1MB），防止未鉴权/低权限请求用超大 body 占用内存（审计 P2）
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	return json.NewDecoder(r.Body).Decode(dst)
}
