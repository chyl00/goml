// 用户与认证业务逻辑：从 handler 层下沉 bcrypt 哈希、令牌生成、角色白名单校验与仓储访问。
package logic

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"base/internal/auth"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// 用户/认证领域哨兵错误（handler 据此映射 HTTP 状态码，不再感知 store 实现细节）。
var (
	ErrUserStoreUnavailable = errors.New("user store unavailable")
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrUsernameTaken        = errors.New("username already registered")
	ErrUserNotFound         = errors.New("user not found")
	ErrInvalidPassword      = errors.New("password must be >= 8 chars")
	ErrInvalidUsername      = errors.New("username must be 3-32 chars (letters/digits/underscore)")
	ErrInvalidResetToken    = errors.New("reset token invalid or expired")
	ErrUnknownRole          = errors.New("unknown role")
	// RBAC 角色/权限管理哨兵错误
	ErrRoleNotFound      = errors.New("role not found")
	ErrRoleExists        = errors.New("role already exists")
	ErrRoleBuiltin       = errors.New("builtin role cannot be deleted")
	ErrRoleInUse         = errors.New("role is assigned to users and cannot be deleted")
	ErrInvalidRoleName   = errors.New("role name must be 2-32 chars: lowercase letters, digits, underscore or hyphen")
	ErrInvalidPermission = errors.New("unknown permission")
)

// KnownRoles 内置角色名称（保留导出兼容；角色合法性以 roles 表为准，支持自定义角色）。
var KnownRoles = map[string]bool{"admin": true, "submit": true, "viewer": true}

var roleNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// dummyPasswordHash 用于用户不存在时执行一次等价 bcrypt 比较，拉平登录响应耗时防用户名枚举
// （bcrypt 哈希 of "invalid-placeholder-password"，不对应任何真实账户）。
var dummyPasswordHash = []byte("$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")

// UserLogic 封装登录鉴权、注册、密码找回与用户管理业务。
type UserLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewUserLogic 构造 UserLogic。
func NewUserLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserLogic {
	return &UserLogic{ctx: ctx, svcCtx: svcCtx}
}

// Available 用户仓储是否可用（dev 模式下可为 nil）。
func (l *UserLogic) Available() bool { return l.svcCtx.UserStore != nil }

// Authenticate 校验用户名密码：成功返回用户行；凭据错误统一返回 ErrInvalidCredentials（不区分用户不存在/密码错误）。
func (l *UserLogic) Authenticate(username, password string) (*store.UserRow, error) {
	if l.svcCtx.UserStore == nil {
		return nil, ErrUserStoreUnavailable
	}
	user, err := l.svcCtx.UserStore.GetUserByUsername(l.ctx, username)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			// 防用户名枚举时序差：不存在的用户也执行一次等价 bcrypt 比较
			_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("user lookup: %w", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}
	return user, nil
}

// ListUsers 分页列出用户（不含密码哈希），同时返回真实总数供前端分页使用。
func (l *UserLogic) ListUsers(limit, offset int) ([]types.UserRowResp, int, error) {
	if l.svcCtx.UserStore == nil {
		return nil, 0, ErrUserStoreUnavailable
	}
	users, err := l.svcCtx.UserStore.ListUsers(l.ctx, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := l.svcCtx.UserStore.CountUsers(l.ctx)
	if err != nil {
		return nil, 0, err
	}
	items := make([]types.UserRowResp, 0, len(users))
	for _, u := range users {
		items = append(items, types.UserRowResp{
			ID: u.ID, Username: u.Username, Roles: u.Roles, Email: u.Email, CreatedAt: u.CreatedAt,
		})
	}
	return items, total, nil
}

// CreateUser 管理员创建用户（校验用户名/密码/角色存在性；roles 为空默认 viewer）。
func (l *UserLogic) CreateUser(username, password, email string, roles []string) (int64, error) {
	if !ValidUsername(username) || len(password) < 8 {
		return 0, fmt.Errorf("%w: %v", ErrInvalidArgument, ErrInvalidUsername)
	}
	if len(roles) == 0 {
		roles = []string{"viewer"}
	}
	roles, err := l.validateRoleNames(roles)
	if err != nil {
		return 0, err
	}
	if err := l.authorizeRoleAssignment(roles); err != nil {
		return 0, err
	}
	return l.createHashedUser(username, password, roles, email)
}

// Register 自助注册：默认角色 viewer。
func (l *UserLogic) Register(username, password, email string) (int64, error) {
	if !ValidUsername(username) || len(password) < 8 {
		return 0, fmt.Errorf("%w: %v", ErrInvalidArgument, ErrInvalidUsername)
	}
	return l.createHashedUser(username, password, []string{"viewer"}, email)
}

func (l *UserLogic) createHashedUser(username, password string, roles []string, email string) (int64, error) {
	if l.svcCtx.UserStore == nil {
		return 0, ErrUserStoreUnavailable
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("hash password: %w", err)
	}
	id, err := l.svcCtx.UserStore.CreateUser(l.ctx, username, string(hash), roles, email)
	if err != nil {
		if errors.Is(err, store.ErrUserExists) {
			return 0, ErrUsernameTaken
		}
		return 0, err
	}
	return id, nil
}

// UpdateUserRoles 更新用户角色（校验非空、角色存在于 roles 表、id 格式）。
func (l *UserLogic) UpdateUserRoles(idStr string, roles []string) error {
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	if len(roles) == 0 {
		return fmt.Errorf("%w: roles must not be empty", ErrInvalidArgument)
	}
	roles, err := l.validateRoleNames(roles)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: invalid user id", ErrInvalidArgument)
	}
	target, err := l.svcCtx.UserStore.GetUserByID(l.ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	if !isAdminRequest(l.ctx) {
		// 非 admin 不得修改 admin 账号（防降级/接管），也不得授予 admin 或超出自身权限的角色。
		if containsRole(target.Roles, "admin") {
			return fmt.Errorf("%w: only admin can modify an admin user's roles", ErrForbidden)
		}
		if err := l.authorizeRoleAssignment(roles); err != nil {
			return err
		}
	} else if containsRole(target.Roles, "admin") && !containsRole(roles, "admin") {
		// 防止误操作/恶意请求移除最后一个 admin 导致平台锁死。
		if err := l.ensureNotLastAdmin(id); err != nil {
			return err
		}
	}
	if err := l.svcCtx.UserStore.UpdateUserRoles(l.ctx, id, roles); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	return nil
}

func containsRole(roles []string, want string) bool {
	for _, r := range roles {
		if strings.TrimSpace(r) == want {
			return true
		}
	}
	return false
}

// authorizeRoleAssignment 校验当前操作者是否有权把目标角色集合授予用户：
//   - admin / 无 claims 内部调用：放行；
//   - 非 admin：禁止授予 admin；内置标准角色 viewer/submit 可分配；
//   - 自定义角色：其权限必须是操作者自身已拥有权限的子集，防止借用户管理越权委派。
func (l *UserLogic) authorizeRoleAssignment(roles []string) error {
	if isAdminRequest(l.ctx) {
		return nil
	}
	claims := auth.FromContext(l.ctx)
	if claims == nil {
		return nil
	}
	rows, err := l.svcCtx.UserStore.ListRoles(l.ctx)
	if err != nil {
		return err
	}
	byName := make(map[string]store.RoleRow, len(rows))
	for _, row := range rows {
		byName[row.Name] = row
	}
	callerPerms, err := l.callerPermissionSet(claims)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if role == "admin" {
			return fmt.Errorf("%w: only admin can grant or revoke the admin role", ErrForbidden)
		}
		row, ok := byName[role]
		if !ok {
			return fmt.Errorf("%w: unknown role: %s", ErrInvalidArgument, role)
		}
		if row.Builtin && (role == "viewer" || role == "submit") {
			continue
		}
		for _, perm := range row.Permissions {
			if !callerPerms[perm] {
				return fmt.Errorf("%w: cannot grant role %q with permission %q not held by caller", ErrForbidden, role, perm)
			}
		}
	}
	return nil
}

// callerPermissionSet 解析当前 JWT claims 角色对应的有效权限集合。
func (l *UserLogic) callerPermissionSet(claims *auth.Claims) (map[string]bool, error) {
	perms, err := l.svcCtx.UserStore.GetRolePermissions(l.ctx, claims.Roles)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(perms))
	for _, p := range perms {
		out[p] = true
	}
	return out, nil
}

// authorizePermissionGrant 校验角色创建/更新时的权限集合不超过操作者自身已有权限（admin/内部调用放行）。
func (l *UserLogic) authorizePermissionGrant(perms []string) error {
	if isAdminRequest(l.ctx) {
		return nil
	}
	claims := auth.FromContext(l.ctx)
	if claims == nil {
		return nil
	}
	callerPerms, err := l.callerPermissionSet(claims)
	if err != nil {
		return err
	}
	for _, perm := range perms {
		if !callerPerms[perm] {
			return fmt.Errorf("%w: cannot grant permission %q not held by caller", ErrForbidden, perm)
		}
	}
	return nil
}

// ensureNotLastAdmin 在移除 admin 角色前统计剩余 admin 数量，拒绝移除最后一个 admin。
func (l *UserLogic) ensureNotLastAdmin(targetID int64) error {
	const pageSize = 200
	admins := 0
	for offset := 0; offset < 1000000; offset += pageSize {
		users, err := l.svcCtx.UserStore.ListUsers(l.ctx, pageSize, offset)
		if err != nil {
			return err
		}
		for _, u := range users {
			if containsRole(u.Roles, "admin") && u.ID != targetID {
				admins++
			}
		}
		if len(users) < pageSize {
			break
		}
	}
	if admins == 0 {
		return fmt.Errorf("%w: cannot remove the last admin", ErrConflict)
	}
	return nil
}

// validateRoleNames 校验角色名非空、去重且全部存在于 roles 表（内置 + 自定义角色）。
func (l *UserLogic) validateRoleNames(roles []string) ([]string, error) {
	if l.svcCtx.UserStore == nil {
		return nil, ErrUserStoreUnavailable
	}
	rows, err := l.svcCtx.UserStore.ListRoles(l.ctx)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(rows))
	for _, row := range rows {
		known[row.Name] = true
	}
	seen := make(map[string]bool, len(roles))
	out := make([]string, 0, len(roles))
	for _, role := range roles {
		role = strings.TrimSpace(role)
		if role == "" || !known[role] {
			return nil, fmt.Errorf("%w: unknown role: %s", ErrInvalidArgument, role)
		}
		if !seen[role] {
			seen[role] = true
			out = append(out, role)
		}
	}
	return out, nil
}

// ListRoles 列出全部角色（含内置标记与已分配权限码；角色权限管理页数据源）。
func (l *UserLogic) ListRoles() ([]types.RoleRowResp, error) {
	if l.svcCtx.UserStore == nil {
		return nil, ErrUserStoreUnavailable
	}
	roles, err := l.svcCtx.UserStore.ListRoles(l.ctx)
	if err != nil {
		return nil, err
	}
	out := make([]types.RoleRowResp, 0, len(roles))
	for _, role := range roles {
		perms := role.Permissions
		if perms == nil {
			perms = []string{}
		}
		out = append(out, types.RoleRowResp{
			Name: role.Name, Description: role.Description, Builtin: role.Builtin, Permissions: perms,
		})
	}
	return out, nil
}

// ListPermissions 返回权限目录（供角色权限分配页按分组展示）。
func (l *UserLogic) ListPermissions() []types.PermissionDef {
	out := make([]types.PermissionDef, 0, len(auth.PermissionCatalog))
	for _, p := range auth.PermissionCatalog {
		out = append(out, types.PermissionDef{
			Key: p.Key, Label: p.Label, Group: p.Group, Description: p.Description,
		})
	}
	return out
}

// ValidRoleName 校验自定义角色名：2-32 位，小写字母开头，仅允许小写字母/数字/下划线/连字符。
func ValidRoleName(name string) bool {
	return roleNameRe.MatchString(name)
}

// normalizePermissions 校验并规范化权限码集合：拒绝目录外权限，按目录顺序去重返回。
func normalizePermissions(perms []string) ([]string, error) {
	want := make(map[string]bool, len(perms))
	for _, p := range perms {
		if !auth.ValidPermission(p) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidPermission, p)
		}
		want[p] = true
	}
	out := make([]string, 0, len(want))
	for _, def := range auth.PermissionCatalog {
		if want[def.Key] {
			out = append(out, def.Key)
		}
	}
	return out, nil
}

func validateRoleDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	if utf8.RuneCountInString(desc) > 200 {
		return "", fmt.Errorf("%w: role description must be <= 200 chars", ErrInvalidArgument)
	}
	return desc, nil
}

func mapRoleStoreError(err error) error {
	switch {
	case errors.Is(err, store.ErrRoleNotFound):
		return ErrRoleNotFound
	case errors.Is(err, store.ErrRoleExists):
		return ErrRoleExists
	case errors.Is(err, store.ErrRoleBuiltin):
		return ErrRoleBuiltin
	case errors.Is(err, store.ErrRoleInUse):
		return ErrRoleInUse
	default:
		return err
	}
}

// CreateRole 创建自定义角色并分配权限（校验角色名、说明长度与权限码合法性）。
func (l *UserLogic) CreateRole(name, description string, permissions []string) error {
	name = strings.TrimSpace(name)
	if !ValidRoleName(name) {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, ErrInvalidRoleName)
	}
	desc, err := validateRoleDescription(description)
	if err != nil {
		return err
	}
	perms, err := normalizePermissions(permissions)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	if err := l.authorizePermissionGrant(perms); err != nil {
		return err
	}
	if err := l.svcCtx.UserStore.CreateRole(l.ctx, name, desc, perms); err != nil {
		return mapRoleStoreError(err)
	}
	return nil
}

// UpdateRole 更新角色说明与权限；内置 admin 角色权限锁定为全量，仅允许修改说明。
func (l *UserLogic) UpdateRole(name, description string, permissions []string) error {
	name = strings.TrimSpace(name)
	if !ValidRoleName(name) {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, ErrInvalidRoleName)
	}
	desc, err := validateRoleDescription(description)
	if err != nil {
		return err
	}
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	roles, err := l.svcCtx.UserStore.ListRoles(l.ctx)
	if err != nil {
		return err
	}
	var target *store.RoleRow
	for i := range roles {
		if roles[i].Name == name {
			target = &roles[i]
			break
		}
	}
	if target == nil {
		return ErrRoleNotFound
	}
	if name == "admin" {
		if !isAdminRequest(l.ctx) {
			return fmt.Errorf("%w: only admin can update the admin role", ErrForbidden)
		}
		if err := l.svcCtx.UserStore.UpdateRole(l.ctx, name, desc, nil, false); err != nil {
			return mapRoleStoreError(err)
		}
		return nil
	}
	// permissions == nil 表示请求未携带权限字段：仅更新说明，保留现有权限分配。
	if permissions == nil {
		if err := l.svcCtx.UserStore.UpdateRole(l.ctx, name, desc, nil, false); err != nil {
			return mapRoleStoreError(err)
		}
		return nil
	}
	perms, err := normalizePermissions(permissions)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	if err := l.authorizePermissionGrant(perms); err != nil {
		return err
	}
	if err := l.svcCtx.UserStore.UpdateRole(l.ctx, name, desc, perms, true); err != nil {
		return mapRoleStoreError(err)
	}
	return nil
}

// DeleteRole 删除自定义角色（内置角色与仍被用户引用的角色不可删除）。
func (l *UserLogic) DeleteRole(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%w: role name required", ErrInvalidArgument)
	}
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	if err := l.svcCtx.UserStore.DeleteRole(l.ctx, name); err != nil {
		return mapRoleStoreError(err)
	}
	return nil
}

// ForgotPassword 发起密码找回：不泄露用户是否存在（用户不存在返回空 token 且无错误）。
// 仅当 auth.devResetToken=true 时回传令牌（无邮件通道的演示降级）。
func (l *UserLogic) ForgotPassword(username string) (string, error) {
	if l.svcCtx.UserStore == nil {
		return "", nil
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return "", nil
	}
	if _, err := l.svcCtx.UserStore.GetUserByUsername(l.ctx, username); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return "", nil
		}
		return "", err
	}
	token, err := randomToken(32)
	if err != nil {
		return "", fmt.Errorf("generate reset token: %w", err)
	}
	if err := l.svcCtx.UserStore.CreateResetToken(l.ctx, username, token, time.Now().Add(30*time.Minute)); err != nil {
		return "", fmt.Errorf("create reset token: %w", err)
	}
	if l.svcCtx.Config.Auth.DevResetToken {
		return token, nil
	}
	return "", nil
}

// ResetPassword 凭令牌重置密码（消费令牌 → 哈希新密码 → 更新密码并递增 token_version）。
func (l *UserLogic) ResetPassword(token, password string) error {
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	if len(password) < 8 {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, ErrInvalidPassword)
	}
	// 先完成不可失败的密码哈希，再消费一次性令牌，避免哈希失败导致有效令牌被白白消耗。
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	username, err := l.svcCtx.UserStore.ConsumeResetToken(l.ctx, token)
	if err != nil {
		if errors.Is(err, store.ErrInvalidToken) {
			return ErrInvalidResetToken
		}
		return err
	}
	if err := l.svcCtx.UserStore.UpdateUserPassword(l.ctx, username, string(hash)); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	return nil
}

// ValidUsername 用户名规则：3-32 位字母/数字/下划线。
func ValidUsername(name string) bool {
	if len(name) < 3 || len(name) > 32 {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
		default:
			return false
		}
	}
	return true
}

// randomToken 生成密码学安全的十六进制令牌；rand 失败时返回错误（fail-closed）。
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
