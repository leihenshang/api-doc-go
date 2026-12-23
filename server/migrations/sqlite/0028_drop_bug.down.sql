-- 0028 回滚：重建备忘清单两张表（结构同 0001_init + 0006 的 is_top 列，后续 0006 回滚会再删列）。
CREATE TABLE `bug` (`id` integer PRIMARY KEY AUTOINCREMENT,`is_deleted` integer NOT NULL DEFAULT 0,`create_time` datetime,`update_time` datetime,`project_id` integer NOT NULL,`to_user_id` integer NOT NULL DEFAULT 0,`title` text NOT NULL,`content` text NOT NULL,`comment` text,`status` integer NOT NULL DEFAULT 1,`level` integer NOT NULL DEFAULT 1,`is_top` integer NOT NULL DEFAULT 0);
CREATE TABLE `bug_assign` (`id` integer PRIMARY KEY AUTOINCREMENT,`is_deleted` integer NOT NULL DEFAULT 0,`create_time` datetime,`update_time` datetime,`bug_id` integer NOT NULL,`from_user_id` integer NOT NULL DEFAULT 0,`to_user_id` integer NOT NULL DEFAULT 0,`comment` text,`status` integer NOT NULL DEFAULT 1);
CREATE INDEX `idx_bug_assign_bug_id` ON `bug_assign`(`bug_id`);
CREATE INDEX `idx_bug_project_id` ON `bug`(`project_id`);
