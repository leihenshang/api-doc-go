-- 0025_sync_op_project_scope：同步幂等键按项目隔离。
-- 原先 op_id 是全局主键，两个项目推送同一客户端 UID/op_id 时，
-- 后一个项目会命中前一个项目的「已处理」缓存，接口返回 ok 却没有落库。
CREATE TABLE sync_op_scoped (
    op_id VARCHAR(64) NOT NULL,
    project_id BIGINT NOT NULL,
    status VARCHAR(20) NOT NULL,
    item_rev BIGINT NOT NULL DEFAULT 0,
    reason VARCHAR(200) NOT NULL DEFAULT '',
    create_time DATETIME,
    PRIMARY KEY (project_id, op_id)
);
INSERT INTO sync_op_scoped (op_id, project_id, status, item_rev, reason, create_time)
SELECT op_id, project_id, status, item_rev, reason, create_time FROM sync_op;
DROP TABLE sync_op;
ALTER TABLE sync_op_scoped RENAME TO sync_op;
CREATE INDEX IF NOT EXISTS idx_sync_op_project_id ON sync_op(project_id);
