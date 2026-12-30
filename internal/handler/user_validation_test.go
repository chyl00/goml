package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/pathvar"
	"golang.org/x/crypto/bcrypt"

	"base/internal/store"
	"base/internal/svc"
)

// handlerUserStore 是 handler 层测试用的最小用户仓储：
// 仅实现用户创建/查询/角色目录，验证 HTTP 契约与校验响应，不连接数据库。
type handlerUserStore struct {
	store.UserStore
	existingUsername string
	created          *store.CreateUserInput
	listLimit        int
	listOffset       int
}

func (s *handlerUserStore) ListRoles(context.Context) ([]store.RoleRow, error) {
	return []store.RoleRow{{Name: "viewer", Builtin: true}, {Name: "admin", Builtin: true}}, nil
}

func (s *handlerUserStore) GetUserByUsername(_ context.Context, username string) (*store.UserRow, error) {
	if username == s.existingUsername {
		return &store.UserRow{ID: 1, Username: username, Roles: []string{"viewer"}, Status: "active"}, nil
	}
	return nil, store.ErrUserNotFound
}

func (s *handlerUserStore) GetUserByEmail(context.Context, string) (*store.UserRow, error) {
	return nil, store.ErrUserNotFound
}

func (s *handlerUserStore) GetUserByPhone(context.Context, string) (*store.UserRow, error) {
	return nil, store.ErrUserNotFound
}

func (s *handlerUserStore) CreateUserWithProfile(_ context.Context, in store.CreateUserInput) (int64, error) {
	cp := in
	s.created = &cp
	return 7, nil
}

func (s *handlerUserStore) ListUsers(_ context.Context, limit, offset int) ([]store.UserRow, error) {
	s.listLimit, s.listOffset = limit, offset
	return []store.UserRow{{
		ID: 1, Username: "alice", Roles: []string{"viewer"}, Email: "alice@example.com",
		Phone: "13800138000", Gender: "female", Status: "active", CreatedAt: "2026-12-28T00:00:00Z",
	}}, nil
}

func (s *handlerUserStore) CountUsers(context.Context) (int, error) { return 1, nil }

func (s *handlerUserStore) GetRolePermissions(context.Context, []string) ([]string, error) {
	return []string{"users:write"}, nil
}

func newHandlerUserSvc(st store.UserStore) *svc.ServiceContext {
	return &svc.ServiceContext{UserStore: st}
}

func doJSONRequest(h http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func decodeEnvelope(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("invalid json response %q: %v", string(body), err)
	}
	return out
}

func TestUserCreateValidationReturnsUnified400(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantMsg string
	}{
		{"username too short", `{"username":"abc","password":"secret1"}`, "用户名长度需为 4-20 位"},
		{"username all digits", `{"username":"12345","password":"secret1"}`, "用户名不能为纯数字"},
		{"password too short", `{"username":"alice1","password":"12345"}`, "密码长度需为 6-30 位"},
		{"password too long", `{"username":"alice1","password":"` + strings.Repeat("x", 31) + `"}`, "密码长度需为 6-30 位"},
		{"phone invalid", `{"username":"alice1","password":"secret1","phone":"12345"}`, "手机号格式不正确（需为 11 位大陆手机号）"},
		{"email invalid", `{"username":"alice1","password":"secret1","email":"bad"}`, "邮箱格式不正确"},
		{"age too old", `{"username":"alice1","password":"secret1","age":151}`, "年龄必须在 0-150 之间"},
		{"age negative", `{"username":"alice1","password":"secret1","age":-1}`, "年龄必须在 0-150 之间"},
		{"gender invalid", `{"username":"alice1","password":"secret1","gender":"man"}`, "性别不合法，仅支持 male/female/other/unknown"},
		{"status invalid", `{"username":"alice1","password":"secret1","status":"locked"}`, "用户状态不合法，仅支持 active/disabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &handlerUserStore{}
			rec := doJSONRequest(UserCreateHandler(newHandlerUserSvc(st)), http.MethodPost, "/api/v1/users", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d want 400 body=%s", rec.Code, rec.Body.String())
			}
			env := decodeEnvelope(t, rec.Body.Bytes())
			if env["code"] != float64(400) || env["msg"] != tc.wantMsg {
				t.Fatalf("envelope=%v want code=400 msg=%q", env, tc.wantMsg)
			}
			if v, ok := env["data"]; !ok || v != nil {
				t.Fatalf("data must exist and be null, got %v (present=%v)", v, ok)
			}
			// 错误信息与响应中不得出现密码原值
			if strings.Contains(rec.Body.String(), "secret1") || strings.Contains(rec.Body.String(), "12345\"") {
				t.Fatalf("response leaked password value: %s", rec.Body.String())
			}
		})
	}
}

func TestUserCreateSuccessNormalizesAndHashesPassword(t *testing.T) {
	st := &handlerUserStore{}
	rec := doJSONRequest(UserCreateHandler(newHandlerUserSvc(st)), http.MethodPost, "/api/v1/users",
		`{"username":" alice_1 ","password":"secret1","email":" ALICE@Example.COM ","phone":"13800138000","age":0,"gender":"","status":""}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec.Body.Bytes())
	if env["code"] != float64(0) || env["data"] == nil {
		t.Fatalf("unexpected envelope: %v", env)
	}
	if st.created == nil {
		t.Fatal("store CreateUserWithProfile not called")
	}
	if st.created.Username != "alice_1" || st.created.Email != "alice@example.com" || st.created.Phone != "13800138000" {
		t.Fatalf("fields not normalized: %+v", st.created)
	}
	if st.created.Age == nil || *st.created.Age != 0 {
		t.Fatalf("age 0 must be preserved, got %v", st.created.Age)
	}
	if st.created.Gender != "unknown" || st.created.Status != "active" {
		t.Fatalf("defaults not applied: gender=%q status=%q", st.created.Gender, st.created.Status)
	}
	if st.created.PasswordHash == "secret1" || bcrypt.CompareHashAndPassword([]byte(st.created.PasswordHash), []byte("secret1")) != nil {
		t.Fatal("password must be stored as valid bcrypt hash")
	}
	if strings.Contains(rec.Body.String(), "secret1") {
		t.Fatalf("response leaked password: %s", rec.Body.String())
	}
}

func TestUserCreateUniquenessReturns400(t *testing.T) {
	st := &handlerUserStore{existingUsername: "alice1"}
	rec := doJSONRequest(UserCreateHandler(newHandlerUserSvc(st)), http.MethodPost, "/api/v1/users",
		`{"username":"alice1","password":"secret1"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec.Body.Bytes())
	if env["code"] != float64(400) || env["msg"] != "用户名已被使用" || env["data"] != nil {
		t.Fatalf("unexpected envelope: %v", env)
	}
}

func TestUserListQueryValidationAndBinding(t *testing.T) {
	st := &handlerUserStore{}
	// limit 超上限：全局校验器拦截，不进入 store
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users?limit=201", nil)
	UserListHandler(newHandlerUserSvc(st))(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":400`) || !strings.Contains(rec.Body.String(), `"data":null`) {
		t.Fatalf("limit=201 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 负数 offset 被拒绝
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/users?offset=-1", nil)
	UserListHandler(newHandlerUserSvc(st))(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("offset=-1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 合法分页参数正确绑定并返回扩展字段
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/users?limit=10&offset=20", nil)
	UserListHandler(newHandlerUserSvc(st))(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid list status=%d body=%s", rec.Code, rec.Body.String())
	}
	if st.listLimit != 10 || st.listOffset != 20 {
		t.Fatalf("query not bound: limit=%d offset=%d", st.listLimit, st.listOffset)
	}
	env := decodeEnvelope(t, rec.Body.Bytes())
	data := env["data"].(map[string]any)
	item := data["items"].([]any)[0].(map[string]any)
	if item["phone"] != "13800138000" || item["gender"] != "female" || item["status"] != "active" {
		t.Fatalf("extended user fields missing: %v", item)
	}
}

func TestUserUpdatePathAndBodyValidation(t *testing.T) {
	st := &handlerUserStore{}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/users/1", bytes.NewBufferString(`{"email":"bad"}`))
	req.Header.Set("Content-Type", "application/json")
	req = pathvar.WithVars(req, map[string]string{"id": "1"})
	rec := httptest.NewRecorder()
	UserUpdateHandler(newHandlerUserSvc(st))(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "邮箱格式不正确") {
		t.Fatalf("bad update status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 合法资料更新：ID 从 path 绑定，store 返回记录不存在 -> 404（证明请求已通过校验进入 logic）
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/99", bytes.NewBufferString(`{"phone":"13800138000","gender":"male","status":"disabled","age":30}`))
	req.Header.Set("Content-Type", "application/json")
	req = pathvar.WithVars(req, map[string]string{"id": "99"})
	rec = httptest.NewRecorder()
	// handlerUserStore 未实现 GetUserByID -> 使用会返回 ErrUserNotFound 的包装避免 nil panic
	UserUpdateHandler(newHandlerUserSvc(&handlerUpdateStore{handlerUserStore: st}))(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("valid update missing user status=%d body=%s", rec.Code, rec.Body.String())
	}
}

type handlerUpdateStore struct {
	*handlerUserStore
}

func (s *handlerUpdateStore) GetUserByID(context.Context, int64) (*store.UserRow, error) {
	return nil, store.ErrUserNotFound
}

type handlerDeleteStore struct {
	*handlerUserStore
	target    *store.UserRow
	deletedID int64
}

func (s *handlerDeleteStore) GetUserByID(context.Context, int64) (*store.UserRow, error) {
	if s.target == nil {
		return nil, store.ErrUserNotFound
	}
	cp := *s.target
	return &cp, nil
}

func (s *handlerDeleteStore) DeleteUser(_ context.Context, id int64) error {
	if s.target == nil {
		return store.ErrUserNotFound
	}
	s.deletedID = id
	return nil
}

func TestUserDeleteHandlerPathAndResponse(t *testing.T) {
	st := &handlerDeleteStore{
		handlerUserStore: &handlerUserStore{},
		target:           &store.UserRow{ID: 4, Username: "carol", Roles: []string{"viewer"}},
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/users/4", nil)
	req = pathvar.WithVars(req, map[string]string{"id": "4"})
	rec := httptest.NewRecorder()
	UserDeleteHandler(newHandlerUserSvc(st))(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec.Body.Bytes())
	data := env["data"].(map[string]any)
	if data["deleted"] != true || st.deletedID != 4 {
		t.Fatalf("unexpected delete response=%v deletedID=%d", env, st.deletedID)
	}

	// 非法用户 ID -> 400
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/users/abc", nil)
	req = pathvar.WithVars(req, map[string]string{"id": "abc"})
	rec = httptest.NewRecorder()
	UserDeleteHandler(newHandlerUserSvc(st))(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 已不存在/已删除 -> 404
	missing := &handlerDeleteStore{handlerUserStore: &handlerUserStore{}}
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/users/99", nil)
	req = pathvar.WithVars(req, map[string]string{"id": "99"})
	rec = httptest.NewRecorder()
	UserDeleteHandler(newHandlerUserSvc(missing))(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing user status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAuthHandlersValidationReturns400(t *testing.T) {
	cases := []struct {
		name string
		h    http.HandlerFunc
		body string
		msg  string
	}{
		{"login bad username", LoginHandler(newHandlerUserSvc(&handlerUserStore{}), nil), `{"username":"1234","password":"123456"}`, "用户名不能为纯数字"},
		{"login short password", LoginHandler(newHandlerUserSvc(&handlerUserStore{}), nil), `{"username":"alice1","password":"123"}`, "密码长度需为 6-30 位"},
		{"register bad", RegisterHandler(newHandlerUserSvc(&handlerUserStore{})), `{"username":"abc","password":"123456"}`, "用户名长度需为 4-20 位"},
		{"forgot bad", ForgotHandler(newHandlerUserSvc(&handlerUserStore{})), `{"username":"1234"}`, "用户名不能为纯数字"},
		{"reset short pwd", ResetHandler(newHandlerUserSvc(&handlerUserStore{})), `{"token":"tok","password":"123"}`, "密码长度需为 6-30 位"},
		{"reset empty token", ResetHandler(newHandlerUserSvc(&handlerUserStore{})), `{"token":" ","password":"123456"}`, "请输入重置令牌"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONRequest(tc.h, http.MethodPost, "/api/v1/auth/x", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			env := decodeEnvelope(t, rec.Body.Bytes())
			if env["code"] != float64(400) || env["msg"] != tc.msg || env["data"] != nil {
				t.Fatalf("unexpected envelope: %v", env)
			}
		})
	}
}

func TestUserListDefaultPaginationBinding(t *testing.T) {
	st := &handlerUserStore{}
	rec := httptest.NewRecorder()
	UserListHandler(newHandlerUserSvc(st))(rec, httptest.NewRequest(http.MethodGet, "/api/v1/users", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("no query status=%d body=%s", rec.Code, rec.Body.String())
	}
	if st.listLimit != 0 || st.listOffset != 0 {
		t.Fatalf("no query should bind zero defaults (store applies default 50): limit=%d offset=%d", st.listLimit, st.listOffset)
	}
}

func TestRecoveryMiddlewareReturnsUnified500(t *testing.T) {
	h := recoveryMiddleware(func(http.ResponseWriter, *http.Request) { panic("boom") })
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/users", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec.Body.Bytes())
	if env["code"] != float64(500) || env["data"] != nil || env["msg"] != "服务器内部错误" {
		t.Fatalf("unexpected envelope: %v", env)
	}
}
