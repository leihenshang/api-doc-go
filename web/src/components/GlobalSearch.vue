<script setup lang="ts">
// 顶栏全局搜索入口（按钮）+ 搜索弹窗：跨项目检索 接口 / 项目文档（含正文）/ 项目，
// 结果分组展示、键盘上下选择、回车/点击直达。可见性由后端按身份限定（管理员全量，其余仅参与的项目）。
// 快捷键：Ctrl/Cmd + K 打开弹窗。
import { searchAll, type SearchItem, type SearchResult } from '@/api/content'
import MethodTag from '@/components/MethodTag.vue'
import { ErrCode } from '@/types/api'
import { SearchOutline } from '@vicons/ionicons5'
import { NIcon, NInput, NModal, NSpin } from 'naive-ui'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

const router = useRouter()
const route = useRoute()
const { t } = useI18n()

const show = ref(false)
const keyword = ref('')
const loading = ref(false)
const result = ref<SearchResult | null>(null)
/** 键盘上下键选中的下标（-1 表示未选）。 */
const activeIdx = ref(-1)
const inputRef = ref<InstanceType<typeof NInput> | null>(null)

/** 扁平化结果顺序（接口 → 文档 → 项目），用于键盘导航与回车打开。 */
const flat = computed<SearchItem[]>(() => {
  const r = result.value
  if (!r) return []
  return [...r.apis, ...r.docs, ...r.projects]
})

/** 分组标题随语言切换（label 用 computed，切语言即时更新）。 */
const groups = computed(() => {
  const r = result.value
  if (!r) return []
  return [
    { key: 'apis', label: t('search.groupApis'), items: r.apis },
    { key: 'docs', label: t('search.groupDocs'), items: r.docs },
    { key: 'projects', label: t('search.groupProjects'), items: r.projects },
  ].filter((g) => g.items.length)
})

let timer: ReturnType<typeof setTimeout> | undefined
watch(keyword, (kw) => {
  clearTimeout(timer)
  if (!kw.trim()) {
    result.value = null
    activeIdx.value = -1
    return
  }
  // 去抖：避免逐字请求
  timer = setTimeout(() => void run(kw.trim()), 300)
})

async function run(text: string): Promise<void> {
  loading.value = true
  try {
    const res = await searchAll(text, 6)
    result.value = res.code === ErrCode.Success && res.data ? res.data : null
    activeIdx.value = -1
  } finally {
    loading.value = false
  }
}

/** 打开弹窗并聚焦输入框。 */
function openSearch(): void {
  show.value = true
  void nextTick(() => inputRef.value?.focus())
}

/** 关闭弹窗并清理本次搜索态（下次打开是干净的）。 */
function closeSearch(): void {
  show.value = false
  keyword.value = ''
  result.value = null
  activeIdx.value = -1
  loading.value = false
  clearTimeout(timer)
}

/** 命中项跳转：接口/文档直达对应详情，项目进入其接口页。 */
function jump(item: SearchItem): void {
  closeSearch()
  if (item.kind === 'api') {
    void router.push({ name: 'projectApis', params: { projectId: item.project_id }, query: { api: String(item.id) } })
    return
  }
  if (item.kind === 'doc') {
    void router.push({ name: 'projectDocs', params: { projectId: item.project_id }, query: { doc: String(item.id) } })
    return
  }
  void router.push({ name: 'projectApis', params: { projectId: item.project_id } })
}

function isActive(item: SearchItem): boolean {
  const current = activeIdx.value >= 0 ? flat.value[activeIdx.value] : undefined
  return Boolean(current && current.kind === item.kind && current.id === item.id)
}

function onKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape') {
    closeSearch()
    return
  }
  if (!flat.value.length) return
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    activeIdx.value = (activeIdx.value + 1) % flat.value.length
    return
  }
  if (e.key === 'ArrowUp') {
    e.preventDefault()
    activeIdx.value = (activeIdx.value - 1 + flat.value.length) % flat.value.length
    return
  }
  if (e.key === 'Enter') {
    e.preventDefault()
    jump(flat.value[activeIdx.value >= 0 ? activeIdx.value : 0])
  }
}

/** 全局快捷键：Ctrl/Cmd + K 打开搜索弹窗。 */
function onGlobalKey(e: KeyboardEvent): void {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    openSearch()
  }
}

onMounted(() => window.addEventListener('keydown', onGlobalKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onGlobalKey))

watch(() => route.fullPath, () => {
  if (show.value) closeSearch()
})
</script>

<template>
  <span class="gs">
    <button
      type="button"
      class="gs-btn"
      :title="t('search.open')"
      :aria-label="t('search.open')"
      data-testid="search.open"
      @click="openSearch"
    >
      <n-icon :component="SearchOutline" :size="18" />
    </button>

    <n-modal
      v-model:show="show"
      :show-icon="false"
      :auto-focus="false"
      :mask-closable="true"
      :close-on-esc="true"
      transform-origin="center"
      class="gs-modal"
      @after-leave="closeSearch"
    >
      <div class="gs-box" @keydown="onKeydown">
        <div class="gs-input-row">
          <n-input
            ref="inputRef"
            v-model:value="keyword"
            size="large"
            clearable
            :bordered="false"
            :placeholder="t('search.placeholder')"
            data-testid="search.input"
          >
            <template #prefix><n-icon :component="SearchOutline" color="#7d8590" /></template>
          </n-input>
        </div>

        <div class="gs-body">
          <div v-if="!keyword.trim()" class="gs-hint">
            <p class="gs-hint-line">{{ t('search.hint') }}</p>
            <p class="gs-hint-keys"><kbd>↑</kbd><kbd>↓</kbd> {{ t('search.hintNav') }} · <kbd>Enter</kbd> {{ t('search.hintOpen') }} · <kbd>Esc</kbd> {{ t('search.hintClose') }}</p>
          </div>
          <n-spin v-else :show="loading">
            <p v-if="!groups.length && !loading" class="gs-empty">{{ t('search.empty') }}</p>
            <div v-for="g in groups" :key="g.key" class="gs-group">
              <p class="gs-title">{{ g.label }}</p>
              <button
                v-for="it in g.items"
                :key="`${g.key}-${it.id}`"
                type="button"
                class="gs-item"
                :class="{ 'gs-item--active': isActive(it) }"
                @mousedown.prevent="jump(it)"
              >
                <span class="gs-main">
                  <method-tag v-if="it.kind === 'api'" :method="it.method" class="gs-method" />
                  <span class="gs-name ellipsis">{{ it.title }}</span>
                </span>
                <span class="gs-sub ellipsis">{{ it.subtitle }}</span>
                <span v-if="it.kind !== 'project'" class="gs-proj ellipsis">{{ it.project_name }}</span>
              </button>
            </div>
          </n-spin>
        </div>
      </div>
    </n-modal>
  </span>
</template>

<style scoped>
.gs {
  display: inline-flex;
  align-items: center;
}

/* 顶栏搜索按钮：与通知铃铛同款 28×28 圆角图标按钮 */
.gs-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: none;
  color: var(--app-text-2, #5c6670);
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.gs-btn:hover {
  background: var(--app-hover, #f4f6f8);
  color: var(--app-text);
}
</style>

<style>
/* 弹窗壳层是 Naive 渲染到 body 的，需非 scoped 样式控制尺寸与外观 */
.gs-modal {
  width: 560px;
  max-width: calc(100vw - 24px);
  border-radius: 8px;
  padding: 0;
  overflow: hidden;
  /* n-modal 不带 preset 时无卡片背景，需显式给白底，否则内容透出遮罩 */
  background: var(--app-panel, #ffffff);
  color: var(--app-text, #1f2329);
}

.gs-box {
  display: flex;
  flex-direction: column;
  max-height: 70vh;
}

.gs-input-row {
  padding: 4px 6px;
  border-bottom: 1px solid var(--app-border, #ebedf0);
}

.gs-input-row .n-input {
  --n-font-size: 14px !important;
  --n-height: 40px !important;
  --n-border-radius: 0 !important;
  --n-color: transparent !important;
  --n-border: none !important;
  --n-border-focus: none !important;
  --n-box-shadow-focus: none !important;
  --n-padding-left: 8px !important;
}

.gs-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  padding: 6px 0 8px;
}

.gs-hint {
  padding: 16px 16px 10px;
}

.gs-hint-line {
  margin: 0 0 8px;
  color: var(--app-text-2, #5c6670);
  font-size: 13px;
}

.gs-hint-keys {
  margin: 0;
  color: var(--app-muted, #7d8590);
  font-size: 12px;
}

.gs-hint-keys kbd {
  display: inline-block;
  min-width: 18px;
  padding: 0 5px;
  margin: 0 2px 0 6px;
  border: 1px solid var(--app-border, #ebedf0);
  border-radius: 3px;
  background: var(--app-panel-sub, #fafbfc);
  color: var(--app-text-2, #5c6670);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  line-height: 18px;
  text-align: center;
}

.gs-hint-keys kbd:first-child {
  margin-left: 0;
}

.gs-empty {
  margin: 0;
  padding: 24px 12px;
  color: var(--app-muted, #7d8590);
  font-size: 13px;
  text-align: center;
}

.gs-group + .gs-group {
  margin-top: 4px;
  border-top: 1px solid var(--app-border, #ebedf0);
  padding-top: 4px;
}

.gs-title {
  margin: 0;
  padding: 6px 16px 4px;
  color: var(--app-muted, #7d8590);
  font-size: 12px;
}

.gs-item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 8px 16px;
  border: 0;
  background: none;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.gs-item:hover,
.gs-item--active {
  background: var(--app-primary-soft, #e8f5ee);
}

.gs-main {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex: 0 0 auto;
  max-width: 44%;
}

.gs-name {
  font-weight: 600;
}

.gs-method {
  flex: 0 0 auto;
}

.gs-sub {
  flex: 1 1 auto;
  min-width: 0;
  color: var(--app-muted, #7d8590);
  font-size: 12px;
}

.gs-proj {
  flex: 0 0 auto;
  max-width: 30%;
  padding: 0 6px;
  border-radius: 3px;
  background: #f5f6f8;
  color: var(--app-muted, #7d8590);
  font-size: 12px;
}

@media (max-width: 768px) {
  .gs-main {
    max-width: 52%;
  }

  .gs-sub,
  .gs-proj {
    display: none;
  }
}
</style>
