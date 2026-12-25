<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'
import { ApiError } from '@/api/client'
import { message } from 'ant-design-vue'

const router = useRouter()
const workspaces = ref<any[]>([])
const repos = ref<any[]>([])
const loading = ref(false)

const wsId = computed(() => workspaces.value[0]?.id ?? 0)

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
const form = reactive({ name: '', description: '', env: '' })

function openModal() {
  Object.assign(form, { name: '', description: '', env: '' })
  modalOpen.value = true
}

async function submit() {
  if (!wsId.value) { message.warning('请先创建工作空间'); return }
  await withSubmit(submitting, async () => {
    await apiPost.createRepo(wsId.value, { name: form.name, description: form.description, env: form.env ? JSON.parse(form.env) : {} })
    modalOpen.value = false
    repos.value = (await apiGet.repos(wsId.value)) ?? []
  })
}

function openIde(repoId: number, name: string) {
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
      <a-table-column key="id" title="ID" data-index="id" :width="70" />
      <a-table-column key="name" title="仓库名" data-index="name" />
      <a-table-column key="description" title="描述" data-index="description" ellipsis />
      <a-table-column key="env" title="依赖环境" data-index="env" :width="180" ellipsis />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
      <a-table-column key="op" title="操作" :width="120" fixed="right">
        <template #default="{ record }">
          <a-button size="small" type="primary" @click="openIde(record.id, record.name)">打开 IDE</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建代码仓库" :confirm-loading="submitting" @ok="submit" width="520px">
      <a-form layout="vertical">
        <a-form-item label="仓库名" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="描述"><a-textarea v-model:value="form.description" :rows="2" /></a-form-item>
        <a-form-item label="依赖环境（JSON）"><a-textarea v-model:value="form.env" :rows="2" placeholder='{"python":"3.11"}' /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
