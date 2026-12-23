-- 0027_share_allow_export：分享链接新增「允许访客导出 Markdown」开关。
-- allow_export：0 禁止（缺省）/ 1 允许只读分享页把接口与文档导出为 Markdown。
-- 等价 PostgreSQL 版 migrations/postgres/0027_share_allow_export.up.sql。
ALTER TABLE `share_link` ADD COLUMN `allow_export` integer NOT NULL DEFAULT 0;
