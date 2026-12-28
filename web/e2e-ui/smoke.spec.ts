import { test, expect } from '@playwright/test'
import { installApiMocks, loginAsAdmin } from './fixtures'

// 跨浏览器冒烟：Chromium / Firefox / WebKit / Edge(Chromium) 全部执行。
// WebKit 在字体/栅格测量时会抛出良性的 ResizeObserver loop 事件，不计为应用错误。
const BENIGN = /ResizeObserver loop/
test.describe('跨浏览器核心链路冒烟', () => {
  test('登录页渲染、表单提交并进入仪表盘', async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => { if (!BENIGN.test(e.message)) errors.push(e.message) })
    page.on('console', (msg) => {
      if (msg.type() === 'error' && !BENIGN.test(msg.text())) errors.push(msg.text())
    })
    await installApiMocks(page)
    await page.goto('/web/login')
    await expect(page).toHaveTitle(/登录/)
    await expect(page.locator('main#main-content')).toBeVisible()
    // 登录页使用真实链接而非无 href 的 <a @click>
    const registerLink = page.getByRole('link', { name: /注册|创建账号/ }).first()
    await expect(registerLink).toHaveAttribute('href', /\/web\/register/)
    await page.getByLabel(/用户名/).fill('admin')
    await page.getByLabel(/密码/).fill('password123')
    await page.locator('button[type="submit"]').click()
    await expect(page).toHaveURL(/\/web\/dashboard$/)
    await expect(page.locator('h1.topbar-title')).toHaveText('仪表盘')
    expect(errors).toEqual([])
  })

  test('核心页面与移动端导航可用（无控制台错误）', async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => { if (!BENIGN.test(e.message)) errors.push(e.message) })
    page.on('console', (msg) => {
      if (msg.type() === 'error' && !BENIGN.test(msg.text())) errors.push(msg.text())
    })
    await loginAsAdmin(page)
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/web/dashboard')
    await expect(page.locator('h1.topbar-title')).toHaveText('仪表盘')
    await page.locator('.sidebar a[href="/web/workspaces"]').click()
    await expect(page.locator('h1.topbar-title')).toHaveText('工作空间')
    await expect(page.getByText('室内巡检恢复实验').first()).toBeVisible()

    await page.setViewportSize({ width: 768, height: 1024 })
    await page.goto('/web/repos')
    await expect(page.locator('h1.topbar-title')).toHaveText('代码仓库')
    await page.locator('.menu-btn').click()
    await expect(page.locator('.app-nav-drawer')).toBeVisible()
    await page.locator('.app-nav-drawer').getByRole('link', { name: 'AI 辅助', exact: true }).click()
    await expect(page).toHaveURL(/\/web\/ai-assist$/)
    await expect(page.locator('h1.topbar-title')).toHaveText('AI 辅助')
    expect(errors).toEqual([])
  })

  test('键盘可访问：跳过链接、侧栏链接与 Esc 关闭抽屉', async ({ page }) => {
    await loginAsAdmin(page)
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/web/dashboard')
    await expect(page.locator('#main-content')).toBeVisible()
    await page.keyboard.press('Tab')
    await expect(page.locator('.skip-link')).toBeFocused()
    // 侧栏链接可 Tab 聚焦并回车跳转
    const link = page.locator('.sidebar a[href="/web/tasks"]')
    await link.focus()
    await page.keyboard.press('Enter')
    await expect(page).toHaveURL(/\/web\/tasks$/)
    await expect(page.locator('h1.topbar-title')).toHaveText('任务')

    await page.setViewportSize({ width: 768, height: 1024 })
    await page.goto('/web/dashboard')
    await page.locator('.menu-btn').click()
    await expect(page.locator('.app-nav-drawer')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.locator('.app-nav-drawer.ant-drawer-open')).toHaveCount(0)
  })
})