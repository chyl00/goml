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
	"base/internal/validation"
)

// 用户/认证领域哨兵错误（handler 据此映射 HTTP 状态码，不再感知 store 实现细节）。
var (
	ErrUserStoreUnavailable      = errors.New("user store unavailable")
	ErrInvalidCredentials        = errors.New("invalid credentials")
	ErrUserDisabled              = errors.New("user is disabled")
	ErrUsernameTaken             = errors.New("username already registered")
	ErrEmailTaken                = errors.New("email already registered")
	ErrPhoneTaken                = errors.New("phone already registered")
	ErrUserNotFound              = errors.New("user not found")
	ErrInvalidPassword           = errors.New("password must be 6-30 chars")
	ErrInvalidUsername           = errors.New("username must be 4-20 chars (letters/digits/underscore, not all digits)")
	ErrInvalidResetToken         = errors.New("reset token invalid or expired")
	ErrPasswordResetUnavailable  = errors.New("password reset email service unavailable")
	ErrPasswordResetEmailMissing = errors.New("account has no email for password reset")
	ErrUnknownRole               = errors.New("unknown role")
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
	user, err := l.svcCtx.UserStore.GetUserByUsername(l.ctx, strings.TrimSpace(username))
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
	// 密码校验通过后再判断账号状态，避免未认证请求枚举账号状态。
	if user.Status == validation.StatusDisabled {
		return nil, ErrUserDisabled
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
		gender, status := u.Gender, u.Status
		if gender == "" {
			gender = validation.GenderUnknown
		}
		if status == "" {
			status = validation.StatusActive
		}
		items = append(items, types.UserRowResp{
			ID: u.ID, Username: u.Username, Roles: u.Roles, Email: u.Email, Phone: u.Phone,
			Age: u.Age, Gender: gender, Status: status, CreatedAt: u.CreatedAt,
		})
	}
	return items, total, nil
}

// UserProfileParams 创建用户所需完整资料（管理员创建与自助注册共用）。
type UserProfileParams struct {
	Username string
	Password string
	Email    string
	Phone    string
	Age      *int
	Gender   string
	Status   string
	Roles    []string
}

// CreateUser 管理员创建用户（保留兼容签名，校验用户名/密码/角色存在性；roles 为空默认 viewer）。
func (l *UserLogic) CreateUser(username, password, email string, roles []string) (int64, error) {
	return l.CreateUserWithProfile(UserProfileParams{
		Username: username, Password: password, Email: email, Roles: roles,
	})
}

// CreateUserWithProfile 管理员创建用户（完整字段 + 唯一性业务校验 + 角色权限校验）。
func (l *UserLogic) CreateUserWithProfile(p UserProfileParams) (int64, error) {
	user, err := validation.ValidateUsername(p.Username)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	if err := validation.ValidatePassword(p.Password); err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	email, err := validation.ValidateOptionalEmail(p.Email)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	phone, err := validation.ValidateOptionalPhone(p.Phone)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	if err := validation.ValidateAge(p.Age); err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	gender, err := validation.NormalizeGender(p.Gender, true)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	status, err := validation.NormalizeStatus(p.Status, true)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	roles := p.Roles
	if len(roles) == 0 {
		roles = []string{"viewer"}
	}
	roles, err = l.validateRoleNames(roles)
	if err != nil {
		return 0, err
	}
	if err := l.authorizeRoleAssignment(roles); err != nil {
		return 0, err
	}
	return l.createHashedUserWithProfile(UserProfileParams{
		Username: user, Password: p.Password, Email: email, Phone: phone,
		Age: p.Age, Gender: gender, Status: status, Roles: roles,
	})
}

// Register 自助注册（保留兼容签名）：默认角色 viewer。
func (l *UserLogic) Register(username, password, email string) (int64, error) {
	return l.RegisterWithProfile(UserProfileParams{Username: username, Password: password, Email: email})
}

// RegisterWithProfile 自助注册完整字段：默认 viewer、默认 active，不允许自助注册为 disabled。
func (l *UserLogic) RegisterWithProfile(p UserProfileParams) (int64, error) {
	p.Roles = []string{"viewer"}
	p.Status = validation.StatusActive
	// 复用完整校验但跳过角色白名单/权限检查（角色固定 viewer）。
	user, err := validation.ValidateUsername(p.Username)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	if err := validation.ValidatePassword(p.Password); err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	email, err := validation.ValidateOptionalEmail(p.Email)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	phone, err := validation.ValidateOptionalPhone(p.Phone)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	if err := validation.ValidateAge(p.Age); err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	gender, err := validation.NormalizeGender(p.Gender, true)
	if err != nil {
		return 0, errors.Join(ErrInvalidArgument, err)
	}
	return l.createHashedUserWithProfile(UserProfileParams{
		Username: user, Password: p.Password, Email: email, Phone: phone,
		Age: p.Age, Gender: gender, Status: validation.StatusActive, Roles: p.Roles,
	})
}

func (l *UserLogic) createHashedUserWithProfile(p UserProfileParams) (int64, error) {
	if l.svcCtx.UserStore == nil {
		return 0, ErrUserStoreUnavailable
	}
	if err := l.checkUserFieldsUnique(0, p.Username, p.Email, p.Phone); err != nil {
		return 0, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(p.Password), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("hash password: %w", err)
	}
	id, err := l.svcCtx.UserStore.CreateUserWithProfile(l.ctx, store.CreateUserInput{
		Username: p.Username, PasswordHash: string(hash), Roles: p.Roles,
		Email: p.Email, Phone: p.Phone, Age: p.Age, Gender: p.Gender, Status: p.Status,
	})
	if err != nil {
		return 0, mapUserStoreConflict(err)
	}
	return id, nil
}

// UpdateUserProfile 管理员更新用户资料/状态：字段白名单校验 + 唯一性校验 + 管理员保护。
func (l *UserLogic) UpdateUserProfile(idStr string, req *types.UpdateUserReq) error {
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("%w: 用户 ID 不合法", ErrInvalidArgument)
	}
	target, err := l.svcCtx.UserStore.GetUserByID(l.ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	if !isAdminRequest(l.ctx) && containsRole(target.Roles, "admin") {
		return fmt.Errorf("%w: only admin can modify an admin user", ErrForbidden)
	}
	in := store.UpdateUserProfileInput{}
	if req.Email != nil {
		email, err := validation.ValidateOptionalEmail(*req.Email)
		if err != nil {
			return errors.Join(ErrInvalidArgument, err)
		}
		in.Email = &email
	}
	if req.Phone != nil {
		phone, err := validation.ValidateOptionalPhone(*req.Phone)
		if err != nil {
			return errors.Join(ErrInvalidArgument, err)
		}
		in.Phone = &phone
	}
	if req.Age != nil {
		if err := validation.ValidateAge(req.Age); err != nil {
			return errors.Join(ErrInvalidArgument, err)
		}
		in.Age = req.Age
	}
	if req.Gender != nil {
		gender, err := validation.NormalizeGender(*req.Gender, false)
		if err != nil {
			return errors.Join(ErrInvalidArgument, err)
		}
		if gender != "" {
			in.Gender = &gender
		}
	}
	if req.Status != nil {
		status, err := validation.NormalizeStatus(*req.Status, false)
		if err != nil {
			return errors.Join(ErrInvalidArgument, err)
		}
		if status != "" {
			in.Status = &status
		}
	}
	if in.Email != nil || in.Phone != nil {
		email := ""
		if in.Email != nil {
			email = *in.Email
		}
		phone := ""
		if in.Phone != nil {
			phone = *in.Phone
		}
		if err := l.checkUserFieldsUnique(id, "", email, phone); err != nil {
			return err
		}
	}
	if in.Status != nil && *in.Status == validation.StatusDisabled {
		if claims := auth.FromContext(l.ctx); claims != nil && claims.Subject == target.Username {
			return fmt.Errorf("%w: 不能禁用当前登录账号", ErrConflict)
		}
		if containsRole(target.Roles, "admin") {
			if err := l.ensureNotLastAdmin(id); err != nil {
				return err
			}
		}
	}
	if err := l.svcCtx.UserStore.UpdateUserProfile(l.ctx, id, in); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return mapUserStoreConflict(err)
	}
	return nil
}

// DeleteUser 管理员软删除用户：保留历史归属与用户名占位，阻止删除自己或最后一个管理员。
func (l *UserLogic) DeleteUser(idStr string) error {
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("%w: 用户 ID 不合法", ErrInvalidArgument)
	}
	target, err := l.svcCtx.UserStore.GetUserByID(l.ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	if claims := auth.FromContext(l.ctx); claims != nil && claims.Subject == target.Username {
		return fmt.Errorf("%w: 不能删除当前登录账号", ErrConflict)
	}
	if !isAdminRequest(l.ctx) && containsRole(target.Roles, "admin") {
		return fmt.Errorf("%w: 仅管理员可以删除管理员账号", ErrForbidden)
	}
	if containsRole(target.Roles, "admin") {
		if err := l.ensureNotLastAdmin(id); err != nil {
			return err
		}
	}
	if err := l.svcCtx.UserStore.DeleteUser(l.ctx, id); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	return nil
}

// checkUserFieldsUnique 唯一性业务校验：用户名/邮箱/手机号；excludeID 用于更新时排除自身。
func (l *UserLogic) checkUserFieldsUnique(excludeID int64, username, email, phone string) error {
	if username != "" {
		existing, err := l.svcCtx.UserStore.GetUserByUsername(l.ctx, username)
		if err == nil && existing.ID != excludeID {
			return ErrUsernameTaken
		}
		if err != nil && !errors.Is(err, store.ErrUserNotFound) {
			return err
		}
	}
	if email != "" {
		existing, err := l.svcCtx.UserStore.GetUserByEmail(l.ctx, email)
		if err == nil && existing.ID != excludeID {
			return ErrEmailTaken
		}
		if err != nil && !errors.Is(err, store.ErrUserNotFound) {
			return err
		}
	}
	if phone != "" {
		existing, err := l.svcCtx.UserStore.GetUserByPhone(l.ctx, phone)
		if err == nil && existing.ID != excludeID {
			return ErrPhoneTaken
		}
		if err != nil && !errors.Is(err, store.ErrUserNotFound) {
			return err
		}
	}
	return nil
}

func mapUserStoreConflict(err error) error {
	switch {
	case errors.Is(err, store.ErrUserExists):
		return ErrUsernameTaken
	case errors.Is(err, store.ErrEmailExists):
		return ErrEmailTaken
	case errors.Is(err, store.ErrPhoneExists):
		return ErrPhoneTaken
	default:
		return err
	}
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
		return fmt.Errorf("%w: 不能移除或删除最后一个管理员", ErrConflict)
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
// - dev 降级：auth.devResetToken=true 时直接回传令牌，不发送邮件；
// - 邮件模式：必须配置 auth.smtp，否则返回 ErrPasswordResetUnavailable（避免“声称已发送但永远收不到邮件”）；
// - SMTP 发送失败返回错误，由 handler 统一记为 500 并提示用户稍后重试。
func (l *UserLogic) ForgotPassword(username string) (string, error) {
	if l.svcCtx.UserStore == nil {
		return "", nil
	}
	authCfg := l.svcCtx.Config.Auth
	if !authCfg.DevResetToken && !authCfg.PasswordResetEmailConfigured() {
		return "", ErrPasswordResetUnavailable
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return "", nil
	}
	user, err := l.svcCtx.UserStore.GetUserByUsername(l.ctx, username)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			return "", nil
		}
		return "", err
	}
	email := strings.TrimSpace(user.Email)
	if !authCfg.DevResetToken && email == "" {
		return "", ErrPasswordResetEmailMissing
	}
	token, err := randomToken(32)
	if err != nil {
		return "", fmt.Errorf("generate reset token: %w", err)
	}
	if err := l.svcCtx.UserStore.CreateResetToken(l.ctx, username, token, time.Now().Add(30*time.Minute)); err != nil {
		return "", fmt.Errorf("create reset token: %w", err)
	}
	if authCfg.DevResetToken {
		return token, nil
	}
	if err := sendResetPasswordMail(authCfg, email, username, token); err != nil {
		return "", fmt.Errorf("send password reset email: %w", err)
	}
	return "", nil
}

// ResetPassword 凭令牌重置密码（消费令牌 → 哈希新密码 → 更新密码并递增 token_version）。
func (l *UserLogic) ResetPassword(token, password string) error {
	if l.svcCtx.UserStore == nil {
		return ErrUserStoreUnavailable
	}
	if err := validation.ValidatePassword(password); err != nil {
		return errors.Join(ErrInvalidArgument, err)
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

// ValidUsername 用户名规则：4-20 位字母/数字/下划线，且不允许纯数字（与前后端统一规则一致）。
func ValidUsername(name string) bool {
	_, err := validation.ValidateUsername(name)
	return err == nil
}

// randomToken 生成密码学安全的十六进制令牌；rand 失败时返回错误（fail-closed）。
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
