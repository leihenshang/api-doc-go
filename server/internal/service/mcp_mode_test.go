package service

import (
	"context"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/page"
)

// TestTokenStarScopeAndEnsureDefaultMCPToken 通配作用域 * 等价全部权限；
// EnsureDefaultMCPToken 每人默认只有一枚 MCP 令牌（首次创建返回明文，再次调用只回信息）。
func TestTokenStarScopeAndEnsureDefaultMCPToken(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	// 默认 MCP 令牌：首次自动创建（* 作用域），再调用返回同一枚且无明文
	res, err := f.s.EnsureDefaultMCPToken(ctx, f.admin.ID)
	if err != nil {
		t.Fatalf("EnsureDefaultMCPToken: %v", err)
	}
	if res.Token == "" || res.Info.ID == 0 || res.Info.Scopes != TokenScopeStar {
		t.Fatalf("首次应返回明文与信息: %+v", res)
	}
	again, err := f.s.EnsureDefaultMCPToken(ctx, f.admin.ID)
	if err != nil {
		t.Fatalf("EnsureDefaultMCPToken again: %v", err)
	}
	if again.Token != "" || again.Info.ID != res.Info.ID {
		t.Fatalf("再次调用应复用同一枚且不带明文: %+v", again)
	}

	// 重新生成：旧令牌立即失效，新令牌可用，且仍只有一枚 MCP 令牌
	regen, err := f.s.RegenerateDefaultMCPToken(ctx, f.admin.ID)
	if err != nil {
		t.Fatalf("RegenerateDefaultMCPToken: %v", err)
	}
	if regen.Token == "" || regen.Info.ID == res.Info.ID || regen.Info.Scopes != TokenScopeStar {
		t.Fatalf("重新生成应返回新明文与信息: %+v", regen)
	}
	if _, _, err := f.s.VerifyMCPToken(ctx, res.Token); err == nil {
		t.Fatal("旧 MCP 令牌应在重新生成后失效")
	}
	if _, _, err := f.s.VerifyMCPToken(ctx, regen.Token); err != nil {
		t.Fatalf("新 MCP 令牌应可用: %v", err)
	}
	list, err := f.s.ListTokens(ctx, f.admin.ID)
	if err != nil {
		t.Fatalf("ListTokens: %v", err)
	}
	mcpCount := 0
	for _, tk := range list {
		if tokenHasScope(tk.Scopes, TokenScopeMCP) {
			mcpCount++
		}
	}
	if mcpCount != 1 {
		t.Fatalf("重新生成后应只有 1 枚 MCP 令牌，got %d", mcpCount)
	}

	// 通配作用域 * 等价全部权限（用另一个用户独立验证）
	other, err := f.s.Register(ctx, dto.RegisterReq{Name: "star-user", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	star, err := f.s.CreateToken(ctx, other.ID, &CreateTokenReq{Name: "star", Scopes: TokenScopeStar})
	if err != nil {
		t.Fatalf("CreateToken star: %v", err)
	}
	if _, _, err := f.s.VerifyToken(ctx, star.Token); err != nil {
		t.Fatalf("star 令牌应可访问 REST: %v", err)
	}
	if _, _, err := f.s.VerifyMCPToken(ctx, star.Token); err != nil {
		t.Fatalf("star 令牌应可访问 MCP: %v", err)
	}
}

// TestProjectMCPMode 项目级 MCP 访问权限三态：读写(0)/只读(1)/关闭(2)；负责人可改，普通成员不可改；
// ProjectMCPMode 反映最新值；ListOwnedProjects 只列负责项目；非法取值被拒。
func TestProjectMCPMode(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	owned, err := f.s.ListOwnedProjects(ctx, f.admin.ID, f.admin.Type)
	if err != nil {
		t.Fatalf("ListOwnedProjects: %v", err)
	}
	if len(owned) == 0 {
		t.Fatal("管理员应看到自己的项目")
	}
	if got := f.s.ProjectMCPMode(ctx, f.proj.ID); got != model.ProjectMCPReadWrite {
		t.Fatalf("默认应为读写(0)，got %d", got)
	}

	p, err := f.s.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPReadOnly)
	if err != nil {
		t.Fatalf("SetProjectMCPMode 只读: %v", err)
	}
	if p.MCPMode != model.ProjectMCPReadOnly || f.s.ProjectMCPMode(ctx, f.proj.ID) != model.ProjectMCPReadOnly {
		t.Fatalf("只读未生效: %+v", p)
	}
	if _, err := f.s.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPOff); err != nil {
		t.Fatalf("SetProjectMCPMode 关闭: %v", err)
	}
	if f.s.ProjectMCPMode(ctx, f.proj.ID) != model.ProjectMCPOff {
		t.Fatal("关闭未生效")
	}
	if _, err := f.s.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPReadWrite); err != nil {
		t.Fatalf("SetProjectMCPMode 读写: %v", err)
	}
	if f.s.ProjectMCPMode(ctx, f.proj.ID) != model.ProjectMCPReadWrite {
		t.Fatal("恢复读写未生效")
	}
	if _, err := f.s.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 9); err == nil {
		t.Fatal("非法取值应被拒绝")
	}

	// 普通只读成员不能修改项目 MCP 权限
	reader := f.registerReadonly(t, "mcp-ro-reader")
	if _, err := f.s.SetProjectMCPMode(ctx, reader.ID, reader.Type, f.proj.ID, model.ProjectMCPReadOnly); err == nil {
		t.Fatal("非负责人不应能修改项目 MCP 权限")
	}
}

// TestMCPCallLogRecordAndList 调用记录写入（成功/失败/只读标记）与按用户/令牌/分组/结果/工具过滤分页。
func TestMCPCallLogRecordAndList(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	other, err := f.s.Register(ctx, dto.RegisterReq{Name: "mcplog-other", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	f.s.RecordMCPCall(ctx, f.admin.ID, 7, "list_apis", "read", true, true, 12)
	f.s.RecordMCPCall(ctx, f.admin.ID, 7, "create_api", "write", false, false, 30)
	f.s.RecordMCPCall(ctx, f.admin.ID, 8, "list_docs", "read", true, true, 5)
	f.s.RecordMCPCall(ctx, other.ID, 9, "list_apis", "read", true, true, 1)

	res, err := f.s.ListMCPCallLogs(ctx, f.admin.ID, 0, "", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListMCPCallLogs: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 3 {
		t.Fatalf("total=%d items=%d, want 3", res.Total, len(res.Items))
	}
	if res.Items[0].ToolName != "list_docs" || res.Items[0].GroupName != "read" || res.Items[0].OK != 1 || res.Items[0].ReadOnly != 1 {
		t.Fatalf("最新记录不对: %+v", res.Items[0])
	}

	byToken, err := f.s.ListMCPCallLogs(ctx, f.admin.ID, 7, "", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil || byToken.Total != 2 {
		t.Fatalf("按令牌过滤: total=%d err=%v", byToken.Total, err)
	}
	byGroup, err := f.s.ListMCPCallLogs(ctx, f.admin.ID, 0, "write", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil || byGroup.Total != 1 || byGroup.Items[0].ToolName != "create_api" {
		t.Fatalf("按分组过滤: %+v err=%v", byGroup, err)
	}
	onlyFail, err := f.s.ListMCPCallLogs(ctx, f.admin.ID, 0, "", "", 0, page.Query{PageNum: 1, PageSize: 10})
	if err != nil || onlyFail.Total != 1 || onlyFail.Items[0].ToolName != "create_api" {
		t.Fatalf("按失败过滤: %+v err=%v", onlyFail, err)
	}
	byTool, err := f.s.ListMCPCallLogs(ctx, f.admin.ID, 0, "", "list", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil || byTool.Total != 2 {
		t.Fatalf("按工具过滤: total=%d err=%v", byTool.Total, err)
	}
	otherRes, err := f.s.ListMCPCallLogs(ctx, other.ID, 0, "", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil || otherRes.Total != 1 {
		t.Fatalf("用户隔离失效: total=%d err=%v", otherRes.Total, err)
	}
}

// TestOwnershipMigrationBlocked 归属迁移防护：更新接口/变量时携带其它项目的 project_id
// 不得把条目改挂到其它项目（跨项目越权迁移），项目归属必须保持原值。
func TestOwnershipMigrationBlocked(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	proj2, err := f.s.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "迁移目标项目"})
	if err != nil {
		t.Fatalf("CreateProject2: %v", err)
	}
	api, err := f.s.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "原位接口", URL: "/orig",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	// 更新接口时把 project_id 改成另一个项目 → 归属必须保持原项目
	upd, err := f.s.UpdateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiUpdateReq{
		ID: api.ID,
		ApiCreateReq: dto.ApiCreateReq{
			ProjectID: proj2.ID, ApiName: "迁移接口", URL: "/migrate",
		},
	})
	if err != nil {
		t.Fatalf("UpdateApi: %v", err)
	}
	if upd.ProjectID != f.proj.ID {
		t.Fatalf("接口不应被迁移到其它项目：got project_id=%d want %d", upd.ProjectID, f.proj.ID)
	}
	got, err := f.s.GetApi(ctx, f.admin.ID, f.admin.Type, api.ID)
	if err != nil || got.ProjectID != f.proj.ID {
		t.Fatalf("库中接口归属应保持原项目: %v %+v", err, got)
	}

	// 变量：更新时传入其它 project_id 也不得迁移
	v, err := f.s.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "mig_var", Value: strPtr("x"),
	})
	if err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}
	if _, err := f.s.UpdateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		ID: v.ID, Scope: model.VarScopeProject, ProjectID: proj2.ID, Name: "mig_var", Value: strPtr("y"),
	}); err != nil {
		t.Fatalf("UpdateVariable: %v", err)
	}
	stored, err := f.s.repo.GetVariable(ctx, v.ID)
	if err != nil || stored.ProjectID != f.proj.ID {
		t.Fatalf("库中变量归属应保持原项目: %v %+v", err, stored)
	}
}

// TestMCPCallLogUserIsolation HTTP 无关的服务层隔离：A 用户看不到 B 用户的调用记录，
// 且按 token_id 过滤不能读到他人令牌的调用记录。
func TestMCPCallLogUserIsolation(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	other, err := f.s.Register(ctx, dto.RegisterReq{Name: "log-other", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	f.s.RecordMCPCall(ctx, f.admin.ID, 11, "list_apis", "read", true, true, 3)
	f.s.RecordMCPCall(ctx, other.ID, 22, "create_api", "write", false, false, 9)

	// admin 用 other 的 token_id 过滤：结果必须为空（不能跨用户读取）
	res, err := f.s.ListMCPCallLogs(ctx, f.admin.ID, 22, "", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListMCPCallLogs: %v", err)
	}
	if res.Total != 0 {
		t.Fatalf("不能读到他人令牌的调用记录: total=%d %+v", res.Total, res.Items)
	}
	// 反向：other 看自己的应只有 1 条
	mine, err := f.s.ListMCPCallLogs(ctx, other.ID, 0, "", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil || mine.Total != 1 || mine.Items[0].ToolName != "create_api" {
		t.Fatalf("other 自己的记录不对: %v %+v", err, mine)
	}
}
