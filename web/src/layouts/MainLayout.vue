<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Modal, message } from 'ant-design-vue'
import {
  UserOutlined, SettingOutlined, LogoutOutlined, KeyOutlined,
  MenuFoldOutlined, MenuUnfoldOutlined,
} from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { MENU, filterMenuByRoles, flattenMenu, type FlatMenuItem } from '@/utils/permission'
import NotificationBell from '@/components/NotificationBell.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

// 响应式：≤1024px 折叠为图标；≤768px 抽屉式
const collapsed = ref(window.innerWidth <= 1024)
const mobileOpen = ref(false)
const isMobile = ref(window.innerWidth <= 768)

function onResize() {
  collapsed.value = window.innerWidth <= 1024
  isMobile.value = window.innerWidth <= 768
  if (window.innerWidth > 768) mobileOpen.value = false
}
onMounted(() => {
  window.addEventListener('resize', onResize)
  // 已登录但信息未加载（刷新场景）
  if (auth.isAuthed() && !auth.loaded) auth.fetchMe()
})
onUnmounted(() => window.removeEventListener('resize', onResize))

// RBAC：按用户角色过滤菜单（admin 全量）
const visibleMenu = computed(() => {
  if (!auth.user) return []
  return filterMenuByRoles(MENU, auth.hasRole('admin'), auth.user.roles)
})

// 当前激活叶子 key（菜单高亮）
const activeKey = computed(() => route.path.slice(1) || 'dashboard')

// 扁平化可见菜单（渲染用）
const flat = computed<FlatMenuItem[]>(() => flattenMenu(visibleMenu.value))

// 按分组聚合（侧边栏分组标题）
const groups = computed(() => {
  const out: { label: string; items: FlatMenuItem[] }[] = []
  for (const item of flat.value) {
    const g = out.find((x) => x.label === item.groupLabel)
    if (g) g.items.push(item)
    else out.push({ label: item.groupLabel ?? '', items: [item] })
  }
  return out
})

// 图标渲染（按需导入常用图标，避免全量打包）
import {
  DashboardOutlined, RocketOutlined, ThunderboltOutlined, CheckCircleOutlined,
  LineChartOutlined, ApartmentOutlined, ApiOutlined, ExperimentOutlined,
  FolderOpenOutlined, DatabaseOutlined, DownloadOutlined, FolderOutlined,
  GithubOutlined, EditOutlined, RobotOutlined, ProjectOutlined,
  FileSearchOutlined, SafetyOutlined, SafetyCertificateOutlined,
} from '@ant-design/icons-vue'

const ICON_MAP: Record<string, Component> = {
  DashboardOutlined, RocketOutlined, ThunderboltOutlined, CheckCircleOutlined,
  LineChartOutlined, ApartmentOutlined, ApiOutlined, ExperimentOutlined,
  FolderOpenOutlined, DatabaseOutlined, DownloadOutlined, FolderOutlined,
  GithubOutlined, EditOutlined, RobotOutlined, ProjectOutlined, KeyOutlined,
  FileSearchOutlined, SafetyOutlined, UserOutlined, SafetyCertificateOutlined,
  SettingOutlined,
}

function iconOf(name: string) {
  return ICON_MAP[name] ?? null
}

function go(key: string) {
  router.push('/' + key)
  mobileOpen.value = false
}

function toggleCollapsed() {
  collapsed.value = !collapsed.value
}

// 无障碍：skip-link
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
      router.push('/login')
    },
  })
}

// 用户下拉菜单点击
function onUserMenuClick({ key }: { key: string }) {
  if (key === 'logout') logout()
}
</script>

<template>
  <a href="#main-content" class="skip-link" @click.prevent="onSkip">跳到主要内容</a>
  <a-layout class="layout">
    <!-- 移动端遮罩 -->
    <div v-if="mobileOpen" class="scrim" @click="mobileOpen = false" />

    <a-drawer
      v-if="isMobile"
      v-model:open="mobileOpen"
      placement="left"
      :width="260"
      :body-style="{ padding: 0, background: 'var(--mcp-sidebar)' }"
      :header="false"
      class="mobile-drawer"
    >
      <div class="sidebar-inner mobile">
        <div class="brand">
          <span class="brand-mark">🖥️</span>
          <span class="brand-text">Mini Compute</span>
        </div>
        <nav>
          <template v-for="g in groups" :key="g.label">
            <div v-if="!collapsed" class="group-label">{{ g.label }}</div>
            <a-menu
              v-for="item in g.items"
              :key="item.key"
              mode="inline"
              :selected-keys="activeKey === item.key ? [item.key] : []"
              @click="go(item.key)"
            >
              <a-menu-item :key="item.key">
                <component :is="iconOf(item.icon)" v-if="iconOf(item.icon)" />
                <span class="mi-label">{{ item.label }}</span>
              </a-menu-item>
            </a-menu>
          </template>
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
          <template v-for="g in groups" :key="g.label">
            <div v-if="!collapsed" class="group-label">{{ g.label }}</div>
            <a-menu
              v-for="item in g.items"
              :key="item.key"
              mode="inline"
              :selected-keys="activeKey === item.key ? [item.key] : []"
              @click="go(item.key)"
            >
              <a-menu-item :key="item.key">
                <component :is="iconOf(item.icon)" v-if="iconOf(item.icon)" />
                <span v-if="!collapsed" class="mi-label">{{ item.label }}</span>
              </a-menu-item>
            </a-menu>
          </template>
        </nav>
      </div>
      <!-- 折叠按钮 -->
      <button v-if="!mobileOpen" class="collapse-btn" :title="collapsed ? '展开' : '折叠'" @click="toggleCollapsed">
        <MenuUnfoldOutlined v-if="collapsed" />
        <MenuFoldOutlined v-else />
      </button>
    </aside>

    <a-layout class="main">
      <a-layout-header class="topbar">
        <button class="menu-btn" aria-label="打开菜单" @click="mobileOpen = true">☰</button>
        <div class="topbar-left">
          <span class="dev-badge" v-if="auth.isDevMode">DEV</span>
          <span class="user-role" v-else>{{ auth.user?.roles?.join(' / ') || '' }}</span>
        </div>
        <div class="topbar-right">
          <NotificationBell />
          <a-dropdown placement="bottomRight" :trigger="['click']" @click="onUserMenuClick">
            <a-button type="text" class="user-btn">
              <template #icon><UserOutlined /></template>
              {{ auth.user?.username || '未登录' }}
            </a-button>
            <template #overlay>
              <a-menu :selectable="false" @click="onUserMenuClick">
                <a-menu-item key="profile" disabled>
                  {{ auth.user?.username }} · {{ auth.user?.roles?.join(', ') }}
                </a-menu-item>
                <a-menu-item-divider />
                <a-menu-item key="logout" danger>
                  <LogoutOutlined /> 退出登录
                </a-menu-item>
              </a-menu>
            </template>
          </a-dropdown>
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
.layout { height: 100vh; display: flex; flex-direction: row; }
.sidebar {
  width: var(--mcp-sidebar-w);
  background: var(--mcp-sidebar);
  transition: width 0.2s ease;
  overflow: hidden;
  flex-shrink: 0;
  position: relative;
}
.sidebar.collapsed { width: var(--mcp-sidebar-w-collapsed); }
.sidebar-inner { height: 100%; display: flex; flex-direction: column; padding: var(--space-3) 0; }
.brand {
  display: flex; align-items: center; gap: 10px;
  padding: var(--space-2) var(--space-4) var(--space-4); color: var(--mcp-white); font-weight: 700; font-size: 15px;
  white-space: nowrap;
}
.brand-mark { font-size: 20px; }
nav { flex: 1; overflow-y: auto; }
:deep(.ant-menu) { background: transparent; border: none; }
:deep(.ant-menu-item) { color: var(--mcp-text-muted); margin: 2px var(--space-2); border-radius: 6px; }
:deep(.ant-menu-item-selected) { background: var(--mcp-sidebar-hover); color: var(--mcp-white); }
.mi-label { font-size: 13px; }
.group-label {
  color: var(--mcp-text-secondary); font-size: 11px; padding: 14px var(--space-4) var(--space-1);
  text-transform: uppercase; letter-spacing: 0.5px; white-space: nowrap;
}
.collapse-btn {
  position: absolute; bottom: var(--space-3); left: 50%; transform: translateX(-50%);
  width: 28px; height: 28px; border: none; border-radius: 50%;
  background: var(--mcp-sidebar-hover); color: var(--mcp-text-muted); cursor: pointer;
  display: flex; align-items: center; justify-content: center;
}
.collapse-btn:hover { background: var(--mcp-sidebar-hover); color: var(--mcp-white); }
.main { min-width: 0; flex: 1; display: flex; flex-direction: column; }
.topbar {
  background: var(--mcp-white); display: flex; align-items: center; gap: var(--space-3);
  padding: 0 var(--space-4); border-bottom: 1px solid var(--mcp-border); height: 56px;
}
.topbar-left { flex: 1; display: flex; align-items: center; gap: var(--space-2); min-width: 0; }
.topbar-right { display: flex; align-items: center; gap: var(--space-1); }
.dev-badge { background: var(--mcp-warning); color: var(--mcp-white); font-size: 10px; padding: 2px 6px; border-radius: 4px; }
.user-role { font-size: 12px; color: var(--mcp-text-muted); }
.user-btn { font-size: 13px; padding: var(--space-1) var(--space-2); }
.menu-btn { display: none; border: none; background: none; font-size: 18px; cursor: pointer; padding: var(--space-1) var(--space-2); }
.content { overflow-y: auto; flex: 1; min-height: 0; }
.scrim { position: fixed; inset: 0; background: var(--mcp-scrim); z-index: var(--z-scrim); }

@media (max-width: 1024px) {
  .sidebar { position: static; }
  .group-label { display: none; }
}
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
  .collapse-btn { display: none; }
}
.fade-enter-active, .fade-leave-active { transition: opacity 0.12s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>
