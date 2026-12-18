<script setup lang="ts">
// HTTP 方法标签：Postman 配色 + 描边徽标（浅底深字保证可读性，描边/底色取方法主色）。
import { computed } from 'vue'

/** 方法主色：GET 绿 / POST 橙 / PUT 蓝 / PATCH 紫 / DELETE 红，用于底色与描边。 */
const ACCENT: Record<string, string> = {
  GET: '#18a058',
  POST: '#d97706',
  PUT: '#2080f0',
  PATCH: '#8e44ad',
  DELETE: '#d03050',
  HEAD: '#00a3a3',
  OPTIONS: '#7d8590',
}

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

const props = defineProps<{ method: string }>()

const label = computed(() => (props.method || '').toUpperCase() || '—')
const accent = computed(() => ACCENT[label.value] ?? ACCENT.OPTIONS)
const ink = computed(() => INK[label.value] ?? INK.OPTIONS)
</script>

<template>
  <span class="mt" :style="{ color: ink, background: `${accent}14`, borderColor: `${accent}55` }">{{ label }}</span>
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
