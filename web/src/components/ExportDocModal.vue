<script setup lang="ts">
// 导出文档弹窗（集合概览页）：树形菜单按目录选择导出范围（分组 / 接口 / 文档），可一键「全部导出」；
// 格式支持 Markdown 目录包（.zip，按分组层级分文件夹 + README 索引）、单文件 .md、单文件 .html。
// 数据每次打开时现取（全量分页拉取），不依赖页面表格分页。
import { listApis, listDocs, listGroups } from '@/api/content'
import MethodTag from '@/components/MethodTag.vue'
import { useProjectStore } from '@/stores/project'
import { ErrCode } from '@/types/api'
import type { ApiDoc, DocItem, Group } from '@/types/entities'
import { downloadBytes, downloadText, projectToHtml, projectToMarkdown, safeName } from '@/utils/export-doc'
import { projectMarkdownZipEntries } from '@/utils/export-markdown-zip'
import { buildZip } from '@/utils/zip'
import { DownloadOutline } from '@vicons/ionicons5'
import type { TreeOption } from 'naive-ui'
import {
    NButton, NIcon, NModal, NRadio, NRadioGroup, NSpin, NTree, useMessage,
} from 'naive-ui'
import { computed, h, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{ show: boolean; projectId: number }>()
const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const message = useMessage()
const project = useProjectStore()
const { t } = useI18n()

const open = computed({
    get: () => props.show,
    set: (v: boolean) => emit('update:show', v),
})

const loading = ref(false)
const exporting = ref(false)
const groups = ref<Group[]>([])
const apis = ref<ApiDoc[]>([])
const docs = ref<DocItem[]>([])
/** 勾选键：分组 g-<id>、接口 a-<id>、文档 d-<id>、未分组 u。 */
const checkedKeys = ref<(string | number)[]>([])
/** 导出格式：zip = Markdown 目录包；md / html = 单文件。 */
const format = ref<'zip' | 'md' | 'html'>('zip')

const leafKey = (kind: 'a' | 'd', id: number): string => `${kind}-${id}`
const groupKey = (id: number): string => (id === 0 ? 'u' : `g-${id}`)

/** 全部叶子的键（「全部导出」/ 默认全选 / 清空）。 */
const allLeafKeys = computed<(string | number)[]>(() => [
    ...apis.value.map((a) => leafKey('a', a.id)),
    ...docs.value.map((d) => leafKey('d', d.id)),
])

/** 按分组把接口与文档挂到树上（含未分组虚拟节点）；空分组也保留（便于按目录取舍）。 */
const treeData = computed<TreeOption[]>(() => {
    const gidSet = new Set(groups.value.map((g) => g.id))
    const byParent = new Map<number, Group[]>()
    for (const g of groups.value) {
        const pid = g.p_id && gidSet.has(g.p_id) ? g.p_id : 0
        const list = byParent.get(pid) ?? []
        list.push(g)
        byParent.set(pid, list)
    }
    const apiByGroup = new Map<number, ApiDoc[]>()
    for (const a of apis.value) {
        const gid = gidSet.has(a.group_id) ? a.group_id : 0
        const list = apiByGroup.get(gid) ?? []
        list.push(a)
        apiByGroup.set(gid, list)
    }
    const docByGroup = new Map<number, DocItem[]>()
    for (const d of docs.value) {
        const gid = gidSet.has(d.group_id) ? d.group_id : 0
        const list = docByGroup.get(gid) ?? []
        list.push(d)
        docByGroup.set(gid, list)
    }

    const apiNode = (a: ApiDoc): TreeOption => ({
        key: leafKey('a', a.id),
        label: `${a.http_method_type} ${a.api_name || t('tree.unnamedApi')}`,
        method: a.http_method_type,
        kind: 'api',
        title: a.api_name || t('tree.unnamedApi'),
    })
    const docNode = (d: DocItem): TreeOption => ({
        key: leafKey('d', d.id),
        label: d.title || t('tree.unnamedDoc'),
        kind: 'doc',
        title: d.title || t('tree.unnamedDoc'),
        icon: d.icon,
    })
    const build = (pid: number, depth: number): TreeOption[] => {
        if (depth > 12) return []
        const out: TreeOption[] = []
        for (const g of byParent.get(pid) ?? []) {
            const children: TreeOption[] = [
                ...(apiByGroup.get(g.id) ?? []).map(apiNode),
                ...(docByGroup.get(g.id) ?? []).map(docNode),
                ...build(g.id, depth + 1),
            ]
            out.push({
                key: groupKey(g.id),
                label: g.title || t('tree.ungrouped'),
                kind: 'group',
                children: children.length ? children : undefined,
            })
        }
        return out
    }

    const roots = build(0, 0)
    // 未分组（group_id=0 或所属分组已不存在）：并入根层虚拟节点，与左侧树口径一致。
    const looseApis = apiByGroup.get(0) ?? []
    const looseDocs = docByGroup.get(0) ?? []
    if (looseApis.length || looseDocs.length) {
        roots.push({
            key: 'u',
            label: t('tree.ungrouped'),
            kind: 'group',
            children: [...looseApis.map(apiNode), ...looseDocs.map(docNode)],
        })
    }
    return roots
})

/** 渲染树节点：接口带方法标签，文档带图标，分组只显示名称。 */
function renderLabel({ option }: { option: TreeOption }): ReturnType<typeof h> {
    if (option.kind === 'api') {
        return h('span', { class: 'ex-node' }, [
            h(MethodTag, { method: (option.method as string) || 'GET', class: 'ex-method' }),
            h('span', { class: 'ex-name' }, option.title as string),
        ])
    }
    if (option.kind === 'doc') {
        const icon = (option.icon as string) || ''
        return h('span', { class: 'ex-node' }, [
            h('span', { class: 'ex-doc-icon' }, icon && !/^https?:|^\/uploads/.test(icon) ? icon : '📄'),
            h('span', { class: 'ex-name' }, option.title as string),
        ])
    }
    return h('span', { class: 'ex-group' }, (option.label as string) || '')
}

/** 已选的叶子（键 → 实体）；树勾选父级会级联到子级，统一按叶子键判定。 */
const selected = computed(() => {
    const keys = new Set(checkedKeys.value.map(String))
    return {
        apis: apis.value.filter((a) => keys.has(leafKey('a', a.id))),
        docs: docs.value.filter((d) => keys.has(leafKey('d', d.id))),
    }
})

const canExport = computed(() => selected.value.apis.length > 0 || selected.value.docs.length > 0)

function selectAll(): void {
    checkedKeys.value = [...allLeafKeys.value]
}
function clearAll(): void {
    checkedKeys.value = []
}

/** 全量分页拉取（逐页到 total 为止；单页 200 与后端上限一致）。 */
async function fetchAll<T extends { id: number }>(
    fetch: (page: number) => Promise<{ code: number; data?: { items: T[]; total: number } }>,
): Promise<T[]> {
    const out: T[] = []
    for (let page = 1; page <= 50; page++) {
        const res = await fetch(page)
        if (res.code !== ErrCode.Success || !res.data) break
        out.push(...res.data.items)
        if (out.length >= res.data.total) break
    }
    return out
}

async function load(): Promise<void> {
    loading.value = true
    try {
        const [g, a, d] = await Promise.all([
            listGroups(props.projectId, -1),
            fetchAll((page) => listApis({ project_id: props.projectId, page_num: page, page_size: 200 })),
            fetchAll((page) => listDocs({ project_id: props.projectId, page_num: page, page_size: 200 })),
        ])
        groups.value = g.code === ErrCode.Success && g.data ? g.data : []
        apis.value = a
        docs.value = d
        // 默认全选：打开即可直接导出全部，也可在树上取消不需要的目录/条目。
        selectAll()
    } finally {
        loading.value = false
    }
}

watch(
    () => props.show,
    (v) => {
        if (v) void load()
    },
)

/** 导出入口：all=true 忽略勾选导出全部；否则用当前勾选。 */
async function submit(all: boolean): Promise<void> {
    const pickedApis = all ? apis.value : selected.value.apis
    const pickedDocs = all ? docs.value : selected.value.docs
    if (!pickedApis.length && !pickedDocs.length) {
        message.warning(t('exportDoc.emptySelection'))
        return
    }
    exporting.value = true
    try {
        const info = project.current ?? { title: project.title || `project-${props.projectId}`, description: '', version: '', type: '' }
        const base = safeName(project.title || `project-${props.projectId}`, `project-${props.projectId}`)
        if (format.value === 'zip') {
            const { entries } = projectMarkdownZipEntries({
                project: info,
                groups: groups.value,
                apis: pickedApis,
                docs: pickedDocs,
            })
            downloadBytes(`${base}-markdown.zip`, buildZip(entries), 'application/zip')
            message.success(t('exportDoc.doneZip', { n: entries.length }))
        } else if (format.value === 'md') {
            downloadText(`${base}.md`, projectToMarkdown(info, groups.value, pickedApis, pickedDocs), 'text/markdown')
            message.success(t('exportDoc.doneMd', { apis: pickedApis.length, docs: pickedDocs.length }))
        } else {
            downloadText(`${base}.html`, projectToHtml(info, groups.value, pickedApis, pickedDocs), 'text/html')
            message.success(t('exportDoc.doneHtml', { apis: pickedApis.length, docs: pickedDocs.length }))
        }
        open.value = false
    } finally {
        exporting.value = false
    }
}
</script>

<template>
  <n-modal
    v-model:show="open"
    preset="card"
    :title="t('exportDoc.title')"
    class="ex-modal"
    style="width: 680px; max-width: calc(100vw - 24px)"
  >
    <div class="ex-row ex-format">
      <span class="ex-label">{{ t('exportDoc.format') }}</span>
      <n-radio-group v-model:value="format">
        <n-radio value="zip">{{ t('exportDoc.formatZip') }}</n-radio>
        <n-radio value="md">{{ t('exportDoc.formatMd') }}</n-radio>
        <n-radio value="html">{{ t('exportDoc.formatHtml') }}</n-radio>
      </n-radio-group>
    </div>

    <div class="ex-row ex-tools">
      <span class="ex-label">{{ t('exportDoc.scope') }}</span>
      <div class="ex-tool-actions">
        <n-button size="tiny" @click="selectAll">{{ t('exportDoc.selectAll') }}</n-button>
        <n-button size="tiny" @click="clearAll">{{ t('exportDoc.clearAll') }}</n-button>
      </div>
      <span class="ex-count meta">
        {{ t('exportDoc.picked', { apis: selected.apis.length, docs: selected.docs.length }) }}
      </span>
    </div>

    <div class="ex-tree-wrap">
      <n-spin :show="loading">
        <n-tree
          v-if="treeData.length"
          v-model:checked-keys="checkedKeys"
          block-node
          cascade
          checkable
          check-on-click
          default-expand-all
          :selectable="false"
          :data="treeData"
          :render-label="renderLabel"
          class="ex-tree"
        />
        <p v-else-if="!loading" class="ex-empty">{{ t('exportDoc.empty') }}</p>
      </n-spin>
    </div>

    <template #footer>
      <div class="ex-foot">
        <n-button size="small" @click="open = false">{{ t('common.cancel') }}</n-button>
        <n-button size="small" :disabled="!apis.length && !docs.length" :loading="exporting" @click="submit(true)">
          <template #icon><n-icon :component="DownloadOutline" /></template>
          {{ t('exportDoc.exportAll') }}
        </n-button>
        <n-button size="small" type="primary" :disabled="!canExport" :loading="exporting" @click="submit(false)">
          {{ t('exportDoc.exportSelected') }}
        </n-button>
      </div>
    </template>
  </n-modal>
</template>

<style scoped>
.ex-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.ex-label {
  flex: 0 0 auto;
  color: var(--app-text-2, #5c6670);
  font-size: 12.5px;
  font-weight: 500;
}

.ex-format {
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.ex-tools {
  padding: 8px 10px;
  border-radius: 4px;
  background: var(--app-panel-sub, #fafbfc);
}

.ex-tool-actions {
  display: inline-flex;
  gap: 6px;
}

.ex-count {
  margin-left: auto;
  white-space: nowrap;
}

.ex-tree-wrap {
  margin-top: 8px;
  max-height: 46vh;
  overflow: auto;
  border: 1px solid var(--app-border, #ebedf0);
  border-radius: 4px;
  padding: 6px 4px;
}

.ex-tree {
  font-size: 13px;
}

.ex-empty {
  margin: 0;
  padding: 40px 0;
  color: var(--app-muted, #7d8590);
  font-size: 13px;
  text-align: center;
}

.ex-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>

<style>
/* 树节点内部由 renderLabel 用 h() 渲染，scoped 样式到不了这些子节点。 */
.ex-node {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.ex-method {
  flex: 0 0 auto;
  height: 18px;
  min-width: 38px;
  font-size: 10px;
  padding: 0 5px;
}

.ex-doc-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  flex: 0 0 auto;
  font-size: 13px;
}

.ex-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ex-group {
  font-size: 13px;
  font-weight: 500;
}
</style>
