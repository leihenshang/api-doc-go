-- 回退到全局 op_id 主键；跨项目重复的 op 只保留最早一行（回退会丢失项目隔离信息）。
DELETE FROM sync_op
WHERE rowid NOT IN (SELECT MIN(rowid) FROM sync_op GROUP BY op_id);
CREATE TABLE sync_op_global (
    op_id VARCHAR(64) PRIMARY KEY,
    project_id BIGINT NOT NULL,
    status VARCHAR(20) NOT NULL,
    item_rev BIGINT NOT NULL DEFAULT 0,
    reason VARCHAR(200) NOT NULL DEFAULT '',
    create_time DATETIME
);
INSERT INTO sync_op_global (op_id, project_id, status, item_rev, reason, create_time)
SELECT op_id, project_id, status, item_rev, reason, create_time FROM sync_op;
DROP TABLE sync_op;
ALTER TABLE sync_op_global RENAME TO sync_op;
CREATE INDEX IF NOT EXISTS idx_sync_op_project_id ON sync_op(project_id);
