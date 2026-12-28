import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import Components from 'unplugin-vue-components/vite'
import { AntDesignVueResolver } from 'unplugin-vue-components/resolvers'
import { fileURLToPath, URL } from 'node:url'

// 构建产物挂载在 /web 前缀下（由后端 WithFileServer 提供）
export default defineConfig({
  base: '/web/',
  plugins: [
    vue(),
    // Ant Design Vue 4 按需自动引入：只打包各路由实际使用的组件，避免全量注册（app.use(Antd)）。
    Components({
      dts: 'src/components.d.ts',
      dirs: [],
      resolvers: [AntDesignVueResolver({ importStyle: false, resolveIcons: false })],
    }),
  ],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  build: {
    target: 'es2020',
    outDir: 'dist',
    assetsInlineLimit: 4096,
    cssCodeSplit: true,
    minify: 'esbuild',
    cssMinify: 'esbuild',
    sourcemap: false,
    reportCompressedSize: true,
    rollupOptions: {
      output: {
        // CodeMirror 独立分包：仅在进入 IDE 后按需加载，不阻塞登录/仪表盘首屏。
        // Ant Design Vue 交由 Rollup 根据各路由动态导入自动拆包：登录页只下载用到的 Form/Input/Button。
        manualChunks(id) {
          if (!id.includes('node_modules')) return undefined
          if (id.includes('/@codemirror/') || id.includes('/codemirror/') || id.includes('/@lezer/')) {
            return 'codemirror'
          }
          if (id.includes('/vue/') || id.includes('/vue-router/') || id.includes('/pinia/') || id.includes('/@vue/')) {
            return 'vue'
          }
          return undefined
        },
      },
    },
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
  preview: {
    port: 4173,
  },
  test: {
    include: ['src/**/*.{test,spec}.{ts,js}'],
    exclude: ['e2e/**', 'node_modules/**', 'dist/**'],
  },
})