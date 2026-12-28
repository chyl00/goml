<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import message from '@/shared/utils/message'
import {
  ApiOutlined, ClearOutlined, CopyOutlined, GlobalOutlined, RobotOutlined,
  SendOutlined, SettingOutlined,
} from '@ant-design/icons-vue'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import type { AiAssistConfig, AiAssistReq, AiAssistResp } from '@/shared/types'
import { getErrorMessage } from '@/shared/utils/error'
import { detectLanguage } from '@/shared/utils/codeFormat'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'
import { splitCodeSegments } from '@/shared/utils/markdownCode'

const config = ref<AiAssistConfig | null>(null)
const configLoading = ref(false)
const configError = ref('')
const submitting = ref(false)
const result = ref<AiAssistResp | null>(null)
const showSettings = ref(false)

const form = reactive({
  action: 'complete',
  model: 'qwen-7b',
  language: 'python',
  code: '',
  fileName: '',
  prompt: '',
  context: '',
  webSearch: false,
  temperature: 0.2,
  maxTokens: 2048,
})

const actions = [
  { value: 'complete', label: '补全代码', desc: '根据上下文补全下一行 / 下一段代码', needsPrompt: false },
  { value: 'fix', label: '修复错误', desc: '分析报错并给出修复后的完整代码', needsPrompt: false },
  { value: 'generate', label: '生成代码', desc: '根据需求描述生成代码片段', needsPrompt: true },
  { value: 'explain', label: '解释代码', desc: '逐段解释代码逻辑与关键设计', needsPrompt: false },
  { value: 'review', label: '代码审查', desc: '找出缺陷、边界条件与安全风险', needsPrompt: false },
  { value: 'chat', label: 'AI 对话', desc: '围绕代码自由提问或要求重构', needsPrompt: true },
  { value: 'search', label: '联网检索', desc: '检索最新文档 / 用法并总结，标注来源', needsPrompt: true },
]

const currentAction = computed(() => actions.find((a) => a.value === form.action) || actions[0])
const modelOptions = computed(() => (config.value?.models ?? []).map((m) => ({ value: m.id, label: m.id })))
const languageOptions = [
  { value: 'python', label: 'Python' },
  { value: 'javascript', label: 'JavaScript' },
  { value: 'typescript', label: 'TypeScript' },
  { value: 'go', label: 'Go' },
  { value: 'shell', label: 'Shell' },
  { value: 'json', label: 'JSON' },
  { value: 'yaml', label: 'YAML' },
  { value: 'markdown', label: 'Markdown' },
  { value: 'html', label: 'HTML' },
  { value: 'css', label: 'CSS' },
  { value: 'sql', label: 'SQL' },
  { value: 'text', label: 'Plain Text' },
]
const webSearchAvailable = computed(() => config.value?.webSearchEnabled !== false)

const segments = computed(() => {
  if (!result.value?.suggestion) return []
  if (['complete', 'fix', 'generate'].includes(form.action)) {
    return [{ type: 'code' as const, lang: form.language, content: result.value.suggestion }]
  }
  return splitCodeSegments(result.value.suggestion)
})

async function loadConfig() {
  configLoading.value = true
  configError.value = ''
  try {
    const cfg = await apiGet.aiAssistConfig()
    config.value = cfg
    if (cfg.defaultModel) form.model = cfg.defaultModel
    if (cfg.webSearchEnabled === false) form.webSearch = false
  } catch (e) {
    configError.value = getErrorMessage(e, '加载 AI 配置失败')
  } finally {
    configLoading.value = false
  }
}

onMounted(loadConfig)

function onFileNameBlur() {
  if (form.fileName.trim()) form.language = detectLanguage(form.fileName.trim())
}

async function submit() {
  if (submitting.value) return
  if (currentAction.value.needsPrompt && !form.prompt.trim()) {
    message.warning(`请填写${form.action === 'search' ? '检索问题' : '需求描述'}`)
    return
  }
  if (form.action !== 'generate' && form.action !== 'search' && !form.code.trim() && !form.prompt.trim()) {
    message.warning('请输入代码或问题')
    return
  }
  submitting.value = true
  result.value = null
  try {
    const req: AiAssistReq = {
      action: form.action,
      language: form.language,
      code: form.code,
      prompt: form.prompt,
      context: form.context || undefined,
      fileName: form.fileName || undefined,
      model: form.model || undefined,
      temperature: form.temperature,
      maxTokens: form.maxTokens,
      webSearch: form.action === 'search' ? true : form.webSearch,
    }
    const res = await apiPost.aiAssist(req)
    result.value = typeof res === 'string' ? { suggestion: res } : res
  } catch (e) {
    message.error(getErrorMessage(e, 'AI 辅助请求失败'))
  } finally {
    submitting.value = false
  }
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    message.success('已复制')
  } catch {
    message.warning('复制失败，请手动选择文本复制')
  }
}

function clearForm() {
  form.code = ''
  form.prompt = ''
  form.context = ''
  form.fileName = ''
  result.value = null
}

function metaLine(resp: AiAssistResp): string {
  const parts: string[] = []
  if (resp.model) parts.push(resp.model)
  if (resp.provider) parts.push(resp.provider)
  if (resp.latencyMs) parts.push(`${Math.round(resp.latencyMs)}ms`)
  if (resp.promptTokens || resp.completionTokens) parts.push(`tokens ${resp.promptTokens ?? 0}+${resp.completionTokens ?? 0}`)
  if (resp.totalCost) parts.push(`cost ${resp.totalCost}`)
  return parts.join(' · ')
}
</script>

<template>
  <section class="page ai-page" aria-labelledby="ai-page-title">
    <div class="page-header ai-top">
      <div class="page-heading">
        <h1 id="ai-page-title" class="page-title"><RobotOutlined aria-hidden="true" /> AI 辅助编程</h1>
        <p class="page-sub">
          接入平台推理网关的大模型（{{ configLoading ? '加载中…' : (config?.models?.length ? `${config.models.length} 个可用模型` : '默认模型') }}），支持联网检索、代码生成、补全、修复与审查。
        </p>
      </div>
      <div class="page-actions top-actions">
        <a-button @click="showSettings = !showSettings"><SettingOutlined aria-hidden="true" /> 模型与参数</a-button>
        <a-button @click="clearForm"><ClearOutlined aria-hidden="true" /> 清空</a-button>
        <a-button type="primary" :loading="submitting" @click="submit"><SendOutlined aria-hidden="true" /> 发送请求</a-button>
      </div>
    </div>

    <a-alert v-if="configError" type="error" show-icon role="alert" :message="configError" style="margin-bottom: var(--space-2-5)">
      <template #action><a-button size="small" @click="loadConfig">重试</a-button></template>
    </a-alert>

    <div class="ai-grid">
      <a-card class="input-card" :body-style="{ padding: 'var(--space-3-5)' }">
        <div v-if="showSettings" class="settings-box">
          <div class="setting-row">
            <span>模型</span>
            <a-auto-complete v-model:value="form.model" :options="modelOptions" style="flex: 1" placeholder="模型别名，如 qwen-7b" aria-label="模型" />
          </div>
          <div class="setting-grid">
            <label>温度
              <a-select v-model:value="form.temperature" size="small" style="width: 78px" aria-label="温度">
                <a-select-option :value="0">0</a-select-option>
                <a-select-option :value="0.2">0.2</a-select-option>
                <a-select-option :value="0.5">0.5</a-select-option>
                <a-select-option :value="0.8">0.8</a-select-option>
              </a-select>
            </label>
            <label>最大 tokens
              <a-input-number v-model:value="form.maxTokens" size="small" :min="128" :max="8192" :step="256" style="width: 96px" aria-label="最大 tokens" />
            </label>
            <label>
              <a-switch v-model:checked="form.webSearch" size="small" :disabled="!webSearchAvailable" aria-label="联网检索" /> 联网检索
            </label>
          </div>
          <div v-if="config?.providers?.length" class="provider-list">
            <span class="provider-title"><ApiOutlined /> 推理网关提供方：</span>
            <a-tag v-for="p in config.providers" :key="p.name" :color="p.hasKey ? 'green' : 'default'">
              {{ p.name }} · {{ p.hasKey ? '已配置' : '未配置' }}
            </a-tag>
          </div>
        </div>

        <a-form layout="vertical">
          <a-form-item label="操作类型">
            <div class="action-chips">
              <button
                v-for="a in actions"
                :key="a.value"
                type="button"
                class="action-chip"
                :class="{ active: form.action === a.value }"
                :aria-pressed="form.action === a.value"
                :title="a.desc"
                @click="form.action = a.value"
              >{{ a.label }}</button>
            </div>
            <div class="action-desc">{{ currentAction.desc }}</div>
          </a-form-item>

          <div class="form-grid">
            <a-form-item label="语言">
              <ResourceSelect v-model:value="form.language" :options="languageOptions" :allow-clear="false" placeholder="选择语言" />
            </a-form-item>
            <a-form-item label="文件名（可选，失焦自动识别语言）">
              <a-input v-model:value="form.fileName" placeholder="train.py" @blur="onFileNameBlur" />
            </a-form-item>
          </div>

          <a-form-item :label="form.action === 'generate' || form.action === 'search' ? '代码（可选参考）' : '代码'">
            <a-textarea
              v-model:value="form.code"
              :rows="10"
              class="mono-input"
              :placeholder="form.action === 'generate' ? '可选：粘贴已有代码作为生成参考…' : form.action === 'search' ? '可选：粘贴相关代码片段…' : '粘贴需要处理的代码…'"
            />
          </a-form-item>

          <a-form-item :label="form.action === 'search' ? '检索问题' : form.action === 'generate' || form.action === 'chat' ? '需求 / 问题' : '补充说明 / 报错信息（可选）'">
            <a-textarea v-model:value="form.prompt" :rows="3" :placeholder="form.action === 'search' ? '例如 PyTorch 2.6 torch.load weights_only 默认值变化' : '例如 写一个带早停的训练循环 / 修复这个 KeyError'" />
          </a-form-item>

          <a-form-item label="额外上下文（可选）">
            <a-textarea v-model:value="form.context" :rows="2" placeholder="项目背景、运行环境、限制条件等" />
          </a-form-item>

          <a-button type="primary" block size="large" :loading="submitting" @click="submit">
            <SendOutlined /> {{ form.action === 'search' ? '联网检索并总结' : '请求 AI 辅助' }}
          </a-button>
        </a-form>
      </a-card>

      <a-card class="result-card" :body-style="{ padding: 'var(--space-3-5)' }">
        <template #title>
          <span>AI 回复</span>
          <a-tag v-if="result?.action" color="blue" style="margin-left: var(--space-2)">{{ result.action }}</a-tag>
        </template>
        <a-spin :spinning="submitting" tip="模型生成中…">
          <div v-if="!result && !submitting" class="result-empty">
            <RobotOutlined />
            <div>选择操作类型并输入代码或问题，结果会显示在这里</div>
            <div class="empty-tip">支持代码块复制、联网来源引用、模型耗时与 Token 统计</div>
          </div>

          <template v-if="result">
            <template v-for="(seg, i) in segments" :key="i">
              <div v-if="seg.type === 'text'" class="answer-text">{{ seg.content }}</div>
              <div v-else class="code-block">
                <div class="code-block-head">
                  <span>{{ seg.lang || form.language }}</span>
                  <a-button type="text" size="small" @click="copy(seg.content)"><CopyOutlined /> 复制代码</a-button>
                </div>
                <pre class="code-pre"><code>{{ seg.content }}</code></pre>
              </div>
            </template>

            <div v-if="result.explanation" class="explanation">
              <div class="section-label">说明</div>
              <div class="answer-text">{{ result.explanation }}</div>
            </div>

            <div v-if="result.warnings?.length" class="warnings">
              <a-alert v-for="(w, i) in result.warnings" :key="i" type="warning" show-icon :message="w" banner />
            </div>

            <div v-if="result.sources?.length" class="sources">
              <div class="section-label"><GlobalOutlined /> 检索来源</div>
              <a v-for="(src, i) in result.sources" :key="src.url" :href="src.url" target="_blank" rel="noopener noreferrer" class="source-item">
                <span class="source-idx">[{{ i + 1 }}]</span>
                <span class="source-main">
                  <span class="source-title">{{ src.title }}</span>
                  <span v-if="src.snippet" class="source-snippet">{{ src.snippet }}</span>
                </span>
              </a>
            </div>

            <div v-if="metaLine(result)" class="meta-line">{{ metaLine(result) }}</div>
          </template>
        </a-spin>
      </a-card>
    </div>
  </section>
</template>

<style scoped>
.ai-page { padding-top: var(--space-1); }
.page-title { display: flex; align-items: center; gap: var(--space-1-75); }
.ai-grid { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: var(--space-3-5); align-items: start; }
.input-card, .result-card { border-radius: 12px; }
.settings-box { padding: var(--space-2-5); background: var(--mcp-surface-muted); border: 1px solid var(--mcp-border-soft); border-radius: 8px; margin-bottom: var(--space-3); display: flex; flex-direction: column; gap: var(--space-2); }
.setting-row { display: flex; align-items: center; gap: var(--space-2); font-size: var(--font-size-12-5); color: var(--mcp-text-secondary); }
.setting-grid { display: flex; gap: var(--space-3); flex-wrap: wrap; align-items: center; font-size: var(--font-size-12-5); color: var(--mcp-text-secondary); }
.setting-grid label { display: inline-flex; align-items: center; gap: var(--space-1-25); }
.provider-list { display: flex; flex-wrap: wrap; gap: var(--space-1-25); align-items: center; font-size: var(--font-size-11-5); color: var(--mcp-text-muted); }
.provider-title { display: inline-flex; align-items: center; gap: var(--space-1); }
.action-chips { display: flex; flex-wrap: wrap; gap: var(--space-1-25); }
.action-chip {
  border: 1px solid var(--mcp-border-subtle); background: var(--mcp-white); color: var(--mcp-text-secondary); border-radius: 14px; padding: var(--space-0-75) var(--space-2-5);
  font-size: var(--font-size-xs); cursor: pointer;
}
.action-chip:hover { border-color: var(--mcp-primary-border); color: var(--mcp-primary-hover); }
.action-chip.active { background: var(--mcp-primary); border-color: var(--mcp-primary); color: var(--mcp-white); font-weight: 600; }
.action-desc { margin-top: var(--space-1-25); font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.mono-input :deep(textarea) { font-family: 'JetBrains Mono', Consolas, monospace; font-size: var(--font-size-12-5); }
.result-card { min-height: 420px; }
.result-empty { min-height: 330px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: var(--space-1-75); color: var(--mcp-text-muted); font-size: var(--font-size-base); text-align: center; padding: 0 var(--space-4); }
.result-empty > :first-child { font-size: var(--font-size-32); color: var(--mcp-primary-light); }
.empty-tip { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.answer-text { font-size: var(--font-size-base); color: var(--mcp-text); white-space: pre-wrap; word-break: break-word; line-height: 1.65; margin-bottom: var(--space-2); }
.code-block { border: 1px solid var(--mcp-border-subtle); border-radius: 8px; overflow: hidden; margin: var(--space-1) 0 var(--space-2-5); background: var(--mcp-text-strong); }
.code-block-head { display: flex; align-items: center; justify-content: space-between; padding: var(--space-0-75) var(--space-2) var(--space-0-75) var(--space-2-5); background: var(--mcp-code-bg); color: var(--mcp-border-strong); font-size: var(--font-size-11-5); font-family: monospace; }
.code-block-head :deep(.ant-btn) { color: var(--mcp-border-strong); font-size: var(--font-size-11-5); }
.code-block-head :deep(.ant-btn:hover) { color: var(--mcp-white); background: var(--mcp-white-alpha-12); }
.code-pre { margin: 0; padding: var(--space-2-5) var(--space-3); overflow-x: auto; max-height: 480px; font-size: var(--font-size-12-5); line-height: 1.6; color: var(--mcp-border-subtle); font-family: 'JetBrains Mono', Consolas, monospace; }
.code-pre code { white-space: pre; }
.explanation { margin-top: var(--space-2); }
.section-label { font-size: var(--font-size-xs); font-weight: 600; color: var(--mcp-text-secondary); margin-bottom: var(--space-1-25); display: flex; align-items: center; gap: var(--space-1); }
.warnings { margin: var(--space-2) 0; display: flex; flex-direction: column; gap: var(--space-1); }
.sources { margin-top: var(--space-2-5); border-top: 1px dashed var(--mcp-border-subtle); padding-top: var(--space-2); display: flex; flex-direction: column; gap: var(--space-1-25); }
.source-item { display: flex; gap: var(--space-1-5); text-decoration: none; color: var(--mcp-primary-hover); font-size: var(--font-size-12-5); line-height: 1.45; }
.source-item:hover .source-title { text-decoration: underline; }
.source-idx { flex-shrink: 0; color: var(--mcp-text-muted); }
.source-main { display: flex; flex-direction: column; min-width: 0; }
.source-title { font-weight: 500; word-break: break-word; }
.source-snippet { color: var(--mcp-text-muted); font-size: var(--font-size-2xs); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.meta-line { margin-top: var(--space-2-5); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-family: monospace; }
@media (max-width: 1024px) {
  .ai-grid { grid-template-columns: 1fr; }
}
@media (max-width: 768px) {
  .top-actions { width: 100%; }
  .top-actions :deep(.ant-btn) { flex: 1 1 auto; }
  .setting-row { flex-wrap: wrap; }
}
</style>