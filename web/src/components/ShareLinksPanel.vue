<script setup lang="ts">
// 分享链接面板：为项目生成**免登录只读**入口（可设有效期、可随时失效）。
// 访问地址为前端路由 `/share/<token>`，打开即进入只读文档站视图；可单独开启「允许访客导出 Markdown」。
import { createShareLink, deleteShareLink, listShareLinks, updateShareLink } from '@/api/share'
import { useProjectStore } from '@/stores/project'
import { ErrCode } from '@/types/api'
import type { ShareLink } from '@/types/entities'
import { fmtTime } from '@/utils/format'
import { CopyOutline, EyeOffOutline, EyeOutline } from '@vicons/ionicons5'
import {
    NButton, NCard, NForm, NFormItem, NIcon, NInput, NInputNumber, NModal, NSpin, NSwitch, NTable,
    useDialog, useMessage,
} from 'naive-ui'
import { computed, onMounted, reactive, ref } from 'vue'

const props = defineProps<{ projectId: number }>()

const message = useMessage()
const dialog = useDialog()
const project = useProjectStore()

const rows = ref<ShareLink[]>([])
const loading = ref(false)
const show = ref(false)
const saving = ref(false)
const form = reactive({ remark: '', expireDays: 7, allowExport: false })

/** 明文链接会话缓存（id → 完整 URL）：点眼睛按需拉取，行内复制/查看共用；不落 localStorage。 */
const plainCache = ref<Record<number, string>>({})
const revealingId = ref(0)

const canManage = computed(() => project.can(4))

async function load(): Promise<void> {
    loading.value = true
    try {
        const res = await listShareLinks(props.projectId)
        rows.value = res.code === ErrCode.Success && res.data ? res.data : []
    } finally {
        loading.value = false
    }
}

/** 分享链接的完整地址。 */
function shareURL(link: ShareLink): string {
    return `${location.origin}/share/${link.token}`
}

function expired(link: ShareLink): boolean {
    return Boolean(link.expire_time && new Date(link.expire_time).getTime() < Date.now())
}

/** 有效期文案：永久 / 具体时间（已过期标红提示）。 */
function expireText(link: ShareLink): string {
    if (!link.expire_time) return '永久有效'
    return `${fmtTime(link.expire_time)}${expired(link) ? '（已过期）' : ''}`
}

/** 已缓存明文时直接用，否则为掩码展示（列表令牌默认脱敏，如 e2e0e0****）。 */
function plainOf(link: ShareLink): string {
    return plainCache.value[link.id] ?? ''
}

/** 列表单元格展示的链接：已点开眼睛则显示完整 URL，否则显示掩码。 */
function shownURL(link: ShareLink): string {
    return plainOf(link) || shareURL(link)
}

/** 复制用的完整地址：列表里的令牌是掩码（如 e2e0e0****），必须向服务端要一次原文。 */
async function fullShareURL(link: ShareLink): Promise<string> {
    if (plainOf(link)) return plainOf(link)
    if (!link.token.includes('*')) return shareURL(link)
    const res = await listShareLinks(props.projectId, true)
    const hit = res.code === ErrCode.Success && res.data ? res.data.find((x) => x.id === link.id) : undefined
    return hit ? `${location.origin}/share/${hit.token}` : ''
}

/** 眼睛切换：缓存里有则隐藏，否则向服务端要一次明文原链接（供手动全选复制）。 */
async function toggleReveal(link: ShareLink): Promise<void> {
    if (revealingId.value) return
    if (plainOf(link)) {
        const next = { ...plainCache.value }
        delete next[link.id]
        plainCache.value = next
        return
    }
    revealingId.value = link.id
    try {
        const url = await fullShareURL(link)
        if (url) plainCache.value = { ...plainCache.value, [link.id]: url }
        else message.error('获取分享链接失败，请刷新后重试')
    } catch {
        message.error('获取分享链接失败，请刷新后重试')
    } finally {
        revealingId.value = 0
    }
}

async function copy(link: ShareLink): Promise<void> {
    const url = await fullShareURL(link)
    if (!url) {
        message.error('获取分享链接失败，请刷新后重试')
        return
    }
    try {
        await navigator.clipboard.writeText(url)
        message.success('分享链接已复制')
    } catch {
        message.warning(url)
    }
}

/** 切换某条分享链接的「允许导出」开关（列表内联）。 */
async function toggleExport(link: ShareLink, value: boolean): Promise<void> {
    const want = value ? 1 : 0
    const prev = link.allow_export
    link.allow_export = want
    try {
        const res = await updateShareLink({ id: link.id, allow_export: want })
        if (res.code !== ErrCode.Success) {
            link.allow_export = prev
            message.error(res.msg || '操作失败')
            return
        }
        message.success(want === 1 ? '已允许导出 Markdown' : '已禁止导出 Markdown')
    } catch {
        link.allow_export = prev
        message.error('操作失败')
    }
}

async function submit(): Promise<void> {
    saving.value = true
    try {
        const res = await createShareLink({
            project_id: props.projectId,
            remark: form.remark.trim(),
            expire_days: form.expireDays,
            allow_export: form.allowExport ? 1 : 0,
        })
        if (res.code !== ErrCode.Success || !res.data) {
            message.error(res.msg || '生成失败')
            return
        }
        message.success('分享链接已生成')
        show.value = false
        Object.assign(form, { remark: '', expireDays: 7, allowExport: false })
        await load()
        await copy(res.data)
    } finally {
        saving.value = false
    }
}

function remove(link: ShareLink): void {
    dialog.warning({
        title: '失效分享链接',
        content: '失效后该链接立即无法访问（已发出的链接会提示「分享链接不存在或已失效」），确认？',
        positiveText: '失效',
        negativeText: '取消',
        onPositiveClick: async () => {
            const res = await deleteShareLink(link.id)
            if (res.code !== ErrCode.Success) {
                message.error(res.msg || '操作失败')
                return false
            }
            message.success('已失效')
            await load()
        },
    })
}

onMounted(load)
</script>

<template>
    <n-card :bordered="true" title="分享链接（只读）">
        <template #header-extra>
            <n-button v-if="canManage" size="small" @click="show = true">生成分享链接</n-button>
        </template>
        <p class="meta share-tip">
            拿到链接的人<b>无需登录</b>即可查看本项目的接口与文档（只读）；令牌可随时失效，也可设置有效期。
            默认<b>禁止导出</b>，可在下方列表随时切换「导出 Markdown」开关。
        </p>
        <n-spin :show="loading">
            <div v-if="!rows.length && !loading" class="share-empty">
                <span class="meta">尚未生成分享链接</span>
                <n-button v-if="canManage" text type="primary" size="small" data-testid="share.emptyCreate"
                    @click="show = true">生成一条</n-button>
            </div>
            <n-table v-else :single-line="false" size="small">
                <thead>
                    <tr>
                        <th style="width: 22%">备注</th>
                        <th>链接</th>
                        <th style="width: 150px">有效期</th>
                        <th class="col-center" style="width: 90px">导出 Markdown</th>
                        <th style="width: 150px">创建时间</th>
                        <th class="col-center" style="width: 120px">操作</th>
                    </tr>
                </thead>
                <tbody>
                    <tr v-for="s in rows" :key="s.id">
                        <td>{{ s.remark || '—' }}</td>
                        <td class="link-cell">
                            <span class="link-text row-mono" :title="shownURL(s)">{{ shownURL(s) }}</span>
                            <n-button
                                v-if="canManage"
                                text
                                size="small"
                                class="icon-btn"
                                :loading="revealingId === s.id"
                                :aria-label="plainOf(s) ? '隐藏链接' : '显示链接'"
                                :title="plainOf(s) ? '隐藏链接' : '显示完整链接'"
                                @click="toggleReveal(s)"
                            >
                                <n-icon :component="plainOf(s) ? EyeOffOutline : EyeOutline" :size="15" />
                            </n-button>
                            <n-button
                                v-if="canManage"
                                text
                                size="small"
                                class="icon-btn"
                                data-testid="share.copy"
                                aria-label="复制链接"
                                title="复制链接"
                                @click="copy(s)"
                            >
                                <n-icon :component="CopyOutline" :size="15" />
                            </n-button>
                        </td>
                        <td :class="expired(s) ? 'err' : 'muted'">{{ expireText(s) }}</td>
                        <td class="col-center">
                            <n-switch
                                :value="s.allow_export === 1"
                                size="small"
                                :disabled="!canManage"
                                :aria-label="`导出 Markdown：${s.allow_export === 1 ? '允许' : '禁止'}`"
                                @update:value="(v: boolean) => toggleExport(s, v)"
                            />
                        </td>
                        <td class="muted nowrap">{{ fmtTime(s.create_time) }}</td>
                        <td class="col-center">
                            <div class="row-actions">
                                <n-button v-if="canManage" text type="error" size="small" @click="remove(s)">失效</n-button>
                            </div>
                        </td>
                    </tr>
                </tbody>
            </n-table>
        </n-spin>

        <n-modal v-model:show="show" preset="card" title="生成分享链接" style="width: 440px">
            <n-form label-placement="left" label-width="82">
                <n-form-item label="备注">
                    <n-input v-model:value="form.remark" placeholder="如：给前端同学联调" />
                </n-form-item>
                <n-form-item label="有效期">
                    <n-input-number v-model:value="form.expireDays" :min="0" :max="3650" />
                    <span class="meta expire-tip">天（0 = 永久有效）</span>
                </n-form-item>
                <n-form-item label="允许导出">
                    <n-switch v-model:value="form.allowExport" />
                    <span class="meta expire-tip">开启后访客可在只读页导出 Markdown（.md / .zip）</span>
                </n-form-item>
            </n-form>
            <template #footer>
                <div class="foot">
                    <n-button size="small" @click="show = false">取消</n-button>
                    <n-button type="primary" size="small" :loading="saving" @click="submit">生成</n-button>
                </div>
            </template>
        </n-modal>
    </n-card>
</template>

<style scoped>
/* 链接列：地址文本 + 行内图标按钮（眼睛显隐 / 复制）。
   长 URL 折行而不是省略（break-all 让无空格的 / ? & 处也能断行），图标按钮跟在文本后面。 */
.link-cell {
    max-width: 460px;
    white-space: normal;
}

.link-text {
    display: inline;
    overflow-wrap: anywhere;
    word-break: break-all;
    vertical-align: middle;
}

.icon-btn {
    margin-left: 4px;
    padding: 0;
    vertical-align: middle;
}

/* 开关与操作列在表格中居中（表头与单元格一致） */
.col-center {
    text-align: center;
}

.col-center .row-actions {
    justify-content: center;
}

/* 空态压成一行：n-empty 自带大段留白，这里只有一个可选项，不值得占 150px（UI-06）。 */
.share-empty {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 14px 0;
    border: 1px dashed var(--app-border);
    border-radius: 4px;
}

.share-tip {
    margin: 0 0 12px;
}

.expire-tip {
    margin-left: 8px;
}

.err {
    color: #d03050;
}


.foot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
}
</style>
