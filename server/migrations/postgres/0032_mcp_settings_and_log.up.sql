-- 0032_mcp_settings_and_log：MCP 项目访问权限与调用记录。
-- 与 SQLite 版 migrations/sqlite/0032_mcp_settings_and_log.up.sql 等价。
ALTER TABLE "project" ADD COLUMN IF NOT EXISTS "mcp_mode" smallint NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS "mcp_call_log" (
  "id" bigserial PRIMARY KEY,
  "user_id" bigint NOT NULL DEFAULT 0,
  "token_id" bigint NOT NULL DEFAULT 0,
  "tool_name" varchar(100) NOT NULL DEFAULT '',
  "group_name" varchar(20) NOT NULL DEFAULT '',
  "ok" smallint NOT NULL DEFAULT 0,
  "is_readonly" smallint NOT NULL DEFAULT 0,
  "duration_ms" bigint NOT NULL DEFAULT 0,
  "create_time" timestamptz
);
CREATE INDEX IF NOT EXISTS "idx_mcp_call_log_user_id" ON "mcp_call_log"("user_id");
CREATE INDEX IF NOT EXISTS "idx_mcp_call_log_token_id" ON "mcp_call_log"("token_id");
