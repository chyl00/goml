// Package store 的用户仓储：JWT 登录凭据的 PG 访问层。
// 设计：UserStore 只暴露 GetUserByUsername（登录只查这一个），
// bcrypt 比对在 handler 层做（store 不感知密码哈希算法）。
package store // store 层：唯一允许写 SQL 的地方

import (
	"context"      // 请求上下文
	"database/sql" // database/sql：标准 SQL 接口
	"errors"       // ErrUserNotFound 哨兵错误
	"fmt"          // 错误包装
)

// ErrUserNotFound 用户不存在（handler 据此返回 401）
var ErrUserNotFound = errors.New("user not found")

// UserRow 是 users 表的行结构（登录时查 username → password_hash + roles）
type UserRow struct {
	ID           int64    // 自增主键
	Username     string   // 用户名（唯一）
	PasswordHash string   // bcrypt 哈希（handler 层比对）
	Roles        []string // 角色列表：["submit"] / ["admin"]
}

// UserStore 是用户仓储接口（便于测试时 mock）
type UserStore interface {
	// GetUserByUsername 按用户名查用户：未命中返回 ErrUserNotFound
	// 参数：ctx → 上下文；username → 登录用户名
	// 返回：UserRow（含 password_hash + roles），error
	GetUserByUsername(ctx context.Context, username string) (*UserRow, error)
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
// SQL：用 PostgreSQL TEXT[] 数组类型读 roles（driver 自动转换到 []string）
func (s *pgUserStore) GetUserByUsername(ctx context.Context, username string) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, roles FROM users WHERE username = $1`,
		username,
	)
	var u UserRow
	var rolesArr []string
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &rolesArr); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("query user %s: %w", username, err)
	}
	u.Roles = rolesArr
	return &u, nil
}
