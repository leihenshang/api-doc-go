-- 0031 回滚：恢复 api.script_vars 旧列（仅结构回滚，历史数据不还原）。
ALTER TABLE `api` ADD COLUMN `script_vars` text NOT NULL DEFAULT '';
