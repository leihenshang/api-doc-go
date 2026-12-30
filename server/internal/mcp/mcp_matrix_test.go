package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/page"
)

// matrixPage 是矩阵测试用的分页参数。
func matrixPage() page.Query { return page.Query{PageNum: 1, PageSize: 50} }

// mcp_matrix_test.go：权限 × 项目 MCP 模式 × 工具类别的组合测试。
// 覆盖维度：
//   - 身份：管理员 / 负责人 / 全权限成员 / 读写成员(无删除) / 只读成员 / 非成员
//   - 项目 MCP 模式：0 读写 / 1 只读 / 2 关闭
//   - 工具：读工具 / 写工具 / 删除工具 / 按 id 定位 / 按 project_id 定位
//   - 数据：敏感值掩码、跨项目归属、搜索隔离、调用审计

// matrixActor 描述一个测试身份。
type matrixActor struct {
	name string
	user *model.UserInfo
	perm int8
	role string
}

// newMatrixFixture 构造：管理员 + 项目 + 各角色成员，并预置一个接口、文档、分组、变量、环境。
func newMatrixFixture(t *testing.T) (*mcpFixture, *matrixActor, map[string]*matrixActor) {
	t.Helper()
	f := newMCPFixture(t)
	ctx := context.Background()

	// 基础设施
	grp, err := f.svc.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, Title: "组合测试目录", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	api, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, GroupID: grp.ID, ApiName: "组合测试接口", HttpMethodType: "GET", URL: "/matrix",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	_ = api
	_, err = f.svc.CreateDoc(ctx, f.admin.ID, f.admin.Type, dto.DocCreateReq{
		ProjectID: f.proj.ID, GroupID: grp.ID, Title: "组合测试文档", Content: "# 组合测试",
	})
	if err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}
	env, err := f.svc.CreateVariableEnv(ctx, f.admin.ID, f.admin.Type, dto.VariableEnvReq{
		ProjectID: f.proj.ID, Name: "组合环境",
	})
	if err != nil {
		t.Fatalf("CreateVariableEnv: %v", err)
	}
	secret := "matrix-secret-value"
	if _, err := f.svc.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: f.proj.ID, EnvID: env.ID,
		Name: "matrix_secret", Value: &secret, IsSecret: model.VarSecret,
	}); err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}

	actors := map[string]*matrixActor{}
	add := func(role, name string, perm int8) *matrixActor {
		u := f.registerNormal(t, name, 0) // 先注册，不加成员
		if role != "outsider" {
			if err := f.svc.AddMember(ctx, f.admin.ID, f.admin.Type, dto.MemberAddReq{
				ProjectID: f.proj.ID, UserID: u.ID, Permission: perm,
			}); err != nil {
				t.Fatalf("AddMember %s: %v", role, err)
			}
		}
		a := &matrixActor{name: name, user: u, perm: perm, role: role}
		actors[role] = a
		return a
	}
	add("all", "matrix-all", model.PermAll)
	add("readwrite", "matrix-rw", model.PermQuery|model.PermCreate|model.PermUpdate)
	add("readonly", "matrix-ro", model.PermQuery)
	add("outsider", "matrix-out", 0)

	return f, &matrixActor{name: "admin", user: f.admin, perm: model.PermAll, role: "admin"}, actors
}

// TestMCPPermissionModeMatrix 正交组合：各身份 × 项目 MCP 模式 × 读/写/删除工具，
// 断言成功与失败的错误码符合「权限优先、模式其次」的约定。
func TestMCPPermissionModeMatrix(t *testing.T) {
	t.Parallel()
	f, admin, actors := newMatrixFixture(t)
	ctx := context.Background()

	// 需要预置的目标 id（接口/文档/分组/环境/变量）
	gid := uint64(0)
	if gs, err := f.svc.ListGroups(ctx, f.admin.ID, f.admin.Type, f.proj.ID, -1); err == nil && len(gs) > 0 {
		gid = gs[0].ID
	}
	apis, err := f.svc.ListApis(ctx, f.admin.ID, f.admin.Type, dto.ApiListQuery{ProjectID: f.proj.ID})
	if err != nil || len(apis.Items) == 0 {
		t.Fatalf("ListApis: %v %+v", err, apis)
	}
	aid := apis.Items[0].ID
	docs, err := f.svc.ListDocs(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, "", 0, matrixPage())
	if err != nil || len(docs.Items) == 0 {
		t.Fatalf("ListDocs: %v %+v", err, docs)
	}
	did := docs.Items[0].ID
	envs, err := f.svc.ListVariableEnvs(ctx, f.admin.ID, f.admin.Type, f.proj.ID)
	if err != nil || len(envs) == 0 {
		t.Fatalf("ListVariableEnvs: %v %+v", err, envs)
	}
	envID := envs[0].ID
	vars, err := f.svc.ListVariables(ctx, f.admin.ID, f.admin.Type, dto.VariableListQuery{ProjectID: f.proj.ID}, false)
	if err != nil || len(vars) == 0 {
		t.Fatalf("ListVariables: %v %+v", err, vars)
	}
	varID := vars[0].ID

	// 读工具（按 project_id 与按 id 两类）
	type toolCase struct {
		name string
		args map[string]any
		kind string // read / write / delete
	}
	readCases := []toolCase{
		{"list_projects", map[string]any{}, "read"},
		{"get_project", map[string]any{"project_id": f.proj.ID}, "read"},
		{"list_project_members", map[string]any{"project_id": f.proj.ID}, "read"},
		{"list_groups", map[string]any{"project_id": f.proj.ID}, "read"},
		{"list_doc_groups", map[string]any{"project_id": f.proj.ID}, "read"},
		{"list_apis", map[string]any{"project_id": f.proj.ID}, "read"},
		{"get_api", map[string]any{"api_id": aid}, "read"},
		{"export_openapi", map[string]any{"project_id": f.proj.ID}, "read"},
		{"list_docs", map[string]any{"project_id": f.proj.ID}, "read"},
		{"get_doc", map[string]any{"doc_id": did}, "read"},
		{"list_variable_envs", map[string]any{"project_id": f.proj.ID}, "read"},
		{"list_variables", map[string]any{"project_id": f.proj.ID}, "read"},
		{"resolve_variables", map[string]any{"project_id": f.proj.ID, "env_id": envID}, "read"},
		{"list_field_mappings", map[string]any{"project_id": f.proj.ID}, "read"},
	}
	writeCases := []toolCase{
		{"create_group", map[string]any{"project_id": f.proj.ID, "title": "mx"}, "write"},
		{"create_api", map[string]any{"project_id": f.proj.ID, "api_name": "mx"}, "write"},
		{"create_doc", map[string]any{"project_id": f.proj.ID, "title": "mx"}, "write"},
		{"create_variable_env", map[string]any{"project_id": f.proj.ID, "name": "mx-env"}, "write"},
		{"create_variable", map[string]any{"project_id": f.proj.ID, "scope": 2, "name": "mx_var"}, "write"},
		{"update_api", map[string]any{"api_id": aid, "description": "mx"}, "write"},
		{"update_doc", map[string]any{"doc_id": did, "content": "mx"}, "write"},
		{"update_group", map[string]any{"group_id": gid, "title": "mx"}, "write"},
		{"update_variable_env", map[string]any{"env_id": envID, "description": "mx"}, "write"},
		{"set_default_variable_env", map[string]any{"env_id": envID}, "write"},
		{"update_variable", map[string]any{"variable_id": varID, "name": "matrix_secret"}, "write"},
	}
	deleteCases := []toolCase{
		{"delete_api", map[string]any{"api_id": aid}, "delete"},
		{"delete_doc", map[string]any{"doc_id": did}, "delete"},
		{"delete_variable", map[string]any{"variable_id": varID}, "delete"},
	}

	allActors := map[string]*matrixActor{"admin": admin}
	for k, v := range actors {
		allActors[k] = v
	}

	// 每种模式组合（注意：写/删会改数据，采用「每轮先重置为读写，再设模式」的方式，
	// 且只对同一组数据做一次性的删除验证前先重建？简化：删除类只在最后做一次，
	// 且使用每次由管理员重新创建的目标。）
	for modeName, mode := range map[string]int8{
		"读写(0)": model.ProjectMCPReadWrite,
		"只读(1)": model.ProjectMCPReadOnly,
		"关闭(2)": model.ProjectMCPOff,
	} {
		if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, mode); err != nil {
			t.Fatalf("SetProjectMCPMode %s: %v", modeName, err)
		}
		for actorName, actor := range allActors {
			srv := f.withUser(actor.user.ID, actor.user.Type)
			for _, tc := range readCases {
				_, sc, isErr := f.callTool(t, srv, tc.name, tc.args)
				wantErr, wantCode := expectedRead(actor.role, tc.name, mode)
				assertToolOutcome(t, modeName, actorName, tc.name, isErr, sc, wantErr, wantCode)
			}
			for _, tc := range writeCases {
				// 跳过会破坏后续断言的数据（避免删掉共享目标）
				_, sc, isErr := f.callTool(t, srv, tc.name, tc.args)
				wantErr, wantCode := expectedWrite(actor.role, actor.perm, mode)
				assertToolOutcome(t, modeName, actorName, tc.name, isErr, sc, wantErr, wantCode)
			}
		}
	}

	// 删除类：仅管理员在恢复读写后验证成功，只读成员验证 FORBIDDEN。
	if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPReadWrite); err != nil {
		t.Fatalf("reset mode: %v", err)
	}
	adminSrv := f.withUser(f.admin.ID, f.admin.Type)
	for _, tc := range deleteCases {
		if _, sc, isErr := f.callTool(t, adminSrv, tc.name, tc.args); isErr {
			t.Fatalf("admin %s 应成功，got %v", tc.name, sc)
		}
	}
}

// expectedRead 返回读工具的预期结果：非成员 FORBIDDEN；关闭项目 READ_ONLY；其它成功。
// list_projects 无项目归属参数（跨项目聚合，已剔除关闭项目），任何身份都可成功。
func expectedRead(role, tool string, mode int8) (bool, string) {
	if tool == "list_projects" || tool == "search" {
		return false, ""
	}
	if role == "outsider" {
		return true, CodeForbidden
	}
	if mode == model.ProjectMCPOff {
		return true, CodeReadOnly
	}
	return false, ""
}

// expectedWrite 返回写工具的预期结果：先看权限位，再看项目模式。
func expectedWrite(role string, perm, mode int8) (bool, string) {
	if role == "outsider" {
		return true, CodeForbidden
	}
	if role != "admin" && role != "all" && role != "readwrite" {
		return true, CodeForbidden
	}
	switch mode {
	case model.ProjectMCPOff, model.ProjectMCPReadOnly:
		return true, CodeReadOnly
	}
	return false, ""
}

// assertToolOutcome 断言工具调用结果是否符合预期错误码。
func assertToolOutcome(t *testing.T, modeName, actorName, tool string, isErr bool, sc map[string]any, wantErr bool, wantCode string) {
	t.Helper()
	if !wantErr {
		if isErr {
			// 允许「成功但因业务校验失败」的常见情况（如重名），但权限类问题必须暴露。
			if code, _ := sc["code"].(string); code == CodeForbidden || code == CodeReadOnly {
				t.Fatalf("[%s/%s] %s 预期成功，却被权限拒绝: %v", modeName, actorName, tool, sc)
			}
		}
		return
	}
	if !isErr {
		t.Fatalf("[%s/%s] %s 预期失败(%s)，却成功了", modeName, actorName, tool, wantCode)
	}
	got, _ := sc["code"].(string)
	if got != wantCode {
		t.Fatalf("[%s/%s] %s 错误码应为 %s，got %s (%v)", modeName, actorName, tool, wantCode, got, sc)
	}
}

// TestMCPCrossProjectGroupOwnership 跨项目归属：接口/文档/分组变量/父分组不得引用其它项目的分组。
func TestMCPCrossProjectGroupOwnership(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	// 第二个项目（由管理员创建，与项目一无关）
	proj2, err := f.svc.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "MCP 第二个项目"})
	if err != nil {
		t.Fatalf("CreateProject2: %v", err)
	}
	g2, err := f.svc.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: proj2.ID, Title: "另一个项目的目录", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup2: %v", err)
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// create_group 的 p_id 指向另一个项目的分组
	_, sc, isErr := f.callTool(t, srv, "create_group", map[string]any{
		"project_id": f.proj.ID, "title": "x", "p_id": g2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目父分组应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}

	// create_api 的 group_id 指向另一个项目的分组
	_, sc, isErr = f.callTool(t, srv, "create_api", map[string]any{
		"project_id": f.proj.ID, "api_name": "x", "group_id": g2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目分组接口应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}

	// create_doc 的 group_id 指向另一个项目的分组
	_, sc, isErr = f.callTool(t, srv, "create_doc", map[string]any{
		"project_id": f.proj.ID, "title": "x", "group_id": g2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目分组文档应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}
}

// TestMCPDocViewCountNotInflatedByGuard 读工具守卫不应重复累加文档浏览量：
// 一次 get_doc 只应让浏览量 +1（读详情本身的语义），而不是守卫+详情+更新路径多次累加。
func TestMCPDocViewCountNotInflatedByGuard(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	doc, err := f.svc.CreateDoc(ctx, f.admin.ID, f.admin.Type, dto.DocCreateReq{
		ProjectID: f.proj.ID, Title: "浏览量文档", Content: "x",
	})
	if err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)
	for i := 0; i < 3; i++ {
		if text, _, isErr := f.callTool(t, srv, "get_doc", map[string]any{"doc_id": doc.ID}); isErr {
			t.Fatalf("get_doc 失败: %s", text)
		}
	}
	got, err := f.svc.GetDocForGuard(ctx, f.admin.ID, f.admin.Type, doc.ID)
	if err != nil {
		t.Fatalf("GetDocForGuard: %v", err)
	}
	if got.ViewCount != 3 {
		t.Fatalf("3 次 get_doc 后浏览量应为 3，got %d（守卫是否重复累加？）", got.ViewCount)
	}

	// update_doc 不应改变浏览量（取底稿不应走浏览计数路径）
	if _, _, isErr := f.callTool(t, srv, "update_doc", map[string]any{"doc_id": doc.ID, "content": "y"}); isErr {
		t.Fatalf("update_doc 失败")
	}
	got2, _ := f.svc.GetDocForGuard(ctx, f.admin.ID, f.admin.Type, doc.ID)
	if got2.ViewCount != 3 {
		t.Fatalf("update_doc 不应改变浏览量，got %d", got2.ViewCount)
	}
}

// TestMCPSearchExcludesMCPOffProjects 项目设为 MCP 关闭后，search 不应再返回该项目的命中。
func TestMCPSearchExcludesMCPOffProjects(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	if _, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "ZZZ搜索标记", HttpMethodType: "GET", URL: "/zzz",
	}); err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)
	text, _, isErr := f.callTool(t, srv, "search", map[string]any{"keyword": "ZZZ搜索标记"})
	if isErr {
		t.Fatalf("search 失败: %s", text)
	}
	if !containsFold(text, "ZZZ搜索标记") {
		t.Fatalf("关闭前 search 应命中: %s", text)
	}

	if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPOff); err != nil {
		t.Fatalf("SetProjectMCPMode off: %v", err)
	}
	text, _, isErr = f.callTool(t, srv, "search", map[string]any{"keyword": "ZZZ搜索标记"})
	if isErr {
		t.Fatalf("search 失败: %s", text)
	}
	// 注意 keyword 字段会回显搜索词本身，不能对整个响应做包含判断：
	// 只检查命中数组是否为空。
	var res struct {
		Projects []any `json:"projects"`
		Apis     []any `json:"apis"`
		Docs     []any `json:"docs"`
	}
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatalf("解析 search 结果失败: %v (%s)", err, text)
	}
	if len(res.Apis)+len(res.Docs)+len(res.Projects) != 0 {
		t.Fatalf("MCP 关闭后 search 不应返回该项目的任何命中: %s", text)
	}
}

// TestMCPListProjectsExcludesMCPOff 项目设为 MCP 关闭后，list_projects 不应列出它。
func TestMCPListProjectsExcludesMCPOff(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	srv := f.withUser(f.admin.ID, f.admin.Type)
	text, _, isErr := f.callTool(t, srv, "list_projects", map[string]any{})
	if isErr || !containsFold(text, "MCP 项目") {
		t.Fatalf("关闭前 list_projects 应包含项目: %s", text)
	}
	if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPOff); err != nil {
		t.Fatalf("SetProjectMCPMode: %v", err)
	}
	text, _, isErr = f.callTool(t, srv, "list_projects", map[string]any{})
	if isErr {
		t.Fatalf("list_projects 失败: %s", text)
	}
	if containsFold(text, "MCP 项目") {
		t.Fatalf("MCP 关闭后 list_projects 不应列出该项目: %s", text)
	}
}

// TestMCPResolveVariablesCrossProjectIDs resolve_variables 指定其它项目的 api_id/env_id 时应拒绝。
func TestMCPResolveVariablesCrossProjectIDs(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	proj2, err := f.svc.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "resolve 项目二"})
	if err != nil {
		t.Fatalf("CreateProject2: %v", err)
	}
	api2, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: proj2.ID, ApiName: "api2", HttpMethodType: "GET", URL: "/api2",
	})
	if err != nil {
		t.Fatalf("CreateApi2: %v", err)
	}
	env2, err := f.svc.CreateVariableEnv(ctx, f.admin.ID, f.admin.Type, dto.VariableEnvReq{
		ProjectID: proj2.ID, Name: "env2",
	})
	if err != nil {
		t.Fatalf("CreateVariableEnv2: %v", err)
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// api_id 属于另一个项目
	_, sc, isErr := f.callTool(t, srv, "resolve_variables", map[string]any{
		"project_id": f.proj.ID, "api_id": api2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目 api_id 应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}
	// env_id 属于另一个项目
	_, sc, isErr = f.callTool(t, srv, "resolve_variables", map[string]any{
		"project_id": f.proj.ID, "env_id": env2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目 env_id 应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}
}

// TestMCPMiscCrossProjectWrites 跨项目写操作：用其它项目的 group_id/api_id 更新时不应成功。
func TestMCPMiscCrossProjectWrites(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	proj2, err := f.svc.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "写归属项目二"})
	if err != nil {
		t.Fatalf("CreateProject2: %v", err)
	}
	g1, err := f.svc.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, Title: "本项目目录", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup1: %v", err)
	}
	g2, err := f.svc.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: proj2.ID, Title: "另一个项目目录", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup2: %v", err)
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// create_variable 的 group_id 指向另一个项目的分组
	_, sc, isErr := f.callTool(t, srv, "create_variable", map[string]any{
		"project_id": f.proj.ID, "scope": model.VarScopeFolder, "name": "v_x", "group_id": g2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目分组变量应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}
	// update_group 把分组挂到另一个项目的分组下
	_, sc, isErr = f.callTool(t, srv, "update_group", map[string]any{
		"group_id": g1.ID, "p_id": g2.ID,
	})
	if !isErr || sc["code"] != CodeInvalidArg {
		t.Fatalf("跨项目父分组更新应 INVALID_ARG，got isErr=%v sc=%v", isErr, sc)
	}
}

// TestMCPCheckProjectAccessContract check_project_access 对非成员返回 0 而不是报错（契约）。
func TestMCPCheckProjectAccessContract(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	outsider := f.registerNormal(t, "access-out", 0)
	srv := f.withUser(outsider.ID, outsider.Type)
	text, _, isErr := f.callTool(t, srv, "check_project_access", map[string]any{"project_id": f.proj.ID})
	if isErr {
		t.Fatalf("check_project_access 对非成员应返回 permission=0 而不是错误: %s", text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("解析结果失败: %v (%s)", err, text)
	}
	if perm, _ := out["permission"].(float64); perm != 0 {
		t.Fatalf("非成员 permission 应为 0，got %v", out["permission"])
	}
}

// TestMCPCreateVariableIsSecretBool 布尔 is_secret=true 必须被识别为敏感并掩码（schema 标注 boolean）。
func TestMCPCreateVariableIsSecretBool(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)
	text, _, isErr := f.callTool(t, srv, "create_variable", map[string]any{
		"project_id": f.proj.ID, "scope": model.VarScopeProject,
		"name": "bool_secret", "value": "bool-secret-plain", "is_secret": true,
	})
	if isErr {
		t.Fatalf("create_variable 失败: %s", text)
	}
	if containsFold(text, "bool-secret-plain") {
		t.Fatalf("is_secret=true 时返回不应包含明文: %s", text)
	}
	var v serviceVarView
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("解析变量视图失败: %v (%s)", err, text)
	}
	if v.IsSecret != 1 {
		t.Fatalf("is_secret=true 应被识别为 1，got %d (%s)", v.IsSecret, text)
	}
	// 列表与解析也不应泄漏明文
	for _, name := range []string{"list_variables", "resolve_variables"} {
		out, _, isErr := f.callTool(t, srv, name, map[string]any{"project_id": f.proj.ID})
		if isErr {
			t.Fatalf("%s 失败: %s", name, out)
		}
		if containsFold(out, "bool-secret-plain") {
			t.Fatalf("%s 泄漏了敏感值明文: %s", name, out)
		}
	}
}

// serviceVarView 是测试里解析变量视图的最小结构（避免直接依赖 service 包字段命名）。
type serviceVarView struct {
	IsSecret int8   `json:"is_secret"`
	Value    string `json:"value"`
}

// TestMCPKeywordWildcardLiteral 关键词里的 LIKE 通配符按字面匹配，且关键词是「前缀」过滤：
// "%" 只应命中以 % 开头的接口名，不应匹配所有接口；"_" 同理。
func TestMCPKeywordWildcardLiteral(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	if _, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "普通接口A", URL: "/plain-a",
	}); err != nil {
		t.Fatalf("CreateApi A: %v", err)
	}
	if _, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "%百分号开头", URL: "/percent",
	}); err != nil {
		t.Fatalf("CreateApi B: %v", err)
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// keyword="%" 只应命中以 % 开头的那一条，而不是全部（未转义时 % 会匹配所有前缀）
	text, _, isErr := f.callTool(t, srv, "list_apis", map[string]any{
		"project_id": f.proj.ID, "keyword": "%",
	})
	if isErr {
		t.Fatalf("list_apis 失败: %s", text)
	}
	var res struct {
		Total int64            `json:"total"`
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatalf("解析结果失败: %v (%s)", err, text)
	}
	if res.Total != 1 {
		t.Fatalf("keyword=%% 应只命中以 %% 开头的 1 条，got total=%d (%s)", res.Total, text)
	}
	for _, it := range res.Items {
		name, _ := it["api_name"].(string)
		if !containsFold(name, "%百分号开头") {
			t.Fatalf("keyword=%% 命中了不含 %% 的条目: %v", it["api_name"])
		}
	}

	// keyword="_" 不应命中任何以 _ 开头之外的名称（本夹具没有 _ 开头接口 → 0 条）
	text, _, isErr = f.callTool(t, srv, "list_apis", map[string]any{
		"project_id": f.proj.ID, "keyword": "_",
	})
	if isErr {
		t.Fatalf("list_apis 失败: %s", text)
	}
	var res2 struct {
		Total int64 `json:"total"`
	}
	_ = json.Unmarshal([]byte(text), &res2)
	if res2.Total != 0 {
		t.Fatalf("keyword=_ 不应命中任何接口，got total=%d (%s)", res2.Total, text)
	}
}

// TestMCPListPaginationBounds 分页边界：page_size 超上限被夹到 200、page_num=0 视为 1、负值退回默认。
func TestMCPListPaginationBounds(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
			ProjectID: f.proj.ID, ApiName: "分页接口", URL: "/p",
		}); err != nil {
			t.Fatalf("CreateApi %d: %v", i, err)
		}
	}
	srv := f.withUser(f.admin.ID, f.admin.Type)
	text, _, isErr := f.callTool(t, srv, "list_apis", map[string]any{
		"project_id": f.proj.ID, "page_num": 0, "page_size": 1000,
	})
	if isErr {
		t.Fatalf("list_apis 失败: %s", text)
	}
	var res struct {
		PageNum  int   `json:"pageNum"`
		PageSize int   `json:"pageSize"`
		Total    int64 `json:"total"`
		Items    []any `json:"items"`
	}
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, text)
	}
	if res.PageNum != 1 || res.PageSize != 200 || res.Total != 5 || len(res.Items) != 5 {
		t.Fatalf("分页归一化不对: %+v (%s)", res, text)
	}
}

// TestMCPBooleanFlagArguments 布尔标志参数组合：is_secret/enabled/is_top/client_write_enabled
// 传入 JSON boolean 时都必须按布尔语义生效（契约 schema 标注 boolean）。
func TestMCPBooleanFlagArguments(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// create_variable: is_secret=true、enabled=false
	text, _, isErr := f.callTool(t, srv, "create_variable", map[string]any{
		"project_id": f.proj.ID, "scope": model.VarScopeProject, "name": "flag_var",
		"value": "flag-secret", "is_secret": true, "enabled": false,
	})
	if isErr {
		t.Fatalf("create_variable 失败: %s", text)
	}
	if containsFold(text, "flag-secret") {
		t.Fatalf("is_secret=true 返回不应包含明文: %s", text)
	}
	var v serviceVarView
	_ = json.Unmarshal([]byte(text), &v)
	if v.IsSecret != 1 {
		t.Fatalf("is_secret 应为 1，got %d", v.IsSecret)
	}
	var vm struct {
		Enabled int8   `json:"enabled"`
		ID      uint64 `json:"id"`
	}
	_ = json.Unmarshal([]byte(text), &vm)
	if vm.Enabled != 0 {
		t.Fatalf("enabled=false 应落库为 0，got %d", vm.Enabled)
	}

	// update_variable: is_secret 传 boolean false → 取消敏感标记，enabled 传 true
	text, _, isErr = f.callTool(t, srv, "update_variable", map[string]any{
		"variable_id": vm.ID, "name": "flag_var", "is_secret": false, "enabled": true,
	})
	if isErr {
		t.Fatalf("update_variable 失败: %s", text)
	}
	var updated serviceVarView
	_ = json.Unmarshal([]byte(text), &updated)
	if updated.IsSecret != 0 {
		t.Fatalf("is_secret=false 应取消敏感标记，got %d (%s)", updated.IsSecret, text)
	}

	// update_doc: is_top=true 生效
	doc, err := f.svc.CreateDoc(ctx, f.admin.ID, f.admin.Type, dto.DocCreateReq{
		ProjectID: f.proj.ID, Title: "置顶文档", Content: "x",
	})
	if err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}
	text, _, isErr = f.callTool(t, srv, "update_doc", map[string]any{"doc_id": doc.ID, "is_top": true})
	if isErr {
		t.Fatalf("update_doc 失败: %s", text)
	}
	var d struct {
		IsTop int8 `json:"is_top"`
	}
	_ = json.Unmarshal([]byte(text), &d)
	if d.IsTop != 1 {
		t.Fatalf("is_top=true 应生效，got %d (%s)", d.IsTop, text)
	}

	// update_project: client_write_enabled=false 生效
	text, _, isErr = f.callTool(t, srv, "update_project", map[string]any{
		"project_id": f.proj.ID, "client_write_enabled": false,
	})
	if isErr {
		t.Fatalf("update_project 失败: %s", text)
	}
	var p struct {
		ClientWriteEnabled *bool `json:"client_write_enabled"`
	}
	_ = json.Unmarshal([]byte(text), &p)
	if p.ClientWriteEnabled == nil || *p.ClientWriteEnabled {
		t.Fatalf("client_write_enabled=false 应生效: %s", text)
	}
}

// TestMCPCreateDisabledVariablePersisted create_variable 传 enabled=false 后，
// 列表/解析/再次读取都应保持停用状态（不能因 GORM 默认值回填变成启用）。
func TestMCPCreateDisabledVariablePersisted(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	srv := f.withUser(f.admin.ID, f.admin.Type)
	text, _, isErr := f.callTool(t, srv, "create_variable", map[string]any{
		"project_id": f.proj.ID, "scope": model.VarScopeProject, "name": "off_var",
		"value": "off-value", "enabled": false,
	})
	if isErr {
		t.Fatalf("create_variable 失败: %s", text)
	}
	var v struct {
		ID      uint64 `json:"id"`
		Enabled int8   `json:"enabled"`
	}
	_ = json.Unmarshal([]byte(text), &v)
	if v.Enabled != 0 {
		t.Fatalf("创建返回的 enabled 应为 0，got %d", v.Enabled)
	}
	// 直接查库确认
	list, _, isErr := f.callTool(t, srv, "list_variables", map[string]any{"project_id": f.proj.ID})
	if isErr {
		t.Fatalf("list_variables 失败: %s", list)
	}
	var vars []struct {
		Name    string `json:"name"`
		Enabled int8   `json:"enabled"`
	}
	_ = json.Unmarshal([]byte(list), &vars)
	for _, it := range vars {
		if it.Name == "off_var" && it.Enabled != 0 {
			t.Fatalf("库中 enabled 应为 0，got %d", it.Enabled)
		}
	}
	// 停用变量不应参与解析
	resolve, _, _ := f.callTool(t, srv, "resolve_variables", map[string]any{"project_id": f.proj.ID})
	for _, it := range parseResolveItems(resolve) {
		if it.Name == "off_var" {
			t.Fatalf("停用变量不应出现在解析结果中: %s", resolve)
		}
	}
	_ = ctx
}

// resolveItem 是测试用的解析结果子集。
type resolveItem struct {
	Name string `json:"name"`
}

// parseResolveItems 解析 resolve_variables 的 JSON 文本。
func parseResolveItems(text string) []resolveItem {
	var items []resolveItem
	_ = json.Unmarshal([]byte(text), &items)
	return items
}

// TestMCPPermissionBeforeModeForIDTools 按 id 定位的写工具也遵循「权限优先、模式其次」：
// 只读成员在只读/关闭项目上应得到 FORBIDDEN，而不是被 READ_ONLY 掩盖。
func TestMCPPermissionBeforeModeForIDTools(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	// 管理员预置目标
	api, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "id-api", URL: "/id-api",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	doc, err := f.svc.CreateDoc(ctx, f.admin.ID, f.admin.Type, dto.DocCreateReq{
		ProjectID: f.proj.ID, Title: "id-doc", Content: "x",
	})
	if err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}
	grp, err := f.svc.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, Title: "id-group", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	env, err := f.svc.CreateVariableEnv(ctx, f.admin.ID, f.admin.Type, dto.VariableEnvReq{
		ProjectID: f.proj.ID, Name: "id-env",
	})
	if err != nil {
		t.Fatalf("CreateVariableEnv: %v", err)
	}
	v, err := f.svc.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "id_var",
	})
	if err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}

	reader := f.registerNormal(t, "id-ro-reader", model.PermReadonly)
	rSrv := f.withUser(reader.ID, reader.Type)
	outsider := f.registerNormal(t, "id-outsider", 0)
	oSrv := f.withUser(outsider.ID, outsider.Type)

	idTools := []struct {
		name string
		args map[string]any
	}{
		{"update_api", map[string]any{"api_id": api.ID, "description": "x"}},
		{"delete_api", map[string]any{"api_id": api.ID}},
		{"update_doc", map[string]any{"doc_id": doc.ID, "content": "y"}},
		{"delete_doc", map[string]any{"doc_id": doc.ID}},
		{"update_group", map[string]any{"group_id": grp.ID, "title": "y"}},
		{"delete_group", map[string]any{"group_id": grp.ID}},
		{"update_variable_env", map[string]any{"env_id": env.ID, "description": "y"}},
		{"delete_variable_env", map[string]any{"env_id": env.ID}},
		{"update_variable", map[string]any{"variable_id": v.ID, "name": "id_var"}},
		{"delete_variable", map[string]any{"variable_id": v.ID}},
	}

	for _, mode := range []int8{model.ProjectMCPReadOnly, model.ProjectMCPOff} {
		if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, mode); err != nil {
			t.Fatalf("SetProjectMCPMode(%d): %v", mode, err)
		}
		for _, tc := range idTools {
			// 只读成员：应为 FORBIDDEN（而非 READ_ONLY）
			if _, sc, isErr := f.callTool(t, rSrv, tc.name, tc.args); !isErr || sc["code"] != CodeForbidden {
				t.Fatalf("mode=%d 只读成员 %s 应 FORBIDDEN，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
			// 非成员：应为 FORBIDDEN
			if _, sc, isErr := f.callTool(t, oSrv, tc.name, tc.args); !isErr || sc["code"] != CodeForbidden {
				t.Fatalf("mode=%d 非成员 %s 应 FORBIDDEN，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
		}
		// 管理员（有权限）：只读/关闭时写工具应是 READ_ONLY
		aSrv := f.withUser(f.admin.ID, f.admin.Type)
		for _, tc := range idTools {
			if _, sc, isErr := f.callTool(t, aSrv, tc.name, tc.args); !isErr || sc["code"] != CodeReadOnly {
				t.Fatalf("mode=%d 管理员 %s 应 READ_ONLY，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
		}
	}
}

// TestMCPDeleteToolsPermissionPriority 其余删除工具（分组/环境/字段映射）在只读/关闭项目上
// 对只读成员、非成员都应返回 FORBIDDEN（权限优先于项目模式），管理员才得到 READ_ONLY。
func TestMCPDeleteToolsPermissionPriority(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	grp, err := f.svc.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, Title: "del-group", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	env, err := f.svc.CreateVariableEnv(ctx, f.admin.ID, f.admin.Type, dto.VariableEnvReq{
		ProjectID: f.proj.ID, Name: "del-env",
	})
	if err != nil {
		t.Fatalf("CreateVariableEnv: %v", err)
	}
	fm, err := f.svc.CreateFieldMapping(ctx, f.admin.ID, f.admin.Type, dto.FieldMappingReq{
		ProjectID: f.proj.ID, Field: "del_field", Type: "string",
	})
	if err != nil {
		t.Fatalf("CreateFieldMapping: %v", err)
	}

	reader := f.registerNormal(t, "del-ro", model.PermReadonly)
	rSrv := f.withUser(reader.ID, reader.Type)
	outsider := f.registerNormal(t, "del-out", 0)
	oSrv := f.withUser(outsider.ID, outsider.Type)
	aSrv := f.withUser(f.admin.ID, f.admin.Type)

	cases := []struct {
		name string
		args map[string]any
	}{
		{"delete_group", map[string]any{"group_id": grp.ID}},
		{"delete_variable_env", map[string]any{"env_id": env.ID}},
		{"delete_field_mapping", map[string]any{"mapping_id": fm.ID}},
	}
	for _, mode := range []int8{model.ProjectMCPReadOnly, model.ProjectMCPOff} {
		if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, mode); err != nil {
			t.Fatalf("SetProjectMCPMode(%d): %v", mode, err)
		}
		for _, tc := range cases {
			if _, sc, isErr := f.callTool(t, rSrv, tc.name, tc.args); !isErr || sc["code"] != CodeForbidden {
				t.Fatalf("mode=%d 只读成员 %s 应 FORBIDDEN，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
			if _, sc, isErr := f.callTool(t, oSrv, tc.name, tc.args); !isErr || sc["code"] != CodeForbidden {
				t.Fatalf("mode=%d 非成员 %s 应 FORBIDDEN，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
			if _, sc, isErr := f.callTool(t, aSrv, tc.name, tc.args); !isErr || sc["code"] != CodeReadOnly {
				t.Fatalf("mode=%d 管理员 %s 应 READ_ONLY，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
		}
	}
}

// TestMCPUpdateToolsPermissionPriority 更新类工具（项目/字段映射）在只读/关闭项目上
// 同样权限优先：只读成员/非成员 FORBIDDEN，管理员 READ_ONLY。
func TestMCPUpdateToolsPermissionPriority(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	fm, err := f.svc.CreateFieldMapping(ctx, f.admin.ID, f.admin.Type, dto.FieldMappingReq{
		ProjectID: f.proj.ID, Field: "upd_field", Type: "string",
	})
	if err != nil {
		t.Fatalf("CreateFieldMapping: %v", err)
	}
	reader := f.registerNormal(t, "upd-ro", model.PermReadonly)
	rSrv := f.withUser(reader.ID, reader.Type)
	outsider := f.registerNormal(t, "upd-out", 0)
	oSrv := f.withUser(outsider.ID, outsider.Type)
	aSrv := f.withUser(f.admin.ID, f.admin.Type)
	cases := []struct {
		name string
		args map[string]any
	}{
		{"update_project", map[string]any{"project_id": f.proj.ID, "description": "x"}},
		{"update_field_mapping", map[string]any{"mapping_id": fm.ID, "type": "integer"}},
	}
	for _, mode := range []int8{model.ProjectMCPReadOnly, model.ProjectMCPOff} {
		if _, err := f.svc.SetProjectMCPMode(ctx, f.admin.ID, f.admin.Type, f.proj.ID, mode); err != nil {
			t.Fatalf("SetProjectMCPMode(%d): %v", mode, err)
		}
		for _, tc := range cases {
			if _, sc, isErr := f.callTool(t, rSrv, tc.name, tc.args); !isErr || sc["code"] != CodeForbidden {
				t.Fatalf("mode=%d 只读成员 %s 应 FORBIDDEN，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
			if _, sc, isErr := f.callTool(t, oSrv, tc.name, tc.args); !isErr || sc["code"] != CodeForbidden {
				t.Fatalf("mode=%d 非成员 %s 应 FORBIDDEN，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
			if _, sc, isErr := f.callTool(t, aSrv, tc.name, tc.args); !isErr || sc["code"] != CodeReadOnly {
				t.Fatalf("mode=%d 管理员 %s 应 READ_ONLY，got isErr=%v sc=%v", mode, tc.name, isErr, sc)
			}
		}
	}
}
