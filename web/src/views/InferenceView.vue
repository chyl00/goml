<script setup lang="ts">
import { filterLabelOption } from '@/shared/utils/display'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AppstoreOutlined, ExperimentOutlined, PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import type { CanaryStats, InferenceAutoscaling, InferenceService, LLMModel, ModelVersion } from '@/shared/types'
import { invalidateFormOptions, mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import { useAuthStore } from '@/stores/auth'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useFormModal, notifyOk } from '@/shared/composables/useFormModal'
import { genId } from '@/shared/utils/id'
import { parseJsonField } from '@/shared/utils/json'
import message from '@/shared/utils/message'
import { archiveStatusLabel } from '@/shared/constants/status'
import { matchesKeyword, recordLabel } from '@/shared/utils/display'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import StatCards, { type StatCardItem } from '@/shared/components/StatCards.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const LIST_LIMIT = 200
const search = ref('')
const { loading, data, error, reload } = useList(apiGet.inferenceServices, { defaultLimit: LIST_LIMIT })
const visibleData = computed(() => data.value.filter((s: InferenceService) => matchesKeyword(
  search.value, s.id, s.name, s.modelName, s.modelVersion, s.phase, s.endpoint, s.image,
)))
const confirm = useConfirm()
const rowAction = ref('')
const actionBusy = ref(false)

const canWrite = computed(() => auth.hasPermission('inference:write'))
const canAdmin = computed(() => auth.hasPermission('inference:admin'))
const canPlay = computed(() => auth.hasPermission('playground:view'))

const models = ref<LLMModel[]>([])
const modelVersions = ref<ModelVersion[]>([])
const modelsLoading = ref(false)
const { options: formOptions } = useFormOptions()

async function loadModels() {
  modelsLoading.value = true
  try {
    const [mRes, mvRes] = await Promise.allSettled([apiGet.llmModels(), apiGet.modelVersions(200)])
    if (mRes.status === 'fulfilled') models.value = Array.isArray(mRes.value) ? mRes.value : []
    if (mvRes.status === 'fulfilled') modelVersions.value = mvRes.value
    if (mRes.status === 'rejected' || mvRes.status === 'rejected') {
      message.warning('部分候选资源加载失败，模型下拉选项可能不完整')
    }
  } finally {
    modelsLoading.value = false
  }
  if (modalOpen.value && form.modelName && !form.modelVersionRef) onModelNameChange()
}

// 模型名候选：LLM 模型目录 + 已注册模型版本（按注册表聚合）。value 为实际模型名/模型 ID。
const modelNameOptions = computed(() => mergeOptions(
  models.value.map((m) => ({ value: m.id, label: `${m.id}${m.hasLocal ? '（本地可部署）' : ''}` })),
  modelVersions.value.map((mv) => ({ value: mv.modelName, label: `${mv.modelName}（已注册版本 ${mv.version}）` })),
  stringOptions(formOptions.modelNames),
).filter((opt, idx, arr) => arr.findIndex((x) => x.value === opt.value) === idx))
const inferenceImageOptions = computed(() => mergeOptions(
  [{ value: formOptions.defaultInferenceImage, label: `${formOptions.defaultInferenceImage}（默认推理镜像）` }],
  stringOptions([...formOptions.inferenceImages, ...data.value.map((s: InferenceService) => s.image)]),
))

function versionsForModel(modelName: string): ModelVersion[] {
  if (!modelName) return []
  return modelVersions.value.filter((mv) => mv.modelName === modelName)
}
const createVersionOptions = computed(() => {
  const versions = versionsForModel(form.modelName)
  const list = versions.map((mv) => ({
    value: mv.version,
    label: `${mv.version}（模型版本 ${mv.id}${mv.archiveStatus ? ` · ${archiveStatusLabel(mv.archiveStatus)}` : ''}）`,
  }))
  return list.length ? list : stringOptions(['v1', form.modelVersion], (v) => (v === 'v1' ? 'v1（默认）' : v))
})

function onModelNameChange() {
  const versions = versionsForModel(form.modelName)
  if (versions.length) {
    form.modelVersion = versions[0].version
    form.modelVersionRef = versions[0].id
  } else {
    form.modelVersion = 'v1'
    form.modelVersionRef = ''
  }
}

function onModelVersionChange() {
  const matched = versionsForModel(form.modelName).find((mv) => mv.version === form.modelVersion)
  form.modelVersionRef = matched?.id || ''
}

const defaultAutoFields = () => ({
  targetLatencyMs: 0,
  targetConcurrency: 0,
  targetGpuCacheUsage: 0,
  scaleUpCooldownSeconds: 0,
  scaleDownAfterSeconds: 0,
})

type AutoFields = ReturnType<typeof defaultAutoFields>

function buildAutoscaling(f: AutoFields & { autoscalingEnabled: boolean }): InferenceAutoscaling {
  return {
    enabled: f.autoscalingEnabled,
    targetLatencyMs: Math.max(0, Math.round(Number(f.targetLatencyMs) || 0)),
    targetConcurrency: Math.max(0, Math.round(Number(f.targetConcurrency) || 0)),
    targetGpuCacheUsage: Math.max(0, Number(f.targetGpuCacheUsage) || 0),
    scaleUpCooldownSeconds: Math.max(0, Math.round(Number(f.scaleUpCooldownSeconds) || 0)),
    scaleDownAfterSeconds: Math.max(0, Math.round(Number(f.scaleDownAfterSeconds) || 0)),
  }
}

// 对齐后端 types.SubmitInferenceServiceReq：id 由前端自动生成幂等键 / name / modelName(必填) / modelVersion / image(k8s 必填) / replicas / autoscaling / env
const { modalOpen, submitting: formSubmitting, form, open, submit: submitForm } = useFormModal(
  () => ({
    name: '', modelName: '', modelVersion: 'v1', modelVersionRef: '', image: '',
    replicas: 1, minReplicas: 1, maxReplicas: 1, gpuPerReplica: 1, maxConcurrency: 0,
    autoscalingEnabled: false, ...defaultAutoFields(), env: '',
  }),
  async (f) => {
    if (!f.modelName.trim()) {
      message.warning('请选择模型')
      return
    }
    const minR = Math.max(1, Math.round(Number(f.minReplicas) || 1))
    const maxR = Math.max(minR, Math.round(Number(f.maxReplicas) || minR))
    await apiPost.createInference({
      id: genId('infer'),
      name: f.name,
      modelName: f.modelName,
      modelVersion: f.modelVersion.trim() || 'v1',
      modelVersionRef: f.modelVersionRef || undefined,
      image: f.image,
      replicas: Math.max(1, Math.round(Number(f.replicas) || 1)),
      minReplicas: minR,
      maxReplicas: maxR,
      gpuPerReplica: Math.max(0, Math.round(Number(f.gpuPerReplica) || 0)),
      maxConcurrency: Math.max(0, Math.round(Number(f.maxConcurrency) || 0)),
      autoscaling: buildAutoscaling(f),
      env: parseJsonField(f.env) as Record<string, string>,
    })
    notifyOk('推理服务已创建')
    invalidateFormOptions()
    reload()
  },
)

function openCreate(prefillModel?: string) {
  open(prefillModel ? { modelName: prefillModel, image: formOptions.defaultInferenceImage } : { image: formOptions.defaultInferenceImage })
  if (prefillModel) onModelNameChange()
  loadModels()
}

function stripQueryModel() {
  const nextQuery = { ...route.query }
  delete nextQuery.model
  router.replace({ path: route.path, query: nextQuery })
}

function consumeQueryModel() {
  const q = typeof route.query.model === 'string' ? route.query.model.trim() : ''
  if (!q) return
  // 深链进入也必须校验 inference:write，只读用户不得绕过权限自动弹出创建弹窗
  if (!canWrite.value) {
    message.warning('需要 inference:write 权限才能创建推理服务')
    stripQueryModel()
    return
  }
  openCreate(q)
  stripQueryModel()
}

onMounted(() => {
  reload()
  loadModels()
  consumeQueryModel()
})

watch(
  () => route.query.model,
  (val) => {
    if (typeof val === 'string' && val.trim()) consumeQueryModel()
  },
)

const cards = computed<StatCardItem[]>(() => {
  const list = data.value
  const ready = list.filter((s) => s.phase === 'Running').length
  const replicas = list.reduce((sum, s) => sum + (s.replicas ?? 0), 0)
  const uniqueModels = new Set(list.map((s) => s.modelName).filter(Boolean)).size
  return [
    { title: '推理服务', value: list.length, hint: `模型 ${uniqueModels} 个`, tone: 'blue', icon: AppstoreOutlined },
    { title: '运行就绪', value: ready, hint: `${list.length - ready} 个其他状态`, tone: 'green', icon: ExperimentOutlined },
    { title: '期望副本', value: replicas, hint: '所有服务 replicas 之和', tone: 'violet', icon: ReloadOutlined },
    { title: '可在线体验', value: canPlay.value ? uniqueModels : 0, hint: canPlay.value ? '点击行内“体验”直接对话' : '无 playground:view 权限', tone: 'amber', icon: ExperimentOutlined },
  ]
})

// ---- 发布新版本：支持版本/镜像/副本/并发覆盖，后端保存 previous 快照供一键回滚 ----
const releaseOpen = ref(false)
const releaseTarget = ref<InferenceService | null>(null)
const releaseSubmitting = ref(false)
const releaseForm = ref({ modelVersion: '', modelVersionRef: '', image: '', replicas: 1, maxConcurrency: 0 })
const releaseVersionOptions = computed(() => {
  const versions = versionsForModel(releaseTarget.value?.modelName || '')
  const list = versions.map((mv) => ({
    value: mv.version,
    label: `${mv.version}（模型版本 ${mv.id}${mv.archiveStatus ? ` · ${archiveStatusLabel(mv.archiveStatus)}` : ''}）`,
  }))
  return list.length ? list : stringOptions([releaseForm.value.modelVersion, 'v1'], (v) => (v === 'v1' ? 'v1（默认）' : v))
})
function onReleaseModelVersionChange() {
  const matched = versionsForModel(releaseTarget.value?.modelName || '').find((mv) => mv.version === releaseForm.value.modelVersion)
  releaseForm.value.modelVersionRef = matched?.id || ''
}

function openRelease(record: InferenceService) {
  releaseTarget.value = record
  const targetVersion = record.modelVersion || 'v1'
  const matched = versionsForModel(record.modelName || '').find((mv) => mv.version === targetVersion)
  releaseForm.value = {
    modelVersion: targetVersion,
    modelVersionRef: record.modelVersionRef || matched?.id || '',
    image: record.image || formOptions.defaultInferenceImage,
    replicas: Math.max(1, record.replicas ?? 1),
    maxConcurrency: Math.max(0, record.maxConcurrency ?? 0),
  }
  releaseOpen.value = true
  loadModels()
}

async function submitRelease() {
  if (!releaseTarget.value) return
  if (!releaseForm.value.modelVersion.trim()) {
    message.warning('模型版本不能为空')
    return
  }
  const target = releaseTarget.value
  await withSubmit(releaseSubmitting, async () => {
    await apiPost.releaseInference(target.id, {
      modelVersion: releaseForm.value.modelVersion.trim(),
      modelVersionRef: releaseForm.value.modelVersionRef || undefined,
      image: releaseForm.value.image.trim() || undefined,
      replicas: Math.max(1, Math.round(Number(releaseForm.value.replicas) || 1)),
      maxConcurrency: Math.max(0, Math.round(Number(releaseForm.value.maxConcurrency) || 0)),
    })
    notifyOk(`推理服务 ${target.id} 已发布新版本，上一版本已保存用于回滚`)
    invalidateFormOptions()
    releaseOpen.value = false
    reload()
  })
}

async function rollback(record: InferenceService) {
  const id = record.id
  const label = recordLabel(record.name || record.modelName, id)
  await confirm('回滚服务', `确定回滚推理服务 ${label} 吗？`, async () => {
    return withSubmit(actionBusy, async () => {
      rowAction.value = `rollback:${id}`
      try {
        await apiPost.rollbackInference(id)
        reload()
      } finally {
        rowAction.value = ''
      }
    })
  })
}

async function remove(record: InferenceService) {
  const id = record.id
  const label = recordLabel(record.name || record.modelName, id)
  await confirm('删除推理服务', `确定删除推理服务 ${label} 吗？该操作不可恢复。`, async () => {
    return withSubmit(actionBusy, async () => {
      rowAction.value = `delete:${id}`
      try {
        await apiDel.deleteInference(id)
        reload()
      } finally {
        rowAction.value = ''
      }
    })
  })
}

const scaleOpen = ref(false)
const scaleTarget = ref<InferenceService | null>(null)
const scaleReplicas = ref(1)
const scaleSubmitting = ref(false)

function openScale(record: InferenceService) {
  scaleTarget.value = record
  scaleReplicas.value = record.replicas ?? 1
  scaleOpen.value = true
}

async function submitScale() {
  if (!scaleTarget.value) return
  if (!Number.isFinite(Number(scaleReplicas.value)) || Number(scaleReplicas.value) < 1) {
    message.warning('副本数必须大于等于 1')
    return
  }
  await withSubmit(scaleSubmitting, async () => {
    await apiPost.scaleInference(scaleTarget.value!.id, Math.round(Number(scaleReplicas.value)))
    notifyOk(`已将 ${scaleTarget.value!.id} 扩缩容至 ${scaleReplicas.value} 副本`)
    scaleOpen.value = false
    reload()
  })
}

// ---- 自动扩缩配置（min/max 副本、目标延迟/并发/GPU KV Cache、冷却期）----
const autoOpen = ref(false)
const autoTarget = ref<InferenceService | null>(null)
const autoSubmitting = ref(false)
const autoForm = ref({
  minReplicas: 1, maxReplicas: 1, maxConcurrency: 0, autoscalingEnabled: false, ...defaultAutoFields(),
})

function openAuto(record: InferenceService) {
  autoTarget.value = record
  const a = record.autoscaling
  autoForm.value = {
    minReplicas: Math.max(1, record.minReplicas ?? 1),
    maxReplicas: Math.max(1, record.maxReplicas ?? record.replicas ?? 1),
    maxConcurrency: Math.max(0, record.maxConcurrency ?? 0),
    autoscalingEnabled: Boolean(a?.enabled),
    targetLatencyMs: a?.targetLatencyMs ?? 0,
    targetConcurrency: a?.targetConcurrency ?? 0,
    targetGpuCacheUsage: a?.targetGpuCacheUsage ?? 0,
    scaleUpCooldownSeconds: a?.scaleUpCooldownSeconds ?? 0,
    scaleDownAfterSeconds: a?.scaleDownAfterSeconds ?? 0,
  }
  autoOpen.value = true
}

async function submitAuto() {
  if (!autoTarget.value) return
  const minR = Math.max(1, Math.round(Number(autoForm.value.minReplicas) || 1))
  const maxR = Math.max(minR, Math.round(Number(autoForm.value.maxReplicas) || minR))
  autoSubmitting.value = true
  try {
    await apiPost.updateInference(autoTarget.value.id, {
      minReplicas: minR,
      maxReplicas: maxR,
      maxConcurrency: Math.max(0, Math.round(Number(autoForm.value.maxConcurrency) || 0)),
      autoscaling: buildAutoscaling(autoForm.value),
    })
    notifyOk(autoForm.value.autoscalingEnabled ? '自动扩缩配置已更新' : '已关闭自动扩缩，副本策略已更新')
    autoOpen.value = false
    reload()
  } finally {
    autoSubmitting.value = false
  }
}

// ---- 灰度发布观察：列出模型 canary 路由的权重与实时窗口统计（错误率/平均延迟）----
const canaryOpen = ref(false)
const canaryLoading = ref(false)
const canaryModel = ref('')
const canaryError = ref('')
const canaryRows = ref<Array<{ provider: string; weight: number; stats?: CanaryStats }>>([])

async function openCanary(record: InferenceService) {
  if (!record.modelName) {
    message.warning('该服务未关联模型名')
    return
  }
  canaryModel.value = record.modelName
  canaryRows.value = []
  canaryError.value = ''
  canaryOpen.value = true
  canaryLoading.value = true
  try {
    if (!models.value.length) await loadModels()
    const model = models.value.find((m) => m.id === record.modelName)
    const routes = (model?.routes ?? []).filter((r) => r.canary)
    if (!routes.length) return
    canaryRows.value = await Promise.all(
      routes.map(async (r) => {
        try {
          return { provider: r.provider, weight: r.weight ?? 0, stats: await apiGet.canaryStats(record.modelName!, r.provider) }
        } catch {
          return { provider: r.provider, weight: r.weight ?? 0 }
        }
      }),
    )
  } catch (e) {
    canaryError.value = e instanceof Error ? e.message : '加载灰度统计失败'
  } finally {
    canaryLoading.value = false
  }
}

function formatRate(v?: number) {
  if (v === undefined || v === null || Number.isNaN(Number(v))) return '—'
  return `${(Number(v) * 100).toFixed(2)}%`
}

function formatLatency(v?: number) {
  if (v === undefined || v === null) return '—'
  return `${Math.round(Number(v))} ms`
}

function goPlayground(record: InferenceService) {
  if (!record.modelName) {
    message.warning('该服务未关联模型名')
    return
  }
  router.push({ path: '/playground', query: { model: record.modelName } })
}

function actionKey(id: string, type: string): boolean {
  return rowAction.value === `${type}:${id}`
}
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="将模型版本发布为在线推理服务，统一管理副本扩缩、灰度发布与版本回滚。"
    :empty-text="search.trim() ? '没有匹配的推理服务' : '暂无推理服务'"
    :empty-hint="search.trim() ? '可尝试更换关键词或清空搜索' : '从模型广场选择模型部署，或直接创建第一个推理服务并发布上线'"
    :empty-action-text="canWrite ? '创建推理服务' : ''"
    @retry="reload()"
    @empty-action="openCreate()"
  >
    <template #toolbar>
      <a-input v-model:value="search" allow-clear placeholder="搜索服务 ID、名称、模型或端点" class="filter-input" aria-label="搜索推理服务">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <a-button :disabled="!auth.hasPermission('playground:view')" @click="router.push('/model-market')">
        <AppstoreOutlined aria-hidden="true" /> 模型广场
      </a-button>
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <span v-if="!canWrite" class="perm-hint">当前账号仅可查看推理服务（缺少 inference:write 权限）</span>
      <span class="toolbar-spacer" />
      <a-button type="primary" :disabled="!canWrite" @click="openCreate()">
        <PlusOutlined aria-hidden="true" /> 创建推理服务
      </a-button>
    </template>

    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="推理服务" />
      <StatCards :cards="cards" />
    </template>

    <a-table-column key="id" title="ID" data-index="id" :width="180" ellipsis>
      <template #default="{ record }">
        <code class="mono">{{ record.id }}</code>
        <div v-if="record.name" class="cell-sub">{{ record.name }}</div>
      </template>
    </a-table-column>
    <a-table-column key="modelName" title="模型 / 版本" :width="180" ellipsis>
      <template #default="{ record }">
        <span class="cell-main">{{ record.modelName || '—' }}</span>
        <div class="cell-sub">{{ record.modelVersion || 'v1' }}</div>
      </template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="110">
      <template #default="{ record }"><StatusTag :phase="record.phase" /></template>
    </a-table-column>
    <a-table-column key="replicas" title="副本 / 扩缩" :width="150">
      <template #default="{ record }">
        <span class="cell-main">{{ record.readyReplicas ?? 0 }} / {{ record.replicas ?? 0 }}</span>
        <div class="cell-sub">
          {{ record.autoscaling?.enabled ? `自动 ${record.minReplicas ?? 1}-${record.maxReplicas ?? record.replicas ?? 1}` : '手动副本' }}
          <template v-if="record.maxConcurrency"> · 并发 {{ record.maxConcurrency }}</template>
        </div>
      </template>
    </a-table-column>
    <a-table-column key="endpoint" title="访问端点" data-index="endpoint" :width="200" ellipsis>
      <template #default="{ record }">
        <code v-if="record.endpoint" class="mono">{{ record.endpoint }}</code>
        <span v-else class="cell-muted">未分配</span>
      </template>
    </a-table-column>
    <a-table-column key="op" title="操作" :width="380" fixed="right">
      <template #default="{ record }">
        <div class="row-actions">
          <a-button
            v-if="canPlay"
            size="small"
            :disabled="!record.modelName"
            @click="goPlayground(record)"
          >
            体验
          </a-button>
          <a-button size="small" :disabled="!canWrite" @click="openRelease(record)">发布</a-button>
          <a-button
            size="small"
            :loading="actionKey(record.id, 'rollback')"
            :disabled="!canWrite || (rowAction !== '' && !actionKey(record.id, 'rollback'))"
            @click="rollback(record)"
          >
            回滚
          </a-button>
          <a-button size="small" :disabled="!canWrite" @click="openScale(record)">扩缩容</a-button>
          <a-button size="small" :disabled="!canWrite" @click="openAuto(record)">自动扩缩</a-button>
          <a-button size="small" :disabled="!record.modelName" @click="openCanary(record)">灰度</a-button>
          <a-button
            size="small"
            danger
            :loading="actionKey(record.id, 'delete')"
            :disabled="!canAdmin || (rowAction !== '' && !actionKey(record.id, 'delete'))"
            @click="remove(record)"
          >
            删除
          </a-button>
        </div>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="创建推理服务" :confirm-loading="formSubmitting" :width="560" @ok="submitForm">
        <a-form layout="vertical">
          <a-form-item label="服务名"><a-input v-model:value="form.name" placeholder="例如 qwen-chat-prod" /></a-form-item>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="模型名" required>
                <ResourceSelect
                  v-model:value="form.modelName"
                  :options="modelNameOptions"
                  :loading="modelsLoading"
                  :allow-clear="false"
                  placeholder="选择或搜索模型"
                  @change="onModelNameChange"
                />
                <div class="field-hint">候选来自模型目录与模型注册表；选择后自动带出该模型的已注册版本。</div>
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="模型版本" required>
                <a-auto-complete
                  v-model:value="form.modelVersion"
                  :options="createVersionOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已注册版本，或输入版本号（如 v1）"
                  style="width: 100%"
                  @change="onModelVersionChange"
                />
                <div class="field-hint">
                  {{ form.modelVersionRef ? `已关联模型版本：${form.modelVersionRef}` : '该模型暂无可选注册版本，将按版本号字符串发布' }}
                </div>
              </a-form-item>
            </a-col>
          </a-row>
          <a-form-item label="推理镜像（可选择已有镜像或输入新镜像）">
            <a-auto-complete
              v-model:value="form.image"
              :options="inferenceImageOptions"
              :filter-option="filterLabelOption"
              placeholder="选择已有推理镜像，或输入新镜像地址"
              style="width: 100%"
            />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="副本数"><a-input-number v-model:value="form.replicas" :min="1" :max="64" class="full-width" /></a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="最大并发（0 表示不限）"><a-input-number v-model:value="form.maxConcurrency" :min="0" class="full-width" /></a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="8">
              <a-form-item label="最小副本"><a-input-number v-model:value="form.minReplicas" :min="1" :max="64" class="full-width" /></a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item label="最大副本"><a-input-number v-model:value="form.maxReplicas" :min="1" :max="64" class="full-width" /></a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item label="每副本 GPU"><a-input-number v-model:value="form.gpuPerReplica" :min="0" :max="8" class="full-width" /></a-form-item>
            </a-col>
          </a-row>
          <a-form-item label="自动扩缩容">
            <a-switch v-model:checked="form.autoscalingEnabled" checked-children="开启" un-checked-children="关闭" />
            <span class="field-hint inline-hint">按目标并发 / P95 延迟 / GPU KV Cache 使用率在 min-max 副本间扩缩</span>
          </a-form-item>
          <template v-if="form.autoscalingEnabled">
            <a-row :gutter="12">
              <a-col :span="8"><a-form-item label="目标 P95 延迟 (ms)"><a-input-number v-model:value="form.targetLatencyMs" :min="0" class="full-width" /></a-form-item></a-col>
              <a-col :span="8"><a-form-item label="目标并发"><a-input-number v-model:value="form.targetConcurrency" :min="0" class="full-width" /></a-form-item></a-col>
              <a-col :span="8"><a-form-item label="目标 GPU KV Cache (0-1)"><a-input-number v-model:value="form.targetGpuCacheUsage" :min="0" :max="1" :step="0.05" class="full-width" /></a-form-item></a-col>
            </a-row>
            <a-row :gutter="12">
              <a-col :span="12"><a-form-item label="扩容冷却 (秒)"><a-input-number v-model:value="form.scaleUpCooldownSeconds" :min="0" class="full-width" /></a-form-item></a-col>
              <a-col :span="12"><a-form-item label="缩容静默 (秒)"><a-input-number v-model:value="form.scaleDownAfterSeconds" :min="0" class="full-width" /></a-form-item></a-col>
            </a-row>
          </template>
          <a-form-item label="环境变量（JSON）"><a-textarea v-model:value="form.env" :rows="3" placeholder='{"KEY":"value"}' /></a-form-item>
        </a-form>
      </FormModal>

      <a-modal
        v-model:open="scaleOpen"
        title="调整副本数"
        :confirm-loading="scaleSubmitting"
        ok-text="确认调整"
        cancel-text="取消"
        @ok="submitScale"
      >
        <p class="scale-desc">调整推理服务 <code class="mono">{{ scaleTarget?.id }}</code> 的期望副本数：</p>
        <a-input-number v-model:value="scaleReplicas" :min="1" :max="64" class="full-width" />
      </a-modal>

      <a-modal
        v-model:open="releaseOpen"
        title="发布新版本"
        :confirm-loading="releaseSubmitting"
        ok-text="发布并保存回滚快照"
        cancel-text="取消"
        @ok="submitRelease"
      >
        <a-alert
          type="info"
          show-icon
          style="margin-bottom: var(--space-3)"
          :message="`服务 ${releaseTarget?.id}：当前版本 ${releaseTarget?.modelVersion || 'v1'}`"
          :description="releaseTarget?.previousModelVersion ? `上次版本 ${releaseTarget.previousModelVersion} 已作为回滚快照保存` : '发布后旧版本信息会保存，可通过“回滚”一键恢复'"
        />
        <a-form layout="vertical">
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="目标模型版本" required>
                <a-auto-complete
                  v-model:value="releaseForm.modelVersion"
                  :options="releaseVersionOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已注册版本，或输入版本号（如 v2）"
                  style="width: 100%"
                  @change="onReleaseModelVersionChange"
                />
                <div class="field-hint">
                  {{ releaseForm.modelVersionRef ? `已关联模型版本：${releaseForm.modelVersionRef}` : '未关联注册表版本时按版本号字符串发布' }}
                </div>
              </a-form-item>
            </a-col>
            <a-col :span="12"><a-form-item label="副本数"><a-input-number v-model:value="releaseForm.replicas" :min="1" :max="64" class="full-width" /></a-form-item></a-col>
          </a-row>
          <a-form-item label="推理镜像（可选择已有镜像或输入新镜像）">
            <a-auto-complete
              v-model:value="releaseForm.image"
              :options="inferenceImageOptions"
              :filter-option="filterLabelOption"
              placeholder="选择已有推理镜像，或输入新镜像地址"
              style="width: 100%"
            />
          </a-form-item>
          <a-form-item label="最大并发（0 表示不限）"><a-input-number v-model:value="releaseForm.maxConcurrency" :min="0" class="full-width" /></a-form-item>
        </a-form>
      </a-modal>

      <a-modal
        v-model:open="autoOpen"
        title="自动扩缩容配置"
        :confirm-loading="autoSubmitting"
        ok-text="保存配置"
        cancel-text="取消"
        @ok="submitAuto"
      >
        <p class="scale-desc">服务 <code class="mono">{{ autoTarget?.id }}</code>：按阈值在最小/最大副本间自动扩缩。</p>
        <a-form layout="vertical">
          <a-form-item label="自动扩缩">
            <a-switch v-model:checked="autoForm.autoscalingEnabled" checked-children="开启" un-checked-children="关闭" />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="8"><a-form-item label="最小副本"><a-input-number v-model:value="autoForm.minReplicas" :min="1" :max="64" class="full-width" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="最大副本"><a-input-number v-model:value="autoForm.maxReplicas" :min="1" :max="64" class="full-width" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="最大并发"><a-input-number v-model:value="autoForm.maxConcurrency" :min="0" class="full-width" /></a-form-item></a-col>
          </a-row>
          <template v-if="autoForm.autoscalingEnabled">
            <a-row :gutter="12">
              <a-col :span="8"><a-form-item label="目标 P95 延迟 (ms)"><a-input-number v-model:value="autoForm.targetLatencyMs" :min="0" class="full-width" /></a-form-item></a-col>
              <a-col :span="8"><a-form-item label="目标并发"><a-input-number v-model:value="autoForm.targetConcurrency" :min="0" class="full-width" /></a-form-item></a-col>
              <a-col :span="8"><a-form-item label="目标 KV Cache (0-1)"><a-input-number v-model:value="autoForm.targetGpuCacheUsage" :min="0" :max="1" :step="0.05" class="full-width" /></a-form-item></a-col>
            </a-row>
            <a-row :gutter="12">
              <a-col :span="12"><a-form-item label="扩容冷却 (秒)"><a-input-number v-model:value="autoForm.scaleUpCooldownSeconds" :min="0" class="full-width" /></a-form-item></a-col>
              <a-col :span="12"><a-form-item label="缩容静默 (秒)"><a-input-number v-model:value="autoForm.scaleDownAfterSeconds" :min="0" class="full-width" /></a-form-item></a-col>
            </a-row>
          </template>
        </a-form>
      </a-modal>

      <a-drawer v-model:open="canaryOpen" title="灰度发布观察" :width="600">
        <a-alert
          type="info"
          show-icon
          style="margin-bottom: var(--space-3)"
          :message="`模型 ${canaryModel} 的 Canary 路由实时窗口`"
          description="灰度权重由网关路由中的 Canary 配置控制；错误率或平均延迟超过网关门禁阈值时自动回滚并进入冷却期。"
        />
        <a-alert v-if="canaryError" type="error" show-icon style="margin-bottom: var(--space-3)" :message="canaryError" />
        <a-alert
          v-else-if="!canaryLoading && !canaryRows.length"
          type="warning"
          show-icon
          message="当前模型未配置灰度路由"
          description="请联系管理员在网关路由中为目标 Provider 配置 Canary 权重，之后可在此观察灰度窗口统计。"
        />
        <a-table
          v-if="canaryRows.length"
          :data-source="canaryRows"
          :loading="canaryLoading"
          :pagination="false"
          row-key="provider"
          size="small"
        >
          <a-table-column key="provider" title="灰度 Provider" data-index="provider" />
          <a-table-column key="weight" title="权重" data-index="weight" :width="80" />
          <a-table-column key="requests" title="请求数" :width="90">
            <template #default="{ record }">{{ record.stats?.requests ?? '—' }}</template>
          </a-table-column>
          <a-table-column key="errors" title="错误数" :width="90">
            <template #default="{ record }">{{ record.stats?.errors ?? '—' }}</template>
          </a-table-column>
          <a-table-column key="errorRate" title="错误率" :width="100">
            <template #default="{ record }">{{ formatRate(record.stats?.errorRate) }}</template>
          </a-table-column>
          <a-table-column key="latency" title="平均延迟" :width="110">
            <template #default="{ record }">{{ formatLatency(record.stats?.avgLatencyMs) }}</template>
          </a-table-column>
        </a-table>
      </a-drawer>
    </template>
  </ListPage>
</template>

<style scoped>
.perm-hint { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); margin-left: var(--space-1); }
.cell-main { font-size: var(--font-size-base); color: var(--mcp-text-strong); font-weight: 500; }
.cell-sub { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); margin-top: var(--space-0-5); line-height: 1.4; }
.cell-muted { color: var(--mcp-text-muted); }
.row-actions { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.field-hint { margin-top: var(--space-1); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.5; }
.inline-hint { margin-left: var(--space-2); }
.full-width { width: 100%; }
.scale-desc { margin: 0 0 var(--space-3); font-size: var(--font-size-base); color: var(--mcp-text-soft); }
</style>