<script setup lang="ts">
// HTTP 方法标签：浅底 + 同色相描边 + 压深文字，全部使用不透明色（见设计规范 §2.3）。
import { computed } from 'vue'

/** 文字色：同色相压深，避免亮色前景在浅底上对比度不足。 */
const INK: Record<string, string> = {
  GET: '#0f7a41',
  POST: '#c2721a',
  PUT: '#0a5fbe',
  PATCH: '#71319a',
  DELETE: '#c41c10',
  HEAD: '#00756f',
  OPTIONS: '#565e66',
}

/** 底色：不透明浅色，不随容器背景透出。 */
const BG: Record<string, string> = {
  GET: '#e9f6ef',
  POST: '#fdf4e7',
  PUT: '#eaf3fe',
  PATCH: '#f4ecfa',
  DELETE: '#fdecee',
  HEAD: '#e6f7f7',
  OPTIONS: '#f0f2f5',
}

/** 描边：与底色同色相的不透明浅色。 */
const BORDER: Record<string, string> = {
  GET: '#b7e1c9',
  POST: '#f5d6a8',
  PUT: '#b5d5fb',
  PATCH: '#dbc5ec',
  DELETE: '#f5b9c3',
  HEAD: '#b3e3e3',
  OPTIONS: '#d8dce2',
}

const props = defineProps<{ method: string }>()

const label = computed(() => (props.method || '').toUpperCase() || '—')
const ink = computed(() => INK[label.value] ?? INK.OPTIONS)
const bg = computed(() => BG[label.value] ?? BG.OPTIONS)
const border = computed(() => BORDER[label.value] ?? BORDER.OPTIONS)
</script>

<template>
  <span class="mt" :style="{ color: ink, background: bg, borderColor: border }">{{ label }}</span>
</template>

<style scoped>
.mt {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  height: 20px;
  min-width: 44px;
  padding: 0 7px;
  border: 1px solid;
  border-radius: 3px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.4px;
  line-height: 1;
  white-space: nowrap;
}
</style>
