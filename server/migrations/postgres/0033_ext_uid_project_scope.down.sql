-- 0033 回滚：恢复全库唯一的 ext_uid 索引。
DROP INDEX IF EXISTS "uk_api_project_ext_uid";
DROP INDEX IF EXISTS "uk_group_project_ext_uid";
DROP INDEX IF EXISTS "uk_doc_project_ext_uid";
DROP INDEX IF EXISTS "uk_api_sample_project_ext_uid";
DROP INDEX IF EXISTS "uk_var_env_project_ext_uid";
DROP INDEX IF EXISTS "uk_variable_project_ext_uid";
DROP INDEX IF EXISTS "uk_field_mapping_project_ext_uid";

CREATE UNIQUE INDEX IF NOT EXISTS "uk_api_ext_uid" ON "api"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_group_ext_uid" ON "group"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_doc_ext_uid" ON "doc"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_api_sample_ext_uid" ON "api_return_sample"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_var_env_ext_uid" ON "variable_env"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_variable_ext_uid" ON "variable"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_field_mapping_ext_uid" ON "field_mapping"(ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
