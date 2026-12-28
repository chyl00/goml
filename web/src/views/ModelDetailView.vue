<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ApiOutlined, ArrowLeftOutlined, AuditOutlined, CopyOutlined, ExperimentOutlined,
  ReloadOutlined, ThunderboltOutlined,
} from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { LLMModel, LLMProvider, LLMModelRoute } from '@/shared/types'
import { getErrorMessage } from '@/shared/utils/error'
import message from '@/shared/utils/message'

const route = useRoute()
const router = useRouter()

const loading = ref(true)
const error = ref('')
const model = ref<LLMModel | null>(null)
const providers = ref<LLMProvider[]>([])

const modelId = computed(() => (typeof route.params.id === 'string' ? route.params.id : ''))

const CAP_LABELS: Record<string, string> = {
  chat: '对话', completion: '文本生成', reasoning: '深度推理', embedding: '向量', vision: '视觉理解', code: '代码', tools: '工具调用',
}

const PROVIDER_TYPES: Record<string, string> = {
  bailian: '阿里云百炼', volcengine_ark: '火山方舟', openai_compatible: 'OpenAI 兼容', local_vllm: '本地 vLLM', mock: 'Mock',
}

function capLabel(cap: string): string {
  return CAP_LABELS[cap] ?? cap
}

function providerTypeLabel(type?: string): string {
  return PROVIDER_TYPES[type ?? ''] ?? type ?? '未知类型'
}

function formatContext(tokens?: number): string {
  if (!tokens) return '未声明'
  if (tokens >= 1024 && tokens % 1024 === 0) return `${tokens / 1024}K`
  if (tokens >= 1000) return `${Math.round(tokens / 100) / 10}K`
  return String(tokens)
}

function formatPrice(value?: number): string {
  if (!value || value <= 0) return '—'
  return `¥${value}`
}

const providerMap = computed<Record<string, LLMProvider>>(() => {
  const map: Record<string, LLMProvider> = {}
  for (const p of providers.value) map[p.name] = p
  return map
})

interface RouteRow extends LLMModelRoute {
  key: string
  providerTypeLabel: string
  status: 'ready' | 'disabled' | 'unconfigured' | 'local'
  statusText: string
}

const routeRows = computed<RouteRow[]>(() => {
  return (model.value?.routes ?? []).map((r, index) => {
    const info = providerMap.value[r.provider]
    let status: RouteRow['status'] = 'unconfigured'
    let statusText = '未匹配 Provider'
    if (r.local) {
      status = 'local'
      statusText = '本地推理服务'
    } else if (info) {
      if (info.disabled) {
        status = 'disabled'
        statusText = '已禁用'
      } else if (info.configured) {
        status = 'ready'
        statusText = '已就绪'
      } else {
        status = 'unconfigured'
        statusText = '未配置密钥'
      }
    }
    return {
      ...r,
      key: `${r.provider}-${index}`,
      providerTypeLabel: r.local ? '本地部署' : providerTypeLabel(info?.type ?? r.providerType),
      status,
      statusText,
    }
  })
})

const relatedProviders = computed<LLMProvider[]>(() => {
  const names = new Set((model.value?.routes ?? []).filter((r) => !r.local).map((r) => r.provider))
  return providers.value.filter((p) => names.has(p.name))
})

const hasUsableRoute = computed(() => (model.value?.routes ?? []).length > 0)

const curlExample = computed(() => {
  const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8080'
  const id = model.value?.id ?? ''
  return `curl -X POST ${origin}/v1/chat/completions \\\n  -H "Authorization: Bearer $MCP_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"${id}","messages":[{"role":"user","content":"你好"}],"stream":true}'`
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [models, providerList] = await Promise.all([apiGet.llmModels(), apiGet.llmProviders()])
    providers.value = Array.isArray(providerList) ? providerList : []
    const list = Array.isArray(models) ? models : []
    model.value = list.find((m) => m.id === modelId.value) ?? null
  } catch (e) {
    error.value = getErrorMessage(e, '加载模型详情失败')
    model.value = null
  } finally {
    loading.value = false
  }
}

function goPlayground() {
  if (!model.value) return
  router.push({ path: '/playground', query: { model: model.value.id } })
}

function goDeploy() {
  if (!model.value) return
  router.push({ path: '/inference', query: { model: model.value.id } })
}

function goEvaluation() {
  if (!model.value) return
  router.push({ path: '/evaluations', query: { model: model.value.id } })
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    message.success(`${label}已复制`)
  } catch {
    message.warning('复制失败，请手动选择文本复制')
  }
}

onMounted(load)
watch(() => route.params.id, () => { if (route.path.startsWith('/model-market/')) void load() })
</script>

<template>
  <div class="page model-detail-page">
    <div class="detail-topbar">
      <a-button type="link" class="back-link" @click="router.push('/model-market')">
        <ArrowLeftOutlined aria-hidden="true" /> 返回模型广场
      </a-button>
      <a-button :loading="loading" @click="load">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </div>

    <div v-if="loading" class="detail-skeleton" aria-busy="true" aria-label="模型详情加载中">
      <div class="skeleton-card">
        <div class="skeleton-line w-30 tall" />
        <div class="skeleton-line w-70" />
        <div class="skeleton-line w-90" />
        <div class="skeleton-line w-50" />
      </div>
      <div class="skeleton-grid">
        <div v-for="i in 2" :key="i" class="skeleton-card">
          <div class="skeleton-line w-40" />
          <div class="skeleton-line w-90" />
          <div class="skeleton-line w-70" />
        </div>
      </div>
    </div>

    <a-alert v-else-if="error" type="error" show-icon :message="error">
      <template #action>
        <a-button size="small" danger @click="load">重试</a-button>
      </template>
    </a-alert>

    <section v-else-if="!model" class="empty-panel">
      <a-empty :description="`未找到模型「${modelId}」，可能已从网关配置中移除`">
        <a-button type="primary" @click="router.push('/model-market')">返回模型广场</a-button>
      </a-empty>
    </section>

    <template v-else>
      <section class="detail-hero">
        <div class="hero-main">
          <span class="hero-avatar" aria-hidden="true">{{ model.id.slice(0, 1).toUpperCase() }}</span>
          <div class="hero-copy">
            <div class="hero-title-row">
              <h1 class="hero-title">{{ model.id }}</h1>
              <button type="button" class="copy-id" @click="copyText(model.id, '模型 ID')">
                <CopyOutlined aria-hidden="true" /> 复制 ID
              </button>
            </div>
            <p class="hero-desc">{{ model.description || '该模型暂无描述信息，可在网关配置中补充。' }}</p>
            <div class="hero-badges">
              <span v-if="model.hasLocal" class="detail-badge local">本地可部署</span>
              <span v-if="model.version" class="detail-badge">版本 {{ model.version }}</span>
              <span v-for="cap in model.capabilities ?? []" :key="cap" class="detail-badge">{{ capLabel(cap) }}</span>
              <span v-if="!hasUsableRoute" class="detail-badge muted">未配置可用路由</span>
            </div>
          </div>
        </div>
        <div class="hero-actions">
          <a-button type="primary" :disabled="!hasUsableRoute" @click="goPlayground">
            <ThunderboltOutlined aria-hidden="true" /> 在线体验
          </a-button>
          <a-button :disabled="!model.hasLocal" @click="goDeploy">
            <ApiOutlined aria-hidden="true" /> 部署服务
          </a-button>
          <a-button @click="goEvaluation">
            <AuditOutlined aria-hidden="true" /> 发起评测
          </a-button>
        </div>
      </section>

      <div class="detail-grid">
        <div class="detail-main">
          <section class="detail-card">
            <div class="card-head">
              <h2 class="card-title">路由与价格</h2>
              <span class="card-sub">共 {{ routeRows.length }} 条路由通道，调用时按权重与熔断状态自动调度</span>
            </div>
            <div v-if="!routeRows.length" class="card-empty">
              <a-empty description="该模型尚未绑定任何 Provider 路由，请先在网关配置中完成绑定" />
            </div>
            <a-table v-else :data-source="routeRows" row-key="key" :pagination="false" size="small" :scroll="{ x: 720 }">
              <a-table-column key="provider" title="Provider" data-index="provider" :width="150">
                <template #default="{ record }">
                  <strong class="mono">{{ record.local ? 'local' : record.provider }}</strong>
                </template>
              </a-table-column>
              <a-table-column key="type" title="类型" data-index="providerTypeLabel" :width="130" />
              <a-table-column key="upstreamModel" title="上游模型" data-index="upstreamModel" :width="170">
                <template #default="{ record }">{{ record.upstreamModel || '同名映射' }}</template>
              </a-table-column>
              <a-table-column key="weight" title="权重" data-index="weight" :width="80">
                <template #default="{ record }">{{ record.weight ?? '—' }}</template>
              </a-table-column>
              <a-table-column key="price" title="输入 / 输出（每百万 tokens）" :width="200">
                <template #default="{ record }">
                  <span v-if="record.local || ((record.price?.inputPerMillion ?? 0) <= 0 && (record.price?.outputPerMillion ?? 0) <= 0)">本地 / 免费</span>
                  <span v-else>{{ formatPrice(record.price?.inputPerMillion) }} / {{ formatPrice(record.price?.outputPerMillion) }}</span>
                </template>
              </a-table-column>
              <a-table-column key="status" title="状态" :width="130">
                <template #default="{ record }">
                  <span class="status-pill" :class="record.status">
                    <span class="status-dot" aria-hidden="true" />{{ record.statusText }}
                  </span>
                  <span v-if="record.canary" class="canary-pill">灰度</span>
                </template>
              </a-table-column>
            </a-table>
          </section>

          <section class="detail-card">
            <div class="card-head">
              <h2 class="card-title">关联 Provider</h2>
              <span class="card-sub">仅展示该模型路由引用的接入配置（密钥已脱敏）</span>
            </div>
            <div v-if="!relatedProviders.length" class="card-empty">
              <a-empty description="暂无可展示的云端 Provider，路由可能仅指向本地部署或配置未匹配" />
            </div>
            <div v-else class="provider-list">
              <article v-for="p in relatedProviders" :key="p.name" class="provider-row">
                <div class="provider-main">
                  <strong>{{ p.name }}</strong>
                  <span class="provider-type">{{ providerTypeLabel(p.type) }}</span>
                </div>
                <div class="provider-meta">
                  <span class="mono">{{ p.baseUrl || '未配置 Base URL' }}</span>
                  <span>{{ p.models?.length ?? 0 }} 个模型绑定</span>
                  <span v-if="p.timeoutSeconds">超时 {{ p.timeoutSeconds }}s</span>
                </div>
                <span class="status-pill" :class="p.configured && !p.disabled ? 'ready' : p.disabled ? 'disabled' : 'unconfigured'">
                  <span class="status-dot" aria-hidden="true" />{{ p.configured && !p.disabled ? '已就绪' : p.disabled ? '已禁用' : '未配置密钥' }}
                </span>
              </article>
            </div>
          </section>

          <section class="detail-card">
            <div class="card-head">
              <h2 class="card-title">OpenAI 兼容调用示例</h2>
              <span class="card-sub">使用推理 API Key 调用平台网关 `/v1/chat/completions`</span>
            </div>
            <div class="curl-block">
              <div class="curl-head">
                <span>bash</span>
                <button type="button" class="curl-copy" @click="copyText(curlExample, '调用示例')"><CopyOutlined aria-hidden="true" /> 复制</button>
              </div>
              <pre class="curl-code"><code>{{ curlExample }}</code></pre>
            </div>
          </section>
        </div>

        <aside class="detail-side">
          <section class="detail-card">
            <h2 class="card-title">模型规格</h2>
            <dl class="spec-list">
              <div><dt>模型 ID</dt><dd class="mono">{{ model.id }}</dd></div>
              <div><dt>模型类型</dt><dd>{{ model.modelType || '未声明' }}</dd></div>
              <div><dt>版本</dt><dd>{{ model.version || '未声明' }}</dd></div>
              <div><dt>上下文窗口</dt><dd>{{ formatContext(model.contextWindow) }}</dd></div>
              <div><dt>最大输出</dt><dd>{{ formatContext(model.maxOutput) }}</dd></div>
              <div><dt>模型限流</dt><dd>{{ model.rateLimitRpm ? `${model.rateLimitRpm} RPM` : '按 API Key 配额' }}</dd></div>
              <div><dt>可用路由</dt><dd>{{ routeRows.length }} 条</dd></div>
              <div><dt>本地部署</dt><dd>{{ model.hasLocal ? '支持' : '不支持' }}</dd></div>
              <div><dt>能力标签</dt><dd>{{ (model.capabilities ?? []).map(capLabel).join('、') || '未声明' }}</dd></div>
              <div v-if="model.docsUrl"><dt>模型文档</dt><dd><a :href="model.docsUrl" target="_blank" rel="noopener noreferrer">查看官方文档</a></dd></div>
              <div>
                <dt>参考价格</dt>
                <dd>
                  <template v-if="routeRows.some((r) => !r.local && ((r.price?.inputPerMillion ?? 0) > 0 || (r.price?.outputPerMillion ?? 0) > 0))">
                    <div v-for="r in routeRows.filter((x) => !x.local && ((x.price?.inputPerMillion ?? 0) > 0 || (x.price?.outputPerMillion ?? 0) > 0))" :key="r.key" class="price-line">
                      <span>{{ r.provider }}</span>
                      <span>入 {{ formatPrice(r.price?.inputPerMillion) }} / 出 {{ formatPrice(r.price?.outputPerMillion) }}</span>
                    </div>
                  </template>
                  <template v-else>本地 / 免费</template>
                </dd>
              </div>
            </dl>
          </section>

          <section class="detail-card">
            <h2 class="card-title">相关操作</h2>
            <div class="side-actions">
              <a-button block :disabled="!hasUsableRoute" @click="goPlayground"><ExperimentOutlined aria-hidden="true" /> 在体验中心流式对话</a-button>
              <a-button block @click="goEvaluation"><AuditOutlined aria-hidden="true" /> 创建模型评测任务</a-button>
              <a-button block :disabled="!model.hasLocal" @click="goDeploy"><ApiOutlined aria-hidden="true" /> 部署为推理服务</a-button>
            </div>
          </section>
        </aside>
      </div>
    </template>
  </div>
</template>

<style scoped>
.model-detail-page { display: flex; flex-direction: column; gap: var(--space-4); }
.detail-topbar { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
.back-link { padding-left: 0; }
.detail-hero {
  display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-5); flex-wrap: wrap;
  background: var(--mcp-surface); border: 1px solid var(--mcp-border); border-radius: var(--mcp-radius-xl);
  padding: var(--space-5); box-shadow: var(--mcp-shadow-card);
}
.hero-main { display: flex; gap: var(--space-4); min-width: 0; flex: 1; }
.hero-avatar {
  width: 52px; height: 52px; border-radius: var(--mcp-radius-lg); background: var(--mcp-brand-gradient);
  color: var(--mcp-white); font-size: var(--font-size-2xl); font-weight: 700; display: inline-flex;
  align-items: center; justify-content: center; flex-shrink: 0;
}
.hero-copy { min-width: 0; display: flex; flex-direction: column; gap: var(--space-2); }
.hero-title-row { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.hero-title { margin: 0; font-size: var(--font-size-2xl); font-weight: 700; color: var(--mcp-text-strong); overflow-wrap: anywhere; }
.copy-id {
  border: 1px solid var(--mcp-border); background: var(--mcp-surface-muted); color: var(--mcp-text-soft);
  border-radius: var(--mcp-radius-pill); padding: 2px var(--space-2); font-size: var(--font-size-2xs);
  display: inline-flex; align-items: center; gap: var(--space-1); cursor: pointer;
}
.copy-id:hover { color: var(--mcp-primary); border-color: var(--mcp-primary-border-soft); }
.hero-desc { margin: 0; color: var(--mcp-text-soft); line-height: 1.7; max-width: 70ch; }
.hero-badges { display: flex; flex-wrap: wrap; gap: var(--space-1-5); }
.detail-badge {
  font-size: var(--font-size-xs); padding: 2px var(--space-2); border-radius: var(--mcp-radius-pill);
  background: var(--mcp-indigo-soft); color: var(--mcp-indigo);
}
.detail-badge.local { background: var(--mcp-success-soft); color: var(--mcp-success); }
.detail-badge.muted { background: var(--mcp-surface-muted); color: var(--mcp-text-muted); }
.hero-actions { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; }
.detail-grid { display: grid; grid-template-columns: minmax(0, 1fr) 320px; gap: var(--space-4); align-items: start; }
.detail-main, .detail-side { display: flex; flex-direction: column; gap: var(--space-4); min-width: 0; }
.detail-card {
  background: var(--mcp-surface); border: 1px solid var(--mcp-border); border-radius: var(--mcp-radius-xl);
  padding: var(--space-4); box-shadow: var(--mcp-shadow-card); min-width: 0;
}
.card-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; margin-bottom: var(--space-3); }
.card-title { margin: 0; font-size: var(--font-size-base); font-weight: 650; color: var(--mcp-text-strong); }
.card-sub { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.card-empty { padding: var(--space-3) 0; }
.status-pill {
  display: inline-flex; align-items: center; gap: var(--space-1); font-size: var(--font-size-xs);
  padding: 1px var(--space-2); border-radius: var(--mcp-radius-pill); background: var(--mcp-surface-muted); color: var(--mcp-text-soft);
}
.status-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.status-pill.ready { background: var(--mcp-success-soft); color: var(--mcp-success); }
.status-pill.disabled { background: var(--mcp-danger-soft, var(--mcp-warning-soft)); color: var(--mcp-danger, var(--mcp-warning)); }
.status-pill.unconfigured { background: var(--mcp-warning-soft); color: var(--mcp-warning); }
.status-pill.local { background: var(--mcp-indigo-soft); color: var(--mcp-indigo); }
.canary-pill {
  margin-left: var(--space-1); font-size: var(--font-size-3xs); padding: 1px var(--space-1-5);
  border-radius: var(--mcp-radius-pill); background: var(--mcp-purple-soft); color: var(--mcp-purple);
}
.provider-list { display: flex; flex-direction: column; gap: var(--space-2-5); }
.provider-row {
  display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap;
  padding: var(--space-3); border: 1px solid var(--mcp-border-soft); border-radius: var(--mcp-radius-lg);
  background: var(--mcp-surface-muted);
}
.provider-main { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 120px; }
.provider-type { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.provider-meta { display: flex; gap: var(--space-3); flex-wrap: wrap; font-size: var(--font-size-xs); color: var(--mcp-text-muted); flex: 1; min-width: 200px; }
.curl-block {
  margin: 0; background: var(--mcp-code-bg, var(--mcp-surface-muted)); border: 1px solid var(--mcp-border-soft);
  border-radius: var(--mcp-radius-lg); padding: var(--space-3); overflow-x: auto; color: var(--mcp-text-strong);
  font-size: var(--font-size-xs); line-height: 1.7;
}
.curl-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--space-2); color: var(--mcp-text-muted); }
.curl-code { margin: 0; overflow-x: auto; font-size: var(--font-size-xs); line-height: 1.7; color: var(--mcp-text-strong); }
.curl-copy {
  border: 1px solid var(--mcp-border); background: var(--mcp-surface); color: var(--mcp-text-soft);
  border-radius: var(--mcp-radius-pill); padding: 1px var(--space-2); font-size: var(--font-size-2xs);
  display: inline-flex; align-items: center; gap: var(--space-1); cursor: pointer;
}
.spec-list { margin: 0; display: flex; flex-direction: column; gap: var(--space-2-5); }
.spec-list > div { display: flex; flex-direction: column; gap: var(--space-0-5); }
.spec-list dt { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.spec-list dd { margin: 0; font-size: var(--font-size-base); color: var(--mcp-text-strong); overflow-wrap: anywhere; }
.price-line { display: flex; justify-content: space-between; gap: var(--space-2); font-size: var(--font-size-xs); color: var(--mcp-text-soft); }
.side-actions { display: flex; flex-direction: column; gap: var(--space-2); }
.detail-skeleton { display: flex; flex-direction: column; gap: var(--space-4); }
.skeleton-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-4); }
.skeleton-card {
  background: var(--mcp-surface); border: 1px solid var(--mcp-border); border-radius: var(--mcp-radius-xl);
  padding: var(--space-5); display: flex; flex-direction: column; gap: var(--space-2-5);
}
.skeleton-line { height: 12px; border-radius: var(--mcp-radius-pill); background: var(--mcp-surface-hover); animation: pulse 1.2s ease-in-out infinite alternate; }
.skeleton-line.tall { height: 22px; }
.w-30 { width: 30%; } .w-40 { width: 40%; } .w-50 { width: 50%; } .w-70 { width: 70%; } .w-90 { width: 90%; }
@keyframes pulse { from { opacity: 0.55; } to { opacity: 1; } }
@media (max-width: 1024px) {
  .detail-grid { grid-template-columns: 1fr; }
  .skeleton-grid { grid-template-columns: 1fr; }
}
</style>