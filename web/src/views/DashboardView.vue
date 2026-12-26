<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { apiGet } from '@/api/endpoints'
import { ApiError } from '@/api/client'
import type { Task, TrainingJob, StatsResp } from '@/types'
import StatCards from '@/components/StatCards.vue'

const loading = ref(false)
const error = ref('')
const tasks = ref<Task[]>([])
const trainings = ref<TrainingJob[]>([])
const stats = ref<StatsResp>({ byPhase: {}, runningByGroup: {} })

const phaseColor: Record<string, string> = {
  Pending: 'default', Queued: 'processing', Blocked: 'warning', Running: 'processing',
  Succeeded: 'success', Failed: 'error', Cancelled: 'default', TimedOut: 'error',
}

// 对齐后端 types.StatsResp：{ byPhase: Record<phase, count>, runningByGroup }
const cards = computed(() => {
  const byPhase: Record<string, number> = stats.value.byPhase ?? {}
  const total = Object.values(byPhase).reduce((a, n) => a + n, 0)
  return [
    { title: '任务总数', value: total },
    { title: '运行中', value: byPhase.Running ?? 0 },
    { title: '排队中', value: byPhase.Queued ?? 0 },
    { title: '训练作业', value: trainings.value.length },
  ]
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [t, tr, s] = await Promise.all([
      apiGet.tasks(5), apiGet.trainings(5), apiGet.stats(),
    ])
    tasks.value = t ?? []
    trainings.value = tr ?? []
    stats.value = s ?? { byPhase: {}, runningByGroup: {} }
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : '加载失败'
  } finally {
    loading.value = false
  }
}
onMounted(load)
</script>

<template>
  <div class="page">
    <a-alert v-if="error" type="error" show-icon style="margin-bottom: 16px" :message="error">
      <a-button size="small" @click="load">重试</a-button>
    </a-alert>
    <StatCards :cards="cards" />

    <a-card title="最近任务" style="margin-top: 16px">
      <a-table :data-source="tasks" :loading="loading" :pagination="false" size="small" row-key="id">
        <a-table-column key="id" title="ID" data-index="id" :width="220" ellipsis>
          <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
        </a-table-column>
        <a-table-column key="phase" title="状态" data-index="phase" :width="110">
          <template #default="{ record }"><a-tag :color="phaseColor[record.phase]">{{ record.phase }}</a-tag></template>
        </a-table-column>
        <a-table-column key="image" title="镜像" data-index="image" ellipsis />
        <a-table-column key="priority" title="优先级" data-index="priority" :width="80" />
      </a-table>
    </a-card>

    <a-card title="最近训练作业" style="margin-top: 16px">
      <a-table :data-source="trainings" :loading="loading" :pagination="false" size="small" row-key="id">
        <a-table-column key="id" title="作业 ID" data-index="id" :width="220" ellipsis>
          <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
        </a-table-column>
        <a-table-column key="phase" title="状态" data-index="phase" :width="110">
          <template #default="{ record }"><a-tag :color="phaseColor[record.phase]">{{ record.phase }}</a-tag></template>
        </a-table-column>
        <a-table-column key="trainType" title="类型" data-index="trainType" :width="100" />
        <a-table-column key="namespace" title="命名空间" data-index="namespace" />
      </a-table>
    </a-card>
  </div>
</template>
