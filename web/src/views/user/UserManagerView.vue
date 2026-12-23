<script setup lang="ts">
// 用户管理：列表/检索；管理员可改昵称、邮箱、状态与角色；根管理员（超管）可新增用户、重置口令、删除用户。
import { adminCreateUser, adminDeleteUser, adminResetUserPwd, listUsers, updateProfile } from '@/api/auth'
import TablePager from '@/components/TablePager.vue'
import { useUserStore } from '@/stores/user'
import { ErrCode } from '@/types/api'
import type { User } from '@/types/entities'
import { fmtTime } from '@/utils/format'
import {
    NButton, NCard, NEmpty, NForm, NFormItem, NInput, NModal, NSelect, NSpin, NTable, NTag, useDialog, useMessage,
} from 'naive-ui'
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const message = useMessage()
const dialog = useDialog()
const userStore = useUserStore()
const { t } = useI18n()
const rows = ref<User[]>([])
const total = ref(0)
const pageNum = ref(1)
const pageSize = ref(20)
const loading = ref(false)
const keyword = ref('')
const show = ref(false)
const edit = reactive({ id: 0, nick_name: '', email: '', state: 1, type: 1 })

/** 根管理员（超管）才有的用户增删改入口。 */
const isSuperuser = computed(() => userStore.isSuperuser)

// ---- 根管理员：新增用户 ----
const createShow = ref(false)
const createForm = reactive({ name: '', pwd: '', nick_name: '', email: '', type: 1 })

// ---- 根管理员：重置口令 ----
const pwdShow = ref(false)
const pwdTarget = ref<{ id: number; name: string } | null>(null)
const pwdValue = ref('')

const stateOptions = [
  { label: '正常', value: 1 },
  { label: '禁用', value: 2 },
]
/**
 * 角色文案与下拉：只有「普通用户 / 管理员」两种可分配角色。
 * 超级管理员（type=3）是系统种子账号，不在用户管理名录里，也不可授予/新建/编辑他人。
 */
const ROLE_LABELS: Record<number, string> = { 1: '普通用户', 2: '管理员' }
const ALL_ROLE_OPTIONS = [
  { label: '普通用户', value: 1 },
  { label: '管理员', value: 2 },
]
const typeOptions = computed(() => ALL_ROLE_OPTIONS)

async function load(): Promise<void> {
  loading.value = true
  try {
    // manage=1：用户管理名录（后端排除超级管理员；超管只本人维护自己）
    const res = await listUsers({ keyword: keyword.value, page_num: pageNum.value, page_size: pageSize.value, manage: 1 })
    if (res.code === ErrCode.Success && res.data) {
      rows.value = res.data.items
      total.value = res.data.total
    }
  } finally {
    loading.value = false
  }
}

function reload(num = 1): void {
  pageNum.value = num
  void load()
}

function openEdit(u: User): void {
  Object.assign(edit, { id: u.id, nick_name: u.nick_name, email: u.email, state: u.state, type: u.type })
  show.value = true
}

async function save(): Promise<void> {
  const res = await updateProfile(edit.id, {
    nick_name: edit.nick_name,
    email: edit.email,
    state: edit.state,
    type: edit.type,
  })
  message[res.code === ErrCode.Success ? 'success' : 'error'](res.code === ErrCode.Success ? '已保存' : res.msg)
  show.value = false
  await load()
}

async function submitCreate(): Promise<void> {
  if (!createForm.name.trim() || !createForm.pwd) {
    message.warning(t('permission.nameRequired'))
    return
  }
  const res = await adminCreateUser({ ...createForm })
  if (res.code !== ErrCode.Success) {
    message.error(res.msg || t('common.createFailed'))
    return
  }
  message.success(t('permission.created'))
  createShow.value = false
  Object.assign(createForm, { name: '', pwd: '', nick_name: '', email: '', type: 1 })
  await load()
}

async function submitResetPwd(): Promise<void> {
  if (!pwdTarget.value || !pwdValue.value) return
  const res = await adminResetUserPwd(pwdTarget.value.id, pwdValue.value)
  if (res.code !== ErrCode.Success) {
    message.error(res.msg || t('common.opFailed'))
    return
  }
  message.success(t('permission.resetPwdDone'))
  pwdShow.value = false
  pwdValue.value = ''
}

function removeUser(u: User): void {
  dialog.warning({
    title: t('permission.deleteUser'),
    content: t('permission.deleteConfirm', { name: u.name }),
    positiveText: t('common.delete'),
    negativeText: t('common.cancel'),
    onPositiveClick: async () => {
      const res = await adminDeleteUser(u.id)
      if (res.code !== ErrCode.Success) {
        message.error(res.msg || t('common.deleteFailed'))
        return false
      }
      message.success(t('permission.deleted'))
      await load()
    },
  })
}

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-hd">
      <div>
        <h1 class="page-title">用户管理</h1>
        <p class="page-sub">共 {{ total }} 位用户</p>
      </div>
      <div class="hd-ops">
        <n-input v-model:value="keyword" placeholder="按账号 / 昵称前缀检索" clearable class="search" @keyup.enter="reload(1)"
          @clear="reload(1)" />
        <n-button v-if="isSuperuser" type="primary" @click="createShow = true">{{ t('permission.createUser') }}</n-button>
      </div>
    </div>

    <n-card :bordered="true" class="table-card" content-style="padding: 0">
      <n-spin :show="loading">
        <n-empty v-if="!rows.length && !loading" class="empty-block" description="没有匹配的用户" />
        <n-table v-else :single-line="false" size="medium">
          <thead>
            <tr>
              <th style="width: 70px">ID</th>
              <th style="width: 16%">账号</th>
              <th style="width: 16%">昵称</th>
              <th>邮箱</th>
              <th style="width: 120px">角色</th>
              <th style="width: 90px">状态</th>
              <th style="width: 170px">注册时间</th>
              <th style="width: 200px">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="u in rows" :key="u.id">
              <td class="muted">{{ u.id }}</td>
              <td>{{ u.name }}</td>
              <td>{{ u.nick_name || '—' }}</td>
              <td class="muted ellipsis" :title="u.email">{{ u.email || '—' }}</td>
              <td class="muted nowrap">{{ ROLE_LABELS[u.type] ?? u.type }}</td>
              <td>
                <n-tag :type="u.state === 1 ? 'success' : 'error'" size="small" :bordered="false">
                  {{ u.state === 1 ? '正常' : '禁用' }}
                </n-tag>
              </td>
              <td class="muted nowrap">{{ fmtTime(u.create_time) }}</td>
              <td>
                <div class="row-actions">
                  <n-button text type="primary" size="small" @click="openEdit(u)">编辑</n-button>
                  <n-button v-if="isSuperuser" text size="small" @click="pwdTarget = { id: u.id, name: u.name }; pwdShow = true">
                    {{ t('permission.resetPwd') }}
                  </n-button>
                  <n-button v-if="isSuperuser" text type="error" size="small" :disabled="u.id === userStore.userInfo?.id"
                    @click="removeUser(u)">
                    {{ t('permission.deleteUser') }}
                  </n-button>
                </div>
              </td>
            </tr>
          </tbody>
        </n-table>
      </n-spin>
      <table-pager :total="total" :page-num="pageNum" :page-size="pageSize" @update:page-num="reload" />
    </n-card>

    <n-modal v-model:show="show" preset="card" title="编辑用户" style="width: 420px">
      <n-form label-placement="left" label-width="56">
        <n-form-item label="昵称"><n-input v-model:value="edit.nick_name" /></n-form-item>
        <n-form-item label="邮箱"><n-input v-model:value="edit.email" /></n-form-item>
        <n-form-item label="状态"><n-select v-model:value="edit.state" :options="stateOptions" /></n-form-item>
        <n-form-item label="角色"><n-select v-model:value="edit.type" :options="typeOptions" /></n-form-item>
      </n-form>
      <template #footer>
        <div class="foot">
          <n-button size="small" @click="show = false">取消</n-button>
          <n-button type="primary" size="small" @click="save">保存</n-button>
        </div>
      </template>
    </n-modal>

    <!-- 根管理员：新增用户 -->
    <n-modal v-model:show="createShow" preset="card" :title="t('permission.createUser')" style="width: 460px">
      <n-form label-placement="left" label-width="76">
        <n-form-item :label="t('permission.name')"><n-input v-model:value="createForm.name" /></n-form-item>
        <n-form-item :label="t('permission.pwd')">
          <n-input v-model:value="createForm.pwd" type="password" show-password-on="click"
            :placeholder="t('permission.pwdPlaceholder')" />
        </n-form-item>
        <n-form-item :label="t('permission.nickName')"><n-input v-model:value="createForm.nick_name" /></n-form-item>
        <n-form-item :label="t('permission.email')"><n-input v-model:value="createForm.email" /></n-form-item>
        <n-form-item :label="t('permission.role')">
          <n-select v-model:value="createForm.type" :options="ALL_ROLE_OPTIONS" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div class="foot">
          <n-button size="small" @click="createShow = false">{{ t('common.cancel') }}</n-button>
          <n-button type="primary" size="small" @click="submitCreate">{{ t('common.create') }}</n-button>
        </div>
      </template>
    </n-modal>

    <!-- 根管理员：重置口令 -->
    <n-modal v-model:show="pwdShow" preset="card"
      :title="t('permission.resetPwdTitle', { name: pwdTarget?.name ?? '' })" style="width: 420px">
      <n-input v-model:value="pwdValue" type="password" show-password-on="click"
        :placeholder="t('permission.resetPwdPlaceholder')" />
      <template #footer>
        <div class="foot">
          <n-button size="small" @click="pwdShow = false">{{ t('common.cancel') }}</n-button>
          <n-button type="primary" size="small" @click="submitResetPwd">{{ t('common.save') }}</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>

<style scoped>
.hd-ops {
  display: flex;
  align-items: center;
  gap: 8px;
}

.search {
  width: 240px;
}

.foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
