import { test, expect } from '@playwright/test'
import { loginAsAdmin } from './fixtures'

const VIEWPORTS = [
  { name: '1920', width: 1920, height: 1080 },
  { name: '1440', width: 1440, height: 900 },
  { name: '1366', width: 1366, height: 768 },
  { name: '1024', width: 1024, height: 768 },
  { name: '768', width: 768, height: 1024 },
]

const ROUTES: Array<{ path: string; title: string }> = [
  { path: '/dashboard', title: '仪表盘' },
  { path: '/quickstart', title: '快速上手' },
  { path: '/tasks', title: '任务' },
  { path: '/training', title: '训练作业' },
  { path: '/pipelines', title: '流水线' },
  { path: '/inference', title: '推理服务' },
  { path: '/gateway', title: '网关用量' },
  { path: '/playground', title: '在线试用' },
  { path: '/model-versions', title: '模型版本' },
  { path: '/experiment-data', title: '实验数据' },
  { path: '/exports', title: '导出任务' },
  { path: '/workspaces', title: '工作空间' },
  { path: '/repos', title: '代码仓库' },
  { path: '/ai-assist', title: 'AI 辅助' },
  { path: '/projects', title: '项目' },
  { path: '/api-keys', title: 'API Key' },
  { path: '/audit', title: '审计日志' },
  { path: '/users', title: '用户管理' },
  { path: '/roles', title: '角色权限' },
  { path: '/ide?repo=repo-1', title: '代码编辑' },
]

test.describe('响应式与路由渲染矩阵（Chromium）', () => {
  test.beforeEach(async ({ page }, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', '完整页面矩阵在 Chromium 执行，其余浏览器由 smoke.spec 覆盖')
    await loginAsAdmin(page)
  })

  for (const vp of VIEWPORTS) {
    test(`视口 ${vp.name}px 全路由无横向溢出且标题/导航正常`, async ({ page }) => {
      const errors: string[] = []
      page.on('console', (msg) => {
        const text = msg.text()
        if (msg.type() === 'error') errors.push(text)
        if (msg.type() === 'warning' && text.includes('Failed to resolve component')) errors.push(text)
      })
      page.on('pageerror', (err) => errors.push(err.message))
      await page.setViewportSize({ width: vp.width, height: vp.height })

      for (const route of ROUTES) {
        await page.goto(`/web${route.path}`)
        await expect(page.locator('h1.topbar-title')).toHaveText(route.title)
        await expect(page.locator('#main-content')).toBeVisible()
        // 等待页面首屏请求完成
        await page.waitForTimeout(120)

        const metrics = await page.evaluate(() => {
          const content = document.querySelector('#main-content') as HTMLElement | null
          const visibleOverflow: Array<{ tag: string; cls: string; right: number }> = []
          const width = window.innerWidth
          document.querySelectorAll('body *').forEach((el) => {
            const node = el as HTMLElement
            if (!node.offsetParent && node.tagName !== 'BODY') return
            const style = getComputedStyle(node)
            if (style.position === 'fixed') return
            const rect = node.getBoundingClientRect()
            if (rect.width === 0 || rect.height === 0) return
            // 忽略表格/代码/滚动容器内部的横向滚动内容
            if (node.closest('.ant-table-content, .ant-table-body, .cm-scroller, pre, .tabs-scroll, .matrix-wrap, .ant-drawer, .skip-link, .sr-only, .ide-left:not(.mobile-open), .ant-drawer:not(.ant-drawer-open)')) return
            if (rect.right > width + 1.5 || rect.left < -1.5) {
              visibleOverflow.push({ tag: node.tagName, cls: String(node.className).slice(0, 60), right: Math.round(rect.right) })
            }
          })
          return {
            innerWidth: width,
            docScrollWidth: document.documentElement.scrollWidth,
            contentClientWidth: content?.clientWidth ?? 0,
            contentScrollWidth: content?.scrollWidth ?? 0,
            visibleOverflow: visibleOverflow.slice(0, 8),
          }
        })

        expect(metrics.docScrollWidth, `${vp.name} ${route.path} 文档横向溢出`).toBeLessThanOrEqual(vp.width + 1)
        expect(metrics.contentScrollWidth, `${vp.name} ${route.path} 主内容横向溢出`).toBeLessThanOrEqual(metrics.contentClientWidth + 2)
        expect(metrics.visibleOverflow, `${vp.name} ${route.path} 可见元素超出视口`).toEqual([])

        if (vp.width <= 768) {
          await expect(page.locator('.sidebar')).toHaveCount(0)
          await expect(page.locator('.menu-btn')).toBeVisible()
        } else {
          await expect(page.locator('.sidebar')).toBeVisible()
          await expect(page.locator('.menu-btn')).toHaveCount(0)
          if (vp.width <= 1024) {
            await expect(page.locator('.sidebar')).toHaveClass(/collapsed/)
          }
        }
      }
      expect(errors, `控制台错误：\n${errors.join('\n')}`).toEqual([])
    })
  }

  test('移动端抽屉导航可打开、跳转并自动关闭', async ({ page }) => {
    await page.setViewportSize({ width: 768, height: 1024 })
    await page.goto('/web/dashboard')
    await expect(page.locator('.menu-btn')).toBeVisible()
    await page.locator('.menu-btn').click()
    const drawer = page.locator('.app-nav-drawer')
    await expect(drawer).toBeVisible()
    await drawer.getByRole('link', { name: '任务', exact: true }).click()
    await expect(page).toHaveURL(/\/web\/tasks$/)
    await expect(page.locator('h1.topbar-title')).toHaveText('任务')
    await expect(page.locator('.app-nav-drawer.ant-drawer-open')).toHaveCount(0)
  })

  test('平板 1024px 侧栏自动折叠且可手动展开', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 768 })
    await page.goto('/web/dashboard')
    const sidebar = page.locator('.sidebar')
    await expect(sidebar).toHaveClass(/collapsed/)
    const collapsedWidth = (await sidebar.boundingBox())?.width ?? 0
    expect(collapsedWidth).toBeLessThanOrEqual(72)
    await page.locator('.collapse-btn').click()
    await expect(sidebar).not.toHaveClass(/collapsed/)
    await page.waitForTimeout(300)
    const expandedWidth = (await sidebar.boundingBox())?.width ?? 0
    expect(expandedWidth).toBeGreaterThanOrEqual(220)
  })

  test('IDE 在 768px 下通过文件树抽屉打开文件并加载编辑器', async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.setViewportSize({ width: 768, height: 1024 })
    await page.goto('/web/ide?repo=repo-1')
    await expect(page.locator('.ide-shell')).toBeVisible()
    await page.locator('.mobile-tree-btn').click()
    await expect(page.locator('.ide-left')).toHaveClass(/mobile-open/)
    await page.locator('.ide-left .fe-row', { hasText: 'train.py' }).click()
    await expect(page.locator('.ide-left')).not.toHaveClass(/mobile-open/)
    await expect(page.locator('.tab-name', { hasText: 'train.py' })).toBeVisible()
    await expect(page.locator('.cm-editor')).toBeVisible({ timeout: 10_000 })
    expect(errors).toEqual([])
  })

  test('桌面端路由切换耗时统计（目标中位数 <100ms）', async ({ page }) => {
    await page.setViewportSize({ width: 1366, height: 768 })
    await page.goto('/web/dashboard')
    // 先预热动态 chunk（真实浏览器二次访问命中缓存）
    for (const key of ['tasks', 'training', 'model-versions', 'workspaces', 'repos', 'dashboard']) {
      await page.locator(`.sidebar a[href="/web/${key}"]`).click()
      await expect(page.locator('h1.topbar-title')).not.toHaveText('')
    }
    const durations: number[] = []
    for (const key of ['tasks', 'training', 'model-versions', 'workspaces', 'repos', 'dashboard']) {
      const ms = await page.evaluate(async (target) => {
        const link = document.querySelector(`.sidebar a[href="/web/${target}"]`) as HTMLAnchorElement
        const start = performance.now()
        link.click()
        await new Promise<void>((resolve) => {
          const tick = () => {
            if (window.location.pathname === `/web/${target}`) resolve()
            else requestAnimationFrame(tick)
          }
          requestAnimationFrame(tick)
        })
        await new Promise((r) => requestAnimationFrame(() => r(null)))
        return performance.now() - start
      }, key)
      durations.push(ms)
    }
    durations.sort((a, b) => a - b)
    const median = durations[Math.floor(durations.length / 2)]
    console.log(`[route-latency] samples=${durations.map((n) => n.toFixed(1)).join(',')} median=${median.toFixed(1)}ms`)
    expect(median).toBeLessThan(100)
  })
})