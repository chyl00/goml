<script setup lang="ts">
// 统计卡片行：原生 CSS Grid 响应式栅格（桌面 4 列、平板/移动 2 列）。
// 使用原生卡片替代 a-card/a-statistic，避免首屏加载重型 AntD 栅格与统计组件运行时。
import type { Component } from 'vue'

export interface StatCardItem {
  title: string
  value: string | number
  hint?: string
  tone?: 'blue' | 'violet' | 'green' | 'amber'
  icon?: Component
}

defineProps<{ cards: StatCardItem[] }>()
</script>

<template>
  <section class="stat-grid" aria-label="统计概览">
    <div v-for="card in cards" :key="card.title" class="stat-card" :class="`tone-${card.tone ?? 'blue'}`">
      <div class="stat-head">
        <div class="stat-title">{{ card.title }}</div>
        <span v-if="card.icon" class="stat-icon" aria-hidden="true">
          <component :is="card.icon" />
        </span>
      </div>
      <div class="stat-value">{{ card.value }}</div>
      <div v-if="card.hint" class="stat-hint">{{ card.hint }}</div>
    </div>
  </section>
</template>

<style scoped>
.stat-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--space-3-5);
  margin-bottom: var(--space-3);
}
.stat-card {
  --stat-tone: var(--mcp-primary);
  --stat-tone-soft: var(--mcp-primary-soft);
  position: relative;
  min-width: 0;
  padding: 16px 18px 15px;
  background: linear-gradient(180deg, #ffffff 0%, #fcfdff 100%);
  border: 1px solid var(--mcp-border);
  border-radius: 14px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03), 0 8px 20px -18px rgba(15, 23, 42, 0.16);
  transition: border-color 0.18s ease, box-shadow 0.18s ease;
}
.stat-card:hover {
  border-color: #d5e2f8;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03), 0 12px 24px -18px rgba(37, 99, 235, 0.22);
}
.stat-card.tone-violet { --stat-tone: var(--mcp-purple); --stat-tone-soft: var(--mcp-purple-soft); }
.stat-card.tone-green { --stat-tone: var(--mcp-success); --stat-tone-soft: var(--mcp-success-soft); }
.stat-card.tone-amber { --stat-tone: var(--mcp-warning); --stat-tone-soft: var(--mcp-warning-soft); }
.stat-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: 10px;
}
.stat-title {
  font-size: var(--font-size-sm);
  color: var(--mcp-text-muted);
  line-height: 1.5;
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.stat-icon {
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: var(--stat-tone-soft);
  color: var(--stat-tone);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 15px;
  flex-shrink: 0;
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--stat-tone) 10%, transparent);
}
.stat-value {
  font-size: 28px;
  line-height: 1.25;
  font-weight: 700;
  color: var(--mcp-text-strong);
  letter-spacing: -0.025em;
  font-variant-numeric: tabular-nums;
}
.stat-hint {
  margin-top: 6px;
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  line-height: 1.5;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
@media (max-width: 1200px) {
  .stat-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 768px) {
  .stat-grid { gap: var(--space-3); margin-bottom: var(--space-3); }
  .stat-card { padding: 14px 14px 13px; }
  .stat-value { font-size: var(--font-size-2xl); }
  .stat-hint { white-space: normal; }
}
</style>