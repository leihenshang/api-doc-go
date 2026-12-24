-- 0030 回滚：移除变量级联删除标记。
ALTER TABLE `variable` DROP COLUMN `delete_cascade`;
