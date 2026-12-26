<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { ApiError } from '@/api/client'
import { message } from 'ant-design-vue'

const models = ref<string[]>([])
const model = ref('')
const temp = ref(0.7)
const messages = ref('你好，请用一句话介绍算力平台')
const output = ref('')
const loading = ref(false)

async function loadModels() {
  try {
    const s = await apiGet.inferenceStats()
    const names = Object.keys(s?.models ?? {})
    models.value = names
    model.value = names[0] ?? ''
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '加载模型列表失败')
  }
}
onMounted(loadModels)

async function run() {
  loading.value = true
  output.value = ''
  try {
    const data = await apiPost.playground({
      model: model.value,
      temperature: temp.value,
      messages: [{ role: 'user', content: messages.value }],
    })
    // 对齐后端 types.PlaygroundResp：content 为模型输出
    output.value = data?.content ?? JSON.stringify(data)
    message.success('推理完成')
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '推理失败')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="page">
    <a-card title="在线试用（Playground）" style="max-width: 760px">
      <a-form layout="vertical">
        <a-form-item label="模型">
          <a-select v-model:value="model">
            <a-select-option v-for="m in models" :key="m" :value="m">{{ m }}</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="Temperature">
          <a-slider v-model:value="temp" :min="0" :max="2" :step="0.1" />
        </a-form-item>
        <a-form-item label="消息">
          <a-textarea v-model:value="messages" :rows="4" placeholder="输入测试消息" />
        </a-form-item>
        <a-form-item>
          <a-button type="primary" :loading="loading" @click="run">运行推理</a-button>
        </a-form-item>
        <a-form-item label="输出">
          <a-spin v-if="loading" />
          <div v-else-if="output" class="code-block">{{ output }}</div>
          <a-empty v-else description="尚未运行" />
        </a-form-item>
      </a-form>
    </a-card>
  </div>
</template>
