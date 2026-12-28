-- 0032_mcp_settings_and_log：MCP 项目访问权限与调用记录。
-- 一、项目级 MCP 访问权限（project.mcp_mode）：0=读写（默认）、1=只读、2=关闭；
--     由项目负责人（拥有者）在 MCP 面板按项目配置：
--     - 只读：写入工具被拒（READ_ONLY），读工具正常；
--     - 关闭：读写工具均被拒（READ_ONLY）。
ALTER TABLE project ADD COLUMN mcp_mode SMALLINT NOT NULL DEFAULT 0;

-- 二、MCP 调用记录（mcp_call_log）：每次 /mcp 请求（含协议方法与工具调用）的审计摘要。
CREATE TABLE IF NOT EXISTS mcp_call_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL DEFAULT 0,
    token_id BIGINT NOT NULL DEFAULT 0,
    tool_name VARCHAR(100) NOT NULL DEFAULT '',
    group_name VARCHAR(20) NOT NULL DEFAULT '',
    ok SMALLINT NOT NULL DEFAULT 0,
    is_readonly SMALLINT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    create_time DATETIME
);
CREATE INDEX IF NOT EXISTS idx_mcp_call_log_user_id ON mcp_call_log(user_id);
CREATE INDEX IF NOT EXISTS idx_mcp_call_log_token_id ON mcp_call_log(token_id);
