package handler

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"base/internal/domainerr"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/mlflow"
	"base/internal/validation"
)

// WriteLogicError 统一映射 logic 层哨兵错误到 HTTP 错误码（handler 层唯一入口）：
//   - ErrInvalidArgument → 422 参数校验失败
//   - domainerr.ErrNotFound → 404
//   - domainerr.ErrIllegalTransition → 409 状态冲突
//   - mlflow.APIError（404）→ 404 MLflow 侧资源不存在
//   - logic.ErrMLflowUnavailable → 503 MLflow 不可用
//   - 其他 → 500（记日志，defaultMsg 作为兜底文案）
//
// source 仅用于日志上下文（如 "task logic" / "ml platform"）。
func WriteLogicError(w http.ResponseWriter, err error, defaultMsg, source string) {
	var apiErr *mlflow.APIError
	switch {
	case errors.Is(err, logic.ErrUnauthorized):
		errcode.WriteError(w, errcode.ErrUnauthorized, err.Error())
	case errors.Is(err, logic.ErrForbidden):
		errcode.WriteError(w, errcode.ErrForbidden, err.Error())
	case errors.Is(err, logic.ErrInvalidArgument):
		errcode.WriteError(w, errcode.ErrInvalidRequest, err.Error())
	case errors.Is(err, logic.ErrConflict):
		errcode.WriteError(w, errcode.ErrConflict, err.Error())
	case errors.Is(err, domainerr.ErrNotFound):
		errcode.WriteError(w, errcode.ErrNotFound, defaultMsg)
	case errors.Is(err, domainerr.ErrIllegalTransition):
		errcode.WriteError(w, errcode.ErrConflict, err.Error())
	case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound:
		errcode.WriteError(w, errcode.ErrNotFound, apiErr.Message)
	case errors.Is(err, logic.ErrMLflowUnavailable):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "mlflow unavailable")
	case errors.Is(err, logic.ErrObjectStorageUnavailable):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "object storage unavailable")
	case errors.Is(err, logic.ErrAIQuotaExceeded):
		errcode.WriteError(w, errcode.ErrRateLimited, err.Error())
	case errors.Is(err, logic.ErrAIUnavailable):
		log.Printf("%s: %v", source, err)
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "ai assist temporarily unavailable")
	default:
		log.Printf("%s: %v", source, err)
		errcode.WriteError(w, errcode.ErrInternal, defaultMsg)
	}
}

func cleanLogicErrorMessage(err, sentinel error) string {
	return strings.TrimPrefix(err.Error(), sentinel.Error()+": ")
}

// writeUserCreateError 统一注册/管理员创建用户接口的错误码映射，避免 auth/user 两处漂移。
// 用户字段校验与唯一性冲突统一返回 code=400 + msg + data=null。
func writeUserCreateError(w http.ResponseWriter, err error) {
	var ve *validation.Error
	switch {
	case errors.As(err, &ve):
		errcode.WriteError(w, errcode.ErrValidation, ve.Message)
	case errors.Is(err, logic.ErrForbidden):
		errcode.WriteError(w, errcode.ErrForbidden, err.Error())
	case errors.Is(err, logic.ErrInvalidArgument):
		msg := strings.TrimPrefix(err.Error(), logic.ErrInvalidArgument.Error()+": ")
		errcode.WriteError(w, errcode.ErrValidation, msg)
	case errors.Is(err, logic.ErrUsernameTaken):
		errcode.WriteError(w, errcode.ErrValidation, "用户名已被使用")
	case errors.Is(err, logic.ErrEmailTaken):
		errcode.WriteError(w, errcode.ErrValidation, "邮箱已被使用")
	case errors.Is(err, logic.ErrPhoneTaken):
		errcode.WriteError(w, errcode.ErrValidation, "手机号已被使用")
	default:
		errcode.WriteError(w, errcode.ErrInternal, "create user failed")
	}
}
