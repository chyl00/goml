<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  CaretDownOutlined, CaretRightOutlined, DeleteOutlined, EditOutlined,
  FileAddOutlined, FileOutlined, FileTextOutlined, FolderAddOutlined,
  FolderOpenOutlined, FolderOutlined, ReloadOutlined, UploadOutlined,
} from '@ant-design/icons-vue'
import type { RepoFile } from '@/shared/types'
import { baseName, buildFileTree, collectDirPaths, flattenTree, parentPath, type FileTreeNode } from '@/shared/utils/fileTree'

const props = withDefaults(defineProps<{
  files: RepoFile[]
  activePath?: string
  dirtyPaths?: string[]
  loading?: boolean
  readonly?: boolean
}>(), {
  activePath: '',
  dirtyPaths: () => [],
  loading: false,
  readonly: false,
})

const emit = defineEmits<{
  (e: 'select', path: string): void
  (e: 'new-file', parentDir: string): void
  (e: 'new-dir', parentDir: string): void
  (e: 'rename', node: FileTreeNode): void
  (e: 'delete', node: FileTreeNode): void
  (e: 'upload-file', payload: { parentDir: string; file: File }): void
  (e: 'refresh'): void
}>()

const expanded = ref<Set<string>>(new Set())
const activeDir = ref('')
const knownDirs = ref<Set<string>>(new Set())
const uploadInput = ref<HTMLInputElement | null>(null)

const tree = computed(() => buildFileTree(props.files))
const flatNodes = computed(() => flattenTree(tree.value, expanded.value))
const dirtySet = computed(() => new Set(props.dirtyPaths))

watch(tree, (next) => {
  const dirs = collectDirPaths(next)
  const dirSet = new Set(dirs)
  const nextExpanded = new Set(expanded.value)
  if (knownDirs.value.size === 0 && dirs.length > 0) {
    dirs.forEach((d) => nextExpanded.add(d))
  } else {
    dirs.forEach((d) => {
      if (!knownDirs.value.has(d)) nextExpanded.add(d)
    })
  }
  for (const d of Array.from(nextExpanded)) {
    if (!dirSet.has(d)) nextExpanded.delete(d)
  }
  expanded.value = nextExpanded
  knownDirs.value = dirSet
})

function toggleDir(node: FileTreeNode) {
  activeDir.value = node.path
  const next = new Set(expanded.value)
  if (next.has(node.path)) next.delete(node.path)
  else next.add(node.path)
  expanded.value = next
}

function selectNode(node: FileTreeNode) {
  if (node.isDir) {
    toggleDir(node)
    return
  }
  activeDir.value = parentPath(node.path)
  emit('select', node.path)
}

function targetDir(): string {
  if (activeDir.value) return activeDir.value
  if (props.activePath) return parentPath(props.activePath)
  return ''
}

function triggerUpload() {
  uploadInput.value?.click()
}

function onUploadChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) {
    emit('upload-file', { parentDir: targetDir(), file })
  }
  input.value = ''
}

function collapseAll() {
  expanded.value = new Set()
}

function expandAll() {
  expanded.value = new Set(collectDirPaths(tree.value))
}

function fileIcon(node: FileTreeNode) {
  if (node.isDir) return expanded.value.has(node.path) ? FolderOpenOutlined : FolderOutlined
  const lower = node.name.toLowerCase()
  if (/\.(py|js|ts|tsx|jsx|vue|html|css|go|sh|sql)$/.test(lower)) return FileTextOutlined
  return FileOutlined
}

function isDirty(path: string): boolean {
  return dirtySet.value.has(path)
}

defineExpose({ collapseAll, expandAll })
</script>

<template>
  <div class="file-explorer">
    <div class="fe-header">
      <h2 class="fe-title">资源管理器</h2>
      <div class="fe-tools">
        <a-tooltip v-if="!readonly" title="新建文件"><a-button type="text" size="small" aria-label="新建文件" @click="emit('new-file', targetDir())"><FileAddOutlined aria-hidden="true" /></a-button></a-tooltip>
        <a-tooltip v-if="!readonly" title="新建目录"><a-button type="text" size="small" aria-label="新建目录" @click="emit('new-dir', targetDir())"><FolderAddOutlined aria-hidden="true" /></a-button></a-tooltip>
        <a-tooltip v-if="!readonly" title="上传文件"><a-button type="text" size="small" aria-label="上传文件" @click="triggerUpload"><UploadOutlined aria-hidden="true" /></a-button></a-tooltip>
        <a-tooltip :title="expanded.size ? '折叠全部' : '展开全部'">
          <a-button type="text" size="small" :aria-label="expanded.size ? '折叠全部目录' : '展开全部目录'" @click="expanded.size ? collapseAll() : expandAll()">
            {{ expanded.size ? '折叠' : '展开' }}
          </a-button>
        </a-tooltip>
        <a-tooltip title="刷新文件树"><a-button type="text" size="small" aria-label="刷新文件树" :loading="loading" @click="emit('refresh')"><ReloadOutlined aria-hidden="true" /></a-button></a-tooltip>
      </div>
    </div>
    <div class="fe-cwd" :title="targetDir() || '/'">/{{ targetDir() || '' }}</div>
    <input ref="uploadInput" type="file" class="hidden-input" tabindex="-1" aria-hidden="true" @change="onUploadChange" />
    <a-spin :spinning="loading">
      <div class="fe-list" role="tree" aria-label="仓库文件树">
        <div
          v-for="{ node, depth } in flatNodes"
          :key="node.key"
          class="fe-row"
          :class="{ active: !node.isDir && activePath === node.path, dir: node.isDir }"
          :style="{ paddingLeft: `${8 + depth * 14}px` }"
          role="treeitem"
          tabindex="0"
          :aria-level="depth + 1"
          :aria-expanded="node.isDir ? expanded.has(node.path) : undefined"
          :aria-selected="!node.isDir && activePath === node.path"
          :aria-label="node.isDir ? `目录 ${node.name}` : `文件 ${node.name}`"
          @click="selectNode(node)"
          @keydown.enter.prevent="selectNode(node)"
          @keydown.space.prevent="selectNode(node)"
        >
          <span class="fe-caret" aria-hidden="true">
            <CaretDownOutlined v-if="node.isDir && expanded.has(node.path)" />
            <CaretRightOutlined v-else-if="node.isDir" />
          </span>
          <component :is="fileIcon(node)" class="fe-icon" :class="{ folder: node.isDir }" aria-hidden="true" />
          <span class="fe-name" :title="node.path">{{ node.name }}</span>
          <span v-if="!node.isDir && isDirty(node.path)" class="dirty-dot" title="未保存" aria-label="未保存" />
          <span v-if="!readonly" class="fe-actions" @click.stop>
            <a-tooltip title="重命名 / 移动">
              <button type="button" class="mini-btn" :aria-label="`重命名或移动 ${node.path}`" @click="emit('rename', node)"><EditOutlined aria-hidden="true" /></button>
            </a-tooltip>
            <a-tooltip title="删除">
              <button type="button" class="mini-btn danger" :aria-label="`删除 ${node.path}`" @click="emit('delete', node)"><DeleteOutlined aria-hidden="true" /></button>
            </a-tooltip>
          </span>
        </div>
        <div v-if="!loading && flatNodes.length === 0" class="fe-empty">
          <a-empty description="仓库暂无文件" :image="undefined">
            <a-button v-if="!readonly" size="small" type="primary" @click="emit('new-file', '')">新建文件</a-button>
          </a-empty>
        </div>
      </div>
    </a-spin>
  </div>
</template>

<style scoped>
.file-explorer { display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--mcp-surface-bright); }
.fe-header {
  display: flex; align-items: center; justify-content: space-between; padding: var(--space-1-5) var(--space-2) var(--space-1) var(--space-2-5);
  border-bottom: 1px solid var(--mcp-border);
}
.fe-title { margin: 0; font-size: var(--font-size-2xs); font-weight: 700; letter-spacing: .06em; color: var(--mcp-text-muted); text-transform: uppercase; }
.fe-tools { display: flex; align-items: center; gap: var(--space-1); }
.fe-tools :deep(.ant-btn) { padding: 0 var(--space-0-5); min-width: 24px; height: 24px; justify-content: center; color: var(--mcp-text-muted); font-size: var(--font-size-xs); }
.fe-cwd {
  padding: var(--space-0-75) var(--space-2-5); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-family: monospace;
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis; border-bottom: 1px solid var(--mcp-surface-hover);
}
.hidden-input { display: none; }
.fe-list { padding: var(--space-1) 0 var(--space-3); min-height: 120px; max-height: calc(100vh - 330px); overflow-y: auto; }
.fe-row {
  display: flex; align-items: center; gap: var(--space-1); height: 26px; padding-right: var(--space-1-5); cursor: pointer;
  font-size: var(--font-size-base); color: var(--mcp-text); user-select: none; border-radius: 4px; margin: 0 var(--space-1);
}
.fe-row:hover { background: var(--mcp-border-soft); }
.fe-row.active { background: var(--mcp-primary-bg); color: var(--mcp-primary-hover); }
.fe-row.dir { color: var(--mcp-text-slate); }
.fe-caret { width: 12px; display: inline-flex; align-items: center; justify-content: center; font-size: var(--font-size-9); color: var(--mcp-text-muted); }
.fe-icon { font-size: var(--font-size-base); color: var(--mcp-text-muted); flex-shrink: 0; }
.fe-icon.folder { color: var(--mcp-warning-yellow); }
.fe-name { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.dirty-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--mcp-warning-bright); flex-shrink: 0; }
.fe-actions { display: none; align-items: center; gap: var(--space-px); }
.fe-row:hover .fe-actions { display: inline-flex; }
.mini-btn {
  border: none; background: transparent; cursor: pointer; padding: var(--space-0-5) var(--space-0-75); border-radius: 3px;
  color: var(--mcp-text-muted); font-size: var(--font-size-2xs); display: inline-flex;
}
.mini-btn:hover { background: var(--mcp-border-subtle); color: var(--mcp-primary-hover); }
.mini-btn.danger:hover { color: var(--mcp-danger); background: var(--mcp-danger-bg); }
.fe-empty { padding: var(--space-7) var(--space-2); }
</style>