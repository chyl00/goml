<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  LogoutOutlined, MenuFoldOutlined, MenuOutlined, MenuUnfoldOutlined, UserOutlined,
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

// 路由切换：关闭移动端抽屉、同步读屏播报，并把焦点移到主内容区（SPA 可访问性）
watch(() => route.path, async () => {
  mobileOpen.value = false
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

const roleText = computed(() => {
  if (auth.isDevMode) return 'DEV'
  const roles = auth.user?.roles ?? []
  return roles.length ? roles.join(' / ') : ''
})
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
      :width="272"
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
        <div class="topbar-heading">
          <h1 class="topbar-title">{{ route.meta.title || '工作台' }}</h1>
          <span v-if="roleText" class="role-badge" :class="{ dev: auth.isDevMode }">{{ roleText }}</span>
        </div>
        <div class="topbar-right">
          <NotificationBell />
          <div ref="userMenuWrap" class="user-menu-wrap">
            <button
              type="button"
              class="user-btn"
              :aria-label="`账号菜单：${auth.user?.username || '未登录'}`"
              aria-haspopup="menu"
              :aria-expanded="userMenuOpen"
              aria-controls="user-menu-panel"
              @click="userMenuOpen = !userMenuOpen"
            >
              <UserOutlined aria-hidden="true" />
              <span class="user-name">{{ auth.user?.username || '未登录' }}</span>
            </button>
            <div v-if="userMenuOpen" id="user-menu-panel" class="user-pop" role="menu" aria-label="账号菜单">
              <div class="user-meta" role="presentation">
                {{ auth.user?.username }} · {{ auth.user?.roles?.join(', ') }}
              </div>
              <button type="button" class="user-menu-item danger" role="menuitem" @click="logout">
                <LogoutOutlined aria-hidden="true" /> 退出登录
              </button>
            </div>
          </div>
        </div>
      </header>

      <main id="main-content" class="content" tabindex="-1">
        <Breadcrumb />
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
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
.sidebar-inner :deep(.nav-scroll) { padding-bottom: var(--space-13); }
.sidebar-inner :deep(.app-nav:not(.collapsed)) { padding-bottom: var(--space-12); }
.collapse-btn {
  position: absolute;
  bottom: var(--space-2);
  left: 50%;
  transform: translateX(-50%);
  width: 34px;
  height: 34px;
  border: 1px solid var(--mcp-sidebar-border);
  border-radius: var(--mcp-radius);
  background: var(--mcp-surface);
  color: var(--mcp-sidebar-text);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-md);
  box-shadow: var(--mcp-shadow-card);
}
.collapse-btn:hover { background: var(--mcp-sidebar-hover-bg); color: var(--mcp-primary); }

.app-main { min-width: 0; flex: 1; display: flex; flex-direction: column; min-height: 0; }
.topbar {
  height: var(--mcp-topbar-h);
  flex-shrink: 0;
  background: var(--mcp-topbar-surface);
  backdrop-filter: blur(var(--mcp-backdrop-blur));
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: 0 var(--space-5);
  border-bottom: 1px solid var(--mcp-border);
}
.topbar-heading { flex: 1; display: flex; align-items: center; gap: var(--space-2-5); min-width: 0; }
.topbar-title {
  margin: 0;
  font-size: var(--font-size-md-plus);
  font-weight: 600;
  color: var(--mcp-text-strong);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.role-badge {
  flex-shrink: 0;
  font-size: var(--font-size-2xs);
  line-height: 18px;
  padding: 0 var(--space-1-75);
  border-radius: 9px;
  background: var(--mcp-surface-hover);
  color: var(--mcp-text-secondary);
  border: 1px solid var(--mcp-border);
  white-space: nowrap;
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.role-badge.dev { background: var(--mcp-warning-bg); color: var(--mcp-warning-dark); border-color: var(--mcp-warning-border); font-weight: 600; }
.topbar-right { display: flex; align-items: center; gap: var(--space-1); flex-shrink: 0; }
.user-menu-wrap { position: relative; }
.user-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  height: 36px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: var(--mcp-text);
  font-size: var(--font-size-base);
  padding: var(--space-1) var(--space-2);
  max-width: 200px;
  cursor: pointer;
}
.user-btn:hover { background: var(--mcp-surface-hover); }
.user-pop {
  position: absolute;
  right: 0;
  top: calc(100% + 6px);
  z-index: 1200;
  min-width: 180px;
  background: var(--mcp-surface, var(--mcp-white));
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius, 8px);
  box-shadow: var(--shadow-2);
  padding: var(--space-1-5);
}
.user-meta {
  padding: var(--space-1-5) var(--space-2-5);
  font-size: var(--font-size-xs);
  color: var(--mcp-text-soft);
  border-bottom: 1px solid var(--mcp-border-soft);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 220px;
}
.user-menu-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-2) var(--space-2-5);
  margin-top: var(--space-1);
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--mcp-danger-strong);
  font-size: var(--font-size-base);
  text-align: left;
  cursor: pointer;
}
.user-menu-item:hover { background: var(--mcp-danger-soft); }
.user-name { max-width: 120px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; display: inline-block; vertical-align: bottom; }
.menu-btn {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  border: 1px solid var(--mcp-border);
  border-radius: 8px;
  background: var(--mcp-surface);
  color: var(--mcp-text);
  font-size: var(--font-size-lg);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.content { flex: 1; min-height: 0; overflow-y: auto; overflow-x: hidden; }
.content:focus { outline: none; }

:global(.app-nav-drawer .ant-drawer-body) {
  padding: 0 !important;
  overflow: hidden;
  background: var(--mcp-sidebar);
}

@media (max-width: 1024px) {
  .topbar { padding: 0 var(--space-4); }
}

@media (max-width: 768px) {
  .topbar { padding: 0 var(--space-3); gap: var(--space-2); }
  .topbar-title { font-size: var(--font-size-md-plus); }
  .role-badge { display: none; }
  .user-name { max-width: 72px; }
  .user-btn { padding: var(--space-1) var(--space-1-5); }
}
</style>