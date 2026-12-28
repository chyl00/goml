<script setup lang="ts">
// 侧边导航：桌面展开/折叠与移动端抽屉共用；使用真实 RouterLink，保证键盘与屏幕阅读器可用。
import { computed, type Component } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import {
  ApiOutlined, AppstoreOutlined, ApartmentOutlined, AuditOutlined, CheckCircleOutlined, CloudServerOutlined, CloseOutlined,
  CodeOutlined, DashboardOutlined, DatabaseOutlined, DownloadOutlined, EditOutlined,
  ExperimentOutlined, FileSearchOutlined, FolderOpenOutlined, FolderOutlined, GithubOutlined,
  KeyOutlined, LineChartOutlined, ProjectOutlined, RobotOutlined, RocketOutlined,
  SafetyCertificateOutlined, SafetyOutlined, SettingOutlined, ThunderboltOutlined, UserOutlined,
} from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { MENU, filterMenuByPermissions, type FlatMenuItem } from '@/shared/auth/permission'

withDefaults(defineProps<{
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
  GithubOutlined, EditOutlined, RobotOutlined, ProjectOutlined, KeyOutlined,
  FileSearchOutlined, SafetyOutlined, UserOutlined, SafetyCertificateOutlined,
  SettingOutlined, CodeOutlined, AuditOutlined,
}

function iconOf(name: string): Component | null {
  return ICON_MAP[name] ?? null
}

const sections = computed(() => {
  const visible = auth.user ? filterMenuByPermissions(MENU, auth.hasPermission) : []
  const top: FlatMenuItem[] = []
  const groups: { label: string; items: FlatMenuItem[] }[] = []
  for (const item of visible) {
    if (item.children?.length) {
      groups.push({
        label: item.groupLabel ?? item.label,
        items: item.children.map((c) => ({
          key: c.key,
          label: c.label,
          icon: c.icon,
          permission: c.permission,
          group: item.group,
          groupLabel: item.groupLabel,
        })),
      })
    } else {
      top.push({ key: item.key, label: item.label, icon: item.icon, permission: item.permission })
    }
  }
  return { top, groups }
})
</script>

<template>
  <div class="app-nav" :class="{ collapsed }">
    <div class="nav-brand">
      <span class="brand-mark" aria-hidden="true"><CloudServerOutlined /></span>
      <div v-if="!collapsed" class="brand-copy">
        <span class="brand-text">Mini ML Platform</span>
        <span class="brand-sub">Model Studio Console</span>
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
      <div v-for="g in sections.groups" :key="g.label" class="nav-group">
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
    </nav>

    <div v-if="!collapsed" class="nav-footer">
      <div class="nav-footer-dot" aria-hidden="true" />
      <div class="nav-footer-copy">
        <span class="nav-footer-title">生产级 MaaS 控制台</span>
        <span class="nav-footer-sub">模型 · 训练 · 推理 · 治理</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.app-nav {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: var(--mcp-sidebar);
  color: var(--mcp-sidebar-text);
  border-right: 1px solid var(--mcp-sidebar-border);
  overflow: hidden;
}
.nav-brand {
  height: var(--mcp-topbar-h);
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  padding: 0 var(--space-4);
  border-bottom: 1px solid var(--mcp-sidebar-border);
  white-space: nowrap;
}
.app-nav.collapsed .nav-brand { padding: 0; justify-content: center; }
.brand-mark {
  width: 34px;
  height: 34px;
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-xl);
  flex-shrink: 0;
  box-shadow: var(--mcp-shadow-card);
}
.brand-copy {
  display: flex;
  flex-direction: column;
  min-width: 0;
  gap: var(--space-0-5);
}
.brand-text {
  font-size: var(--font-size-md);
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--mcp-sidebar-text-strong);
  overflow: hidden;
  text-overflow: ellipsis;
  line-height: 1.2;
}
.brand-sub {
  font-size: var(--font-size-9);
  font-weight: 600;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--mcp-sidebar-label);
  line-height: 1.2;
}
.nav-close {
  margin-left: auto;
  width: 32px;
  height: 32px;
  border: none;
  border-radius: var(--mcp-radius);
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
  padding: var(--space-2) 0 var(--space-4);
  scrollbar-width: thin;
}
.nav-group + .nav-group { margin-top: var(--space-1); }
.nav-group-top { padding-bottom: var(--space-1); }
.nav-group-label {
  padding: var(--space-3) var(--space-4) var(--space-1);
  font-size: var(--font-size-2xs);
  font-weight: 600;
  line-height: 16px;
  color: var(--mcp-sidebar-label);
  letter-spacing: 0.03em;
  white-space: nowrap;
}
.nav-list {
  list-style: none;
  margin: 0;
  padding: 0 var(--space-2);
  display: flex;
  flex-direction: column;
  gap: var(--space-0-5);
}
.app-nav.collapsed .nav-list { padding: 0 var(--space-2); align-items: center; }

.nav-item {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  height: 38px;
  padding: 0 var(--space-3);
  border-radius: var(--mcp-radius);
  color: var(--mcp-sidebar-text);
  text-decoration: none;
  font-size: var(--font-size-base);
  font-weight: 500;
  line-height: 1;
  position: relative;
  transition: background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}
.nav-item:hover { background: var(--mcp-sidebar-hover-bg); color: var(--mcp-sidebar-text-strong); }
.nav-item.active {
  background: var(--mcp-sidebar-active-bg);
  color: var(--mcp-sidebar-active-text);
  font-weight: 600;
  box-shadow: inset 0 0 0 1px var(--mcp-border-indigo-soft);
}
.nav-item.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 8px;
  bottom: 8px;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--mcp-primary);
}
.nav-icon { font-size: var(--font-size-md-plus); flex-shrink: 0; }
.nav-label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.app-nav.collapsed .nav-item { width: 44px; padding: 0; justify-content: center; }
.app-nav.collapsed .nav-group-label { padding: var(--space-2) 0; height: 1px; }
.app-nav.collapsed .nav-item.active::before { top: 7px; bottom: 7px; }

.nav-footer {
  margin: var(--space-2) var(--space-3) var(--space-3);
  padding: var(--space-3);
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-hero-gradient);
  border: 1px solid var(--mcp-hero-border);
  display: flex;
  align-items: center;
  gap: var(--space-2);
}
.nav-footer-dot {
  width: 8px;
  height: 8px;
  border-radius: var(--mcp-radius-pill);
  background: var(--mcp-success-dot);
  box-shadow: 0 0 0 3px var(--mcp-success-alpha-22);
  flex-shrink: 0;
}
.nav-footer-copy { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; }
.nav-footer-title {
  font-size: var(--font-size-2xs);
  font-weight: 600;
  color: var(--mcp-text-strong);
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.nav-footer-sub {
  font-size: var(--font-size-3xs);
  color: var(--mcp-text-muted);
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>