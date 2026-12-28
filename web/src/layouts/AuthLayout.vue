<script setup lang="ts">
// 认证页布局：居中卡片 + 品牌区（登录/注册/找回密码共用）
import { RouterView } from 'vue-router'
import { CloudServerOutlined } from '@ant-design/icons-vue'
</script>

<template>
  <div class="auth-layout">
    <main id="main-content" class="auth-main">
      <div class="auth-card">
        <div class="auth-brand">
          <div class="brand-mark" aria-hidden="true"><CloudServerOutlined /></div>
          <h1 class="brand-title">Mini Compute Platform</h1>
          <p class="brand-sub">轻量级算力任务管理平台</p>
        </div>
        <RouterView />
      </div>
      <footer class="auth-footer">
        © 2026 Mini Compute Platform · 内网部署
      </footer>
    </main>
  </div>
</template>

<style scoped>
.auth-layout {
  min-height: 100vh;
  min-height: 100dvh;
  display: flex;
  align-items: center;
  justify-content: center;
  background:
    radial-gradient(1200px 500px at 50% -10%, var(--mcp-primary-bg) 0%, var(--mcp-primary-fade-0) 70%),
    var(--mcp-bg);
  padding: var(--space-6) var(--space-4);
  overflow-y: auto;
}
.auth-main {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
}
.auth-card {
  width: 100%;
  max-width: 420px;
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: 14px;
  box-shadow: 0 12px 36px var(--mcp-shadow-md);
  padding: var(--space-9) var(--space-8) var(--space-7);
}
.auth-brand {
  text-align: center;
  margin-bottom: var(--space-6);
}
.brand-mark {
  width: 44px;
  height: 44px;
  margin: 0 auto var(--space-3);
  border-radius: 12px;
  background: var(--mcp-primary);
  color: var(--mcp-white);
  font-size: var(--font-size-22);
  display: flex;
  align-items: center;
  justify-content: center;
}
.brand-title {
  font-size: var(--font-size-2xl);
  font-weight: 700;
  color: var(--mcp-text-strong);
  margin: 0 0 var(--space-1-5);
}
.brand-sub {
  font-size: var(--font-size-base);
  color: var(--mcp-text-muted);
  margin: 0;
}
.auth-footer {
  margin-top: var(--space-5);
  color: var(--mcp-text-muted);
  font-size: var(--font-size-xs);
  text-align: center;
}

@media (max-width: 480px) {
  .auth-layout { padding: var(--space-4) var(--space-3); }
  .auth-card { padding: var(--space-7) var(--space-5) var(--space-5-5); }
}
</style>