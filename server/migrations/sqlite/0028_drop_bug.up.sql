-- 0028_drop_bug：移除「备忘清单」功能（bug / bug_assign 两张表）。
-- 功能整体删除：接口、服务、仓储、Web 页面与同步均不再涉及这两张表。
-- 等价 PostgreSQL 版 migrations/postgres/0028_drop_bug.up.sql。
DROP TABLE IF EXISTS `bug_assign`;
DROP TABLE IF EXISTS `bug`;
