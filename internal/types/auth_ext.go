package types // types 层：纯结构体 + tag，不含任何业务逻辑

// ---- 注册 ----

// RegisterReq POST /api/v1/auth/register —— 用户注册请求
type RegisterReq struct {
	Username string `json:"username"`       // 必填：用户名（3-32 位，字母数字下划线）
	Password string `json:"password"`       // 必填：密码（>=8 位）
	Email    string `json:"email,optional"` // 可选：邮箱
}

// RegisterResp 注册响应：返回新用户 id
type RegisterResp struct {
	ID int64 `json:"id"`
}

// ---- 当前用户 ----

// MeResp GET /api/v1/auth/me —— 当前登录用户信息（roles 来自 JWT，permissions 为实时解析的有效权限码）
type MeResp struct {
	Username    string   `json:"username"`    // 用户名（JWT sub）
	Roles       []string `json:"roles"`       // 角色列表（JWT roles）
	Permissions []string `json:"permissions"` // 有效权限码列表（admin 返回目录全量）
}

// ---- 密码找回 ----

// ForgotReq POST /api/v1/auth/forgot-password —— 发起密码找回
type ForgotReq struct {
	Username string `json:"username"` // 必填：用户名（或注册邮箱）
}

// ForgotResp 找回发起响应：dev 模式直接回传 token（无邮件通道时的降级路径）
type ForgotResp struct {
	Token string `json:"token,omitempty"` // 仅 dev 模式返回；生产模式为空（走邮件）
}

// ResetReq POST /api/v1/auth/reset-password —— 凭令牌重置密码
type ResetReq struct {
	Token    string `json:"token"`    // 必填：找回令牌
	Password string `json:"password"` // 必填：新密码（>=8 位）
}

// ---- 用户管理（admin）----

// UserRowResp 用户列表行（不含密码哈希）
type UserRowResp struct {
	ID        int64    `json:"id"`
	Username  string   `json:"username"`
	Roles     []string `json:"roles"`
	Email     string   `json:"email"`
	CreatedAt string   `json:"createdAt"`
}

// UserListResp 用户分页列表
type UserListResp struct {
	Items []UserRowResp `json:"items"`
	Total int           `json:"total"`
}

// CreateUserReq 管理员创建用户
type CreateUserReq struct {
	Username string   `json:"username"`       // 必填
	Password string   `json:"password"`       // 必填（>=8 位）
	Roles    []string `json:"roles,optional"` // 可选：默认 ["viewer"]
	Email    string   `json:"email,optional"` // 可选
}

// UpdateRolesReq PUT /api/v1/users/:id/roles —— 更新用户角色（body + path 合并绑定）
type UpdateRolesReq struct {
	ID    string   `path:"id"`    // path tag：从 URL 路径提取
	Roles []string `json:"roles"` // 必填：角色名列表
}

// RoleRowResp 角色注册表行（含内置标记与已分配权限码）
type RoleRowResp struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
}

// PermissionDef 权限目录项（角色权限分配页的分组数据源）
type PermissionDef struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Group       string `json:"group"`
	Description string `json:"description,omitempty"`
}

// CreateRoleReq POST /api/v1/roles —— 创建自定义角色
type CreateRoleReq struct {
	Name        string   `json:"name"`                 // 必填：2-32 位小写字母/数字/下划线/连字符
	Description string   `json:"description,optional"` // 可选：角色说明
	Permissions []string `json:"permissions,optional"` // 可选：权限码列表
}

// UpdateRoleReq PUT /api/v1/roles/:name —— 更新角色说明与权限（admin 权限锁定为全量）
type UpdateRoleReq struct {
	Name        string   `path:"name"`                 // 路径参数：角色名
	Description string   `json:"description,optional"` // 角色说明
	Permissions []string `json:"permissions,optional"` // 权限码列表（全量覆盖）
}
