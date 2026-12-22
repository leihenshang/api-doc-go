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
import { GridOutline, TrashOutline } from '@vicons/ionicons5'
import { NIcon, NSelect } from 'naive-ui'
import { computed, nextTick, onMounted, ref, watch } from 'vue'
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

/** 横向页签容器：窄屏或注入页面操作后可能横向滚动，需把当前激活项滚进可视区。 */
const tabsRef = ref<HTMLElement | null>(null)

watch(
  () => [activeTab.value, inProject.value, route.query.trash] as const,
  () => {
    void nextTick(() => {
      const box = tabsRef.value
      if (!box) return
      const el = box.querySelector<HTMLElement>('.tab--active')
      if (!el) return
      const boxRect = box.getBoundingClientRect()
      const elRect = el.getBoundingClientRect()
      if (elRect.left < boxRect.left) box.scrollLeft -= boxRect.left - elRect.left + 8
      else if (elRect.right > boxRect.right) box.scrollLeft += elRect.right - boxRect.right + 8
    })
  },
  { immediate: true },
)

const logout = useLogout()
</script>

<template>
  <div class="app">
    <!-- 顶部单行：左品牌+项目、中段页签（未入项目时显示全局页签）、右侧搜索/操作/通知/用户 -->
    <header class="hdr">
      <div class="hdr-left">
        <div class="brand" :class="{ 'brand--aligned': inProject }" title="API-DOC-GO">
          <span class="brand-mark"><repo-mark /></span>
          <span class="brand-text">API-DOC-GO</span>
        </div>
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
        <nav ref="tabsRef" class="tabs" :aria-label="t('nav.mainNav')">
          <!-- 项目管理入口：横向菜单最前面的图标按钮（替代点击站点标题） -->
          <button
            type="button"
            class="tab nav-icon"
            :class="{ 'tab--active': !inProject && activeTab === 'projects' }"
            :title="t('nav.projectList')"
            :aria-label="t('nav.projectList')"
            :aria-current="!inProject && activeTab === 'projects' ? 'page' : undefined"
            @click="goHome"
          >
            <n-icon :component="GridOutline" :size="16" />
          </button>
          <span class="tabs-sep" aria-hidden="true" />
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
          <!-- 回收站：紧跟横向菜单末尾，位于搜索框左侧 -->
          <button
            v-if="inProject"
            type="button"
            class="tab tab--trash"
            :class="{ 'tab--active': trashActive }"
            :aria-current="trashActive ? 'page' : undefined"
            @click="onTab('trash')"
          >
            <n-icon :component="TrashOutline" :size="15" />
            <span>{{ t('nav.trash') }}</span>
          </button>
        </nav>
      </div>
      <div class="hdr-right">
        <global-search />
        <notification-bell />
        <span class="hdr-sep" aria-hidden="true" />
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

/* 项目内：品牌区与左侧树等宽（扣除顶栏左内边距与品牌/tab 间距），让项目切换从侧栏右缘起排 */
.brand {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  flex: 0 0 auto;
  box-sizing: border-box;
  height: 30px;
  padding: 0 2px;
  user-select: none;
  cursor: default;
}

.brand--aligned {
  flex-basis: calc(var(--app-side-w, 264px) - 20px);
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
  padding: 0 2px 0 4px;
  border-left: 1px solid var(--app-border);
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
}

.tabs::-webkit-scrollbar {
  display: none;
}

/* 页签组内的竖向分隔线（图标入口与文字页签之间 / 回收站前） */
.tabs-sep {
  width: 1px;
  height: 16px;
  margin: 0 6px;
  flex: 0 0 auto;
  align-self: center;
  background: var(--app-border-strong, #dfe2e8);
}

.tab {
  position: relative;
  display: inline-flex;
  align-items: center;
  flex: 0 0 auto;
  gap: 5px;
  height: 100%;
  padding: 0 10px;
  border: 0;
  background: none;
  color: var(--app-text-2, #5c6670);
  font-size: 13px;
  cursor: pointer;
  white-space: nowrap;
}

/* 项目管理入口：纯图标，宽度收窄 */
.tab.nav-icon {
  padding: 0 8px;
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
  left: 8px;
  right: 8px;
  bottom: 0;
  height: 2px;
  border-radius: 1px;
  background: var(--app-primary, #0f7a41);
}

.hdr-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: 0 0 auto;
  min-width: 0;
}

/* 回收站与其它页签同为横向菜单项（文字+图标，宽度不撑满，靠 :after 底线表达激活） */
.tab--trash {
  color: var(--app-muted, #7d8590);
}

.tab--trash:hover {
  color: var(--app-text);
}

.tab--trash.tab--active {
  color: var(--app-primary, #0f7a41);
  background: none;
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

  .hdr-right {
    order: 2;
    margin-left: auto;
  }

  .switch {
    width: 126px;
  }

  .brand--aligned {
    flex-basis: auto;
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
