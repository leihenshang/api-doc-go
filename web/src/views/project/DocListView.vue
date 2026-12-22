<script setup lang="ts">
// 文档工作台：左侧树（分组 + 文档叶子 + 树上搜索），右侧仅承载
// 文档详情（?doc=<id>，可 ?edit=1 编辑）、回收站（?trash=1）；无选中时显示占位提示创建。
import {
    createApi, createDoc, listApis, listDocs, purgeApisBatch, purgeDocsBatch, restoreApisBatch, restoreDocsBatch,
} from '@/api/content'
import ApiDetailView from '@/views/project/ApiDetailView.vue'
import DocDetailView from '@/views/project/DocDetailView.vue'
import EmptyHint from '@/components/EmptyHint.vue'
import SectionTree from '@/components/SectionTree.vue'
import TablePager from '@/components/TablePager.vue'
import { useNumParam } from '@/composables/params'
import { useSplitSidebar } from '@/composables/sidebar'
import { useI18n } from 'vue-i18n'
import { useUserNames } from '@/composables/userNames'
import { useProjectStore } from '@/stores/project'
import { ErrCode } from '@/types/api'
import { fmtTime } from '@/utils/format'
import { ChevronForwardOutline, DocumentTextOutline, SearchOutline } from '@vicons/ionicons5'
import {
    NButton, NCard, NCheckbox, NEmpty, NForm, NFormItem, NIcon, NInput, NModal, NSelect, NSpin, NTable, useDialog,
    useMessage,
} from 'naive-ui'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const { t } = useI18n()
const dialog = useDialog()
const project = useProjectStore()
const { ensure: ensureUsers } = useUserNames()

const projectId = useNumParam('projectId')
const trash = computed(() => route.query.trash === '1')
/** 右侧视图：回收站 / 详情 / 空态占位。 */
const docId = computed(() => Number(route.query.doc) || 0)
/** 合并后同一个工作台也承载接口：?api=<id> 时右侧渲染接口详情。 */
const apiId = computed(() => Number(route.query.api) || 0)
/** B19：当前选中的文档分组（?group=<id>；0/缺省 = 不过滤）。 */
const groupId = computed(() => Number(route.query.group) || 0)
const groupTitle = computed(() => {
  const id = groupId.value
  if (!id) return ''
  return project.docGroups.find((g) => g.id === id)?.title ?? ''
})

const treeRef = ref<InstanceType<typeof SectionTree> | null>(null)
const splitEl = ref<HTMLElement | null>(null)
const {
  width: sidebarWidth,
  collapsed: sidebarCollapsed,
  dragging: resizing,
  startResize,
  resetWidth,
  setCollapsed,
} = useSplitSidebar()

// ---- 回收站列表（?trash=1） ----
/** 回收站行（文档 / 接口共用一个最小结构）。 */
interface TrashRow { id: number; title: string; update_time: string }
const rows = ref<TrashRow[]>([])
const total = ref(0)
const pageNum = ref(1)
const pageSize = ref(20)
const loading = ref(false)
const keyword = ref('')

// ---- 新建文档 ----
const showCreate = ref(false)
const form = reactive({ title: '' })

// ---- 新建接口（合并工作台后不再有独立的「API接口」页，入口收在这里） ----
const showCreateApi = ref(false)
const METHODS = ['GET', 'POST', 'PUT', 'DELETE', 'PATCH']
const apiForm = reactive({ name: '', method: 'GET', url: '', groupId: 0 })

function openCreateApi(): void {
  apiForm.name = ''
  apiForm.method = 'GET'
  apiForm.url = ''
  apiForm.groupId = groupId.value
  showCreateApi.value = true
}

async function submitApi(): Promise<void> {
  if (!apiForm.name.trim()) {
    message.warning(t('api.nameRequired'))
    return
  }
  const res = await createApi({
    project_id: projectId.value,
    api_name: apiForm.name.trim(),
    http_method_type: apiForm.method,
    url: apiForm.url.trim(),
    group_id: apiForm.groupId,
  })
  if (res.code !== ErrCode.Success || !res.data) {
    message.error(res.msg || t('common.createFailed'))
    return
  }
  showCreateApi.value = false
  message.success(t('api.created'))
  void treeRef.value?.reload()
  void router.replace({ name: 'projectDocs', params: { projectId: projectId.value }, query: { api: String(res.data.id) } })
}

const canCreate = computed(() => project.can(2))
const canDelete = computed(() => project.can(8))

/** 回收站类型：合并后接口与文档都要能还原（接口原来在「API接口」页的回收站里）。 */
const trashKind = computed<'doc' | 'api'>(() => (route.query.kind === 'api' ? 'api' : 'doc'))

async function loadTrash(): Promise<void> {
  loading.value = true
  // 翻页/搜索后原勾选已不在当前页，直接清空避免误操作。
  selected.value = []
  try {
    const common = {
      project_id: projectId.value,
      deleted: 1,
      keyword: keyword.value.trim() || undefined,
      page_num: pageNum.value,
      page_size: pageSize.value,
    }
    if (trashKind.value === 'api') {
      const res = await listApis(common)
      if (res.code === ErrCode.Success && res.data) {
        rows.value = res.data.items.map((a) => ({ id: a.id, title: a.api_name, update_time: a.update_time }))
        total.value = res.data.total
      } else {
        message.error(res.msg || t('common.loadFailed'))
      }
      return
    }
    const res = await listDocs({ ...common, group_id: groupId.value || undefined })
    if (res.code === ErrCode.Success && res.data) {
      rows.value = res.data.items.map((d) => ({ id: d.id, title: d.title, update_time: d.update_time }))
      total.value = res.data.total
    } else {
      message.error(res.msg || t('common.loadFailed'))
    }
  } finally {
    loading.value = false
  }
}

/** 切换回收站类型（文档 / 接口）：只改 query，重新加载由 trashKind 的 watch 触发。 */
function switchTrashKind(kind: 'doc' | 'api'): void {
  void router.push({
    name: 'projectDocs',
    params: { projectId: projectId.value },
    query: { trash: '1', ...(kind === 'api' ? { kind: 'api' } : {}) },
  })
}

/** 回收站可选每页条数（后端上限 200）：批量还原时一页勾选更省事。 */
const PAGE_SIZES = [10, 20, 40, 80, 100, 200]

/** 改每页条数后回到第 1 页重查（loadTrash 会清空勾选）。 */
function onPageSize(size: number): void {
  pageSize.value = size
  reload(1)
}

function reload(num = 1): void {
  pageNum.value = num
  void loadTrash()
}

watch(trash, (v) => {
  if (v) reload(1)
})

// 回收站里切换「文档 / 接口」：query 变化后重新取数（切换本身只改 query）。
watch(trashKind, () => {
  if (trash.value) reload(1)
})

async function submit(): Promise<void> {
  if (!form.title.trim()) {
    message.warning(t('doc.titleRequired'))
    return
  }
  // B19：新建落在当前选中的分组（未选 = 未分组），与客户端「文档在所在目录」对齐
  const res = await createDoc({ project_id: projectId.value, group_id: groupId.value, title: form.title.trim() })
  if (res.code !== ErrCode.Success || !res.data) {
    message.error(res.msg || t('common.createFailed'))
    return
  }
  showCreate.value = false
  form.title = ''
  void treeRef.value?.reload()
  void router.push({
    name: 'projectDocs',
    params: { projectId: projectId.value },
    query: { doc: String(res.data.id), edit: '1' },
  })
}

function closeDetail(): void {
  void router.replace({ name: 'projectDocs', params: { projectId: projectId.value } })
}

// ---- 回收站批量操作：勾选还原 / 彻底删除（操作列冻结）----
/** 已勾选的文档 id（仅当前页）。 */
const selected = ref<number[]>([])
const acting = ref(false)
const allChecked = computed(() => rows.value.length > 0 && selected.value.length === rows.value.length)
const someChecked = computed(() => selected.value.length > 0 && !allChecked.value)

function toggleAll(checked: boolean): void {
  selected.value = checked ? rows.value.map((d) => d.id) : []
}

function toggleOne(id: number, checked: boolean): void {
  selected.value = checked ? [...selected.value, id] : selected.value.filter((x) => x !== id)
}

/** 批量还原：服务端会把「已删除的所属分组（含祖先链）」一并恢复。 */
async function restoreSelected(): Promise<void> {
  if (!selected.value.length) return
  acting.value = true
  try {
    const res = trashKind.value === 'api' ? await restoreApisBatch([...selected.value]) : await restoreDocsBatch([...selected.value])
    if (res.code !== ErrCode.Success || !res.data) {
      message.error(res.msg || t('doc.restoreFailed'))
      return
    }
    const groups = Number((res.data as { groups?: number }).groups ?? 0)
    const extra = groups > 0 ? t('common.restoreExtra', { n: groups }) : ''
    const done = trashKind.value === 'api'
      ? t('api.restored', { n: res.data.restored })
      : t('doc.restored', { n: res.data.restored })
    message.success(done + extra)
    selected.value = []
    await loadTrash()
    void treeRef.value?.reload()
  } finally {
    acting.value = false
  }
}

/** 批量彻底删除（不可撤销）。 */
function purgeSelected(): void {
  if (!selected.value.length) return
  const count = selected.value.length
  dialog.warning({
    title: t('common.purge'),
    content: t('doc.purgeConfirm', { n: count }),
    positiveText: t('common.purge'),
    negativeText: t('common.cancel'),
    onPositiveClick: async () => {
      const res = trashKind.value === 'api' ? await purgeApisBatch([...selected.value]) : await purgeDocsBatch([...selected.value])
      if (res.code !== ErrCode.Success) {
        message.error(res.msg || t('common.deleteFailed'))
        return false
      }
      message.success(trashKind.value === 'api' ? t('api.purged', { n: count }) : t('doc.purged', { n: count }))
      selected.value = []
      await loadTrash()
    },
  })
}

async function restoreOne(d: TrashRow): Promise<void> {
  selected.value = [d.id]
  await restoreSelected()
}

function purgeOne(d: TrashRow): void {
  selected.value = [d.id]
  purgeSelected()
}

/** B19：清除分组过滤（回到「全部文档」）。 */
function clearGroupFilter(): void {
  void router.push({ name: 'projectDocs', params: { projectId: projectId.value }, query: {} })
}

onMounted(() => {
  // 树上的「新建接口」经 ?new=1 打开弹窗（projectApis 已重定向到这里）。
  if (route.query.new === '1') openCreateApi()
  void ensureUsers()
  if (trash.value) void loadTrash()
})
</script>

<template>
  <div ref="splitEl" class="split" :style="{ '--app-side-w': `${sidebarWidth}px` }">
    <!-- 回收站态覆盖整个内容区：隐藏左侧树 -->
    <aside v-if="!trash && !sidebarCollapsed" class="split-tree">
      <!-- 合并工作台：接口与文档共用一棵目录树（与客户端的单目录组织一致） -->
      <section-tree
        ref="treeRef"
        :project-id="projectId"
        :type="1"
        section="all"
        collapsible
        @collapse="setCollapsed(true)"
      />
    </aside>
    <div
      v-if="!trash && !sidebarCollapsed"
      class="split-resizer"
      :class="{ 'is-active': resizing }"
      role="separator"
      aria-orientation="vertical"
      :aria-label="t('tree.resizeSidebar')"
      :title="t('tree.resizeSidebar')"
      @mousedown.prevent="startResize($event, splitEl)"
      @dblclick="resetWidth"
    />
    <div v-else-if="!trash" class="split-tree split-tree--collapsed">
      <button
        class="tree-rail"
        :title="t('tree.expandSidebar')"
        :aria-label="t('tree.expandSidebar')"
        @click="setCollapsed(false)"
      >
        <n-icon :component="ChevronForwardOutline" />
      </button>
    </div>
    <div class="split-main">
      <!-- B19：当前分组过滤（点左侧分组标题设置；清除后显示全部文档） -->
      <div v-if="!trash && groupId > 0" class="doc-filter" data-testid="docs.groupFilter">
        <span class="lbl">{{ t('doc.groupFilter', { name: groupTitle || t('tree.ungrouped') }) }}</span>
        <n-button size="tiny" quaternary data-testid="docs.groupClear" @click="clearGroupFilter">
          {{ t('doc.clearFilter') }}
        </n-button>
      </div>
      <!-- 回收站 -->
      <n-card v-if="trash" :bordered="true" class="pane-card table-card" content-style="padding: 0">
        <!-- 批量操作条：勾选后一键还原（服务端会一并恢复所属分组） -->
        <div class="trash-bar">
          <div class="trash-kind">
            <n-button size="tiny" :type="trashKind === 'doc' ? 'primary' : 'default'" @click="switchTrashKind('doc')">
              {{ t('tree.doc') }}
            </n-button>
            <n-button size="tiny" :type="trashKind === 'api' ? 'primary' : 'default'" @click="switchTrashKind('api')">
              {{ t('tree.api') }}
            </n-button>
          </div>
          <div class="trash-search">
            <n-input
              v-model:value="keyword"
              size="small"
              :placeholder="trashKind === 'api' ? t('api.searchTrashPlaceholder') : t('doc.searchTrashPlaceholder')"
              clearable
              class="search"
              data-testid="trash.search"
              @keyup.enter="reload(1)"
              @clear="reload(1)"
            >
              <template #prefix><n-icon :component="SearchOutline" /></template>
            </n-input>
            <n-button size="small" @click="reload(1)">{{ t('common.search') }}</n-button>
          </div>
          <n-checkbox :checked="allChecked" :indeterminate="someChecked" @update:checked="toggleAll">{{ t('common.selectAllPage') }}</n-checkbox>
          <span class="meta">{{ t('common.selected', { n: selected.length, total: rows.length }) }}</span>
          <div class="row-actions">
            <n-button size="small" type="primary" :disabled="!selected.length" :loading="acting" @click="restoreSelected">
              {{ t('common.batchRestore') }}
            </n-button>
            <n-button v-if="canDelete" size="small" type="error" :disabled="!selected.length" @click="purgeSelected">
              {{ t('common.purge') }}
            </n-button>
          </div>
        </div>
        <n-spin :show="loading">
          <n-empty v-if="!rows.length && !loading" class="empty-block" :description="t('common.trashEmpty')" />
          <div v-else class="table-scroll trash-table">
            <n-table :single-line="false" size="medium" class="wide">
              <thead>
                <tr>
                  <th class="col-check" />
                  <th style="width: 40%">{{ t('doc.titleField') }}</th>
                  <th style="width: 168px">{{ t('doc.updatedAt') }}</th>
                  <th class="col-ops" style="width: 120px">{{ t('api.actions') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="d in rows" :key="d.id">
                  <td class="col-check">
                    <n-checkbox :checked="selected.includes(d.id)" @update:checked="(v: boolean) => toggleOne(d.id, v)" />
                  </td>
                  <td>{{ d.title }}</td>
                  <td class="muted nowrap">{{ fmtTime(d.update_time) }}</td>
                  <td class="col-ops">
                    <div class="row-actions">
                      <n-button text type="primary" size="small" @click="restoreOne(d)">{{ t('api.restore') }}</n-button>
                      <n-button v-if="canDelete" text type="error" size="small" @click="purgeOne(d)">{{ t('common.delete') }}</n-button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </n-table>
          </div>
        </n-spin>
        <table-pager
          :total="total"
          :page-num="pageNum"
          :page-size="pageSize"
          :page-sizes="PAGE_SIZES"
          @update:page-num="reload"
          @update:page-size="onPageSize"
        />
      </n-card>

      <!-- 接口详情（查看/编辑） -->
      <api-detail-view
        v-else-if="apiId"
        :key="`api-${apiId}`"
        :api-id="apiId"
        @changed="treeRef?.reload()"
      />

      <!-- 文档详情（查看/编辑） -->
      <doc-detail-view
        v-else-if="docId"
        :key="docId"
        :doc-id="docId"
        class="pane"
        embedded
        @close="closeDetail"
        @changed="treeRef?.reload()"
      />

      <!-- 空态占位：提示创建文档 -->
      <empty-hint
        v-else
        :icon="DocumentTextOutline"
        :title="t('doc.emptyHint')"
        :tips="[
          { label: t('doc.hintView'), value: t('doc.hintViewV') },
          { label: t('doc.hintCreate'), value: t('doc.hintCreateV') },
        ]"
      >
        <n-button v-if="canCreate" type="primary" @click="showCreate = true">{{ t('doc.create') }}</n-button>
        <n-button v-if="canCreate" @click="openCreateApi">{{ t('api.createTitle') }}</n-button>
      </empty-hint>
    </div>

    <n-modal v-model:show="showCreate" preset="card" :title="t('doc.create')" style="width: 420px">
      <n-form label-placement="left" label-width="56">
        <n-form-item :label="t('doc.titleField')">
          <n-input v-model:value="form.title" :placeholder="t('doc.titlePlaceholder')" @keyup.enter="submit" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div class="foot">
          <n-button size="small" @click="showCreate = false">{{ t('common.cancel') }}</n-button>
          <n-button type="primary" size="small" @click="submit">{{ t('doc.createAndEdit') }}</n-button>
        </div>
      </template>
    </n-modal>

    <!-- 新建接口：合并后接口的创建入口（原来在独立的「API接口」页） -->
    <n-modal v-model:show="showCreateApi" preset="card" :title="t('api.createTitle')" style="width: 460px">
      <n-form label-placement="left" label-width="72">
        <n-form-item :label="t('api.name')">
          <n-input v-model:value="apiForm.name" :placeholder="t('api.namePlaceholder')" @keyup.enter="submitApi" />
        </n-form-item>
        <n-form-item :label="t('api.method')">
          <n-select v-model:value="apiForm.method" :options="METHODS.map((m) => ({ label: m, value: m }))" />
        </n-form-item>
        <n-form-item label="URL">
          <n-input v-model:value="apiForm.url" placeholder="/api/user" @keyup.enter="submitApi" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div class="foot">
          <n-button size="small" @click="showCreateApi = false">{{ t('common.cancel') }}</n-button>
          <n-button type="primary" size="small" @click="submitApi">{{ t('common.create') }}</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>

<style scoped>
.wide {
  min-width: 560px;
}

.search {
  width: 220px;
}

/* 回收站搜索：页内工具条（文档/接口切换之后、全选之前） */
.trash-search {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

@media (max-width: 900px) {
  .trash-bar {
    flex-wrap: wrap;
    gap: 8px;
  }

  .trash-bar .row-actions {
    margin-left: 0;
  }
}

.foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

/* 文档详情：宽屏铺满，左右各留 32px（与接口详情的 .req-body 一致）。 */
.split-main :deep(.pane) {
  padding: 16px 32px;
}

/* 回收站类型切换（文档 / 接口） */
.trash-kind {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-right: 4px;
}

/* B19：分组过滤条 */
.doc-filter {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border-bottom: 1px solid var(--app-border);
  font-size: 12px;
  color: var(--app-muted);
}

.doc-filter .lbl {
  color: var(--app-text);
}
</style>
