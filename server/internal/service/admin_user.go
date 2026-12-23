package service

// 根管理员（超级管理员）用户管理与集合权限管理：
//   - 新建用户 / 重置用户口令 / 删除（软删）用户；
//   - 列表：某用户的全部项目集合权限、全站项目与成员总览（用于「权限管理」页）；
//   - 设置 / 移除某用户在某项目的集合权限（含是否设为负责人）。
//
// 权限约定：除「本人可读自己的资料」外，这些系统级管理动作仅超级管理员（type=3）可做；
// 普通管理员（type=2）仍只能管理自己负责的项目成员，不能改角色、不能跨项目调权。

import (
	"context"
	"errors"
	"strings"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/pkg/password"
	"apidoc/internal/repository"
)

// ---- 根管理员：用户管理 ----

// AdminCreateUser 根管理员直接建用户（不走注册流程，口令由管理员设定）。
func (s *Service) AdminCreateUser(ctx context.Context, operator model.UserInfo, req dto.AdminUserCreateReq) (*model.UserInfo, error) {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || req.Pwd == "" {
		return nil, newBiz(errcode.CodeParamError, "账号与密码必填")
	}
	if req.Type < 0 || req.Type > model.UserTypeSuperuser {
		return nil, newBiz(errcode.CodeParamError, "角色取值非法")
	}
	// 超级管理员是系统种子账号，不能经「用户管理」新建，只允许普通用户与管理员。
	if req.Type == model.UserTypeSuperuser {
		return nil, newBiz(errcode.CodeForbidden, "不能新建超级管理员账号")
	}
	typ := req.Type
	if typ == 0 {
		typ = model.UserTypeNormal
	}
	taken, err := s.repo.UserTaken(ctx, name, req.Email, "", 0)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, newBiz(errcode.CodeFailed, "用户名或邮箱重复")
	}
	hash, err := password.Generate(req.Pwd)
	if err != nil {
		return nil, err
	}
	nick := strings.TrimSpace(req.NickName)
	if nick == "" {
		nick = "新用户-" + name
	}
	u := &model.UserInfo{
		Name: name, Pwd: hash, Email: req.Email, NickName: nick,
		Type: typ, State: model.UserStateNormal,
	}
	if err := s.repo.CreateUser(ctx, u); err != nil {
		return nil, err
	}
	s.recordOp(ctx, 0, operator.ID, u.ID, model.LogObjectUser, "create", "用户:"+u.Name)
	return u, nil
}

// AdminResetUserPwd 根管理员重置指定用户口令（不校验原密码；本人可登录后自行改）。
func (s *Service) AdminResetUserPwd(ctx context.Context, operator model.UserInfo, req dto.AdminUserResetPwdReq) error {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return err
	}
	if req.Pwd == "" {
		return newBiz(errcode.CodeParamError, "密码必填")
	}
	u, err := s.repo.UserByID(ctx, req.UserID)
	if err != nil {
		return newBiz(errcode.CodeParamError, "用户不存在")
	}
	hash, err := password.Generate(req.Pwd)
	if err != nil {
		return err
	}
	u.Pwd = hash
	if err := s.repo.UpdateUser(ctx, u); err != nil {
		return err
	}
	s.recordOp(ctx, 0, operator.ID, u.ID, model.LogObjectUser, "update", "重置口令:"+u.Name)
	return nil
}

// AdminDeleteUser 根管理员软删用户（不可自删；用户名/邮箱释放后可重新注册）。
func (s *Service) AdminDeleteUser(ctx context.Context, operator model.UserInfo, targetID uint64) error {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return err
	}
	if operator.ID == targetID {
		return newBiz(errcode.CodeParamError, "不能删除自己")
	}
	u, err := s.repo.UserByID(ctx, targetID)
	if err != nil {
		return newBiz(errcode.CodeParamError, "用户不存在")
	}
	if u.Type == model.UserTypeSuperuser {
		return newBiz(errcode.CodeForbidden, "不能删除超级管理员账号")
	}
	if err := s.repo.SoftDeleteUser(ctx, targetID); err != nil {
		return err
	}
	s.recordOp(ctx, 0, operator.ID, targetID, model.LogObjectUser, "delete", "用户:"+u.Name)
	return nil
}

// PermissionOverview 根管理员「集合权限管理」页数据（按项目维护）：
// 普通用户名录（不含超管）+ 全部项目（含负责人与成员数）+ 成员关系。
type PermissionOverview struct {
	Users    []PermissionUser    `json:"users"`
	Projects []PermissionProject `json:"projects"`
	Grants   []PermissionGrant   `json:"grants"`
}

// PermissionUser 可被分配集合权限的用户（普通用户 / 管理员；不含超级管理员）。
type PermissionUser struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	NickName string `json:"nick_name"`
	Type     int8   `json:"type"`
	State    int8   `json:"state"`
}

// PermissionProject 项目行（含负责人与成员数，供「按项目维护」列表展示）。
type PermissionProject struct {
	ID          uint64 `json:"id"`
	Title       string `json:"title"`
	LeaderID    uint64 `json:"leader_id"`
	LeaderName  string `json:"leader_name"`
	MemberCount int    `json:"member_count"`
}

// PermissionGrant 成员授权：user × project → 权限位与负责人标记（带用户显示名，便于按项目渲染）。
type PermissionGrant struct {
	UserID     uint64 `json:"user_id"`
	UserName   string `json:"user_name"`
	NickName   string `json:"nick_name"`
	UserType   int8   `json:"user_type"`
	ProjectID  uint64 `json:"project_id"`
	Permission int8   `json:"permission"`
	IsLeader   int8   `json:"is_leader"`
}

// PermissionOverview 返回全站用户与项目及其成员权限（仅根管理员）。
func (s *Service) PermissionOverview(ctx context.Context, operator model.UserInfo) (*PermissionOverview, error) {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return nil, err
	}
	allUsers, projects, links, err := s.repo.MemberOverview(ctx)
	if err != nil {
		return nil, err
	}
	userByID := make(map[uint64]model.UserInfo, len(allUsers))
	for _, u := range allUsers {
		userByID[u.ID] = u
	}
	out := &PermissionOverview{
		Users:    make([]PermissionUser, 0, len(allUsers)),
		Projects: make([]PermissionProject, 0, len(projects)),
		Grants:   make([]PermissionGrant, 0, len(links)),
	}
	for _, u := range allUsers {
		// 超管是系统种子账号：不在用户管理名录内，也不能被分配/移除集合权限。
		if u.Type == model.UserTypeSuperuser {
			continue
		}
		out.Users = append(out.Users, PermissionUser{ID: u.ID, Name: u.Name, NickName: u.NickName, Type: u.Type, State: u.State})
	}
	leaderOf := map[uint64]uint64{}
	memberCount := map[uint64]int{}
	for _, l := range links {
		memberCount[l.ProjectID]++
		if l.IsLeader == 1 {
			leaderOf[l.ProjectID] = l.UserID
		}
		g := PermissionGrant{UserID: l.UserID, ProjectID: l.ProjectID, Permission: l.Permission, IsLeader: l.IsLeader}
		if u, ok := userByID[l.UserID]; ok {
			g.UserName, g.NickName, g.UserType = u.Name, u.NickName, u.Type
		}
		out.Grants = append(out.Grants, g)
	}
	for _, p := range projects {
		v := PermissionProject{ID: p.ID, Title: p.Title, MemberCount: memberCount[p.ID]}
		if lead, ok := leaderOf[p.ID]; ok {
			v.LeaderID = lead
			if u, ok2 := userByID[lead]; ok2 {
				v.LeaderName = u.NickName
				if v.LeaderName == "" {
					v.LeaderName = u.Name
				}
			}
		}
		out.Projects = append(out.Projects, v)
	}
	return out, nil
}

// ---- 根管理员：集合权限管理 ----

// UserProjectPermView 某用户在某项目的集合权限视图。
type UserProjectPermView struct {
	ProjectID   uint64 `json:"project_id"`
	ProjectName string `json:"project_name"`
	IsLeader    int8   `json:"is_leader"`
	Permission  int8   `json:"permission"`
}

// ListUserProjectPerms 列出某用户的全部项目集合权限（根管理员视角）。
func (s *Service) ListUserProjectPerms(ctx context.Context, operator model.UserInfo, userID uint64) ([]UserProjectPermView, error) {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return nil, err
	}
	if _, err := s.repo.UserByID(ctx, userID); err != nil {
		return nil, newBiz(errcode.CodeParamError, "用户不存在")
	}
	rows, err := s.repo.ListProjectsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	// 项目标题批量取（避免逐行查库）。
	ids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ProjectID)
	}
	titles, err := s.repo.ProjectTitlesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]UserProjectPermView, 0, len(rows))
	for _, r := range rows {
		out = append(out, UserProjectPermView{
			ProjectID: r.ProjectID, ProjectName: titles[r.ProjectID],
			IsLeader: r.IsLeader, Permission: r.Permission,
		})
	}
	return out, nil
}

// SetUserProjectPerm 根管理员设置某用户在某项目的集合权限（含设为负责人）。
// permission 为 0 时表示移除该成员关系；非 0 时按权限位写入。
// 设为负责人时同一项目只保留一个负责人（先清除其它负责人的 is_leader 标记，同事务）。
func (s *Service) SetUserProjectPerm(ctx context.Context, operator model.UserInfo, req dto.AdminUserProjectPermReq) error {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return err
	}
	if req.Permission < 0 || req.Permission > model.PermAll {
		return newBiz(errcode.CodeParamError, "权限位非法（0~15）")
	}
	user, err := s.repo.UserByID(ctx, req.UserID)
	if err != nil {
		return newBiz(errcode.CodeParamError, "用户不存在")
	}
	// 超级管理员是系统级主体，不能经「集合权限」调权或移出项目（其权限与「用户管理」互不重叠）。
	if user.Type == model.UserTypeSuperuser {
		return newBiz(errcode.CodeForbidden, "超级管理员不参与集合权限管理")
	}
	if _, err := s.repo.ProjectByID(ctx, req.ProjectID); err != nil {
		return newBiz(errcode.CodeParamError, "项目不存在")
	}
	// 权限为 0：移出该项目（负责人一并取消）。
	if req.Permission == 0 {
		if err := s.repo.RemoveMember(ctx, req.UserID, req.ProjectID); err != nil {
			return err
		}
		s.recordOp(ctx, req.ProjectID, operator.ID, req.UserID, model.LogObjectUser, "delete", "移除成员权限")
		return nil
	}
	if err := s.repo.Transaction(ctx, func(tx *repository.Repository) error {
		return saveProjectMember(ctx, tx, req)
	}); err != nil {
		return err
	}
	s.recordOp(ctx, req.ProjectID, operator.ID, req.UserID, model.LogObjectUser, "update", "设置成员权限")
	return nil
}

// saveProjectMember 在事务内写入成员权限；设为负责人时先清掉同项目其它负责人。
func saveProjectMember(ctx context.Context, tx *repository.Repository, req dto.AdminUserProjectPermReq) error {
	if req.IsLeader == 1 {
		if err := tx.ClearLeaders(ctx, req.ProjectID); err != nil {
			return err
		}
	}
	m, err := tx.Member(ctx, req.UserID, req.ProjectID)
	if errors.Is(err, repository.ErrNotFound) {
		m, err = nil, nil
	}
	if err != nil {
		return err
	}
	if m == nil {
		m = &model.UserProject{UserID: req.UserID, ProjectID: req.ProjectID}
	}
	m.Permission = req.Permission
	m.IsLeader = 0
	if req.IsLeader == 1 {
		m.IsLeader = 1
		m.Permission = model.PermAll
	}
	if m.ID == 0 {
		return tx.AddMember(ctx, m)
	}
	m.IsDeleted = model.IsDeletedNo
	return tx.SaveMember(ctx, m)
}
