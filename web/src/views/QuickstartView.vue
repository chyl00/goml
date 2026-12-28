<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { apiGet } from '@/shared/api/endpoints'
import type { QuickStartStep } from '@/shared/types'
import { useAsyncData } from '@/shared/composables/useAsyncData'

// 对齐后端 types.QuickStartResp：steps[{ action, title, message, exampleSpec }]
const { data, loading, error, reload } = useAsyncData(
  async () => {
    const res = await apiGet.quickstart()
    return { steps: (res?.steps ?? []) as QuickStartStep[] }
  },
  { steps: [] as QuickStartStep[] },
  { notify: false },
)

const steps = computed(() => data.value.steps)

onMounted(() => reload())
</script>

<template>
  <div class="page">
    <a-card title="快速上手 — 3 步跑通第一个任务">
      <a-spin :spinning="loading" />
      <a-alert v-if="error" type="error" show-icon style="margin-bottom: var(--space-4)" :message="error">
        <a-button size="small" @click="reload()">重试</a-button>
      </a-alert>
      <a-steps :current="99" size="small" style="margin-bottom: var(--space-6)">
        <a-step v-for="s in steps" :key="s.action" :title="s.title" />
      </a-steps>
      <a-alert v-if="!steps.length" message="暂无快速上手数据" type="info" show-icon />
      <div v-else>
        <a-card v-for="(s, i) in steps" :key="i" type="inner" :title="s.title" style="margin-bottom: var(--space-3)">
          <p>{{ s.message }}</p>
          <div class="code-block">{{ JSON.stringify(s.exampleSpec, null, 2) }}</div>
        </a-card>
      </div>
    </a-card>
  </div>
</template>