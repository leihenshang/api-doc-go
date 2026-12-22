<script setup lang="ts">
// 工作台空态：大号浅色图标 + 引导文案 + 快捷操作提示（接口页与文档页共用）。
import { NIcon } from 'naive-ui'
import type { Component } from 'vue'

withDefaults(defineProps<{ icon: Component; title: string; tips?: { label: string; value: string }[] }>(), {
  tips: () => [],
})
</script>

<template>
  <div class="empty-hint">
    <n-icon :component="icon" :size="72" class="eh-icon" />
    <p class="eh-title">{{ title }}</p>
    <ul v-if="tips.length" class="eh-tips">
      <li v-for="tip in tips" :key="tip.label">
        <span class="eh-label">{{ tip.label }}</span>
        <span class="eh-key">{{ tip.value }}</span>
      </li>
    </ul>
    <div v-if="$slots.default" class="eh-actions">
      <slot />
    </div>
  </div>
</template>

<style scoped>
.empty-hint {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  padding: 40px 20px;
  text-align: center;
}

.eh-icon {
  color: #dfe3e8;
}

.eh-title {
  margin: 14px 0 0;
  color: var(--app-text-2, #5c6670);
  font-size: 14px;
  font-weight: 600;
  line-height: 22px;
}

/* 提示做成一列对齐的紧凑面板：标签 / 说明两列对齐，避免左右两端拉开难读 */
.eh-tips {
  list-style: none;
  margin: 14px 0 0;
  padding: 10px 14px;
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 6px 12px;
  min-width: 280px;
  max-width: 100%;
  border: 1px solid var(--app-border, #ebedf0);
  border-radius: 6px;
  background: var(--app-panel-sub, #fafbfc);
  text-align: left;
}

.eh-tips li {
  display: contents;
  font-size: 12.5px;
  line-height: 19px;
}

.eh-label {
  color: var(--app-text-2, #5c6670);
  font-weight: 500;
  white-space: nowrap;
}

.eh-key {
  color: var(--app-muted, #7d8590);
}

.eh-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin-top: 16px;
}

@media (max-width: 480px) {
  .eh-tips {
    min-width: 0;
    width: 100%;
    grid-template-columns: 1fr;
    gap: 6px;
  }

  .eh-tips li {
    display: flex;
    flex-direction: column;
  }
}
</style>
