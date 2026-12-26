// Package store 的用户仓储：JWT 登录凭据的 PG 访问层。
// 设计：UserStore 暴露登录/注册/用户管理/角色分配/密码重置的全部数据访问，
// bcrypt 哈希在 handler 层做（store 不感知密码哈希算法）。
package store // store 层：唯一允许写 SQL 的地方

import (
	"context"      // 请求上下文
	"database/sql" // database/sql：标准 SQL 接口
	"errors"       // 哨兵错误
	"fmt"          // 错误包装
	"strings"      // PG 数组字面量解析
	"time"         // 重置令牌过期时间
)

// ErrUserNotFound 用户不存在（handler 据此返回 401/404）
var ErrUserNotFound = errors.New("user not found")

// ErrUserExists 用户名已注册（注册冲突，handler 据此返回 409）
var ErrUserExists = errors.New("user already exists")

// ErrInvalidToken 重置令牌无效/已用/过期（handler 据此返回 400）
var ErrInvalidToken = errors.New("invalid reset token")

// UserRow 是 users 表的行结构（登录时查 username → password_hash + roles）
type UserRow struct {
	ID           int64    // 自增主键
	Username     string   // 用户名（唯一）
	PasswordHash string   // bcrypt 哈希（handler 层比对）
	Roles        []string // 角色列表：["submit"] / ["admin"]
	Email        string   // 邮箱（可空）
	CreatedAt    string   // 注册时间（RFC3339）
}

// UserStore 是用户仓储接口（便于测试时 mock）
type UserStore interface {
	// GetUserByUsername 按用户名查用户：未命中返回 ErrUserNotFound
	GetUserByUsername(ctx context.Context, username string) (*UserRow, error)
	// GetUserByID 按主键查用户：未命中返回 ErrUserNotFound
	GetUserByID(ctx context.Context, id int64) (*UserRow, error)
	// CreateUser 注册新用户（bcrypt 哈希由 handler 传入）：用户名重复返回 ErrUserExists
	CreateUser(ctx context.Context, username, passwordHash string, roles []string, email string) (int64, error)
	// ListUsers 分页列出用户（id 升序）：limit<=0 时取默认 50
	ListUsers(ctx context.Context, limit, offset int) ([]UserRow, error)
	// UpdateUserRoles 更新用户角色（角色名不做白名单校验，交由 handler 层保证）
	UpdateUserRoles(ctx context.Context, id int64, roles []string) error
	// UpdateUserPassword 更新密码（找回密码流程）
	UpdateUserPassword(ctx context.Context, username, passwordHash string) error
	// CreateResetToken 创建密码重置令牌（handler 生成随机 token）
	CreateResetToken(ctx context.Context, username, token string, expiresAt time.Time) error
	// ConsumeResetToken 消费重置令牌：仅当未使用且未过期时成功，用后标记 used_at
	ConsumeResetToken(ctx context.Context, token string) (string, error)
	// ListRoles 列出全部角色（角色管理页数据源）
	ListRoles(ctx context.Context) ([]RoleRow, error)
}

// RoleRow 是 roles 表的行结构
type RoleRow struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// pgUserStore 是 UserStore 的 PostgreSQL 实现
type pgUserStore struct {
	db *sql.DB // 数据库连接池
}

// NewUserStore 创建用户仓储（main 组装时调用）
func NewUserStore(db *sql.DB) UserStore {
	return &pgUserStore{db: db}
}

// GetUserByUsername 按 username 查 users 表
func (s *pgUserStore) GetUserByUsername(ctx context.Context, username string) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, roles, COALESCE(email,''), to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM users WHERE username = $1`,
		username,
	)
	return scanUser(row)
}

// GetUserByID 按 id 查 users 表
func (s *pgUserStore) GetUserByID(ctx context.Context, id int64) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, roles, COALESCE(email,''), to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM users WHERE id = $1`,
		id,
	)
	return scanUser(row)
}

// scanUser 统一行扫描（TEXT[] 以字符串返回，解析为 []string；NULL email → ""）
func scanUser(row *sql.Row) (*UserRow, error) {
	var u UserRow
	var rolesStr string
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &rolesStr, &u.Email, &u.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("query user: %w", err)
	}
	u.Roles = parsePGArray(rolesStr)
	return &u, nil
}

// parsePGArray 解析 PG 文本数组字面量：{a,b} → [a b]；空串 → 空切片
func parsePGArray(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || s == "{}" {
		return []string{}
	}
	s = strings.TrimPrefix(s, "{")
	s = strings.TrimSuffix(s, "}")
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// CreateUser 注册新用户：INSERT ... ON CONFLICT 返回冲突哨兵
func (s *pgUserStore) CreateUser(ctx context.Context, username, passwordHash string, roles []string, email string) (int64, error) {
	if roles == nil {
		roles = []string{}
	}
	var id int64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO users (username, password_hash, roles, email)
		 VALUES ($1, $2, $3, NULLIF($4, ''))
		 ON CONFLICT (username) DO NOTHING
		 RETURNING id`,
		username, passwordHash, roles, email,
	).Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, ErrUserExists
		}
		return 0, fmt.Errorf("create user %s: %w", username, err)
	}
	return id, nil
}

// ListUsers 分页列出用户（id 升序）
func (s *pgUserStore) ListUsers(ctx context.Context, limit, offset int) ([]UserRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, username, password_hash, roles, COALESCE(email,''), to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM users ORDER BY id LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	var out []UserRow
	for rows.Next() {
		var u UserRow
		var rolesStr string
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &rolesStr, &u.Email, &u.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		u.Roles = parsePGArray(rolesStr)
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUserRoles 更新用户角色
func (s *pgUserStore) UpdateUserRoles(ctx context.Context, id int64, roles []string) error {
	if roles == nil {
		roles = []string{}
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET roles = $1, updated_at = now() WHERE id = $2`,
		roles, id,
	)
	if err != nil {
		return fmt.Errorf("update user %d roles: %w", id, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// UpdateUserPassword 更新密码（找回密码流程）
func (s *pgUserStore) UpdateUserPassword(ctx context.Context, username, passwordHash string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = $1, updated_at = now() WHERE username = $2`,
		passwordHash, username,
	)
	if err != nil {
		return fmt.Errorf("update password for %s: %w", username, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// CreateResetToken 创建密码重置令牌
func (s *pgUserStore) CreateResetToken(ctx context.Context, username, token string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO password_reset_tokens (username, token, expires_at) VALUES ($1, $2, $3)`,
		username, token, expiresAt,
	)
	if err != nil {
		return fmt.Errorf("create reset token: %w", err)
	}
	return nil
}

// ConsumeResetToken 消费重置令牌：未使用且未过期才返回 username，并标记已使用
func (s *pgUserStore) ConsumeResetToken(ctx context.Context, token string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	var username string
	err = tx.QueryRowContext(ctx,
		`SELECT username FROM password_reset_tokens
		 WHERE token = $1 AND used_at IS NULL AND expires_at > now()`,
		token,
	).Scan(&username)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", ErrInvalidToken
		}
		return "", fmt.Errorf("query reset token: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE password_reset_tokens SET used_at = now() WHERE token = $1`,
		token,
	); err != nil {
		return "", fmt.Errorf("consume reset token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit tx: %w", err)
	}
	return username, nil
}

// ListRoles 列出全部角色
func (s *pgUserStore) ListRoles(ctx context.Context) ([]RoleRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name, description FROM roles ORDER BY name`,
	)
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	defer rows.Close()
	var out []RoleRow
	for rows.Next() {
		var r RoleRow
		if err := rows.Scan(&r.Name, &r.Description); err != nil {
			return nil, fmt.Errorf("scan role: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
