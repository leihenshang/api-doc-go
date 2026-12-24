-- 0030_variable_cascade_delete：记录变量是否随父级（接口/分组）级联软删。
-- 回收站恢复接口/分组时只还原级联删除的变量，不复活用户此前手工删除的变量。
ALTER TABLE "variable" ADD COLUMN "delete_cascade" smallint NOT NULL DEFAULT 0;
