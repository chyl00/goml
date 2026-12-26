// 共享工具：登录辅助（4 条用户流均以此为起点）
import { test as base, expect } from '@playwright/test'

// 凭证与 60 部署一致（bob 为 admin 种子用户）
export const CREDS = { username: 'bob', password: 'bob12345' }

// loginAs 完成登录并等待登录态真实出现（侧边栏菜单渲染 = token 生效）。
// 注意：不能只断言 URL——登录失败时 URL 停留在 /web/login，而正则 /\/web(\/|$)/
// 同样匹配它，会造成假通过。必须等"未登录"下拉消失/菜单出现。
export async function loginAs(page) {
  await page.goto('/web/login')
  await page.getByPlaceholder('请输入用户名').fill(CREDS.username)
  await page.getByPlaceholder('请输入密码').fill(CREDS.password)
  await page.getByRole('button', { name: '登 录' }).click()
  // 登录成功证据：MainLayout 侧边栏出现（任务/看板等菜单项），
  // 且"未登录"下拉消失。token 已由 client.ts 写入 localStorage，刷新可恢复。
  await expect(page.getByText('未登录')).toBeHidden({ timeout: 15_000 })
  await expect(page.locator('button:has-text("☰"), .ant-menu, .sidebar').first())
    .toBeVisible({ timeout: 15_000 })
}
