<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiGet } from '@/api/endpoints'
import { ApiError } from '@/api/client'
import type { QuickStartStep } from '@/types'

// 对齐后端 types.QuickStartResp：steps[{ action, title, message, exampleSpec }]
const steps = ref<QuickStartStep[]>([])
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await apiGet.quickstart()
    steps.value = data?.steps ?? []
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
    <a-card title="快速上手 — 3 步跑通第一个任务">
      <a-spin :spinning="loading" />
      <a-alert v-if="error" type="error" show-icon style="margin-bottom: 16px" :message="error">
        <a-button size="small" @click="load">重试</a-button>
      </a-alert>
      <a-steps :current="99" size="small" style="margin-bottom: 24px">
        <a-step v-for="s in steps" :key="s.action" :title="s.title" />
      </a-steps>
      <a-alert v-if="!steps.length" message="暂无快速上手数据" type="info" show-icon />
      <div v-else>
        <a-card v-for="(s, i) in steps" :key="i" type="inner" :title="s.title" style="margin-bottom: 12px">
          <p>{{ s.message }}</p>
          <div class="code-block">{{ JSON.stringify(s.exampleSpec, null, 2) }}</div>
        </a-card>
      </div>
    </a-card>
  </div>
</template>
