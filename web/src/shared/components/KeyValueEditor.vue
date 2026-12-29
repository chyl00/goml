<script setup lang="ts">
// 通用键值对行编辑器：环境变量等简单对象按「名称 + 值」逐行增删，自动处理增删与更新。
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons-vue'
import type { KeyValueRow } from '@/shared/utils/keyValue'

withDefaults(defineProps<{
  keyPlaceholder?: string
  valuePlaceholder?: string
  addText?: string
  emptyText?: string
}>(), {
  keyPlaceholder: '名称，例如 CUDA_VISIBLE_DEVICES',
  valuePlaceholder: '值',
  addText: '添加一项',
  emptyText: '暂未配置，点击下方按钮添加',
})

const rows = defineModel<KeyValueRow[]>({ required: true })

function addRow() {
  rows.value = [...rows.value, { key: '', value: '' }]
}

function removeRow(index: number) {
  rows.value = rows.value.filter((_, i) => i !== index)
}

function updateRow(index: number, field: 'key' | 'value', value: string) {
  rows.value = rows.value.map((row, i) => (i === index ? { ...row, [field]: value } : row))
}
</script>

<template>
  <div class="kv-editor">
    <div v-if="!rows.length" class="kv-empty">{{ emptyText }}</div>
    <div v-for="(row, index) in rows" :key="index" class="kv-row">
      <a-input
        :value="row.key"
        :placeholder="keyPlaceholder"
        :aria-label="`${keyPlaceholder} 第 ${index + 1} 行`"
        class="kv-key"
        @update:value="(v: string) => updateRow(index, 'key', v)"
      />
      <a-input
        :value="row.value"
        :placeholder="valuePlaceholder"
        :aria-label="`${valuePlaceholder} 第 ${index + 1} 行`"
        class="kv-value"
        @update:value="(v: string) => updateRow(index, 'value', v)"
      />
      <a-button type="text" danger size="small" :aria-label="`删除第 ${index + 1} 行`" @click="removeRow(index)">
        <DeleteOutlined aria-hidden="true" />
      </a-button>
    </div>
    <a-button type="dashed" size="small" class="kv-add" @click="addRow">
      <PlusOutlined aria-hidden="true" /> {{ addText }}
    </a-button>
  </div>
</template>

<style scoped>
.kv-editor { display: flex; flex-direction: column; gap: 6px; width: 100%; }
.kv-row { display: flex; align-items: center; gap: 6px; }
.kv-key { flex: 0 0 42%; min-width: 0; }
.kv-value { flex: 1 1 auto; min-width: 0; }
.kv-empty { font-size: var(--font-size-sm); color: var(--mcp-text-muted); padding: 2px 0; }
.kv-add { align-self: flex-start; }
</style>
