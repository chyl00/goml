// 用户字段统一前端校验规则（Ant Design Vue Form 规则）。
// 与后端 internal/validation/user.go 保持同一套值域；前端仅做即时体验，最终以后端校验为准。
import type { Rule } from 'ant-design-vue/es/form'

export const USERNAME_MIN = 4
export const USERNAME_MAX = 20
export const PASSWORD_MIN = 6
export const PASSWORD_MAX = 30
export const AGE_MIN = 0
export const AGE_MAX = 150

export const USERNAME_PATTERN = /^[A-Za-z0-9_]{4,20}$/
export const EXISTING_USERNAME_PATTERN = /^[A-Za-z0-9_]{1,20}$/
export const DIGITS_ONLY_PATTERN = /^[0-9]+$/
export const PHONE_PATTERN = /^1[3-9][0-9]{9}$/
export const EMAIL_PATTERN = /^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$/

export type UserGender = 'male' | 'female' | 'other' | 'unknown'
export type UserStatus = 'active' | 'disabled'

export const GENDER_OPTIONS: Array<{ value: UserGender; label: string }> = [
  { value: 'male', label: '男' },
  { value: 'female', label: '女' },
  { value: 'other', label: '其他' },
  { value: 'unknown', label: '未知' },
]

export const USER_STATUS_OPTIONS: Array<{ value: UserStatus; label: string }> = [
  { value: 'active', label: '启用' },
  { value: 'disabled', label: '禁用' },
]

export function genderLabel(value?: string): string {
  return GENDER_OPTIONS.find((o) => o.value === value)?.label ?? '未知'
}

export function userStatusLabel(value?: string): string {
  return USER_STATUS_OPTIONS.find((o) => o.value === value)?.label ?? '启用'
}

function charLength(value: string): number {
  return Array.from(value).length
}

export function usernameRules(required = true): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const name = String(value ?? '').trim()
        if (!name) return required ? Promise.reject(new Error('请输入用户名')) : Promise.resolve()
        const len = charLength(name)
        if (len < USERNAME_MIN || len > USERNAME_MAX) {
          return Promise.reject(new Error(`用户名长度需为 ${USERNAME_MIN}-${USERNAME_MAX} 位`))
        }
        if (!USERNAME_PATTERN.test(name)) {
          return Promise.reject(new Error('用户名仅支持字母、数字、下划线'))
        }
        if (DIGITS_ONLY_PATTERN.test(name)) {
          return Promise.reject(new Error('用户名不能为纯数字'))
        }
        return Promise.resolve()
      },
      trigger: 'blur',
    },
  ]
}

// 登录/找回密码使用：兼容历史存量账号（如 3 位管理员用户名），其余规则与新建账号一致；
// 注册、创建用户、资料修改仍使用 usernameRules() 的 4-20 位严格规则。
export function loginUsernameRules(required = true): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const name = String(value ?? '').trim()
        if (!name) return required ? Promise.reject(new Error('请输入用户名')) : Promise.resolve()
        if (charLength(name) > USERNAME_MAX) {
          return Promise.reject(new Error(`用户名长度不能超过 ${USERNAME_MAX} 位`))
        }
        if (!EXISTING_USERNAME_PATTERN.test(name)) {
          return Promise.reject(new Error('用户名仅支持字母、数字、下划线'))
        }
        if (DIGITS_ONLY_PATTERN.test(name)) {
          return Promise.reject(new Error('用户名不能为纯数字'))
        }
        return Promise.resolve()
      },
      trigger: 'blur',
    },
  ]
}

export function passwordRules(required = true): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const password = String(value ?? '')
        if (!password) return required ? Promise.reject(new Error('请输入密码')) : Promise.resolve()
        const len = charLength(password)
        if (len < PASSWORD_MIN || len > PASSWORD_MAX) {
          return Promise.reject(new Error(`密码长度需为 ${PASSWORD_MIN}-${PASSWORD_MAX} 位`))
        }
        return Promise.resolve()
      },
      trigger: 'blur',
    },
  ]
}

export function phoneRules(required = false): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const phone = String(value ?? '').trim()
        if (!phone) return required ? Promise.reject(new Error('请输入手机号')) : Promise.resolve()
        if (!PHONE_PATTERN.test(phone)) {
          return Promise.reject(new Error('手机号格式不正确（需为 11 位大陆手机号）'))
        }
        return Promise.resolve()
      },
      trigger: 'blur',
    },
  ]
}

export function emailRules(required = false): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const email = String(value ?? '').trim().toLowerCase()
        if (!email) return required ? Promise.reject(new Error('请输入邮箱')) : Promise.resolve()
        if (email.length > 254 || !EMAIL_PATTERN.test(email)) {
          return Promise.reject(new Error('邮箱格式不正确'))
        }
        return Promise.resolve()
      },
      trigger: 'blur',
    },
  ]
}

export function ageRules(required = false): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        if (value === undefined || value === null || value === '') {
          return required ? Promise.reject(new Error('请输入年龄')) : Promise.resolve()
        }
        const age = Number(value)
        if (!Number.isInteger(age) || age < AGE_MIN || age > AGE_MAX) {
          return Promise.reject(new Error(`年龄必须在 ${AGE_MIN}-${AGE_MAX} 之间`))
        }
        return Promise.resolve()
      },
      trigger: 'change',
    },
  ]
}

export function genderRules(required = false): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const gender = String(value ?? '').trim().toLowerCase()
        if (!gender) return required ? Promise.reject(new Error('请选择性别')) : Promise.resolve()
        if (!GENDER_OPTIONS.some((o) => o.value === gender)) {
          return Promise.reject(new Error('性别不合法，仅支持 male/female/other/unknown'))
        }
        return Promise.resolve()
      },
      trigger: 'change',
    },
  ]
}

export function userStatusRules(required = true): Rule[] {
  return [
    {
      required,
      validator: (_rule: unknown, value: unknown) => {
        const status = String(value ?? '').trim().toLowerCase()
        if (!status) return required ? Promise.reject(new Error('请选择用户状态')) : Promise.resolve()
        if (!USER_STATUS_OPTIONS.some((o) => o.value === status)) {
          return Promise.reject(new Error('用户状态不合法，仅支持 active/disabled'))
        }
        return Promise.resolve()
      },
      trigger: 'change',
    },
  ]
}

export function confirmPasswordRules(getPassword: () => string): Rule[] {
  return [
    {
      required: true,
      validator: (_rule: unknown, value: unknown) => {
        if (!String(value ?? '')) return Promise.reject(new Error('请再次输入密码'))
        if (value !== getPassword()) return Promise.reject(new Error('两次输入不一致'))
        return Promise.resolve()
      },
      trigger: 'blur',
    },
  ]
}