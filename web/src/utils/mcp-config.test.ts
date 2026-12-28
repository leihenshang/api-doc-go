// MCP 配置示例：端点拼接与 JSON 结构（与 README 的 mcpServers 示例保持同一契约）。
import { describe, expect, it } from 'vitest'
import { MCP_SERVER_KEY, mcpConfigExample, mcpEndpoint } from './mcp-config'

describe('mcpEndpoint', () => {
    it('拼接 /mcp 并去掉多余的尾斜杠', () => {
        expect(mcpEndpoint('http://localhost:9090')).toBe('http://localhost:9090/mcp')
        expect(mcpEndpoint('https://doc.example.com/')).toBe('https://doc.example.com/mcp')
        expect(mcpEndpoint('https://doc.example.com///')).toBe('https://doc.example.com/mcp')
    })
})

describe('mcpConfigExample', () => {
    it('带令牌时直接写入 Authorization', () => {
        const text = mcpConfigExample('http://localhost:9090', 'pat_abc123')
        const obj = JSON.parse(text) as {
            mcpServers: Record<string, { type: string; url: string; headers: { Authorization: string } }>
        }
        const srv = obj.mcpServers[MCP_SERVER_KEY]
        expect(srv.type).toBe('http')
        expect(srv.url).toBe('http://localhost:9090/mcp')
        expect(srv.headers.Authorization).toBe('Bearer pat_abc123')
    })

    it('令牌为空时留可读占位符，避免产出缺头部的配置', () => {
        const text = mcpConfigExample('http://localhost:9090', '  ')
        const obj = JSON.parse(text) as {
            mcpServers: Record<string, { headers: { Authorization: string } }>
        }
        expect(obj.mcpServers[MCP_SERVER_KEY].headers.Authorization).toContain('pat_')
    })

    it('输出为带缩进的多行 JSON，便于直接阅读粘贴', () => {
        const text = mcpConfigExample('http://localhost:9090', 'pat_abc123')
        expect(text).toContain('\n')
        expect(text).toContain('"mcpServers"')
    })
})
