-- 0029_variable_group：分组级变量（scope=3）——variable 表新增 group_id 与分组唯一索引。
-- 同时调整解析优先级为「请求级 > 分组级（近者优先）> 项目级(通用 env_id=0) > 项目级(当前环境)」。
-- uk_variable_key 只约束非分组变量（scope<>3）；分组变量由 uk_variable_group_key(group_id,name) 约束，
-- 否则不同分组下的同名变量会撞 (scope,project_id,api_id,env_id,name)。
-- 等价 PostgreSQL 版 migrations/postgres/0029_variable_group.up.sql。
ALTER TABLE `variable` ADD COLUMN `group_id` integer NOT NULL DEFAULT 0;
DROP INDEX IF EXISTS `uk_variable_key`;
CREATE UNIQUE INDEX `uk_variable_key` ON `variable`(`scope`,`project_id`,`api_id`,`env_id`,`name`) WHERE `is_deleted` = 0 AND `scope` <> 3;
CREATE UNIQUE INDEX `uk_variable_group_key` ON `variable`(`group_id`,`name`) WHERE `is_deleted` = 0 AND `scope` = 3;
CREATE INDEX `idx_variable_group` ON `variable`(`group_id`);
