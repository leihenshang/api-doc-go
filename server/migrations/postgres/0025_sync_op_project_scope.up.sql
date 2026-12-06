-- 0025_sync_op_project_scope：同步幂等键按项目隔离。
-- 原先 op_id 是全局主键，跨项目复用同一客户端 UID/op_id 会命中错误的缓存。
ALTER TABLE "sync_op" DROP CONSTRAINT IF EXISTS "sync_op_pkey";
ALTER TABLE "sync_op" ADD CONSTRAINT "sync_op_pkey" PRIMARY KEY ("project_id", "op_id");
