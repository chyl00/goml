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
  gap: var(--space-4);
}
.stat-card {
  --stat-tone: var(--mcp-primary);
  --stat-tone-soft: var(--mcp-primary-soft);
  background: var(--mcp-surface, var(--mcp-white));
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl, 14px);
  padding: var(--space-4) var(--space-5);
  min-width: 0;
  box-shadow: var(--mcp-shadow-card);
  position: relative;
  overflow: hidden;
}
.stat-card::after {
  content: '';
  position: absolute;
  inset: 0 auto 0 0;
  width: 3px;
  background: var(--stat-tone);
  opacity: 0.85;
}
.stat-card.tone-violet { --stat-tone: var(--mcp-purple); --stat-tone-soft: var(--mcp-purple-soft); }
.stat-card.tone-green { --stat-tone: var(--mcp-success); --stat-tone-soft: var(--mcp-success-soft); }
.stat-card.tone-amber { --stat-tone: var(--mcp-warning); --stat-tone-soft: var(--mcp-warning-soft); }
.stat-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-2);
}
.stat-title {
  font-size: var(--font-size-base);
  color: var(--mcp-text-soft);
  line-height: 1.5;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.stat-icon {
  width: 32px;
  height: 32px;
  border-radius: var(--mcp-radius);
  background: var(--stat-tone-soft);
  color: var(--stat-tone);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-lg);
  flex-shrink: 0;
}
.stat-value {
  font-size: var(--font-size-3xl);
  line-height: 1.3;
  font-weight: 650;
  color: var(--mcp-text-strong);
  font-variant-numeric: tabular-nums;
}
.stat-hint {
  margin-top: var(--space-1);
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  line-height: 1.5;
}
@media (max-width: 1024px) {
  .stat-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-3); }
}
@media (max-width: 768px) {
  .stat-card { padding: var(--space-3) var(--space-3-5); }
  .stat-value { font-size: var(--font-size-2xl); }
}
</style>
