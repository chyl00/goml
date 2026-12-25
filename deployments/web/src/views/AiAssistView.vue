<script setup lang="ts">
import { reactive, ref } from 'vue'
import { apiPost } from '@/api/endpoints'
import { withSubmit } from '@/composables/useCrud'
import { ApiError } from '@/api/client'
import { message } from 'ant-design-vue'

const submitting = ref(false)
const result = ref('')
const resultLoading = ref(false)

const form = reactive({
  action: 'complete',
  code: '',
  language: 'python',
  context: '',
})

const actions = [
  { value: 'complete', label: '补全代码', desc: '根据上下文补全下一行/段代码' },
  { value: 'fix', label: '修复错误', desc: '分析报错并给出修复建议' },
  { value: 'generate', label: '生成代码', desc: '根据描述生成代码片段' },
  { value: 'explain', label: '解释代码', desc: '逐行解释代码逻辑' },
]

async function submit() {
  if (!form.code.trim()) { message.warning('请输入代码'); return }
  submitting.value = true
  resultLoading.value = true
  result.value = ''
  try {
    const res = await apiPost.aiAssist({
      action: form.action,
      code: form.code,
      language: form.language,
      context: form.context,
    })
    result.value = typeof res === 'string' ? res : JSON.stringify(res, null, 2)
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : 'AI 辅助请求失败')
  } finally {
    submitting.value = false
    resultLoading.value = false
  }
}
</script>

<template>
  <div class="page">
    <a-card title="AI 辅助编程">
      <a-form layout="vertical">
        <a-form-item label="操作类型">
          <a-select v-model:value="form.action" style="width: 100%">
            <a-select-option v-for="a in actions" :key="a.value" :value="a.value">
              <span>{{ a.label }}</span>
              <span style="color: var(--mcp-text-secondary); font-size: 12px; margin-left: 8px">{{ a.desc }}</span>
            </a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="编程语言">
          <a-input v-model:value="form.language" placeholder="python" />
        </a-form-item>
        <a-form-item label="代码" required>
          <a-textarea v-model:value="form.code" :rows="8" placeholder="粘贴需要 AI 辅助的代码..." style="font-family: monospace" />
        </a-form-item>
        <a-form-item label="补充上下文（可选）">
          <a-textarea v-model:value="form.context" :rows="3" placeholder="报错信息、需求描述等" />
        </a-form-item>
        <a-button type="primary" :loading="submitting" @click="submit">请求 AI 辅助</a-button>
      </a-form>
    </a-card>

    <a-card v-if="result || resultLoading" title="AI 回复" style="margin-top: 16px">
      <a-spin :spinning="resultLoading">
        <pre class="code-block" style="max-height: 480px">{{ result || '(生成中...)' }}</pre>
      </a-spin>
    </a-card>
  </div>
</template>
