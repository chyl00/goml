// Package errcode 统一错误码枚举与 HTTP 响应。
// 设计：错误码集中定义，handler 不再散落 422/401/500 硬编码；
// 前端可按 code 做统一处理（如 401 跳登录、429 限流提示）。
package errcode // 错误码层：HTTP 传输层的错误关注点

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx" // go-zero HTTP 工具

	"base/internal/types" // Envelope 响应体
)

// ErrCode 是业务错误码枚举（前端按 code 分支处理）
type ErrCode int

const (
	// ErrValidation 用户字段/参数校验失败（请求参数、路径参数、查询参数不合法）
	ErrValidation ErrCode = 400
	// ErrInvalidRequest 参数错误（JSON 解析失败/路径参数缺失）
	ErrInvalidRequest ErrCode = 422
	// ErrUnauthorized 鉴权失败（token 无效/凭据错误）
	ErrUnauthorized ErrCode = 401
	// ErrForbidden 权限不足（RBAC 拒绝）
	ErrForbidden ErrCode = 403
	// ErrNotFound 资源不存在
	ErrNotFound ErrCode = 404
	// ErrConflict 并发冲突（乐观锁失败/重复提交）
	ErrConflict ErrCode = 409
	// ErrRateLimited 限流（超过 TPS 上限）
	ErrRateLimited ErrCode = 429
	// ErrInternal 服务端内部错误（DB/K8s/Redis 故障）
	ErrInternal ErrCode = 500
	// ErrServiceUnavailable 依赖服务不可用（K8s 未连接/Redis 宕机）
	ErrServiceUnavailable ErrCode = 503
)

// httpStatus 把业务 code 映射到 HTTP 状态码（标准映射）
func (e ErrCode) httpStatus() int {
	switch e {
	case ErrValidation:
		return http.StatusBadRequest
	case ErrInvalidRequest:
		return http.StatusUnprocessableEntity
	case ErrUnauthorized:
		return http.StatusUnauthorized
	case ErrForbidden:
		return http.StatusForbidden
	case ErrNotFound:
		return http.StatusNotFound
	case ErrConflict:
		return http.StatusConflict
	case ErrRateLimited:
		return http.StatusTooManyRequests
	case ErrServiceUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// defaultMsg 每个错误码的默认 message（handler 可覆盖）
func (e ErrCode) defaultMsg() string {
	switch e {
	case ErrValidation:
		return "参数校验失败"
	case ErrInvalidRequest:
		return "invalid request"
	case ErrUnauthorized:
		return "unauthorized"
	case ErrForbidden:
		return "forbidden"
	case ErrNotFound:
		return "not found"
	case ErrConflict:
		return "conflict"
	case ErrRateLimited:
		return "rate limited"
	case ErrInternal:
		return "internal error"
	case ErrServiceUnavailable:
		return "service unavailable"
	default:
		return "error"
	}
}

// WriteOK 写成功响应（Envelope code=0 + data）
// httpx.WriteJson 内部会设置 Content-Type 并 WriteHeader，不要重复调用
func WriteOK(w http.ResponseWriter, status int, data any) {
	httpx.WriteJson(w, status, types.Envelope{Code: 0, Data: data})
}

// WriteError 写失败响应（按错误码枚举 + 可选自定义 message）
// 参数：w → ResponseWriter；code → 错误码枚举；msg → 自定义 message（空则用默认）
func WriteError(w http.ResponseWriter, code ErrCode, msg ...string) {
	message := code.defaultMsg()
	if len(msg) > 0 && msg[0] != "" {
		message = msg[0]
	}
	httpx.WriteJson(w, code.httpStatus(), types.Envelope{Code: int(code), Msg: message, Data: nil})
}
