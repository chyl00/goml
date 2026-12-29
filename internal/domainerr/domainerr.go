// Package domainerr 集中定义跨 handler / logic / rpcutil 共享的业务哨兵错误。
// 哨兵错误属于领域契约而非 SQL 实现细节，因此不放在 internal/store：
// handler 与 rpcutil 只依赖本包即可映射 HTTP/gRPC 错误，避免反向依赖仓储层。
package domainerr

import "errors"

// 通用仓储查询与任务状态机哨兵错误。
var (
	ErrNotFound          = errors.New("task not found")
	ErrIllegalTransition = errors.New("illegal phase transition")
	ErrNoSlot            = errors.New("no slot available")
	ErrCommitConflict    = errors.New("commit hash conflict")
	ErrNoChanges         = errors.New("no file changes")
	ErrPathExists        = errors.New("path already exists")
)

// 用户与 RBAC 仓储哨兵错误。
var (
	ErrUserNotFound = errors.New("user not found")
	ErrUserExists   = errors.New("user already exists")
	ErrEmailExists  = errors.New("email already exists")
	ErrPhoneExists  = errors.New("phone already exists")
	ErrInvalidToken = errors.New("invalid reset token")

	ErrRoleNotFound = errors.New("role not found")
	ErrRoleExists   = errors.New("role already exists")
	ErrRoleBuiltin  = errors.New("builtin role cannot be deleted")
	ErrRoleInUse    = errors.New("role is assigned to users")
)
