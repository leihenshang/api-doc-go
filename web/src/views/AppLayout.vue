<script setup lang="ts">
// 应用外壳：顶栏（品牌 + 项目切换 + 全局搜索 + 通知铃铛 + 用户菜单）+ 横向 tab 导航
//（最左「主页」入口 / 中间页签 / 右侧页面操作与回收站）。tab/回收站逻辑见 composables/projectNav.ts。
// 文案走 i18n（语言切换入口在 UserMenu）；挂载时按用户表 lang 对齐界面语言。
import GlobalSearch from '@/components/GlobalSearch.vue'
import NotificationBell from '@/components/NotificationBell.vue'
import RepoMark from '@/components/RepoMark.vue'
import UserMenu from '@/components/UserMenu.vue'
import { useLogout } from '@/composables/logout'
import { syncLocaleFromUser } from '@/composables/locale'
import { useProjectNav } from '@/composables/projectNav'
import { me } from '@/api/auth'
import { useProjectStore } from '@/stores/project'
import { useUserStore } from '@/stores/user'
import { ErrCode } from '@/types/api'
import { TrashOutline } from '@vicons/ionicons5'
import { NIcon, NSelect } from 'naive-ui'
import { computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

const route = useRoute()
const router = useRouter()
const project = useProjectStore()
const user = useUserStore()
const { t } = useI18n()

const { projectId, inProject, tabs, activeTab, trashActive, onTab, switchProject } = useProjectNav()

const projectOptions = computed(() => project.projects.map((p) => ({ label: p.title, value: p.id })))

/** 接口/文档工作台自带宽窄留白，取消页面内边距以获得全出血两栏。 */
const flushBody = computed(() => route.name === 'projectApis' || route.name === 'projectDocs')

// 进入项目页时补齐项目详情与分组（供分组树使用）；下拉数据首屏拉一次。
watch(
  projectId,
  (id) => {
    if (id) void project.load(id)
  },
  { immediate: true },
)

onMounted(() => {
  void project.loadProjects()
  void syncUserLocale()
})

/** 刷新/登录后按用户表偏好对齐界面语言（跨设备一致；未登录或未设置则保持本地选择）。 */
async function syncUserLocale(): Promise<void> {
  if (!user.isLogged) return
  try {
    const res = await me()
    if (res.code === ErrCode.Success && res.data) syncLocaleFromUser(res.data.lang)
  } catch {
    // 语言同步失败不阻塞界面（保持本地选择）。
  }
}

// 回到项目列表时刷新下拉，保证新建的项目可切换。
watch(
  () => route.name,
  (name) => {
    if (name === 'projects') void project.loadProjects(true)
  },
)

watch(
  () => [route.name, route.meta.title, project.title] as const,
  () => {
    document.title = [route.meta.title, project.title, 'API-DOC-GO'].filter(Boolean).join(' · ')
  },
  { immediate: true },
)

/** 「主页」= 项目列表；无论历史栈如何都直接回首页（不做浏览器级返回）。 */
function goHome(): void {
  void router.push({ name: 'projects' })
}

const logout = useLogout()
</script>

<template>
  <div class="app">
    <!-- 顶部单行：左品牌+项目、中段页签（未入项目时显示全局页签）、右侧搜索/操作/通知/用户 -->
    <header class="hdr">
      <div class="hdr-left">
        <button type="button" class="brand" title="API-DOC-GO" :aria-label="t('nav.home')" @click="goHome">
          <span class="brand-mark"><repo-mark /></span>
          <span class="brand-text">API-DOC-GO</span>
        </button>
        <n-select
          v-if="inProject"
          :value="projectId"
          :options="projectOptions"
          size="small"
          filterable
          class="switch"
          :title="t('nav.switchProject')"
          @update:value="switchProject"
        />
        <nav class="tabs" :aria-label="t('nav.mainNav')">
          <button
            v-for="tab in tabs"
            :key="tab.key"
            class="tab"
            :class="{ 'tab--active': activeTab === tab.key }"
            :aria-current="activeTab === tab.key ? 'page' : undefined"
            @click="onTab(tab.key)"
          >
            <n-icon :component="tab.icon" :size="15" />
            <span>{{ tab.label }}</span>
          </button>
        </nav>
      </div>
      <div class="hdr-search"><global-search /></div>
      <div class="hdr-right">
        <div class="hdr-actions">
          <!-- 列表页经 Teleport 把导入/导出/搜索等操作注入这里 -->
          <div id="crumb-actions" class="page-actions" />
          <button
            v-if="inProject"
            type="button"
            class="trash-btn"
            :class="{ 'trash-btn--active': trashActive }"
            :aria-current="trashActive ? 'page' : undefined"
            @click="onTab('trash')"
          >
            <n-icon :component="TrashOutline" :size="15" />
            <span>{{ t('nav.trash') }}</span>
          </button>
        </div>
        <span class="hdr-sep" aria-hidden="true" />
        <notification-bell />
        <user-menu @logout="logout" />
      </div>
    </header>

    <div class="content">
      <div class="content-inner" :class="{ 'content-inner--flush': flushBody }">
        <div class="page-body" :class="{ 'page-body--flush': flushBody }">
          <router-view />
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.app {
  display: flex;
  flex-direction: column;
  height: 100vh;
}

/* ---- 顶部单行：左（品牌 + 项目切换 + 页签）/ 中（全局搜索）/ 右（页面操作 + 回收站 + 通知 + 用户） ---- */
.hdr {
  flex: 0 0 var(--app-header-h);
  height: var(--app-header-h);
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 0 16px 0 12px;
  background: var(--app-panel);
  border-bottom: 1px solid var(--app-border);
}

.hdr-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 auto;
  min-width: 0;
  height: 100%;
}

.brand {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  flex: 0 0 auto;
  height: 30px;
  padding: 0 6px;
  border: 0;
  border-radius: 4px;
  background: none;
  cursor: pointer;
  user-select: none;
}

.brand:hover {
  background: var(--app-hover, #f4f6f8);
}

.brand-mark {
  display: inline-flex;
  width: 19px;
  height: 19px;
  flex: 0 0 auto;
  color: var(--app-primary, #0f7a41);
}

.brand-text {
  color: var(--app-text);
  font-size: 15px;
  font-weight: 600;
  letter-spacing: 0.2px;
  white-space: nowrap;
}

/* 项目切换：紧凑描边选择器（30px 高） */
.switch {
  width: 150px;
  flex: 0 1 auto;
  min-width: 96px;
}

.switch :deep(.n-base-selection) {
  /* Naive 将 --n-* 写在根节点内联样式上，需 !important 覆盖 */
  --n-height: 30px !important;
  --n-border-radius: 4px !important;
  --n-font-size: 13px !important;
  --n-border: 1px solid var(--app-border-strong, #dfe2e8) !important;
  --n-border-hover: 1px solid var(--app-primary, #0f7a41) !important;
  --n-border-focus: 1px solid var(--app-primary, #0f7a41) !important;
  --n-border-active: 1px solid var(--app-primary, #0f7a41) !important;
  --n-box-shadow-focus: 0 0 0 2px rgba(15, 122, 65, 0.16) !important;
  --n-box-shadow-hover: none !important;
  --n-padding-single-left: 10px !important;
  --n-padding-single-right: 24px !important;
  background: var(--app-panel-sub, #fafbfc);
}

.switch :deep(.n-base-selection-label),
.switch :deep(.n-base-selection-input) {
  font-size: 13px;
  font-weight: 500;
}

.switch :deep(.n-base-selection-overlay__wrapper) {
  white-space: nowrap;
  text-overflow: ellipsis;
  overflow: hidden;
}

/* 页签：直接排在项目切换之后，同处单行；激活态用主色文字 + 2px 底划线 */
.tabs {
  display: flex;
  align-items: stretch;
  gap: 0;
  min-width: 0;
  height: 100%;
  margin-left: 4px;
  padding-left: 10px;
  border-left: 1px solid var(--app-border);
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
}

.tabs::-webkit-scrollbar {
  display: none;
}

.tab {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 100%;
  padding: 0 11px;
  border: 0;
  background: none;
  color: var(--app-text-2, #5c6670);
  font-size: 13px;
  cursor: pointer;
  white-space: nowrap;
}

.tab:hover {
  color: var(--app-text);
}

.tab--active {
  color: var(--app-primary, #0f7a41);
  font-weight: 600;
}

.tab--active::after {
  content: '';
  position: absolute;
  left: 9px;
  right: 9px;
  bottom: 0;
  height: 2px;
  border-radius: 1px;
  background: var(--app-primary, #0f7a41);
}

.hdr-search {
  display: flex;
  flex: 0 1 300px;
  width: 300px;
  min-width: 150px;
}

.hdr-search :deep(.gs) {
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
}

.hdr-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: 0 0 auto;
  min-width: 0;
}

/* Teleport 注入的页面操作 + 回收站 */
.hdr-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.page-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.page-actions:empty {
  display: none;
}

.trash-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 9px;
  border: 0;
  border-radius: 4px;
  background: none;
  color: var(--app-muted, #7d8590);
  font-size: 12.5px;
  cursor: pointer;
  white-space: nowrap;
}

.trash-btn:hover {
  background: var(--app-hover, #f4f6f8);
  color: var(--app-text);
}

.trash-btn--active {
  background: var(--app-primary-soft, #e8f5ee);
  color: var(--app-primary, #0f7a41);
  font-weight: 600;
}

.hdr-sep {
  width: 1px;
  height: 18px;
  flex: 0 0 auto;
  background: var(--app-border-strong, #dfe2e8);
}

/* ---- 内容区 ---- */
.content {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  background: var(--app-bg);
}

.content-inner {
  min-height: 100%;
  display: flex;
  flex-direction: column;
}

/* 工作台（接口/文档页）需要「外壳不滚、内部各栏自己滚」：显式定高，否则内容会把外层撑高 */
.content-inner--flush {
  height: 100%;
  min-height: 0;
}

.page-body {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  min-height: 0;
  padding: 20px;
}

.page-body--flush {
  padding: 0;
}

/* ---- 窄屏：搜索折到第二行；页签可横向滑动 ---- */
@media (max-width: 900px) {
  .hdr {
    flex: 0 0 auto;
    height: auto;
    min-height: var(--app-header-h);
    flex-wrap: wrap;
    row-gap: 6px;
    padding: 6px 10px;
  }

  .hdr-left {
    flex: 1 1 100%;
    order: 1;
    height: 34px;
  }

  .hdr-search {
    order: 2;
    flex: 1 1 100%;
    width: 100%;
    min-width: 0;
  }

  .hdr-right {
    order: 3;
    margin-left: auto;
  }

  .switch {
    width: 126px;
  }

  .brand-text {
    font-size: 14px;
  }

  .tab {
    padding: 0 8px;
    font-size: 12.5px;
  }
}
</style>
