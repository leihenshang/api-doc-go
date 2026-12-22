package repository

import (
	"context"
	"fmt"
	"time"

	"apidoc/internal/model"

	"gorm.io/gorm"
)

// AppendChange 在同一事务内落一条变更流水，并回写实体的 last_change_id。
// Postgres 对项目行加锁保证「id 分配与提交」有序（R3）；SQLite 单写天然串行。
func (r *Repository) AppendChange(tx *gorm.DB, projectID uint64, entityType, extUID, op string, actor uint64, device string) (int64, error) {
	db := tx
	if db == nil {
		db = r.db
	}
	// R3：Postgres 下对 project 行 FOR UPDATE，避免并发分配 id 乱序
	if db.Dialector.Name() == "postgres" {
		var proj model.Project
		_ = db.Raw("SELECT * FROM project WHERE id = ? FOR UPDATE", projectID).Scan(&proj).Error
	}
	e := &model.ChangeLog{
		ProjectID:  projectID,
		EntityType: entityType,
		ExtUID:     extUID,
		Op:         op,
		Actor:      actor,
		Device:     device,
	}
	if err := db.Create(e).Error; err != nil {
		return 0, err
	}
	return e.ID, nil
}

// SetLastChange 回写实体的 last_change_id。
func (r *Repository) SetLastChange(tx *gorm.DB, entityType string, id uint64, changeID int64) error {
	db := tx
	if db == nil {
		db = r.db
	}
	var col string
	switch entityType {
	case model.SyncTypeAPI:
		col = "api"
	case model.SyncTypeGroup:
		col = "group"
	case model.SyncTypeDoc:
		col = "doc"
	// 响应示例：缺此分支时 example 的 last_change_id 永不回写，
	// 客户端下次 push 会因 base_rev != 0 恒判冲突（见《代码问题分析2》B-07）。
	case model.SyncTypeExample:
		col = "api_return_sample"
	// P0-6：变量与环境同样要回写修订号，否则变量类实体同步必然冲突
	case model.SyncTypeVariable:
		col = "variable"
	case model.SyncTypeVarEnv:
		col = "variable_env"
	case model.SyncTypeFieldMapping:
		col = "field_mapping"
	default:
		// 未知实体类型必须显式报错：静默 return nil 会让调用方以为写成功，
		// 而修订号实际没落库（B-07/P0-6 两类 bug 的共同根因）。
		return fmt.Errorf("SetLastChange: 未知实体类型 %q", entityType)
	}
	return db.Table(col).Where("id = ?", id).Update("last_change_id", changeID).Error
}

// ChangeLogsByIDs 按 id 批量取变更流水（快照 revision 即 change_log.id），返回 id → 行。
// 流水已过保留期被清理时缺项，由调用方按「来源未知」处理。
func (r *Repository) ChangeLogsByIDs(ctx context.Context, ids []int64) (map[int64]model.ChangeLog, error) {
	out := make(map[int64]model.ChangeLog, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []model.ChangeLog
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, nil
}

// SyncActivityRow 同步活动查询行：change_log 为主，关联操作者用户名与 push 幂等记录。
type SyncActivityRow struct {
	ID           int64     `gorm:"column:id"`
	ProjectID    uint64    `gorm:"column:project_id"`
	EntityType   string    `gorm:"column:entity_type"`
	ExtUID       string    `gorm:"column:ext_uid"`
	Op           string    `gorm:"column:op"`
	Actor        uint64    `gorm:"column:actor"`
	Device       string    `gorm:"column:device"`
	CreateTime   time.Time `gorm:"column:create_time"`
	ActorName    string    `gorm:"column:actor_name"`
	SyncOpID     string    `gorm:"column:sync_op_id"`
	SyncOpStatus string    `gorm:"column:sync_op_status"`
}

// ListSyncActivity 按项目倒序取最近同步/变更活动。
//
// 数据源用 change_log（每次成功写入都会落一条，Web 与 sync 两个入口都覆盖）；
// actor 名称与 sync_op 用标量子查询关联，避免一对多 JOIN 把同一行流水放大成多行。
// sync_op 只在 status='ok' 时关联：conflict 的 item_rev 指向的是「旧版本流水」，
// 若不过滤会把冲突记录错误挂到上一条成功变更上。
func (r *Repository) ListSyncActivity(ctx context.Context, projectID uint64, limit int) ([]SyncActivityRow, error) {
	if limit <= 0 {
		limit = 50
	}
	var rows []SyncActivityRow
	err := r.db.WithContext(ctx).Raw(`
SELECT c.id, c.project_id, c.entity_type, c.ext_uid, c.op, c.actor, c.device, c.create_time,
       COALESCE((SELECT u.name FROM user_info u WHERE u.id = c.actor), '') AS actor_name,
       COALESCE((SELECT o.op_id FROM sync_op o
                  WHERE o.project_id = c.project_id AND o.item_rev = c.id AND o.status = 'ok'
                  ORDER BY o.create_time DESC LIMIT 1), '') AS sync_op_id,
       COALESCE((SELECT o.status FROM sync_op o
                  WHERE o.project_id = c.project_id AND o.item_rev = c.id AND o.status = 'ok'
                  ORDER BY o.create_time DESC LIMIT 1), '') AS sync_op_status
FROM change_log c
WHERE c.project_id = ?
ORDER BY c.id DESC
LIMIT ?`, projectID, limit).Scan(&rows).Error
	return rows, err
}

// LatestChangeID 项目当前游标（change_log 最大 id）。
func (r *Repository) LatestChangeID(ctx context.Context, projectID uint64) (int64, error) {
	var id int64
	err := r.db.WithContext(ctx).Model(&model.ChangeLog{}).
		Where("project_id = ?", projectID).
		Select("COALESCE(MAX(id), 0)").Scan(&id).Error
	return id, err
}

// LatestGlobalChangeID 全局变量（project_id=0）的最新变更 id。
//
// 全局变量不属于任何项目，不推进项目游标；但客户端要靠它判断「项目没变、全局变量变了」，
// 否则管理员改了全局变量，客户端要等项目产生其它变更才会更新（两端取值不一致）。
func (r *Repository) LatestGlobalChangeID(ctx context.Context) (int64, error) {
	var id int64
	err := r.db.WithContext(ctx).Model(&model.ChangeLog{}).
		Where("project_id = 0").
		Select("COALESCE(MAX(id), 0)").Scan(&id).Error
	return id, err
}

// CountChangesBetween 统计 (after, upTo] 区间内的变更流水条数（项目游标只增不减，
// 用上界对齐同一次 State 返回的 cursor，避免与并发写入抢跑）。
func (r *Repository) CountChangesBetween(ctx context.Context, projectID uint64, after, upTo int64) (int, error) {
	if upTo <= after {
		return 0, nil
	}
	var n int64
	err := r.db.WithContext(ctx).Model(&model.ChangeLog{}).
		Where("project_id = ? AND id > ? AND id <= ?", projectID, after, upTo).
		Count(&n).Error
	return int(n), err
}

// OldestChangeID 流水窗口下界（gap 判定用）。
func (r *Repository) OldestChangeID(ctx context.Context, projectID uint64) (int64, error) {
	var id int64
	err := r.db.WithContext(ctx).Model(&model.ChangeLog{}).
		Where("project_id = ?", projectID).
		Select("COALESCE(MIN(id), 0)").Scan(&id).Error
	return id, err
}

// ChangesSince 增量取流水（id > since，升序，limit 条）。
func (r *Repository) ChangesSince(ctx context.Context, projectID uint64, since int64, limit int) ([]model.ChangeLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	var out []model.ChangeLog
	err := r.db.WithContext(ctx).
		Where("project_id = ? AND id > ?", projectID, since).
		Order("id ASC").Limit(limit).
		Find(&out).Error
	return out, err
}

// GetSyncOp 幂等查询。
func (r *Repository) GetSyncOp(ctx context.Context, projectID uint64, opID string) (*model.SyncOp, error) {
	var e model.SyncOp
	err := r.db.WithContext(ctx).Where("project_id = ? AND op_id = ?", projectID, opID).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// SaveSyncOp 记录 push 结果（幂等）。
func (r *Repository) SaveSyncOp(ctx context.Context, e *model.SyncOp) error {
	return r.db.WithContext(ctx).Create(e).Error
}

// FindByExtUID 按客户端 uid 查条目（含软删，用于 tombstone 判定）。
func (r *Repository) FindApiByExtUID(ctx context.Context, projectID uint64, extUID string) (*model.Api, error) {
	var e model.Api
	err := r.db.WithContext(ctx).Where("project_id = ? AND ext_uid = ?", projectID, extUID).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// FindGroupByExtUID 按客户端 uid 查分组。
func (r *Repository) FindGroupByExtUID(ctx context.Context, projectID uint64, extUID string) (*model.Group, error) {
	var e model.Group
	err := r.db.WithContext(ctx).Where("project_id = ? AND ext_uid = ?", projectID, extUID).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// FindDocByExtUID 按客户端 uid 查文档。
func (r *Repository) FindDocByExtUID(ctx context.Context, projectID uint64, extUID string) (*model.Doc, error) {
	var e model.Doc
	err := r.db.WithContext(ctx).Where("project_id = ? AND ext_uid = ?", projectID, extUID).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ListGroupsAll 含软删（snapshot/changes 应用用）。
func (r *Repository) ListGroupsAll(ctx context.Context, projectID uint64) ([]model.Group, error) {
	var out []model.Group
	err := r.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id").Find(&out).Error
	return out, err
}

// ListApisAll 含软删。
func (r *Repository) ListApisAll(ctx context.Context, projectID uint64) ([]model.Api, error) {
	var out []model.Api
	err := r.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id").Find(&out).Error
	return out, err
}

// ListDocsAll 含软删。
func (r *Repository) ListDocsAll(ctx context.Context, projectID uint64) ([]model.Doc, error) {
	var out []model.Doc
	err := r.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id").Find(&out).Error
	return out, err
}

// GetProjectAny 含软删/写开关读取。
func (r *Repository) GetProjectAny(ctx context.Context, id uint64) (*model.Project, error) {
	var e model.Project
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// CleanupChangeLog 保留 ≥90 天或 ≥10 万条（取大），返回删除行数。
func (r *Repository) CleanupChangeLog(ctx context.Context) (int64, error) {
	cutoff := time.Now().AddDate(0, 0, -90)
	var cnt int64
	if err := r.db.WithContext(ctx).Model(&model.ChangeLog{}).Count(&cnt).Error; err != nil {
		return 0, err
	}
	if cnt <= 100_000 {
		return 0, nil
	}
	// 超出 10 万时，裁掉 90 天前且不在「最新 10 万」内的
	var keepMin int64
	if err := r.db.WithContext(ctx).Model(&model.ChangeLog{}).
		Order("id DESC").Limit(1).Offset(99_999).
		Select("id").Scan(&keepMin).Error; err != nil {
		return 0, err
	}
	res := r.db.WithContext(ctx).
		Where("create_time < ? AND id < ?", cutoff, keepMin).
		Delete(&model.ChangeLog{})
	return res.RowsAffected, res.Error
}

// ---- PAT ----

// CreateUserToken 落一条 PAT。
func (r *Repository) CreateUserToken(ctx context.Context, e *model.UserToken) error {
	return r.db.WithContext(ctx).Create(e).Error
}

// ListUserTokens 我的令牌。
func (r *Repository) ListUserTokens(ctx context.Context, userID uint64) ([]model.UserToken, error) {
	var out []model.UserToken
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("id DESC").Find(&out).Error
	return out, err
}

// GetUserTokenByHash 按 hash 取令牌。
func (r *Repository) GetUserTokenByHash(ctx context.Context, hash string) (*model.UserToken, error) {
	var e model.UserToken
	err := r.db.WithContext(ctx).Where("token_hash = ?", hash).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// UpdateUserTokenHash 改写令牌摘要（旧纯 sha256 记录升级为 HMAC 时用）。
func (r *Repository) UpdateUserTokenHash(ctx context.Context, id uint64, hash string) error {
	return r.db.WithContext(ctx).Model(&model.UserToken{}).Where("id = ?", id).
		Update("token_hash", hash).Error
}

// TouchUserToken 更新最后使用时间。
func (r *Repository) TouchUserToken(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Model(&model.UserToken{}).Where("id = ?", id).
		Update("last_used", time.Now()).Error
}

// GetUserTokenByID 取本人某条令牌（含密文）。
func (r *Repository) GetUserTokenByID(ctx context.Context, userID, id uint64) (*model.UserToken, error) {
	var e model.UserToken
	err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// DeleteUserToken 删除（物理删除，不可恢复）。
func (r *Repository) DeleteUserToken(ctx context.Context, userID, id uint64) error {
	return r.db.WithContext(ctx).Unscoped().
		Where("id = ? AND user_id = ?", id, userID).
		Delete(&model.UserToken{}).Error
}

// ---- 变量类同步（S16）：ext_uid 查找与全量列举（含软删行，快照需带 Deleted 标记）----

// FindVarEnvByExtUID 按同步 uid 查环境（含软删行）。
func (r *Repository) FindVarEnvByExtUID(ctx context.Context, projectID uint64, extUID string) (*model.VariableEnv, error) {
	var e model.VariableEnv
	err := r.db.WithContext(ctx).Where("project_id = ? AND ext_uid = ?", projectID, extUID).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// FindVariableByExtUID 按同步 uid 查变量（含软删行）。
// 全局变量（scope=3, project_id=0）跨项目共享，按 uid 也能查到，供同步删除/冲突定位。
func (r *Repository) FindVariableByExtUID(ctx context.Context, projectID uint64, extUID string) (*model.Variable, error) {
	var e model.Variable
	err := r.db.WithContext(ctx).
		Where("ext_uid = ? AND (project_id = ? OR (project_id = 0 AND scope = ?))", extUID, projectID, model.VarScopeGlobal).
		First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ListGlobalVariablesAll 列出全部全局变量（含软删行），供同步下发删除 tombstone。
func (r *Repository) ListGlobalVariablesAll(ctx context.Context) ([]model.Variable, error) {
	var out []model.Variable
	err := r.db.WithContext(ctx).Where("scope = ?", model.VarScopeGlobal).Order("id").Find(&out).Error
	return out, err
}

// ListVarEnvsAll 列出项目全部环境（含软删行），按 id 稳定排序。
func (r *Repository) ListVarEnvsAll(ctx context.Context, projectID uint64) ([]model.VariableEnv, error) {
	var out []model.VariableEnv
	err := r.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id").Find(&out).Error
	return out, err
}

// ListVariablesAll 列出项目全部变量（含软删行），按 id 稳定排序。
func (r *Repository) ListVariablesAll(ctx context.Context, projectID uint64) ([]model.Variable, error) {
	var out []model.Variable
	err := r.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id").Find(&out).Error
	return out, err
}
