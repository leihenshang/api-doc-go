-- 0028 回滚：重建备忘清单两张表（结构同 0001_init + 0006 的 is_top 列，后续 0006 回滚会再删列）。
CREATE TABLE "bug" (
  "id" bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  "is_deleted" smallint NOT NULL DEFAULT 0,
  "create_time" timestamptz, "update_time" timestamptz,
  "project_id" bigint NOT NULL, "to_user_id" bigint NOT NULL DEFAULT 0,
  "title" text NOT NULL, "content" text NOT NULL, "comment" text,
  "status" smallint NOT NULL DEFAULT 1, "level" smallint NOT NULL DEFAULT 1,
  "is_top" smallint NOT NULL DEFAULT 0
);
CREATE INDEX "idx_bug_project_id" ON "bug"("project_id");

CREATE TABLE "bug_assign" (
  "id" bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  "is_deleted" smallint NOT NULL DEFAULT 0,
  "create_time" timestamptz, "update_time" timestamptz,
  "bug_id" bigint NOT NULL, "from_user_id" bigint NOT NULL DEFAULT 0,
  "to_user_id" bigint NOT NULL DEFAULT 0, "comment" text,
  "status" smallint NOT NULL DEFAULT 1
);
CREATE INDEX "idx_bug_assign_bug_id" ON "bug_assign"("bug_id");
