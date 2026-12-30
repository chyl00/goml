package logic

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"

	"base/internal/auth"
	"base/internal/config"
	"base/internal/store"
	"base/internal/svc"
)

type p0RBACStore struct {
	store.UserStore
	users  map[int64]*store.UserRow
	nextID int64
	roles  map[string]store.RoleRow
}

func newP0RBACStore() *p0RBACStore {
	f := &p0RBACStore{
		users:  map[int64]*store.UserRow{},
		nextID: 10,
		roles: map[string]store.RoleRow{
			"admin":    {Name: "admin", Builtin: true, Permissions: []string{"users:write", "roles:write", "tasks:view"}},
			"submit":   {Name: "submit", Builtin: true, Permissions: []string{"tasks:write"}},
			"viewer":   {Name: "viewer", Builtin: true, Permissions: []string{"tasks:view"}},
			"user-mgr": {Name: "user-mgr", Builtin: false, Permissions: []string{"users:view", "users:write"}},
			"role-mgr": {Name: "role-mgr", Builtin: false, Permissions: []string{"roles:view", "roles:write"}},
			"auditor":  {Name: "auditor", Builtin: false, Permissions: []string{"audit:view"}},
		},
	}
	f.users[1] = &store.UserRow{ID: 1, Username: "root", Roles: []string{"admin"}}
	f.users[2] = &store.UserRow{ID: 2, Username: "alice", Roles: []string{"user-mgr"}}
	f.users[3] = &store.UserRow{ID: 3, Username: "bob", Roles: []string{"role-mgr"}}
	f.users[4] = &store.UserRow{ID: 4, Username: "carol", Roles: []string{"viewer"}}
	return f
}

func (f *p0RBACStore) ListRoles(context.Context) ([]store.RoleRow, error) {
	names := make([]string, 0, len(f.roles))
	for name := range f.roles {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]store.RoleRow, 0, len(names))
	for _, name := range names {
		row := f.roles[name]
		row.Permissions = append([]string(nil), row.Permissions...)
		out = append(out, row)
	}
	return out, nil
}

func (f *p0RBACStore) GetRolePermissions(_ context.Context, roles []string) ([]string, error) {
	set := map[string]bool{}
	for _, r := range roles {
		if row, ok := f.roles[r]; ok {
			for _, p := range row.Permissions {
				set[p] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

func (f *p0RBACStore) CreateUser(_ context.Context, username, _ string, roles []string, email string) (int64, error) {
	return f.CreateUserWithProfile(context.Background(), store.CreateUserInput{
		Username: username, Roles: roles, Email: email, Gender: "unknown", Status: "active",
	})
}

func (f *p0RBACStore) CreateUserWithProfile(_ context.Context, in store.CreateUserInput) (int64, error) {
	for _, u := range f.users {
		if u.Username == in.Username {
			return 0, store.ErrUserExists
		}
		if in.Email != "" && u.Email == in.Email {
			return 0, store.ErrEmailExists
		}
		if in.Phone != "" && u.Phone == in.Phone {
			return 0, store.ErrPhoneExists
		}
	}
	f.nextID++
	id := f.nextID
	f.users[id] = &store.UserRow{
		ID: id, Username: in.Username, Roles: append([]string(nil), in.Roles...), Email: in.Email,
		Phone: in.Phone, Age: in.Age, Gender: in.Gender, Status: in.Status,
	}
	return id, nil
}

func (f *p0RBACStore) GetUserByEmail(_ context.Context, email string) (*store.UserRow, error) {
	for _, u := range f.users {
		if u.Email != "" && u.Email == email {
			cp := *u
			return &cp, nil
		}
	}
	return nil, store.ErrUserNotFound
}

func (f *p0RBACStore) GetUserByPhone(_ context.Context, phone string) (*store.UserRow, error) {
	for _, u := range f.users {
		if u.Phone != "" && u.Phone == phone {
			cp := *u
			return &cp, nil
		}
	}
	return nil, store.ErrUserNotFound
}

func (f *p0RBACStore) UpdateUserProfile(_ context.Context, id int64, in store.UpdateUserProfileInput) error {
	u, ok := f.users[id]
	if !ok {
		return store.ErrUserNotFound
	}
	for _, other := range f.users {
		if other.ID == id {
			continue
		}
		if in.Email != nil && *in.Email != "" && other.Email == *in.Email {
			return store.ErrEmailExists
		}
		if in.Phone != nil && *in.Phone != "" && other.Phone == *in.Phone {
			return store.ErrPhoneExists
		}
	}
	if in.Email != nil {
		u.Email = *in.Email
	}
	if in.Phone != nil {
		u.Phone = *in.Phone
	}
	if in.Age != nil {
		v := *in.Age
		u.Age = &v
	}
	if in.Gender != nil {
		u.Gender = *in.Gender
	}
	if in.Status != nil {
		u.Status = *in.Status
	}
	return nil
}

func (f *p0RBACStore) GetUserByID(_ context.Context, id int64) (*store.UserRow, error) {
	u, ok := f.users[id]
	if !ok {
		return nil, store.ErrUserNotFound
	}
	cp := *u
	cp.Roles = append([]string(nil), u.Roles...)
	return &cp, nil
}

func (f *p0RBACStore) GetUserByUsername(_ context.Context, username string) (*store.UserRow, error) {
	for _, u := range f.users {
		if u.Username == username {
			cp := *u
			cp.Roles = append([]string(nil), u.Roles...)
			return &cp, nil
		}
	}
	return nil, store.ErrUserNotFound
}

func (f *p0RBACStore) UpdateUserRoles(_ context.Context, id int64, roles []string) error {
	u, ok := f.users[id]
	if !ok {
		return store.ErrUserNotFound
	}
	u.Roles = append([]string(nil), roles...)
	return nil
}

func (f *p0RBACStore) DeleteUser(_ context.Context, id int64) error {
	if _, ok := f.users[id]; !ok {
		return store.ErrUserNotFound
	}
	delete(f.users, id)
	return nil
}

func (f *p0RBACStore) ListUsers(_ context.Context, limit, offset int) ([]store.UserRow, error) {
	if limit <= 0 {
		limit = 50
	}
	ids := make([]int64, 0, len(f.users))
	for id := range f.users {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if offset >= len(ids) {
		return nil, nil
	}
	end := offset + limit
	if end > len(ids) {
		end = len(ids)
	}
	out := make([]store.UserRow, 0, end-offset)
	for _, id := range ids[offset:end] {
		u := *f.users[id]
		u.Roles = append([]string(nil), u.Roles...)
		out = append(out, u)
	}
	return out, nil
}

func (f *p0RBACStore) CountUsers(context.Context) (int, error) { return len(f.users), nil }

func (f *p0RBACStore) CreateRole(_ context.Context, name, description string, permissions []string) error {
	if _, ok := f.roles[name]; ok {
		return store.ErrRoleExists
	}
	f.roles[name] = store.RoleRow{Name: name, Description: description, Permissions: append([]string(nil), permissions...)}
	return nil
}

func (f *p0RBACStore) UpdateRole(_ context.Context, name, description string, permissions []string, replacePermissions bool) error {
	row, ok := f.roles[name]
	if !ok {
		return store.ErrRoleNotFound
	}
	row.Description = description
	if replacePermissions {
		row.Permissions = append([]string(nil), permissions...)
	}
	f.roles[name] = row
	return nil
}

func p0RolesCtx(subject string, roles ...string) context.Context {
	return auth.WithClaims(context.Background(), &auth.Claims{Subject: subject, Roles: roles})
}

func newP0UserSvc(st store.UserStore) *svc.ServiceContext {
	return &svc.ServiceContext{UserStore: st, Config: config.Config{}}
}

// TestP0RBCAPreventsUsersWriteAdminEscalation 回归：
// 仅持 users:write 的非 admin 不能创建 admin、不能把自己/他人设为 admin、
// 不能修改 admin 账号角色，也不能把超出自身权限的自定义角色授予用户。
func TestP0RBCAPreventsUsersWriteAdminEscalation(t *testing.T) {
	st := newP0RBACStore()
	svcCtx := newP0UserSvc(st)
	l := NewUserLogic(p0RolesCtx("alice", "user-mgr"), svcCtx)

	if _, err := l.CreateUser("newadmin", "password123", "", []string{"admin"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("users:write CreateUser(admin) want ErrForbidden, got %v", err)
	}
	if err := l.UpdateUserRoles("2", []string{"admin"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("users:write self-escalate to admin want ErrForbidden, got %v", err)
	}
	if err := l.UpdateUserRoles("1", []string{"viewer"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-admin modifying admin user want ErrForbidden, got %v", err)
	}
	if err := l.DeleteUser("1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-admin deleting admin user want ErrForbidden, got %v", err)
	}
	// 标准内置只读/提交角色仍可分配
	if _, err := l.CreateUser("newviewer", "password123", "", []string{"viewer"}); err != nil {
		t.Fatalf("non-admin assigning builtin viewer should pass, got %v", err)
	}
	// 自定义角色权限超出操作者权限 -> 拒绝越权委派
	if _, err := l.CreateUser("newauditor", "password123", "", []string{"auditor"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("granting custom role with unheld permission want ErrForbidden, got %v", err)
	}

	// admin 正常创建 admin、修改角色仍可用；最后一个 admin 不得移除
	admin := NewUserLogic(p0RolesCtx("root", "admin"), svcCtx)
	if err := admin.UpdateUserRoles("1", []string{"viewer"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("removing last admin want ErrConflict, got %v", err)
	}
	id, err := admin.CreateUser("root2", "password123", "", []string{"admin"})
	if err != nil {
		t.Fatalf("admin CreateUser(admin) should pass, got %v", err)
	}
	if err := admin.UpdateUserRoles(fmt.Sprintf("%d", id), []string{"viewer"}); err != nil {
		t.Fatalf("admin demote second admin should pass, got %v", err)
	}
	if err := admin.UpdateUserRoles("1", []string{"admin"}); err != nil {
		t.Fatalf("admin keep self admin should pass, got %v", err)
	}
}

// TestP0RBACPreventsRolesWritePermissionEscalation 回归：
// 仅持 roles:write 的非 admin 不能创建/更新包含自身未持有权限的角色，不能改 admin 角色；
// admin 仍可正常管理角色。
func TestP0RBACPreventsRolesWritePermissionEscalation(t *testing.T) {
	st := newP0RBACStore()
	svcCtx := newP0UserSvc(st)
	bob := NewUserLogic(p0RolesCtx("bob", "role-mgr"), svcCtx)

	if err := bob.CreateRole("elevated", "", []string{"users:write"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("roles:write creating role with users:write want ErrForbidden, got %v", err)
	}
	if err := bob.CreateRole("auditor2", "", []string{"audit:view"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("roles:write creating role with unheld audit:view want ErrForbidden, got %v", err)
	}
	if err := bob.CreateRole("assistant", "", []string{"roles:view"}); err != nil {
		t.Fatalf("roles:write creating role from held permissions should pass, got %v", err)
	}
	if err := bob.UpdateRole("viewer", "", []string{"users:write"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("roles:write escalating builtin viewer permissions want ErrForbidden, got %v", err)
	}
	if err := bob.UpdateRole("admin", "hijack", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-admin updating admin role want ErrForbidden, got %v", err)
	}

	admin := NewUserLogic(p0RolesCtx("root", "admin"), svcCtx)
	if err := admin.CreateRole("highrisk", "", []string{"users:write"}); err != nil {
		t.Fatalf("admin creating high-risk role should pass, got %v", err)
	}
	if err := admin.UpdateRole("admin", "root role", nil); err != nil {
		t.Fatalf("admin updating admin description should pass, got %v", err)
	}
	if err := admin.UpdateRole("viewer", "read only", []string{"tasks:view"}); err != nil {
		t.Fatalf("admin updating role permissions should pass, got %v", err)
	}
}
