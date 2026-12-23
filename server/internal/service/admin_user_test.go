package service

// 根管理员（超管）用户管理与集合权限管理回归：
//   - 创建用户 / 重置口令 / 软删用户（且不能自删、不能删超管，普通管理员均不可用）；
//   - 权限矩阵：超管能看到全部用户与全部项目；
//   - 设置某用户在某项目的集合权限（0=移除 / 非 0=写入权限位 / is_leader=1 自动全权限）；
//   - 非超管调用一律 403。

import (
	"context"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/pkg/page"
)

func TestAdminUserManagement(t *testing.T) {
	t.Parallel()
	s, ctx, admin, manager, _ := newUserFixture(t)

	// 非超管（管理员 / 普通成员）创建用户被拒。
	for _, op := range []*model.UserInfo{manager} {
		if _, err := s.AdminCreateUser(ctx, *op, dto.AdminUserCreateReq{Name: "x1", Pwd: "p123456"}); err == nil {
			t.Fatalf("管理员不应能创建用户")
		}
	}

	created, err := s.AdminCreateUser(ctx, *admin, dto.AdminUserCreateReq{
		Name: "alice", Pwd: "alice123", Email: "alice@example.com", Type: model.UserTypeAdmin,
	})
	if err != nil {
		t.Fatalf("超管创建用户应成功: %v", err)
	}
	if created.Type != model.UserTypeAdmin || created.NickName == "" {
		t.Fatalf("创建结果不符合预期: %+v", created)
	}

	// 重名被拒。
	if _, err := s.AdminCreateUser(ctx, *admin, dto.AdminUserCreateReq{Name: "alice", Pwd: "p"}); err == nil {
		t.Fatal("重名用户应被拒绝")
	}

	// 角色非法被拒。
	if _, err := s.AdminCreateUser(ctx, *admin, dto.AdminUserCreateReq{Name: "bob2", Pwd: "p", Type: 9}); err == nil {
		t.Fatal("非法角色应被拒绝")
	}

	// 重置口令可用新口令登录。
	if err := s.AdminResetUserPwd(ctx, *admin, dto.AdminUserResetPwdReq{UserID: created.ID, Pwd: "newpass"}); err != nil {
		t.Fatalf("重置口令: %v", err)
	}
	if _, err := s.Login(ctx, dto.LoginReq{Name: "alice", Pwd: "newpass"}); err != nil {
		t.Fatalf("重置后用新口令登录应成功: %v", err)
	}

	// 删除用户：不能删除自己 / 不能删除超管。
	if err := s.AdminDeleteUser(ctx, *admin, admin.ID); err == nil {
		t.Fatal("超管不应能删除自己")
	}
	if err := s.AdminDeleteUser(ctx, *admin, created.ID); err != nil {
		t.Fatalf("删除普通用户应成功: %v", err)
	}
	if _, err := s.Login(ctx, dto.LoginReq{Name: "alice", Pwd: "newpass"}); err == nil {
		t.Fatal("被删用户不应还能登录")
	}
}

func TestAdminCollectionPermissions(t *testing.T) {
	t.Parallel()
	s, ctx, admin, manager, _ := newUserFixture(t)

	// 普通用户（非管理员）作为集合权限的被管理对象：管理员账号 MyPermission 恒为全权限。
	bob, err := s.AdminCreateUser(ctx, *admin, dto.AdminUserCreateReq{Name: "bob-perm", Pwd: "bob12345"})
	if err != nil {
		t.Fatalf("AdminCreateUser bob: %v", err)
	}

	proj, err := s.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "集合A"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	proj2, err := s.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "集合B"})
	if err != nil {
		t.Fatalf("CreateProject B: %v", err)
	}

	// 非超管调权限矩阵/授权一律被拒。
	if _, err := s.PermissionOverview(ctx, *manager); err == nil {
		t.Fatal("普通管理员不应能看到全站权限矩阵")
	}
	if err := s.SetUserProjectPerm(ctx, *manager, dto.AdminUserProjectPermReq{
		UserID: bob.ID, ProjectID: proj.ID, Permission: model.PermAll,
	}); err == nil {
		t.Fatal("普通管理员不应能跨项目调权")
	}

	// 权限矩阵：超管可拿到全部项目。
	ov, err := s.PermissionOverview(ctx, *admin)
	if err != nil {
		t.Fatalf("PermissionOverview: %v", err)
	}
	foundA, foundB := false, false
	for _, p := range ov.Projects {
		if p.ID == proj.ID {
			foundA = true
		}
		if p.ID == proj2.ID {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("权限矩阵应包含两个项目: %+v", ov.Projects)
	}

	// 给 bob 在 proj 上读权限：可读接口不可写。
	if err := s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: bob.ID, ProjectID: proj.ID, Permission: model.PermReadonly,
	}); err != nil {
		t.Fatalf("设置只读权限: %v", err)
	}
	if perm := s.MyPermission(ctx, bob.ID, bob.Type, proj.ID); perm != model.PermReadonly {
		t.Fatalf("bob 在 proj 权限应为只读，got %d", perm)
	}
	if _, err := s.CreateApi(ctx, bob.ID, bob.Type, dto.ApiCreateReq{
		ProjectID: proj.ID, ApiName: "x", HttpMethodType: "GET", URL: "/x",
	}); err == nil {
		t.Fatal("只读权限不应能创建接口")
	}

	// 设为负责人：自动全权限。
	if err := s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: bob.ID, ProjectID: proj.ID, Permission: model.PermAll, IsLeader: 1,
	}); err != nil {
		t.Fatalf("设为负责人: %v", err)
	}
	if perm := s.MyPermission(ctx, bob.ID, bob.Type, proj.ID); perm != model.PermAll {
		t.Fatalf("负责人应为全权限，got %d", perm)
	}

	// 某用户在项目上的权限清单可读（根管理员视角）。
	perms, err := s.ListUserProjectPerms(ctx, *admin, bob.ID)
	if err != nil {
		t.Fatalf("ListUserProjectPerms: %v", err)
	}
	hit := false
	for _, p := range perms {
		if p.ProjectID == proj.ID {
			hit = p.ProjectName == "集合A" && p.IsLeader == 1 && p.Permission == model.PermAll
		}
	}
	if !hit {
		t.Fatalf("权限清单缺少负责人条目: %+v", perms)
	}

	// 取消负责人后同一项目只能有一个负责人：先清旧负责人，再设新负责人。
	if err := s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: bob.ID, ProjectID: proj.ID, Permission: model.PermAll, IsLeader: 1,
	}); err != nil {
		t.Fatalf("设为负责人: %v", err)
	}
	if err := s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: manager.ID, ProjectID: proj.ID, Permission: model.PermAll, IsLeader: 1,
	}); err != nil {
		t.Fatalf("改设负责人: %v", err)
	}
	ms, err := s.ListMembers(ctx, admin.ID, admin.Type, proj.ID)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	leaders := 0
	for _, m := range ms {
		if m.IsLeader == 1 {
			leaders++
			if m.UserID != manager.ID {
				t.Fatalf("负责人应为 manager，got %d", m.UserID)
			}
		}
	}
	if leaders != 1 {
		t.Fatalf("同一项目只能有一个负责人，got %d", leaders)
	}

	// 权限位 0 → 移出项目（不再是成员，权限 0）。
	if err := s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: bob.ID, ProjectID: proj.ID, Permission: 0,
	}); err != nil {
		t.Fatalf("移除成员: %v", err)
	}
	if perm := s.MyPermission(ctx, bob.ID, bob.Type, proj.ID); perm != 0 {
		t.Fatalf("移除后权限应为 0，got %d", perm)
	}

	// 非法权限位被拒。
	err = s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: bob.ID, ProjectID: proj2.ID, Permission: 99,
	})
	var be *BizError
	if err == nil || !asBizError(err, &be) || be.Code != errcode.CodeParamError {
		t.Fatalf("非法权限位应参数错误，got %v", err)
	}
}

// asBizError 断言错误是业务错误并取出。
func asBizError(err error, target **BizError) bool {
	if err == nil {
		return false
	}
	if e, ok := err.(*BizError); ok {
		*target = e
		return true
	}
	return false
}

// 防止 context 未使用检查（其它用例需要 context）。
var _ = context.Background

// TestSuperuserExcludedFromUserManagement 锁定本轮调整：
//   - 用户管理名录（ListUsers）与权限矩阵 users 都不含超管；
//   - 超管只能本人改自己（他人改超管 403）；
//   - 不能新建/授予超管角色，也不能对超管设置集合权限。
func TestSuperuserExcludedFromUserManagement(t *testing.T) {
	t.Parallel()
	s, ctx, admin, manager, _ := newUserFixture(t)

	// ① 用户管理名录（manage=1）不含超管；通用名录仍含超管（供姓名回显）。
	res, err := s.ListManageUsers(ctx, *admin, page.Query{PageSize: 200}, "")
	if err != nil {
		t.Fatalf("ListManageUsers: %v", err)
	}
	for _, u := range res.Items {
		if u.Type == model.UserTypeSuperuser {
			t.Fatalf("用户管理名录不应包含超级管理员: %+v", u)
		}
	}
	hasManager := false
	for _, u := range res.Items {
		if u.ID == manager.ID {
			hasManager = true
		}
	}
	if !hasManager {
		t.Fatalf("普通管理员应仍在用户名录内: %+v", res.Items)
	}

	// ② 他人（含超管）不能改超管资料：只能本人改自己。
	if _, err := s.UpdateUser(ctx, *manager, admin.ID, dto.UserUpdateReq{NickName: "被别人改"}); err == nil {
		t.Fatal("普通管理员不应能改超管资料")
	}
	if _, err := s.UpdateUser(ctx, *admin, admin.ID, dto.UserUpdateReq{NickName: "超管自改"}); err != nil {
		t.Fatalf("超管改自己资料应成功: %v", err)
	}

	// ③ 不能新建/授予超管角色。
	if _, err := s.AdminCreateUser(ctx, *admin, dto.AdminUserCreateReq{Name: "x-root", Pwd: "p123456", Type: model.UserTypeSuperuser}); err == nil {
		t.Fatal("不应能新建超级管理员")
	}
	if _, err := s.UpdateUser(ctx, *admin, manager.ID, dto.UserUpdateReq{Type: model.UserTypeSuperuser}); err == nil {
		t.Fatal("不应能授予超级管理员角色")
	}

	// ④ 权限矩阵 users 不含超管，且不能给超管设集合权限。
	proj, err := s.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "超管项目"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	ov, err := s.PermissionOverview(ctx, *admin)
	if err != nil {
		t.Fatalf("PermissionOverview: %v", err)
	}
	for _, u := range ov.Users {
		if u.Type == model.UserTypeSuperuser {
			t.Fatalf("权限矩阵 users 不应包含超管: %+v", u)
		}
	}
	if err := s.SetUserProjectPerm(ctx, *admin, dto.AdminUserProjectPermReq{
		UserID: admin.ID, ProjectID: proj.ID, Permission: model.PermAll,
	}); err == nil {
		t.Fatal("不应能对超级管理员设置集合权限")
	}
}
