<script setup lang="ts">
// 统计卡片行：响应式栅格（xs/sm 两列，md 四列），统一 Dashboard/Gateway 卡片样式。
defineProps<{ cards: Array<{ title: string; value: string | number }> }>()
</script>

<template>
  <a-row :gutter="16">
    <a-col v-for="card in cards" :key="card.title" :xs="12" :sm="12" :md="6">
      <a-card><a-statistic :title="card.title" :value="card.value" /></a-card>
    </a-col>
  </a-row>
</template>
