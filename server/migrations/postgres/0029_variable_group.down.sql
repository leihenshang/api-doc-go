-- 0029 回滚：移除分组变量的列与索引，恢复 uk_variable_key。
DROP INDEX IF EXISTS "idx_variable_group";
DROP INDEX IF EXISTS "uk_variable_group_key";
DROP INDEX IF EXISTS "uk_variable_key";
CREATE UNIQUE INDEX "uk_variable_key" ON "variable"("scope", "project_id", "api_id", "env_id", "name") WHERE "is_deleted" = 0;
ALTER TABLE "variable" DROP COLUMN "group_id";
