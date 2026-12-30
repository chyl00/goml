package handler

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode"

	"base/internal/domainerr"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/mlflow"
	"base/internal/validation"
)

// containsHan 判断文本是否包含中文，用于阻止英文/内部报错直接透传给用户。
func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// localizedLogicDetail 提取哨兵错误中的业务细节；细节不是中文时回退到清晰的中文提示。
func localizedLogicDetail(err, sentinel error, fallback string) string {
	if err == nil {
		return fallback
	}
	msg := strings.TrimSpace(err.Error())
	if sentinel != nil {
		prefix := sentinel.Error()
		if msg == prefix {
			return fallback
		}
		if strings.HasPrefix(msg, prefix) {
			msg = strings.TrimSpace(msg[len(prefix):])
			msg = strings.TrimSpace(strings.TrimLeft(msg, ":"))
		}
	}
	if msg == "" || !containsHan(msg) {
		return fallback
	}
	return msg
}

// userFacingError 把任意错误转为可展示文案：剥离已知哨兵前缀，保留中文细节，英文/内部细节回退到中文兜底。
func userFacingError(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	for _, sentinel := range []error{
		logic.ErrUnauthorized,
		logic.ErrForbidden,
		logic.ErrInvalidArgument,
		logic.ErrConflict,
		domainerr.ErrIllegalTransition,
	} {
		if strings.HasPrefix(err.Error(), sentinel.Error()) {
			return localizedLogicDetail(err, sentinel, fallback)
		}
	}
	return localizedLogicDetail(err, nil, fallback)
}

// writeLocalizedError 写错误响应前统一做用户友好化处理，避免英文/内部错误直接透传。
func writeLocalizedError(w http.ResponseWriter, code errcode.ErrCode, err error, fallback string) {
	errcode.WriteError(w, code, userFacingError(err, fallback))
}

// cleanLogicErrorMessage 清洗 logic 错误文案：保留中文业务细节，英文/空细节回退为按错误类型的中文提示。
func cleanLogicErrorMessage(err, sentinel error) string {
	fallback := "操作失败，请稍后重试"
	switch sentinel {
	case logic.ErrInvalidArgument:
		fallback = "请求参数无效，请检查后重试"
	case logic.ErrForbidden:
		fallback = "无权执行该操作"
	case logic.ErrConflict, domainerr.ErrIllegalTransition:
		fallback = "操作冲突，请刷新后重试"
	case logic.ErrUnauthorized:
		fallback = "请先登录或重新登录"
	case logic.ErrAIQuotaExceeded:
		fallback = "AI 助手使用额度或频率已达上限，请稍后再试"
	case logic.ErrAIContextExceeded:
		fallback = "输入内容超过模型上下文窗口，请减少引用文件或缩短代码后重试"
	case logic.ErrAIUnavailable:
		fallback = "AI 助手暂时不可用，请稍后重试"
	}
	return localizedLogicDetail(err, sentinel, fallback)
}

// WriteLogicError 统一映射 logic 层哨兵错误到 HTTP 错误码（handler 层唯一入口）：
//   - ErrInvalidArgument → 422/400 参数校验失败，仅透传中文业务细节
//   - domainerr.ErrNotFound → 404
//   - domainerr.ErrIllegalTransition → 409 状态冲突
//   - mlflow.APIError（404）→ 404 模型/实验记录不存在
//   - logic.ErrMLflowUnavailable / ErrObjectStorageUnavailable / ErrAIUnavailable → 503 中文服务提示
//   - 其他 → 500（记日志，统一中文兜底文案）
//
// source 仅用于日志上下文（如 "task logic" / "ml platform"），不会暴露给调用方。
func WriteLogicError(w http.ResponseWriter, err error, defaultMsg, source string) {
	var apiErr *mlflow.APIError
	var ve *validation.Error
	switch {
	case errors.As(err, &ve):
		errcode.WriteError(w, errcode.ErrValidation, ve.Message)
	case errors.Is(err, logic.ErrUnauthorized):
		errcode.WriteError(w, errcode.ErrUnauthorized, "请先登录或重新登录")
	case errors.Is(err, logic.ErrForbidden):
		errcode.WriteError(w, errcode.ErrForbidden, cleanLogicErrorMessage(err, logic.ErrForbidden))
	case errors.Is(err, logic.ErrInvalidArgument):
		errcode.WriteError(w, errcode.ErrInvalidRequest, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
	case errors.Is(err, logic.ErrConflict):
		errcode.WriteError(w, errcode.ErrConflict, cleanLogicErrorMessage(err, logic.ErrConflict))
	case errors.Is(err, domainerr.ErrNotFound):
		msg := defaultMsg
		if !containsHan(msg) {
			msg = "请求的资源不存在或已被删除"
		}
		errcode.WriteError(w, errcode.ErrNotFound, msg)
	case errors.Is(err, domainerr.ErrIllegalTransition):
		errcode.WriteError(w, errcode.ErrConflict, cleanLogicErrorMessage(err, domainerr.ErrIllegalTransition))
	case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound:
		errcode.WriteError(w, errcode.ErrNotFound, "请求的模型或实验记录不存在")
	case errors.Is(err, logic.ErrMLflowUnavailable):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "实验追踪服务暂时不可用，请稍后重试")
	case errors.Is(err, logic.ErrObjectStorageUnavailable):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "文件存储服务暂时不可用，请稍后重试")
	case errors.Is(err, logic.ErrAIQuotaExceeded):
		errcode.WriteError(w, errcode.ErrRateLimited, cleanLogicErrorMessage(err, logic.ErrAIQuotaExceeded))
	case errors.Is(err, logic.ErrAIContextExceeded):
		errcode.WriteError(w, errcode.ErrInvalidRequest, cleanLogicErrorMessage(err, logic.ErrAIContextExceeded))
	case errors.Is(err, logic.ErrAIUnavailable):
		log.Printf("%s: %v", source, err)
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "AI 助手暂时不可用，请稍后重试")
	default:
		log.Printf("%s: %v", source, err)
		errcode.WriteError(w, errcode.ErrInternal, "服务器内部错误，请稍后重试")
	}
}

// writeUserCreateError 统一注册/管理员创建用户接口的错误码映射，避免 auth/user 两处漂移。
// 用户字段校验与唯一性冲突统一返回 code=400 + msg + data=null。
func writeUserCreateError(w http.ResponseWriter, err error) {
	var ve *validation.Error
	switch {
	case errors.As(err, &ve):
		errcode.WriteError(w, errcode.ErrValidation, ve.Message)
	case errors.Is(err, logic.ErrForbidden):
		errcode.WriteError(w, errcode.ErrForbidden, cleanLogicErrorMessage(err, logic.ErrForbidden))
	case errors.Is(err, logic.ErrInvalidArgument):
		errcode.WriteError(w, errcode.ErrValidation, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
	case errors.Is(err, logic.ErrUsernameTaken):
		errcode.WriteError(w, errcode.ErrValidation, "用户名已被使用")
	case errors.Is(err, logic.ErrEmailTaken):
		errcode.WriteError(w, errcode.ErrValidation, "邮箱已被使用")
	case errors.Is(err, logic.ErrPhoneTaken):
		errcode.WriteError(w, errcode.ErrValidation, "手机号已被使用")
	default:
		errcode.WriteError(w, errcode.ErrInternal, "创建用户失败，请稍后重试")
	}
}
