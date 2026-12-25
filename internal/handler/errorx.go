package handler

import (
	"errors"
	"log"
	"net/http"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/mlflow"
	"base/internal/store"
)

// WriteLogicError 统一映射 logic 层哨兵错误到 HTTP 错误码（handler 层唯一入口）：
//   - ErrInvalidArgument → 422 参数校验失败
//   - store.ErrNotFound → 404
//   - store.ErrIllegalTransition → 409 状态冲突
//   - mlflow.APIError（404）→ 404 MLflow 侧资源不存在
//   - logic.ErrMLflowUnavailable → 503 MLflow 不可用
//   - 其他 → 500（记日志，defaultMsg 作为兜底文案）
//
// source 仅用于日志上下文（如 "task logic" / "ml platform"）。
func WriteLogicError(w http.ResponseWriter, err error, defaultMsg, source string) {
	var apiErr *mlflow.APIError
	switch {
	case errors.Is(err, logic.ErrInvalidArgument):
		errcode.WriteError(w, errcode.ErrInvalidRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		errcode.WriteError(w, errcode.ErrNotFound, defaultMsg)
	case errors.Is(err, store.ErrIllegalTransition):
		errcode.WriteError(w, errcode.ErrConflict, err.Error())
	case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound:
		errcode.WriteError(w, errcode.ErrNotFound, apiErr.Message)
	case errors.Is(err, logic.ErrMLflowUnavailable):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "mlflow unavailable")
	default:
		log.Printf("%s: %v", source, err)
		errcode.WriteError(w, errcode.ErrInternal, defaultMsg)
	}
}
