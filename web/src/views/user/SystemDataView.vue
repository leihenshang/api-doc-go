<script setup lang="ts">
// 系统数据（根管理员）：导出/导入全量业务数据的 JSON 逻辑包。
// 用于备份与 SQLite ↔ PostgreSQL 迁移；仅超管可用（路由守卫 + 后端 ensureSuperuser 双重拦截）。
import { exportSystemData, importSystemData, type SystemDataImportResult } from '@/api/auth'
import { ErrCode } from '@/types/api'
import {
    CloudDownloadOutline, CloudUploadOutline, InformationCircleOutline,
} from '@vicons/ionicons5'
import {
    NAlert, NButton, NCard, NCheckbox, NIcon, NInput, NModal, NSpin, useMessage,
} from 'naive-ui'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const message = useMessage()
const { t } = useI18n()

// ---- 导出 ----
const exporting = ref(false)
const encryptExport = ref(false)
const exportedEncrypted = ref(false)

async function doExport(): Promise<void> {
    exporting.value = true
    try {
        const res = await exportSystemData(encryptExport.value)
        const now = new Date()
        const pad = (n: number) => String(n).padStart(2, '0')
        const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`
        const name = `api-doc-go-system-${stamp}.zip${res.encrypted ? '.enc' : ''}`
        const buf = new ArrayBuffer(res.bytes.byteLength)
        new Uint8Array(buf).set(res.bytes)
        const url = URL.createObjectURL(new Blob([buf], { type: res.encrypted ? 'application/octet-stream' : 'application/zip' }))
        const a = document.createElement('a')
        a.href = url
        a.download = name
        a.click()
        URL.revokeObjectURL(url)
        exportedEncrypted.value = res.encrypted
        message.success(t('systemData.exportDone'))
    } catch (e) {
        message.error((e as Error)?.message || t('common.opFailed'))
    } finally {
        exporting.value = false
    }
}

// ---- 导入 ----
const showImport = ref(false)
const importing = ref(false)
const replaceMode = ref(false)
const keyInput = ref('')
const pickedFile = ref<File | null>(null)
const result = ref<SystemDataImportResult | null>(null)
const showResult = ref(false)

const canImport = computed(() => pickedFile.value !== null && !importing.value)

function onPick(e: Event): void {
    const input = e.target as HTMLInputElement
    pickedFile.value = input.files && input.files[0] ? input.files[0] : null
}

async function doImport(): Promise<void> {
    if (!pickedFile.value) {
        message.warning(t('systemData.selectFile'))
        return
    }
    importing.value = true
    try {
        const res = await importSystemData(pickedFile.value, {
            mode: replaceMode.value ? 'replace' : '',
            key: keyInput.value.trim() || undefined,
        })
        if (res.code !== ErrCode.Success) {
            message.error(res.msg || t('common.opFailed'))
            return
        }
        result.value = res.data
        showImport.value = false
        showResult.value = true
        message.success(t('systemData.importDone'))
    } catch (e) {
        message.error((e as Error)?.message || t('common.opFailed'))
    } finally {
        importing.value = false
    }
}

function resetImport(): void {
    pickedFile.value = null
    keyInput.value = ''
    replaceMode.value = false
}
</script>

<template>
  <div class="page">
    <div class="page-hd">
      <div>
        <h1 class="page-title">{{ t('systemData.title') }}</h1>
        <p class="page-sub">{{ t('systemData.sub') }}</p>
      </div>
    </div>

    <n-alert type="info" :bordered="true" class="tips">
      <template #icon><n-icon :component="InformationCircleOutline" /></template>
      {{ t('systemData.exportDesc') }}
    </n-alert>

    <n-spin :show="exporting">
      <div class="cards">
        <!-- 导出 -->
        <n-card :bordered="true" size="small" :title="t('systemData.exportTitle')">
          <p class="meta">{{ t('systemData.exportDesc') }}</p>
          <label class="chk">
            <n-checkbox v-model:checked="encryptExport" :disabled="exportedEncrypted" />
            <span>{{ t('systemData.exportEncrypt') }}</span>
          </label>
          <p v-if="exportedEncrypted" class="meta">
            {{ t('systemData.exportDone') }} · {{ t('systemData.exportEncrypt') }}
          </p>
          <template #footer>
            <n-button type="primary" :loading="exporting" :disabled="exporting" @click="doExport">
              <template #icon><n-icon :component="CloudDownloadOutline" /></template>
              {{ exporting ? t('systemData.exporting') : t('systemData.exportBtn') }}
            </n-button>
          </template>
        </n-card>

        <!-- 导入 -->
        <n-card :bordered="true" size="small" :title="t('systemData.importTitle')">
          <p class="meta">{{ t('systemData.importDesc') }}</p>
          <template #footer>
            <n-button type="primary" secondary @click="showImport = true">
              <template #icon><n-icon :component="CloudUploadOutline" /></template>
              {{ t('systemData.importBtn') }}
            </n-button>
          </template>
        </n-card>
      </div>
    </n-spin>

    <!-- 导入弹窗 -->
    <n-modal v-model:show="showImport" preset="card" :title="t('systemData.importTitle')" style="width: 560px">
      <div class="form">
        <div class="row">
          <input type="file" accept=".zip,.enc,.zip.enc,.json,.json.enc" class="file" @change="onPick" />
          <span class="file-name ellipsis" :title="pickedFile?.name">{{ pickedFile?.name || t('systemData.pickFile') }}</span>
        </div>
        <label class="chk">
          <n-checkbox v-model:checked="replaceMode" />
          <span class="warn">{{ t('systemData.importReplace') }}</span>
        </label>
        <n-input v-model:value="keyInput" size="small" :placeholder="t('systemData.importKeyPlaceholder')"
          :disabled="!replaceMode && !pickedFile" />
      </div>
      <p v-if="replaceMode" class="meta warn">{{ t('systemData.importDesc') }}</p>
      <template #footer>
        <div class="foot">
          <n-button size="small" @click="showImport = false; resetImport()">{{ t('common.cancel') }}</n-button>
          <n-button type="primary" size="small" :loading="importing" :disabled="!canImport" @click="doImport">
            {{ importing ? t('systemData.importing') : t('systemData.importBtn') }}
          </n-button>
        </div>
      </template>
    </n-modal>

    <!-- 导入结果 -->
    <n-modal v-model:show="showResult" preset="card" :title="t('systemData.importResultTitle')" style="width: 520px">
      <ul v-if="result" class="res-list">
        <li>
          <span>{{ t('systemData.importedTables') }}</span>
          <b class="ok">{{ result.imported_tables }}</b>
        </li>
        <li>
          <span>{{ t('systemData.importedRows') }}</span>
          <b class="ok">{{ result.imported_rows }}</b>
        </li>
        <li v-if="result.cleared_tables">
          <span>{{ t('systemData.clearedTables') }}</span>
          <b>{{ result.cleared_tables }}</b>
        </li>
        <li v-if="result.imported_files">
          <span>{{ t('systemData.importedFiles') }}</span>
          <b class="ok">{{ result.imported_files }}</b>
        </li>
        <li v-if="result.skipped_files?.length">
          <span>{{ t('systemData.skippedFiles') }}</span>
          <b class="warn">{{ result.skipped_files.join(', ') }}</b>
        </li>
        <li v-if="result.skipped_tables?.length">
          <span>{{ t('systemData.skippedTables') }}</span>
          <b>{{ result.skipped_tables.join(', ') }}</b>
        </li>
        <li v-if="result.skipped_columns?.length">
          <span>{{ t('systemData.skippedColumns') }}</span>
          <b>{{ result.skipped_columns.join(', ') }}</b>
        </li>
        <li v-if="result.warnings?.length">
          <span>{{ t('systemData.warnings') }}</span>
          <b class="warn">{{ result.warnings.join('; ') }}</b>
        </li>
      </ul>
      <template #footer>
        <div class="foot">
          <n-button type="primary" size="small" @click="showResult = false">{{ t('common.confirm') }}</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>

<style scoped>
.tips {
    margin-bottom: 16px;
}
.cards {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
    gap: 16px;
}
.meta {
    margin: 0 0 12px;
    font-size: 12px;
    color: #666;
    line-height: 1.6;
}
.meta.warn {
    color: #d0362d;
}
.chk {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    margin: 8px 0;
    font-size: 13px;
}
.chk .warn {
    color: #d0362d;
}
.form {
    display: flex;
    flex-direction: column;
    gap: 12px;
}
.row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
}
.file-name {
    font-size: 12px;
    color: #888;
    max-width: 360px;
}
.foot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
}
.res-list {
    margin: 0;
    padding: 0;
    list-style: none;
    display: flex;
    flex-direction: column;
    gap: 8px;
    font-size: 13px;
}
.res-list li {
    display: flex;
    justify-content: space-between;
    gap: 12px;
}
.res-list b.ok {
    color: #18a058;
}
.res-list b.warn {
    color: #d0362d;
    font-weight: normal;
    text-align: right;
    word-break: break-all;
}
</style>
