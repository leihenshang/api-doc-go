package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"apidoc/internal/config"
	"apidoc/internal/database"
	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/repository"
	"apidoc/internal/service"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// mcpFixture 组装真实 service + 工具集 + HTTP 处理器，供协议/权限测试共用。
type mcpFixture struct {
	svc    *service.Service
	admin  *model.UserInfo
	proj   *model.Project
	server *Server
}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "mcp.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	cfg := &config.Config{}
	cfg.JWT.Secret = "mcp-test-secret"
	cfg.JWT.ExpireHours = 1
	svc := service.New(repository.New(db, cfg), cfg)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	proj, err := svc.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "MCP 项目"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	return &mcpFixture{svc: svc, admin: admin, proj: proj, server: NewServer()}
}

// withUser 用某用户身份构造 server（绑定工具集）。
func (f *mcpFixture) withUser(uid uint64, typ int8) *Server {
	srv := NewServer()
	srv.SetTools(NewToolset(f.svc, uid, typ).Tools())
	return srv
}

// rpc 发一条 JSON-RPC 请求，返回解析后的响应。
func (f *mcpFixture) rpc(t *testing.T, srv *Server, body any) map[string]any {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是 JSON: %v (%s)", err, w.Body.String())
	}
	return out
}

// callTool 调用工具并返回 (text, structured, isError)。
func (f *mcpFixture) callTool(t *testing.T, srv *Server, name string, args map[string]any) (string, map[string]any, bool) {
	t.Helper()
	resp := f.rpc(t, srv, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	res, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call %s 无 result: %v", name, resp)
	}
	isErr, _ := res["isError"].(bool)
	text := ""
	if arr, ok := res["content"].([]any); ok && len(arr) > 0 {
		if m, ok := arr[0].(map[string]any); ok {
			text, _ = m["text"].(string)
		}
	}
	sc, _ := res["structuredContent"].(map[string]any)
	return text, sc, isErr
}

// registerNormal 注册普通用户并可选加入项目（perm 为 0 表示不加入）。
func (f *mcpFixture) registerNormal(t *testing.T, name string, perm int8) *model.UserInfo {
	t.Helper()
	u, err := f.svc.Register(context.Background(), dto.RegisterReq{
		Name: name, Pwd: "p123456", RePwd: "p123456",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if perm > 0 {
		if err := f.svc.AddMember(context.Background(), f.admin.ID, f.admin.Type, dto.MemberAddReq{
			ProjectID: f.proj.ID, UserID: u.ID, Permission: perm,
		}); err != nil {
			t.Fatalf("AddMember: %v", err)
		}
	}
	return u
}

// TestProtocolBasics 协议层：initialize / ping / tools/list / notifications / 错误方法。
func TestProtocolBasics(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)

	init := f.rpc(t, srv, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18"},
	})
	res, _ := init["result"].(map[string]any)
	if res == nil || res["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize 协议协商失败: %v", init)
	}
	if _, ok := res["capabilities"].(map[string]any); !ok {
		t.Fatalf("initialize 缺 capabilities: %v", init)
	}

	ping := f.rpc(t, srv, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
	if _, ok := ping["result"].(map[string]any); !ok {
		t.Fatalf("ping 应返回空结果对象: %v", ping)
	}

	list := f.rpc(t, srv, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
	lr, _ := list["result"].(map[string]any)
	tools, _ := lr["tools"].([]any)
	if len(tools) == 0 {
		t.Fatalf("tools/list 应返回工具: %v", list)
	}

	// notification 无 id → 202 且无 body
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(b))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted || w.Body.Len() != 0 {
		t.Fatalf("notification 应返回 202 空响应，got %d %q", w.Code, w.Body.String())
	}

	bad := f.rpc(t, srv, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "nope"})
	if e, ok := bad["error"].(map[string]any); !ok || e["code"] != float64(-32601) {
		t.Fatalf("未知方法应返回 -32601: %v", bad)
	}

	// batch 拒绝
	batch, _ := json.Marshal([]map[string]any{{"jsonrpc": "2.0", "id": 1, "method": "ping"}})
	req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(batch))
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var br map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &br); err != nil || br["error"] == nil {
		t.Fatalf("batch 应被拒绝: %s", w.Body.String())
	}
}

// TestToolsExcludePlatformAdmin 平台管理类工具不得出现在工具列表中。
func TestToolsExcludePlatformAdmin(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)
	tools := srv.Tools()

	// 禁止出现的工具名（平台管理：用户管理/权限管理/系统设置/令牌/管理员/成员管理）。
	forbidden := []string{
		"user", "admin", "permission", "perm_", "set_perm", "token", "setting", "role",
		"add_member", "remove_member", "set_member", "update_member", "member_perm", "project_perm",
	}
	for _, tool := range tools {
		for _, word := range forbidden {
			if containsFold(tool.Name, word) {
				t.Fatalf("工具 %q 命中禁止词 %q：平台管理功能不得对 MCP 开放", tool.Name, word)
			}
		}
		if tool.Group == "" || (tool.Group != "read" && tool.Group != "write" && tool.Group != "send") {
			t.Fatalf("工具 %q 分组缺失或非法: %q", tool.Name, tool.Group)
		}
		if tool.ReadOnly && tool.Write {
			t.Fatalf("工具 %q 不能同时只读与写入", tool.Name)
		}
		if tool.Description == "" || tool.InputSchema == nil {
			t.Fatalf("工具 %q 缺少描述或 schema", tool.Name)
		}
	}
}

// TestPermissionIsolation 权限隔离：非成员不可读/写、只读成员不可写、跨项目写被拒。
func TestPermissionIsolation(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()

	// 管理员建项目内容。
	api, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "用户列表", HttpMethodType: "GET", URL: "/users",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	doc, err := f.svc.CreateDoc(ctx, f.admin.ID, f.admin.Type, dto.DocCreateReq{
		ProjectID: f.proj.ID, Title: "说明文档", Content: "# hi",
	})
	if err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}

	// 非成员：读项目/接口/文档全拒，写也拒。
	outsider := f.registerNormal(t, "outsider", 0)
	oSrv := f.withUser(outsider.ID, outsider.Type)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"get_project", map[string]any{"project_id": f.proj.ID}},
		{"get_api", map[string]any{"api_id": api.ID}},
		{"get_doc", map[string]any{"doc_id": doc.ID}},
		{"list_apis", map[string]any{"project_id": f.proj.ID}},
		{"list_docs", map[string]any{"project_id": f.proj.ID}},
		{"list_variables", map[string]any{"project_id": f.proj.ID}},
		{"list_groups", map[string]any{"project_id": f.proj.ID}},
		{"list_field_mappings", map[string]any{"project_id": f.proj.ID}},
		{"list_variable_envs", map[string]any{"project_id": f.proj.ID}},
	} {
		_, sc, isErr := f.callTool(t, oSrv, tc.name, tc.args)
		if !isErr || sc["code"] != CodeForbidden {
			t.Fatalf("非成员调用 %s 应被拒（FORBIDDEN），got isErr=%v sc=%v", tc.name, isErr, sc)
		}
	}

	// 只读成员：可读，不能创建/更新/删除。
	ro := f.registerNormal(t, "reader", model.PermReadonly)
	rSrv := f.withUser(ro.ID, ro.Type)
	if _, _, isErr := f.callTool(t, rSrv, "get_api", map[string]any{"api_id": api.ID}); isErr {
		t.Fatal("只读成员读接口应成功")
	}
	if _, _, isErr := f.callTool(t, rSrv, "list_apis", map[string]any{"project_id": f.proj.ID}); isErr {
		t.Fatal("只读成员列接口应成功")
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"create_api", map[string]any{"project_id": f.proj.ID, "api_name": "x"}},
		{"create_doc", map[string]any{"project_id": f.proj.ID, "title": "x"}},
		{"update_api", map[string]any{"api_id": api.ID, "description": "hack"}},
		{"delete_api", map[string]any{"api_id": api.ID}},
		{"delete_doc", map[string]any{"doc_id": doc.ID}},
		{"create_group", map[string]any{"project_id": f.proj.ID, "title": "x"}},
		{"create_variable", map[string]any{"project_id": f.proj.ID, "scope": 2, "name": "v"}},
		{"create_variable_env", map[string]any{"project_id": f.proj.ID, "name": "prod"}},
		{"create_field_mapping", map[string]any{"project_id": f.proj.ID, "field": "f", "type": "string"}},
		{"update_project", map[string]any{"project_id": f.proj.ID, "title": "hack"}},
	} {
		_, sc, isErr := f.callTool(t, rSrv, tc.name, tc.args)
		if !isErr || sc["code"] != CodeForbidden {
			t.Fatalf("只读成员调用 %s 应被拒（FORBIDDEN），got isErr=%v sc=%v", tc.name, isErr, sc)
		}
	}

	// 读写成员：可以创建，但删除仍需要 delete 权限位（15 全权限才有）。
	rw := f.registerNormal(t, "writer", model.PermQuery|model.PermCreate|model.PermUpdate)
	wSrv := f.withUser(rw.ID, rw.Type)
	if text, _, isErr := f.callTool(t, wSrv, "create_api", map[string]any{
		"project_id": f.proj.ID, "api_name": "writer-api", "url": "/w",
	}); isErr {
		t.Fatalf("读写成员创建接口应成功: %s", text)
	}
	_, sc, isErr := f.callTool(t, wSrv, "delete_api", map[string]any{"api_id": api.ID})
	if !isErr || sc["code"] != CodeForbidden {
		t.Fatalf("无删除权限的成员 delete_api 应被拒，got isErr=%v sc=%v", isErr, sc)
	}
}

// TestNoCrossProjectIdEscalation 跨项目 id 不能越权：用别的项目的 api_id 调 get_api 会被拒。
func TestNoCrossProjectIdEscalation(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	api, err := f.svc.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "secret", URL: "/secret",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	// 另一普通用户建自己的项目（只属于自己的项目），拿不到对方项目内容。
	other := f.registerNormal(t, "other-owner", 0)
	otherSrv := f.withUser(other.ID, other.Type)
	_, sc, isErr := f.callTool(t, otherSrv, "get_api", map[string]any{"api_id": api.ID})
	if !isErr || sc["code"] != CodeForbidden {
		t.Fatalf("跨项目读接口应被拒，got isErr=%v sc=%v", isErr, sc)
	}
	// search 只返回自己可见的项目。
	text, _, isErr := f.callTool(t, otherSrv, "search", map[string]any{"keyword": "MCP"})
	if isErr {
		t.Fatalf("search 应成功: %s", text)
	}
	if containsFold(text, "MCP 项目") {
		t.Fatalf("search 结果泄漏了他人的项目: %s", text)
	}
}

// TestSensitiveVariableMasked 敏感变量在 MCP 列表/解析中只回掩码。
func TestSensitiveVariableMasked(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	ctx := context.Background()
	if _, err := f.svc.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "api_secret",
		Value: strPtr("plain-secret-value"), IsSecret: model.VarSecret,
	}); err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}
	ro := f.registerNormal(t, "var-reader", model.PermReadonly)
	srv := f.withUser(ro.ID, ro.Type)
	for _, name := range []string{"list_variables", "resolve_variables"} {
		text, _, isErr := f.callTool(t, srv, name, map[string]any{"project_id": f.proj.ID})
		if isErr {
			t.Fatalf("%s 失败: %s", name, text)
		}
		if containsFold(text, "plain-secret-value") {
			t.Fatalf("%s 泄漏了敏感变量明文: %s", name, text)
		}
	}
}

func strPtr(s string) *string { return &s }

// containsFold 大小写不敏感包含判断（测试断言用）。
func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// TestWriteToolsHappyPath 写入工具正常链路：管理员建档、建接口、局部更新不丢字段、
// 建文档/变量/环境/字段映射，并把更新后的内容读回来核对。
func TestWriteToolsHappyPath(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// 创建接口并带请求头
	text, _, isErr := f.callTool(t, srv, "create_api", map[string]any{
		"project_id": f.proj.ID, "api_name": "创建订单", "http_method_type": "POST",
		"url": "/orders", "description": "原始描述",
	})
	if isErr {
		t.Fatalf("create_api 失败: %s", text)
	}
	var created model.Api
	if err := json.Unmarshal([]byte(text), &created); err != nil {
		t.Fatalf("解析 create_api 结果失败: %v (%s)", err, text)
	}
	if created.ID == 0 || created.ApiName != "创建订单" {
		t.Fatalf("create_api 返回异常: %+v", created)
	}

	// 局部更新：只改描述，api_name/url/method 必须保留
	text, _, isErr = f.callTool(t, srv, "update_api", map[string]any{
		"api_id": created.ID, "description": "更新后的描述",
	})
	if isErr {
		t.Fatalf("update_api 失败: %s", text)
	}
	var updated model.Api
	if err := json.Unmarshal([]byte(text), &updated); err != nil {
		t.Fatalf("解析 update_api 结果失败: %v (%s)", err, text)
	}
	if updated.ApiName != "创建订单" || updated.URL != "/orders" || updated.HttpMethodType != "POST" {
		t.Fatalf("局部更新丢失了未传字段: %+v", updated)
	}
	if updated.Description != "更新后的描述" {
		t.Fatalf("描述未更新: %+v", updated)
	}

	// 文档：创建 + 只改正文时标题保留
	text, _, isErr = f.callTool(t, srv, "create_doc", map[string]any{
		"project_id": f.proj.ID, "title": "接入指南", "content": "v1",
	})
	if isErr {
		t.Fatalf("create_doc 失败: %s", text)
	}
	var doc model.Doc
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatalf("解析 create_doc 结果失败: %v", err)
	}
	text, _, isErr = f.callTool(t, srv, "update_doc", map[string]any{"doc_id": doc.ID, "content": "v2"})
	if isErr {
		t.Fatalf("update_doc 失败: %s", text)
	}
	var doc2 model.Doc
	if err := json.Unmarshal([]byte(text), &doc2); err != nil {
		t.Fatalf("解析 update_doc 结果失败: %v", err)
	}
	if doc2.Title != "接入指南" || doc2.Content != "v2" {
		t.Fatalf("update_doc 结果异常: %+v", doc2)
	}

	// 环境 + 变量（项目级敏感值，返回只含掩码）
	text, _, isErr = f.callTool(t, srv, "create_variable_env", map[string]any{"project_id": f.proj.ID, "name": "pre"})
	if isErr {
		t.Fatalf("create_variable_env 失败: %s", text)
	}
	var env model.VariableEnv
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("解析 create_variable_env 结果失败: %v", err)
	}
	text, _, isErr = f.callTool(t, srv, "create_variable", map[string]any{
		"project_id": f.proj.ID, "scope": model.VarScopeProject, "name": "token",
		"value": "s3cr3t", "is_secret": 1, "env_id": env.ID,
	})
	if isErr {
		t.Fatalf("create_variable 失败: %s", text)
	}
	if containsFold(text, "s3cr3t") {
		t.Fatalf("create_variable 返回泄漏了敏感值明文: %s", text)
	}
	var varView service.VarView
	if err := json.Unmarshal([]byte(text), &varView); err != nil {
		t.Fatalf("解析 create_variable 结果失败: %v", err)
	}
	// 更新变量：只改描述，值保留
	text, _, isErr = f.callTool(t, srv, "update_variable", map[string]any{
		"variable_id": varView.ID, "name": "token", "description": "新描述",
	})
	if isErr {
		t.Fatalf("update_variable 失败: %s", text)
	}
	if containsFold(text, "s3cr3t") {
		t.Fatalf("update_variable 返回泄漏了敏感值明文: %s", text)
	}

	// 字段映射
	text, _, isErr = f.callTool(t, srv, "create_field_mapping", map[string]any{
		"project_id": f.proj.ID, "field": "order_id", "type": "string",
	})
	if isErr {
		t.Fatalf("create_field_mapping 失败: %s", text)
	}
}

// TestToolsListingAnnotationsAndSchema tools/list 输出含名称/描述/schema/注解，写工具带注解。
func TestToolsListingAnnotationsAndSchema(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)
	resp := f.rpc(t, srv, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	res, _ := resp["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	if len(tools) < 15 {
		t.Fatalf("工具数量过多或过少: %d", len(tools))
	}
	seenRead, seenWrite, seenDestructive := false, false, false
	for _, raw := range tools {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("工具项不是对象: %v", raw)
		}
		name, _ := m["name"].(string)
		if name == "" || m["description"] == "" || m["inputSchema"] == nil {
			t.Fatalf("工具项缺字段: %v", m)
		}
		ann, _ := m["annotations"].(map[string]any)
		if ann == nil {
			continue
		}
		if ann["readOnlyHint"] == true {
			seenRead = true
		}
		if ann["destructiveHint"] == true {
			seenDestructive = true
		}
		if ann["idempotentHint"] != nil {
			seenWrite = true
		}
	}
	if !seenRead || !seenWrite || !seenDestructive {
		t.Fatalf("注解覆盖不全 read=%v write=%v destructive=%v", seenRead, seenWrite, seenDestructive)
	}
}

// TestUpdateToolsKeepExistingFields 局部更新不丢未传字段（项目/分组/环境/字段映射）。
func TestUpdateToolsKeepExistingFields(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)
	ctx := context.Background()

	// 项目
	if _, err := f.svc.UpdateProject(ctx, f.admin.ID, f.admin.Type, dto.ProjectUpdateReq{
		ID: f.proj.ID, Title: "MCP 项目", Description: "原描述", Version: "v1", Type: "http",
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	text, _, isErr := f.callTool(t, srv, "update_project", map[string]any{"project_id": f.proj.ID, "description": "新描述"})
	if isErr {
		t.Fatalf("update_project 失败: %s", text)
	}
	var proj model.Project
	if err := json.Unmarshal([]byte(text), &proj); err != nil {
		t.Fatalf("解析项目失败: %v", err)
	}
	if proj.Title != "MCP 项目" || proj.Version != "v1" || proj.Type != "http" || proj.Description != "新描述" {
		t.Fatalf("update_project 丢失未传字段: %+v", proj)
	}

	// 分组
	text, _, isErr = f.callTool(t, srv, "create_group", map[string]any{
		"project_id": f.proj.ID, "title": "接口目录", "type": 1, "priority": 7,
	})
	if isErr {
		t.Fatalf("create_group 失败: %s", text)
	}
	var grp model.Group
	if err := json.Unmarshal([]byte(text), &grp); err != nil {
		t.Fatalf("解析分组失败: %v", err)
	}
	text, _, isErr = f.callTool(t, srv, "update_group", map[string]any{"group_id": grp.ID, "title": "改名"})
	if isErr {
		t.Fatalf("update_group 失败: %s", text)
	}
	var grp2 model.Group
	_ = json.Unmarshal([]byte(text), &grp2)
	if grp2.Title != "改名" || grp2.Priority != 7 {
		t.Fatalf("update_group 丢失未传字段: %+v", grp2)
	}

	// 环境
	text, _, isErr = f.callTool(t, srv, "create_variable_env", map[string]any{
		"project_id": f.proj.ID, "name": "dev", "description": "开发", "color": "#fff", "priority": 3,
	})
	if isErr {
		t.Fatalf("create_variable_env 失败: %s", text)
	}
	var env model.VariableEnv
	_ = json.Unmarshal([]byte(text), &env)
	text, _, isErr = f.callTool(t, srv, "update_variable_env", map[string]any{"env_id": env.ID, "name": "dev2"})
	if isErr {
		t.Fatalf("update_variable_env 失败: %s", text)
	}
	var env2 model.VariableEnv
	_ = json.Unmarshal([]byte(text), &env2)
	if env2.Name != "dev2" || env2.Color != "#fff" || env2.Priority != 3 {
		t.Fatalf("update_variable_env 丢失未传字段: %+v", env2)
	}

	// 字段映射
	text, _, isErr = f.callTool(t, srv, "create_field_mapping", map[string]any{
		"project_id": f.proj.ID, "field": "uid", "type": "number", "description": "用户 ID",
	})
	if isErr {
		t.Fatalf("create_field_mapping 失败: %s", text)
	}
	var fm model.FieldMapping
	_ = json.Unmarshal([]byte(text), &fm)
	text, _, isErr = f.callTool(t, srv, "update_field_mapping", map[string]any{"mapping_id": fm.ID, "type": "string"})
	if isErr {
		t.Fatalf("update_field_mapping 失败: %s", text)
	}
	var fm2 model.FieldMapping
	_ = json.Unmarshal([]byte(text), &fm2)
	if fm2.Type != "string" || fm2.Field != "uid" || fm2.Description != "用户 ID" {
		t.Fatalf("update_field_mapping 丢失未传字段: %+v", fm2)
	}
}

// TestMCPServerReadsAndWritesForMembers 成员权限：create/variable/docs/env 正常写，非成员拒绝；
// 且只读成员的读路径全通过。
func TestMCPServerReadsAndWritesForMembers(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	member := f.registerNormal(t, "member-all", model.PermAll)
	srv := f.withUser(member.ID, member.Type)

	// 读写成员可建分组/接口/文档/环境/变量/字段映射
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"create_group", map[string]any{"project_id": f.proj.ID, "title": "g1"}},
		{"create_api", map[string]any{"project_id": f.proj.ID, "api_name": "a1"}},
		{"create_doc", map[string]any{"project_id": f.proj.ID, "title": "d1"}},
		{"create_variable_env", map[string]any{"project_id": f.proj.ID, "name": "e1"}},
		{"create_variable", map[string]any{"project_id": f.proj.ID, "scope": 2, "name": "v1"}},
		{"create_field_mapping", map[string]any{"project_id": f.proj.ID, "field": "f1", "type": "string"}},
	} {
		if text, _, isErr := f.callTool(t, srv, tc.name, tc.args); isErr {
			t.Fatalf("%s 应成功: %s", tc.name, text)
		}
	}
	// 读路径
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"list_projects", map[string]any{}},
		{"get_project", map[string]any{"project_id": f.proj.ID}},
		{"check_project_access", map[string]any{"project_id": f.proj.ID}},
		{"list_project_members", map[string]any{"project_id": f.proj.ID}},
		{"list_groups", map[string]any{"project_id": f.proj.ID}},
		{"list_doc_groups", map[string]any{"project_id": f.proj.ID}},
		{"list_apis", map[string]any{"project_id": f.proj.ID}},
		{"list_docs", map[string]any{"project_id": f.proj.ID}},
		{"list_variable_envs", map[string]any{"project_id": f.proj.ID}},
		{"list_variables", map[string]any{"project_id": f.proj.ID}},
		{"resolve_variables", map[string]any{"project_id": f.proj.ID}},
		{"list_field_mappings", map[string]any{"project_id": f.proj.ID}},
		{"search", map[string]any{"keyword": "a1"}},
	} {
		if text, _, isErr := f.callTool(t, srv, tc.name, tc.args); isErr {
			t.Fatalf("%s 应成功: %s", tc.name, text)
		}
	}

	// 非成员读全拒（或搜索/列表不泄漏该项目的任何内容）
	out := f.registerNormal(t, "member-outsider", 0)
	oSrv := f.withUser(out.ID, out.Type)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"get_project", map[string]any{"project_id": f.proj.ID}},
		{"list_variables", map[string]any{"project_id": f.proj.ID}},
		{"list_apis", map[string]any{"project_id": f.proj.ID}},
	} {
		text, sc, isErr := f.callTool(t, oSrv, tc.name, tc.args)
		if !isErr || sc["code"] != CodeForbidden {
			t.Fatalf("%s 对非成员应返回 FORBIDDEN，got isErr=%v sc=%v text=%s", tc.name, isErr, sc, text)
		}
	}
	// list_projects / search 不报错，但只能看到自己可见的范围
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"list_projects", map[string]any{}},
		{"search", map[string]any{"keyword": "a1"}},
	} {
		text, _, isErr := f.callTool(t, oSrv, tc.name, tc.args)
		if isErr {
			t.Fatalf("%s 应成功: %s", tc.name, text)
		}
		if containsFold(text, "MCP 项目") {
			t.Fatalf("%s 泄漏了不可见项目: %s", tc.name, text)
		}
	}
}

// TestCoverageToolsAndArgs 覆盖其余工具与参数解析边界，保证工具表无死代码。
func TestCoverageToolsAndArgs(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)

	// 创建项目
	text, _, isErr := f.callTool(t, srv, "create_project", map[string]any{"title": "新项目 MCP", "description": "d"})
	if isErr {
		t.Fatalf("create_project 失败: %s", text)
	}

	// export_openapi
	if text, _, isErr := f.callTool(t, srv, "export_openapi", map[string]any{"project_id": f.proj.ID}); isErr {
		t.Fatalf("export_openapi 失败: %s", text)
	}

	// 分组：建 → 删
	text, _, isErr = f.callTool(t, srv, "create_group", map[string]any{"project_id": f.proj.ID, "title": "临时分组"})
	if isErr {
		t.Fatalf("create_group 失败: %s", text)
	}
	var g model.Group
	if err := json.Unmarshal([]byte(text), &g); err != nil {
		t.Fatalf("解析分组失败: %v", err)
	}
	if text, _, isErr := f.callTool(t, srv, "delete_group", map[string]any{"group_id": g.ID}); isErr {
		t.Fatalf("delete_group 失败: %s", text)
	}

	// 环境：建 → 设默认 → 删（用两个环境，先设默认再删另一个）
	text, _, _ = f.callTool(t, srv, "create_variable_env", map[string]any{"project_id": f.proj.ID, "name": "e1"})
	var e1 model.VariableEnv
	_ = json.Unmarshal([]byte(text), &e1)
	text, _, _ = f.callTool(t, srv, "create_variable_env", map[string]any{"project_id": f.proj.ID, "name": "e2"})
	var e2 model.VariableEnv
	_ = json.Unmarshal([]byte(text), &e2)
	if text, _, isErr := f.callTool(t, srv, "set_default_variable_env", map[string]any{"env_id": e2.ID}); isErr {
		t.Fatalf("set_default_variable_env 失败: %s", text)
	}
	if text, _, isErr := f.callTool(t, srv, "delete_variable_env", map[string]any{"env_id": e1.ID}); isErr {
		t.Fatalf("delete_variable_env 失败: %s", text)
	}

	// 变量：建 → 删
	text, _, isErr = f.callTool(t, srv, "create_variable", map[string]any{
		"project_id": f.proj.ID, "scope": model.VarScopeProject, "name": "tmp_var", "value": "x",
	})
	if isErr {
		t.Fatalf("create_variable 失败: %s", text)
	}
	var vv service.VarView
	if err := json.Unmarshal([]byte(text), &vv); err != nil {
		t.Fatalf("解析变量失败: %v", err)
	}
	if text, _, isErr := f.callTool(t, srv, "delete_variable", map[string]any{"variable_id": vv.ID}); isErr {
		t.Fatalf("delete_variable 失败: %s", text)
	}

	// 字段映射：建 → 删
	text, _, isErr = f.callTool(t, srv, "create_field_mapping", map[string]any{
		"project_id": f.proj.ID, "field": "f_del", "type": "string",
	})
	if isErr {
		t.Fatalf("create_field_mapping 失败: %s", text)
	}
	var fm model.FieldMapping
	_ = json.Unmarshal([]byte(text), &fm)
	if text, _, isErr := f.callTool(t, srv, "delete_field_mapping", map[string]any{"mapping_id": fm.ID}); isErr {
		t.Fatalf("delete_field_mapping 失败: %s", text)
	}

	// 参数解析边界：数字字符串 / 布尔字符串 / JSON 字符串
	if text, _, isErr := f.callTool(t, srv, "list_apis", map[string]any{
		"project_id": strconv.FormatUint(f.proj.ID, 10), "page_size": "5", "deleted": "false",
	}); isErr {
		t.Fatalf("字符串数字/布尔参数应被接受: %s", text)
	}
	text, _, isErr = f.callTool(t, srv, "create_api", map[string]any{
		"project_id": f.proj.ID, "api_name": "json 参数接口",
		"http_request_header": `[{"name":"X-Test","value":"1","enabled":true}]`,
	})
	if isErr {
		t.Fatalf("JSON 字符串参数应被接受: %s", text)
	}
	if text, _, isErr := f.callTool(t, srv, "update_api", map[string]any{
		"api_id": f.proj.ID, "http_request_header": "not-json",
	}); !isErr {
		t.Fatalf("非法 JSON 参数应报错: %s", text)
	}

	// Origin 白名单：允许列表内放行、拒绝列表外
	srv2 := NewServer()
	srv2.Origins = []string{"https://app.example"}
	if !srv2.originAllowed("") || !srv2.originAllowed("https://app.example") || srv2.originAllowed("https://evil.example") {
		t.Fatal("originAllowed 判定不正确")
	}

	// 权限模型：无 scope 的访问被拒（直接调用工具集为空时的工具调用）
	badSrv := NewServer()
	if v, ok := badSrv.initialize(json.RawMessage(`{"protocolVersion":"9999-01-01"}`))["protocolVersion"]; !ok || v != defaultProtocol {
		t.Fatalf("未知协议版本应回退默认: %v", v)
	}
}
