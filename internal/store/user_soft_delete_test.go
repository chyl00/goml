package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestUserSoftDeleteStore 验证软删除保留用户行与唯一占位，同时过滤所有查询/鉴权入口。
func TestUserSoftDeleteStore(t *testing.T) {
	if !dockerOK || sharedDB == nil {
		t.Skip("docker unavailable: store integration tests skipped")
	}
	ctx := context.Background()
	us := NewUserStore(sharedDB)
	suffix := time.Now().UnixNano()
	username := fmt.Sprintf("softdel_%d", suffix%1000000)
	email := fmt.Sprintf("softdel_%d@example.com", suffix)
	phone := fmt.Sprintf("139%08d", suffix%100000000)

	id, err := us.CreateUserWithProfile(ctx, CreateUserInput{
		Username: username, PasswordHash: "x", Roles: []string{"viewer"},
		Email: email, Phone: phone, Gender: "unknown", Status: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	defer func() { _, _ = sharedDB.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, id) }()

	if got, err := us.GetUserByID(ctx, id); err != nil || got.Username != username {
		t.Fatalf("get created user: %+v err=%v", got, err)
	}
	if err := us.DeleteUser(ctx, id); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if err := us.DeleteUser(ctx, id); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("delete twice err=%v, want ErrUserNotFound", err)
	}

	if _, err := us.GetUserByID(ctx, id); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("GetUserByID deleted err=%v, want ErrUserNotFound", err)
	}
	if _, err := us.GetUserByUsername(ctx, username); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("GetUserByUsername deleted err=%v, want ErrUserNotFound", err)
	}
	if _, err := us.GetUserByEmail(ctx, email); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("GetUserByEmail deleted err=%v, want ErrUserNotFound", err)
	}
	if _, err := us.GetUserByPhone(ctx, phone); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("GetUserByPhone deleted err=%v, want ErrUserNotFound", err)
	}
	if _, err := us.GetTokenVersion(ctx, username); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("GetTokenVersion deleted err=%v, want ErrUserNotFound", err)
	}
	if err := us.UpdateUserPassword(ctx, username, "new-hash"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("UpdateUserPassword deleted err=%v, want ErrUserNotFound", err)
	}
	if err := us.UpdateUserProfile(ctx, id, UpdateUserProfileInput{}); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("UpdateUserProfile deleted err=%v, want ErrUserNotFound", err)
	}

	users, err := us.ListUsers(ctx, 200, 0)
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	for _, u := range users {
		if u.ID == id {
			t.Fatal("deleted user still appears in ListUsers")
		}
	}

	var deleted bool
	var tokenVersion int
	if err := sharedDB.QueryRowContext(ctx,
		`SELECT deleted_at IS NOT NULL, token_version FROM users WHERE id = $1`, id,
	).Scan(&deleted, &tokenVersion); err != nil {
		t.Fatalf("query soft-deleted row: %v", err)
	}
	if !deleted || tokenVersion != 2 {
		t.Fatalf("row deleted=%v token_version=%d, want true/2", deleted, tokenVersion)
	}

	// 用户名继续占位，不能通过重新创建复用。
	if _, err := us.CreateUserWithProfile(ctx, CreateUserInput{
		Username: username, PasswordHash: "x", Roles: []string{"viewer"},
		Email: fmt.Sprintf("other_%d@example.com", suffix),
		Phone: fmt.Sprintf("138%08d", suffix%100000000), Gender: "unknown", Status: "active",
	}); !errors.Is(err, ErrUserExists) {
		t.Fatalf("recreate deleted username err=%v, want ErrUserExists", err)
	}
}
