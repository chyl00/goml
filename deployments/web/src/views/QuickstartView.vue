<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiGet } from '@/api/endpoints'

const steps = ref<any[]>([])
onMounted(async () => {
  try {
    const data = await apiGet.quickstart()
    steps.value = data?.steps ?? []
  } catch { steps.value = [] }
})
</script>

<template>
  <div class="page">
    <a-card title="快速上手 — 3 步跑通第一个任务">
      <a-steps :current="99" size="small" style="margin-bottom: 24px">
        <a-step v-for="s in steps" :key="s.title" :title="s.title" />
      </a-steps>
      <a-alert v-if="!steps.length" message="暂无快速上手数据" type="info" show-icon />
      <div v-else>
        <a-card v-for="(s, i) in steps" :key="i" type="inner" :title="`步骤 ${i + 1}：${s.title}`" style="margin-bottom: 12px">
          <p>{{ s.desc }}</p>
          <div class="code-block">{{ s.command }}</div>
        </a-card>
      </div>
    </a-card>
  </div>
</template>
