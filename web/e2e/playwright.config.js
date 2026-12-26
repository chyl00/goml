import { defineConfig } from '@playwright/test'

// E2E 目标：60 服务器部署平台（内网 IP + 端口）
export default defineConfig({
  testDir: './tests',
  timeout: 60_000,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: 'http://10.105.2.60:8088',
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
