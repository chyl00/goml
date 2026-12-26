<script setup lang="ts">
// 角色权限管理（admin 专属）：角色注册表 + 角色-菜单权限矩阵
import { ref, computed, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import { CheckOutlined } from '@ant-design/icons-vue'
import PageContainer from '@/components/PageContainer.vue'
import { apiGet } from '@/api/endpoints'
import { ApiError } from '@/api/client'
import { MENU } from '@/utils/permission'

interface RoleDef {
  name: string
  description: string
}

const roles = ref<RoleDef[]>([])
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    roles.value = (await apiGet.roles()) as RoleDef[]
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)

// 扁平菜单（权限矩阵行）
const flatMenu = computed(() => {
  const out: { key: string; label: string; group: string }[] = []
  for (const m of MENU) {
    if (m.children) {
      for (const c of m.children) out.push({ key: c.key, label: c.label, group: m.groupLabel ?? m.label })
    } else {
      out.push({ key: m.key, label: m.label, group: m.groupLabel ?? m.label })
    }
  }
  return out
})

// 角色 → 可访问菜单 key 集合（admin 全量）
function allowedKeys(role: string): Set<string> {
  if (role === 'admin') return new Set(flatMenu.value.map((m) => m.key))
  const out = new Set<string>()
  for (const m of flatMenu.value) {
    const item = MENU.flatMap((x) => (x.children ? x.children : [x])).find((f) => f.key === m.key)
    if (item?.roles.includes(role)) out.add(m.key)
  }
  return out
}

function isAllowed(role: string, key: string): boolean {
  return allowedKeys(role).has(key)
}
</script>

<template>
  <PageContainer :loading="loading">
    <div class="toolbar">
      <div>
        <h2 class="page-title">角色权限</h2>
        <p class="page-sub">角色注册表与菜单级权限矩阵（仅管理员可见）</p>
      </div>
    </div>

    <!-- 角色卡片 -->
    <a-row :gutter="16" class="role-cards">
      <a-col v-for="r in roles" :key="r.name" :xs="24" :sm="12" :lg="8">
        <a-card size="small">
          <div class="role-head">
            <a-tag color="blue">{{ r.name }}</a-tag>
          </div>
          <p class="role-desc">{{ r.description }}</p>
          <div class="role-stat">{{ allowedKeys(r.name).size }} 个菜单可访问</div>
        </a-card>
      </a-col>
    </a-row>

    <!-- 权限矩阵 -->
    <h3 class="matrix-title">菜单权限矩阵</h3>
    <div class="matrix-wrap">
      <table class="matrix">
        <thead>
          <tr>
            <th>菜单</th>
            <th v-for="r in roles" :key="r.name">{{ r.name }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="m in flatMenu" :key="m.key">
            <td class="menu-cell">
              <div class="menu-label">{{ m.label }}</div>
              <div class="menu-group">{{ m.group }}</div>
            </td>
            <td v-for="r in roles" :key="r.name" class="check-cell">
              <CheckOutlined v-if="isAllowed(r.name, m.key)" class="checked" />
              <span v-else class="cross">—</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </PageContainer>
</template>

<style scoped>
.toolbar {
  margin-bottom: var(--space-4);
}
.page-title {
  font-size: 18px;
  font-weight: 600;
  margin: 0;
}
.page-sub {
  font-size: 13px;
  color: var(--mcp-text-muted);
  margin: var(--space-1) 0 0;
}
.role-cards {
  margin-bottom: var(--space-6);
}
.role-head {
  margin-bottom: var(--space-2);
}
.role-desc {
  font-size: 13px;
  color: #475569;
  margin: 0 0 var(--space-3);
  min-height: 40px;
}
.role-stat {
  font-size: 12px;
  color: var(--mcp-primary);
  font-weight: 500;
}
.matrix-title {
  font-size: 15px;
  font-weight: 600;
  margin: 0 0 var(--space-3);
}
.matrix-wrap {
  overflow-x: auto;
}
.matrix {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}
.matrix th, .matrix td {
  border: 1px solid var(--mcp-border);
  padding: var(--space-2) var(--space-3);
  text-align: center;
}
.matrix th {
  background: var(--mcp-code-bg);
  font-weight: 600;
  color: #475569;
  white-space: nowrap;
}
.menu-cell {
  text-align: left !important;
  min-width: 160px;
}
.menu-label {
  font-weight: 500;
  color: var(--mcp-text);
}
.menu-group {
  font-size: 11px;
  color: var(--mcp-text-muted);
  margin-top: 2px;
}
.checked {
  color: var(--mcp-success);
  font-size: 14px;
}
.cross {
  color: var(--mcp-border);
}

@media (max-width: 768px) {
  .matrix-wrap {
    font-size: 12px;
  }
}
</style>
