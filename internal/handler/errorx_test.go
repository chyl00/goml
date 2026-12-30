package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/domainerr"
	"base/internal/logic"
)

func TestWriteUserCreateError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		want   string
	}{
		{"invalid chinese detail", fmt.Errorf("%w: 用户名格式不正确", logic.ErrInvalidArgument), http.StatusBadRequest, "用户名格式不正确"},
		{"invalid english fallback", fmt.Errorf("%w: bad username", logic.ErrInvalidArgument), http.StatusBadRequest, "请求参数无效，请检查后重试"},
		{"taken", logic.ErrUsernameTaken, http.StatusBadRequest, "用户名已被使用"},
		{"email taken", logic.ErrEmailTaken, http.StatusBadRequest, "邮箱已被使用"},
		{"phone taken", logic.ErrPhoneTaken, http.StatusBadRequest, "手机号已被使用"},
		{"internal", errors.New("db down"), http.StatusInternalServerError, "创建用户失败，请稍后重试"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		writeUserCreateError(rec, tc.err)
		if rec.Code != tc.status {
			t.Fatalf("%s: status=%d want %d body=%s", tc.name, rec.Code, tc.status, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s: body=%s want contains %q", tc.name, rec.Body.String(), tc.want)
		}
		if strings.Contains(rec.Body.String(), "create user failed") {
			t.Fatalf("%s: english message leaked: %s", tc.name, rec.Body.String())
		}
	}
}

func TestWriteLogicErrorAIAssistMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		want   string
	}{
		{"quota exceeded", fmt.Errorf("%w: per-user rate limit exceeded", logic.ErrAIQuotaExceeded), http.StatusTooManyRequests, "AI 助手使用额度或频率已达上限，请稍后再试"},
		{"context exceeded", fmt.Errorf("%w: 输入内容超过模型上下文窗口，请减少引用文件或缩短代码后重试", logic.ErrAIContextExceeded), http.StatusUnprocessableEntity, "输入内容超过模型上下文窗口"},
		{"upstream unavailable", fmt.Errorf("%w: AI assist call failed: dial tcp vllm:8000: connection refused", logic.ErrAIUnavailable), http.StatusServiceUnavailable, "AI 助手暂时不可用，请稍后重试"},
		{"not found", fmt.Errorf("%w: project not found", domainerr.ErrNotFound), http.StatusNotFound, "请求的资源不存在或已被删除"},
		{"internal fallback", errors.New("db connection refused"), http.StatusInternalServerError, "服务器内部错误，请稍后重试"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		WriteLogicError(rec, tc.err, "ai assist failed", "ai assist logic")
		if rec.Code != tc.status {
			t.Fatalf("%s: status=%d want %d body=%s", tc.name, rec.Code, tc.status, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s: body=%s want contains %q", tc.name, rec.Body.String(), tc.want)
		}
		if strings.Contains(rec.Body.String(), "vllm:8000") || strings.Contains(rec.Body.String(), "ai assist failed") {
			t.Fatalf("%s: internal details leaked in response: %s", tc.name, rec.Body.String())
		}
	}
}
