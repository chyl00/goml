<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import {
  ApiOutlined, AppstoreOutlined, CloudServerOutlined, ExperimentOutlined, ReloadOutlined,
  SearchOutlined, ThunderboltOutlined,
} from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { LLMModel, LLMProvider } from '@/shared/types'
import { useAsyncData } from '@/shared/composables/useAsyncData'

const router = useRouter()

const { data, loading, error, reload } = useAsyncData(
  async () => {
    const [models, providers] = await Promise.all([apiGet.llmModels(), apiGet.llmProviders()])
    return {
      models: Array.isArray(models) ? (models as LLMModel[]) : [],
      providers: Array.isArray(providers) ? (providers as LLMProvider[]) : [],
    }
  },
  { models: [] as LLMModel[], providers: [] as LLMProvider[] },
  { notify: false },
)
onMounted(() => reload())

const search = ref('')
const activeCap = ref('all')
const activeProvider = ref('all')
const priceFilter = ref('all')
const contextFilter = ref('all')
const compareIds = ref<string[]>([])
const compareOpen = ref(false)
const MAX_COMPARE = 3
const MODEL_TYPE_LABELS: Record<string, string> = {
  chat: '对话 / 文本生成',
  embedding: 'Embedding 向量',
  rerank: '重排序',
  audio: '语音',
  image: '图像',
}

const CAP_LABELS: Record<string, string> = {
  chat: '对话',
  completion: '文本生成',
  reasoning: '深度推理',
  embedding: '向量',
  vision: '视觉理解',
  code: '代码',
  tools: '工具调用',
}

function capLabel(cap: string): string {
  return CAP_LABELS[cap] ?? cap
}

const capabilityOptions = computed(() => {
  const set = new Set<string>()
  for (const m of data.value.models) {
    for (const c of m.capabilities ?? []) set.add(c)
  }
  return [...set].sort()
})

const providerOptions = computed(() => {
  const set = new Set<string>()
  for (const m of data.value.models) {
    for (const name of routeLabel(m)) set.add(name)
  }
  return [...set].sort().map((name) => ({ label: name === '本地部署' ? name : `Provider：${name}`, value: name }))
})

const contextOptions = [
  { label: '上下文不限', value: 'all' },
  { label: '≥ 8K', value: '8192' },
  { label: '≥ 32K', value: '32768' },
  { label: '≥ 128K', value: '131072' },
]

const priceOptions = [
  { label: '价格不限', value: 'all' },
  { label: '免费 / 本地', value: 'free' },
  { label: '付费云端', value: 'paid' },
]

const hasActiveFilter = computed(() =>
  Boolean(search.value.trim()) || activeCap.value !== 'all' || activeProvider.value !== 'all' || priceFilter.value !== 'all' || contextFilter.value !== 'all',
)

function resetFilters() {
  search.value = ''
  activeCap.value = 'all'
  activeProvider.value = 'all'
  priceFilter.value = 'all'
  contextFilter.value = 'all'
}

const filteredModels = computed(() => {
  const q = search.value.trim().toLowerCase()
  const minContext = contextFilter.value === 'all' ? 0 : Number(contextFilter.value)
  return data.value.models.filter((m) => {
    if (activeCap.value !== 'all' && !(m.capabilities ?? []).includes(activeCap.value)) return false
    if (activeProvider.value !== 'all' && !routeLabel(m).includes(activeProvider.value)) return false
    if (priceFilter.value === 'free' && !pricingInfo(m).free) return false
    if (priceFilter.value === 'paid' && pricingInfo(m).free) return false
    if (minContext > 0 && (m.contextWindow ?? 0) < minContext) return false
    if (!q) return true
    return (
      m.id.toLowerCase().includes(q) ||
      (m.description ?? '').toLowerCase().includes(q) ||
      (m.capabilities ?? []).some((c) => c.toLowerCase().includes(q))
    )
  })
})

const metrics = computed(() => {
  const models = data.value.models
  const usable = models.filter((m) => (m.routes ?? []).length > 0).length
  const configuredProviders = data.value.providers.filter((p) => p.configured).length
  const localModels = models.filter((m) => m.hasLocal).length
  return { total: models.length, usable, configuredProviders, localModels }
})

function formatContext(tokens?: number): string {
  if (!tokens) return '未声明'
  if (tokens >= 1024 && tokens % 1024 === 0) return `${tokens / 1024}K`
  if (tokens >= 1000) return `${Math.round(tokens / 100) / 10}K`
  return String(tokens)
}

function providerTypeLabel(type?: string): string {
  const labels: Record<string, string> = {
    bailian: '阿里云百炼',
    volcengine_ark: '火山方舟',
    openai_compatible: 'OpenAI 兼容',
    local_vllm: '本地 vLLM',
    mock: 'Mock',
  }
  return labels[type ?? ''] ?? type ?? '未知类型'
}

function pricingInfo(model: LLMModel): { text: string; free: boolean } {
  const routes = model.routes ?? []
  if (!routes.length) return { text: '未配置路由', free: false }
  const cloudPrices = routes.filter((r) => (r.price?.inputPerMillion ?? 0) > 0 || (r.price?.outputPerMillion ?? 0) > 0)
  if (!cloudPrices.length) return { text: '本地 / 免费', free: true }
  const minIn = Math.min(...cloudPrices.map((r) => r.price?.inputPerMillion ?? 0))
  const minOut = Math.min(...cloudPrices.map((r) => r.price?.outputPerMillion ?? 0))
  return { text: `¥${minIn} / ¥${minOut} 每百万 tokens`, free: false }
}

function routeLabel(model: LLMModel): string[] {
  const names = (model.routes ?? []).map((r) => (r.local ? '本地部署' : r.provider))
  return [...new Set(names)]
}

function canTry(model: LLMModel): boolean {
  return (model.routes ?? []).length > 0
}

function goPlayground(model: LLMModel) {
  router.push({ path: '/playground', query: { model: model.id } })
}

function goDeploy(model: LLMModel) {
  router.push({ path: '/inference', query: { model: model.id } })
}

function goDetail(model: LLMModel) {
  router.push({ path: `/model-market/${encodeURIComponent(model.id)}` })
}

function modelTypeLabel(model: LLMModel): string {
  return MODEL_TYPE_LABELS[model.modelType ?? ''] ?? model.modelType ?? '未声明'
}

function isInCompare(id: string): boolean {
  return compareIds.value.includes(id)
}

function toggleCompare(model: LLMModel) {
  if (isInCompare(model.id)) {
    compareIds.value = compareIds.value.filter((id) => id !== model.id)
    return
  }
  if (compareIds.value.length >= MAX_COMPARE) {
    message.warning(`最多同时对比 ${MAX_COMPARE} 个模型`)
    return
  }
  compareIds.value = [...compareIds.value, model.id]
}

function removeCompare(id: string) {
  compareIds.value = compareIds.value.filter((item) => item !== id)
  if (!compareIds.value.length) compareOpen.value = false
}

function clearCompare() {
  compareIds.value = []
  compareOpen.value = false
}

const compareModels = computed(() => {
  const byId = new Map(data.value.models.map((m) => [m.id, m]))
  return compareIds.value.map((id) => byId.get(id)).filter((m): m is LLMModel => Boolean(m))
})

const compareRows = computed(() => {
  const models = compareModels.value
  return [
    { label: '类型', render: (m: LLMModel) => modelTypeLabel(m) },
    { label: 'Provider', render: (m: LLMModel) => routeLabel(m).join('、') || '无可用路由' },
    { label: '能力标签', render: (m: LLMModel) => (m.capabilities ?? []).map(capLabel).join('、') || '—' },
    { label: '上下文窗口', render: (m: LLMModel) => formatContext(m.contextWindow) },
    { label: '最大输出', render: (m: LLMModel) => formatContext(m.maxOutput) },
    { label: '价格', render: (m: LLMModel) => pricingInfo(m).text },
    { label: '模型限流', render: (m: LLMModel) => (m.rateLimitRpm ? `${m.rateLimitRpm} RPM` : '按 API Key 配额') },
    { label: '版本', render: (m: LLMModel) => m.version || '—' },
    { label: '可用性', render: (m: LLMModel) => (canTry(m) ? '可在线体验' : '未配置可用路由') },
  ]
})
</script>

<template>
  <div class="page market-page">
    <section class="maas-hero" aria-labelledby="market-title">
      <div class="maas-hero-copy">
        <span class="maas-eyebrow"><AppstoreOutlined aria-hidden="true" /> MODEL GALLERY</span>
        <h1 id="market-title" class="maas-hero-title">模型广场</h1>
        <p class="maas-hero-sub">统一浏览平台已接入的本地与云端模型，查看能力、上下文、路由与价格，一键在线体验或部署为推理服务。</p>
        <div class="hero-stats" aria-label="模型目录概览">
          <div class="hero-stat"><strong>{{ metrics.total }}</strong><span>模型数量</span></div>
          <div class="hero-stat"><strong>{{ metrics.usable }}</strong><span>可路由模型</span></div>
          <div class="hero-stat"><strong>{{ metrics.localModels }}</strong><span>支持本地部署</span></div>
          <div class="hero-stat"><strong>{{ metrics.configuredProviders }}</strong><span>已配置 Provider</span></div>
        </div>
      </div>
      <div class="hero-orbit" aria-hidden="true">
        <span class="orbit-ring ring-1" /><span class="orbit-ring ring-2" /><span class="orbit-ring ring-3" />
        <span class="orbit-core"><ExperimentOutlined /></span>
      </div>
    </section>

    <a-alert v-if="error" type="error" show-icon class="market-error" :message="error">
      <template #action>
        <a-button size="small" danger @click="reload()">重试</a-button>
      </template>
    </a-alert>

    <section v-if="data.providers.length" class="provider-strip" aria-labelledby="provider-title">
      <div class="section-head">
        <h2 id="provider-title" class="section-title">已接入 Provider</h2>
        <span class="section-sub">来自网关配置的多厂商接入目录（密钥已脱敏）</span>
      </div>
      <div class="provider-grid">
        <article v-for="p in data.providers" :key="p.name" class="provider-card" :class="{ off: !p.configured || p.disabled }">
          <div class="provider-top">
            <span class="provider-icon"><CloudServerOutlined aria-hidden="true" /></span>
            <div class="provider-copy">
              <strong class="provider-name">{{ p.name }}</strong>
              <span class="provider-type">{{ providerTypeLabel(p.type) }}</span>
            </div>
            <a-tag :color="p.configured && !p.disabled ? 'green' : 'default'" class="provider-tag">
              {{ p.configured && !p.disabled ? '已就绪' : p.disabled ? '已禁用' : '未配置密钥' }}
            </a-tag>
          </div>
          <div class="provider-meta">
            <span>{{ p.models?.length ?? 0 }} 个模型绑定</span>
            <span v-if="p.timeoutSeconds">超时 {{ p.timeoutSeconds }}s</span>
          </div>
        </article>
      </div>
    </section>

    <section class="catalog-section" aria-labelledby="catalog-title">
      <div class="catalog-toolbar">
        <div class="section-head">
          <h2 id="catalog-title" class="section-title">全部模型</h2>
          <span class="section-sub">共 {{ filteredModels.length }} 个结果</span>
        </div>
        <div class="catalog-controls">
          <a-input v-model:value="search" allow-clear placeholder="搜索模型 ID、能力或描述" class="catalog-search" aria-label="搜索模型">
            <template #prefix><SearchOutlined aria-hidden="true" /></template>
          </a-input>
          <a-button :loading="loading" @click="reload()">
            <ReloadOutlined v-if="!loading" aria-hidden="true" />
            刷新
          </a-button>
        </div>
      </div>

      <div class="cap-filter" role="tablist" aria-label="按能力筛选">
        <button type="button" class="cap-chip" :class="{ active: activeCap === 'all' }" role="tab" :aria-selected="activeCap === 'all'" @click="activeCap = 'all'">全部</button>
        <button v-for="cap in capabilityOptions" :key="cap" type="button" class="cap-chip" :class="{ active: activeCap === cap }" role="tab" :aria-selected="activeCap === cap" @click="activeCap = cap">
          {{ capLabel(cap) }}
        </button>
      </div>

      <div class="market-filters" aria-label="模型高级筛选">
        <a-select v-model:value="activeProvider" :options="providerOptions" class="filter-select" aria-label="按 Provider 筛选" />
        <a-select v-model:value="priceFilter" :options="priceOptions" class="filter-select" aria-label="按价格筛选" />
        <a-select v-model:value="contextFilter" :options="contextOptions" class="filter-select" aria-label="按上下文窗口筛选" />
        <a-button v-if="hasActiveFilter" type="link" @click="resetFilters">清空筛选</a-button>
      </div>

      <div v-if="loading" class="model-grid" aria-busy="true" aria-label="模型加载中">
        <div v-for="i in 6" :key="i" class="model-card skeleton-card">
          <div class="skeleton-line w-40" /><div class="skeleton-line w-90" /><div class="skeleton-line w-70" />
          <div class="skeleton-line w-100 tall" />
        </div>
      </div>

      <a-alert v-else-if="error" type="error" show-icon :message="error">
        <template #action><a-button size="small" danger @click="reload()">重新加载</a-button></template>
      </a-alert>

      <div v-else-if="!data.models.length" class="empty-panel">
        <a-empty description="模型目录为空：请先在网关配置中注册模型与 Provider（configs/config.yml 的 gateway.models）">
          <a-button type="primary" @click="reload()">重新加载</a-button>
        </a-empty>
      </div>

      <div v-else-if="!filteredModels.length" class="empty-panel">
        <a-empty description="没有匹配的模型，试试其他关键词或筛选条件">
          <a-button @click="resetFilters">清空筛选</a-button>
        </a-empty>
      </div>

      <div v-else class="model-grid">
        <article v-for="model in filteredModels" :key="model.id" class="model-card">
          <div class="model-head">
            <span class="model-avatar" aria-hidden="true">{{ model.id.slice(0, 1).toUpperCase() }}</span>
            <div class="model-title-wrap">
              <h3 class="model-title">{{ model.id }}</h3>
              <div class="model-badges">
                <span v-if="model.hasLocal" class="mini-badge local">本地可部署</span>
                <span v-if="model.version" class="mini-badge version">{{ model.version }}</span>
                <span v-if="(model.routes ?? []).some((r) => r.canary)" class="mini-badge canary">灰度路由</span>
                <span v-if="!canTry(model)" class="mini-badge muted">未配置可用路由</span>
              </div>
            </div>
          </div>

          <p class="model-desc">{{ model.description || '该模型暂无描述信息，可在网关配置中补充说明。' }}</p>

          <div v-if="(model.capabilities ?? []).length" class="tag-row">
            <span v-for="cap in model.capabilities" :key="cap" class="cap-tag">{{ capLabel(cap) }}</span>
          </div>

          <dl class="model-meta">
            <div class="meta-item">
              <dt>上下文窗口</dt>
              <dd>{{ formatContext(model.contextWindow) }}</dd>
            </div>
            <div class="meta-item">
              <dt>最大输出</dt>
              <dd>{{ formatContext(model.maxOutput) }}</dd>
            </div>
            <div class="meta-item">
              <dt>调用价格</dt>
              <dd :class="{ free: pricingInfo(model).free }">{{ pricingInfo(model).text }}</dd>
            </div>
            <div class="meta-item">
              <dt>模型限流</dt>
              <dd>{{ model.rateLimitRpm ? `${model.rateLimitRpm} RPM` : '按 API Key 配额' }}</dd>
            </div>
            <div class="meta-item full">
              <dt>路由通道</dt>
              <dd class="route-list">
                <span v-if="!routeLabel(model).length" class="route-empty">暂无可用通道</span>
                <span v-for="name in routeLabel(model)" :key="name" class="route-chip">{{ name }}</span>
              </dd>
            </div>
          </dl>

          <div class="model-actions">
            <a-button type="primary" :disabled="!canTry(model)" @click="goPlayground(model)">
              <ThunderboltOutlined aria-hidden="true" /> 在线体验
            </a-button>
            <a-button :disabled="!model.hasLocal" @click="goDeploy(model)">
              <ApiOutlined aria-hidden="true" /> 部署服务
            </a-button>
            <a-button class="compare-toggle" :class="{ active: isInCompare(model.id) }" @click="toggleCompare(model)">
              {{ isInCompare(model.id) ? '移出对比' : '加入对比' }}
            </a-button>
            <a-button type="link" class="detail-link" @click="goDetail(model)">查看详情</a-button>
          </div>
        </article>
      </div>
    </section>

    <div v-if="compareIds.length" class="compare-bar" role="region" aria-label="模型对比栏">
      <div class="compare-bar-info">
        <strong>模型对比</strong>
        <span>{{ compareIds.length }} / {{ MAX_COMPARE }}</span>
      </div>
      <div class="compare-bar-chips">
        <span v-for="m in compareModels" :key="m.id" class="compare-chip">
          {{ m.id }}
          <button type="button" aria-label="移除对比模型" @click="removeCompare(m.id)">×</button>
        </span>
      </div>
      <div class="compare-bar-actions">
        <a-button size="small" @click="clearCompare">清空</a-button>
        <a-button type="primary" size="small" :disabled="compareModels.length < 2" @click="compareOpen = true">
          开始对比{{ compareModels.length < 2 ? '（至少 2 个）' : '' }}
        </a-button>
      </div>
    </div>

    <a-drawer v-model:open="compareOpen" title="模型对比" width="860" :body-style="{ padding: 'var(--space-4)' }">
      <div class="compare-table-wrap">
        <table class="compare-table">
          <thead>
            <tr>
              <th scope="col">对比项</th>
              <th v-for="m in compareModels" :key="m.id" scope="col">
                <span class="compare-model-id">{{ m.id }}</span>
                <button type="button" class="compare-remove" aria-label="移除对比模型" @click="removeCompare(m.id)">移除</button>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in compareRows" :key="row.label">
              <th scope="row">{{ row.label }}</th>
              <td v-for="m in compareModels" :key="m.id">{{ row.render(m) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="compare-hint">价格按目录中的最低路由单价展示；延迟与 Token 用量可在网关用量页查看。</p>
    </a-drawer>
  </div>
</template>

<style scoped>
.market-page {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
}
.hero-stats {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-6);
  margin-top: var(--space-5);
}
.hero-stat {
  display: flex;
  flex-direction: column;
  gap: var(--space-0-5);
}
.hero-stat strong {
  font-size: var(--font-size-3xl);
  line-height: 1.1;
  font-weight: 700;
  color: var(--mcp-text-strong);
  font-variant-numeric: tabular-nums;
}
.hero-stat span { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.hero-orbit {
  position: relative;
  width: 190px;
  height: 140px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}
.orbit-ring {
  position: absolute;
  border-radius: 50%;
  border: 1px solid var(--mcp-primary-border-soft);
  opacity: 0.75;
}
.ring-1 { width: 132px; height: 132px; }
.ring-2 { width: 174px; height: 174px; border-style: dashed; opacity: 0.55; }
.ring-3 { width: 210px; height: 210px; opacity: 0.35; }
.orbit-core {
  width: 62px;
  height: 62px;
  border-radius: var(--mcp-radius-2xl);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-26);
  box-shadow: var(--mcp-shadow-float);
}
.market-error { margin: 0; }
.section-head { display: flex; align-items: baseline; gap: var(--space-2-5); flex-wrap: wrap; }
.section-title { margin: 0; font-size: var(--font-size-lg); font-weight: 650; color: var(--mcp-text-strong); }
.section-sub { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.provider-strip {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-4) var(--space-5);
  box-shadow: var(--mcp-shadow-card);
}
.provider-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
  gap: var(--space-3);
  margin-top: var(--space-3);
}
.provider-card {
  border: 1px solid var(--mcp-border-soft);
  border-radius: var(--mcp-radius-lg);
  padding: var(--space-3);
  background: var(--mcp-surface-muted);
  min-width: 0;
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}
.provider-card:hover { border-color: var(--mcp-primary-border-soft); box-shadow: var(--shadow-1); }
.provider-card.off { opacity: 0.74; }
.provider-top { display: flex; align-items: center; gap: var(--space-2); }
.provider-icon {
  width: 32px;
  height: 32px;
  border-radius: var(--mcp-radius);
  background: var(--mcp-primary-soft);
  color: var(--mcp-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-md);
  flex-shrink: 0;
}
.provider-copy { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; flex: 1; }
.provider-name { font-size: var(--font-size-base); color: var(--mcp-text-strong); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.provider-type { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.provider-tag { margin: 0; flex-shrink: 0; }
.provider-meta {
  margin-top: var(--space-2-5);
  display: flex;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
  flex-wrap: wrap;
}
.catalog-section { display: flex; flex-direction: column; gap: var(--space-3); }
.catalog-toolbar { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
.catalog-controls { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.catalog-search { width: 280px; max-width: 100%; }
.cap-filter { display: flex; flex-wrap: wrap; gap: var(--space-2); }
.market-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}
.filter-select { width: 190px; max-width: 100%; }
.mini-badge.version {
  background: var(--mcp-surface-muted);
  color: var(--mcp-text-soft);
  border: 1px solid var(--mcp-border-soft);
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cap-chip {
  border: 1px solid var(--mcp-border);
  background: var(--mcp-surface);
  color: var(--mcp-text-secondary);
  border-radius: var(--mcp-radius-pill);
  padding: var(--space-1) var(--space-3-5);
  font-size: var(--font-size-xs);
  line-height: 1.6;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}
.cap-chip:hover { border-color: var(--mcp-primary-border); color: var(--mcp-primary); }
.cap-chip.active {
  background: var(--mcp-primary);
  border-color: var(--mcp-primary);
  color: var(--mcp-white);
  font-weight: 600;
}
.model-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-4);
}
.model-card {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  box-shadow: var(--mcp-shadow-card);
  transition: transform 0.16s ease, box-shadow 0.16s ease, border-color 0.16s ease;
}
.model-card:not(.skeleton-card):hover {
  transform: translateY(-2px);
  border-color: var(--mcp-primary-border);
  box-shadow: var(--mcp-shadow-card-hover);
}
.model-head { display: flex; gap: var(--space-2-5); align-items: flex-start; }
.model-avatar {
  width: 38px;
  height: 38px;
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-lg);
  font-weight: 700;
  flex-shrink: 0;
}
.model-title-wrap { min-width: 0; flex: 1; display: flex; flex-direction: column; gap: var(--space-1); }
.model-title {
  margin: 0;
  font-family: var(--font-mono);
  font-size: var(--font-size-md);
  font-weight: 650;
  color: var(--mcp-text-strong);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.model-badges { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.mini-badge {
  display: inline-flex;
  align-items: center;
  font-size: var(--font-size-3xs);
  line-height: 1.5;
  padding: 0 var(--space-1-5);
  border-radius: var(--mcp-radius-pill);
  border: 1px solid var(--mcp-border);
  background: var(--mcp-surface-muted);
  color: var(--mcp-text-secondary);
  white-space: nowrap;
}
.mini-badge.local { background: var(--mcp-success-soft); border-color: var(--mcp-success-border); color: var(--mcp-success-text); }
.mini-badge.canary { background: var(--mcp-warning-soft); border-color: var(--mcp-warning-border); color: var(--mcp-warning-dark); }
.mini-badge.muted { background: var(--mcp-surface-muted); color: var(--mcp-text-muted); }
.model-desc {
  margin: 0;
  font-size: var(--font-size-base);
  line-height: 1.65;
  color: var(--mcp-text-soft);
  min-height: 42px;
}
.tag-row { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.cap-tag {
  font-size: var(--font-size-2xs);
  line-height: 1.6;
  padding: 0 var(--space-2);
  border-radius: var(--mcp-radius-pill);
  background: var(--mcp-indigo-soft);
  color: var(--mcp-indigo);
  border: 1px solid var(--mcp-border-indigo-soft);
}
.model-meta {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-2) var(--space-3);
  margin: 0;
  padding: var(--space-3);
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-surface-muted);
  border: 1px solid var(--mcp-border-soft);
}
.meta-item { min-width: 0; }
.meta-item.full { grid-column: 1 / -1; }
.meta-item dt { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); margin-bottom: var(--space-0-5); }
.meta-item dd { margin: 0; font-size: var(--font-size-base); color: var(--mcp-text-strong); font-weight: 600; }
.meta-item dd.free { color: var(--mcp-price-free-text); }
.route-list { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.route-chip {
  font-size: var(--font-size-2xs);
  font-weight: 500;
  padding: 0 var(--space-1-5);
  border-radius: var(--mcp-radius);
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  color: var(--mcp-text-secondary);
}
.route-empty { font-size: var(--font-size-xs); color: var(--mcp-text-muted); font-weight: 400; }
.model-actions { display: flex; gap: var(--space-2); margin-top: auto; flex-wrap: wrap; }
.model-actions .ant-btn { flex: 1; min-width: 112px; }
.compare-toggle.active {
  border-color: var(--mcp-primary);
  color: var(--mcp-primary);
  background: var(--mcp-primary-soft);
}
.compare-bar {
  position: sticky;
  bottom: var(--space-3);
  z-index: 20;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  flex-wrap: wrap;
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--mcp-primary-border);
  border-radius: var(--mcp-radius-xl);
  background: var(--mcp-surface);
  box-shadow: var(--mcp-shadow-card-hover);
}
.compare-bar-info { display: flex; align-items: baseline; gap: var(--space-2); color: var(--mcp-text-strong); }
.compare-bar-info span { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.compare-bar-chips { display: flex; flex-wrap: wrap; gap: var(--space-1-5); flex: 1; min-width: 180px; }
.compare-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0 var(--space-1) 0 var(--space-2);
  border-radius: var(--mcp-radius-pill);
  border: 1px solid var(--mcp-border);
  background: var(--mcp-surface-muted);
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  color: var(--mcp-text-secondary);
}
.compare-chip button,
.compare-remove {
  border: 0;
  background: transparent;
  color: var(--mcp-text-muted);
  cursor: pointer;
  padding: 0 var(--space-1);
  font-size: var(--font-size-base);
  line-height: 1.2;
}
.compare-chip button:hover,
.compare-remove:hover { color: var(--mcp-danger, #d4380d); }
.compare-bar-actions { display: flex; gap: var(--space-2); margin-left: auto; }
.compare-table-wrap { overflow-x: auto; border: 1px solid var(--mcp-border); border-radius: var(--mcp-radius-lg); }
.compare-table { width: 100%; border-collapse: collapse; min-width: 620px; font-size: var(--font-size-sm); }
.compare-table th,
.compare-table td {
  padding: var(--space-2-5) var(--space-3);
  border-bottom: 1px solid var(--mcp-border-soft);
  text-align: left;
  vertical-align: top;
  color: var(--mcp-text-soft);
}
.compare-table thead th { background: var(--mcp-surface-muted); color: var(--mcp-text-strong); }
.compare-table tbody th { width: 120px; color: var(--mcp-text-muted); font-weight: 500; white-space: nowrap; }
.compare-table tbody tr:last-child th,
.compare-table tbody tr:last-child td { border-bottom: 0; }
.compare-model-id { display: block; font-family: var(--font-mono); font-size: var(--font-size-sm); color: var(--mcp-text-strong); word-break: break-all; }
.compare-remove { padding: 0; margin-top: var(--space-1); font-size: var(--font-size-xs); color: var(--mcp-primary); }
.compare-hint { margin: var(--space-3) 0 0; font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.empty-panel {
  background: var(--mcp-surface);
  border: 1px dashed var(--mcp-border-strong);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-10) var(--space-4);
}
.skeleton-card { pointer-events: none; }
.skeleton-line {
  height: 12px;
  border-radius: var(--mcp-radius-pill);
  background: var(--mcp-surface-hover);
  animation: pulse 1.2s ease-in-out infinite alternate;
}
.skeleton-line.w-40 { width: 40%; }
.skeleton-line.w-70 { width: 70%; }
.skeleton-line.w-90 { width: 90%; }
.skeleton-line.w-100 { width: 100%; }
.skeleton-line.tall { height: 64px; border-radius: var(--mcp-radius); }
@keyframes pulse { from { opacity: 0.55; } to { opacity: 1; } }
@media (max-width: 1180px) {
  .model-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 768px) {
  .market-page { gap: var(--space-4); }
  .hero-orbit { display: none; }
  .hero-stats { gap: var(--space-4); }
  .model-grid { grid-template-columns: 1fr; }
  .catalog-search { width: 100%; }
  .catalog-controls { width: 100%; }
}
@media (max-width: 480px) {
  .model-meta { grid-template-columns: 1fr; }
  .hero-stats { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (prefers-reduced-motion: reduce) {
  .skeleton-line { animation: none; }
  .model-card:not(.skeleton-card):hover { transform: none; }
}
</style>