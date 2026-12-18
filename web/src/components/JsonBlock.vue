<script setup lang="ts">
// JSON / 代码展示块（设计规范 §5.5）：语言标签 + 复制 + 自动美化 + 语法着色。
// 着色用模板分段 span 输出（不拼 HTML、不用 v-html）；非法 JSON 原样展示、不着色。
import { NButton, useMessage } from 'naive-ui';
import { computed } from 'vue';

const props = defineProps<{ raw: string; empty?: string; lang?: string }>()
const message = useMessage()

const text = computed(() => {
    if (!props.raw) return ''
    try {
        return JSON.stringify(JSON.parse(props.raw), null, 2)
    } catch {
        return props.raw
    }
})

/** 每个片段的着色类：键 / 字符串 / 数字 / 布尔与 null / 原样。 */
interface Tok {
    t: string
    c: string
}

/** JSON 词法分段：匹配 \"转义\" 字符串、数字、布尔/null，其余（标点、空白、键）原样。
 *  键的判定：字符串后紧跟冒号（允许空白）→ 键名用 jk 着色。 */
const tokens = computed<Tok[]>(() => {
    const s = text.value
    if (!s) return []
    let valid = false
    try {
        JSON.parse(s)
        valid = true
    } catch {
        valid = false
    }
    if (!valid) return [{ t: s, c: '' }]

    const out: Tok[] = []
    const push = (t: string, c: string): void => {
        if (!t) return
        const last = out[out.length - 1]
        if (last && last.c === c) last.t += t
        else out.push({ t, c })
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

async function copy(): Promise<void> {
    try {
        await navigator.clipboard.writeText(text.value)
        message.success('已复制到剪贴板')
    } catch {
        message.warning('浏览器剪贴板不可用，请手动选择复制')
    }
}
</script>

<template>
    <div class="code-block" :class="{ 'code-block--empty': !text }">
        <div v-if="text" class="cb-hd">
            <span class="cb-lang">{{ lang || 'json' }}</span>
            <n-button class="cb-copy" size="tiny" quaternary @click="copy">复制</n-button>
        </div>
        <pre v-if="text" class="cb-code"><template v-for="(tk, i) in tokens" :key="i"><span :class="tk.c">{{ tk.t }}</span></template></pre>
        <p v-else class="cb-empty">{{ empty || '暂无内容' }}</p>
    </div>
</template>

<style scoped>
.code-block--empty {
    min-height: 38px;
}

.cb-hd {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 8px 4px 12px;
    border-bottom: 1px solid var(--app-border, #ebedf0);
    background: var(--app-panel, #fff);
}

.cb-lang {
    color: var(--app-muted, #7d8590);
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 11px;
    line-height: 18px;
}

.cb-copy {
    margin-left: auto;
    color: var(--app-muted, #7d8590);
    font-size: 11.5px;
}

.cb-code {
    margin: 0;
    padding: 9px 12px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 12px;
    line-height: 1.55;
    white-space: pre;
    color: #2b3139;
    overflow-x: auto;
}

.cb-empty {
    margin: 0;
    padding: 10px 12px;
    color: var(--app-muted, #7d8590);
    font-size: 12.5px;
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
</style>
