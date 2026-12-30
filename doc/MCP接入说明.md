# MCP（AI 工具调用）

Web 服务提供 MCP（Model Context Protocol）端点 `POST /mcp`，AI 工具可经 JSON-RPC 2.0 读写本平台业务数据。
**权限完全复用现有体系**：调用者身份来自令牌所属用户，每个工具都以该身份调用 service，受项目权限位约束；
用户管理、权限管理、系统设置、PAT/令牌管理等平台管理功能**不开放**（不在工具列表中）。

## 接入步骤

1. 在 Web「个人中心 → MCP」：令牌是一个输入框，面板自动确保一枚默认 MCP 令牌（作用域 `*`，每人默认只有一枚）并填入，也可手动输入自己的令牌或点「生成」重新生成；眼睛图标切换明文/密文；下方配置示例带 JSON 着色，可一键复制。
2. 客户端配置示例：

```json
{
  "mcpServers": {
    "api-doc-go": {
      "type": "http",
      "url": "http://localhost:9090/mcp",
      "headers": { "Authorization": "Bearer pat_你的MCP令牌" }
    }
  }
}
```

## 安全边界

- `/mcp` 只接受带 `mcp` 作用域的 PAT（JWT 登录态与 `sync` 令牌均不可）。
- 带 `Origin` 的浏览器请求需在 `MCP_ORIGINS` 白名单内。
- 仅 `sync`/`all` 作用域的令牌才可访问普通 REST 接口，`mcp` 令牌不能反向调用管理类 REST。
- 敏感变量只返回掩码（不提供明文回显），所有工具按调用者对项目的 `query/create/update/delete` 权限位校验，非成员与只读成员写一律 `FORBIDDEN`。
- 判定顺序为「权限优先、项目模式其次」：非成员/权限不足先得到 `FORBIDDEN`，不会先暴露项目的 `READ_ONLY` 状态。
- 跨项目归属受校验：`group_id` / `p_id` / 变量 `api_id` / `env_id` 必须属于目标项目（否则 `INVALID_ARG`）；接口与变量不可经更新接口迁移到其它项目。

## 项目级访问权限

在「个人中心 → MCP」按「我负责的项目」设置（`project.mcp_mode`，仅项目负责人/管理员可改）：主开关默认开启=读写、关闭=只读；另可打开「关闭该项目 MCP」整体停用（读写工具均返回 `READ_ONLY`）。权限不再挂在令牌上。

## 调用记录

每次 `tools/call`（含被只读拒绝的调用）写入一条 `mcp_call_log` 摘要（工具名、分组、结果、耗时，不含参数与返回值），在「个人中心 → MCP」查看与过滤。

## 工具清单

`tools/list` 可查：项目与分组读取、接口/文档读取与检索、变量与环境的读取/维护、字段映射维护、OpenAPI 导出等；删除类工具带 `destructiveHint` 注解。

接口契约见 [`api_docs/mcp/`](api_docs/mcp/)。
