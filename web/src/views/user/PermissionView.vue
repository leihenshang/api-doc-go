<script setup lang="ts">
// 权限管理（根管理员）：按项目维护集合权限。
// 每个项目一张卡片：负责人 + 成员列表（可设负责人 / 改权限 / 移除）+ 添加成员。
// 仅超级管理员可见；普通管理员访问由路由守卫与后端 403 双重拦截。
import {
    adminPermissionOverview, adminSetUserProjectPerm,
} from '@/api/auth'
import { ErrCode } from '@/types/api'
import type { PermissionGrant, PermissionOverview, PermissionProject, PermissionUser } from '@/types/entities'
import {
    BriefcaseOutline, PersonAddOutline, RibbonOutline, SearchOutline, TrashOutline,
} from '@vicons/ionicons5'
import { NButton, NCard, NEmpty, NIcon, NInput, NSelect, NSpin, NTooltip, useDialog, useMessage } from 'naive-ui'
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const message = useMessage()
const dialog = useDialog()
const { t } = useI18n()

const loading = ref(false)
const overview = ref<PermissionOverview>({ users: [], projects: [], grants: [] })
const keyword = ref('')

/** 项目 id → 成员列表（按负责人优先、再按 id 排序）。 */
const membersByProject = computed(() => {
    const map = new Map<number, PermissionGrant[]>()
    for (const g of overview.value.grants) {
        const list = map.get(g.project_id) ?? []
        list.push(g)
        map.set(g.project_id, list)
    }
    for (const list of map.values()) {
        list.sort((a, b) => (b.is_leader - a.is_leader) || (a.user_id - b.user_id))
    }
    return map
})

const filteredProjects = computed(() => {
    const kw = keyword.value.trim().toLowerCase()
    if (!kw) return overview.value.projects
    return overview.value.projects.filter((p) => p.title.toLowerCase().includes(kw))
})

function membersOf(projectId: number): PermissionGrant[] {
    return membersByProject.value.get(projectId) ?? []
}

/** 添加成员表单：每个项目独立保存选中的用户与权限。 */
const addPick = reactive<Record<number, { userId: number | null; perm: number }>>({})

function pickOf(projectId: number): { userId: number | null; perm: number } {
    if (!addPick[projectId]) addPick[projectId] = { userId: null, perm: 1 }
    return addPick[projectId]
}

/** 可添加的用户：排除已在该项目中的成员。 */
function candidates(projectId: number): Array<{ label: string; value: number }> {
    const taken = new Set(membersOf(projectId).map((g) => g.user_id))
    return overview.value.users
        .filter((u) => !taken.has(u.id))
        .map((u) => ({ label: userLabel(u), value: u.id }))
}

function userLabel(u: Pick<PermissionUser, 'name' | 'nick_name'>): string {
    return u.nick_name && u.nick_name !== u.name ? `${u.nick_name}（${u.name}）` : u.name
}

function memberName(g: PermissionGrant): string {
    return g.nick_name || g.user_name
}

function memberSub(g: PermissionGrant): string {
    return g.nick_name && g.nick_name !== g.user_name ? g.user_name : ''
}

function initials(g: PermissionGrant): string {
    return (memberName(g).trim() || '?').slice(0, 1).toUpperCase()
}

const permOptions = computed(() => [
    { label: t('permission.readonly'), value: 1 },
    { label: t('permission.writable'), value: 15 },
])

async function load(): Promise<void> {
    loading.value = true
    try {
        const res = await adminPermissionOverview()
        if (res.code === ErrCode.Success && res.data) overview.value = res.data
        else message.error(res.msg || t('common.loadFailed'))
    } finally {
        loading.value = false
    }
}

/** 保存某用户在某项目的权限（leader=true 自动全权限）。 */
async function savePerm(
    projectId: number, userId: number, permission: number, isLeader: boolean,
): Promise<boolean> {
    const res = await adminSetUserProjectPerm({
        user_id: userId,
        project_id: projectId,
        permission: isLeader ? 15 : permission,
        is_leader: isLeader ? 1 : 0,
    })
    if (res.code !== ErrCode.Success) {
        message.error(res.msg || t('common.saveFailed'))
        return false
    }
    await load()
    return true
}

async function addMember(p: PermissionProject): Promise<void> {
    const pick = pickOf(p.id)
    if (!pick.userId) {
        message.warning(t('permission.selectUser'))
        return
    }
    const ok = await savePerm(p.id, pick.userId, pick.perm, false)
    if (ok) {
        message.success(t('permission.memberAdded'))
        pick.userId = null
    }
}

async function setLeader(p: PermissionProject, g: PermissionGrant): Promise<void> {
    if (g.is_leader === 1) {
        // 取消负责人：保留读写权限。
        if (await savePerm(p.id, g.user_id, 15, false)) message.success(t('permission.saved'))
        return
    }
    if (await savePerm(p.id, g.user_id, g.permission, true)) message.success(t('permission.leaderSet', { name: memberName(g) }))
}

async function changePerm(p: PermissionProject, g: PermissionGrant, value: number): Promise<void> {
    if (await savePerm(p.id, g.user_id, value, false)) message.success(t('permission.saved'))
}

function removeMember(p: PermissionProject, g: PermissionGrant): void {
    dialog.warning({
        title: t('permission.removeTitle'),
        content: t('permission.removeConfirm', { name: memberName(g), project: p.title }),
        positiveText: t('permission.remove'),
        negativeText: t('common.cancel'),
        onPositiveClick: async () => {
            if (await savePerm(p.id, g.user_id, 0, false)) {
                message.success(t('permission.removed'))
            }
        },
    })
}

/** 两端一致：后端返回的负责人姓名；表里没有成员行时用项目 leader_name 展示。 */
function leaderNameOf(p: PermissionProject): string {
    return p.leader_name || '—'
}

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-hd">
      <div>
        <h1 class="page-title">{{ t('permission.title') }}</h1>
        <p class="page-sub">{{ t('permission.sub') }}</p>
      </div>
      <n-input v-model:value="keyword" clearable class="search" :placeholder="t('permission.searchProjects')">
        <template #prefix><n-icon :component="SearchOutline" /></template>
      </n-input>
    </div>

    <n-spin :show="loading">
      <n-empty v-if="!filteredProjects.length && !loading" class="empty-block" :description="t('permission.noProjects')" />

      <div v-else class="proj-list">
        <n-card v-for="p in filteredProjects" :key="p.id" :bordered="true" class="proj-card" size="small">
          <!-- 卡片头：项目名 + 负责人 + 成员数 -->
          <div class="proj-hd">
            <div class="proj-id">
              <span class="proj-icon"><n-icon :component="BriefcaseOutline" :size="16" /></span>
              <span class="proj-name ellipsis" :title="p.title">{{ p.title }}</span>
              <span class="proj-count">{{ t('permission.memberCount', { n: p.member_count }) }}</span>
            </div>
            <div class="proj-leader" :class="{ 'proj-leader--none': !p.leader_id }"
              :title="p.leader_id ? t('permission.leaderTip', { name: leaderNameOf(p) }) : t('permission.leaderUnset')">
              <n-icon :component="RibbonOutline" :size="15" />
              <span>{{ p.leader_id ? t('permission.leader') + ' · ' + leaderNameOf(p) : t('permission.leaderUnset') }}</span>
            </div>
          </div>

          <!-- 成员列表 -->
          <ul class="members">
            <li v-for="g in membersOf(p.id)" :key="g.user_id" class="member" :class="{ 'member--leader': g.is_leader === 1 }">
              <span class="avatar" :class="{ 'avatar--leader': g.is_leader === 1 }">{{ initials(g) }}</span>
              <span class="who">
                <span class="who-name ellipsis" :title="memberName(g)">{{ memberName(g) }}</span>
                <span v-if="memberSub(g)" class="who-sub ellipsis">{{ memberSub(g) }}</span>
              </span>
              <span v-if="g.is_leader === 1" class="role-tag role-tag--leader">{{ t('permission.leader') }}</span>
              <n-select
                v-else
                class="perm-select"
                size="tiny"
                :value="g.permission >= 15 ? 15 : 1"
                :options="permOptions"
                @update:value="(v: number) => changePerm(p, g, v)"
              />
              <div class="member-ops">
                <n-tooltip trigger="hover" :disabled="g.is_leader === 1">
                  <template #trigger>
                    <n-button text size="small" class="op" @click="setLeader(p, g)">
                      <template #icon><n-icon :component="RibbonOutline" :size="15" /></template>
                      <span>{{ g.is_leader === 1 ? t('permission.unsetLeader') : t('permission.setLeader') }}</span>
                    </n-button>
                  </template>
                  {{ t('permission.setLeaderTip') }}
                </n-tooltip>
                <n-button text size="small" type="error" class="op" :title="t('permission.remove')" @click="removeMember(p, g)">
                  <template #icon><n-icon :component="TrashOutline" :size="15" /></template>
                </n-button>
              </div>
            </li>
            <li v-if="!membersOf(p.id).length" class="members-empty">{{ t('permission.noMembers') }}</li>
          </ul>

          <!-- 添加成员 -->
          <div class="add-row">
            <n-select
              v-model:value="pickOf(p.id).userId"
              size="small"
              filterable
              clearable
              class="add-user"
              :options="candidates(p.id)"
              :placeholder="candidates(p.id).length ? t('permission.selectUser') : t('permission.noCandidates')"
              :disabled="!candidates(p.id).length"
            />
            <n-select v-model:value="pickOf(p.id).perm" size="small" class="add-perm" :options="permOptions" />
            <n-button type="primary" size="small" :disabled="!pickOf(p.id).userId" @click="addMember(p)">
              <template #icon><n-icon :component="PersonAddOutline" /></template>
              {{ t('permission.addMember') }}
            </n-button>
          </div>
        </n-card>
      </div>
    </n-spin>
  </div>
</template>

<style scoped>
.search {
  width: 260px;
}

.proj-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(420px, 1fr));
  gap: 16px;
  align-items: start;
}

.proj-card :deep(.n-card__content),
.proj-card :deep(.n-card-content) {
  padding: 0;
}

.proj-hd {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-panel-sub);
}

.proj-id {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.proj-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  flex: 0 0 auto;
  border-radius: 6px;
  background: var(--app-primary-soft);
  color: var(--app-primary);
}

.proj-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--app-text);
}

.proj-count {
  flex: 0 0 auto;
  padding: 1px 7px;
  border-radius: 10px;
  background: #eef0f3;
  color: var(--app-text-2);
  font-size: 12px;
  line-height: 18px;
}

.proj-leader {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: 0 0 auto;
  color: var(--app-primary);
  font-size: 12.5px;
  font-weight: 500;
}

.proj-leader--none {
  color: var(--app-muted);
  font-weight: 400;
}

.members {
  list-style: none;
  margin: 0;
  padding: 4px 8px;
}

.member {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 6px;
  border-radius: 6px;
}

.member + .member {
  margin-top: 2px;
}

.member:hover {
  background: var(--app-hover);
}

.avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  flex: 0 0 auto;
  border-radius: 50%;
  background: #e8ecf1;
  color: var(--app-text-2);
  font-size: 12px;
  font-weight: 600;
}

.avatar--leader {
  background: var(--app-primary);
  color: #fff;
}

.who {
  display: flex;
  flex-direction: column;
  flex: 1 1 auto;
  min-width: 0;
  line-height: 1.3;
}

.who-name {
  font-size: 13px;
  color: var(--app-text);
}

.who-sub {
  font-size: 12px;
  color: var(--app-muted);
}

.role-tag {
  flex: 0 0 auto;
  padding: 1px 8px;
  border-radius: 4px;
  font-size: 12px;
  line-height: 18px;
}

.role-tag--leader {
  background: var(--app-primary-soft);
  border: 1px solid var(--app-primary-soft-border);
  color: var(--app-primary);
  font-weight: 600;
}

.perm-select {
  width: 92px;
  flex: 0 0 auto;
}

.member-ops {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex: 0 0 auto;
}

.op {
  padding: 0 4px;
}

.members-empty {
  padding: 10px 8px;
  color: var(--app-muted);
  font-size: 12.5px;
  text-align: center;
}

.add-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-top: 1px solid var(--app-border);
  background: var(--app-panel-sub);
}

.add-user {
  flex: 1 1 auto;
  min-width: 0;
}

.add-perm {
  width: 96px;
  flex: 0 0 auto;
}

@media (max-width: 768px) {
  .search {
    width: 100%;
  }

  .proj-list {
    grid-template-columns: 1fr;
  }

  .add-row {
    flex-wrap: wrap;
  }

  .add-user {
    flex: 1 1 100%;
  }
}
</style>
