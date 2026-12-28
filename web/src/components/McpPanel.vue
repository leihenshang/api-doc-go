<script setup lang="ts">
// 个人中心 MCP 面板：
// 1) 接入配置示例：令牌是一个输入框（默认自动 ensure 一枚，可手动输入或点按钮生成；眼睛图标显隐）；
//    示例以带 JSON 着色的只读代码框展示并支持一键复制；
// 2) 读写权限：按「我负责的项目」逐项目设置 MCP 访问权限（0 读写 / 1 只读 / 2 关闭）；
//    主开关默认开启=读写、关闭=只读，另有“关闭该项目 MCP”开关可整体停用；
// 3) 调用记录：当前用户的 /mcp 工具调用审计摘要（分页，可按分组/结果/工具过滤）。
import { ensureMCPToken, listMCPLogs, listOwnedProjects, regenerateMCPToken, revealToken, setProjectMCPMode } from '@/api/auth'
import TablePager from '@/components/TablePager.vue'
import { ErrCode } from '@/types/api'
import type { MCPCallLog, Project, UserToken } from '@/types/entities'
import { fmtTime } from '@/utils/format'
import { MCP_SERVER_KEY, mcpConfigExample } from '@/utils/mcp-config'
import { EyeOffOutline, EyeOutline } from '@vicons/ionicons5'
import { NButton, NCard, NForm, NFormItem, NIcon, NInput, NSelect, NSwitch, NTable, NTag, useMessage } from 'naive-ui'
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const message = useMessage()

// ---- 默认 MCP 令牌（每人只有一枚，首次自动创建）----
const token = ref<UserToken | null>(null)
// tokenValue 是输入框内容：默认填入当前令牌明文；用户可手动改成任意自己的令牌。
const tokenValue = ref('')
// visible 控制输入框是否显示明文（密码框眼睛）。
const visible = ref(false)
const revealing = ref(false)
const generating = ref(false)

async function loadToken(): Promise<void> {
  const res = await ensureMCPToken()
  if (res.code !== ErrCode.Success || !res.data) return
  token.value = res.data.info
  // 首次 ensure 返回明文；已存在令牌时 ensure 只回信息（无明文），
  // 重新打开面板需要向服务端解密回填，否则输入框会是空的。
  let raw = res.data.token ?? ''
  if (!raw && token.value) raw = await revealTokenValue(token.value.id)
  if (raw && !tokenValue.value) {
    tokenValue.value = raw
    visible.value = true
  }
}

/** 调服务端解密令牌明文；失败返回空串并提示。 */
async function revealTokenValue(id: number): Promise<string> {
  if (revealing.value) return ''
  revealing.value = true
  try {
    const res = await revealToken(id)
    if (res.code === ErrCode.Success && res.data?.token) return res.data.token
    message.error(res.msg || t('user.mcpTokenRevealFailed'))
  } catch {
    message.error(t('user.mcpTokenRevealFailed'))
  } finally {
    revealing.value = false
  }
  return ''
}

/** 生成：重新生成默认 MCP 令牌并填入输入框。 */
async function generateToken(): Promise<void> {
  if (generating.value) return
  generating.value = true
  try {
    const res = await regenerateMCPToken()
    if (res.code === ErrCode.Success && res.data) {
      token.value = res.data.info
      tokenValue.value = res.data.token ?? ''
      visible.value = true
      message.success(t('user.mcpTokenGenerated'))
    } else {
      message.error(res.msg || t('user.mcpTokenRevealFailed'))
    }
  } catch {
    message.error(t('user.mcpTokenRevealFailed'))
  } finally {
    generating.value = false
  }
}

/** 眼睛切换：显示时若输入框为空且有令牌则请求解密；隐藏时只切密码态（保留值）。 */
async function toggleReveal(): Promise<void> {
  if (visible.value) {
    visible.value = false
    return
  }
  if (!tokenValue.value && token.value) {
    const raw = await revealTokenValue(token.value.id)
    if (raw) tokenValue.value = raw
  }
  visible.value = true
}

// ---- 配置示例（带 JSON 着色与一键复制）----
const origin = ref(typeof location !== 'undefined' ? location.origin : 'http://localhost:9090')
const exampleText = computed(() => mcpConfigExample(origin.value, tokenValue.value))

function copyExample(): void {
  void navigator.clipboard.writeText(exampleText.value).then(
    () => message.success(t('user.mcpCopied')),
    () => message.error(t('common.copyFailed')),
  )
}

/** JSON 分词着色：键名/字符串/数字/布尔（非法 JSON 原样显示）。 */
interface Tok {
  t: string
  c: string
}
const exampleTokens = computed<Tok[]>(() => {
  const s = exampleText.value
  let valid = false
  try {
    JSON.parse(s)
    valid = true
  } catch {
    valid = false
  }
  if (!valid) return [{ t: s, c: '' }]
  const out: Tok[] = []
  const push = (text: string, c: string): void => {
    if (!text) return
    const last = out[out.length - 1]
    if (last && last.c === c) last.t += text
    else out.push({ t: text, c })
  }
  const re = /"(?:\\.|[^"\\])*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|\b(?:true|false|null)\b/g
  let pos = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(s))) {
    if (m.index > pos) push(s.slice(pos, m.index), '')
    const piece = m[0]
    if (piece.startsWith('"')) {
      const after = s.slice(m.index + piece.length)
      push(piece, /^\s*:/.test(after) ? 'jk' : 'js')
    } else if (piece === 'true' || piece === 'false' || piece === 'null') {
      push(piece, 'jb')
    } else {
      push(piece, 'jn')
    }
    pos = m.index + piece.length
  }
  if (pos < s.length) push(s.slice(pos), '')
  return out
})

// ---- 我负责（拥有）的项目 · MCP 访问权限（0 读写 / 1 只读 / 2 关闭）----
const projects = ref<Project[]>([])
const projectLoading = ref(false)

async function loadProjects(): Promise<void> {
  projectLoading.value = true
  try {
    const res = await listOwnedProjects()
    if (res.code === ErrCode.Success && res.data) projects.value = res.data
  } finally {
    projectLoading.value = false
  }
}

/** 当前生效的三态：未设置默认 读写(0)。 */
function modeOf(p: Project): number {
  return p.mcp_mode ?? 0
}

/** 状态标签颜色。 */
function modeTagType(p: Project): 'success' | 'warning' | 'error' {
  switch (modeOf(p)) {
    case 2:
      return 'error'
    case 1:
      return 'warning'
    default:
      return 'success'
  }
}

/** 状态标签文字。 */
function modeLabel(p: Project): string {
  switch (modeOf(p)) {
    case 2:
      return t('user.mcpProjectClosed')
    case 1:
      return t('user.mcpProjectReadOnly')
    default:
      return t('user.mcpProjectReadWrite')
  }
}

async function saveProjectMode(p: Project, mode: number): Promise<void> {
  const prev = modeOf(p)
  if (prev === mode) return
  p.mcp_mode = mode
  const res = await setProjectMCPMode({ project_id: p.id, mcp_mode: mode })
  if (res.code !== ErrCode.Success) {
    p.mcp_mode = prev
    message.error(res.msg || t('common.opFailed'))
    return
  }
  message.success(t('user.mcpModeSaved'))
}

/** 主开关：开启=读写，关闭=只读。 */
function onToggleWritable(p: Project, on: boolean): void {
  // 只读项目打开开关 → 读写；打开中的项目关闭 → 只读；关闭态不动（先打开“关闭 MCP”开关）
  if (modeOf(p) === 2) return
  void saveProjectMode(p, on ? 0 : 1)
}

/** 关闭该项目的整个 MCP：开启=关闭(2)，关闭=只读(1)（保留上次的只读态）。 */
function onToggleOff(p: Project, off: boolean): void {
  void saveProjectMode(p, off ? 2 : 1)
}

// ---- 调用记录 ----
const logs = ref<MCPCallLog[]>([])
const logTotal = ref(0)
const logPageNum = ref(1)
const logPageSize = ref(10)
const logLoading = ref(false)
const logQuery = reactive<{ group: string | null; ok: number | null; tool: string }>({
  group: null,
  ok: null,
  tool: '',
})
const groupOptions = computed(() => [
  { label: t('user.mcpGroupRead'), value: 'read' },
  { label: t('user.mcpGroupWrite'), value: 'write' },
])
const okOptions = computed(() => [
  { label: t('user.mcpOk'), value: 1 },
  { label: t('user.mcpFailed'), value: 0 },
])

async function loadLogs(): Promise<void> {
  logLoading.value = true
  try {
    const res = await listMCPLogs({
      group: logQuery.group || undefined,
      tool: logQuery.tool.trim() || undefined,
      ok: logQuery.ok ?? undefined,
      page_num: logPageNum.value,
      page_size: logPageSize.value,
    })
    if (res.code === ErrCode.Success && res.data) {
      logs.value = res.data.items ?? []
      logTotal.value = res.data.total ?? 0
    }
  } finally {
    logLoading.value = false
  }
}

function searchLogs(): void {
  logPageNum.value = 1
  void loadLogs()
}

function pagerChange(num: number): void {
  logPageNum.value = num
  void loadLogs()
}

onMounted(() => {
  void loadToken()
  void loadProjects()
  void loadLogs()
})
</script>

<template>
  <div class="mcp-panel">
    <n-card :bordered="true" class="mcp-card">
      <template #header>
        <div class="mcp-hd">
          <span class="k">{{ t('user.mcpExampleTitle') }}</span>
          <span class="hint">{{ t('user.mcpExampleSub') }}</span>
        </div>
      </template>

      <n-form label-placement="left" label-width="96" class="mcp-form">
        <n-form-item :label="t('user.mcpToken')">
          <div class="token-row">
            <n-input
              v-model:value="tokenValue"
              :type="visible ? 'text' : 'password'"
              :placeholder="t('user.mcpTokenPlaceholder')"
              clearable
              data-testid="mcp.token-input"
              class="token-input"
            />
            <n-button
              text
              size="small"
              class="icon-btn"
              data-testid="mcp.reveal"
              :loading="revealing"
              :title="visible ? t('user.tokenHide') : t('user.tokenShow')"
              @click="toggleReveal"
            >
              <n-icon :component="visible ? EyeOffOutline : EyeOutline" />
            </n-button>
            <n-button size="small" :loading="generating" data-testid="mcp.generate" @click="generateToken">
              {{ t('user.mcpTokenGenerate') }}
            </n-button>
          </div>
        </n-form-item>
        <n-form-item :label="t('user.mcpEndpoint')">
          <n-input v-model:value="origin" :placeholder="t('user.mcpEndpointPlaceholder')" />
        </n-form-item>
      </n-form>

      <div class="example-wrap">
        <div class="code-block">
          <div class="cb-hd">
            <span class="cb-lang">json</span>
            <n-button class="cb-copy" size="tiny" quaternary data-testid="mcp.copy-example" @click="copyExample">
              {{ t('user.mcpCopyExample') }}
            </n-button>
          </div>
          <pre class="cb-code" data-testid="mcp.example"><template v-for="(tk, i) in exampleTokens" :key="i"><span :class="tk.c">{{ tk.t }}</span></template></pre>
        </div>
        <span class="field-hint">{{ t('user.mcpExampleNote', { name: MCP_SERVER_KEY }) }}</span>
      </div>
    </n-card>

    <n-card :bordered="true" class="mcp-card">
      <template #header>
        <div class="mcp-hd">
          <span class="k">{{ t('user.mcpProjectTitle') }}</span>
          <span class="hint">{{ t('user.mcpProjectSub') }}</span>
        </div>
      </template>

      <n-table :single-line="false" size="small" class="mcp-table" :bordered="false">
        <thead>
          <tr>
            <th>{{ t('user.mcpProjectName') }}</th>
            <th>{{ t('user.mcpProjectMode') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in projects" :key="p.id">
            <td>{{ p.title }}</td>
            <td>
              <div class="mode-row">
                <div class="mode-cell">
                  <n-switch
                    :value="modeOf(p) === 0"
                    :disabled="modeOf(p) === 2"
                    data-testid="mcp.project-writable"
                    @update:value="(v: boolean) => onToggleWritable(p, v)"
                  />
                  <span class="mode-label">{{ t('user.mcpProjectWritable') }}</span>
                </div>
                <div class="mode-cell">
                  <n-switch
                    :value="modeOf(p) === 2"
                    data-testid="mcp.project-off"
                    @update:value="(v: boolean) => onToggleOff(p, v)"
                  />
                  <span class="mode-label">{{ t('user.mcpProjectOff') }}</span>
                </div>
                <n-tag size="small" :type="modeTagType(p)">
                  {{ modeLabel(p) }}
                </n-tag>
              </div>
            </td>
          </tr>
          <tr v-if="!projectLoading && !projects.length">
            <td colspan="2" class="muted empty">{{ t('user.mcpProjectEmpty') }}</td>
          </tr>
        </tbody>
      </n-table>
    </n-card>

    <n-card :bordered="true" class="mcp-card">
      <template #header>
        <div class="mcp-hd">
          <span class="k">{{ t('user.mcpLogTitle') }}</span>
          <span class="hint">{{ t('user.mcpLogSub') }}</span>
        </div>
      </template>

      <div class="log-filter">
        <n-select v-model:value="logQuery.group" :options="groupOptions" :placeholder="t('user.mcpLogGroup')" clearable class="f-group" />
        <n-select v-model:value="logQuery.ok" :options="okOptions" :placeholder="t('user.mcpLogResult')" clearable class="f-ok" />
        <n-input v-model:value="logQuery.tool" :placeholder="t('user.mcpLogTool')" clearable class="f-tool" />
        <n-button size="small" @click="searchLogs">{{ t('common.search') }}</n-button>
      </div>

      <n-table :single-line="false" size="small" class="mcp-table" :bordered="false">
        <thead>
          <tr>
            <th>{{ t('user.mcpLogTime') }}</th>
            <th>{{ t('user.mcpLogTool') }}</th>
            <th>{{ t('user.mcpLogGroup') }}</th>
            <th>{{ t('user.mcpLogResult') }}</th>
            <th>{{ t('user.mcpLogDuration') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in logs" :key="row.id">
            <td class="muted">{{ fmtTime(row.create_time) }}</td>
            <td>{{ row.tool_name || '—' }}</td>
            <td class="muted">{{ row.group_name || '—' }}</td>
            <td>
              <n-tag size="small" :type="row.ok === 1 ? 'success' : 'error'">
                {{ row.ok === 1 ? t('user.mcpOk') : t('user.mcpFailed') }}
              </n-tag>
            </td>
            <td class="muted">{{ row.duration_ms }} ms</td>
          </tr>
          <tr v-if="!logLoading && !logs.length">
            <td colspan="5" class="muted empty">{{ t('user.mcpLogEmpty') }}</td>
          </tr>
        </tbody>
      </n-table>
      <table-pager
        :total="logTotal"
        :page-num="logPageNum"
        :page-size="logPageSize"
        :page-sizes="[10, 20, 50]"
        @update:page-num="pagerChange"
        @update:page-size="(n: number) => { logPageSize = n; searchLogs() }"
      />
    </n-card>
  </div>
</template>

<style scoped>
.mcp-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.mcp-card :deep(.n-card__header) {
  padding-bottom: 4px;
}

.mcp-hd {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.mcp-hd .k {
  font-weight: 600;
}

.hint {
  color: var(--app-text-muted, #666);
  font-size: 12px;
}

.mcp-form {
  max-width: 560px;
  margin-bottom: 4px;
}

.token-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.token-input {
  flex: 1;
  min-width: 240px;
}

.token-input :deep(input) {
  font-family: var(--app-font-mono, monospace);
  font-size: 12px;
}

.icon-btn {
  vertical-align: middle;
}

.field-hint {
  font-size: 12px;
  color: var(--app-text-muted, #666);
  line-height: 18px;
}

.example-wrap {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.code-block {
  border: 1px solid var(--app-border, #ebedf0);
  border-radius: 6px;
  overflow: hidden;
  background: var(--app-panel, transparent);
}

.cb-hd {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px 4px 12px;
  border-bottom: 1px solid var(--app-border, #ebedf0);
}

.cb-lang {
  color: var(--app-muted, #7d8590);
  font-family: var(--app-font-mono, monospace);
  font-size: 11px;
  line-height: 18px;
}

.cb-copy {
  margin-left: auto;
  font-size: 11.5px;
}

.cb-code {
  margin: 0;
  padding: 9px 12px;
  font-family: var(--app-font-mono, monospace);
  font-size: 12px;
  line-height: 1.55;
  white-space: pre;
  color: #2b3139;
  overflow-x: auto;
}

.jk {
  color: #0f7a41;
}

.js {
  color: #b4690e;
}

.jn {
  color: #2080f0;
}

.jb {
  color: #8a4fd6;
}

.mcp-table {
  margin-top: 8px;
}

.mcp-table :deep(td) {
  padding: 8px 12px;
}

.mcp-table .empty {
  text-align: center;
  padding: 20px 0;
}

.mode-row {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
}

.mode-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.mode-label {
  font-size: 12px;
  color: var(--app-text-muted, #666);
  white-space: nowrap;
}

.log-filter {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.f-group {
  width: 120px;
}

.f-ok {
  width: 120px;
}

.f-tool {
  width: 180px;
}

.muted {
  color: var(--app-text-muted, #666);
}
</style>
