// 用户流 4：Playground 在线推理（网关 → vLLM → Qwen2-7B 真实推理）
// 验证：模型选择 → 输入消息 → 运行推理 → 真实模型输出渲染（.code-block）。
// 这是 GPU 推理链路的端到端证据：输出非模板 mock，必然来自上游模型。
import { test, expect, request } from '@playwright/test'
import { loginAs } from './helpers'

const BASE = process.env.E2E_BASE_URL || 'http://localhost:8088'

test.describe('用户流 4：Playground 推理', () => {
  test('qwen-7b 推理返回真实模型输出', async ({ page, request }) => {
    await loginAs(page)

    // 预热：经网关 /v1/chat/completions 触发一次 qwen-7b 推理，使其进入统计快照。
    // Playground 模型下拉框数据源为 inference/stats（仅列出已有流量的模型），
    // 不预热则下拉为空，无法选择 qwen-7b。vLLM 冷启动可能较慢，最多重试 3 次。
    const token = await page.evaluate(() => localStorage.getItem('mcp_token'))
    let seeded = false
    for (let i = 0; i < 3 && !seeded; i++) {
      const res = await request.post(`${BASE}/v1/chat/completions`, {
        headers: {
          Authorization: `Bearer ${token}`,
          'X-API-Key': process.env.E2E_GATEWAY_API_KEY || 'sk-e2e-local-dev-key',
          'Content-Type': 'application/json',
        },
        data: { model: 'qwen-7b', messages: [{ role: 'user', content: '你好' }], stream: false },
      })
      if (res.ok()) seeded = true
      else await page.waitForTimeout(2000)
    }

    await page.goto('/web/playground')

    // 预热后 qwen-7b 已在统计快照中，Playground 默认选中首个模型 names[0]=qwen-7b。
    // 直接校验下拉已选中 qwen-7b，无需再点击 option（AntD 选中项在 listbox 中 visibility:hidden，
    // Playwright 会误判 hidden）。
    await expect(page.locator('.ant-select-selection-item', { hasText: 'qwen-7b' })).toBeVisible({ timeout: 15_000 })

    // 输入消息并运行推理
    await page.getByPlaceholder('输入测试消息').scrollIntoViewIfNeeded()
    await page.getByPlaceholder('输入测试消息').fill('你好，请用一句话介绍你自己')
    await page.getByRole('button', { name: '运行推理' }).scrollIntoViewIfNeeded()
    await page.getByRole('button', { name: '运行推理' }).click()

    // 真实模型输出渲染（.code-block；loading 期间 a-spin 占位）
    const codeBlock = page.locator('.code-block')
    await expect(codeBlock).toBeVisible({ timeout: 60_000 })
    const output = await codeBlock.textContent()
    // 输出非空且非错误占位（真实推理返回中文自述）
    expect(output && output.trim().length > 0).toBeTruthy()
    expect(output).not.toContain('加载中')
    expect(output).not.toContain('error')
  })
})
