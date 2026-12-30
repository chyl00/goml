<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import {
  ApiOutlined, FolderOpenOutlined, LineChartOutlined, ReloadOutlined, RocketOutlined,
  TableOutlined, ThunderboltOutlined,
} from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { Dataset, InferenceService, ModelVersion, QuickStartStep, TrainingJob } from '@/shared/types'
import { useAsyncData } from '@/shared/composables/useAsyncData'
import { useAuthStore } from '@/stores/auth'
import StatCards, { type StatCardItem } from '@/shared/components/StatCards.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

interface DashboardData {
  datasets: Dataset[]
  trainings: TrainingJob[]
  modelVersions: ModelVersion[]
  services: InferenceService[]
  steps: QuickStartStep[]
}

const router = useRouter()
const auth = useAuthStore()

function can(permission: string): boolean {
  return !!auth.user && auth.hasPermission(permission)
}

const { data, loading, error, reload } = useAsyncData<DashboardData>(
  async () => {
    // 仅请求当前账号有权限查看的核心闭环资源，避免无权限接口整体返回 403 拖垮工作台
    const [datasets, trainings, modelVersions, services, qs] = await Promise.all([
      can('datasets:view') ? apiGet.datasets(50) : Promise.resolve([]),
      can('training:view') ? apiGet.trainings(50) : Promise.resolve([]),
      can('models:view') ? apiGet.modelVersions(50) : Promise.resolve([]),
      can('inference:view') ? apiGet.inferenceServices(50) : Promise.resolve([]),
      can('quickstart:view') ? apiGet.quickstart() : Promise.resolve({ steps: [] }),
    ])
    return {
      datasets: (datasets ?? []) as Dataset[],
      trainings: (trainings ?? []) as TrainingJob[],
      modelVersions: (modelVersions ?? []) as ModelVersion[],
      services: (services ?? []) as InferenceService[],
      steps: (qs?.steps ?? []) as QuickStartStep[],
    }
  },
  {
    datasets: [] as Dataset[],
    trainings: [] as TrainingJob[],
    modelVersions: [] as ModelVersion[],
    services: [] as InferenceService[],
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

const activeTrainings = computed(() =>
  data.value.trainings.filter((j) => j.phase === 'Running' || j.phase === 'Pending' || j.phase === 'Queued').length,
)
const runningServices = computed(() =>
  data.value.services.filter((s) => s.phase === 'Running').length,
)

const cards = computed<StatCardItem[]>(() => {
  const canDatasets = can('datasets:view')
  const canTraining = can('training:view')
  const canModels = can('models:view')
  const canInference = can('inference:view')
  return [
    {
      title: '数据集',
      value: canDatasets ? data.value.datasets.length : '—',
      hint: canDatasets ? '已注册的可用数据集' : '当前账号无数据集查看权限',
      tone: 'blue',
      icon: TableOutlined,
    },
    {
      title: '训练作业',
      value: canTraining ? data.value.trainings.length : '—',
      hint: canTraining ? `进行中/排队 ${activeTrainings.value} 个` : '当前账号无训练作业查看权限',
      tone: 'violet',
      icon: LineChartOutlined,
    },
    {
      title: '模型版本',
      value: canModels ? data.value.modelVersions.length : '—',
      hint: canModels ? '已登记的模型版本' : '当前账号无模型版本查看权限',
      tone: 'green',
      icon: FolderOpenOutlined,
    },
    {
      title: '推理服务',
      value: canInference ? data.value.services.length : '—',
      hint: canInference ? `运行就绪 ${runningServices.value} 个` : '当前账号无推理服务查看权限',
      tone: 'amber',
      icon: ApiOutlined,
    },
  ]
})

interface QuickAction {
  key: string
  title: string
  desc: string
  path: string
  permission: string
  icon: typeof TableOutlined
  tone: 'blue' | 'violet' | 'green' | 'amber'
}

const ALL_ACTIONS: QuickAction[] = [
  { key: 'datasets', title: '上传数据集', desc: '管理数据集、版本快照与 Schema 校验', path: '/datasets', permission: 'datasets:view', icon: TableOutlined, tone: 'blue' },
  { key: 'training', title: '发起训练', desc: '选择数据集和镜像提交训练作业', path: '/training', permission: 'training:view', icon: LineChartOutlined, tone: 'violet' },
  { key: 'model-versions', title: '查看模型版本', desc: '核对指标、权重归档与实验关联', path: '/model-versions', permission: 'models:view', icon: FolderOpenOutlined, tone: 'green' },
  { key: 'inference', title: '部署推理服务', desc: '将模型版本发布为在线推理服务', path: '/inference', permission: 'inference:view', icon: ApiOutlined, tone: 'amber' },
]

const quickActions = computed(() =>
  ALL_ACTIONS.filter((a) => can(a.permission)),
)

const featuredSteps = computed(() => data.value.steps.slice(0, 5))
const recentModelVersions = computed(() => data.value.modelVersions.slice(0, 5))
const recentServices = computed(() => data.value.services.slice(0, 5))
const recentTrainings = computed(() => data.value.trainings.slice(0, 5))

function formatTime(value?: string): string {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}
</script>

<template>
  <div class="page dash-page">
    <section class="maas-hero" aria-labelledby="dash-welcome">
      <div class="maas-hero-copy">
        <span class="maas-eyebrow"><RocketOutlined aria-hidden="true" /> ML WORKFLOW WORKSPACE</span>
        <h1 id="dash-welcome" class="maas-hero-title">{{ greeting }}，{{ username }}</h1>
        <p class="maas-hero-sub">欢迎回到 Mini ML Platform。围绕「数据集 → 训练作业 → 模型版本 → 推理服务 → API 调用」主链路统一管理模型研发与交付；扩展能力按需在侧栏展开，不打断核心流程。</p>
        <div class="hero-actions">
          <a-button type="primary" size="large" :disabled="!can('quickstart:view')" @click="router.push('/quickstart')">
            <RocketOutlined aria-hidden="true" /> 开始主流程
          </a-button>
          <a-button size="large" :disabled="!can('training:view')" @click="router.push('/training')">
            <LineChartOutlined aria-hidden="true" /> 管理训练作业
          </a-button>
        </div>
      </div>
      <div class="hero-visual" aria-hidden="true">
        <div class="visual-card v1"><TableOutlined /><span>Dataset</span></div>
        <div class="visual-card v2"><ThunderboltOutlined /><span>Training</span></div>
        <div class="visual-card v3"><ApiOutlined /><span>Inference</span></div>
      </div>
    </section>

    <a-alert v-if="error" type="error" show-icon :message="error" class="dash-error">
      <template #action>
        <a-button size="small" danger @click="reload()">重试</a-button>
      </template>
    </a-alert>

    <div v-if="loading && !data.datasets.length && !data.trainings.length && !data.modelVersions.length && !data.services.length" class="dash-skeleton" aria-busy="true">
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
            <h2 id="dash-actions-title" class="section-title">核心流程入口</h2>
            <p class="section-sub">按主链路顺序排列，根据当前账号权限展示</p>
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
              <h2 id="dash-models-title" class="card-title">最近模型版本</h2>
              <p class="card-sub">训练产出的模型版本、指标与权重归档记录</p>
            </div>
            <a-button type="link" size="small" :disabled="!can('models:view')" @click="router.push('/model-versions')">查看全部 →</a-button>
          </div>
          <div v-if="recentModelVersions.length" class="list-wrap">
            <div v-for="mv in recentModelVersions" :key="mv.id" class="list-row">
              <div class="list-main">
                <code class="list-id">{{ mv.modelName }}:{{ mv.version }}</code>
                <span class="list-sub">{{ mv.experimentBatch ? `批次 ${mv.experimentBatch}` : (mv.description || mv.trainingJobId || '—') }}</span>
              </div>
              <div class="list-side">
                <span class="list-time">{{ formatTime(mv.createdAt) }}</span>
              </div>
            </div>
          </div>
          <div v-else class="empty-inline">
            <a-empty description="还没有模型版本，先从训练作业开始">
              <a-button size="small" type="primary" :disabled="!can('training:view')" @click="router.push('/training')">提交训练作业</a-button>
            </a-empty>
          </div>
        </section>

        <section class="dash-card" aria-labelledby="dash-steps-title">
          <div class="card-head">
            <div>
              <h2 id="dash-steps-title" class="card-title">快速上手</h2>
              <p class="card-sub">5 步跑通「数据 → 训练 → 模型 → 推理 → API」核心闭环</p>
            </div>
            <a-button type="link" size="small" :disabled="!can('quickstart:view')" @click="router.push('/quickstart')">完整指南 →</a-button>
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
              <a-button size="small" :disabled="!can('quickstart:view')" @click="router.push('/quickstart')">前往快速上手</a-button>
            </a-empty>
          </div>
        </section>
      </div>

      <div class="dash-two-col">
        <section class="dash-card" aria-labelledby="dash-services-title">
          <div class="card-head">
            <div>
              <h2 id="dash-services-title" class="card-title">最近推理服务</h2>
              <p class="card-sub">模型版本发布后的在线服务与运行状态</p>
            </div>
            <a-button type="link" size="small" :disabled="!can('inference:view')" @click="router.push('/inference')">全部推理服务 →</a-button>
          </div>
          <div v-if="recentServices.length" class="list-wrap">
            <div v-for="svc in recentServices" :key="svc.id" class="list-row">
              <div class="list-main">
                <code class="list-id">{{ svc.name || svc.id }}</code>
                <span class="list-sub">{{ svc.modelName ? `${svc.modelName}${svc.modelVersion ? ':' + svc.modelVersion : ''}` : (svc.image || '—') }}</span>
              </div>
              <div class="list-side">
                <StatusTag :phase="svc.phase" />
                <span class="list-time">{{ formatTime(svc.createdAt) }}</span>
              </div>
            </div>
          </div>
          <div v-else class="empty-inline">
            <a-empty description="还没有推理服务，去部署第一个模型版本">
              <a-button size="small" type="primary" :disabled="!can('inference:view')" @click="router.push('/inference')">部署推理服务</a-button>
            </a-empty>
          </div>
        </section>

        <section class="dash-card" aria-labelledby="dash-trainings-title">
          <div class="card-head">
            <div>
              <h2 id="dash-trainings-title" class="card-title">最近训练作业</h2>
              <p class="card-sub">托管训练作业进度、数据集绑定与实验信息</p>
            </div>
            <a-button type="link" size="small" :disabled="!can('training:view')" @click="router.push('/training')">全部训练作业 →</a-button>
          </div>
          <div v-if="recentTrainings.length" class="list-wrap">
            <div v-for="job in recentTrainings" :key="job.id" class="list-row">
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
              <a-button size="small" type="primary" :disabled="!can('training:view')" @click="router.push('/training')">提交训练作业</a-button>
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
