-- 0032 回滚：移除 MCP 调用记录表与项目 MCP 访问权限列。
DROP TABLE IF EXISTS "mcp_call_log";
ALTER TABLE "project" DROP COLUMN IF EXISTS "mcp_mode";
