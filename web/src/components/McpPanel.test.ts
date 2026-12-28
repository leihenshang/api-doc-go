// McpPanel 组件：令牌输入框（默认填入/可手动输入/生成按钮/眼睛显隐）、配置示例 JSON 着色与一键复制、
// 项目级读写权限、调用记录。
import { flushPromises, mount } from '@vue/test-utils'
import { NInput, NSwitch } from 'naive-ui'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const ensureMCPToken = vi.fn()
const regenerateMCPToken = vi.fn()
const revealToken = vi.fn()
const listOwnedProjects = vi.fn()
const setProjectMCPMode = vi.fn()
const listMCPLogs = vi.fn()

vi.mock('@/api/auth', () => ({
    ensureMCPToken: (...a: unknown[]) => ensureMCPToken(...a),
    regenerateMCPToken: (...a: unknown[]) => regenerateMCPToken(...a),
    revealToken: (...a: unknown[]) => revealToken(...a),
    listOwnedProjects: (...a: unknown[]) => listOwnedProjects(...a),
    setProjectMCPMode: (...a: unknown[]) => setProjectMCPMode(...a),
    listMCPLogs: (...a: unknown[]) => listMCPLogs(...a),
}))

vi.mock('vue-i18n', async (importOriginal) => {
    const actual = await importOriginal<Record<string, unknown>>()
    return {
        ...actual,
        useI18n: () => ({ t: (k: string, named?: Record<string, unknown>) => (named ? `${k}:${JSON.stringify(named)}` : k) }),
    }
})

const success = vi.fn()
const error = vi.fn()
vi.mock('naive-ui', async (importOriginal) => {
    const actual = await importOriginal<Record<string, unknown>>()
    return {
        ...actual,
        useDialog: () => ({ warning: vi.fn() }),
        useMessage: () => ({ success, error, warning: vi.fn() }),
    }
})

import McpPanel from './McpPanel.vue'

const token = { id: 7, name: 'MCP 默认令牌', scopes: '*', expire_at: '', last_used: '', revoked: 0, create_time: '' }
const projects = [
    { id: 1, title: '项目甲', description: '', version: '', type: '', mcp_mode: 0 },
    { id: 2, title: '项目乙', description: '', version: '', type: '', mcp_mode: 1 },
    { id: 3, title: '项目丙', description: '', version: '', type: '', mcp_mode: 2 },
]

function tokenInput(w: ReturnType<typeof mount>) {
    return w.find('[data-testid="mcp.token-input"] input')
}

describe('McpPanel', () => {
    beforeEach(() => {
        vi.clearAllMocks()
        ensureMCPToken.mockResolvedValue({ code: 200, msg: '', data: { token: 'pat_initial', info: token } })
        regenerateMCPToken.mockResolvedValue({ code: 200, msg: '', data: { token: 'pat_regen', info: { ...token, id: 8 } } })
        revealToken.mockResolvedValue({ code: 200, msg: '', data: { token: 'pat_secret123' } })
        listOwnedProjects.mockResolvedValue({ code: 200, msg: '', data: projects })
        setProjectMCPMode.mockResolvedValue({ code: 200, msg: '', data: { ...projects[0], mcp_mode: 1 } })
        listMCPLogs.mockResolvedValue({
            code: 200,
            msg: '',
            data: {
                items: [
                    { id: 1, user_id: 2, token_id: 7, tool_name: 'list_apis', group_name: 'read', ok: 1, is_readonly: 1, duration_ms: 12, create_time: '2026-12-28T10:00:00Z' },
                ],
                total: 1,
                pageNum: 1,
                pageSize: 10,
                pageTotal: 1,
            },
        })
    })

    it('加载默认 MCP 令牌到输入框，并加载负责的项目与调用记录', async () => {
        const w = mount(McpPanel)
        await flushPromises()
        expect(ensureMCPToken).toHaveBeenCalled()
        expect((tokenInput(w).element as HTMLInputElement).value).toBe('pat_initial')
        expect(w.text()).toContain('项目甲')
        expect(w.text()).toContain('list_apis')
        w.unmount()
    })

    // 回归：重新打开面板时 ensure 只返回 info（无明文），应自动走 reveal 回填，不能把输入框清空。
    it('ensure 无明文时自动解密回填令牌（重新打开面板不清空）', async () => {
        ensureMCPToken.mockResolvedValue({ code: 200, msg: '', data: { token: '', info: token } })
        revealToken.mockResolvedValue({ code: 200, msg: '', data: { token: 'pat_existing_0001' } })
        const w = mount(McpPanel)
        await flushPromises()
        expect(ensureMCPToken).toHaveBeenCalled()
        expect(revealToken).toHaveBeenCalledWith(7)
        expect((tokenInput(w).element as HTMLInputElement).value).toBe('pat_existing_0001')
        // 示例里也应带上回填的令牌
        expect(w.find('[data-testid="mcp.example"]').text()).toContain('Bearer pat_existing_0001')
        w.unmount()
    })

    it('眼睛图标切换输入框明文/密文', async () => {
        const w = mount(McpPanel)
        await flushPromises()
        // 首次 ensure 带明文，输入框初始为明文
        expect(tokenInput(w).attributes('type')).toBe('text')
        await w.find('[data-testid="mcp.reveal"]').trigger('click')
        expect(tokenInput(w).attributes('type')).toBe('password')
        await w.find('[data-testid="mcp.reveal"]').trigger('click')
        await flushPromises()
        expect(tokenInput(w).attributes('type')).toBe('text')
        expect((tokenInput(w).element as HTMLInputElement).value).toBe('pat_initial')
        w.unmount()
    })

    it('点生成按钮调用重新生成接口并填入新令牌', async () => {
        const w = mount(McpPanel)
        await flushPromises()
        await w.find('[data-testid="mcp.generate"]').trigger('click')
        await flushPromises()
        expect(regenerateMCPToken).toHaveBeenCalledTimes(1)
        expect((tokenInput(w).element as HTMLInputElement).value).toBe('pat_regen')
        w.unmount()
    })

    it('手动输入令牌后配置示例随之更新并带 JSON 着色，一键复制写入剪贴板', async () => {
        const writeText = vi.fn().mockResolvedValue(undefined)
        Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
        const w = mount(McpPanel)
        await flushPromises()
        const input = w.findAllComponents(NInput).find((c) => c.attributes('data-testid') === 'mcp.token-input')
        input!.vm.$emit('update:value', 'pat_manual_xxx')
        await flushPromises()
        const example = w.find('[data-testid="mcp.example"]')
        expect(example.find('.jk').exists()).toBe(true)
        expect(example.find('.js').exists()).toBe(true)
        expect(example.text()).toContain('Bearer pat_manual_xxx')
        await w.find('[data-testid="mcp.copy-example"]').trigger('click')
        await flushPromises()
        expect(writeText.mock.calls[0][0]).toContain('Bearer pat_manual_xxx')
        expect(success).toHaveBeenCalled()
        w.unmount()
    })

    it('眼睛显示时若输入框为空会向服务端解密', async () => {
        const w = mount(McpPanel)
        await flushPromises()
        // 模拟输入框被清空后隐藏再显示
        const comp = w.findAllComponents(NInput).find((c) => c.attributes('data-testid') === 'mcp.token-input')
        comp!.vm.$emit('update:value', '')
        await flushPromises()
        await w.find('[data-testid="mcp.reveal"]').trigger('click') // 隐藏
        await w.find('[data-testid="mcp.reveal"]').trigger('click') // 显示 → 解密
        await flushPromises()
        expect(revealToken).toHaveBeenCalledWith(7)
        expect((tokenInput(w).element as HTMLInputElement).value).toBe('pat_secret123')
        w.unmount()
    })

    it('主开关：开启=读写，关闭=只读；关闭该项目 MCP 开关设置 mcp_mode=2', async () => {
        const w = mount(McpPanel)
        await flushPromises()
        const switches = w.findAllComponents(NSwitch)
        // 项目行按顺序排：项目甲(读写 0) switch0=主开关, switch1=关闭开关；项目乙(只读1) switch2, switch3；项目丙(关闭2) switch4, switch5
        // 1) 项目甲主开关 开->关 → 只读(1)
        switches[0].vm.$emit('update:value', false)
        await flushPromises()
        expect(setProjectMCPMode).toHaveBeenLastCalledWith({ project_id: 1, mcp_mode: 1 })
        // 2) 项目甲“关闭该项目 MCP”开 → 关闭(2)
        switches[1].vm.$emit('update:value', true)
        await flushPromises()
        expect(setProjectMCPMode).toHaveBeenLastCalledWith({ project_id: 1, mcp_mode: 2 })
        // 3) 项目乙(只读)主开关开 → 读写(0)
        switches[2].vm.$emit('update:value', true)
        await flushPromises()
        expect(setProjectMCPMode).toHaveBeenLastCalledWith({ project_id: 2, mcp_mode: 0 })
        // 4) 项目乙“关闭该项目 MCP”关 -> 只读(1)
        switches[3].vm.$emit('update:value', true)
        await flushPromises()
        expect(setProjectMCPMode).toHaveBeenLastCalledWith({ project_id: 2, mcp_mode: 2 })
        // 5) 项目丙关闭态：主开关 disabled，关闭开关关 -> 只读(1)
        switches[5].vm.$emit('update:value', false)
        await flushPromises()
        expect(setProjectMCPMode).toHaveBeenLastCalledWith({ project_id: 3, mcp_mode: 1 })
        w.unmount()
    })
})
