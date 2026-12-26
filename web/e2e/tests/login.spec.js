// 用户流 1：登录 → Dashboard
// 验证：登录页渲染 → 凭据提交 → 路由守卫放行 → Dashboard 可见
import { test, expect } from '@playwright/test'
import { loginAs } from './helpers'

test.describe('用户流 1：登录', () => {
  test('登录成功进入 Dashboard', async ({ page }) => {
    await loginAs(page)
    // Dashboard 渲染"最近任务"区块（登录态生效 + 布局挂载的直接证据）
    await expect(page.getByText('最近任务').first()).toBeVisible()
  })

  test('错误凭据被拒且不跳转', async ({ page }) => {
    await page.goto('/web/login')
    await page.getByPlaceholder('请输入用户名').fill('bob')
    await page.getByPlaceholder('请输入密码').fill('wrong-password-x')
    await page.getByRole('button', { name: '登 录' }).click()
    // 仍停留在登录页（ant-design 表单校验错误提示可见）
    await expect(page).toHaveURL(/\/web\/login/)
    await expect(page.getByText(/用户名|密码|账号|账户/).first()).toBeVisible()
  })
})
