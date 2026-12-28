import { defineConfig } from '@playwright/test'

// E2E 目标：通过 E2E_BASE_URL 指定部署平台地址（默认本机 8088；内网地址不要写死入库）
export default defineConfig({
  testDir: './tests',
  timeout: 60_000,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: process.env.E2E_BASE_URL || 'http://localhost:8088',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    // 登录态复用：sequential 串行执行，共享 storageState
    launchOptions: { headless: true },
  },
  projects: [
    {
      name: 'chromium',
      use: { browserName: 'chromium' },
    },
  ],
})
