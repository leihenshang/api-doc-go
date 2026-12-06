-- 回退到全局 op_id 主键；跨项目重复的 op 只保留最早一行。
DELETE FROM "sync_op" a
USING "sync_op" b
WHERE a.op_id = b.op_id AND a.ctid > b.ctid;
ALTER TABLE "sync_op" DROP CONSTRAINT IF EXISTS "sync_op_pkey";
ALTER TABLE "sync_op" ADD CONSTRAINT "sync_op_pkey" PRIMARY KEY ("op_id");
