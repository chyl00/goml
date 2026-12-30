package types // types 层：纯结构体 + tag，不含任何业务逻辑

// ---- 注册 ----

// RegisterReq POST /api/v1/auth/register —— 用户注册请求
type RegisterReq struct {
	Username string `json:"username,optional"` // 必填：用户名（4-20 位字母数字下划线，不允许纯数字）
	Password string `json:"password,optional"` // 必填：密码（6-30 位）
	Email    string `json:"email,optional"`    // 可选：邮箱（唯一）
	Phone    string `json:"phone,optional"`    // 可选：手机号（唯一）
	Age      *int   `json:"age,optional"`      // 可选：年龄 0-150
	Gender   string `json:"gender,optional"`   // 可选：male/female/other/unknown，默认 unknown
	Status   string `json:"status,optional"`   // 可选：active/disabled，自助注册固定 active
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
	Username string `json:"username,optional"` // 必填：用户名（4-20 位字母数字下划线）
}

// ForgotResp 找回发起响应：dev 模式直接回传 token（本地演示降级路径）
type ForgotResp struct {
	Token string `json:"token,omitempty"` // 仅 dev 模式返回；邮件模式为空（重置链接通过 SMTP 发送）
}

// ResetReq POST /api/v1/auth/reset-password —— 凭令牌重置密码
type ResetReq struct {
	Token    string `json:"token,optional"`    // 必填：找回令牌
	Password string `json:"password,optional"` // 必填：新密码（6-30 位）
}

// ---- 用户管理（admin）----

// UserRowResp 用户列表行（不含密码哈希）
type UserRowResp struct {
	ID        int64    `json:"id"`
	Username  string   `json:"username"`
	Roles     []string `json:"roles"`
	Email     string   `json:"email"`
	Phone     string   `json:"phone"`
	Age       *int     `json:"age"`    // 可为 null
	Gender    string   `json:"gender"` // male/female/other/unknown
	Status    string   `json:"status"` // active/disabled
	CreatedAt string   `json:"createdAt"`
}

// UserListReq GET /api/v1/users 查询参数（limit/offset 统一由全局验证器校验）
type UserListReq struct {
	Limit  int `form:"limit,optional" json:"limit,optional"`
	Offset int `form:"offset,optional" json:"offset,optional"`
}

// UserListResp 用户分页列表
type UserListResp struct {
	Items []UserRowResp `json:"items"`
	Total int           `json:"total"`
}

// CreateUserReq 管理员创建用户
type CreateUserReq struct {
	Username string   `json:"username,optional"` // 必填：4-20 位字母数字下划线，不允许纯数字
	Password string   `json:"password,optional"` // 必填：6-30 位
	Roles    []string `json:"roles,optional"`    // 可选：默认 ["viewer"]
	Email    string   `json:"email,optional"`    // 可选：邮箱（唯一）
	Phone    string   `json:"phone,optional"`    // 可选：手机号（唯一）
	Age      *int     `json:"age,optional"`      // 可选：0-150
	Gender   string   `json:"gender,optional"`   // 可选：male/female/other/unknown，默认 unknown
	Status   string   `json:"status,optional"`   // 可选：active/disabled，默认 active
}

// UpdateUserReq PUT /api/v1/users/:id —— 管理员更新用户资料/状态（path + body）
type UpdateUserReq struct {
	ID     string  `path:"id"`              // path tag：用户 ID
	Email  *string `json:"email,optional"`  // 可选：邮箱（唯一；空串表示清空）
	Phone  *string `json:"phone,optional"`  // 可选：手机号（唯一；空串表示清空）
	Age    *int    `json:"age,optional"`    // 可选：0-150（null/省略表示不修改）
	Gender *string `json:"gender,optional"` // 可选：male/female/other/unknown
	Status *string `json:"status,optional"` // 可选：active/disabled
}

// UpdateRolesReq PUT /api/v1/users/:id/roles —— 更新用户角色（body + path 合并绑定）
type UpdateRolesReq struct {
	ID    string   `path:"id"`             // path tag：从 URL 路径提取
	Roles []string `json:"roles,optional"` // 必填：角色名列表（非空由全局验证器校验）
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
