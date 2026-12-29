package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/store"
)

// ErrForbidden 调用方已认证但无权访问目标资源（handler 映射为 403）
var ErrForbidden = errors.New("forbidden")

// ErrUnauthorized 调用方未认证或凭据失效（gRPC 映射为 Unauthenticated）。
var ErrUnauthorized = errors.New("unauthorized")

// actorIdentity 返回当前请求的（用户主体, 是否 admin）。
// 无 claims（未注入认证主体）时 ok=false，各授权函数必须按默认拒绝（fail-closed）处理；
// 可信内部调用必须通过 auth.WithInternal(ctx) 显式注入内部服务主体。
func actorIdentity(ctx context.Context) (subject string, admin bool, ok bool) {
	c := auth.FromContext(ctx)
	if c == nil {
		return "", false, false
	}
	if c.Internal {
		return c.Subject, true, true
	}
	for _, r := range c.Roles {
		if r == "admin" {
			return c.Subject, true, true
		}
	}
	return c.Subject, false, true
}

// isAdminRequest 判断当前请求是否为 admin 或显式内部服务主体；无 claims 默认拒绝。
func isAdminRequest(ctx context.Context) bool {
	_, admin, ok := actorIdentity(ctx)
	return ok && (admin || auth.IsInternal(ctx))
}

// actorSubmitter 统一确定资源提交者身份：已认证请求强制使用 JWT claims.Subject，
// 忽略请求体自报的 submitter（防止身份伪造与配额绕过，P1-02）；仅显式内部服务主体
// （auth.WithInternal）可回退请求字段；无 claims 时不采信请求体自报身份。
func actorSubmitter(ctx context.Context, requested string) string {
	if auth.IsInternal(ctx) {
		return strings.TrimSpace(requested)
	}
	if subject, _, ok := actorIdentity(ctx); ok && strings.TrimSpace(subject) != "" {
		return subject
	}
	return ""
}

// actorCanAccessOwner 校验当前调用方是否可以访问归属 owner 的资源：
// admin 或显式内部服务主体放行；普通用户仅能访问 submitter 等于自身 subject 的资源；无 claims 默认拒绝。
func actorCanAccessOwner(ctx context.Context, owner string) bool {
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return false
	}
	if admin || auth.IsInternal(ctx) {
		return true
	}
	return strings.TrimSpace(subject) != "" && strings.TrimSpace(owner) == strings.TrimSpace(subject)
}

// requireOwnerAccess 校验当前调用方是否有权访问归属 owner 的资源。
// admin / 显式内部服务主体放行；普通用户仅可访问 submitter == subject 的资源；无 claims 默认拒绝。
func requireOwnerAccess(ctx context.Context, owner, resource string) error {
	if actorCanAccessOwner(ctx, owner) {
		return nil
	}
	return fmt.Errorf("%w: %s belongs to another user", ErrForbidden, resource)
}

// requireProjectAccessByName 校验调用方是否有权访问指定名称的项目（admin / 显式内部服务主体全通）。
// 项目不存在返回 ErrForbidden；存在但归属他人返回 ErrForbidden；无 claims 返回 ErrUnauthorized。
func requireProjectAccessByName(ctx context.Context, st store.ProjectStore, project string) (*model.Project, error) {
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if admin || auth.IsInternal(ctx) {
		return nil, nil
	}
	if st == nil {
		return nil, fmt.Errorf("%w: project store unavailable", ErrForbidden)
	}
	p, err := st.GetProjectByName(ctx, project)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: project %q not found", ErrForbidden, project)
		}
		return nil, err
	}
	if p.Owner != subject {
		member, err := st.IsProjectMember(ctx, p.ID, subject)
		if err != nil {
			return nil, err
		}
		if !member {
			return nil, fmt.Errorf("%w: project %q is owned by another user", ErrForbidden, project)
		}
	}
	return p, nil
}

// projectRoleCanWrite 项目成员角色写权限矩阵：admin/developer 可写，viewer 只读；
// 空角色（历史数据）按 developer 处理以保持兼容。
func projectRoleCanWrite(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", "admin", "developer":
		return true
	default:
		return false
	}
}

// requireProjectWriteAccess 校验调用方对项目 p 的写权限：
// admin / 显式内部服务主体放行；项目 owner 放行；成员需角色为 admin 或 developer（viewer 只读拒绝）；无 claims 默认拒绝。
func requireProjectWriteAccess(ctx context.Context, st store.Store, p *model.Project, resource string) error {
	if p == nil {
		return nil
	}
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if admin || auth.IsInternal(ctx) {
		return nil
	}
	if st == nil {
		return fmt.Errorf("%w: project store unavailable", ErrForbidden)
	}
	subject = strings.TrimSpace(subject)
	if subject != "" && strings.TrimSpace(p.Owner) == subject {
		return nil
	}
	role, err := st.GetProjectMemberRole(ctx, p.ID, subject)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: not a member of project %q", ErrForbidden, p.ID)
		}
		return err
	}
	if !projectRoleCanWrite(role) {
		if strings.TrimSpace(resource) == "" {
			resource = "resource"
		}
		return fmt.Errorf("%w: project role %q has read-only access to %s", ErrForbidden, role, resource)
	}
	return nil
}

// requireProjectWriteRoleByID 校验调用方对指定项目 ID 的写权限（用于按项目名/ID 创建资源的路径）。
func requireProjectWriteRoleByID(ctx context.Context, st store.Store, projectID, resource string) error {
	p, err := st.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	return requireProjectWriteAccess(ctx, st, p, resource)
}

// accessibleProjectNames 返回当前用户作为 owner 或项目成员可访问的全部项目名（分页拉全量）。
func accessibleProjectNames(ctx context.Context, st store.ProjectStore) ([]string, error) {
	subject, _, ok := actorIdentity(ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if st == nil {
		return nil, nil
	}
	const pageSize = 200
	var names []string
	for offset := 0; offset < 1000000; offset += pageSize {
		projects, err := st.ListProjectsForUser(ctx, subject, pageSize, offset)
		if err != nil {
			return nil, err
		}
		for _, p := range projects {
			names = append(names, p.Name)
		}
		if len(projects) < pageSize {
			break
		}
	}
	return names, nil
}

// ---- S-02/S-03/S-04/S-05：资源级归属与项目域授权（P0 止血；统一 PDP 属 P1 S-08）----

// accessFilterSubject 返回用于列表 SQL 过滤的主体：
// 第三个返回值 authenticated=false 表示无 claims，调用方必须返回 ErrUnauthorized（默认拒绝）；
// admin / 显式内部服务主体返回 restricted=false（不限制）；普通用户按 subject 过滤。
func accessFilterSubject(ctx context.Context) (subject string, restricted bool, authenticated bool) {
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return "", false, false
	}
	if admin || auth.IsInternal(ctx) || strings.TrimSpace(subject) == "" {
		return "", false, true
	}
	return strings.TrimSpace(subject), true, true
}

// ownershipActor 确定新创建资源的 created_by：
// 已认证请求强制使用 JWT subject（忽略请求体自报身份）；内部无 claims 调用回退 fallback（如 experimenter），
// 最终兜底 "system"。保证每条新资源都有明确归属，历史空归属数据仅管理员/系统可见。
func ownershipActor(ctx context.Context, fallback string) string {
	if subject, _, ok := actorIdentity(ctx); ok && strings.TrimSpace(subject) != "" {
		return strings.TrimSpace(subject)
	}
	if fb := strings.TrimSpace(fallback); fb != "" {
		return fb
	}
	return "system"
}

// actorCanAccessResource 判断调用方能否访问归属 owner、可挂载 projectID 的资源：
//   - admin / 显式内部服务主体：放行；无 claims 默认拒绝（返回 ErrUnauthorized）；
//   - 资源创建者（owner == subject）：放行；
//   - 绑定到项目的资源：项目 owner 或 project_members 成员放行；
//   - 空归属历史数据（owner="" 且 projectID=""）：非 admin 拒绝（默认拒绝，避免历史数据越权泄露）。
func actorCanAccessResource(ctx context.Context, st store.Store, owner, projectID string) (bool, error) {
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return false, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if admin || auth.IsInternal(ctx) {
		return true, nil
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return false, nil
	}
	if strings.TrimSpace(owner) == subject {
		return true, nil
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" || st == nil {
		return false, nil
	}
	if p, err := st.GetProject(ctx, projectID); err == nil && p != nil && p.Owner == subject {
		return true, nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	member, err := st.IsProjectMember(ctx, projectID, subject)
	if err != nil {
		return false, err
	}
	return member, nil
}

// requireResourceAccess 校验调用方对指定资源的访问权，失败返回 ErrForbidden（handler 映射 403）。
func requireResourceAccess(ctx context.Context, st store.Store, owner, projectID, resource string) error {
	allowed, err := actorCanAccessResource(ctx, st, owner, projectID)
	if err != nil {
		return err
	}
	if !allowed {
		if strings.TrimSpace(resource) == "" {
			resource = "resource"
		}
		return fmt.Errorf("%w: %s belongs to another user", ErrForbidden, resource)
	}
	return nil
}

// requireResourceWrite 在访问权基础上进一步要求写权限：资源创建者/项目 owner 放行，
// 通过项目成员身份访问的调用方需角色为 admin 或 developer（viewer 只读拒绝）。
func requireResourceWrite(ctx context.Context, st store.Store, owner, projectID, resource string) error {
	if err := requireResourceAccess(ctx, st, owner, projectID, resource); err != nil {
		return err
	}
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if admin || auth.IsInternal(ctx) {
		return nil
	}
	if strings.TrimSpace(owner) == strings.TrimSpace(subject) || st == nil {
		return nil
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil
	}
	p, err := st.GetProject(ctx, projectID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	return requireProjectWriteAccess(ctx, st, p, resource)
}

// requireProjectScope 校验创建/关联资源时请求体指定的 projectId：
//   - 空 projectId 允许（未绑定项目，仅创建者/管理员可见）；
//   - 非空 projectId 且无 claims 默认拒绝（ErrUnauthorized）；
//   - 调用方必须是项目 owner、项目成员或 admin/显式内部主体；项目不存在返回参数错误（避免跨租户探测）。
func requireProjectScope(ctx context.Context, st store.Store, projectID string) error {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" || st == nil {
		return nil
	}
	subject, admin, ok := actorIdentity(ctx)
	if !ok {
		return fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	p, err := st.GetProject(ctx, projectID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: project %q not found", ErrInvalidArgument, projectID)
		}
		return err
	}
	if admin || strings.TrimSpace(p.Owner) == strings.TrimSpace(subject) {
		return nil
	}
	member, err := st.IsProjectMember(ctx, projectID, subject)
	if err != nil {
		return err
	}
	if !member {
		return fmt.Errorf("%w: project %q belongs to another user", ErrForbidden, projectID)
	}
	return requireProjectWriteAccess(ctx, st, p, "project "+projectID)
}
