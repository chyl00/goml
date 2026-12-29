<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  DownOutlined, LogoutOutlined, MenuFoldOutlined, MenuOutlined, MenuUnfoldOutlined,
} from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { viewportMode, type ViewportMode } from '@/shared/utils/responsive'
import message from '@/shared/utils/message'
import NotificationBell from './NotificationBell.vue'
import Breadcrumb from '@/shared/components/Breadcrumb.vue'

// 侧栏导航包含全部菜单图标，异步加载避免移动端首屏下载图标集合；
// 移动端抽屉与其中的 AppNav 仅在首次打开菜单后才加载。
const AppNav = defineAsyncComponent(() => import('./AppNav.vue'))
const AppNavDrawer = defineAsyncComponent(() => import('./MobileNavDrawer.vue'))
const drawerMounted = ref(false)
const userMenuOpen = ref(false)
const userMenuWrap = ref<HTMLElement | null>(null)

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const viewport = ref<ViewportMode>(viewportMode(window.innerWidth))
const collapsed = ref(window.innerWidth <= 1024)
const mobileOpen = ref(false)
const announcement = ref('')
const isMobile = computed(() => viewport.value === 'mobile')

const usernameText = computed(() => auth.user?.username || '未登录')
const userInitial = computed(() => (auth.user?.username || '?').slice(0, 1).toUpperCase())
const roleText = computed(() => {
  if (auth.isDevMode) return 'DEV'
  const roles = auth.user?.roles ?? []
  return roles.length ? roles.join(' / ') : ''
})

function onResize() {
  const nextWidth = window.innerWidth
  const nextMode = viewportMode(nextWidth)
  if (nextMode !== viewport.value) {
    viewport.value = nextMode
    collapsed.value = nextMode !== 'desktop'
  }
  if (nextWidth > 768) mobileOpen.value = false
}

onMounted(() => {
  window.addEventListener('resize', onResize, { passive: true })
  document.addEventListener('pointerdown', onDocPointerDown, true)
  document.addEventListener('keydown', onDocKeydown)
  if (auth.isAuthed() && !auth.loaded) {
    auth.fetchMe().catch(() => {
      // 路由守卫负责失效跳转；这里兜底避免未处理的 Promise 拒绝
    })
  }
})
onUnmounted(() => {
  window.removeEventListener('resize', onResize)
  document.removeEventListener('pointerdown', onDocPointerDown, true)
  document.removeEventListener('keydown', onDocKeydown)
})

function onDocPointerDown(e: Event) {
  if (userMenuOpen.value && userMenuWrap.value && !userMenuWrap.value.contains(e.target as Node)) {
    userMenuOpen.value = false
  }
}

function onDocKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && userMenuOpen.value) {
    userMenuOpen.value = false
    userMenuWrap.value?.querySelector<HTMLElement>('.user-btn')?.focus()
  }
}

// 路由切换：关闭移动端抽屉与用户菜单、同步读屏播报，并把焦点移到主内容区（SPA 可访问性）
watch(() => route.path, async () => {
  mobileOpen.value = false
  userMenuOpen.value = false
  const title = route.meta.title || '页面'
  announcement.value = `${title} 已加载`
  await nextTick()
  document.getElementById('main-content')?.focus({ preventScroll: true })
})

function focusMain() {
  document.getElementById('main-content')?.focus()
}

function toggleCollapsed() {
  collapsed.value = !collapsed.value
}

function openMobileNav() {
  drawerMounted.value = true
  mobileOpen.value = true
}

async function logout() {
  userMenuOpen.value = false
  const { default: Modal } = await import('ant-design-vue/es/modal')
  Modal.confirm({
    title: '退出登录',
    content: '确定要退出当前账号吗？',
    okText: '退出',
    cancelText: '取消',
    onOk: () => {
      auth.logout()
      message.success('已退出')
      router.push('/login')
    },
  })
}
</script>

<template>
  <a href="#main-content" class="skip-link" @click.prevent="focusMain">跳到主要内容</a>
  <div class="app-shell">
    <!-- 桌面 / 平板：固定侧栏（1024 自动折叠为图标） -->
    <aside v-if="!isMobile" class="sidebar" :class="{ collapsed }" aria-label="侧边导航">
      <div class="sidebar-inner">
        <AppNav :collapsed="collapsed" />
        <button
          type="button"
          class="collapse-btn"
          :aria-label="collapsed ? '展开侧边导航' : '折叠侧边导航'"
          :aria-expanded="!collapsed"
          aria-controls="app-sidebar-nav"
          :title="collapsed ? '展开侧边导航' : '折叠侧边导航'"
          @click="toggleCollapsed"
        >
          <MenuUnfoldOutlined v-if="collapsed" aria-hidden="true" />
          <MenuFoldOutlined v-else aria-hidden="true" />
        </button>
      </div>
    </aside>

    <!-- 移动端：抽屉式导航（首次点击菜单后再挂载，避免首屏加载 Drawer 运行时） -->
    <AppNavDrawer
      v-if="isMobile && drawerMounted"
      v-model:open="mobileOpen"
      :width="280"
    />

    <div class="app-main">
      <header class="topbar">
        <button
          v-if="isMobile"
          type="button"
          class="menu-btn"
          aria-label="打开导航菜单"
          :aria-expanded="mobileOpen"
          aria-controls="app-sidebar-nav"
          @click="openMobileNav"
        >
          <MenuOutlined aria-hidden="true" />
        </button>
        <div class="topbar-context">
          <Breadcrumb />
        </div>
        <div class="topbar-right">
          <NotificationBell />
          <span class="topbar-divider" aria-hidden="true" />
          <div ref="userMenuWrap" class="user-menu-wrap">
            <button
              type="button"
              class="user-btn"
              :aria-label="`账号菜单：${usernameText}`"
              aria-haspopup="menu"
              :aria-expanded="userMenuOpen"
              aria-controls="user-menu-panel"
              @click="userMenuOpen = !userMenuOpen"
            >
              <span class="user-avatar" aria-hidden="true">{{ userInitial }}</span>
              <span class="user-copy">
                <span class="user-name">{{ usernameText }}</span>
                <span v-if="roleText" class="user-role">{{ roleText }}</span>
              </span>
              <DownOutlined class="user-caret" aria-hidden="true" />
            </button>
            <div v-if="userMenuOpen" id="user-menu-panel" class="user-pop" role="menu" aria-label="账号菜单">
              <div class="user-pop-head" role="presentation">
                <span class="user-pop-avatar" aria-hidden="true">{{ userInitial }}</span>
                <div class="user-pop-meta">
                  <strong>{{ usernameText }}</strong>
                  <span>{{ roleText || '已登录' }}</span>
                </div>
              </div>
              <button type="button" class="user-menu-item danger" role="menuitem" @click="logout">
                <LogoutOutlined aria-hidden="true" /> 退出登录
              </button>
            </div>
          </div>
        </div>
      </header>

      <main id="main-content" class="content" tabindex="-1">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <!-- 仅缓存代码编辑器：切菜单再回来保留未保存标签、运行面板与 AI 对话上下文；其他列表页保持实时刷新 -->
            <keep-alive :include="['IdeView']">
              <component :is="Component" />
            </keep-alive>
          </transition>
        </router-view>
        <div class="sr-only" role="status" aria-live="polite" aria-atomic="true">{{ announcement }}</div>
      </main>
    </div>
  </div>
</template>

<style scoped>
.app-shell {
  height: 100vh;
  height: 100dvh;
  display: flex;
  overflow: hidden;
  background: var(--mcp-bg);
}
.sidebar {
  width: var(--mcp-sidebar-w);
  flex-shrink: 0;
  transition: width 0.18s ease;
  overflow: hidden;
}
.sidebar.collapsed { width: var(--mcp-sidebar-w-collapsed); }
.sidebar-inner { height: 100%; position: relative; display: flex; flex-direction: column; }
.collapse-btn {
  position: absolute;
  bottom: 8px;
  left: 50%;
  transform: translateX(-50%);
  width: 34px;
  height: 34px;
  border: 1px solid var(--mcp-sidebar-border);
  border-radius: 10px;
  background: var(--mcp-surface);
  color: var(--mcp-sidebar-text);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-md);
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}
.collapse-btn:hover { background: var(--mcp-sidebar-hover-bg); color: var(--mcp-primary); border-color: var(--mcp-primary-border-soft); }

.app-main { min-width: 0; flex: 1; display: flex; flex-direction: column; min-height: 0; }
.topbar {
  position: relative;
  z-index: 100;
  height: var(--mcp-topbar-h);
  flex-shrink: 0;
  background: var(--mcp-topbar-surface);
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: 0 var(--space-6);
  border-bottom: 1px solid var(--mcp-border);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
}
.topbar-context { flex: 1; min-width: 0; display: flex; align-items: center; }
.topbar-right { display: flex; align-items: center; gap: var(--space-1); flex-shrink: 0; }
.topbar-divider { width: 1px; height: 22px; margin: 0 var(--space-2); background: var(--mcp-border); flex-shrink: 0; }
.user-menu-wrap { position: relative; }
.user-btn {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  height: 44px;
  max-width: 216px;
  padding: 4px 8px 4px 6px;
  border: none;
  border-radius: 12px;
  background: transparent;
  color: var(--mcp-text);
  cursor: pointer;
  transition: background 0.15s ease;
}
.user-btn:hover,
.user-btn[aria-expanded='true'] { background: var(--mcp-surface-hover); }
.user-avatar {
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  font-size: 13px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  box-shadow: 0 4px 10px -4px rgba(37, 99, 235, 0.5);
}
.user-copy { display: flex; flex-direction: column; align-items: flex-start; justify-content: center; gap: 1px; min-width: 0; line-height: 1.3; }
.user-name {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--mcp-text-strong);
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.35;
}
.user-role {
  font-size: 11px;
  color: var(--mcp-text-muted);
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.35;
}
.user-caret { font-size: 10px; color: #94a3b8; flex-shrink: 0; transition: transform 0.15s ease; }
.user-btn[aria-expanded='true'] .user-caret { transform: rotate(180deg); }
.user-pop {
  position: absolute;
  right: 0;
  top: calc(100% + 8px);
  z-index: 1200;
  min-width: 228px;
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: 14px;
  box-shadow: var(--mcp-shadow-float);
  padding: 8px;
}
.user-pop-head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 8px 12px;
  margin-bottom: 6px;
  border-bottom: 1px solid var(--mcp-border-soft);
}
.user-pop-avatar {
  width: 36px;
  height: 36px;
  border-radius: 11px;
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  font-size: 14px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.user-pop-meta { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.user-pop-meta strong { font-size: 14px; font-weight: 600; color: var(--mcp-text-strong); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 160px; }
.user-pop-meta span { font-size: 12px; color: var(--mcp-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 160px; }
.user-menu-item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 9px 10px;
  border: none;
  border-radius: 9px;
  background: transparent;
  color: var(--mcp-danger-strong);
  font-size: 13.5px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}
.user-menu-item:hover { background: var(--mcp-danger-soft); }
.menu-btn {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  border: 1px solid var(--mcp-border);
  border-radius: 10px;
  background: var(--mcp-surface);
  color: var(--mcp-text);
  font-size: 16px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.content {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  background:
    radial-gradient(900px 420px at 88% -8%, rgba(99, 102, 241, 0.07), transparent 62%),
    radial-gradient(720px 380px at 8% 0%, rgba(37, 99, 235, 0.055), transparent 60%),
    var(--mcp-bg);
}
.content:focus { outline: none; }

:global(.app-nav-drawer .ant-drawer-body) {
  padding: 0 !important;
  overflow: hidden;
  background: var(--mcp-sidebar);
}
:global(.app-nav-drawer .app-nav) { padding-bottom: 0 !important; }

@media (max-width: 1024px) {
  .topbar { padding: 0 var(--space-4); }
}

@media (max-width: 768px) {
  .topbar { padding: 0 var(--space-3); gap: var(--space-2); }
  .topbar-divider { display: none; }
  .user-btn { padding: 2px; height: 36px; border-radius: 10px; }
  .user-copy, .user-caret { display: none; }
  .user-avatar { width: 32px; height: 32px; }
}
</style>