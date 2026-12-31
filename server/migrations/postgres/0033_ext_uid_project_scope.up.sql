-- 0033_ext_uid_project_scope：与 SQLite 版等价，ext_uid 唯一索引按 (project_id, ext_uid) 隔离。
DROP INDEX IF EXISTS "uk_api_ext_uid";
DROP INDEX IF EXISTS "uk_group_ext_uid";
DROP INDEX IF EXISTS "uk_doc_ext_uid";
DROP INDEX IF EXISTS "uk_api_sample_ext_uid";
DROP INDEX IF EXISTS "uk_var_env_ext_uid";
DROP INDEX IF EXISTS "uk_variable_ext_uid";
DROP INDEX IF EXISTS "uk_field_mapping_ext_uid";

CREATE UNIQUE INDEX IF NOT EXISTS "uk_api_project_ext_uid" ON "api"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_group_project_ext_uid" ON "group"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_doc_project_ext_uid" ON "doc"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_api_sample_project_ext_uid" ON "api_return_sample"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_var_env_project_ext_uid" ON "variable_env"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_variable_project_ext_uid" ON "variable"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
CREATE UNIQUE INDEX IF NOT EXISTS "uk_field_mapping_project_ext_uid" ON "field_mapping"(project_id, ext_uid) WHERE is_deleted = 0 AND ext_uid <> '';
