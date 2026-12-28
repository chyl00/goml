<script setup lang="ts">
// 认证页布局：左侧品牌价值区 + 右侧表单（登录/注册/找回密码共用），与主控制台视觉语言保持一致。
import { RouterView } from 'vue-router'
import {
  ApiOutlined, CloudServerOutlined, ExperimentOutlined, SafetyCertificateOutlined,
} from '@ant-design/icons-vue'
</script>

<template>
  <div class="auth-layout">
    <div class="auth-shell">
      <aside class="auth-visual" aria-hidden="true">
        <div class="visual-top">
          <span class="brand-mark"><CloudServerOutlined /></span>
          <div>
            <span class="brand-name">Mini ML Platform</span>
            <span class="brand-kicker">MAAS CONSOLE</span>
          </div>
        </div>
        <div class="visual-copy">
          <span class="visual-eyebrow">模型全生命周期平台</span>
          <h1>从模型开发到生产推理，<br />在一个控制台完成。</h1>
          <p>统一管理模型资产、训练作业、推理服务与访问治理，让每一次实验都可追溯、可复现。</p>
        </div>
        <ul class="feature-list">
          <li>
            <span class="feature-icon"><ExperimentOutlined /></span>
            <div>
              <strong>统一模型接入与体验</strong>
              <span>模型广场、体验中心与多模型路由</span>
            </div>
          </li>
          <li>
            <span class="feature-icon"><ApiOutlined /></span>
            <div>
              <strong>全链路训练与推理</strong>
              <span>训练作业、推理服务与灰度回滚</span>
            </div>
          </li>
          <li>
            <span class="feature-icon"><SafetyCertificateOutlined /></span>
            <div>
              <strong>企业级权限与治理</strong>
              <span>细粒度 RBAC、API Key 与审计日志</span>
            </div>
          </li>
        </ul>
        <div class="visual-foot">内网私有化部署 · 统一身份认证</div>
      </aside>

      <main id="main-content" class="auth-panel">
        <div class="mobile-brand" aria-hidden="true">
          <span class="brand-mark"><CloudServerOutlined /></span>
          <div>
            <strong>Mini ML Platform</strong>
            <span>MaaS 控制台</span>
          </div>
        </div>
        <div class="auth-form">
          <RouterView />
        </div>
        <footer class="auth-footer">© 2026 Mini ML Platform · 内网部署</footer>
      </main>
    </div>
  </div>
</template>

<style scoped>
.auth-layout {
  min-height: 100vh;
  min-height: 100dvh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 32px 24px;
  background:
    radial-gradient(900px 460px at 12% 4%, rgba(37, 99, 235, 0.11), transparent 60%),
    radial-gradient(820px 440px at 92% 96%, rgba(124, 58, 237, 0.1), transparent 60%),
    var(--mcp-bg);
  overflow-y: auto;
}
.auth-shell {
  width: 100%;
  max-width: 1040px;
  margin: auto;
  display: grid;
  grid-template-columns: minmax(0, 0.94fr) minmax(0, 1.06fr);
  background: var(--mcp-surface);
  border: 1px solid rgba(226, 232, 240, 0.9);
  border-radius: 26px;
  box-shadow: 0 32px 72px -30px rgba(15, 23, 42, 0.34), 0 8px 24px rgba(15, 23, 42, 0.06);
  overflow: hidden;
}
.auth-visual {
  position: relative;
  display: flex;
  flex-direction: column;
  min-height: 600px;
  padding: 38px 38px 30px;
  color: #fff;
  background:
    radial-gradient(circle at 90% 6%, rgba(96, 165, 250, 0.4), transparent 40%),
    radial-gradient(circle at 4% 94%, rgba(124, 58, 237, 0.34), transparent 42%),
    linear-gradient(150deg, #0b1224 0%, #15234f 48%, #1e3a8a 100%);
  overflow: hidden;
}
.auth-visual::before {
  content: '';
  position: absolute;
  inset: 0;
  background-image:
    linear-gradient(rgba(255, 255, 255, 0.055) 1px, transparent 1px),
    linear-gradient(90deg, rgba(255, 255, 255, 0.055) 1px, transparent 1px);
  background-size: 36px 36px;
  mask-image: linear-gradient(180deg, rgba(0, 0, 0, 0.8), transparent 76%);
  pointer-events: none;
}
.visual-top,
.visual-copy,
.feature-list,
.visual-foot { position: relative; z-index: 1; }
.visual-top { display: flex; align-items: center; gap: 12px; }
.brand-mark {
  width: 42px;
  height: 42px;
  border-radius: 13px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 21px;
  flex-shrink: 0;
  background: rgba(255, 255, 255, 0.12);
  border: 1px solid rgba(255, 255, 255, 0.2);
  color: #fff;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.18);
}
.brand-name { display: block; font-size: 16px; font-weight: 700; letter-spacing: -0.015em; line-height: 1.35; }
.brand-kicker { display: block; margin-top: 2px; font-size: 10px; font-weight: 600; letter-spacing: 0.16em; color: rgba(191, 219, 254, 0.72); line-height: 1.35; }
.visual-copy { margin-top: 64px; }
.visual-eyebrow {
  display: inline-flex;
  align-items: center;
  padding: 4px 10px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.09);
  border: 1px solid rgba(255, 255, 255, 0.14);
  font-size: 12px;
  color: #bfdbfe;
  line-height: 1.5;
}
.visual-copy h1 {
  margin: 16px 0 0;
  font-size: 31px;
  line-height: 1.38;
  letter-spacing: -0.03em;
  font-weight: 700;
  color: #fff;
}
.visual-copy p {
  margin: 14px 0 0;
  max-width: 390px;
  font-size: 14px;
  line-height: 1.75;
  color: rgba(226, 232, 240, 0.78);
}
.feature-list {
  list-style: none;
  margin: 36px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.feature-list li { display: flex; align-items: flex-start; gap: 12px; }
.feature-icon {
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.09);
  border: 1px solid rgba(255, 255, 255, 0.14);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #93c5fd;
  font-size: 16px;
  flex-shrink: 0;
}
.feature-list strong { display: block; font-size: 13.5px; font-weight: 600; color: #f8fafc; line-height: 1.45; }
.feature-list span { display: block; margin-top: 2px; font-size: 12px; color: rgba(203, 213, 225, 0.72); line-height: 1.5; }
.visual-foot { margin-top: auto; padding-top: 28px; font-size: 12px; color: rgba(191, 219, 254, 0.62); letter-spacing: 0.02em; }
.auth-panel {
  min-width: 0;
  display: flex;
  flex-direction: column;
  padding: 40px 46px 26px;
  background: linear-gradient(180deg, #fff 0%, #fbfcff 100%);
}
.auth-form { flex: 1; display: flex; flex-direction: column; justify-content: center; width: 100%; }
.mobile-brand { display: none; align-items: center; gap: 10px; margin-bottom: 26px; }
.mobile-brand .brand-mark {
  width: 38px;
  height: 38px;
  border-radius: 11px;
  background: var(--mcp-brand-gradient);
  border: none;
  font-size: 19px;
  box-shadow: 0 8px 18px -8px rgba(37, 99, 235, 0.65);
}
.mobile-brand strong { display: block; font-size: 15px; font-weight: 700; color: var(--mcp-text-strong); line-height: 1.35; }
.mobile-brand span { display: block; margin-top: 1px; font-size: 11px; color: var(--mcp-text-muted); line-height: 1.35; }
.auth-footer {
  margin-top: 24px;
  color: var(--mcp-text-muted);
  font-size: 12px;
  text-align: center;
}

@media (max-width: 900px) {
  .auth-layout { padding: 20px 14px; }
  .auth-shell { max-width: 480px; grid-template-columns: 1fr; border-radius: 22px; }
  .auth-visual { display: none; }
  .auth-panel { padding: 30px 28px 22px; }
  .mobile-brand { display: flex; }
  .auth-form { justify-content: flex-start; }
}
@media (max-width: 480px) {
  .auth-panel { padding: 24px 20px 18px; }
}
</style>