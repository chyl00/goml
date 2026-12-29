package logic

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"base/internal/k8s"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// ErrConflict 资源冲突（如项目 namespace/name 已被占用，handler 映射 409）
var ErrConflict = errors.New("conflict")

// 命名空间合法性：DNS-1123 label，且禁止系统保留命名空间（审计 P0-3）
var projectNamespacePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

var reservedNamespaces = map[string]bool{
	"default":         true,
	"kube-system":     true,
	"kube-public":     true,
	"kube-node-lease": true,
}

// validateProjectNamespace 校验项目命名空间：非空、合法 DNS-1123、非系统保留名。
func validateProjectNamespace(ns string) error {
	if ns == "" {
		return fmt.Errorf("namespace is required")
	}
	if reservedNamespaces[ns] {
		return fmt.Errorf("namespace %q is reserved and cannot be used by a project", ns)
	}
	if !projectNamespacePattern.MatchString(ns) {
		return fmt.Errorf("namespace %q must be a valid DNS-1123 label (lowercase alphanumeric or '-', max 63 chars)", ns)
	}
	return nil
}

// canAccessProject 校验调用方是否可访问指定项目（多租户隔离，审计 P1-9）。
// admin / 项目 owner / project_members 成员可访问；其他用户拒绝。
func (l *ProjectLogic) canAccessProject(p *model.Project) error {
	subject, admin, ok := actorIdentity(l.ctx)
	if !ok {
		return fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if admin {
		return nil
	}
	subject = strings.TrimSpace(subject)
	if p.Owner == subject {
		return nil
	}
	if subject != "" {
		member, err := l.svcCtx.Store.IsProjectMember(l.ctx, p.ID, subject)
		if err != nil {
			return err
		}
		if member {
			return nil
		}
	}
	return fmt.Errorf("%w: project %q belongs to another user", ErrForbidden, p.ID)
}

// canManageProject 项目成员/配置变更允许 admin、项目 owner 或项目内 admin 角色成员。
func (l *ProjectLogic) canManageProject(p *model.Project) error {
	if isAdminRequest(l.ctx) {
		return nil
	}
	subject, _, ok := actorIdentity(l.ctx)
	subject = strings.TrimSpace(subject)
	if ok && subject != "" && strings.TrimSpace(p.Owner) == subject {
		return nil
	}
	if ok && subject != "" {
		member, err := l.svcCtx.Store.IsProjectMember(l.ctx, p.ID, subject)
		if err != nil {
			return err
		}
		if member {
			role, err := l.svcCtx.Store.GetProjectMemberRole(l.ctx, p.ID, subject)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if role == "admin" {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: only project owner, project admin or global admin can manage members", ErrForbidden)
}

var validProjectMemberRoles = map[string]bool{"admin": true, "developer": true, "viewer": true}

// ProjectLogic 多租户命名空间隔离业务逻辑
type ProjectLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewProjectLogic 创建 ProjectLogic
func NewProjectLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ProjectLogic {
	return &ProjectLogic{ctx: ctx, svcCtx: svcCtx}
}

// namespaceError 将 K8s 归属冲突映射为业务 409，其余基础设施错误原样返回。
func namespaceError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, k8s.ErrNamespaceNotOwned) {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return err
}

// Create 创建项目：校验 namespace 唯一/归属后，先确保 K8s namespace 归属与配额，再落 PG。
// K8s 创建失败或 namespace 被他人占用时直接失败，不再“PG 创建成功但 K8s 静默失败”。
func (l *ProjectLogic) Create(req types.CreateProjectReq) (*model.Project, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	// namespace 默认用 name
	ns := strings.TrimSpace(req.Namespace)
	if ns == "" {
		ns = name
	}
	if err := validateProjectNamespace(ns); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	if strings.TrimSpace(req.ID) == "" {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	p := &model.Project{
		ID:          req.ID,
		Name:        name,
		Namespace:   ns,
		Owner:       strings.TrimSpace(req.Owner),
		TokenBudget: req.TokenBudget,
		TPMLimit:    req.TPMLimit,
		CPURequest:  req.CPURequest,
		GPURequest:  req.GPURequest,
		Enabled:     req.Enabled,
	}
	// 归属绑定：非 admin 只能把项目创建到自己名下（防止伪造 owner 越权，审计 P1-9）
	if subject, admin, ok := actorIdentity(l.ctx); ok {
		if !admin {
			p.Owner = subject
		} else if p.Owner == "" {
			p.Owner = subject
		}
	}
	if p.Owner == "" {
		return nil, fmt.Errorf("%w: owner is required", ErrInvalidArgument)
	}
	// 幂等/冲突检查：同 ID 重试须归属与 namespace 均一致；同 namespace/name 不得被其它项目占用
	if existing, err := l.svcCtx.Store.GetProject(l.ctx, p.ID); err == nil {
		if existing.Namespace != ns {
			return nil, fmt.Errorf("%w: project %q already exists with namespace %q", ErrConflict, p.ID, existing.Namespace)
		}
		if !actorCanAccessOwner(l.ctx, existing.Owner) {
			return nil, fmt.Errorf("%w: project %q belongs to another user", ErrForbidden, p.ID)
		}
		if l.svcCtx.K8s != nil {
			if _, err := l.svcCtx.K8s.EnsureNamespace(l.ctx, ns, p.ID, existing.CPURequest, existing.GPURequest); err != nil {
				return nil, namespaceError(err)
			}
		}
		return existing, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if existing, err := l.svcCtx.Store.GetProjectByNamespace(l.ctx, ns); err == nil && existing.ID != p.ID {
		return nil, fmt.Errorf("%w: namespace %q is already used by project %q", ErrConflict, ns, existing.ID)
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if existing, err := l.svcCtx.Store.GetProjectByName(l.ctx, name); err == nil && existing.ID != p.ID {
		return nil, fmt.Errorf("%w: project name %q is already used by project %q", ErrConflict, name, existing.ID)
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	// 先确保 K8s namespace 归属与配额：被他人占用/非本平台托管时直接拒绝，不落 PG
	createdNS := false
	if l.svcCtx.K8s != nil {
		created, err := l.svcCtx.K8s.EnsureNamespace(l.ctx, ns, p.ID, p.CPURequest, p.GPURequest)
		if err != nil {
			return nil, namespaceError(err)
		}
		createdNS = created
	}
	if err := l.svcCtx.Store.CreateProject(l.ctx, p); err != nil {
		// 落库失败时仅回滚本次新建的 namespace，避免误删既有/归属不明的 namespace
		if l.svcCtx.K8s != nil && createdNS {
			_ = l.svcCtx.K8s.DeleteNamespace(l.ctx, ns, p.ID)
		}
		// 并发下唯一约束冲突：转换为 409
		if existing, e2 := l.svcCtx.Store.GetProjectByNamespace(l.ctx, ns); e2 == nil && existing.ID != p.ID {
			return nil, fmt.Errorf("%w: namespace %q is already used by project %q", ErrConflict, ns, existing.ID)
		}
		return nil, err
	}
	return p, nil
}

// Get 按 id 查项目（非 admin 只能查自己的项目）
func (l *ProjectLogic) Get(id string) (*model.Project, error) {
	p, err := l.svcCtx.Store.GetProject(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := l.canAccessProject(p); err != nil {
		return nil, err
	}
	return p, nil
}

// List 分页查询项目列表（非 admin 返回 owner 或项目成员可访问的项目）
func (l *ProjectLogic) List(limit, offset int) ([]*model.Project, error) {
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin {
		return l.svcCtx.Store.ListProjectsForUser(l.ctx, subject, limit, offset)
	}
	return l.svcCtx.Store.ListProjects(l.ctx, limit, offset)
}

// Update 更新项目（配额/启用状态等）；K8s 配额更新失败时返回错误，不再静默吞掉。
func (l *ProjectLogic) Update(req types.UpdateProjectReq) (*model.Project, error) {
	p, err := l.svcCtx.Store.GetProject(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if err := l.canManageProject(p); err != nil {
		return nil, err
	}
	if req.Name != "" {
		p.Name = req.Name
	}
	// namespace 创建后不可变：允许修改会绕过 Create 的保留名/合法性校验
	if req.Namespace != "" && req.Namespace != p.Namespace {
		return nil, fmt.Errorf("%w: namespace is immutable", ErrInvalidArgument)
	}
	if req.Owner != "" && req.Owner != p.Owner {
		if !isAdminRequest(l.ctx) {
			return nil, fmt.Errorf("%w: only admin can change project owner", ErrForbidden)
		}
		p.Owner = req.Owner
	}
	// 部分更新：未传（0 值）的配额字段保持原值，避免把预算静默清零
	if req.TokenBudget != 0 {
		p.TokenBudget = req.TokenBudget
	}
	if req.TPMLimit != 0 {
		p.TPMLimit = req.TPMLimit
	}
	if req.CPURequest != 0 {
		p.CPURequest = req.CPURequest
	}
	if req.GPURequest != 0 {
		p.GPURequest = req.GPURequest
	}
	// 先校验/更新 K8s 归属与配额，失败则不改 PG（避免 DB/K8s 漂移）
	if l.svcCtx.K8s != nil {
		if _, err := l.svcCtx.K8s.EnsureNamespace(l.ctx, p.Namespace, p.ID, p.CPURequest, p.GPURequest); err != nil {
			return nil, namespaceError(err)
		}
	}
	if err := l.svcCtx.Store.UpdateProject(l.ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

// ListMembers 列出项目成员（项目 owner/admin/成员可读）。
func (l *ProjectLogic) ListMembers(projectID string) ([]*model.ProjectMember, error) {
	p, err := l.svcCtx.Store.GetProject(l.ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err := l.canAccessProject(p); err != nil {
		return nil, err
	}
	members, err := l.svcCtx.Store.ListProjectMembers(l.ctx, projectID)
	if err != nil {
		return nil, err
	}
	if members == nil {
		members = []*model.ProjectMember{}
	}
	return members, nil
}

// AddMember 新增/更新项目成员（admin 或项目 owner；角色 admin/developer/viewer）。
func (l *ProjectLogic) AddMember(projectID, username, role string) (*model.ProjectMember, error) {
	p, err := l.svcCtx.Store.GetProject(l.ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err := l.canManageProject(p); err != nil {
		return nil, err
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, fmt.Errorf("%w: username is required", ErrInvalidArgument)
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = "developer"
	}
	if !validProjectMemberRoles[role] {
		return nil, fmt.Errorf("%w: role must be one of admin/developer/viewer", ErrInvalidArgument)
	}
	if err := l.svcCtx.Store.AddProjectMember(l.ctx, projectID, username, role); err != nil {
		return nil, err
	}
	return &model.ProjectMember{ProjectID: projectID, Username: username, Role: role}, nil
}

// RemoveMember 移除项目成员（admin 或项目 owner；项目 owner 不可被移除）。
func (l *ProjectLogic) RemoveMember(projectID, username string) error {
	p, err := l.svcCtx.Store.GetProject(l.ctx, projectID)
	if err != nil {
		return err
	}
	if err := l.canManageProject(p); err != nil {
		return err
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return fmt.Errorf("%w: username is required", ErrInvalidArgument)
	}
	if username == strings.TrimSpace(p.Owner) {
		return fmt.Errorf("%w: project owner cannot be removed from members", ErrInvalidArgument)
	}
	return l.svcCtx.Store.RemoveProjectMember(l.ctx, projectID, username)
}

// Delete 删除项目（先校验并清理归属当前项目的 K8s namespace，再逻辑删除 PG）。
// K8s 归属冲突或删除失败时返回错误且不标记 PG 删除，避免“DB 已删、集群资源残留/误删他人 namespace”。
func (l *ProjectLogic) Delete(id string) error {
	p, err := l.svcCtx.Store.GetProject(l.ctx, id)
	if err != nil {
		return err
	}
	if err := l.canManageProject(p); err != nil {
		return err
	}
	// 删除前再次校验命名空间：历史脏数据（如空值/系统保留名）绝不触发 K8s 删除
	if err := validateProjectNamespace(p.Namespace); err != nil {
		return fmt.Errorf("%w: refuse to delete namespace: %v", ErrInvalidArgument, err)
	}
	if l.svcCtx.K8s != nil {
		// 先走 EnsureNamespace 校验归属（兼容历史平台 namespace 补打 project-id 标签），再严格按 project-id 删除
		if _, err := l.svcCtx.K8s.EnsureNamespace(l.ctx, p.Namespace, p.ID, p.CPURequest, p.GPURequest); err != nil {
			return namespaceError(err)
		}
		if err := l.svcCtx.K8s.DeleteNamespace(l.ctx, p.Namespace, p.ID); err != nil {
			return namespaceError(err)
		}
	}
	return l.svcCtx.Store.DeleteProject(l.ctx, id)
}
