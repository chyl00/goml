<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  AuditOutlined, CheckCircleOutlined, DollarOutlined, PlusOutlined, ReloadOutlined,
  SearchOutlined, ThunderboltOutlined,
} from '@ant-design/icons-vue'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import type {
  CreateInferenceEvaluationReq, InferenceEvaluationResp, LLMModel,
} from '@/shared/types'
import StatCards, { type StatCardItem } from '@/shared/components/StatCards.vue'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'
import { mergeOptions, stringOptions } from '@/shared/composables/formOptions'
import { useFormModal, notifyOk } from '@/shared/composables/useFormModal'
import { useList } from '@/shared/composables/useCrud'
import { useAuthStore } from '@/stores/auth'
import { getErrorMessage } from '@/shared/utils/error'
import { parseEvalSamples } from '@/shared/utils/evalSamples'
import message from '@/shared/utils/message'

const route = useRoute()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('gateway:write'))

const modelFilter = ref(typeof route.query.model === 'string' ? route.query.model : '')
const models = ref<LLMModel[]>([])

const { loading, data, error, reload } = useList<InferenceEvaluationResp>((limit = 50) =>
  apiGet.evaluations({ limit, model: modelFilter.value.trim() || undefined }),
)

function isRunning(status: string): boolean {
  return status === 'Running' || status === 'Pending' || status === 'Queued'
}

let pollTimer: ReturnType<typeof setInterval> | null = null
let pollBusy = false

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function syncPolling() {
  const running = data.value.some((e) => isRunning(e.status))
  if (running && !pollTimer) {
    pollTimer = setInterval(() => {
      if (pollBusy) return
      pollBusy = true
      void reload({ limit: 50, silent: true }).finally(() => {
        pollBusy = false
      })
      if (detailOpen.value && detailId && detail.value && isRunning(detail.value.status)) {
        void loadDetail(detailId, true)
      }
    }, 3000)
  } else if (!running) {
    stopPolling()
  }
}

watch(data, syncPolling)
onUnmounted(stopPolling)

function search() {
  void reload(50)
}

async function loadModels() {
  try {
    const res = await apiGet.llmModels()
    models.value = Array.isArray(res) ? res : []
  } catch {
    models.value = []
  }
}

const modelOptions = computed(() => mergeOptions(
  models.value
    .filter((m) => (m.routes ?? []).length > 0)
    .map((m) => ({ value: m.id, label: `${m.id}（已配置可用路由）` })),
  stringOptions(data.value.map((e) => e.model), (v) => `${v}（历史评测模型）`),
).filter((opt, idx, arr) => arr.findIndex((x) => x.value === opt.value) === idx))

function filterLabelOption(input: string, option: { label?: unknown; value?: unknown }): boolean {
  const q = input.trim().toLowerCase()
  if (!q) return true
  return String(option.label ?? '').toLowerCase().includes(q) || String(option.value ?? '').toLowerCase().includes(q)
}

// ---- 统计卡片 ----
function formatCost(cost?: number): string {
  if (cost === undefined || cost === null || Number.isNaN(cost)) return '—'
  if (cost === 0) return '免费'
  return `¥${cost.toFixed(6)}`
}

const succeeded = computed(() => data.value.filter((e) => e.status === 'Succeeded'))
const failedCount = computed(() => data.value.filter((e) => e.status === 'Failed').length)
const runningCount = computed(() => data.value.filter((e) => isRunning(e.status)).length)
const avgPassRate = computed(() => {
  const list = succeeded.value
  if (!list.length) return 0
  return list.reduce((sum, e) => sum + (e.passRate || 0), 0) / list.length
})
const totalCost = computed(() => data.value.reduce((sum, e) => sum + (e.totalCost || 0), 0))

const cards = computed<StatCardItem[]>(() => [
  { title: '评测任务', value: data.value.length, hint: `进行中 ${runningCount.value} 个`, tone: 'blue', icon: AuditOutlined },
  { title: '成功评测', value: succeeded.value.length, hint: `失败 ${failedCount.value} 个`, tone: 'green', icon: CheckCircleOutlined },
  { title: '平均通过率', value: `${(avgPassRate.value * 100).toFixed(1)}%`, hint: '仅统计 Succeeded 任务', tone: 'violet', icon: ThunderboltOutlined },
  { title: '累计成本', value: formatCost(totalCost.value), hint: '当前列表全部评测任务估算成本', tone: 'amber', icon: DollarOutlined },
])

// ---- 展示格式化 ----
function statusLabel(status: string): string {
  const map: Record<string, string> = { Running: '执行中', Succeeded: '已完成', Failed: '失败', Pending: '排队中', Queued: '排队中' }
  return map[status] ?? status
}

function statusColor(status: string): string {
  if (status === 'Succeeded') return 'success'
  if (status === 'Failed') return 'error'
  if (isRunning(status)) return 'processing'
  return 'default'
}

function formatPercent(value?: number): string {
  if (value === undefined || value === null || Number.isNaN(value)) return '—'
  return `${(value * 100).toFixed(1)}%`
}

function formatMs(value?: number): string {
  if (!value) return '—'
  return value >= 1000 ? `${(value / 1000).toFixed(2)} s` : `${Math.round(value)} ms`
}

function formatTime(value?: string): string {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString('zh-CN', { hour12: false })
}

// ---- 创建评测 ----
interface CreateEvalForm {
  model: string
  samplesText: string
  maxTokens: number
  temperature: number
  passRateMin: number
  avgLatencyMaxMs: number
}

const { modalOpen, submitting, form, open: openForm, submit: submitForm } = useFormModal<CreateEvalForm>(
  () => ({ model: '', samplesText: '', maxTokens: 512, temperature: 0.7, passRateMin: 0.8, avgLatencyMaxMs: 0 }),
  async (f) => {
    const model = f.model.trim()
    if (!model) throw new Error('请填写模型 ID')
    const parsed = parseEvalSamples(f.samplesText)
    if (parsed.error) throw new Error(parsed.error)
    const req: CreateInferenceEvaluationReq = {
      model,
      samples: parsed.samples,
      maxTokens: Math.round(Number(f.maxTokens)) || 512,
      temperature: Number(f.temperature),
    }
    if (Number(f.passRateMin) > 0) req.passRateMin = Number(f.passRateMin)
    if (Number(f.avgLatencyMaxMs) > 0) req.avgLatencyMaxMs = Number(f.avgLatencyMaxMs)
    const created = await apiPost.createEvaluation(req)
    notifyOk(`评测任务已创建（${created.id}）`)
    await reload(50)
  },
)

function openCreate() {
  if (!canWrite.value) {
    message.warning('需要 gateway:write 权限才能创建评测任务')
    return
  }
  const defaultModel = modelFilter.value.trim() || modelOptions.value[0]?.value || ''
  openForm({ model: defaultModel })
}

// ---- 详情 ----
const detailOpen = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const detail = ref<InferenceEvaluationResp | null>(null)
let detailId = ''

const detailItems = computed(() => {
  const items = detail.value?.result?.summary?.items ?? []
  return items.map((item, index) => ({ ...item, key: String(index) }))
})

async function loadDetail(id: string, silent = false) {
  if (!silent) detailLoading.value = true
  detailError.value = ''
  try {
    detail.value = await apiGet.evaluation(id)
  } catch (e) {
    detailError.value = getErrorMessage(e, '加载评测详情失败')
    if (!silent) detail.value = null
  } finally {
    if (!silent) detailLoading.value = false
  }
}

function openDetail(id: string) {
  detailId = id
  detailOpen.value = true
  detail.value = null
  void loadDetail(id)
}

function retryDetail() {
  if (detailId) void loadDetail(detailId)
}

function itemStatusLabel(item: { passed?: boolean }): string {
  return item.passed ? '通过' : '未通过'
}

onMounted(() => {
  void reload(50)
  void loadModels()
})
</script>

<template>
  <div class="page eval-page">
    <header class="eval-header">
      <div>
        <h1 class="eval-title"><AuditOutlined aria-hidden="true" /> 模型评测</h1>
        <p class="eval-sub">基于真实网关路由对模型执行批量推理评测，输出通过率、平均得分、延迟与成本，并支持质量门禁判定。</p>
      </div>
    </header>

    <a-alert
      v-if="!canWrite"
      type="info"
      show-icon
      message="当前账号为只读权限"
      description="可以查看评测任务与详情；创建新的评测任务需要 gateway:write 权限。"
    />

    <StatCards :cards="cards" />

    <ListPage
      :data-source="data"
      :loading="loading"
      :error="error"
      :show-header="false"
      :pagination="{ pageSize: 10, showSizeChanger: false }"
      row-key="id"
      :empty-text="modelFilter ? '该模型暂无评测任务' : '暂无评测任务'"
      empty-hint="提交第一批评测样本，验证模型在真实路由上的输出质量与延迟"
      :empty-action-text="canWrite ? '新建评测' : ''"
      @retry="reload(50)"
      @empty-action="openCreate"
    >
      <template #toolbar>
        <ResourceSelect
          v-model:value="modelFilter"
          :options="modelOptions"
          placeholder="按模型筛选（可搜索）"
          class="filter-input"
          aria-label="按模型筛选评测任务"
        />
        <a-button @click="search">
          <SearchOutlined aria-hidden="true" /> 查询
        </a-button>
        <a-button :loading="loading" @click="reload(50)">
          <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
        </a-button>
        <span class="toolbar-spacer" />
        <a-button type="primary" :disabled="!canWrite" @click="openCreate">
          <PlusOutlined aria-hidden="true" /> 新建评测
        </a-button>
      </template>

      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
        <template #default="{ record }">{{ formatTime(record.createdAt) }}</template>
      </a-table-column>
      <a-table-column key="model" title="模型" data-index="model" :width="160">
        <template #default="{ record }"><code class="mono">{{ record.model }}</code></template>
      </a-table-column>
      <a-table-column key="status" title="状态" data-index="status" :width="100">
        <template #default="{ record }">
          <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
        </template>
      </a-table-column>
      <a-table-column key="samples" title="样本（通过 / 总数）" :width="140">
        <template #default="{ record }">{{ record.passedSamples ?? 0 }} / {{ record.totalSamples ?? 0 }}</template>
      </a-table-column>
      <a-table-column key="passRate" title="通过率" :width="90">
        <template #default="{ record }">{{ formatPercent(record.passRate) }}</template>
      </a-table-column>
      <a-table-column key="avgScore" title="平均得分" :width="90">
        <template #default="{ record }">{{ record.avgScore !== undefined ? Number(record.avgScore).toFixed(3) : '—' }}</template>
      </a-table-column>
      <a-table-column key="avgLatencyMs" title="平均延迟" :width="100">
        <template #default="{ record }">{{ formatMs(record.avgLatencyMs) }}</template>
      </a-table-column>
      <a-table-column key="totalCost" title="成本" :width="110">
        <template #default="{ record }">{{ formatCost(record.totalCost) }}</template>
      </a-table-column>
      <a-table-column key="gate" title="质量门禁" :width="100">
        <template #default="{ record }">
          <a-tag v-if="record.gatePassed === true" color="success">通过</a-tag>
          <a-tag v-else-if="record.gatePassed === false" color="error">未通过</a-tag>
          <span v-else class="muted">—</span>
        </template>
      </a-table-column>
      <a-table-column key="op" title="操作" :width="90" fixed="right">
        <template #default="{ record }">
          <a-button size="small" type="link" @click="openDetail(record.id)">查看详情</a-button>
        </template>
      </a-table-column>
    </ListPage>

    <FormModal
      v-model:open="modalOpen"
      title="新建模型评测"
      :confirm-loading="submitting"
      :width="720"
      ok-text="创建并运行"
      @ok="submitForm"
    >
      <div class="form-stack">
        <div class="form-row">
          <label class="form-label" for="eval-model">模型 ID <span class="req">*</span></label>
          <a-auto-complete
            id="eval-model"
            v-model:value="form.model"
            :options="modelOptions"
            :filter-option="filterLabelOption"
            placeholder="选择已有模型，或输入其他模型 ID（如 qwen-plus）"
            class="w-full"
          />
          <span class="form-hint">仅列出已配置可用路由的模型，也可手动输入其他模型 ID。</span>
        </div>
        <div class="form-row">
          <label class="form-label" for="eval-samples">评测样本 <span class="req">*</span></label>
          <a-textarea
            id="eval-samples"
            v-model:value="form.samplesText"
            :rows="8"
            placeholder="每行一条：输入内容 ||| 期望输出（期望可省略）&#10;或粘贴 JSON 数组：[{&quot;input&quot;:&quot;1+1=?&quot;,&quot;expected&quot;:&quot;2&quot;}]"
          />
          <span class="form-hint">最多 500 条，单条输入/期望不超过 64KB；评测由后端异步执行并自动写入结果台账。</span>
        </div>
        <div class="form-grid">
          <div class="form-row">
            <label class="form-label" for="eval-max-tokens">Max Tokens</label>
            <a-input-number id="eval-max-tokens" v-model:value="form.maxTokens" :min="1" :max="32768" :step="64" class="w-full" />
          </div>
          <div class="form-row">
            <label class="form-label" for="eval-temp">Temperature</label>
            <a-input-number id="eval-temp" v-model:value="form.temperature" :min="0" :max="2" :step="0.1" class="w-full" />
          </div>
          <div class="form-row">
            <label class="form-label" for="eval-pass">通过率门禁（0-1，可选）</label>
            <a-input-number id="eval-pass" v-model:value="form.passRateMin" :min="0" :max="1" :step="0.05" class="w-full" />
          </div>
          <div class="form-row">
            <label class="form-label" for="eval-latency">平均延迟门禁 ms（可选）</label>
            <a-input-number id="eval-latency" v-model:value="form.avgLatencyMaxMs" :min="0" :step="100" class="w-full" />
          </div>
        </div>
      </div>
    </FormModal>

    <a-modal
      v-model:open="detailOpen"
      title="评测详情"
      :footer="null"
      :width="960"
      centered
      wrap-class-name="eval-detail-modal"
    >
      <div v-if="detailLoading" class="detail-state" aria-busy="true">
        <a-spin tip="正在加载评测详情…" />
      </div>
      <div v-else-if="detailError" class="detail-state">
        <a-alert type="error" show-icon :message="detailError" />
        <a-button size="small" @click="retryDetail">重试</a-button>
      </div>
      <div v-else-if="!detail" class="detail-state">
        <a-empty description="暂无评测详情" />
      </div>
      <div v-else class="detail-body">
        <div class="detail-head">
          <div class="detail-title-row">
            <code class="mono detail-id">{{ detail.id }}</code>
            <a-tag :color="statusColor(detail.status)">{{ statusLabel(detail.status) }}</a-tag>
            <a-tag v-if="detail.gatePassed === true" color="success">质量门禁通过</a-tag>
            <a-tag v-else-if="detail.gatePassed === false" color="error">质量门禁未通过</a-tag>
          </div>
          <a-button size="small" :loading="detailLoading" @click="retryDetail">
            <ReloadOutlined v-if="!detailLoading" aria-hidden="true" /> 刷新
          </a-button>
        </div>

        <a-alert
          v-if="detail.error"
          type="error"
          show-icon
          message="评测执行失败"
          :description="detail.error"
        />
        <a-alert
          v-if="detail.result?.gate && !detail.result.gate.passed && detail.result.gate.reason"
          type="warning"
          show-icon
          message="质量门禁未通过"
          :description="detail.result.gate.reason"
        />

        <dl class="detail-meta">
          <div><dt>模型</dt><dd class="mono">{{ detail.model }}</dd></div>
          <div><dt>通过率</dt><dd>{{ formatPercent(detail.passRate) }}（{{ detail.passedSamples }} / {{ detail.totalSamples }}）</dd></div>
          <div><dt>平均得分</dt><dd>{{ Number(detail.avgScore || 0).toFixed(3) }}</dd></div>
          <div><dt>平均延迟</dt><dd>{{ formatMs(detail.avgLatencyMs) }}</dd></div>
          <div><dt>总成本</dt><dd>{{ formatCost(detail.totalCost) }}</dd></div>
          <div><dt>创建 / 更新</dt><dd>{{ formatTime(detail.createdAt) }} / {{ formatTime(detail.updatedAt) }}</dd></div>
        </dl>

        <div class="detail-items-head">
          <h3>逐样本结果</h3>
          <span>共 {{ detailItems.length }} 条</span>
        </div>
        <div v-if="!detailItems.length" class="detail-state">
          <a-empty :description="isRunning(detail.status) ? '评测执行中，结果将在完成后自动刷新' : '暂无逐样本结果'" />
        </div>
        <a-table
          v-else
          :data-source="detailItems"
          row-key="key"
          :pagination="{ pageSize: 10, showSizeChanger: false }"
          size="small"
          :scroll="{ x: 860 }"
        >
          <a-table-column key="idx" title="#" :width="50">
            <template #default="{ index }">{{ index + 1 }}</template>
          </a-table-column>
          <a-table-column key="input" title="输入" data-index="input" :width="200" ellipsis />
          <a-table-column key="expected" title="期望输出" data-index="expected" :width="140" ellipsis>
            <template #default="{ record }">{{ record.expected || '—' }}</template>
          </a-table-column>
          <a-table-column key="output" title="模型输出" data-index="output" :width="220" ellipsis>
            <template #default="{ record }">{{ record.error || record.output || '—' }}</template>
          </a-table-column>
          <a-table-column key="passed" title="结果" :width="80">
            <template #default="{ record }">
              <a-tag :color="itemStatusLabel(record) === '通过' ? 'success' : 'error'">{{ itemStatusLabel(record) }}</a-tag>
            </template>
          </a-table-column>
          <a-table-column key="score" title="得分" :width="70">
            <template #default="{ record }">{{ Number(record.score || 0).toFixed(2) }}</template>
          </a-table-column>
          <a-table-column key="latencyMs" title="延迟" :width="90">
            <template #default="{ record }">{{ formatMs(record.latencyMs) }}</template>
          </a-table-column>
          <a-table-column key="tokens" title="Tokens" data-index="tokens" :width="70" />
          <a-table-column key="provider" title="Provider" data-index="provider" :width="100">
            <template #default="{ record }">{{ record.provider || '—' }}</template>
          </a-table-column>
        </a-table>
      </div>
    </a-modal>
  </div>
</template>

<style scoped>
.eval-page { display: flex; flex-direction: column; gap: var(--space-4); }
.eval-header { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-4); flex-wrap: wrap; }
.eval-title {
  margin: 0; display: flex; align-items: center; gap: var(--space-2); font-size: var(--font-size-3xl);
  font-weight: 700; color: var(--mcp-text-strong); letter-spacing: -0.01em;
}
.eval-sub { margin: var(--space-1-5) 0 0; font-size: var(--font-size-base); color: var(--mcp-text-soft); max-width: 78ch; line-height: 1.6; }
.filter-input { width: 260px; max-width: 100%; }
.toolbar-spacer { flex: 1; }
.muted { color: var(--mcp-text-muted); }
.form-stack { display: flex; flex-direction: column; gap: var(--space-3); }
.form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-3); }
.form-row { display: flex; flex-direction: column; gap: var(--space-1-5); min-width: 0; }
.form-label { font-size: var(--font-size-base); font-weight: 600; color: var(--mcp-text-strong); }
.req { color: var(--mcp-danger, var(--mcp-warning)); }
.form-hint { font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.5; }
.w-full { width: 100%; }
.detail-state { display: flex; flex-direction: column; align-items: center; gap: var(--space-3); padding: var(--space-5) var(--space-3); }
.detail-body { display: flex; flex-direction: column; gap: var(--space-3); }
.detail-head { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); flex-wrap: wrap; }
.detail-title-row { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.detail-id { font-size: var(--font-size-base); font-weight: 600; color: var(--mcp-text-strong); }
.detail-meta {
  display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: var(--space-3);
  margin: 0; padding: var(--space-3); background: var(--mcp-surface-muted);
  border: 1px solid var(--mcp-border-soft); border-radius: var(--mcp-radius-lg);
}
.detail-meta > div { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; }
.detail-meta dt { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.detail-meta dd { margin: 0; font-size: var(--font-size-base); color: var(--mcp-text-strong); overflow-wrap: anywhere; }
.detail-items-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); }
.detail-items-head h3 { margin: 0; font-size: var(--font-size-base); font-weight: 650; color: var(--mcp-text-strong); }
.detail-items-head span { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
@media (max-width: 768px) {
  .form-grid, .detail-meta { grid-template-columns: 1fr; }
  .filter-input { width: 100%; }
}
</style>