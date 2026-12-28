import { test, expect } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { installApiMocks, loginAsAdmin } from './fixtures'

const WCAG_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']

async function audit(page: import('@playwright/test').Page, name: string) {
  const results = await new AxeBuilder({ page }).withTags(WCAG_TAGS).analyze()
  const summary = results.violations.map((v) => ({
    id: v.id,
    impact: v.impact,
    help: v.help,
    nodes: v.nodes.slice(0, 4).map((n) => ({
      target: n.target.join(' '),
      html: n.html.slice(0, 180),
      summary: n.failureSummary?.split('\n').slice(0, 3).join(' | '),
    })),
  }))
  expect(summary, `${name} 无障碍违规：\n${JSON.stringify(summary, null, 2)}`).toEqual([])
}

test.describe('无障碍（axe-core WCAG 2.1 A/AA）', () => {
  test.beforeEach(async ({ page }, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'axe 扫描在 Chromium 执行')
  })

  test('认证页（1440 / 768）无违规', async ({ page }) => {
    await installApiMocks(page)
    for (const width of [1440, 768]) {
      await page.setViewportSize({ width, height: width === 1440 ? 900 : 1024 })
      for (const path of ['/login', '/register', '/forgot-password']) {
        await page.goto(`/web${path}`)
        await expect(page.locator('main#main-content')).toBeVisible()
        await page.waitForTimeout(100)
        await audit(page, `匿名 ${path} @${width}`)
      }
    }
  })

  test('核心业务页（1440 / 768）无违规', async ({ page }) => {
    await loginAsAdmin(page)
    const routes = ['/dashboard', '/workspaces', '/repos', '/ai-assist', '/ide?repo=repo-1', '/model-versions', '/roles']
    for (const width of [1440, 768]) {
      await page.setViewportSize({ width, height: width === 1440 ? 900 : 1024 })
      for (const path of routes) {
        await page.goto(`/web${path}`)
        await expect(page.locator('#main-content')).toBeVisible()
        if (path.startsWith('/ide')) await expect(page.locator('.ide-shell')).toBeVisible()
        await page.waitForTimeout(350)
        await audit(page, `${path} @${width}`)
      }
    }
  })

  test('弹窗打开时无违规且宽度受视口限制', async ({ page }) => {
    await loginAsAdmin(page)
    await page.setViewportSize({ width: 768, height: 1024 })
    await page.goto('/web/workspaces')
    await page.getByRole('button', { name: /新建工作空间|创建工作空间/ }).click()
    const modal = page.locator('.ant-modal').first()
    await expect(modal).toBeVisible()
    const box = await modal.boundingBox()
    expect(box?.width ?? 999).toBeLessThanOrEqual(768 - 24)
    await page.waitForTimeout(250)
    await audit(page, '工作空间新建弹窗 @768')
  })
})