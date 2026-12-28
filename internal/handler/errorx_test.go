package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"base/internal/logic"
)

func TestWriteUserCreateError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		want   string
	}{
		{"invalid", fmt.Errorf("%w: bad username", logic.ErrInvalidArgument), http.StatusBadRequest, "bad username"},
		{"taken", logic.ErrUsernameTaken, http.StatusBadRequest, "用户名已被使用"},
		{"email taken", logic.ErrEmailTaken, http.StatusBadRequest, "邮箱已被使用"},
		{"phone taken", logic.ErrPhoneTaken, http.StatusBadRequest, "手机号已被使用"},
		{"internal", errors.New("db down"), http.StatusInternalServerError, "create user failed"},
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
	}
}

func TestWriteLogicErrorAIAssistMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		want   string
	}{
		{"quota exceeded", fmt.Errorf("%w: per-user rate limit exceeded", logic.ErrAIQuotaExceeded), http.StatusTooManyRequests, "per-user rate limit exceeded"},
		{"upstream unavailable", fmt.Errorf("%w: AI assist call failed: dial tcp vllm:8000: connection refused", logic.ErrAIUnavailable), http.StatusServiceUnavailable, "ai assist temporarily unavailable"},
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
		if strings.Contains(rec.Body.String(), "vllm:8000") {
			t.Fatalf("%s: internal upstream address leaked in response: %s", tc.name, rec.Body.String())
		}
	}
}
