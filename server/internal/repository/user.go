package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"apidoc/internal/model"
	"apidoc/internal/pkg/page"

	"gorm.io/gorm"
)

// ErrNotFound 表示记录不存在。
var ErrNotFound = errors.New("repository: not found")

// ErrUserNameAmbiguous 表示库中存在多条同名活跃用户（数据损坏）。
// 单列唯一索引落地前可能存在同名不同邮箱的历史账号，登录必须拒绝而不是任选一条（审核 H-15）。
var ErrUserNameAmbiguous = errors.New("repository: duplicate user name")

// ---- 用户 ----

// CreateUser 新建用户。
func (r *Repository) CreateUser(ctx context.Context, u *model.UserInfo) error {
	return r.tx(ctx).Create(u).Error
}

// UserByID 按主键取用户。
func (r *Repository) UserByID(ctx context.Context, id uint64) (*model.UserInfo, error) {
	var u model.UserInfo
	if err := r.active(ctx).First(&u, id).Error; err != nil {
		return nil, wrapNotFound(err)
	}
	return &u, nil
}

// UserByName 按登录名取用户（含软删过滤）。
// 审核 H-15：同名时不能 First 任取一条（会静默登录到 id 较小的账号），
// 必须返回 ErrUserNameAmbiguous，由登录入口给出明确错误。
func (r *Repository) UserByName(ctx context.Context, name string) (*model.UserInfo, error) {
	var items []model.UserInfo
	if err := r.active(ctx).Where("name = ?", name).Limit(2).Find(&items).Error; err != nil {
		return nil, err
	}
	switch len(items) {
	case 0:
		return nil, ErrNotFound
	case 1:
		return &items[0], nil
	default:
		return nil, ErrUserNameAmbiguous
	}
}

// UserTaken 判断名字/邮箱/昵称是否已被占用（excludeID 排除自身，0 表示不排除）。
// 仅对非空字段做匹配，避免多个空 email 用户互相误判重复。
func (r *Repository) UserTaken(ctx context.Context, name, email, nick string, excludeID uint64) (bool, error) {
	var conds []string
	var args []any
	if name != "" {
		conds, args = append(conds, "name = ?"), append(args, name)
	}
	if email != "" {
		conds, args = append(conds, "email = ?"), append(args, email)
	}
	if nick != "" {
		conds, args = append(conds, "nick_name = ?"), append(args, nick)
	}
	if len(conds) == 0 {
		return false, nil
	}
	q := r.active(ctx).Where(strings.Join(conds, " OR "), args...)
	if excludeID > 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var n int64
	if err := q.Model(&model.UserInfo{}).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// UpdateUser 保存用户字段变更。
func (r *Repository) UpdateUser(ctx context.Context, u *model.UserInfo) error {
	return r.tx(ctx).Save(u).Error
}

// SoftDeleteUser 软删除用户（is_deleted=1），释放用户名/邮箱唯一索引占位。
func (r *Repository) SoftDeleteUser(ctx context.Context, id uint64) error {
	return r.tx(ctx).Model(&model.UserInfo{}).Where("id = ?", id).Update("is_deleted", model.IsDeletedYes).Error
}

// ListUsers 分页查询用户（含超级管理员）：用于 id→名称回显、指派/成员选择。
func (r *Repository) ListUsers(ctx context.Context, q page.Query, keyword string) ([]model.UserInfo, int64, error) {
	return r.listUsers(ctx, q, keyword, false)
}

// ListManageUsers 「用户管理」名录：排除超级管理员（type=3）。
// 超管是系统种子账号，只在权限矩阵中作为负责人出现；其资料只能本人修改。
func (r *Repository) ListManageUsers(ctx context.Context, q page.Query, keyword string) ([]model.UserInfo, int64, error) {
	return r.listUsers(ctx, q, keyword, true)
}

// listUsers 用户列表公共实现；excludeSuper=true 时排除超管。
func (r *Repository) listUsers(ctx context.Context, q page.Query, keyword string, excludeSuper bool) ([]model.UserInfo, int64, error) {
	db := r.active(ctx)
	if excludeSuper {
		db = db.Where("type <> ?", model.UserTypeSuperuser)
	}
	if keyword != "" {
		like := keyword + "%"
		db = db.Where("name LIKE ? OR nick_name LIKE ?", like, like)
	}
	var total int64
	if err := db.Model(&model.UserInfo{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.UserInfo
	err := db.Order("id DESC").Limit(q.PageSize).Offset(q.Offset()).Find(&items).Error
	return items, total, err
}

// ---- 项目 ----

// CreateProject 新建项目。
func (r *Repository) CreateProject(ctx context.Context, p *model.Project) error {
	return r.tx(ctx).Create(p).Error
}

// ProjectTitleTaken 判断未删除项目中是否已存在同名标题；excludeID 用于排除自身（重命名场景）。
func (r *Repository) ProjectTitleTaken(ctx context.Context, title string, excludeID uint64) (bool, error) {
	db := r.active(ctx).Model(&model.Project{}).Where("title = ?", title)
	if excludeID > 0 {
		db = db.Where("id <> ?", excludeID)
	}
	var count int64
	if err := db.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ProjectByID 按主键取项目。
func (r *Repository) ProjectByID(ctx context.Context, id uint64) (*model.Project, error) {
	var p model.Project
	if err := r.active(ctx).First(&p, id).Error; err != nil {
		return nil, wrapNotFound(err)
	}
	return &p, nil
}

// UpdateProject 保存项目变更。
func (r *Repository) UpdateProject(ctx context.Context, p *model.Project) error {
	return r.tx(ctx).Save(p).Error
}

// DeleteProject 软删除项目。
func (r *Repository) DeleteProject(ctx context.Context, id uint64) error {
	return r.tx(ctx).Model(&model.Project{}).Where("id = ?", id).Update("is_deleted", 1).Error
}

// ListProjects 列出某用户参与的项目（管理员传 onlyMine=false 看全部）。
func (r *Repository) ListProjects(ctx context.Context, userID uint64, onlyMine bool, q page.Query) ([]model.Project, int64, error) {
	return r.ListProjectsFiltered(ctx, userID, onlyMine, false, q)
}

// ListProjectsFiltered 列出项目；excludeMCPOff=true 时排除 mcp_mode=关闭 的项目
// （供 MCP 项目列表使用，语义为「该项目不参与 MCP」）。分页与总数在同一过滤条件下计算。
func (r *Repository) ListProjectsFiltered(ctx context.Context, userID uint64, onlyMine, excludeMCPOff bool, q page.Query) ([]model.Project, int64, error) {
	db := r.active(ctx)
	if excludeMCPOff {
		db = db.Where("mcp_mode <> ?", model.ProjectMCPOff)
	}
	if onlyMine {
		var ids []uint64
		if err := r.tx(ctx).Model(&model.UserProject{}).Where("user_id = ? AND is_deleted = 0", userID).
			Pluck("project_id", &ids).Error; err != nil {
			return nil, 0, err
		}
		db = db.Where("id IN ?", ids)
	}
	var total int64
	if err := db.Model(&model.Project{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Project
	err := db.Order("id DESC").Limit(q.PageSize).Offset(q.Offset()).Find(&items).Error
	return items, total, err
}

// ---- 项目成员 ----

// AddMember 幂等写入成员关系：同一 (project_id, user_id) 只保留一行活数据。
//
// P1-9：原来是「查不到就 INSERT」，两步之间没有原子性，两个并发请求会各插一行；
// 按 user_id 单查时命中哪条不确定，权限判定随之不可预测。
//
// 实现上没有用 `clause.OnConflict`：gorm 生成的
// `ON CONFLICT (user_id,project_id) WHERE is_deleted = 0 DO UPDATE ...` 在 SQLite 上
// 匹配不到部分唯一索引（实测报 "does not match any PRIMARY KEY or UNIQUE constraint"），
// 而手写 SQL 又会把方言差异摊到调用方。这里改成「先更新（含软删行复活）→ 无行则插入 →
// 插入被唯一索引拒绝说明并发抢先，退化为更新」，语句各自独立、不共享事务，
// 因此某一语句失败不会污染后续操作；重复行由 uk_user_project 从数据库层兜底。
func (r *Repository) AddMember(ctx context.Context, m *model.UserProject) error {
	revive := map[string]any{
		"is_leader":   m.IsLeader,
		"permission":  m.Permission,
		"is_deleted":  model.IsDeletedNo,
		"update_time": time.Now(),
	}
	// Unscoped：软删行也要能被「复活」，否则每次重新添加都会再堆一行死数据。
	res := r.db.WithContext(ctx).Unscoped().Model(&model.UserProject{}).
		Where("user_id = ? AND project_id = ?", m.UserID, m.ProjectID).
		Updates(revive)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		// 并发下另一个请求刚插入：唯一索引拒绝本次 INSERT，改成更新即为成功。
		retry := r.db.WithContext(ctx).Unscoped().Model(&model.UserProject{}).
			Where("user_id = ? AND project_id = ?", m.UserID, m.ProjectID).
			Updates(revive)
		if retry.Error == nil && retry.RowsAffected > 0 {
			return nil
		}
		return err
	}
	return nil
}

// Member 取某用户在某项目的成员记录。
func (r *Repository) Member(ctx context.Context, userID, projectID uint64) (*model.UserProject, error) {
	var m model.UserProject
	err := r.active(ctx).Where("user_id = ? AND project_id = ?", userID, projectID).First(&m).Error
	if err != nil {
		return nil, wrapNotFound(err)
	}
	return &m, nil
}

// ListMembers 列出项目成员。
func (r *Repository) ListMembers(ctx context.Context, projectID uint64) ([]model.UserProject, error) {
	var items []model.UserProject
	err := r.active(ctx).Where("project_id = ?", projectID).Find(&items).Error
	return items, err
}

// ListProjectsByUser 根管理员视角：列出某用户参与的全部项目（含角色与权限位）。
func (r *Repository) ListProjectsByUser(ctx context.Context, userID uint64) ([]model.UserProject, error) {
	var items []model.UserProject
	err := r.active(ctx).Where("user_id = ?", userID).Order("project_id").Find(&items).Error
	return items, err
}

// ProjectTitlesByIDs 批量取项目 id → 标题（缺失的 id 不出现在结果里）。
func (r *Repository) ProjectTitlesByIDs(ctx context.Context, ids []uint64) (map[uint64]string, error) {
	out := map[uint64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []model.Project
	if err := r.active(ctx).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, p := range rows {
		out[p.ID] = p.Title
	}
	return out, nil
}

// MemberOverview 根管理员权限管理页的名录：全部活用户（含超管，供姓名/负责人解析）+
// 全部活项目 + 全部成员关系。超管不进入「用户管理」名录，但会是项目负责人，需要保留其姓名。
func (r *Repository) MemberOverview(ctx context.Context) ([]model.UserInfo, []model.Project, []model.UserProject, error) {
	var users []model.UserInfo
	if err := r.active(ctx).Order("id").Find(&users).Error; err != nil {
		return nil, nil, nil, err
	}
	var projects []model.Project
	if err := r.active(ctx).Order("id").Find(&projects).Error; err != nil {
		return nil, nil, nil, err
	}
	var links []model.UserProject
	if err := r.active(ctx).Find(&links).Error; err != nil {
		return nil, nil, nil, err
	}
	return users, projects, links, nil
}

// RemoveMember 移除成员（软删除）：把 (user_id, project_id) 活行标为已删。
func (r *Repository) RemoveMember(ctx context.Context, userID, projectID uint64) error {
	return r.tx(ctx).Model(&model.UserProject{}).
		Where("user_id = ? AND project_id = ? AND is_deleted = 0", userID, projectID).
		Updates(map[string]any{"is_deleted": model.IsDeletedYes, "is_leader": 0}).Error
}

// SaveMember 保存成员记录变更。
func (r *Repository) SaveMember(ctx context.Context, m *model.UserProject) error {
	return r.tx(ctx).Save(m).Error
}

// ClearLeaders 把项目内所有负责人标记清掉（审核 H-7）：设置新负责人前先清零，
// 否则旧负责人会永久保留 IsLeader=1（ensureManage/ensureProjectPermission 视其为全权限）。
func (r *Repository) ClearLeaders(ctx context.Context, projectID uint64) error {
	return r.tx(ctx).Model(&model.UserProject{}).
		Where("project_id = ? AND is_leader = 1", projectID).
		Update("is_leader", 0).Error
}

// wrapNotFound 将 gorm 未找到错误归一为 ErrNotFound。
func wrapNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
