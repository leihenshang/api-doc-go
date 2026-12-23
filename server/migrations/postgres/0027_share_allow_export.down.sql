-- 0027 回滚：移除分享链接的导出开关。
ALTER TABLE "share_link" DROP COLUMN IF EXISTS "allow_export";
