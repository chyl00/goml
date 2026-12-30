<script setup lang="ts">
// 侧边导航：桌面展开/折叠与移动端抽屉共用；使用真实 RouterLink，保证键盘与屏幕阅读器可用。
import { computed, type Component } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import {
  ApiOutlined, AppstoreOutlined, ApartmentOutlined, AuditOutlined, CheckCircleOutlined, CloudServerOutlined, CloseOutlined,
  CodeOutlined, DashboardOutlined, DatabaseOutlined, DownloadOutlined, EditOutlined,
  ExperimentOutlined, FileSearchOutlined, FolderOpenOutlined, FolderOutlined, GithubOutlined,
  LineChartOutlined, LockOutlined, ProjectOutlined, RobotOutlined, RocketOutlined,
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
  GithubOutlined, EditOutlined, RobotOutlined, ProjectOutlined, LockOutlined,
  FileSearchOutlined, SafetyOutlined, UserOutlined, SafetyCertificateOutlined,
  SettingOutlined, CodeOutlined, AuditOutlined, CloudServerOutlined,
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
        <span class="brand-sub">MaaS Console</span>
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