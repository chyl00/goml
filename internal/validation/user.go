// Package validation 提供用户字段的统一校验规则。
// 后端使用 go-zero 原生 httpx.Parse + httpx.SetValidator 全局验证器钩子接入，
// 所有用户相关请求（GET 查询参数、POST/PUT 请求体、路径参数）都在此集中校验；
// 前端 web/src/shared/validation/user.ts 与本文件保持同一套值域和规则。
package validation

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"base/internal/types"
)

const (
	UsernameMinLen = 4
	UsernameMaxLen = 20
	PasswordMinLen = 6
	PasswordMaxLen = 30
	AgeMin         = 0
	AgeMax         = 150
	UserListMax    = 200

	GenderMale    = "male"
	GenderFemale  = "female"
	GenderOther   = "other"
	GenderUnknown = "unknown"

	StatusActive   = "active"
	StatusDisabled = "disabled"
)

var (
	usernamePattern         = regexp.MustCompile(`^[A-Za-z0-9_]{4,20}$`)
	existingUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,20}$`)
	digitsOnlyPattern       = regexp.MustCompile(`^[0-9]+$`)
	phonePattern            = regexp.MustCompile(`^1[3-9][0-9]{9}$`)
	emailPattern            = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)
	validGenders            = map[string]bool{GenderMale: true, GenderFemale: true, GenderOther: true, GenderUnknown: true}
	validUserStatuses       = map[string]bool{StatusActive: true, StatusDisabled: true}
)

// Error 是统一字段校验错误；Error() 只返回可展示的错误信息，不携带任何密码等敏感值。
type Error struct {
	Field   string
	Message string
}

func (e *Error) Error() string { return e.Message }

func fieldErr(field, message string) error {
	return &Error{Field: field, Message: message}
}

// RequestValidator 实现 go-zero rest/httpx.Validator 接口，作为全局验证器由 handler 包注册。
type RequestValidator struct{}

// Validate 被 httpx.Parse 在解析完 path/form/header/json 后调用。
func (RequestValidator) Validate(_ *http.Request, data any) error {
	return ValidateRequest(data)
}

// ValidateRequest 按请求契约类型分发到对应校验函数；未知类型直接放行，避免影响存量非用户接口。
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
		username, err := ValidateExistingUsername(req.Username)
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

func validateLogin(req *types.LoginReq) error {
	// 登录兼容历史存量用户名（例如 3 位管理员账号 bob）；新建/注册仍严格使用 ValidateUsername。
	username, err := ValidateExistingUsername(req.Username)
	if err != nil {
		return err
	}
	req.Username = username
	// 登录同样执行统一密码规则，但不修改/不回显密码，失败信息不包含输入内容。
	return ValidatePassword(req.Password)
}

func validateUpdateUser(req *types.UpdateUserReq) error {
	if strings.TrimSpace(req.ID) == "" {
		return fieldErr("id", "用户 ID 不能为空")
	}
	if req.Email != nil {
		email, err := ValidateOptionalEmail(*req.Email)
		if err != nil {
			return err
		}
		req.Email = &email
	}
	if req.Phone != nil {
		phone, err := ValidateOptionalPhone(*req.Phone)
		if err != nil {
			return err
		}
		req.Phone = &phone
	}
	if req.Age != nil {
		if err := ValidateAge(req.Age); err != nil {
			return err
		}
	}
	if req.Gender != nil {
		gender, err := NormalizeGender(*req.Gender, false)
		if err != nil {
			return err
		}
		req.Gender = &gender
	}
	if req.Status != nil {
		status, err := NormalizeStatus(*req.Status, false)
		if err != nil {
			return err
		}
		req.Status = &status
	}
	return nil
}

// ValidateUsername 校验并返回去除首尾空白后的用户名。
func ValidateUsername(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fieldErr("username", "请输入用户名")
	}
	if n := utf8.RuneCountInString(name); n < UsernameMinLen || n > UsernameMaxLen {
		return "", fieldErr("username", fmt.Sprintf("用户名长度需为 %d-%d 位", UsernameMinLen, UsernameMaxLen))
	}
	if !usernamePattern.MatchString(name) {
		return "", fieldErr("username", "用户名仅支持字母、数字、下划线")
	}
	if digitsOnlyPattern.MatchString(name) {
		return "", fieldErr("username", "用户名不能为纯数字")
	}
	return name, nil
}

// ValidateExistingUsername 校验存量账号用户名（登录、找回密码场景使用）：
// 兼容历史 1-3 位用户名（如已存在的管理员 bob），其余字符规则与新建账号一致；
// 用户名 4-20 位的严格规则仍由 ValidateUsername 用于注册、创建与资料更新。
func ValidateExistingUsername(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fieldErr("username", "请输入用户名")
	}
	if utf8.RuneCountInString(name) > UsernameMaxLen {
		return "", fieldErr("username", fmt.Sprintf("用户名长度不能超过 %d 位", UsernameMaxLen))
	}
	if !existingUsernamePattern.MatchString(name) {
		return "", fieldErr("username", "用户名仅支持字母、数字、下划线")
	}
	if digitsOnlyPattern.MatchString(name) {
		return "", fieldErr("username", "用户名不能为纯数字")
	}
	return name, nil
}

// ValidatePassword 校验密码长度 6-30 位；错误信息不包含密码值，调用方不得记录密码日志。
func ValidatePassword(password string) error {
	if password == "" {
		return fieldErr("password", "请输入密码")
	}
	if n := utf8.RuneCountInString(password); n < PasswordMinLen || n > PasswordMaxLen {
		return fieldErr("password", fmt.Sprintf("密码长度需为 %d-%d 位", PasswordMinLen, PasswordMaxLen))
	}
	return nil
}

// ValidateOptionalPhone 校验手机号；空串表示未填写。
func ValidateOptionalPhone(raw string) (string, error) {
	phone := strings.TrimSpace(raw)
	if phone == "" {
		return "", nil
	}
	if !phonePattern.MatchString(phone) {
		return "", fieldErr("phone", "手机号格式不正确（需为 11 位大陆手机号）")
	}
	return phone, nil
}

// ValidateOptionalEmail 校验邮箱并规范化为小写；空串表示未填写，唯一性按小写比较。
func ValidateOptionalEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", nil
	}
	if len(email) > 254 || !emailPattern.MatchString(email) {
		return "", fieldErr("email", "邮箱格式不正确")
	}
	return email, nil
}

// ValidateAge 校验年龄 0-150（nil 表示未填写）。
func ValidateAge(age *int) error {
	if age == nil {
		return nil
	}
	if *age < AgeMin || *age > AgeMax {
		return fieldErr("age", fmt.Sprintf("年龄必须在 %d-%d 之间", AgeMin, AgeMax))
	}
	return nil
}

// NormalizeGender 规范化性别枚举；allowEmpty=true 时空值转为默认 unknown，否则空值表示不修改。
func NormalizeGender(raw string, allowEmpty bool) (string, error) {
	gender := strings.ToLower(strings.TrimSpace(raw))
	if gender == "" {
		if allowEmpty {
			return GenderUnknown, nil
		}
		return "", fieldErr("gender", "性别不能为空，仅支持 male/female/other/unknown")
	}
	if !validGenders[gender] {
		return "", fieldErr("gender", "性别不合法，仅支持 male/female/other/unknown")
	}
	return gender, nil
}

// NormalizeStatus 规范化用户状态枚举；allowEmpty=true 时空值转为默认 active，否则空值表示不修改。
func NormalizeStatus(raw string, allowEmpty bool) (string, error) {
	status := strings.ToLower(strings.TrimSpace(raw))
	if status == "" {
		if allowEmpty {
			return StatusActive, nil
		}
		return "", fieldErr("status", "用户状态不能为空，仅支持 active/disabled")
	}
	if !validUserStatuses[status] {
		return "", fieldErr("status", "用户状态不合法，仅支持 active/disabled")
	}
	return status, nil
}
