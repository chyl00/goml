<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Modal, message } from 'ant-design-vue'
import { useAuthStore } from '@/stores/auth'
import { MENU } from '@/router'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

// 响应式：≤1024px 折叠为图标；≤768px 抽屉式（由 mobile-open 控制）
const collapsed = ref(window.innerWidth <= 1024)
const mobileOpen = ref(false)

function onResize() {
  collapsed.value = window.innerWidth <= 1024
  if (window.innerWidth > 768) mobileOpen.value = false
}

window.addEventListener('resize', onResize)

// 当前激活叶子 key（用于菜单高亮）
const activeKey = computed(() => route.path.slice(1) || 'dashboard')

// 扁平化菜单用于渲染
interface FlatItem { key: string; label: string; icon: string; group?: string }
const flat = computed<FlatItem[]>(() => {
  const out: FlatItem[] = []
  for (const g of MENU) {
    if (g.children) for (const c of g.children) out.push({ ...c, group: g.label })
    else out.push({ ...g })
  }
  return out
})

const icons: Record<string, string> = {
  DashboardOutlined: '📊', RocketOutlined: '🚀', ThunderboltOutlined: '⚡',
  CheckCircleOutlined: '✅', LineChartOutlined: '📈', ApartmentOutlined: '🧬',
  ApiOutlined: '🔌', ExperimentOutlined: '🧪', FolderOpenOutlined: '📁',
  DatabaseOutlined: '🗄️', DownloadOutlined: '📦', FolderOutlined: '📂',
  GithubOutlined: '🐙', EditOutlined: '✏️', RobotOutlined: '🤖',
  ProjectOutlined: '📋', KeyOutlined: '🔑', FileSearchOutlined: '🔍',
  SafetyOutlined: '🛡️',
}

function go(key: string) {
  router.push('/' + key)
  mobileOpen.value = false
}

// 无障碍：skip-link 点击后焦点移入主内容区
function onSkip(e: MouseEvent) {
  e.preventDefault()
  document.getElementById('main-content')?.focus()
}

function logout() {
  Modal.confirm({
    title: '退出登录',
    content: '确定要退出当前账号吗？',
    okText: '退出',
    cancelText: '取消',
    onOk: () => {
      auth.logout()
      message.success('已退出')
      router.push('/dashboard')
    },
  })
}
</script>

<template>
  <a
    href="#main-content"
    class="skip-link"
    @click.prevent="onSkip"
  >跳到主要内容</a>
  <a-layout class="layout">
    <!-- 移动端遮罩 -->
    <div v-if="mobileOpen" class="scrim" @click="mobileOpen = false" />

    <a-drawer
      v-model:open="mobileOpen"
      placement="left"
      :width="260"
      :body-style="{ padding: 0, background: 'var(--mcp-sidebar)' }"
      :header="false"
      class="mobile-drawer"
    >
      <div class="sidebar-inner mobile">
        <div class="brand">🖥️ MCP</div>
        <nav>
          <a-menu
            v-for="item in flat"
            :key="item.key"
            mode="inline"
            :class="{ active: activeKey === item.key }"
            @click="go(item.key)"
          >
            <a-menu-item :key="item.key">
              <span class="mi-icon">{{ icons[item.icon] }}</span>
              <span class="mi-label">{{ item.label }}</span>
            </a-menu-item>
          </a-menu>
        </nav>
      </div>
    </a-drawer>

    <aside class="sidebar" :class="{ collapsed, 'mobile-open': mobileOpen }">
      <div class="sidebar-inner">
        <div class="brand">
          <span class="brand-mark">🖥️</span>
          <span v-if="!collapsed" class="brand-text">Mini Compute</span>
        </div>
        <nav>
          <template v-for="g in MENU" :key="g.key">
            <div v-if="g.children && !collapsed" class="group-label">{{ g.label }}</div>
            <a-menu
              v-for="item in g.children ? g.children : [g]"
              :key="item.key"
              mode="inline"
              :class="{ active: activeKey === item.key }"
              @click="go(item.key)"
            >
              <a-menu-item :key="item.key">
                <span class="mi-icon">{{ icons[item.icon] }}</span>
                <span v-if="!collapsed" class="mi-label">{{ item.label }}</span>
              </a-menu-item>
            </a-menu>
          </template>
        </nav>
      </div>
    </aside>

    <a-layout class="main">
      <a-layout-header class="topbar">
        <button class="menu-btn" aria-label="打开菜单" @click="mobileOpen = true">☰</button>
        <h1 class="page-title">{{ route.meta.title }}</h1>
        <div class="topbar-right">
          <span v-if="auth.isDevMode" class="dev-badge">DEV</span>
          <a-button size="small" @click="router.go(0)">刷新</a-button>
          <a-button size="small" danger @click="logout">退出</a-button>
        </div>
      </a-layout-header>
      <a-layout-content id="main-content" class="content" tabindex="-1">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </a-layout-content>
    </a-layout>
  </a-layout>
</template>

<style scoped>
.layout { height: 100vh; }
.sidebar {
  width: var(--mcp-sidebar-w);
  background: var(--mcp-sidebar);
  transition: width 0.2s ease;
  overflow: hidden;
  flex-shrink: 0;
}
.sidebar.collapsed { width: var(--mcp-sidebar-w-collapsed); }
.sidebar-inner { height: 100%; display: flex; flex-direction: column; padding: 12px 0; }
.brand {
  display: flex; align-items: center; gap: 10px;
  padding: 8px 16px 16px; color: #fff; font-weight: 700; font-size: 15px;
  white-space: nowrap;
}
.brand-mark { font-size: 20px; }
nav { flex: 1; overflow-y: auto; }
:deep(.ant-menu) { background: transparent; border: none; }
:deep(.ant-menu-item) { color: #94a3b8; margin: 2px 8px; border-radius: 6px; }
:deep(.ant-menu-item-selected) { background: var(--mcp-sidebar-hover); color: #fff; }
.mi-icon { display: inline-block; width: 20px; text-align: center; }
.group-label {
  color: #64748b; font-size: 11px; padding: 14px 16px 4px;
  text-transform: uppercase; letter-spacing: 0.5px; white-space: nowrap;
}
.main { min-width: 0; }
.topbar {
  background: #fff; display: flex; align-items: center; gap: 12px;
  padding: 0 16px; border-bottom: 1px solid var(--mcp-border); height: 56px;
}
.page-title { font-size: 16px; font-weight: 600; margin: 0; flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.topbar-right { display: flex; align-items: center; gap: 8px; }
.menu-btn { display: none; border: none; background: none; font-size: 18px; cursor: pointer; padding: 4px 8px; }
.dev-badge { background: var(--mcp-warning); color: #fff; font-size: 10px; padding: 2px 6px; border-radius: 4px; }
.content { overflow-y: auto; }
.scrim { position: fixed; inset: 0; background: rgba(0,0,0,0.4); z-index: 999; }

/* 平板：折叠侧边栏为图标 */
@media (max-width: 1024px) {
  .sidebar { position: static; }
  .group-label { display: none; }
}
/* 移动端：侧边栏抽屉化 */
@media (max-width: 768px) {
  .sidebar {
    position: fixed; left: 0; top: 0; bottom: 0; z-index: 1000;
    transform: translateX(-100%);
    width: var(--mcp-sidebar-w) !important;
    transition: transform 0.25s ease;
  }
  .sidebar.mobile-open { transform: translateX(0); }
  .sidebar.collapsed { width: var(--mcp-sidebar-w) !important; }
  .menu-btn { display: inline-block; }
}
.fade-enter-active, .fade-leave-active { transition: opacity 0.12s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>
