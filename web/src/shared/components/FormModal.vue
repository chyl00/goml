<script setup lang="ts">
// 通用表单弹窗：统一 open/title/confirmLoading/width 与事件命名，并按视口宽度自适应。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { clampToViewport, parseWidth } from '@/shared/utils/responsive'

const props = withDefaults(defineProps<{
  open: boolean
  title: string
  confirmLoading?: boolean
  width?: string | number
  okText?: string
  cancelText?: string
}>(), {
  width: 560,
  okText: '确定',
  cancelText: '取消',
})

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'ok'): void
}>()

const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1440)
const onResize = () => { viewportWidth.value = window.innerWidth }
onMounted(() => window.addEventListener('resize', onResize, { passive: true }))
onUnmounted(() => window.removeEventListener('resize', onResize))

const modalWidth = computed(() => clampToViewport(parseWidth(props.width, 560), viewportWidth.value, 16))
</script>

<template>
  <a-modal
    :open="open"
    :title="title"
    :confirm-loading="confirmLoading"
    :width="modalWidth"
    :ok-text="okText"
    :cancel-text="cancelText"
    :mask-closable="!confirmLoading"
    :keyboard="!confirmLoading"
    :closable="!confirmLoading"
    :cancel-button-props="{ disabled: !!confirmLoading }"
    centered
    wrap-class-name="app-form-modal"
    @update:open="emit('update:open', $event)"
    @ok="emit('ok')"
  >
    <slot />
  </a-modal>
</template>