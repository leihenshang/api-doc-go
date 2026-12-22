<script setup lang="ts">
// 同步活动：项目最近的同步/变更流水（谁、哪台设备、什么时候、改了哪个条目）。
import { listSyncActivity } from '@/api/misc'
import { ErrCode } from '@/types/api'
import type { SyncActivityItem } from '@/types/entities'
import { fmtTime } from '@/utils/format'
import { NButton, NCard, NEmpty, NSpin, NTag, useMessage } from 'naive-ui'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

const route = useRoute()
const message = useMessage()
const rows = ref<SyncActivityItem[]>([])
const loading = ref(false)
const projectId = computed(() => Number(route.params.projectId) || 0)

async function load(): Promise<void> {
  if (!projectId.value) return
  loading.value = true
  try {
    const res = await listSyncActivity({ project_id: projectId.value, limit: 100 })
    if (res.code !== ErrCode.Success) {
      message.error(res.msg || '加载同步活动失败')
      return
    }
    rows.value = res.data ?? []
  } catch {
    message.error('加载同步活动失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(projectId, load)
</script>

<template>
  <div class="page">
    <div class="page-hd">
      <div>
        <h1 class="page-title">同步活动</h1>
        <p class="page-sub">最近 100 条同步与变更记录（按时间倒序）</p>
      </div>
      <div class="row-actions">
        <n-button size="small" :loading="loading" @click="load">刷新</n-button>
      </div>
    </div>

    <n-card :bordered="true" class="table-card" content-style="padding: 0">
      <n-spin :show="loading">
        <n-empty v-if="!rows.length && !loading" class="empty-block" description="暂无同步活动" />
        <div v-else class="table-scroll">
          <table class="activity-table">
            <thead>
              <tr>
                <th style="width: 170px">时间</th>
                <th style="width: 130px">操作者</th>
                <th style="width: 190px">设备</th>
                <th style="width: 120px">类型</th>
                <th>条目</th>
                <th style="width: 80px">操作</th>
                <th style="width: 80px">结果</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in rows" :key="r.id">
                <td class="muted">{{ fmtTime(r.create_time) }}</td>
                <td>{{ r.actor_name || `用户 ${r.actor_id}` }}</td>
                <td class="ellipsis" :title="r.device">{{ r.device || '—' }}</td>
                <td><n-tag size="small" :bordered="false">{{ r.entity_type }}</n-tag></td>
                <td class="ellipsis" :title="r.entity_uid">{{ r.entity_uid }}</td>
                <td>
                  <n-tag size="small" :type="r.op === 'delete' ? 'warning' : 'info'" :bordered="false">
                    {{ r.op === 'delete' ? '删除' : '保存' }}
                  </n-tag>
                </td>
                <td>
                  <n-tag size="small" :type="r.result === 'ok' ? 'success' : 'error'" :bordered="false">
                    {{ r.result || 'ok' }}
                  </n-tag>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </n-spin>
    </n-card>
  </div>
</template>

<style scoped>
.table-scroll {
  overflow-x: auto;
}

.activity-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

.activity-table th,
.activity-table td {
  padding: 9px 12px;
  border-bottom: 1px solid var(--app-border);
  text-align: left;
  vertical-align: middle;
}

.activity-table th {
  color: var(--app-muted);
  font-weight: 500;
}

.activity-table .ellipsis {
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.muted {
  color: var(--app-muted);
}
</style>
