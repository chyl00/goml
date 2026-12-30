<script setup lang="ts">
// 侧边导航：桌面展开/折叠与移动端抽屉共用；使用真实 RouterLink，保证键盘与屏幕阅读器可用。
// 核心流程按注册表分组直接展示；扩展模块统一收进默认折叠的「扩展模块」分组，不打断主流程。
import { computed, ref, watch, type Component } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import {
  ApiOutlined, AppstoreOutlined, ApartmentOutlined, AuditOutlined, CheckCircleOutlined, CloudServerOutlined, CloseOutlined,
  CodeOutlined, DashboardOutlined, DatabaseOutlined, DownOutlined, DownloadOutlined, EditOutlined,
  ExperimentOutlined, FileSearchOutlined, FolderOpenOutlined, FolderOutlined, GithubOutlined,
  LineChartOutlined, LockOutlined, ProjectOutlined, RobotOutlined, RocketOutlined,
  SafetyCertificateOutlined, SafetyOutlined, SettingOutlined, ThunderboltOutlined, UserOutlined,
} from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { MENU, filterMenuByPermissions, type FlatMenuItem } from '@/shared/auth/permission'
import type { ModuleTier } from '@/shared/modules/registry'

const props = withDefaults(defineProps<{
  collapsed?: boolean
  showClose?: boolean
}>(), {
  collapsed: false,
  showClose: false,
})

defineEmits<{
  (e: 'navigate', key: string): void
  (e: 'close'): void
}>()

const route = useRoute()
const auth = useAuthStore()

const activeKey = computed(() => route.path.split('/')[1] || 'dashboard')

const ICON_MAP: Record<string, Component> = {
  DashboardOutlined, RocketOutlined, ThunderboltOutlined, CheckCircleOutlined,
  LineChartOutlined, ApartmentOutlined, ApiOutlined, ExperimentOutlined,
  AppstoreOutlined, FolderOpenOutlined, DatabaseOutlined, DownloadOutlined, FolderOutlined,
  GithubOutlined, EditOutlined, RobotOutlined, ProjectOutlined, LockOutlined,
  FileSearchOutlined, SafetyOutlined, UserOutlined, SafetyCertificateOutlined,
  SettingOutlined, CodeOutlined, AuditOutlined, CloudServerOutlined,
}

function iconOf(name: string): Component | null {
  return ICON_MAP[name] ?? null
}

interface NavGroup {
  key: string
  label: string
  description?: string
  tier: ModuleTier
  items: FlatMenuItem[]
}

const sections = computed(() => {
  const visible = auth.user ? filterMenuByPermissions(MENU, auth.hasPermission) : []
  const top: FlatMenuItem[] = []
  const groups: NavGroup[] = []
  for (const item of visible) {
    if (item.children?.length) {
      groups.push({
        key: item.key,
        label: item.groupLabel ?? item.label,
        description: item.description,
        tier: item.tier ?? 'core',
        items: item.children.map((c) => ({
          key: c.key,
          label: c.label,
          icon: c.icon,
          permission: c.permission,
          group: item.group,
          groupLabel: item.groupLabel,
          tier: c.tier ?? item.tier ?? 'core',
          description: c.description ?? item.description,
        })),
      })
    } else {
      top.push({
        key: item.key,
        label: item.label,
        icon: item.icon,
        permission: item.permission,
        tier: item.tier ?? 'core',
        description: item.description,
      })
    }
  }
  return {
    top,
    coreGroups: groups.filter((g) => g.tier !== 'extension'),
    extensionGroup: groups.find((g) => g.tier === 'extension'),
  }
})

const extensionsOpen = ref(false)
const extensionKeys = computed(() => new Set((sections.value.extensionGroup?.items ?? []).map((item) => item.key)))

watch(
  [activeKey, () => props.collapsed, extensionKeys],
  ([key, isCollapsed]) => {
    if (isCollapsed) {
      extensionsOpen.value = false
      return
    }
    // 直接访问扩展模块页面（刷新 / 深链）时自动展开，保证当前项可见
    if (extensionKeys.value.has(key)) extensionsOpen.value = true
  },
  { immediate: true },
)

// 从扩展模块回到核心流程时自动收起，避免已离开的扩展分组占用侧栏空间
watch(activeKey, (key, previous) => {
  if (previous && extensionKeys.value.has(previous) && !extensionKeys.value.has(key)) {
    extensionsOpen.value = false
  }
})
</script>

<template>
  <div class="app-nav" :class="{ collapsed }">
    <div class="nav-brand">
      <span class="brand-mark" aria-hidden="true"><CloudServerOutlined /></span>
      <div v-if="!collapsed" class="brand-copy">
        <span class="brand-text">Mini ML Platform</span>
        <span class="brand-sub">ML Workflow Console</span>
      </div>
      <button v-if="showClose" type="button" class="nav-close" aria-label="关闭导航菜单" @click="$emit('close')">
        <CloseOutlined aria-hidden="true" />
      </button>
    </div>

    <nav id="app-sidebar-nav" class="nav-scroll" aria-label="主导航">
      <div v-if="sections.top.length" class="nav-group nav-group-top">
        <ul class="nav-list">
          <li v-for="item in sections.top" :key="item.key">
            <RouterLink
              :to="'/' + item.key"
              class="nav-item"
              :class="{ active: activeKey === item.key }"
              :aria-label="item.label"
              :aria-current="activeKey === item.key ? 'page' : undefined"
              :title="collapsed ? item.label : undefined"
              @click="$emit('navigate', item.key)"
            >
              <component :is="iconOf(item.icon)" v-if="iconOf(item.icon)" class="nav-icon" aria-hidden="true" />
              <span v-if="!collapsed" class="nav-label">{{ item.label }}</span>
            </RouterLink>
          </li>
        </ul>
      </div>
      <div v-for="g in sections.coreGroups" :key="g.key" class="nav-group">
        <div class="nav-group-label" :class="{ 'sr-only': collapsed }">{{ g.label }}</div>
        <ul class="nav-list">
          <li v-for="item in g.items" :key="item.key">
            <RouterLink
              :to="'/' + item.key"
              class="nav-item"
              :class="{ active: activeKey === item.key }"
              :aria-label="item.label"
              :aria-current="activeKey === item.key ? 'page' : undefined"
              :title="collapsed ? item.label : undefined"
              @click="$emit('navigate', item.key)"
            >
              <component :is="iconOf(item.icon)" v-if="iconOf(item.icon)" class="nav-icon" aria-hidden="true" />
              <span v-if="!collapsed" class="nav-label">{{ item.label }}</span>
            </RouterLink>
          </li>
        </ul>
      </div>

      <div v-if="sections.extensionGroup && !collapsed" class="nav-group nav-group-extensions">
        <button
          type="button"
          class="nav-extension-toggle"
          :aria-expanded="extensionsOpen"
          :aria-controls="`nav-extension-${sections.extensionGroup.key}`"
          @click="extensionsOpen = !extensionsOpen"
        >
          <span class="nav-extension-toggle-label">{{ sections.extensionGroup.label }}</span>
          <span class="nav-extension-toggle-meta">
            <span>{{ sections.extensionGroup.items.length }} 项</span>
            <DownOutlined class="nav-extension-arrow" :class="{ open: extensionsOpen }" aria-hidden="true" />
          </span>
        </button>
        <ul v-if="extensionsOpen" :id="`nav-extension-${sections.extensionGroup.key}`" class="nav-list">
          <li v-for="item in sections.extensionGroup.items" :key="item.key">
            <RouterLink
              :to="'/' + item.key"
              class="nav-item"
              :class="{ active: activeKey === item.key }"
              :aria-label="item.label"
              :aria-current="activeKey === item.key ? 'page' : undefined"
              :title="item.description || item.label"
              @click="$emit('navigate', item.key)"
            >
              <component :is="iconOf(item.icon)" v-if="iconOf(item.icon)" class="nav-icon" aria-hidden="true" />
              <span class="nav-label">{{ item.label }}</span>
            </RouterLink>
          </li>
        </ul>
      </div>
    </nav>

    <div v-if="!collapsed" class="nav-footer">
      <div class="nav-footer-dot" aria-hidden="true" />
      <div class="nav-footer-copy">
        <span class="nav-footer-title">核心流程工作台</span>
        <span class="nav-footer-sub">数据 · 训练 · 模型 · 推理</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.app-nav {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: linear-gradient(180deg, #fbfcff 0%, #f8faff 100%);
  color: var(--mcp-sidebar-text);
  border-right: 1px solid var(--mcp-sidebar-border);
  overflow: hidden;
  /* 底部为桌面折叠按钮预留空间，避免按钮覆盖底部卡片 */
  padding-bottom: 48px;
}
.nav-brand {
  height: var(--mcp-topbar-h);
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  padding: 0 18px;
  border-bottom: 1px solid var(--mcp-sidebar-border);
  white-space: nowrap;
}
.app-nav.collapsed .nav-brand { padding: 0; justify-content: center; }
.brand-mark {
  width: 36px;
  height: 36px;
  border-radius: 11px;
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 19px;
  flex-shrink: 0;
  box-shadow: 0 8px 18px -8px rgba(37, 99, 235, 0.65);
}
.brand-copy {
  display: flex;
  flex-direction: column;
  min-width: 0;
  gap: 1px;
}
.brand-text {
  font-size: 15px;
  font-weight: 700;
  letter-spacing: -0.015em;
  color: var(--mcp-sidebar-text-strong);
  overflow: hidden;
  text-overflow: ellipsis;
  line-height: 1.35;
}
.brand-sub {
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--mcp-sidebar-label);
  line-height: 1.35;
}
.nav-close {
  margin-left: auto;
  width: 32px;
  height: 32px;
  border: none;
  border-radius: 9px;
  background: transparent;
  color: var(--mcp-sidebar-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  font-size: var(--font-size-lg);
}
.nav-close:hover { background: var(--mcp-sidebar-hover-bg); color: var(--mcp-sidebar-text-strong); }

.nav-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 10px 0 12px;
  scrollbar-width: thin;
  scrollbar-color: #dbe3ee transparent;
}
.nav-group + .nav-group { margin-top: 4px; }
.nav-group-top { padding-bottom: 2px; }
.nav-group-label {
  padding: 14px 18px 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--mcp-sidebar-label);
  letter-spacing: 0.08em;
  white-space: nowrap;
}
.nav-list {
  list-style: none;
  margin: 0;
  padding: 0 12px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.app-nav.collapsed .nav-list { padding: 0 12px; align-items: center; }

.nav-item {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 40px;
  padding: 0 12px;
  border-radius: 10px;
  color: var(--mcp-sidebar-text);
  text-decoration: none;
  font-size: var(--font-size-base);
  font-weight: 500;
  line-height: 1.5;
  position: relative;
  transition: background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}
.nav-item:hover { background: var(--mcp-sidebar-hover-bg); color: var(--mcp-sidebar-text-strong); }
.nav-item.active {
  background: linear-gradient(90deg, #e8f0ff 0%, #f1f5ff 100%);
  color: var(--mcp-sidebar-active-text);
  font-weight: 600;
  box-shadow: inset 0 0 0 1px rgba(37, 99, 235, 0.1);
}
.nav-item.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 9px;
  bottom: 9px;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--mcp-primary);
}
.nav-icon { font-size: 17px; flex-shrink: 0; opacity: 0.88; }
.nav-item.active .nav-icon { opacity: 1; }
.nav-label {
  min-width: 0;
  display: block;
  line-height: 1.5;
  padding-block: 1px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nav-group-extensions {
  margin-top: 10px;
  padding-top: 2px;
  border-top: 1px solid var(--mcp-sidebar-border);
}
.nav-extension-toggle {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 12px 18px 6px;
  border: none;
  background: transparent;
  color: var(--mcp-sidebar-label);
  font: inherit;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.08em;
  line-height: 1.5;
  white-space: nowrap;
  cursor: pointer;
}
.nav-extension-toggle:hover { color: var(--mcp-sidebar-text-strong); }
.nav-extension-toggle:focus-visible {
  outline: 2px solid var(--mcp-primary);
  outline-offset: -2px;
  border-radius: 8px;
}
.nav-extension-toggle-label { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.nav-extension-toggle-meta {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 10px;
  font-weight: 500;
  letter-spacing: 0;
  color: var(--mcp-sidebar-label);
}
.nav-extension-arrow {
  font-size: 10px;
  transition: transform 0.15s ease;
}
.nav-extension-arrow.open { transform: rotate(180deg); }

.app-nav.collapsed .nav-item { width: 48px; padding: 0; justify-content: center; }
.app-nav.collapsed .nav-group + .nav-group {
  margin-top: 6px;
  padding-top: 6px;
  border-top: 1px solid var(--mcp-sidebar-border);
}
.app-nav.collapsed .nav-item.active::before { top: 8px; bottom: 8px; }

.nav-footer {
  margin: 8px 12px 10px;
  padding: 11px 12px;
  border-radius: 14px;
  background: var(--mcp-hero-gradient);
  border: 1px solid var(--mcp-hero-border);
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}
.nav-footer-dot {
  width: 8px;
  height: 8px;
  border-radius: var(--mcp-radius-pill);
  background: var(--mcp-success-dot);
  box-shadow: 0 0 0 3px var(--mcp-success-alpha-22);
  flex-shrink: 0;
}
.nav-footer-copy { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.nav-footer-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--mcp-text-strong);
  line-height: 1.4;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.nav-footer-sub {
  font-size: 11px;
  color: var(--mcp-text-muted);
  line-height: 1.4;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
