package logic

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"base/internal/auth"
	"base/internal/store"
	"base/internal/types"
)

func strPtr(s string) *string { return &s }

func TestCreateUserUniqueness(t *testing.T) {
	st := newP0RBACStore()
	svcCtx := newP0UserSvc(st)
	admin := NewUserLogic(p0RolesCtx("root", "admin"), svcCtx)

	// 先创建一个带邮箱/手机号的用户
	age := 20
	id, err := admin.CreateUserWithProfile(UserProfileParams{
		Username: "tester1", Password: "password1", Email: "t@example.com", Phone: "13800138000",
		Age: &age, Gender: "male", Status: "active", Roles: []string{"viewer"},
	})
	if err != nil {
		t.Fatalf("create valid user: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero user id")
	}

	// 用户名重复
	_, err = admin.CreateUserWithProfile(UserProfileParams{Username: "tester1", Password: "password1"})
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate username err = %v, want ErrUsernameTaken", err)
	}
	// 邮箱重复（大小写规范化后）
	_, err = admin.CreateUserWithProfile(UserProfileParams{
		Username: "tester2", Password: "password1", Email: "T@EXAMPLE.COM",
	})
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("duplicate email err = %v, want ErrEmailTaken", err)
	}
	// 手机号重复
	_, err = admin.CreateUserWithProfile(UserProfileParams{
		Username: "tester3", Password: "password1", Phone: "13800138000",
	})
	if !errors.Is(err, ErrPhoneTaken) {
		t.Fatalf("duplicate phone err = %v, want ErrPhoneTaken", err)
	}
	// 非法字段
	_, err = admin.CreateUserWithProfile(UserProfileParams{Username: "1234", Password: "password1"})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("all-digit username err = %v, want ErrInvalidArgument", err)
	}
	_, err = admin.CreateUserWithProfile(UserProfileParams{Username: "tester4", Password: "12345"})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("short password err = %v, want ErrInvalidArgument", err)
	}
	// 自助注册忽略传入 status，始终 active
	regID, err := admin.RegisterWithProfile(UserProfileParams{
		Username: "tester5", Password: "password1", Status: "disabled", Gender: "female",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if got := st.users[regID].Status; got != "active" {
		t.Fatalf("register status = %q, want active", got)
	}
}

func TestUpdateUserProfileUniquenessAndStatusGuard(t *testing.T) {
	st := newP0RBACStore()
	svcCtx := newP0UserSvc(st)
	admin := NewUserLogic(p0RolesCtx("root", "admin"), svcCtx)

	age1, age2 := 20, 30
	id1, err := admin.CreateUserWithProfile(UserProfileParams{
		Username: "userone", Password: "password1", Email: "one@example.com", Phone: "13800138001",
		Age: &age1, Gender: "male", Status: "active", Roles: []string{"viewer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = admin.CreateUserWithProfile(UserProfileParams{
		Username: "usertwo", Password: "password1", Email: "two@example.com", Phone: "13800138002",
		Age: &age2, Gender: "female", Status: "active", Roles: []string{"viewer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 更新自身邮箱为相同值允许（排除自身）
	if err := admin.UpdateUserProfile(int64String(id1), &types.UpdateUserReq{
		ID: int64String(id1), Email: strPtr("ONE@EXAMPLE.COM"),
	}); err != nil {
		t.Fatalf("update own email: %v", err)
	}
	// 邮箱与其他用户冲突
	if err := admin.UpdateUserProfile(int64String(id1), &types.UpdateUserReq{
		ID: int64String(id1), Email: strPtr("two@example.com"),
	}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("update duplicate email err = %v, want ErrEmailTaken", err)
	}
	// 手机号与其他用户冲突
	if err := admin.UpdateUserProfile(int64String(id1), &types.UpdateUserReq{
		ID: int64String(id1), Phone: strPtr("13800138002"),
	}); !errors.Is(err, ErrPhoneTaken) {
		t.Fatalf("update duplicate phone err = %v, want ErrPhoneTaken", err)
	}
	// 清空邮箱/手机号允许，且不与其他空值用户冲突
	if err := admin.UpdateUserProfile(int64String(id1), &types.UpdateUserReq{
		ID: int64String(id1), Email: strPtr(""), Phone: strPtr(""),
	}); err != nil {
		t.Fatalf("clear email/phone: %v", err)
	}
	if st.users[id1].Email != "" || st.users[id1].Phone != "" {
		t.Fatalf("expected cleared contact fields, got email=%q phone=%q", st.users[id1].Email, st.users[id1].Phone)
	}
	// 禁用最后一个 admin 应被拒绝
	if err := admin.UpdateUserProfile("1", &types.UpdateUserReq{ID: "1", Status: strPtr("disabled")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("disable last admin err = %v, want ErrConflict", err)
	}
	// 非法状态在 logic 层同样被拒绝（绕过 handler 的纵深防御）
	if err := admin.UpdateUserProfile(int64String(id1), &types.UpdateUserReq{ID: int64String(id1), Status: strPtr("locked")}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("bad status err = %v, want ErrInvalidArgument", err)
	}
}

func TestAuthenticateRejectsDisabledUser(t *testing.T) {
	st := newP0RBACStore()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	st.users[5] = &store.UserRow{ID: 5, Username: "disabled1", PasswordHash: string(hash), Roles: []string{"viewer"}, Status: "disabled"}
	l := NewUserLogic(p0RolesCtx("disabled1", "viewer"), newP0UserSvc(st))
	if _, err := l.Authenticate("disabled1", "secret1"); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("disabled user auth err = %v, want ErrUserDisabled", err)
	}
	// 密码错误时仍返回通用凭据错误，不泄露账号状态
	if _, err := l.Authenticate("disabled1", "wrongpwd"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password err = %v, want ErrInvalidCredentials", err)
	}
}

func TestDeleteUserSoftDeleteGuardsAndListing(t *testing.T) {
	st := newP0RBACStore()
	svcCtx := newP0UserSvc(st)
	admin := NewUserLogic(p0RolesCtx("root", "admin"), svcCtx)

	if err := admin.DeleteUser("4"); err != nil {
		t.Fatalf("delete viewer: %v", err)
	}
	if _, err := st.GetUserByID(context.Background(), 4); !errors.Is(err, store.ErrUserNotFound) {
		t.Fatalf("deleted user still queryable: %v", err)
	}
	items, total, err := admin.ListUsers(50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("after delete total=%d items=%d, want 3/3", total, len(items))
	}
	for _, u := range items {
		if u.ID == 4 {
			t.Fatal("deleted user still listed")
		}
	}
	if err := admin.DeleteUser("4"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("delete twice err=%v, want ErrUserNotFound", err)
	}
	if err := admin.DeleteUser("abc"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("invalid id err=%v, want ErrInvalidArgument", err)
	}
	if err := admin.DeleteUser("1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete self err=%v, want ErrConflict", err)
	}
	// 内部主体删除最后一个 admin 必须被拒绝，保证平台仍有一个管理员。
	lastAdmin := NewUserLogic(auth.WithInternal(context.Background()), svcCtx)
	if err := lastAdmin.DeleteUser("1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete last admin err=%v, want ErrConflict", err)
	}
	if _, err := st.GetUserByID(context.Background(), 1); err != nil {
		t.Fatalf("last admin should remain: %v", err)
	}
}

func TestValidUsernameUnifiedRule(t *testing.T) {
	if ValidUsername("1234") || ValidUsername("abc") || !ValidUsername("abcd") || !ValidUsername("12345_") {
		t.Fatal("ValidUsername does not match 4-20 alnum/underscore non-all-digit rule")
	}
}

func int64String(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
