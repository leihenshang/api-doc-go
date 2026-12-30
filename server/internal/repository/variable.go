package repository

import (
	"context"
	"time"

	"apidoc/internal/model"

	"gorm.io/gorm"
)

// ================= 环境 =================

func (r *Repository) CreateVariableEnv(ctx context.Context, v *model.VariableEnv) error {
	return gmCreate(ctx, r.db, v)
}
func (r *Repository) GetVariableEnv(ctx context.Context, id uint64) (*model.VariableEnv, error) {
	return getActive[model.VariableEnv](ctx, r.db, id)
}
func (r *Repository) UpdateVariableEnv(ctx context.Context, v *model.VariableEnv) error {
	return gmSave(ctx, r.db, v)
}
func (r *Repository) DeleteVariableEnv(ctx context.Context, id uint64) error {
	// 审核 H-10：环境改软删除（tombstone），否则同步无法区分「已删除」与「不属于本项目」。
	return gmSoftDelete[model.VariableEnv](ctx, r.db, id)
}

// PurgeDeletedVariableEnvs 物理清理软删超过截止时间的环境（审核 H-10，job/cleanup 调用）。
func (r *Repository) PurgeDeletedVariableEnvs(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("is_deleted = 1 AND update_time < ?", before).
		Delete(&model.VariableEnv{})
	return res.RowsAffected, res.Error
}

// ListVariableEnvs 返回项目下的环境，默认环境优先，其次按 priority/id。
func (r *Repository) ListVariableEnvs(ctx context.Context, projectID uint64) ([]model.VariableEnv, error) {
	var items []model.VariableEnv
	err := r.active(ctx).Where("project_id = ?", projectID).
		Order("is_default DESC, priority ASC, id ASC").Find(&items).Error
	return items, err
}

// VariableEnvTaken 判断项目内是否已存在同名未删除环境；excludeID 用于排除自身。
func (r *Repository) VariableEnvTaken(ctx context.Context, projectID uint64, name string, excludeID uint64) (bool, error) {
	db := r.active(ctx).Model(&model.VariableEnv{}).Where("project_id = ? AND name = ?", projectID, name)
	if excludeID > 0 {
		db = db.Where("id <> ?", excludeID)
	}
	var count int64
	if err := db.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// CountVariableEnvs 统计项目下的环境数量（首个环境自动置为默认）。
func (r *Repository) CountVariableEnvs(ctx context.Context, projectID uint64) (int64, error) {
	return gmCount[model.VariableEnv](r.active(ctx).Where("project_id = ?", projectID))
}

// ClearVariableEnvDefault 清除项目内其它环境的默认标记（exceptID 为即将成为默认的环境）。
func (r *Repository) ClearVariableEnvDefault(ctx context.Context, projectID, exceptID uint64) error {
	return r.db.WithContext(ctx).Model(&model.VariableEnv{}).
		Where("project_id = ? AND id <> ? AND is_default = 1", projectID, exceptID).
		Update("is_default", model.VarEnvNotDefault).Error
}

// ================= 变量 =================

func (r *Repository) CreateVariable(ctx context.Context, v *model.Variable) error {
	// enabled 列带 `default:1`，GORM 插入时会跳过零值并在内存里把 v.Enabled 回填为 1，
	// 使 enabled=0（停用）落成 1。先记住期望值，创建后显式补写停用状态。
	wantEnabled := v.Enabled
	if err := gmCreate(ctx, r.db, v); err != nil {
		return err
	}
	if wantEnabled == 0 {
		if err := r.db.WithContext(ctx).Model(&model.Variable{}).
			Where("id = ?", v.ID).UpdateColumn("enabled", 0).Error; err != nil {
			return err
		}
		v.Enabled = 0
	}
	return nil
}
func (r *Repository) GetVariable(ctx context.Context, id uint64) (*model.Variable, error) {
	return getActive[model.Variable](ctx, r.db, id)
}
func (r *Repository) UpdateVariable(ctx context.Context, v *model.Variable) error {
	return gmSave(ctx, r.db, v)
}
func (r *Repository) DeleteVariable(ctx context.Context, id uint64) error {
	// 审核 H-10：变量改软删除（tombstone），快照/变更流会带上 Deleted 标记。
	// 手工删除不是级联删除：清掉级联标记，避免父级恢复时把这条复活。
	return r.db.WithContext(ctx).Model(&model.Variable{}).Where("id = ?", id).
		Updates(map[string]any{"is_deleted": 1, "delete_cascade": 0}).Error
}

// DeleteVariableCascade 随接口/分组级联软删变量：标记 delete_cascade=1，
// 回收站恢复父级时由 RestoreVariables 还原。
func (r *Repository) DeleteVariableCascade(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Model(&model.Variable{}).Where("id = ?", id).
		Updates(map[string]any{"is_deleted": 1, "delete_cascade": 1}).Error
}

// PurgeDeletedVariables 物理清理软删超过截止时间的变量（审核 H-10，job/cleanup 调用）。
func (r *Repository) PurgeDeletedVariables(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("is_deleted = 1 AND update_time < ?", before).
		Delete(&model.Variable{})
	return res.RowsAffected, res.Error
}

// VariableFilter 变量列表筛选（零值表示不筛选；EnvID 为指针以便区分「不限」与「通用(0)」）。
type VariableFilter struct {
	ProjectID uint64
	Scope     int8
	ApiID     uint64
	EnvID     *uint64
	GroupID   uint64
	Keyword   string
}

// ListVariables 按筛选条件返回变量：scope 指定时只看该作用域，未指定时返回本项目全部变量。
// 关键词只匹配名称与描述（不匹配值，避免探测敏感值）。
func (r *Repository) ListVariables(ctx context.Context, f VariableFilter) ([]model.Variable, error) {
	db := r.active(ctx).Model(&model.Variable{})
	if f.ProjectID > 0 {
		db = db.Where("project_id = ?", f.ProjectID)
	}
	if f.Scope > 0 {
		db = db.Where("scope = ?", f.Scope)
	}
	if f.ApiID > 0 {
		db = db.Where("api_id = ?", f.ApiID)
	}
	if f.EnvID != nil {
		db = db.Where("env_id = ?", *f.EnvID)
	}
	if f.GroupID > 0 {
		db = db.Where("group_id = ?", f.GroupID)
	}
	if f.Keyword != "" {
		like := "%" + f.Keyword + "%"
		db = db.Where(`(name LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\')`, like, like)
	}
	var items []model.Variable
	err := db.Order("scope ASC, env_id ASC, group_id ASC, priority ASC, id ASC").Find(&items).Error
	return items, err
}

// VariableTaken 判断同层同环境下是否已存在同名未删除变量；excludeID 用于排除自身。
// groupID 仅分组变量（scope=3）参与匹配，其余作用域传 0。
func (r *Repository) VariableTaken(ctx context.Context, scope int8, projectID, apiID, envID, groupID uint64, name string, excludeID uint64) (bool, error) {
	db := r.active(ctx).Model(&model.Variable{}).
		Where("scope = ? AND project_id = ? AND api_id = ? AND env_id = ? AND group_id = ? AND name = ?",
			scope, projectID, apiID, envID, groupID, name)
	if excludeID > 0 {
		db = db.Where("id <> ?", excludeID)
	}
	var count int64
	if err := db.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// FindVariableByScopeName 按「项目 + 作用域 + owner + 变量名」找未删除的变量。
// 同步推送（客户端以 <ownerUID>:<name> 作 ext_uid）遇到 Web 创建的同名变量时，
// 用它复用已有行，避免撞唯一索引并保持服务端 ext_uid 稳定。
func (r *Repository) FindVariableByScopeName(ctx context.Context, projectID uint64, scope int8, apiID, envID, groupID uint64, name string) (*model.Variable, error) {
	var e model.Variable
	err := r.active(ctx).
		Where("project_id = ? AND scope = ? AND api_id = ? AND env_id = ? AND group_id = ? AND name = ?",
			projectID, scope, apiID, envID, groupID, name).First(&e).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ListDeletedVariablesByGroups 返回指定分组下已被软删（随分组删除级联）的分组变量。
func (r *Repository) ListDeletedVariablesByGroups(ctx context.Context, groupIDs []uint64) ([]model.Variable, error) {
	var items []model.Variable
	if len(groupIDs) == 0 {
		return items, nil
	}
	err := r.db.WithContext(ctx).
		Where("is_deleted = 1 AND delete_cascade = 1 AND scope = ? AND group_id IN ?", model.VarScopeFolder, groupIDs).
		Order("id ASC").Find(&items).Error
	return items, err
}

// ListDeletedRequestVariablesByApis 返回指定接口下已被软删（随接口删除级联）的请求变量。
func (r *Repository) ListDeletedRequestVariablesByApis(ctx context.Context, apiIDs []uint64) ([]model.Variable, error) {
	var items []model.Variable
	if len(apiIDs) == 0 {
		return items, nil
	}
	err := r.db.WithContext(ctx).
		Where("is_deleted = 1 AND delete_cascade = 1 AND scope = ? AND api_id IN ?", model.VarScopeRequest, apiIDs).
		Order("id ASC").Find(&items).Error
	return items, err
}

// RestoreVariable 还原单条软删的变量并清掉级联标记。逐条调用便于单条唯一键冲突时跳过，
// 不把整批恢复拖失败。
func (r *Repository) RestoreVariable(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Model(&model.Variable{}).Where("id = ?", id).
		Updates(map[string]any{"is_deleted": 0, "delete_cascade": 0}).Error
}

// RestoreVariables 批量还原软删的变量，返回实际还原条数。
func (r *Repository) RestoreVariables(ctx context.Context, ids []uint64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&model.Variable{}).Where("id IN ?", ids).
		Updates(map[string]any{"is_deleted": 0, "delete_cascade": 0})
	return res.RowsAffected, res.Error
}

// VariablesByEnv 返回绑定某环境的全部未删除变量（环境删除前的引用检查）。
func (r *Repository) VariablesByEnv(ctx context.Context, envID uint64) ([]model.Variable, error) {
	var items []model.Variable
	err := r.active(ctx).Where("env_id = ?", envID).Order("name ASC").Find(&items).Error
	return items, err
}

// VariablesForResolve 返回解析某接口所需的候选变量：本项目级的项目变量与分组变量，
// 加上该接口的请求级变量。分组变量只保留接口所属分组的祖先链，由服务层按分组链过滤排序。
func (r *Repository) VariablesForResolve(ctx context.Context, projectID, apiID uint64) ([]model.Variable, error) {
	var items []model.Variable
	err := r.active(ctx).
		Where("(scope IN ? AND project_id = ?) OR (scope = ? AND api_id = ?)",
			[]int8{model.VarScopeProject, model.VarScopeFolder}, projectID, model.VarScopeRequest, apiID).
		Find(&items).Error
	return items, err
}

// VariablesForApis 批量解析用：本项目级的项目变量与分组变量 + 指定接口集合的请求级变量。
func (r *Repository) VariablesForApis(ctx context.Context, projectID uint64, apiIDs []uint64) ([]model.Variable, error) {
	var items []model.Variable
	if len(apiIDs) == 0 {
		return items, nil
	}
	err := r.active(ctx).
		Where("(scope IN ? AND project_id = ?) OR (scope = ? AND api_id IN ?)",
			[]int8{model.VarScopeProject, model.VarScopeFolder}, projectID, model.VarScopeRequest, apiIDs).
		Find(&items).Error
	return items, err
}
