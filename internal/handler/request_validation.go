package handler

import (
	"errors"
	"log"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/validation"
)

// 注册 go-zero 原生全局请求验证器：所有通过 httpx.Parse 绑定的接口在解析完
// path/form/header/json 后都会触发验证；用户相关请求由 validation.RequestValidator 校验，
// 其它请求维持原有逻辑不受影响。
func init() {
	httpx.SetValidator(validation.RequestValidator{})
}

// parseRequest 统一走 go-zero httpx.Parse（path + query + body）并触发全局校验。
func parseRequest(r *http.Request, dst any) error {
	return httpx.Parse(r, dst)
}

// writeRequestError 统一拦截参数解析/校验错误，返回 {"code":400,"msg":"...","data":null}。
// 不输出请求体，避免密码等敏感字段进入日志。
func writeRequestError(w http.ResponseWriter, err error) {
	var ve *validation.Error
	if errors.As(err, &ve) {
		errcode.WriteError(w, errcode.ErrValidation, ve.Message)
		return
	}
	errcode.WriteError(w, errcode.ErrValidation, "请求参数格式错误")
}

// recoveryMiddleware 全局异常兜底：handler panic 时记录脱敏摘要并返回统一 JSON 500。
func recoveryMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic recovered: %s %s: %v", r.Method, r.URL.Path, rec)
				errcode.WriteError(w, errcode.ErrInternal, "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	}
}
