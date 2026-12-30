// Package store 的用户仓储：JWT 登录凭据的 PG 访问层。
// 设计：UserStore 暴露登录/注册/用户管理/角色分配/密码重置的全部数据访问，
// bcrypt 哈希在 handler 层做（store 不感知密码哈希算法）。
package store // store 层：唯一允许写 SQL 的地方

import (
	"context"      // 请求上下文
	"database/sql" // database/sql：标准 SQL 接口
	"errors"       // errors.Is/As 判断 sql.ErrNoRows 与 PG 约束冲突
	"fmt"          // 错误包装
	"strings"      // PG 数组字面量解析
	"time"         // 重置令牌过期时间

	"github.com/jackc/pgx/v5/pgconn" // PG 唯一约束冲突识别（23505），把并发写冲突映射为业务错误

	"base/internal/domainerr"
)

// 领域哨兵错误统一定义在 internal/domainerr；此处保留别名以兼容仓储调用方。
var (
	ErrUserNotFound = domainerr.ErrUserNotFound
	ErrUserExists   = domainerr.ErrUserExists
	ErrEmailExists  = domainerr.ErrEmailExists
	ErrPhoneExists  = domainerr.ErrPhoneExists
	ErrInvalidToken = domainerr.ErrInvalidToken

	ErrRoleNotFound = domainerr.ErrRoleNotFound
	ErrRoleExists   = domainerr.ErrRoleExists
	ErrRoleBuiltin  = domainerr.ErrRoleBuiltin
	ErrRoleInUse    = domainerr.ErrRoleInUse
)

// UserRow 是 users 表的行结构（登录时查 username → password_hash + roles）
type UserRow struct {
	ID           int64    // 自增主键
	Username     string   // 用户名（唯一）
	PasswordHash string   // bcrypt 哈希（handler 层比对）
	Roles        []string // 角色列表：["submit"] / ["admin"]
	Email        string   // 邮箱（可空，唯一）
	Phone        string   // 手机号（可空，唯一）
	Age          *int     // 年龄 0-150（可空）
	Gender       string   // male/female/other/unknown
	Status       string   // active/disabled
	TokenVersion int      // 令牌版本：改角色/改密自增，旧 JWT 立即失效
	CreatedAt    string   // 注册时间（RFC3339）
}

// CreateUserInput 创建用户所需的完整字段（密码哈希由 logic 层生成后传入）。
type CreateUserInput struct {
	Username     string
	PasswordHash string
	Roles        []string
	Email        string
	Phone        string
	Age          *int
	Gender       string
	Status       string
}

// UpdateUserProfileInput 更新用户资料/状态；nil 字段表示保持原值。
type UpdateUserProfileInput struct {
	Email  *string
	Phone  *string
	Age    *int
	Gender *string
	Status *string
}

// UserStore 是用户仓储接口（便于测试时 mock）
type UserStore interface {
	// GetUserByUsername 按用户名查用户：未命中返回 ErrUserNotFound
	GetUserByUsername(ctx context.Context, username string) (*UserRow, error)
	// GetUserByID 按主键查用户：未命中返回 ErrUserNotFound
	GetUserByID(ctx context.Context, id int64) (*UserRow, error)
	// GetUserByEmail 按规范化邮箱查用户：未命中返回 ErrUserNotFound
	GetUserByEmail(ctx context.Context, email string) (*UserRow, error)
	// GetUserByPhone 按手机号查用户：未命中返回 ErrUserNotFound
	GetUserByPhone(ctx context.Context, phone string) (*UserRow, error)
	// CreateUser 注册新用户（保留兼容签名）：用户名重复返回 ErrUserExists
	CreateUser(ctx context.Context, username, passwordHash string, roles []string, email string) (int64, error)
	// CreateUserWithProfile 创建带完整资料字段的用户；用户名/邮箱/手机号重复返回对应哨兵错误
	CreateUserWithProfile(ctx context.Context, in CreateUserInput) (int64, error)
	// UpdateUserProfile 更新用户资料/状态；账号不存在返回 ErrUserNotFound，唯一冲突返回对应哨兵错误
	UpdateUserProfile(ctx context.Context, id int64, in UpdateUserProfileInput) error
	// DeleteUser 软删除用户（写入 deleted_at 并递增 token_version）；不存在或已删除返回 ErrUserNotFound
	DeleteUser(ctx context.Context, id int64) error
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
	// ListRoles 列出全部角色（含内置标记与权限码，角色管理页数据源）
	ListRoles(ctx context.Context) ([]RoleRow, error)
	// CountUsers 返回用户总数（分页 total 语义）
	CountUsers(ctx context.Context) (int, error)
	// GetRolePermissions 返回给定角色集合的权限码并集（去重、升序）
	GetRolePermissions(ctx context.Context, roles []string) ([]string, error)
	// CreateRole 创建自定义角色并保存权限码：同名返回 ErrRoleExists
	CreateRole(ctx context.Context, name, description string, permissions []string) error
	// UpdateRole 更新角色说明；replacePermissions=true 时全量替换权限码
	UpdateRole(ctx context.Context, name, description string, permissions []string, replacePermissions bool) error
	// DeleteRole 删除自定义角色：内置角色返回 ErrRoleBuiltin，仍被用户引用返回 ErrRoleInUse
	DeleteRole(ctx context.Context, name string) error
	// GetTokenVersion 查询用户当前令牌版本（JWT 中间件逐请求校验旧 token 是否已撤销）
	GetTokenVersion(ctx context.Context, username string) (int, error)
}

// RoleRow 是 roles 表的行结构（含内置标记与已分配权限）
type RoleRow struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
}

// pgUserStore 是 UserStore 的 PostgreSQL 实现
type pgUserStore struct {
	db *sql.DB // 数据库连接池
}

// NewUserStore 创建用户仓储（main 组装时调用）
func NewUserStore(db *sql.DB) UserStore {
	return &pgUserStore{db: db}
}

// userColumns users 表统一 SELECT 列清单（scanUser 与 ListUsers 扫描顺序必须一致）。
const userColumns = `id, username, password_hash, roles, COALESCE(email,''), COALESCE(phone,''), age,
	COALESCE(gender,'unknown'), COALESCE(status,'active'), token_version,
	to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`

// GetUserByUsername 按 username 查 users 表
func (s *pgUserStore) GetUserByUsername(ctx context.Context, username string) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = $1 AND deleted_at IS NULL`, username)
	return scanUser(row)
}

// GetUserByID 按 id 查 users 表
func (s *pgUserStore) GetUserByID(ctx context.Context, id int64) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1 AND deleted_at IS NULL`, id)
	return scanUser(row)
}

// GetUserByEmail 按小写邮箱查用户（唯一性业务校验）。
func (s *pgUserStore) GetUserByEmail(ctx context.Context, email string) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE lower(email) = lower($1) AND deleted_at IS NULL`, email)
	return scanUser(row)
}

// GetUserByPhone 按手机号查用户（唯一性业务校验）。
func (s *pgUserStore) GetUserByPhone(ctx context.Context, phone string) (*UserRow, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE phone = $1 AND deleted_at IS NULL`, phone)
	return scanUser(row)
}

// scanUser 统一行扫描（TEXT[] 以字符串返回，解析为 []string；NULL email/phone → ""，NULL age → nil）
func scanUser(row *sql.Row) (*UserRow, error) {
	var u UserRow
	var rolesStr string
	var age sql.NullInt64
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &rolesStr, &u.Email, &u.Phone, &age,
		&u.Gender, &u.Status, &u.TokenVersion, &u.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("query user: %w", err)
	}
	if age.Valid {
		v := int(age.Int64)
		u.Age = &v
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

// CreateUser 注册新用户（保留兼容签名，默认性别 unknown、状态 active）：用户名重复返回 ErrUserExists
func (s *pgUserStore) CreateUser(ctx context.Context, username, passwordHash string, roles []string, email string) (int64, error) {
	return s.CreateUserWithProfile(ctx, CreateUserInput{
		Username: username, PasswordHash: passwordHash, Roles: roles, Email: email,
		Gender: "unknown", Status: "active",
	})
}

// CreateUserWithProfile 创建带完整资料字段的用户。
func (s *pgUserStore) CreateUserWithProfile(ctx context.Context, in CreateUserInput) (int64, error) {
	if in.Roles == nil {
		in.Roles = []string{}
	}
	if in.Gender == "" {
		in.Gender = "unknown"
	}
	if in.Status == "" {
		in.Status = "active"
	}
	var age any
	if in.Age != nil {
		age = *in.Age
	}
	var id int64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO users (username, password_hash, roles, email, phone, age, gender, status)
		 VALUES ($1, $2, $3, NULLIF(lower($4), ''), NULLIF($5, ''), $6, $7, $8)
		 ON CONFLICT (username) DO NOTHING
		 RETURNING id`,
		in.Username, in.PasswordHash, in.Roles, in.Email, in.Phone, age, in.Gender, in.Status,
	).Scan(&id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrUserExists
		}
		return 0, mapUserUniqueError(fmt.Errorf("create user %s: %w", in.Username, err))
	}
	return id, nil
}

// UpdateUserProfile 更新用户资料/状态（nil 字段保持原值）。
func (s *pgUserStore) UpdateUserProfile(ctx context.Context, id int64, in UpdateUserProfileInput) error {
	var email, phone, gender, status any
	var age any
	if in.Email != nil {
		email = strings.ToLower(strings.TrimSpace(*in.Email))
	}
	if in.Phone != nil {
		phone = strings.TrimSpace(*in.Phone)
	}
	if in.Age != nil {
		age = *in.Age
	}
	if in.Gender != nil {
		gender = *in.Gender
	}
	if in.Status != nil {
		status = *in.Status
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET
			email = CASE WHEN $1::text IS NULL THEN email ELSE NULLIF($1, '') END,
			phone = CASE WHEN $2::text IS NULL THEN phone ELSE NULLIF($2, '') END,
			age = CASE WHEN $3::int IS NULL THEN age ELSE $3::int END,
			gender = COALESCE($4::text, gender),
			status = COALESCE($5::text, status),
			token_version = token_version + CASE WHEN $5::text = 'disabled' THEN 1 ELSE 0 END,
			updated_at = now()
		 WHERE id = $6 AND deleted_at IS NULL`,
		email, phone, age, gender, status, id,
	)
	if err != nil {
		return mapUserUniqueError(fmt.Errorf("update user %d: %w", id, err))
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// DeleteUser 软删除用户：保留用户行与用户名占位，写入 deleted_at 并递增 token_version。
func (s *pgUserStore) DeleteUser(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET deleted_at = now(), token_version = token_version + 1, updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("delete user %d: %w", id, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// mapUserUniqueError 将 PG 23505 唯一约束冲突映射为业务哨兵错误（并发注册/更新兜底）。
func mapUserUniqueError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "idx_users_email_unique", "users_email_key":
			return ErrEmailExists
		case "idx_users_phone_unique", "users_phone_key":
			return ErrPhoneExists
		case "users_username_key":
			return ErrUserExists
		}
	}
	return err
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
		`SELECT `+userColumns+` FROM users WHERE deleted_at IS NULL ORDER BY id LIMIT $1 OFFSET $2`,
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
		var age sql.NullInt64
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &rolesStr, &u.Email, &u.Phone, &age,
			&u.Gender, &u.Status, &u.TokenVersion, &u.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		if age.Valid {
			v := int(age.Int64)
			u.Age = &v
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
		`UPDATE users SET roles = $1, token_version = token_version + 1, updated_at = now() WHERE id = $2 AND deleted_at IS NULL`,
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
		`UPDATE users SET password_hash = $1, token_version = token_version + 1, updated_at = now() WHERE username = $2 AND deleted_at IS NULL`,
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
	var username string
	// 原子消费：单条 UPDATE ... WHERE used_at IS NULL ... RETURNING，
	// READ COMMITTED 下并发双请求只有一个命中（另一个 used_at 已非 NULL），消除双花窗口。
	err := s.db.QueryRowContext(ctx,
		`UPDATE password_reset_tokens SET used_at = now()
		 WHERE token = $1 AND used_at IS NULL AND expires_at > now()
		 RETURNING username`,
		token,
	).Scan(&username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrInvalidToken
		}
		return "", fmt.Errorf("consume reset token: %w", err)
	}
	return username, nil
}

// GetTokenVersion 查询用户当前 token_version。
func (s *pgUserStore) GetTokenVersion(ctx context.Context, username string) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT token_version FROM users WHERE username = $1 AND deleted_at IS NULL`, username).Scan(&v)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrUserNotFound
		}
		return 0, fmt.Errorf("query token version: %w", err)
	}
	return v, nil
}

// ListRoles 列出全部角色（含角色权限映射，角色权限管理页数据源）
func (s *pgUserStore) ListRoles(ctx context.Context) ([]RoleRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.name, r.description, r.builtin,
		        COALESCE(array_agg(rp.permission ORDER BY rp.permission) FILTER (WHERE rp.permission IS NOT NULL), '{}')::text
		 FROM roles r
		 LEFT JOIN role_permissions rp ON rp.role_name = r.name
		 GROUP BY r.name, r.description, r.builtin
		 ORDER BY r.name`,
	)
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	defer rows.Close()
	out := []RoleRow{}
	for rows.Next() {
		var r RoleRow
		var permsStr string
		if err := rows.Scan(&r.Name, &r.Description, &r.Builtin, &permsStr); err != nil {
			return nil, fmt.Errorf("scan role: %w", err)
		}
		r.Permissions = parsePGArray(permsStr)
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountUsers 返回用户总数（分页 total 语义）
func (s *pgUserStore) CountUsers(ctx context.Context) (int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE deleted_at IS NULL`).Scan(&total); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return total, nil
}

// GetRolePermissions 返回给定角色集合的权限码并集（去重、升序）。
func (s *pgUserStore) GetRolePermissions(ctx context.Context, roles []string) ([]string, error) {
	if len(roles) == 0 {
		return []string{}, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT permission FROM role_permissions WHERE role_name = ANY($1) ORDER BY permission`,
		roles,
	)
	if err != nil {
		return nil, fmt.Errorf("get role permissions: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan role permission: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// insertRolePermissions 在当前事务内写入权限映射（ON CONFLICT 幂等，调用方负责去重与校验）。
func insertRolePermissions(ctx context.Context, tx *sql.Tx, role string, permissions []string) error {
	for _, p := range permissions {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO role_permissions (role_name, permission) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			role, p,
		); err != nil {
			return fmt.Errorf("insert role permission %s/%s: %w", role, p, err)
		}
	}
	return nil
}

// CreateRole 创建自定义角色并保存权限码。
func (s *pgUserStore) CreateRole(ctx context.Context, name, description string, permissions []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create role: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`INSERT INTO roles (name, description, builtin) VALUES ($1, $2, false) ON CONFLICT (name) DO NOTHING`,
		name, description,
	)
	if err != nil {
		return fmt.Errorf("create role %s: %w", name, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrRoleExists
	}
	if err := insertRolePermissions(ctx, tx, name, permissions); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit create role: %w", err)
	}
	return nil
}

// UpdateRole 更新角色说明；replacePermissions=true 时全量替换权限码（admin 由 logic 禁止替换）。
func (s *pgUserStore) UpdateRole(ctx context.Context, name, description string, permissions []string, replacePermissions bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin update role: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `UPDATE roles SET description = $2 WHERE name = $1`, name, description)
	if err != nil {
		return fmt.Errorf("update role %s: %w", name, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrRoleNotFound
	}
	if replacePermissions {
		if _, err := tx.ExecContext(ctx, `DELETE FROM role_permissions WHERE role_name = $1`, name); err != nil {
			return fmt.Errorf("clear role permissions %s: %w", name, err)
		}
		if err := insertRolePermissions(ctx, tx, name, permissions); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit update role: %w", err)
	}
	return nil
}

// DeleteRole 删除自定义角色；内置角色或仍被用户引用的角色拒绝删除。
func (s *pgUserStore) DeleteRole(ctx context.Context, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete role: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var builtin bool
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM roles WHERE name = $1 FOR UPDATE`, name).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRoleNotFound
		}
		return fmt.Errorf("query role %s: %w", name, err)
	}
	if builtin {
		return ErrRoleBuiltin
	}
	var inUse bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE $1 = ANY(roles) AND deleted_at IS NULL)`, name).Scan(&inUse); err != nil {
		return fmt.Errorf("check role %s in use: %w", name, err)
	}
	if inUse {
		return ErrRoleInUse
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM roles WHERE name = $1`, name); err != nil {
		return fmt.Errorf("delete role %s: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete role: %w", err)
	}
	return nil
}
