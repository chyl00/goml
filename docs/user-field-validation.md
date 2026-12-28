# 用户字段统一校验改造说明

## 1. 校验规则（前后端同口径）

| 字段 | 必填 | 规则 | 默认值 |
|---|---|---|---|
| username 用户名 | 是（登录/注册/创建） | 新注册/创建/修改：4-20 位字母、数字、下划线，不允许纯数字；登录/找回兼容历史存量用户名（1-20 位，规则同上）；全局唯一 | 无 |
| password 密码 | 是（登录/注册/创建/重置） | 6-30 位；禁止日志打印与错误回显 | 无 |
| phone 手机号 | 否 | 11 位大陆手机号 `^1[3-9][0-9]{9}$`；非空时全局唯一 | 空 |
| email 邮箱 | 否 | 标准邮箱格式，最长 254，统一转小写；非空时全局唯一 | 空 |
| age 年龄 | 否 | 整数 0-150（0 合法） | 空 |
| gender 性别 | 否 | `male / female / other / unknown` | `unknown` |
| status 用户状态 | 否 | `active / disabled`；自助注册强制 `active`，禁用用户不可登录且旧 token 失效 | `active` |
| limit / offset | 否（GET /users） | limit 0-200（0 使用默认 50）；offset >= 0 | 0 / 0 |

统一响应格式：

```json
{"code":400,"msg":"错误信息","data":null}
```

成功响应仍为 `{"code":0,"data":...}`；旧版前端解析兼容 `message` 字段。

## 2. 后端方案（Go 1.26 + go-zero）

- 解析：统一使用 go-zero 原生 `httpx.Parse`（路径参数、查询参数、JSON 请求体）。
- 全局验证器：通过 `httpx.SetValidator(validation.RequestValidator{})` 注册，在 `internal/handler/request_validation.go` 的 `init()` 中完成。
- 集中校验：`internal/validation/user.go` 负责字段规则、规范化与统一 `validation.Error`。
- 全局异常拦截：解析/校验失败统一走 `writeRequestError` 返回 400；`recoveryMiddleware` 兜底 panic 返回 500；统一外壳在 `internal/errcode/errcode.go`。
- 唯一性业务校验：`internal/logic/userlogic.go` 在创建/更新前查询用户名、邮箱、手机号；同时 `045_user_profile_validation.sql` 建立数据库唯一索引兜底并发冲突。
- 数据访问：`internal/store/user.go` 扩展字段、唯一冲突错误映射、`CreateUserWithProfile` / `UpdateUserProfile`。
- 原有接口路径未改，新增 `PUT /api/v1/users/:id` 用于管理员编辑用户资料和状态。

核心代码示例（用户校验入口）：

```go
// internal/validation/user.go
type RequestValidator struct{}

func (RequestValidator) Validate(_ *http.Request, data any) error {
    return ValidateRequest(data)
}

func ValidateRequest(data any) error {
    switch req := data.(type) {
    case *types.LoginReq:
        return validateLogin(req)
    case *types.RegisterReq:
        username, err := ValidateUsername(req.Username)
        if err != nil {
            return err
        }
        req.Username = username
        if err := ValidatePassword(req.Password); err != nil {
            return err
        }
        email, err := ValidateOptionalEmail(req.Email)
        if err != nil {
            return err
        }
        req.Email = email
        phone, err := ValidateOptionalPhone(req.Phone)
        if err != nil {
            return err
        }
        req.Phone = phone
        if err := ValidateAge(req.Age); err != nil {
            return err
        }
        gender, err := NormalizeGender(req.Gender, true)
        if err != nil {
            return err
        }
        req.Gender = gender
        status, err := NormalizeStatus(req.Status, true)
        if err != nil {
            return err
        }
        req.Status = status
        return nil
    case *types.ForgotReq:
        username, err := ValidateUsername(req.Username)
        if err != nil {
            return err
        }
        req.Username = username
        return nil
    case *types.ResetReq:
        if strings.TrimSpace(req.Token) == "" {
            return fieldErr("token", "请输入重置令牌")
        }
        return ValidatePassword(req.Password)
    case *types.CreateUserReq:
        username, err := ValidateUsername(req.Username)
        if err != nil {
            return err
        }
        req.Username = username
        if err := ValidatePassword(req.Password); err != nil {
            return err
        }
        // email / phone / age / gender / status 依次校验并规范化，同注册分支
        return nil
    case *types.UpdateUserReq:
        return validateUpdateUser(req)
    case *types.UserListReq:
        if req.Limit < 0 || req.Limit > UserListMax {
            return fieldErr("limit", fmt.Sprintf("limit 必须在 0-%d 之间", UserListMax))
        }
        if req.Offset < 0 {
            return fieldErr("offset", "offset 不能小于 0")
        }
        return nil
    case *types.UpdateRolesReq:
        if strings.TrimSpace(req.ID) == "" {
            return fieldErr("id", "用户 ID 不能为空")
        }
        if len(req.Roles) == 0 {
            return fieldErr("roles", "至少选择一个角色")
        }
        return nil
    default:
        return nil
    }
}
```

核心代码示例（handler 统一解析与拦截）：

```go
// internal/handler/request_validation.go
func init() {
    httpx.SetValidator(validation.RequestValidator{})
}

func parseRequest(r *http.Request, dst any) error {
    return httpx.Parse(r, dst)
}

func writeRequestError(w http.ResponseWriter, err error) {
    var ve *validation.Error
    if errors.As(err, &ve) {
        errcode.WriteError(w, errcode.ErrValidation, ve.Message)
        return
    }
    errcode.WriteError(w, errcode.ErrValidation, "请求参数格式错误")
}

func recoveryMiddleware(next http.HandlerFunc) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        defer func() {
            if rec := recover(); rec != nil {
                log.Printf("panic recovered: %s %s: %v", r.Method, r.URL.Path, rec)
                errcode.WriteError(w, errcode.ErrInternal, "服务器内部错误")
            }
        }()
        next.ServeHTTP(w, r)
    }
}
```

核心代码示例（统一响应）：

```go
// internal/types/types.go
type Envelope struct {
    Code int    `json:"code"`
    Msg  string `json:"msg,omitempty"`
    Data any    `json:"data"`
}

// internal/errcode/errcode.go
ErrValidation ErrCode = 400

func WriteError(w http.ResponseWriter, code ErrCode, msg ...string) {
    message := code.defaultMsg()
    if len(msg) > 0 && msg[0] != "" {
        message = msg[0]
    }
    httpx.WriteJson(w, code.httpStatus(), types.Envelope{Code: int(code), Msg: message, Data: nil})
}
```

核心代码示例（唯一性业务校验）：

```go
func (l *UserLogic) checkUserFieldsUnique(excludeID int64, username, email, phone string) error {
    if username != "" {
        if existing, err := l.svcCtx.UserStore.GetUserByUsername(l.ctx, username); err == nil && existing.ID != excludeID {
            return ErrUsernameTaken
        } else if err != nil && !errors.Is(err, store.ErrUserNotFound) {
            return err
        }
    }
    // email/phone 同理调用 GetUserByEmail / GetUserByPhone，并排除 excludeID
    return nil
}
```

## 3. 前端方案（Vue 3 + Ant Design Vue 4.2）

- 共享规则：`web/src/shared/utils/validation/user.ts` 导出 Ant Design Form 规则、性别/状态枚举与中文文案。
- 页面接入：登录、找回密码使用 `loginUsernameRules()`（兼容历史存量短用户名）；注册、重置密码、管理员新建用户、编辑用户资料使用 `usernameRules()` 等严格规则。
- 密码输入框统一使用 `a-input-password`，不打印密码日志，提交错误只展示服务端 `msg`。
- `web/src/shared/api/client.ts` 兼容解析后端 `msg`（同时兼容旧 `message`）。

核心代码示例（前端规则）：

```ts
// web/src/shared/utils/validation/user.ts
export const USERNAME_PATTERN = /^[A-Za-z0-9_]{4,20}$/
export const PHONE_PATTERN = /^1[3-9][0-9]{9}$/
export const EMAIL_PATTERN = /^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$/

export function usernameRules(required = true): Rule[] {
  return [{
    required,
    validator: (_rule, value) => {
      const name = String(value ?? '').trim()
      if (!name) return required ? Promise.reject(new Error('请输入用户名')) : Promise.resolve()
      if (name.length < 4 || name.length > 20) return Promise.reject(new Error('用户名长度需为 4-20 位'))
      if (!USERNAME_PATTERN.test(name)) return Promise.reject(new Error('用户名仅支持字母、数字、下划线'))
      if (/^[0-9]+$/.test(name)) return Promise.reject(new Error('用户名不能为纯数字'))
      return Promise.resolve()
    },
    trigger: 'blur',
  }]
}

export function passwordRules(required = true): Rule[] {
  return [{
    required,
    validator: (_rule, value) => {
      const password = String(value ?? '')
      if (!password) return required ? Promise.reject(new Error('请输入密码')) : Promise.resolve()
      const len = Array.from(password).length
      if (len < 6 || len > 30) return Promise.reject(new Error('密码长度需为 6-30 位'))
      return Promise.resolve()
    },
    trigger: 'blur',
  }]
}
```

## 4. 修改文件清单

后端：
- `internal/validation/user.go`（新增：统一校验规则与 go-zero 全局验证器）
- `internal/validation/user_test.go`（新增：规则单测）
- `internal/validation/...`
- `internal/handler/request_validation.go`（新增：注册全局验证器、统一解析/400 响应/panic 兜底）
- `internal/handler/user_validation_test.go`（新增：接口契约/唯一性/GET参数/密码回显测试）
- `internal/handler/errorx.go`、`errorx_test.go`
- `internal/handler/authhandler.go`、`userhandler.go`
- `internal/handler/routes.go`、`business_routes.go`
- `internal/auth/route_permissions.go`、`internal/auth/auth.go`
- `internal/errcode/errcode.go`
- `internal/logic/userlogic.go`、`internal/logic/user_validation_test.go`（新增）
- `internal/logic/security_p0_rbac_test.go`
- `internal/store/user.go`
- `internal/types/types.go`、`internal/types/auth_ext.go`
- `internal/swagger/catalog.go`、`internal/swagger/spec.go`、`docs/openapi.yaml`
- `internal/bootstrap/bootstrap_admin.go`（同步用户名/密码规则，随机密码改为 24 位）
- `migrations/045_user_profile_validation.sql`（新增：字段、CHECK 约束、唯一索引）
- `internal/ratelimit/ratelimit.go`（统一错误外壳）

前端：
- `web/src/shared/utils/validation/user.ts`（新增）
- `web/src/shared/utils/validation/user.test.ts`（新增）
- `web/src/shared/types/index.ts`
- `web/src/shared/api/client.ts`、`web/src/shared/api/client.test.ts`
- `web/src/shared/api/endpoints.ts`
- `web/src/views/auth/LoginView.vue`
- `web/src/views/auth/RegisterView.vue`
- `web/src/views/auth/ForgotPasswordView.vue`
- `web/src/views/auth/ResetPasswordView.vue`
- `web/src/views/admin/UsersView.vue`

## 5. 测试用例覆盖与执行结果

后端测试：
- `go test ./internal/validation`：用户名/密码/手机号/邮箱/年龄/性别/状态正反例、规范化、密码不泄露。
- `go test ./internal/logic -run TestCreateUserUniqueness|TestUpdateUserProfileUniquenessAndStatusGuard|TestAuthenticateRejectsDisabledUser`：用户名/邮箱/手机号唯一性、自身排除、状态枚举、禁用用户登录拒绝。
- `go test ./internal/handler -run TestUser|TestAuthHandlersValidation|TestRecovery`：
  - POST `/api/v1/users` 各类非法字段返回 HTTP 400 + `{"code":400,"msg":"...","data":null}`；
  - 创建成功规范化字段、bcrypt 哈希存储、响应不泄露密码；
  - 用户名重复返回 400“用户名已被使用”；
  - GET `/api/v1/users?limit=201`、`offset=-1` 返回 400；合法参数正确绑定到 store；
  - PUT `/api/v1/users/:id` 路径参数 + body 校验；
  - 登录/注册/找回/重置接口非法参数返回 400；
  - panic 中间件返回统一 500 JSON。
- 全量：`go test ./services/... ./cmd/... ./internal/...`、`go vet ./services/... ./cmd/... ./internal/...`、`go run ./cmd/openapi-gen -check`。

前端测试：
- `npm run type-check`、`npm test`（23 个测试文件 / 112 个用例）、`npm run build` 均通过。
- 新增前端用例覆盖：用户名/密码/手机号/邮箱/年龄/性别/状态规则与后端一致；API 客户端解析 `msg` 字段。

## 6. 迁移注意事项

1. 部署前执行迁移 `045_user_profile_validation.sql`。若历史数据存在重复邮箱（忽略大小写）或重复手机号，唯一索引会创建失败，需先清理重复数据。
2. 历史存量用户名（例如生产库中 3 位管理员用户名 `bob`）仍可通过登录/找回密码，不会被新规则锁定；新建/注册/资料修改仍强制 4-20 位，建议后续在用户管理页将历史短用户名迁移到合规值。
3. `BOOTSTRAP_ADMIN_PASSWORD` 若显式设置，长度需为 12-30 位；未设置时自动生成 24 位随机密码。
