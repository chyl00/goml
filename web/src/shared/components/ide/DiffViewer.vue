<script setup lang="ts">
import { computed, ref } from 'vue'
import { RollbackOutlined } from '@ant-design/icons-vue'
import type { DiffFile, DiffResp } from '@/shared/types'

const props = withDefaults(defineProps<{
  diff: DiffResp | null
  loading?: boolean
  rollbackingHash?: string
  currentHash?: string
}>(), {
  loading: false,
  rollbackingHash: '',
  currentHash: '',
})

const emit = defineEmits<{
  (e: 'rollback', hash: string): void
}>()

const collapsed = ref<Set<string>>(new Set())

const stats = computed(() => props.diff?.stats ?? { filesChanged: 0, additions: 0, deletions: 0 })
const files = computed(() => props.diff?.files ?? [])

function actionLabel(action: string): string {
  if (action === 'added') return '新增'
  if (action === 'deleted') return '删除'
  return '修改'
}

function actionColor(action: string): string {
  if (action === 'added') return 'green'
  if (action === 'deleted') return 'red'
  return 'blue'
}

function toggle(path: string) {
  const next = new Set(collapsed.value)
  if (next.has(path)) next.delete(path)
  else next.add(path)
  collapsed.value = next
}

function shortHash(hash?: string): string {
  return hash ? hash.slice(0, 8) : '—'
}

function fileLineCount(f: DiffFile): string {
  return `+${f.additions} / -${f.deletions}`
}
</script>

<template>
  <a-spin :spinning="loading">
    <div v-if="diff" class="diff-viewer">
      <div class="diff-head">
        <div class="diff-meta">
          <div class="diff-title">
            <code class="hash">{{ shortHash(diff.hash) }}</code>
            <span class="msg">{{ diff.message || '(无提交说明)' }}</span>
          </div>
          <div class="diff-sub">
            <span>作者 {{ diff.author || 'unknown' }}</span>
            <span v-if="diff.createdAt">· {{ new Date(diff.createdAt).toLocaleString() }}</span>
            <span v-if="diff.parentHash">· 父版本 <code>{{ shortHash(diff.parentHash) }}</code></span>
          </div>
        </div>
        <div class="diff-actions">
          <span class="stat-chip add">+{{ stats.additions }}</span>
          <span class="stat-chip del">-{{ stats.deletions }}</span>
          <span class="stat-chip">{{ stats.filesChanged }} 个文件</span>
          <a-button
            v-if="diff.hash && diff.hash !== currentHash"
            size="small"
            :loading="rollbackingHash === diff.hash"
            @click="emit('rollback', diff.hash)"
          >
            <template #icon><RollbackOutlined /></template>
            回滚到此版本
          </a-button>
          <a-tag v-else-if="diff.hash === currentHash" color="green">当前版本</a-tag>
        </div>
      </div>

      <div v-if="files.length === 0" class="diff-empty">
        <a-empty description="该提交未包含文件变更" :image="undefined" />
      </div>

      <div v-for="file in files" :key="file.path" class="diff-file">
        <div class="file-head" @click="toggle(file.path)">
          <span class="file-caret">{{ collapsed.has(file.path) ? '▸' : '▾' }}</span>
          <a-tag :color="actionColor(file.action)" class="action-tag">{{ actionLabel(file.action) }}</a-tag>
          <span class="file-path">{{ file.path }}</span>
          <span class="file-stat add">+{{ file.additions }}</span>
          <span class="file-stat del">-{{ file.deletions }}</span>
          <span class="file-linecount">{{ fileLineCount(file) }}</span>
        </div>
        <div v-if="!collapsed.has(file.path)" class="diff-lines">
          <div
            v-for="(line, idx) in file.lines"
            :key="`${file.path}-${idx}`"
            class="diff-line"
            :class="line.type"
          >
            <span class="ln old">{{ line.oldLine ?? '' }}</span>
            <span class="ln new">{{ line.newLine ?? '' }}</span>
            <span class="marker">{{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }}</span>
            <code class="line-code">{{ line.content || ' ' }}</code>
          </div>
          <div v-if="!file.lines || file.lines.length === 0" class="no-lines">
            {{ file.action === 'added' ? '空文件（新增）' : file.action === 'deleted' ? '空文件（删除）' : '无行内容变化' }}
          </div>
        </div>
      </div>
    </div>
    <div v-else-if="!loading" class="diff-placeholder">选择一个提交查看差异</div>
  </a-spin>
</template>

<style scoped>
.diff-viewer { display: flex; flex-direction: column; gap: var(--space-2-5); }
.diff-head {
  display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap;
  padding: var(--space-2-5) var(--space-3); border: 1px solid var(--mcp-border); border-radius: 8px; background: var(--mcp-surface-muted);
}
.diff-title { display: flex; align-items: center; gap: var(--space-2); font-weight: 600; color: var(--mcp-text-strong); }
.hash { background: var(--mcp-border-subtle); border-radius: 4px; padding: var(--space-px) var(--space-1-25); font-size: var(--font-size-xs); color: var(--mcp-text-slate); }
.diff-sub { margin-top: var(--space-0-75); font-size: var(--font-size-xs); color: var(--mcp-text-muted); display: flex; gap: var(--space-1-5); flex-wrap: wrap; }
.diff-actions { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; }
.stat-chip {
  font-size: var(--font-size-xs); padding: var(--space-px) var(--space-1-75); border-radius: 10px; background: var(--mcp-border-subtle); color: var(--mcp-text-slate); font-family: monospace;
}
.stat-chip.add, .file-stat.add { color: var(--mcp-success-strong); background: var(--mcp-success-bg); }
.stat-chip.del, .file-stat.del { color: var(--mcp-danger-strong); background: var(--mcp-danger-bg); }
.diff-empty, .diff-placeholder { padding: var(--space-9) var(--space-3); text-align: center; color: var(--mcp-text-muted); }
.diff-file { border: 1px solid var(--mcp-border); border-radius: 8px; overflow: hidden; background: var(--mcp-white); }
.file-head {
  display: flex; align-items: center; gap: var(--space-2); padding: var(--space-1-75) var(--space-2-5); background: var(--mcp-surface-muted);
  border-bottom: 1px solid var(--mcp-border-soft); cursor: pointer; user-select: none; font-size: var(--font-size-base);
}
.file-caret { color: var(--mcp-text-muted); width: 10px; font-size: var(--font-size-2xs); }
.action-tag { margin-inline-end: 0; font-size: var(--font-size-2xs); line-height: 18px; }
.file-path { font-family: monospace; font-weight: 600; color: var(--mcp-code-bg); flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.file-stat { font-size: var(--font-size-2xs); padding: var(--space-px) var(--space-1-25); border-radius: 4px; font-family: monospace; }
.file-linecount { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-family: monospace; }
.diff-lines { max-height: 420px; overflow: auto; font-family: 'JetBrains Mono', Consolas, monospace; font-size: var(--font-size-12-5); }
.diff-line { display: flex; align-items: stretch; min-height: 21px; line-height: 21px; }
.diff-line.add { background: var(--mcp-success-soft); }
.diff-line.del { background: var(--mcp-danger-soft); }
.diff-line .ln {
  width: 42px; flex-shrink: 0; text-align: right; padding-right: var(--space-1-5); color: var(--mcp-text-muted);
  border-right: 1px solid var(--mcp-border-soft); user-select: none; font-size: var(--font-size-2xs);
}
.diff-line .marker { width: 20px; flex-shrink: 0; text-align: center; color: var(--mcp-text-muted); user-select: none; }
.diff-line.add .marker { color: var(--mcp-success-strong); font-weight: 700; }
.diff-line.del .marker { color: var(--mcp-danger-strong); font-weight: 700; }
.line-code { white-space: pre; padding-right: var(--space-3); color: var(--mcp-code-bg); }
.no-lines { padding: var(--space-3); color: var(--mcp-text-muted); text-align: center; font-size: var(--font-size-xs); }
</style>