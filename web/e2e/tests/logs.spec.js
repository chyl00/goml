// 用户流 3：查看任务日志（SSE 流式面板）
// 验证：任务行"日志"按钮 → 日志面板打开（SSE 连接建立）。
// 注：simulator 模式任务无 K8s Job，后端返回错误帧——面板仍应打开并展示
// 错误帧或空态，而非页面崩溃（容错验证）。
import { test, expect } from '@playwright/test'
import { loginAs } from './helpers'

test.describe('用户流 3：任务日志', () => {
  test('日志面板可打开（SSE 通道建立）', async ({ page }) => {
    await loginAs(page)
    await page.goto('/web/tasks')

    // 提交一个任务（本流先于用户流 2 执行，需自行提交）
    await page.getByRole('button', { name: '提交任务' }).scrollIntoViewIfNeeded()
    await page.getByRole('button', { name: '提交任务' }).click()
    const modal = page.locator('.ant-modal').first()
    await modal.locator('.ant-form-item', { hasText: '镜像' }).locator('input').fill('python:3.11')
    await modal.locator('.ant-form-item', { hasText: '启动命令' }).locator('input').fill('python train.py')
    await modal.locator('.ant-modal-footer .ant-btn-primary').click()
    // 提交成功 → 弹窗关闭
    await expect(modal).toBeHidden({ timeout: 15_000 })

    // 表格无自动轮询：reload 拉取最新行，直到出现 python:3.11 任务行
    const row = page.locator('.ant-table-row', { hasText: 'python:3.11' }).first()
    for (let i = 0; i < 10; i++) {
      if (await row.isVisible().catch(() => false)) break
      await page.reload()
      await page.waitForTimeout(1200)
    }
    await expect(row).toBeVisible({ timeout: 15_000 })

    // 点击"日志"按钮 → 日志面板（SSE）打开
    // 注：点击后 ant-modal-wrap 立即覆盖按钮，Playwright actionability 会误判 intercepted，
    // 用 force 跳过覆盖检测，再断言日志面板（dialog）出现
    await row.getByRole('button', { name: '日 志' }).click({ force: true })
    await expect(page.getByRole('dialog', { name: /任务日志/ })).toBeVisible({ timeout: 10_000 })
    await expect(page).toHaveURL(/\/web\/tasks/)
  })
})
