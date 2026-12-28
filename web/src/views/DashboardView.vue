<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import {
  ApiOutlined, AppstoreOutlined, CheckCircleOutlined, ExperimentOutlined, LineChartOutlined,
  ReloadOutlined, RocketOutlined, ThunderboltOutlined,
} from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { InferenceService, LLMModel, QuickStartStep, StatsResp, Task, TrainingJob } from '@/shared/types'
import { useAsyncData } from '@/shared/composables/useAsyncData'
import { useAuthStore } from '@/stores/auth'
import StatCards, { type StatCardItem } from '@/shared/components/StatCards.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

interface DashboardData {
  tasks: Task[]
  trainings: TrainingJob[]
  stats: StatsResp
  services: InferenceService[]
  models: LLMModel[]
  steps: QuickStartStep[]
}

const router = useRouter()
const auth = useAuthStore()

const { data, loading, error, reload } = useAsyncData<DashboardData>(
  async () => {
    const [t, tr, s, svc, models, qs] = await Promise.all([
      apiGet.tasks(5),
      apiGet.trainings(5),
      apiGet.stats(),
      apiGet.inferenceServices(10),
      apiGet.llmModels(),
      apiGet.quickstart(),
    ])
    return {
      tasks: (t ?? []) as Task[],
      trainings: (tr ?? []) as TrainingJob[],
      stats: (s ?? { byPhase: {}, runningByGroup: {} }) as StatsResp,
      services: (svc ?? []) as InferenceService[],
      models: Array.isArray(models) ? models : [],
      steps: (qs?.steps ?? []) as QuickStartStep[],
    }
  },
  {
    tasks: [] as Task[],
    trainings: [] as TrainingJob[],
    stats: { byPhase: {}, runningByGroup: {} } as StatsResp,
    services: [] as InferenceService[],
    models: [] as LLMModel[],
    steps: [] as QuickStartStep[],
  },
  { notify: false },
)

onMounted(() => reload())

const greeting = computed(() => {
  const h = new Date().getHours()
  if (h < 6) return '夜深了'
  if (h < 12) return '上午好'
  if (h < 14) return '中午好'
  if (h < 18) return '下午好'
  return '晚上好'
})

const username = computed(() => auth.user?.username || '开发者')

const runningServices = computed(() =>
  data.value.services.filter((s) => ['Running', 'Ready', 'running', 'ready'].includes(s.phase)).length,
)
const routableModels = computed(() => data.value.models.filter((m) => (m.routes ?? []).length > 0).length)

const cards = computed<StatCardItem[]>(() => {
  const byPhase = data.value.stats.byPhase ?? {}
  const total = Object.values(byPhase).reduce((a, n) => a + n, 0)
  return [
    {
      title: '任务总数',
      value: total,
      hint: `排队 ${byPhase.Queued ?? 0} · 运行中 ${byPhase.Running ?? 0}`,
      tone: 'blue',
      icon: CheckCircleOutlined,
    },
    {
      title: '运行中任务',
      value: byPhase.Running ?? 0,
      hint: `并发组 ${Object.keys(data.value.stats.runningByGroup ?? {}).length} 个`,
      tone: 'violet',
      icon: ThunderboltOutlined,
    },
    {
      title: '推理服务',
      value: data.value.services.length,
      hint: `运行就绪 ${runningServices.value} 个`,
      tone: 'green',
      icon: ApiOutlined,
    },
    {
      title: '可用模型',
      value: routableModels.value,
      hint: `目录收录 ${data.value.models.length} 个模型`,
      tone: 'amber',
      icon: ExperimentOutlined,
    },
  ]
})

interface QuickAction {
  key: string
  title: string
  desc: string
  path: string
  permission: string
  icon: typeof AppstoreOutlined
  tone: 'blue' | 'violet' | 'green' | 'amber'
}

const ALL_ACTIONS: QuickAction[] = [
  { key: 'market', title: '模型广场', desc: '浏览模型能力、路由与价格', path: '/model-market', permission: 'playground:view', icon: AppstoreOutlined, tone: 'blue' },
  { key: 'playground', title: '体验中心', desc: '即时对话调参，对比真实输出', path: '/playground', permission: 'playground:view', icon: ExperimentOutlined, tone: 'violet' },
  { key: 'inference', title: '部署推理服务', desc: '将模型发布为在线推理服务', path: '/inference', permission: 'inference:view', icon: ApiOutlined, tone: 'green' },
  { key: 'training', title: '提交训练作业', desc: '托管训练任务与断点续训', path: '/training', permission: 'training:view', icon: LineChartOutlined, tone: 'amber' },
]

const quickActions = computed(() =>
  ALL_ACTIONS.filter((a) => !auth.user || auth.hasPermission(a.permission)),
)

const featuredModels = computed(() => data.value.models.filter((m) => (m.routes ?? []).length > 0).slice(0, 4))
const featuredSteps = computed(() => data.value.steps.slice(0, 4))

function pricingText(model: LLMModel): string {
  const routes = model.routes ?? []
  const priced = routes.filter((r) => (r.price?.inputPerMillion ?? 0) > 0 || (r.price?.outputPerMillion ?? 0) > 0)
  if (!priced.length) return routes.length ? '本地 / 免费' : '未配置路由'
  const minIn = Math.min(...priced.map((r) => r.price?.inputPerMillion ?? 0))
  const minOut = Math.min(...priced.map((r) => r.price?.outputPerMillion ?? 0))
  return `¥${minIn} / ¥${minOut} 每百万 tokens`
}

function goPlayground(modelId: string) {
  router.push({ path: '/playground', query: { model: modelId } })
}

function formatTime(value?: string): string {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

const CAP_LABELS: Record<string, string> = {
  chat: '对话', completion: '文本生成', reasoning: '深度推理', embedding: '向量',
  vision: '视觉理解', code: '代码', tools: '工具调用',
}
function capLabel(cap: string): string {
  return CAP_LABELS[cap] ?? cap
}
</script>

<template>
  <div class="page dash-page">
    <section class="maas-hero" aria-labelledby="dash-welcome">
      <div class="maas-hero-copy">
        <span class="maas-eyebrow"><RocketOutlined aria-hidden="true" /> MODEL STUDIO WORKSPACE</span>
        <h1 id="dash-welcome" class="maas-hero-title">{{ greeting }}，{{ username }}</h1>
        <p class="maas-hero-sub">欢迎回到 Mini ML Platform 控制台。在这里统一管理模型资产、在线体验、推理服务与训练作业，掌握平台实时运行状态。</p>
        <div class="hero-actions">
          <a-button type="primary" size="large" :disabled="!auth.hasPermission('playground:view')" @click="router.push('/model-market')">
            <AppstoreOutlined aria-hidden="true" /> 探索模型广场
          </a-button>
          <a-button size="large" :disabled="!auth.hasPermission('inference:view')" @click="router.push('/inference')">
            <ApiOutlined aria-hidden="true" /> 管理推理服务
          </a-button>
        </div>
      </div>
      <div class="hero-visual" aria-hidden="true">
        <div class="visual-card v1"><ExperimentOutlined /><span>Model</span></div>
        <div class="visual-card v2"><ThunderboltOutlined /><span>Inference</span></div>
        <div class="visual-card v3"><LineChartOutlined /><span>Training</span></div>
      </div>
    </section>

    <a-alert v-if="error" type="error" show-icon :message="error" class="dash-error">
      <template #action>
        <a-button size="small" danger @click="reload()">重试</a-button>
      </template>
    </a-alert>

    <div v-if="loading && !data.models.length && !data.tasks.length && !data.services.length" class="dash-skeleton" aria-busy="true">
      <div class="skeleton-grid">
        <div v-for="i in 4" :key="i" class="skeleton-card">
          <div class="skeleton-line w-40" /><div class="skeleton-line w-60 tall" /><div class="skeleton-line w-80" />
        </div>
      </div>
      <div class="skeleton-panel">
        <div class="skeleton-line w-30" />
        <div class="skeleton-line w-100" />
        <div class="skeleton-line w-90" />
        <div class="skeleton-line w-70" />
      </div>
    </div>

    <template v-else>
      <StatCards :cards="cards" />

      <section class="dash-section" aria-labelledby="dash-actions-title">
        <div class="section-head">
          <div>
            <h2 id="dash-actions-title" class="section-title">快捷操作</h2>
            <p class="section-sub">常用工作流入口，根据当前账号权限展示</p>
          </div>
          <a-button size="small" :loading="loading" @click="reload()">
            <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新数据
          </a-button>
        </div>
        <div v-if="quickActions.length" class="action-grid">
          <button v-for="a in quickActions" :key="a.key" type="button" class="action-card" :class="`tone-${a.tone}`" @click="router.push(a.path)">
            <span class="action-icon" aria-hidden="true"><component :is="a.icon" /></span>
            <span class="action-copy">
              <span class="action-title">{{ a.title }}</span>
              <span class="action-desc">{{ a.desc }}</span>
            </span>
            <span class="action-arrow" aria-hidden="true">→</span>
          </button>
        </div>
        <div v-else class="empty-inline">
          <a-empty description="当前账号暂无可用功能模块，请联系管理员分配权限" />
        </div>
      </section>

      <div class="dash-two-col">
        <section class="dash-card" aria-labelledby="dash-models-title">
          <div class="card-head">
            <div>
              <h2 id="dash-models-title" class="card-title">模型广场精选</h2>
              <p class="card-sub">来自网关实时模型目录，可直接进入体验中心试用</p>
            </div>
            <a-button type="link" size="small" :disabled="!auth.hasPermission('playground:view')" @click="router.push('/model-market')">查看全部 →</a-button>
          </div>
          <div v-if="featuredModels.length" class="model-mini-grid">
            <button v-for="m in featuredModels" :key="m.id" type="button" class="model-mini" @click="goPlayground(m.id)">
              <span class="model-mini-avatar" aria-hidden="true">{{ m.id.slice(0, 1).toUpperCase() }}</span>
              <span class="model-mini-body">
                <span class="model-mini-name">{{ m.id }}</span>
                <span class="model-mini-desc">{{ m.description || '暂无描述' }}</span>
                <span class="model-mini-foot">
                  <span v-if="(m.capabilities ?? []).length" class="mini-tags">
                    <span v-for="cap in (m.capabilities ?? []).slice(0, 2)" :key="cap" class="mini-tag">{{ capLabel(cap) }}</span>
                  </span>
                  <span class="model-mini-price">{{ pricingText(m) }}</span>
                </span>
              </span>
            </button>
          </div>
          <div v-else class="empty-inline">
            <a-empty description="暂无已接入的可用模型">
              <a-button size="small" @click="reload()">刷新</a-button>
            </a-empty>
          </div>
        </section>

        <section class="dash-card" aria-labelledby="dash-steps-title">
          <div class="card-head">
            <div>
              <h2 id="dash-steps-title" class="card-title">快速上手</h2>
              <p class="card-sub">从提交任务到调用推理的推荐路径</p>
            </div>
            <a-button type="link" size="small" :disabled="!auth.hasPermission('quickstart:view')" @click="router.push('/quickstart')">完整指南 →</a-button>
          </div>
          <ol v-if="featuredSteps.length" class="step-list">
            <li v-for="(step, idx) in featuredSteps" :key="step.id || idx" class="step-item">
              <span class="step-index" aria-hidden="true">{{ idx + 1 }}</span>
              <span class="step-body">
                <span class="step-title">{{ step.title }}</span>
                <span class="step-desc">{{ step.description }}</span>
              </span>
            </li>
          </ol>
          <div v-else class="empty-inline">
            <a-empty description="暂无快速上手步骤">
              <a-button size="small" :disabled="!auth.hasPermission('quickstart:view')" @click="router.push('/quickstart')">前往快速上手</a-button>
            </a-empty>
          </div>
        </section>
      </div>

      <div class="dash-two-col">
        <section class="dash-card" aria-labelledby="dash-tasks-title">
          <div class="card-head">
            <div>
              <h2 id="dash-tasks-title" class="card-title">最近任务</h2>
              <p class="card-sub">平台批量任务的最新提交与执行状态</p>
            </div>
            <a-button type="link" size="small" :disabled="!auth.hasPermission('tasks:view')" @click="router.push('/tasks')">全部任务 →</a-button>
          </div>
          <div v-if="data.tasks.length" class="list-wrap">
            <div v-for="task in data.tasks" :key="task.id" class="list-row">
              <div class="list-main">
                <code class="list-id">{{ task.id }}</code>
                <span class="list-sub">{{ task.jobName || task.image || '—' }}</span>
              </div>
              <div class="list-side">
                <StatusTag :phase="task.phase" />
                <span class="list-time">{{ formatTime(task.createdAt) }}</span>
              </div>
            </div>
          </div>
          <div v-else class="empty-inline">
            <a-empty description="还没有任务，去提交第一个任务">
              <a-button size="small" type="primary" :disabled="!auth.hasPermission('tasks:view')" @click="router.push('/tasks')">提交任务</a-button>
            </a-empty>
          </div>
        </section>

        <section class="dash-card" aria-labelledby="dash-trainings-title">
          <div class="card-head">
            <div>
              <h2 id="dash-trainings-title" class="card-title">最近训练作业</h2>
              <p class="card-sub">托管训练作业进度与实验信息</p>
            </div>
            <a-button type="link" size="small" :disabled="!auth.hasPermission('training:view')" @click="router.push('/training')">全部训练 →</a-button>
          </div>
          <div v-if="data.trainings.length" class="list-wrap">
            <div v-for="job in data.trainings" :key="job.id" class="list-row">
              <div class="list-main">
                <code class="list-id">{{ job.id }}</code>
                <span class="list-sub">{{ job.experimentName || job.name || job.image || '—' }}</span>
              </div>
              <div class="list-side">
                <StatusTag :phase="job.phase" />
                <span class="list-time">{{ formatTime(job.createdAt) }}</span>
              </div>
            </div>
          </div>
          <div v-else class="empty-inline">
            <a-empty description="还没有训练作业，去提交第一个训练作业">
              <a-button size="small" type="primary" :disabled="!auth.hasPermission('training:view')" @click="router.push('/training')">提交训练作业</a-button>
            </a-empty>
          </div>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.dash-page { display: flex; flex-direction: column; gap: var(--space-5); }
.hero-actions { display: flex; flex-wrap: wrap; gap: var(--space-2-5); margin-top: var(--space-5); }
.hero-visual { position: relative; width: 220px; height: 142px; flex-shrink: 0; }
.visual-card {
  position: absolute;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-surface-glass);
  border: 1px solid var(--mcp-border);
  box-shadow: var(--mcp-shadow-float);
  font-size: var(--font-size-xs);
  font-weight: 600;
  color: var(--mcp-text-strong);
  backdrop-filter: blur(var(--mcp-backdrop-blur));
}
.visual-card :deep(svg) { font-size: var(--font-size-lg); color: var(--mcp-primary); }
.visual-card.v1 { top: 4px; left: 8px; }
.visual-card.v2 { top: 52px; right: 0; }
.visual-card.v3 { bottom: 0; left: 28px; }
.visual-card.v2 :deep(svg) { color: var(--mcp-purple); }
.visual-card.v3 :deep(svg) { color: var(--mcp-cyan-bright); }
.dash-error { margin: 0; }

.dash-section { display: flex; flex-direction: column; gap: var(--space-3); }
.section-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
.section-title { margin: 0; font-size: var(--font-size-lg); font-weight: 650; color: var(--mcp-text-strong); }
.section-sub { margin: var(--space-0-5) 0 0; font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.action-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: var(--space-3); }
.action-card {
  --action-tone: var(--mcp-primary);
  --action-tone-soft: var(--mcp-primary-soft);
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3-5) var(--space-4);
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  box-shadow: var(--mcp-shadow-card);
  cursor: pointer;
  text-align: left;
  color: inherit;
  transition: transform 0.16s ease, box-shadow 0.16s ease, border-color 0.16s ease;
}
.action-card:hover { transform: translateY(-2px); border-color: var(--mcp-primary-border); box-shadow: var(--mcp-shadow-card-hover); }
.action-card.tone-violet { --action-tone: var(--mcp-purple); --action-tone-soft: var(--mcp-purple-soft); }
.action-card.tone-green { --action-tone: var(--mcp-success); --action-tone-soft: var(--mcp-success-soft); }
.action-card.tone-amber { --action-tone: var(--mcp-warning); --action-tone-soft: var(--mcp-warning-soft); }
.action-icon {
  width: 38px;
  height: 38px;
  border-radius: var(--mcp-radius-lg);
  background: var(--action-tone-soft);
  color: var(--action-tone);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-lg);
  flex-shrink: 0;
}
.action-copy { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; flex: 1; }
.action-title { font-size: var(--font-size-md); font-weight: 650; color: var(--mcp-text-strong); }
.action-desc { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.45; }
.action-arrow { color: var(--mcp-text-muted); font-size: var(--font-size-md); flex-shrink: 0; }
.action-card:hover .action-arrow { color: var(--mcp-primary); }

.dash-two-col { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-4); align-items: start; }
.dash-card {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-4) var(--space-5);
  box-shadow: var(--mcp-shadow-card);
  min-width: 0;
}
.card-head { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-3); margin-bottom: var(--space-3); }
.card-title { margin: 0; font-size: var(--font-size-md-plus); font-weight: 650; color: var(--mcp-text-strong); }
.card-sub { margin: var(--space-0-5) 0 0; font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }

.model-mini-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-2-5); }
.model-mini {
  display: flex;
  gap: var(--space-2-5);
  padding: var(--space-3);
  border-radius: var(--mcp-radius-lg);
  border: 1px solid var(--mcp-border-soft);
  background: var(--mcp-surface-muted);
  cursor: pointer;
  text-align: left;
  color: inherit;
  min-width: 0;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}
.model-mini:hover { border-color: var(--mcp-primary-border); background: var(--mcp-primary-soft); }
.model-mini-avatar {
  width: 30px;
  height: 30px;
  border-radius: var(--mcp-radius);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  font-size: var(--font-size-base);
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.model-mini-body { display: flex; flex-direction: column; gap: var(--space-1); min-width: 0; flex: 1; }
.model-mini-name { font-family: var(--font-mono); font-size: var(--font-size-xs); font-weight: 650; color: var(--mcp-text-strong); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.model-mini-desc { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.45; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.model-mini-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--space-1-5); flex-wrap: wrap; }
.mini-tags { display: inline-flex; gap: var(--space-1); flex-wrap: wrap; }
.mini-tag { font-size: var(--font-size-3xs); line-height: 1.6; padding: 0 var(--space-1-5); border-radius: var(--mcp-radius-pill); background: var(--mcp-indigo-soft); color: var(--mcp-indigo); }
.model-mini-price { font-size: var(--font-size-3xs); color: var(--mcp-text-muted); }

.step-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-3); }
.step-item { display: flex; gap: var(--space-3); align-items: flex-start; }
.step-index {
  width: 26px;
  height: 26px;
  border-radius: var(--mcp-radius-pill);
  background: var(--mcp-primary-soft);
  color: var(--mcp-primary);
  border: 1px solid var(--mcp-primary-border-soft);
  font-size: var(--font-size-xs);
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.step-body { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; }
.step-title { font-size: var(--font-size-base); font-weight: 650; color: var(--mcp-text-strong); }
.step-desc { font-size: var(--font-size-xs); color: var(--mcp-text-soft); line-height: 1.6; }

.list-wrap { display: flex; flex-direction: column; }
.list-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-2-5) 0;
  border-bottom: 1px solid var(--mcp-border-soft);
  min-width: 0;
}
.list-row:last-child { border-bottom: none; }
.list-main { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; flex: 1; }
.list-id { font-family: var(--font-mono); font-size: var(--font-size-xs); color: var(--mcp-text-strong); font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.list-sub { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.list-side { display: flex; align-items: center; gap: var(--space-2-5); flex-shrink: 0; }
.list-time { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); white-space: nowrap; font-variant-numeric: tabular-nums; }

.empty-inline { padding: var(--space-4) 0; }
.dash-skeleton { display: flex; flex-direction: column; gap: var(--space-4); }
.skeleton-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: var(--space-4); }
.skeleton-card, .skeleton-panel {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-2-5);
}
.skeleton-line { height: 12px; border-radius: var(--mcp-radius-pill); background: var(--mcp-surface-hover); animation: pulse 1.2s ease-in-out infinite alternate; }
.skeleton-line.w-30 { width: 30%; }
.skeleton-line.w-40 { width: 40%; }
.skeleton-line.w-60 { width: 60%; }
.skeleton-line.w-70 { width: 70%; }
.skeleton-line.w-80 { width: 80%; }
.skeleton-line.w-90 { width: 90%; }
.skeleton-line.w-100 { width: 100%; }
.skeleton-line.tall { height: 28px; }
@keyframes pulse { from { opacity: 0.55; } to { opacity: 1; } }

@media (max-width: 1180px) {
  .action-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 1024px) {
  .dash-two-col { grid-template-columns: 1fr; }
  .hero-visual { display: none; }
}
@media (max-width: 768px) {
  .dash-page { gap: var(--space-4); }
  .dash-card { padding: var(--space-3-5); }
  .model-mini-grid { grid-template-columns: 1fr; }
  .skeleton-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 520px) {
  .action-grid { grid-template-columns: 1fr; }
  .hero-actions .ant-btn { width: 100%; }
  .list-row { align-items: flex-start; flex-direction: column; gap: var(--space-1-5); }
  .list-side { width: 100%; justify-content: space-between; }
}
@media (prefers-reduced-motion: reduce) {
  .skeleton-line { animation: none; }
  .action-card:hover { transform: none; }
}
</style>