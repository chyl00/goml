<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import { AppstoreOutlined, CodeOutlined, DeleteOutlined, EditOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import type { Workspace } from '@/shared/types'
import { useList, useConfirm } from '@/shared/composables/useCrud'
import { genId } from '@/shared/utils/id'
import { getErrorMessage } from '@/shared/utils/error'

const router = useRouter()
const { loading, data, reload } = useList<Workspace>(apiGet.workspaces)
const confirm = useConfirm()

function parseObject(value: unknown): Record<string, unknown> {
  if (!value) return {}
  if (typeof value === 'string') {
    try {
      const parsed = JSON.parse(value)
      return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {}
    } catch {
      return {}
    }
  }
  return typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {}
}

function fmtTime(iso?: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

const pythonOptions = ['3.9', '3.10', '3.11', '3.12'].map((v) => ({ value: v, label: `Python ${v}` }))
const cudaOptions = ['', '11.8', '12.1', '12.4', '12.8'].map((v) => ({ value: v, label: v ? `CUDA ${v}` : '不指定' }))

interface EnvRow {
  key: string
  value: string
}

const modal = reactive({
  open: false,
  editing: false,
  submitting: false,
  error: '',
  name: '',
  description: '',
  pythonVersion: '3.11',
  cudaVersion: '',
  envRows: [] as EnvRow[],
  otherConfig: '{}',
})
const editingId = ref('')

function resetForm() {
  modal.error = ''
  modal.name = ''
  modal.description = ''
  modal.pythonVersion = '3.11'
  modal.cudaVersion = ''
  modal.envRows = []
  modal.otherConfig = '{}'
}

function openCreate() {
  editingId.value = ''
  modal.editing = false
  resetForm()
  modal.open = true
}

function openEdit(ws: Workspace) {
  editingId.value = String(ws.id)
  modal.editing = true
  modal.name = ws.name || ''
  modal.description = ws.description || ''
  const o = parseObject(ws.config)
  modal.pythonVersion = o.pythonVersion ? String(o.pythonVersion) : ''
  modal.cudaVersion = o.cudaVersion ? String(o.cudaVersion) : ''
  const env = parseObject(o.env)
  modal.envRows = Object.entries(env).map(([key, value]) => ({ key, value: String(value) }))
  const rest: Record<string, unknown> = { ...o }
  for (const key of ['pythonVersion', 'cudaVersion', 'env']) delete rest[key]
  modal.otherConfig = JSON.stringify(rest, null, 2)
  modal.error = ''
  modal.open = true
}

function addEnvRow() {
  modal.envRows.push({ key: '', value: '' })
}

function removeEnvRow(index: number) {
  modal.envRows.splice(index, 1)
}

function buildConfig(): Record<string, unknown> {
  let rest: Record<string, unknown> = {}
  const rawOther = modal.otherConfig.trim()
  if (rawOther && rawOther !== '{}') {
    let parsed: unknown
    try {
      parsed = JSON.parse(rawOther)
    } catch {
      throw new Error('其它配置不是合法 JSON')
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('其它配置必须是 JSON 对象')
    }
    rest = parsed as Record<string, unknown>
  }
  const config: Record<string, unknown> = { ...rest }
  if (modal.pythonVersion) config.pythonVersion = modal.pythonVersion
  if (modal.cudaVersion) config.cudaVersion = modal.cudaVersion
  const env: Record<string, string> = {}
  for (const row of modal.envRows) {
    const key = row.key.trim()
    if (!key) continue
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) throw new Error(`环境变量名「${key}」不合法`)
    env[key] = row.value
  }
  if (Object.keys(env).length) config.env = env
  return config
}

async function submit() {
  if (modal.submitting) return
  const name = modal.name.trim()
  if (!name) {
    modal.error = '请填写工作空间名称'
    return
  }
  let config: Record<string, unknown>
  try {
    config = buildConfig()
  } catch (e) {
    modal.error = getErrorMessage(e, '配置格式错误')
    return
  }
  modal.submitting = true
  modal.error = ''
  try {
    if (modal.editing) {
      await apiPut.updateWorkspace(editingId.value, {
        name,
        description: modal.description.trim(),
        config,
      })
      message.success('工作空间已更新')
    } else {
      await apiPost.createWorkspace({
        id: genId('ws'),
        name,
        description: modal.description.trim(),
        config,
      })
      message.success('工作空间已创建')
    }
    modal.open = false
    await reload()
  } catch (e) {
    modal.error = getErrorMessage(e, '保存失败')
  } finally {
    modal.submitting = false
  }
}

function remove(ws: Workspace) {
  confirm(
    '删除工作空间',
    `确定删除工作空间「${ws.name || ws.id}」吗？其下所有代码仓库、文件、提交历史与实验运行记录将一并删除，且不可恢复。`,
    async () => {
      try {
        await apiDel.deleteWorkspace(String(ws.id))
        await reload()
      } catch (e) {
        message.error(getErrorMessage(e, '删除失败'))
        throw e
      }
    },
  )
}

function openRepos(ws: Workspace) {
  router.push({ path: '/repos', query: { ws: String(ws.id) } })
}

function configChips(ws: Workspace): string[] {
  const o = parseObject(ws.config)
  const chips: string[] = []
  if (o.pythonVersion) chips.push(`Python ${String(o.pythonVersion)}`)
  if (o.cudaVersion) chips.push(`CUDA ${String(o.cudaVersion)}`)
  const env = parseObject(o.env)
  if (Object.keys(env).length) chips.push(`${Object.keys(env).length} 个环境变量`)
  return chips
}

onMounted(reload)
</script>

<template>
  <section class="page ws-page" aria-labelledby="ws-page-title">
    <div class="page-header">
      <div class="page-heading">
        <h2 id="ws-page-title" class="page-title"><AppstoreOutlined aria-hidden="true" /> 工作空间</h2>
        <p class="page-sub">工作空间用于组织多个相互隔离的代码仓库；环境配置会作为新建仓库的默认基线。</p>
      </div>
      <div class="page-actions">
        <a-button @click="reload()"><ReloadOutlined aria-hidden="true" /> 刷新</a-button>
        <a-button type="primary" @click="openCreate"><PlusOutlined aria-hidden="true" /> 创建工作空间</a-button>
      </div>
    </div>

    <a-table
      :data-source="data"
      :loading="loading"
      :pagination="false"
      :scroll="{ x: 880 }"
      :locale="{ emptyText: '暂无工作空间，点击右上角创建工作空间' }"
      row-key="id"
      size="middle"
      class="ws-table"
    >
      <a-table-column key="name" title="工作空间" :width="200">
        <template #default="{ record }">
          <div class="ws-name">{{ record.name || record.id }}</div>
          <code class="ws-id">{{ record.id }}</code>
        </template>
      </a-table-column>
      <a-table-column key="description" title="描述" data-index="description" ellipsis>
        <template #default="{ record }">{{ record.description || '—' }}</template>
      </a-table-column>
      <a-table-column key="config" title="默认环境配置" :width="260">
        <template #default="{ record }">
          <div class="chips">
            <a-tag v-for="chip in configChips(record)" :key="chip" class="chip">{{ chip }}</a-tag>
            <span v-if="configChips(record).length === 0" class="muted">未配置</span>
          </div>
        </template>
      </a-table-column>
      <a-table-column key="createdAt" title="创建时间" :width="150">
        <template #default="{ record }">{{ fmtTime(record.createdAt) }}</template>
      </a-table-column>
      <a-table-column key="op" title="操作" :width="250" fixed="right">
        <template #default="{ record }">
          <a-button size="small" type="primary" ghost @click="openRepos(record)"><CodeOutlined aria-hidden="true" /> 仓库</a-button>
          <a-button size="small" style="margin-left: var(--space-1-5)" @click="openEdit(record)"><EditOutlined aria-hidden="true" /> 编辑</a-button>
          <a-button size="small" danger style="margin-left: var(--space-1-5)" :aria-label="`删除工作空间 ${record.name || record.id}`" @click="remove(record)"><DeleteOutlined aria-hidden="true" /></a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal
      v-model:open="modal.open"
      :title="modal.editing ? '编辑工作空间' : '创建工作空间'"
      width="560"
      centered
      wrap-class-name="app-form-modal"
      :confirm-loading="modal.submitting"
      :ok-text="modal.editing ? '保存' : '创建'"
      cancel-text="取消"
      @ok="submit"
    >
      <a-form layout="vertical">
        <a-form-item label="名称" required>
          <a-input v-model:value="modal.name" placeholder="例如 室内巡检恢复实验" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea v-model:value="modal.description" :rows="2" placeholder="这个工作空间用于哪类项目 / 实验" />
        </a-form-item>
        <div class="form-grid">
          <a-form-item label="默认 Python 版本">
            <a-select v-model:value="modal.pythonVersion" :options="pythonOptions" allow-clear placeholder="不指定" />
          </a-form-item>
          <a-form-item label="CUDA 版本（可选）">
            <a-select v-model:value="modal.cudaVersion" :options="cudaOptions" />
          </a-form-item>
        </div>
        <a-form-item label="默认环境变量">
          <div class="env-rows">
            <div v-if="modal.envRows.length === 0" class="muted">暂未配置</div>
            <div v-for="(row, idx) in modal.envRows" :key="idx" class="env-row">
              <a-input v-model:value="row.key" placeholder="变量名，如 CUDA_VISIBLE_DEVICES" />
              <a-input v-model:value="row.value" placeholder="变量值" />
              <a-button type="text" danger class="env-del" :aria-label="`删除环境变量 ${row.key || idx + 1}`" @click="removeEnvRow(idx)"><DeleteOutlined aria-hidden="true" /></a-button>
            </div>
            <a-button size="small" type="dashed" @click="addEnvRow"><PlusOutlined /> 添加环境变量</a-button>
          </div>
        </a-form-item>
        <a-form-item label="其它配置（JSON 对象，可选）">
          <a-textarea v-model:value="modal.otherConfig" :rows="2" class="mono-input" placeholder='{"description": "optional"}' />
        </a-form-item>
        <a-alert v-if="modal.error" type="error" show-icon :message="modal.error" />
      </a-form>
    </a-modal>
  </section>
</template>

<style scoped>
.ws-page { padding-top: var(--space-1); }
.page-title { display: flex; align-items: center; gap: var(--space-1-75); }
.ws-table { background: var(--mcp-white); border-radius: 10px; overflow: hidden; }
.ws-name { font-weight: 600; color: var(--mcp-text-strong); font-size: var(--font-size-base); }
.ws-id { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-family: 'JetBrains Mono', Consolas, monospace; }
.chips { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.chip { margin: 0; font-size: var(--font-size-2xs); background: var(--mcp-surface-muted); color: var(--mcp-text-secondary); border-color: var(--mcp-border-subtle); }
.muted { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.env-rows { display: flex; flex-direction: column; gap: var(--space-1-5); }
.env-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) 32px; gap: var(--space-1-5); align-items: center; }
.env-del { width: 32px; height: 32px; padding: 0; display: inline-flex; align-items: center; justify-content: center; }
.mono-input :deep(textarea) { font-family: 'JetBrains Mono', Consolas, monospace; font-size: var(--font-size-xs); }
</style>