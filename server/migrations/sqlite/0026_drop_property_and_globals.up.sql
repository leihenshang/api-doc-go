-- 0026_drop_property_and_globals：移除「公共属性（标签字典）」与「应用级全局变量」。
--
-- ① property 表：标签字典功能整体删除（含 tag / tag_name / description）。
-- ② variable 表里 scope=3（全局变量，project_id=0）的残留行一并清理；
--    变量只保留 1 请求级 / 2 项目级。
-- 等价 PostgreSQL 版 migrations/postgres/0026_drop_property_and_globals.up.sql。
DROP TABLE IF EXISTS `property`;
DELETE FROM `variable` WHERE `scope` = 3;
