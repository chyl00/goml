<script setup lang="ts">
// 认证页布局：居中卡片 + 品牌区（登录/注册/找回密码共用）
import { RouterView } from 'vue-router'
</script>

<template>
  <div class="auth-layout">
    <div class="auth-card">
      <div class="auth-brand">
        <div class="brand-mark">🖥️</div>
        <h1 class="brand-title">Mini Compute Platform</h1>
        <p class="brand-sub">轻量级算力任务管理平台</p>
      </div>
      <RouterView />
    </div>
    <footer class="auth-footer">
      © 2026 Mini Compute Platform · 内网部署
    </footer>
  </div>
</template>

<style scoped>
.auth-layout {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, var(--mcp-sidebar) 0%, var(--mcp-sidebar) 100%);
  padding: var(--space-6);
}
.auth-card {
  width: 100%;
  max-width: 420px;
  background: var(--mcp-white);
  border-radius: 12px;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.3);
  padding: 40px 36px 32px;
}
.auth-brand {
  text-align: center;
  margin-bottom: 28px;
}
.brand-mark {
  font-size: 40px;
  margin-bottom: var(--space-3);
}
.brand-title {
  font-size: 20px;
  font-weight: 700;
  color: var(--mcp-sidebar);
  margin: 0 0 6px;
}
.brand-sub {
  font-size: 13px;
  color: var(--mcp-text-muted);
  margin: 0;
}
.auth-footer {
  margin-top: var(--space-6);
  color: var(--mcp-text-secondary);
  font-size: 12px;
}

/* 移动端：卡片占满宽 */
@media (max-width: 480px) {
  .auth-card {
    padding: 32px 24px 28px;
  }
}
</style>
