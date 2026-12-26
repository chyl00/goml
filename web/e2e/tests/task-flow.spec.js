// 用户流 2：提交训练任务 → 任务表可见 → simulate 推进到终态
// 验证：提交弹窗表单 → 幂等提交（后端 201）→ 表格行渲染 → 调度器推进
import { test, expect } from '@playwright/test'
import { loginAs } from './helpers'

test.describe('用户流 2：提交任务', () => {
  test('提交后任务出现在列表并推进到终态', async ({ page }) => {
    await loginAs(page)
    await page.goto('/web/tasks')

    // 打开提交弹窗
    await page.getByRole('button', { name: '提交任务' }).scrollIntoViewIfNeeded()
    await page.getByRole('button', { name: '提交任务' }).click()
    const modal = page.locator('.ant-modal').first()
    await expect(modal).toBeVisible()

    // 填写表单：镜像（必填）+ 启动命令；任务 ID 留空自动生成
    // AntD a-form-item 的 label 未通过 for/id 关联 input，getByLabel 不可靠，改按表单项文本定位
    await modal.locator('.ant-form-item', { hasText: '镜像' }).locator('input').fill('python:3.11')
    await modal.locator('.ant-form-item', { hasText: '启动命令' }).locator('input').fill('python train.py')
    await modal.locator('.ant-modal-footer .ant-btn-primary').click()

    // 表格无自动轮询：提交后 reload 拉取最新 phase，直到 Succeeded（调度器 500ms tick 推进）
    const row = page.locator('.ant-table-row', { hasText: 'python:3.11' }).first()
    await expect(row).toBeVisible({ timeout: 15_000 })
    for (let i = 0; i < 20; i++) {
      const txt = await row.textContent().catch(() => '')
      if (/Succeeded/.test(txt)) break
      await page.reload()
      await page.waitForTimeout(1500)
    }
    await expect(row).toContainText('Succeeded', { timeout: 10_000 })
  })
})
