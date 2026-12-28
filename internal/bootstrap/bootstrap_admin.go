package bootstrap

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"

	"golang.org/x/crypto/bcrypt"

	"base/internal/validation"
)

// BootstrapAdminUser 一次性创建管理员账号（S-01）：
//   - 不覆盖已存在用户（返回错误，避免静默重置既有管理员凭据）；
//   - 用户名与密码规则与用户接口统一（用户名 4-20 位非纯数字；密码 12-30 位，比普通用户更严格）；
//   - 密码优先使用 BOOTSTRAP_ADMIN_PASSWORD；为空时用 crypto/rand 生成 24 字符随机口令并返回 generated=true；
//   - bcrypt DefaultCost 存储。
func BootstrapAdminUser(db *sql.DB, username, password string) (string, bool, error) {
	username, err := validation.ValidateUsername(username)
	if err != nil {
		return "", false, fmt.Errorf("invalid username: %w", err)
	}
	generated := false
	if password == "" {
		raw := make([]byte, 18)
		if _, err := rand.Read(raw); err != nil {
			return "", false, fmt.Errorf("generate random password: %w", err)
		}
		password = base64.RawURLEncoding.EncodeToString(raw)
		generated = true
	}
	if len(password) < 12 || len(password) > validation.PasswordMaxLen {
		return "", false, fmt.Errorf("admin password must be at least 12 and at most %d characters", validation.PasswordMaxLen)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", false, fmt.Errorf("hash password: %w", err)
	}
	res, err := db.ExecContext(context.Background(), `
		INSERT INTO users (username, password_hash, roles)
		VALUES ($1, $2, '{"admin"}')
		ON CONFLICT (username) DO NOTHING`, username, string(hash))
	if err != nil {
		return "", false, fmt.Errorf("insert admin user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", false, fmt.Errorf("user %q already exists; refuse to overwrite existing credentials", username)
	}
	return password, generated, nil
}
