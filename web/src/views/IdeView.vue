<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiGet, apiPost, apiPut } from '@/api/endpoints'
import type { RepoFile, Commit } from '@/types'
import { useConfirm, withSubmit } from '@/composables/useCrud'
import { ApiError } from '@/api/client'
import { genId } from '@/utils/id'
import { message } from 'ant-design-vue'

const route = useRoute()
const router = useRouter()
const confirm = useConfirm()

// 仓库 ID 为后端字符串幂等键（非数字），直接沿用 query 值
const repoId = computed(() => String(route.query.repo ?? ''))
const repoName = computed(() => (route.query.name as string) || '未命名仓库')

// 文件树
const files = ref<RepoFile[]>([])
const loadingFiles = ref(false)
const currentPath = ref('')

// 编辑器
const content = ref('')
const originalContent = ref('')
const saving = ref(false)
const dirty = computed(() => content.value !== originalContent.value)

// 提交
const commits = ref<Commit[]>([])
const commitModalOpen = ref(false)
const commitForm = reactive({ message: '' })
const committing = ref(false)
const commitsError = ref('')

// 实验运行
const runModalOpen = ref(false)
const runForm = reactive({ name: '', command: 'python train.py', image: 'mini-ml-trainer:latest' })
const running = ref(false)

async function loadFiles() {
  if (!repoId.value) return
  loadingFiles.value = true
  try {
    files.value = (await apiGet.repoFiles(repoId.value)) ?? []
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '加载文件失败')
  } finally {
    loadingFiles.value = false
  }
}

async function openFile(path: string) {
  currentPath.value = path
  try {
    const f = await apiGet.repoFile(repoId.value, path)
    content.value = f.content ?? ''
    originalContent.value = f.content ?? ''
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '加载文件失败')
  }
}

async function save() {
  if (!currentPath.value) return
  saving.value = true
  try {
    await apiPut.saveRepoFile(repoId.value, currentPath.value, content.value)
    originalContent.value = content.value
    message.success('保存成功')
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '保存失败')
  } finally {
    saving.value = false
  }
}

async function loadCommits() {
  if (!repoId.value) return
  commitsError.value = ''
  try {
    commits.value = (await apiGet.repoCommits(repoId.value)) ?? []
  } catch (e) {
    commitsError.value = e instanceof ApiError ? e.message : '加载提交历史失败'
  }
}

function openCommitModal() {
  Object.assign(commitForm, { message: '' })
  commitModalOpen.value = true
}

async function doCommit() {
  committing.value = true
  try {
    await withSubmit(committing, async () => {
      // 对齐后端 types.CreateCommitReq：message + files[{path, action}]（作者由 JWT 取）
      await apiPost.commitRepo(repoId.value, {
        message: commitForm.message,
        files: [{ path: currentPath.value, action: 'modified' }],
      })
      commitModalOpen.value = false
      originalContent.value = content.value
      message.success('提交成功')
      loadCommits()
    })
  } finally {
    committing.value = false
  }
}

async function doRun() {
  running.value = true
  try {
    await withSubmit(running, async () => {
      // 对齐后端 types.CreateExperimentRunReq：id(幂等键) + type(training|inference) + params/envConfig
      await apiPost.experimentRun(repoId.value, {
        id: genId('run'),
        type: 'training',
        params: { name: runForm.name, command: runForm.command.split(/\s+/).filter(Boolean) },
        envConfig: { image: runForm.image },
      })
      runModalOpen.value = false
      message.success('实验已提交')
    })
  } finally {
    running.value = false
  }
}

function fileIcon(name: string): string {
  if (name.endsWith('.py')) return '🐍'
  if (name.endsWith('.js') || name.endsWith('.ts')) return '📜'
  if (name.endsWith('.json')) return '⚙️'
  if (name.endsWith('.md')) return '📝'
  if (name.endsWith('.sh')) return '🐚'
  return '📄'
}

onMounted(() => {
  loadFiles()
  loadCommits()
})
</script>

<template>
  <div class="ide-page">
    <div class="ide-header">
      <a-button @click="router.back()" size="small">← 返回</a-button>
      <span class="repo-name">{{ repoName }}</span>
      <span v-if="currentPath" class="file-path">{{ currentPath }}</span>
      <div class="spacer" />
      <a-button size="small" :disabled="!dirty" :loading="saving" @click="save">保存</a-button>
      <a-button size="small" @click="openCommitModal" :disabled="!currentPath">提交</a-button>
      <a-button size="small" type="primary" @click="runModalOpen = true">运行实验</a-button>
    </div>

    <div class="ide-body">
      <!-- 文件树 -->
      <div class="file-tree">
        <div class="tree-title">文件</div>
        <a-spin :spinning="loadingFiles">
          <div
            v-for="f in files"
            :key="f.path"
            class="tree-item"
            :class="{ active: currentPath === f.path }"
            @click="openFile(f.path)"
          >
            <span class="tree-icon">{{ fileIcon(f.path.split('/').pop() || '') }}</span>
            <span class="tree-label">{{ f.path }}</span>
          </div>
          <a-empty v-if="!loadingFiles && files.length === 0" description="暂无文件" :image="undefined" />
        </a-spin>
      </div>

      <!-- 编辑器 -->
      <div class="editor">
        <a-textarea
          v-if="currentPath"
          v-model:value="content"
          :auto-size="{ minRows: 30 }"
          class="code-editor"
          wrap="off"
        />
        <a-empty v-else description="选择左侧文件开始编辑" style="margin-top: 80px" />
      </div>
    </div>

    <!-- 提交历史 -->
    <a-collapse :default-active-key="[]" style="margin-top: 12px">
      <a-collapse-panel key="commits" header="提交历史">
        <a-alert v-if="commitsError" type="error" show-icon :message="commitsError" />
        <a-list :data-source="commits" :loading="false" size="small">
          <template #renderItem="{ item }">
            <a-list-item>
              <a-list-item-meta :title="item.message" :description="`${item.author || 'unknown'} · ${item.hash?.slice(0, 8)}`" />
            </a-list-item>
          </template>
        </a-list>
      </a-collapse-panel>
    </a-collapse>

    <!-- 提交弹窗 -->
    <a-modal v-model:open="commitModalOpen" title="提交变更" :confirm-loading="committing" @ok="doCommit" width="480px">
      <a-form layout="vertical">
        <a-form-item label="提交信息" required><a-input v-model:value="commitForm.message" placeholder="简短描述本次变更" /></a-form-item>
      </a-form>
    </a-modal>

    <!-- 运行实验弹窗 -->
    <a-modal v-model:open="runModalOpen" title="运行实验" :confirm-loading="running" @ok="doRun" width="480px">
      <a-form layout="vertical">
        <a-form-item label="实验名称" required><a-input v-model:value="runForm.name" placeholder="my-experiment" /></a-form-item>
        <a-form-item label="启动命令" required><a-input v-model:value="runForm.command" placeholder="python train.py" /></a-form-item>
        <a-form-item label="镜像"><a-input v-model:value="runForm.image" placeholder="mini-ml-trainer:latest" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.ide-page { display: flex; flex-direction: column; height: calc(100vh - 56px); }
.ide-header {
  display: flex; align-items: center; gap: var(--space-2); padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--mcp-border); background: var(--mcp-white);
}
.repo-name { font-weight: 600; }
.file-path { color: var(--mcp-text-secondary); font-size: 13px; font-family: monospace; }
.spacer { flex: 1; }
.ide-body { display: flex; flex: 1; min-height: 0; }
.file-tree {
  width: 220px; flex-shrink: 0; border-right: 1px solid var(--mcp-border);
  overflow-y: auto; background: var(--mcp-code-bg); padding: var(--space-1) 0;
}
.tree-title { padding: var(--space-1) var(--space-3); font-size: 12px; color: var(--mcp-text-secondary); font-weight: 600; }
.tree-item {
  display: flex; align-items: center; gap: 6px; padding: var(--space-1) var(--space-3);
  cursor: pointer; font-size: 13px; border-radius: 4px; margin: 1px 4px;
}
.tree-item:hover { background: var(--mcp-sidebar-hover); }
.tree-item.active { background: var(--mcp-sidebar-hover); font-weight: 600; }
.tree-icon { font-size: 14px; }
.editor { flex: 1; min-width: 0; padding: var(--space-2); }
.code-editor { font-family: monospace; font-size: 13px; }

@media (max-width: 768px) {
  .file-tree { width: 140px; }
}
</style>
