<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { apiGet, apiPost } from '@/api/endpoints'
import type { Workspace, Repo } from '@/types'
import { withSubmit } from '@/composables/useCrud'
import { ApiError } from '@/api/client'
import { genId } from '@/utils/id'
import { parseJsonField } from '@/utils/json'
import { message } from 'ant-design-vue'

const router = useRouter()
const workspaces = ref<Workspace[]>([])
const repos = ref<Repo[]>([])
const loading = ref(false)

// 工作空间 ID 为后端字符串幂等键
const wsId = computed(() => String(workspaces.value[0]?.id ?? ''))

async function load() {
  loading.value = true
  try {
    workspaces.value = (await apiGet.workspaces(50)) ?? []
    if (wsId.value) repos.value = (await apiGet.repos(wsId.value)) ?? []
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}
onMounted(load)

const modalOpen = ref(false)
const submitting = ref(false)
// 对齐后端 types.CreateRepositoryReq：id(必填幂等键) / name / description / language / config(JSON)
const form = reactive({ id: '', name: '', description: '', language: 'python', config: '' })

function openModal() {
  Object.assign(form, { id: '', name: '', description: '', language: 'python', config: '' })
  modalOpen.value = true
}

async function submit() {
  if (!wsId.value) { message.warning('请先创建工作空间'); return }
  await withSubmit(submitting, async () => {
    await apiPost.createRepo(wsId.value, {
      id: form.id || genId('repo'),
      name: form.name,
      description: form.description,
      language: form.language,
      config: parseJsonField(form.config) as Record<string, unknown>,
    })
    modalOpen.value = false
    repos.value = (await apiGet.repos(wsId.value)) ?? []
  })
}

function openIde(repoId: string, name: string) {
  router.push({ path: '/ide', query: { repo: String(repoId), name } })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" :disabled="!wsId" @click="openModal">创建仓库</a-button>
      <a-button @click="load">刷新</a-button>
      <a-button v-if="wsId" type="link" @click="router.push('/workspaces')">管理工作空间</a-button>
    </div>
    <a-empty v-if="workspaces.length === 0" description="暂无工作空间，请先到「工作空间」页创建" />
    <a-table v-else :data-source="repos" :loading="loading" :pagination="false" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="160" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="name" title="仓库名" data-index="name" />
      <a-table-column key="description" title="描述" data-index="description" ellipsis />
      <a-table-column key="language" title="语言" data-index="language" :width="100" />
      <a-table-column key="config" title="依赖配置" data-index="config" :width="180" ellipsis>
        <template #default="{ record }">{{ record.config ? JSON.stringify(record.config) : '' }}</template>
      </a-table-column>
      <a-table-column key="op" title="操作" :width="120" fixed="right">
        <template #default="{ record }">
          <a-button size="small" type="primary" @click="openIde(record.id, record.name)">打开 IDE</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建代码仓库" :confirm-loading="submitting" @ok="submit" width="520px">
      <a-form layout="vertical">
        <a-form-item label="仓库 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
        <a-form-item label="仓库名" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="描述"><a-textarea v-model:value="form.description" :rows="2" /></a-form-item>
        <a-form-item label="主语言"><a-input v-model:value="form.language" placeholder="python" /></a-form-item>
        <a-form-item label="依赖配置（JSON）"><a-textarea v-model:value="form.config" :rows="2" placeholder='{"python":"3.11"}' /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
