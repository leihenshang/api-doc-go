// MCP 接入配置示例生成：把当前站点地址与令牌拼成 AI 客户端可直接粘贴的 JSON。
// 保持与 README 的 `mcpServers` 结构一致；令牌为空时留占位符，提示用户先创建/显示令牌。

/** 示例使用的 MCP 服务名（对应 `mcpServers` 的键）。 */
export const MCP_SERVER_KEY = 'api-doc-go'

/** 生成 `/mcp` 端点地址：以当前访问源拼出完整 URL。 */
export function mcpEndpoint(origin: string): string {
    const base = origin.replace(/\/+$/, '')
    return `${base}/mcp`
}

/** 生成可一键复制的 MCP 客户端配置示例（JSON 文本，2 空格缩进）。 */
export function mcpConfigExample(origin: string, token: string): string {
    const raw = token.trim()
    const t = raw ? `Bearer ${raw}` : 'Bearer pat_你的MCP令牌'
    return JSON.stringify(
        {
            mcpServers: {
                [MCP_SERVER_KEY]: {
                    type: 'http',
                    url: mcpEndpoint(origin),
                    headers: { Authorization: t },
                },
            },
        },
        null,
        2,
    )
}
