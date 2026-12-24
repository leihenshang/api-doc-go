-- 0031_drop_api_script_vars：请求级变量统一到 variable 表（scope=1 + api_id），
-- 删除 api.script_vars 旧列（不再作为变量通道）。
ALTER TABLE "api" DROP COLUMN IF EXISTS "script_vars";
