<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowRightOutlined, CopyOutlined, ReloadOutlined, RocketOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { QuickStartStep } from '@/shared/types'
import { useAsyncData } from '@/shared/composables/useAsyncData'
import message from '@/shared/utils/message'

// 对齐后端 types.QuickStartResp：steps[{ action, title, message, exampleSpec }]
const { data, loading, error, reload } = useAsyncData(
  async () => {
    const res = await apiGet.quickstart()
    return { steps: (res?.steps ?? []) as QuickStartStep[] }
  },
  { steps: [] as QuickStartStep[] },
  { notify: false },
)

const router = useRouter()
const steps = computed(() => data.value.steps)

function stepDesc(s: QuickStartStep): string {
  return s.message || s.description || ''
}

function exampleText(s: QuickStartStep): string {
  const raw = s.exampleSpec ?? s.config
  if (raw === undefined || raw === null) return ''
  if (typeof raw === 'string') return raw
  return JSON.stringify(raw, null, 2)
}

function hasExample(s: QuickStartStep): boolean {
  return exampleText(s).trim().length > 0
}

async function copyExample(s: QuickStartStep) {
  const text = exampleText(s)
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    message.success('示例配置已复制')
  } catch {
    message.error('复制失败，请手动选择文本复制')
  }
}

onMounted(() => reload())
</script>

<template>
  <section class="page quickstart-page" aria-labelledby="quickstart-title">
    <header class="qs-header">
      <div class="qs-heading">
        <h1 id="quickstart-title" class="qs-title"><RocketOutlined aria-hidden="true" /> 快速上手</h1>
        <p class="qs-sub">5 步跑通核心闭环：上传数据集 → 发起训练 → 对比实验 → 一键部署推理 → API 调用。</p>
      </div>
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </header>

    <a-alert v-if="error" type="error" show-icon class="qs-alert" :message="error">
      <template #action>
        <a-button size="small" @click="reload()">重试</a-button>
      </template>
    </a-alert>

    <div v-if="loading" class="qs-loading">
      <a-skeleton active :paragraph="{ rows: 5 }" />
      <a-skeleton active :paragraph="{ rows: 5 }" />
    </div>

    <a-empty v-else-if="!steps.length && !error" description="暂无快速上手数据" class="qs-empty">
      <a-button @click="reload()">重新加载</a-button>
    </a-empty>

    <div v-else class="qs-steps">
      <article v-for="(s, i) in steps" :key="s.id || s.action || i" class="qs-step-card">
        <div class="qs-step-head">
          <div class="qs-step-index" aria-hidden="true">{{ String(i + 1).padStart(2, '0') }}</div>
          <div class="qs-step-main">
            <div class="qs-step-title-row">
              <h2 class="qs-step-title">{{ s.title }}</h2>
              <code v-if="s.action" class="qs-step-action">{{ s.action }}</code>
              <a-button v-if="s.route" size="small" type="link" class="qs-step-go" @click="router.push(s.route)">
                前往操作 <ArrowRightOutlined aria-hidden="true" />
              </a-button>
            </div>
            <p v-if="stepDesc(s)" class="qs-step-desc">{{ stepDesc(s) }}</p>
          </div>
        </div>
        <div v-if="hasExample(s)" class="qs-code">
          <div class="qs-code-head">
            <span>示例请求体</span>
            <button type="button" class="qs-copy" @click="copyExample(s)">
              <CopyOutlined aria-hidden="true" /> 复制
            </button>
          </div>
          <pre class="qs-code-body"><code>{{ exampleText(s) }}</code></pre>
        </div>
      </article>
    </div>
  </section>
</template>

<style scoped>
.quickstart-page { display: flex; flex-direction: column; gap: var(--space-4); }
.qs-header { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-4); flex-wrap: wrap; }
.qs-heading { min-width: 0; }
.qs-title {
  margin: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--font-size-3xl);
  font-weight: 700;
  color: var(--mcp-text-strong);
  letter-spacing: -0.01em;
}
.qs-title :deep(.anticon) { color: var(--mcp-primary); }
.qs-sub { margin: var(--space-1-5) 0 0; font-size: var(--font-size-base); color: var(--mcp-text-soft); max-width: 78ch; line-height: 1.6; }
.qs-alert { margin: 0; }
.qs-loading { display: flex; flex-direction: column; gap: var(--space-4); }
.qs-loading :deep(.ant-skeleton) {
  padding: var(--space-4) var(--space-5);
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
}
.qs-steps { display: flex; flex-direction: column; gap: var(--space-3); }
.qs-step-card {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-4) var(--space-5);
  box-shadow: var(--mcp-shadow-card);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  transition: box-shadow 0.18s ease, border-color 0.18s ease, transform 0.18s ease;
}
.qs-step-card:hover {
  border-color: var(--mcp-primary-border);
  box-shadow: var(--mcp-shadow-card-hover);
  transform: translateY(-1px);
}
.qs-step-head { display: flex; align-items: flex-start; gap: var(--space-3); }
.qs-step-index {
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  font-size: var(--font-size-xs);
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  letter-spacing: 0.02em;
  box-shadow: 0 4px 12px rgba(79, 70, 229, 0.22);
}
.qs-step-main { min-width: 0; flex: 1; }
.qs-step-title-row { display: flex; align-items: center; flex-wrap: wrap; gap: var(--space-2); margin-bottom: var(--space-1); }
.qs-step-title { margin: 0; font-size: var(--font-size-md); font-weight: 650; color: var(--mcp-text-strong); line-height: 1.4; }
.qs-step-action {
  font-family: var(--font-mono);
  font-size: var(--font-size-2xs);
  color: var(--mcp-primary);
  background: var(--mcp-primary-soft);
  border: 1px solid var(--mcp-primary-border);
  padding: 1px var(--space-1-5);
  border-radius: var(--mcp-radius-pill);
  line-height: 1.6;
}
.qs-step-desc { margin: 0; font-size: var(--font-size-base); color: var(--mcp-text-soft); line-height: 1.65; overflow-wrap: anywhere; }
.qs-code {
  margin-left: calc(34px + var(--space-3));
  border-radius: var(--mcp-radius-lg);
  overflow: hidden;
  border: 1px solid var(--mcp-code-border);
  background: var(--mcp-code-header-bg);
  color: var(--mcp-code-text);
}
.qs-code-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-1-5) var(--space-3);
  background: var(--mcp-canvas);
  border-bottom: 1px solid var(--mcp-code-border);
  font-size: var(--font-size-2xs);
  color: var(--mcp-border-strong);
}
.qs-copy {
  border: none;
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-size: inherit;
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0;
  transition: color 0.15s ease;
}
.qs-copy:hover { color: var(--mcp-white); }
.qs-code-body {
  margin: 0;
  padding: var(--space-3);
  overflow: auto;
  max-height: 320px;
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  line-height: 1.7;
}
.qs-code-body code { font-family: inherit; white-space: pre; }
@media (max-width: 768px) {
  .qs-step-card { padding: var(--space-3-5); }
  .qs-code { margin-left: 0; }
}
</style>