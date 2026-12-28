import { describe, expect, it } from 'vitest'
import {
  GENDER_OPTIONS,
  USER_STATUS_OPTIONS,
  ageRules,
  emailRules,
  genderRules,
  loginUsernameRules,
  passwordRules,
  phoneRules,
  userStatusRules,
  usernameRules,
} from './user'

type Validator = (rule: unknown, value: unknown) => Promise<void>
function validatorOf(rules: ReturnType<typeof usernameRules>): Validator {
  return (rules[0] as unknown as { validator: Validator }).validator
}

async function expectValid(rules: Parameters<typeof validatorOf>[0], value: unknown) {
  await expect(validatorOf(rules)({}, value)).resolves.toBeUndefined()
}
async function expectInvalid(rules: Parameters<typeof validatorOf>[0], value: unknown, message: string) {
  await expect(validatorOf(rules)({}, value)).rejects.toThrow(message)
}

describe('用户字段前端校验规则（与后端同口径）', () => {
  it('用户名 4-20 位字母数字下划线，不允许纯数字', async () => {
    await expectValid(usernameRules(), 'alice_1')
    await expectValid(usernameRules(), '12345_')
    await expectInvalid(usernameRules(), '12345', '用户名不能为纯数字')
    await expectInvalid(usernameRules(), 'abc', '用户名长度需为 4-20 位')
    await expectInvalid(usernameRules(), 'a'.repeat(21), '用户名长度需为 4-20 位')
    await expectInvalid(usernameRules(), 'bad-name', '用户名仅支持字母、数字、下划线')
    await expectInvalid(usernameRules(), '', '请输入用户名')
  })

  it('登录用户名兼容历史存量账号，同时沿用字符规则', async () => {
    await expectValid(loginUsernameRules(), 'bob')
    await expectValid(loginUsernameRules(), 'alice_1')
    await expectInvalid(loginUsernameRules(), '1234', '用户名不能为纯数字')
    await expectInvalid(loginUsernameRules(), 'a'.repeat(21), '用户名长度不能超过 20 位')
    await expectInvalid(loginUsernameRules(), 'bad-name', '用户名仅支持字母、数字、下划线')
    await expectInvalid(loginUsernameRules(), '', '请输入用户名')
  })

  it('密码 6-30 位', async () => {
    await expectValid(passwordRules(), '123456')
    await expectValid(passwordRules(), 'a'.repeat(30))
    await expectInvalid(passwordRules(), '12345', '密码长度需为 6-30 位')
    await expectInvalid(passwordRules(), 'a'.repeat(31), '密码长度需为 6-30 位')
    await expectInvalid(passwordRules(), '', '请输入密码')
  })

  it('手机号可选且需为 11 位大陆手机号', async () => {
    await expectValid(phoneRules(), '')
    await expectValid(phoneRules(), '13800138000')
    await expectInvalid(phoneRules(), '12800138000', '手机号格式不正确（需为 11 位大陆手机号）')
    await expectInvalid(phoneRules(), '1380013800', '手机号格式不正确（需为 11 位大陆手机号）')
  })

  it('邮箱可选并按小写规范校验', async () => {
    await expectValid(emailRules(), '')
    await expectValid(emailRules(), 'Alice.Test+1@Example.COM')
    await expectInvalid(emailRules(), 'bad@', '邮箱格式不正确')
    await expectInvalid(emailRules(), 'alice', '邮箱格式不正确')
  })

  it('年龄可选且必须为 0-150 的整数', async () => {
    await expectValid(ageRules(), null)
    await expectValid(ageRules(), '')
    await expectValid(ageRules(), 0)
    await expectValid(ageRules(), 150)
    await expectInvalid(ageRules(), -1, '年龄必须在 0-150 之间')
    await expectInvalid(ageRules(), 151, '年龄必须在 0-150 之间')
    await expectInvalid(ageRules(), 18.5, '年龄必须在 0-150 之间')
  })

  it('性别与用户状态枚举与后端一致', async () => {
    expect(GENDER_OPTIONS.map((o) => o.value)).toEqual(['male', 'female', 'other', 'unknown'])
    expect(USER_STATUS_OPTIONS.map((o) => o.value)).toEqual(['active', 'disabled'])
    await expectValid(genderRules(), 'male')
    await expectValid(genderRules(), '')
    await expectInvalid(genderRules(), 'man', '性别不合法，仅支持 male/female/other/unknown')
    await expectValid(userStatusRules(), 'active')
    await expectInvalid(userStatusRules(), 'locked', '用户状态不合法，仅支持 active/disabled')
    await expectInvalid(userStatusRules(), '', '请选择用户状态')
  })
})