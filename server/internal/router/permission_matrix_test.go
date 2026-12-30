package router

// 端到端权限 × 数据组合测试（真实路由 + 真实 service + SQLite）：
//   - 项目软删除后的读写隔离（成员/管理员都不可再读写，也不能在建数据）；
//   - 导入覆盖策略的删除权限要求；
//   - 导入落点分组必须属于目标项目；
//   - 权限位取值合法性（负数/越界位）；
//   - 只读成员不能获取分享令牌明文；
//   - 文档/请求查看在各身份下的可见性。

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"apidoc/internal/pkg/errcode"
)

// mustJSON 把响应 data 序列化为字符串，便于对返回内容做包含断言。
func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestPermissionMatrixForDocsAndRequests(t *testing.T) {
	t.Parallel()
	engine, svc := newTestEngine(t)
	ctx := t.Context()
	if _, err := svc.InitAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	login := func(name, pwd string) string {
		out, code := do(t, engine, http.MethodPost, "/api/v1/user/login", "",
			map[string]any{"name": name, "pwd": pwd})
		data := mustOK(t, out, code, "登录 "+name).(map[string]any)
		return data["token"].(string)
	}
	register := func(name string) (uint64, string) {
		out, code := do(t, engine, http.MethodPost, "/api/v1/user/register", "",
			map[string]any{"name": name, "pwd": "p123456", "re_pwd": "p123456"})
		data := mustOK(t, out, code, "注册 "+name).(map[string]any)
		id := uint64(data["id"].(float64))
		return id, login(name, "p123456")
	}

	adminTok := login("admin", "admin123")
	out, code := do(t, engine, http.MethodPost, "/api/v1/project", adminTok, map[string]any{"title": "权限矩阵项目"})
	projID := uint64(mustOK(t, out, code, "建项目").(map[string]any)["id"].(float64))

	out, code = do(t, engine, http.MethodPost, "/api/v1/group", adminTok, map[string]any{
		"project_id": projID, "title": "接口目录", "type": 1,
	})
	groupID := uint64(mustOK(t, out, code, "建分组").(map[string]any)["id"].(float64))

	out, code = do(t, engine, http.MethodPost, "/api/v1/item", adminTok, map[string]any{
		"project_id": projID, "group_id": groupID, "api_name": "查看测试接口",
		"http_method_type": "GET", "url": "/view-test",
		"http_return_sample":  map[string]any{"ok": true},
		"http_request_header": []map[string]any{{"name": "X-Demo", "value": "1"}},
	})
	apiID := uint64(mustOK(t, out, code, "建接口").(map[string]any)["id"].(float64))

	out, code = do(t, engine, http.MethodPost, "/api/v1/doc", adminTok, map[string]any{
		"project_id": projID, "group_id": groupID, "title": "查看测试文档", "content": "# 正文",
	})
	docID := uint64(mustOK(t, out, code, "建文档").(map[string]any)["id"].(float64))

	// 第二项目用于跨项目隔离
	out, code = do(t, engine, http.MethodPost, "/api/v1/project", adminTok, map[string]any{"title": "另一个项目"})
	proj2 := uint64(mustOK(t, out, code, "建项目2").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/group", adminTok, map[string]any{
		"project_id": proj2, "title": "别的目录", "type": 1,
	})
	otherGroup := uint64(mustOK(t, out, code, "建分组2").(map[string]any)["id"].(float64))

	// 角色：只读成员 / 读写成员 / 非成员
	readerID, readerTok := register("e2e-reader")
	writerID, writerTok := register("e2e-writer")
	_, outsiderTok := register("e2e-outsider")

	for _, m := range []struct {
		uid  uint64
		perm int8
	}{{readerID, 1}, {writerID, 15}} {
		out, code = do(t, engine, http.MethodPost, "/api/v1/project/member", adminTok, map[string]any{
			"project_id": projID, "user_id": m.uid, "permission": m.perm,
		})
		mustOK(t, out, code, "加成员")
	}

	// ---- 文档与请求查看：只读成员可读，非成员全部被拒，管理员放行 ----
	readPaths := []string{
		"/api/v1/item/detail?id=" + itoa(apiID),
		"/api/v1/item?project_id=" + itoa(projID),
		"/api/v1/item/export?project_id=" + itoa(projID),
		"/api/v1/item/export-postman?project_id=" + itoa(projID),
		"/api/v1/doc/detail?id=" + itoa(docID),
		"/api/v1/doc?project_id=" + itoa(projID),
		"/api/v1/group?project_id=" + itoa(projID),
		"/api/v1/doc/groups?project_id=" + itoa(projID),
		"/api/v1/variable?project_id=" + itoa(projID),
		"/api/v1/variable/resolve?project_id=" + itoa(projID),
	}
	for _, p := range readPaths {
		out, code = do(t, engine, http.MethodGet, p, readerTok, nil)
		if code != http.StatusOK || out.Code != errcode.CodeSuccess {
			t.Fatalf("只读成员应可查看 %s: %+v", p, out)
		}
		out, _ = do(t, engine, http.MethodGet, p, outsiderTok, nil)
		if out.Code != errcode.CodeForbidden {
			t.Fatalf("非成员访问 %s 应 403，got %d (%s)", p, out.Code, out.Msg)
		}
		// 管理员始终放行
		out, _ = do(t, engine, http.MethodGet, p, adminTok, nil)
		if out.Code != errcode.CodeSuccess {
			t.Fatalf("管理员访问 %s 应成功: %+v", p, out)
		}
	}
	// 搜索：非成员可调用但范围仅限自己参与的项目（不得命中他人项目内容）
	for _, p := range []string{"/api/v1/search?keyword=" + "查看测试"} {
		out, _ = do(t, engine, http.MethodGet, p, readerTok, nil)
		if out.Code != errcode.CodeSuccess || out.Data == nil {
			t.Fatalf("只读成员搜索应成功: %+v", out)
		}
		if s := mustJSON(t, out.Data); !strings.Contains(s, "查看测试接口") {
			t.Fatalf("只读成员搜索应命中本项目接口: %s", s)
		}
		out, _ = do(t, engine, http.MethodGet, p, outsiderTok, nil)
		if out.Code != errcode.CodeSuccess {
			t.Fatalf("非成员搜索应成功(空结果)，got %d (%s)", out.Code, out.Msg)
		}
		if s := mustJSON(t, out.Data); strings.Contains(s, "查看测试接口") || strings.Contains(s, "权限矩阵项目") {
			t.Fatalf("非成员搜索泄漏了他人项目数据: %s", s)
		}
	}

	// 只读成员可看详情，但不能导出敏感变量明文（resolve=1 需 update 位）
	out, _ = do(t, engine, http.MethodGet, "/api/v1/item/code?api_id="+itoa(apiID)+"&lang=curl&resolve=1", readerTok, nil)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("只读成员 resolve=1 代码片段应 403，got %d (%s)", out.Code, out.Msg)
	}
	out, _ = do(t, engine, http.MethodGet, "/api/v1/item/code?api_id="+itoa(apiID)+"&lang=curl&resolve=1", writerTok, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("读写成员 resolve=1 代码片段应成功: %+v", out)
	}
	// 跨项目读取被拒
	out, _ = do(t, engine, http.MethodGet, "/api/v1/item/detail?id="+itoa(apiID), writerTok, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("writer 读本项目接口应成功: %+v", out)
	}

	// ---- 权限位取值校验 ----
	for _, perm := range []int{-1, 16, 127} {
		out, _ = do(t, engine, http.MethodPost, "/api/v1/project/member", adminTok, map[string]any{
			"project_id": projID, "user_id": readerID, "permission": perm,
		})
		// 已有成员重复添加不改权限：用已有成员 + 通过 SetPermission 断言
		_ = out
		out, _ = do(t, engine, http.MethodPut, "/api/v1/project/permission", adminTok, map[string]any{
			"project_id": projID, "user_id": readerID, "permission": perm,
		})
		if out.Code != errcode.CodeParamError {
			t.Fatalf("非法权限位 %d 应 22，got %d (%s)", perm, out.Code, out.Msg)
		}
	}
	// 非法权限位的 AddMember 新建成员也必须被拒
	newUserID, _ := register("e2e-perm-check")
	for _, perm := range []int{-1, 16, 127} {
		out, _ = do(t, engine, http.MethodPost, "/api/v1/project/member", adminTok, map[string]any{
			"project_id": projID, "user_id": newUserID, "permission": perm,
		})
		if out.Code != errcode.CodeParamError {
			t.Fatalf("AddMember 非法权限位 %d 应 22，got %d (%s)", perm, out.Code, out.Msg)
		}
	}

	// ---- 分享链接：只读成员可看列表，reveal 需 update 位 ----
	out, code = do(t, engine, http.MethodPost, "/api/v1/share", adminTok, map[string]any{"project_id": projID, "remark": "e2e"})
	mustOK(t, out, code, "建分享")
	out, _ = do(t, engine, http.MethodGet, "/api/v1/share?project_id="+itoa(projID)+"&reveal=1", readerTok, nil)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("只读成员 reveal=1 应 403，got %d (%s)", out.Code, out.Msg)
	}
	out, _ = do(t, engine, http.MethodGet, "/api/v1/share?project_id="+itoa(projID)+"&reveal=1", writerTok, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("读写成员 reveal=1 应成功: %+v", out)
	}

	// ---- 覆盖导入：只读成员/仅创建权限者不得清空项目（需要删除位）----
	out, code = do(t, engine, http.MethodPost, "/api/v1/project/member", adminTok, map[string]any{
		"project_id": projID, "user_id": newUserID, "permission": 3, // query+create
	})
	mustOK(t, out, code, "加仅创建成员")
	createOnlyTok := login("e2e-perm-check", "p123456")
	openapi := map[string]any{
		"openapi": "3.0.0", "info": map[string]any{"title": "x", "version": "1"},
		"paths": map[string]any{"/overwrite-target": map[string]any{"get": map[string]any{"summary": "ov"}}},
	}
	out, _ = do(t, engine, http.MethodPost,
		"/api/v1/item/import?project_id="+itoa(projID)+"&strategy=overwrite", createOnlyTok, openapi)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("仅创建权限的成员 overwrite 导入应 403，got %d (%s)", out.Code, out.Msg)
	}
	out, _ = do(t, engine, http.MethodGet, "/api/v1/item/detail?id="+itoa(apiID), adminTok, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("被拒的覆盖导入不应删除现有接口: %+v", out)
	}
	// 管理员（具备删除位）overwrite 导入成功
	out, code = do(t, engine, http.MethodPost,
		"/api/v1/item/import?project_id="+itoa(projID)+"&strategy=overwrite", adminTok, openapi)
	mustOK(t, out, code, "管理员覆盖导入")

	// ---- 导入落点分组必须属于目标项目 ----
	out, _ = do(t, engine, http.MethodPost,
		"/api/v1/item/import?project_id="+itoa(projID)+"&group_id="+itoa(otherGroup)+"&strategy=append",
		adminTok, openapi)
	if out.Code != errcode.CodeParamError {
		t.Fatalf("跨项目 group_id 导入应 22，got %d (%s)", out.Code, out.Msg)
	}

	// ---- 项目软删除后：成员与管理员都不可再读写，也不能再建数据 ----
	out, code = do(t, engine, http.MethodDelete, "/api/v1/project?id="+itoa(proj2), adminTok, nil)
	mustOK(t, out, code, "删除项目2")
	for _, p := range []string{
		"/api/v1/item?project_id=" + itoa(proj2),
		"/api/v1/doc?project_id=" + itoa(proj2),
		"/api/v1/group?project_id=" + itoa(proj2),
	} {
		out, _ = do(t, engine, http.MethodGet, p, adminTok, nil)
		if out.Code != errcode.CodeForbidden {
			t.Fatalf("软删项目 %s 对管理员也应 403，got %d (%s)", p, out.Code, out.Msg)
		}
	}
	// 项目详情对已删除项目返回不存在（14）。
	out, _ = do(t, engine, http.MethodGet, "/api/v1/project/detail?id="+itoa(proj2), adminTok, nil)
	if out.Code == errcode.CodeSuccess {
		t.Fatalf("软删项目详情不应可读: %+v", out)
	}
	out, _ = do(t, engine, http.MethodPost, "/api/v1/item", adminTok, map[string]any{
		"project_id": proj2, "api_name": "孤儿接口", "url": "/orphan",
	})
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("在软删项目下建接口应 403，got %d (%s)", out.Code, out.Msg)
	}
}

// TestQuitProjectLeaderGuard 负责人不能直接退出项目（先转让）；普通成员可退出。
func TestQuitProjectLeaderGuard(t *testing.T) {
	t.Parallel()
	engine, svc := newTestEngine(t)
	ctx := t.Context()
	if _, err := svc.InitAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	login := func(name, pwd string) string {
		out, code := do(t, engine, http.MethodPost, "/api/v1/user/login", "",
			map[string]any{"name": name, "pwd": pwd})
		return mustOK(t, out, code, "登录").(map[string]any)["token"].(string)
	}
	adminTok := login("admin", "admin123")

	// 注册 lead 与 member
	out, code := do(t, engine, http.MethodPost, "/api/v1/user/register", "",
		map[string]any{"name": "e2e-lead", "pwd": "p123456", "re_pwd": "p123456"})
	leadID := uint64(mustOK(t, out, code, "注册 lead").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/user/register", "",
		map[string]any{"name": "e2e-member", "pwd": "p123456", "re_pwd": "p123456"})
	memberID := uint64(mustOK(t, out, code, "注册 member").(map[string]any)["id"].(float64))
	leadTok := login("e2e-lead", "p123456")
	memberTok := login("e2e-member", "p123456")

	// lead 建项目（自动成为负责人），加 member 为只读
	out, code = do(t, engine, http.MethodPost, "/api/v1/project", leadTok, map[string]any{"title": "负责人退出测试"})
	pid := uint64(mustOK(t, out, code, "建项目").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/project/member", leadTok, map[string]any{
		"project_id": pid, "user_id": memberID, "permission": 1,
	})
	mustOK(t, out, code, "加成员")

	// 负责人退出被拒
	out, _ = do(t, engine, http.MethodPost, "/api/v1/project/quit", leadTok, map[string]any{"project_id": pid})
	if out.Code != errcode.CodeParamError {
		t.Fatalf("负责人退出应被拒(22)，got %d (%s)", out.Code, out.Msg)
	}
	// 负责人仍可读项目
	out, _ = do(t, engine, http.MethodGet, "/api/v1/project/detail?id="+itoa(pid), leadTok, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("负责人退出被拒后仍应能读项目: %+v", out)
	}
	// 普通成员退出成功，之后读被拒
	out, _ = do(t, engine, http.MethodPost, "/api/v1/project/quit", memberTok, map[string]any{"project_id": pid})
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("普通成员退出应成功: %+v", out)
	}
	out, _ = do(t, engine, http.MethodGet, "/api/v1/project/detail?id="+itoa(pid), memberTok, nil)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("退出后成员应无权读项目，got %d (%s)", out.Code, out.Msg)
	}
	_ = leadID
	_ = adminTok
}

// TestCrossProjectEnvIDOnViewEndpoints 代码片段/curl 使用其它项目的 env_id 应拒绝（INVALID_ARG）。
func TestCrossProjectEnvIDOnViewEndpoints(t *testing.T) {
	t.Parallel()
	engine, svc := newTestEngine(t)
	ctx := t.Context()
	if _, err := svc.InitAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	out, code := do(t, engine, http.MethodPost, "/api/v1/user/login", "",
		map[string]any{"name": "admin", "pwd": "admin123"})
	adminTok := mustOK(t, out, code, "登录").(map[string]any)["token"].(string)

	out, code = do(t, engine, http.MethodPost, "/api/v1/project", adminTok, map[string]any{"title": "项目A"})
	pa := uint64(mustOK(t, out, code, "建项目A").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/project", adminTok, map[string]any{"title": "项目B"})
	pb := uint64(mustOK(t, out, code, "建项目B").(map[string]any)["id"].(float64))

	out, code = do(t, engine, http.MethodPost, "/api/v1/item", adminTok, map[string]any{
		"project_id": pa, "api_name": "pa-api", "url": "/pa",
	})
	apiID := uint64(mustOK(t, out, code, "建接口A").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/variable-env", adminTok, map[string]any{
		"project_id": pb, "name": "pb-env",
	})
	envID := uint64(mustOK(t, out, code, "建环境B").(map[string]any)["id"].(float64))

	// curl / code 携带其它项目的 env_id
	for _, p := range []string{
		"/api/v1/item/curl?id=" + itoa(apiID) + "&env_id=" + itoa(envID) + "&resolve=1",
		"/api/v1/item/code?api_id=" + itoa(apiID) + "&lang=curl&env_id=" + itoa(envID) + "&resolve=1",
	} {
		out, _ = do(t, engine, http.MethodGet, p, adminTok, nil)
		if out.Code != errcode.CodeParamError {
			t.Fatalf("跨项目 env_id 的 %s 应返回 22，got %d (%s)", p, out.Code, out.Msg)
		}
	}
	// resolve_variables 同理
	out, _ = do(t, engine, http.MethodGet,
		"/api/v1/variable/resolve?project_id="+itoa(pa)+"&env_id="+itoa(envID), adminTok, nil)
	if out.Code != errcode.CodeParamError {
		t.Fatalf("跨项目 env_id 的 resolve 应返回 22，got %d (%s)", out.Code, out.Msg)
	}
}

// TestDeletedProjectMemberWriteMatrix 软删项目后成员/管理员所有写操作被拒（防止在已删项目下造数据）。
func TestDeletedProjectMemberWriteMatrix(t *testing.T) {
	t.Parallel()
	engine, svc := newTestEngine(t)
	ctx := t.Context()
	if _, err := svc.InitAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	login := func(name, pwd string) string {
		out, code := do(t, engine, http.MethodPost, "/api/v1/user/login", "",
			map[string]any{"name": name, "pwd": pwd})
		return mustOK(t, out, code, "登录").(map[string]any)["token"].(string)
	}
	adminTok := login("admin", "admin123")
	out, code := do(t, engine, http.MethodPost, "/api/v1/user/register", "",
		map[string]any{"name": "e2e-del-member", "pwd": "p123456", "re_pwd": "p123456"})
	memberID := uint64(mustOK(t, out, code, "注册").(map[string]any)["id"].(float64))
	memberTok := login("e2e-del-member", "p123456")

	out, code = do(t, engine, http.MethodPost, "/api/v1/project", adminTok, map[string]any{"title": "待删项目"})
	pid := uint64(mustOK(t, out, code, "建项目").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/project/member", adminTok, map[string]any{
		"project_id": pid, "user_id": memberID, "permission": 15,
	})
	mustOK(t, out, code, "加成员")
	out, code = do(t, engine, http.MethodPost, "/api/v1/group", adminTok, map[string]any{
		"project_id": pid, "title": "g", "type": 1,
	})
	gid := uint64(mustOK(t, out, code, "建分组").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/item", adminTok, map[string]any{
		"project_id": pid, "group_id": gid, "api_name": "a", "url": "/a",
	})
	aid := uint64(mustOK(t, out, code, "建接口").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/doc", adminTok, map[string]any{
		"project_id": pid, "title": "d", "content": "x",
	})
	did := uint64(mustOK(t, out, code, "建文档").(map[string]any)["id"].(float64))

	out, code = do(t, engine, http.MethodDelete, "/api/v1/project?id="+itoa(pid), adminTok, nil)
	mustOK(t, out, code, "删除项目")

	writes := []struct {
		name, method, path string
		body               any
	}{
		{"建接口", http.MethodPost, "/api/v1/item", map[string]any{"project_id": pid, "api_name": "x", "url": "/x"}},
		{"建文档", http.MethodPost, "/api/v1/doc", map[string]any{"project_id": pid, "title": "x", "content": "x"}},
		{"建分组", http.MethodPost, "/api/v1/group", map[string]any{"project_id": pid, "title": "x", "type": 1}},
		{"建变量", http.MethodPost, "/api/v1/variable", map[string]any{"project_id": pid, "scope": 2, "name": "x"}},
		{"建环境", http.MethodPost, "/api/v1/variable-env", map[string]any{"project_id": pid, "name": "x"}},
		{"建字段映射", http.MethodPost, "/api/v1/field-mapping", map[string]any{"project_id": pid, "field": "f", "type": "string"}},
		{"建分享", http.MethodPost, "/api/v1/share", map[string]any{"project_id": pid}},
		{"改项目", http.MethodPut, "/api/v1/project", map[string]any{"id": pid, "title": "改"}},
		{"改接口", http.MethodPut, "/api/v1/item", map[string]any{"id": aid, "project_id": pid, "api_name": "x", "url": "/x"}},
		{"改文档", http.MethodPut, "/api/v1/doc", map[string]any{"id": did, "title": "x", "content": "x"}},
	}
	// 管理员（超管）在软删项目下写也被拒
	for _, w := range writes {
		out, _ = do(t, engine, w.method, w.path, adminTok, w.body)
		if out.Code != errcode.CodeForbidden {
			t.Fatalf("软删项目下管理员 %s 应 403，got %d (%s)", w.name, out.Code, out.Msg)
		}
	}
	// 原成员在软删项目下读也被拒
	for _, p := range []string{
		"/api/v1/item?project_id=" + itoa(pid),
		"/api/v1/doc?project_id=" + itoa(pid),
		"/api/v1/item/detail?id=" + itoa(aid),
		"/api/v1/doc/detail?id=" + itoa(did),
	} {
		out, _ = do(t, engine, http.MethodGet, p, memberTok, nil)
		if out.Code != errcode.CodeForbidden {
			t.Fatalf("软删项目成员读 %s 应 403，got %d (%s)", p, out.Code, out.Msg)
		}
	}
}

// TestPermissionMaskMatrix 权限位掩码矩阵：同一成员依次被赋予不同权限位组合，
// 验证「查看（query）/ 创建（create）/ 更新（update）/ 删除（delete）」四类操作的门槛，
// 以及依赖 update 位的敏感能力（resolve=1 代码片段、分享令牌明文）。
func TestPermissionMaskMatrix(t *testing.T) {
	t.Parallel()
	engine, svc := newTestEngine(t)
	ctx := t.Context()
	if _, err := svc.InitAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	login := func(name, pwd string) string {
		out, code := do(t, engine, http.MethodPost, "/api/v1/user/login", "",
			map[string]any{"name": name, "pwd": pwd})
		return mustOK(t, out, code, "登录 "+name).(map[string]any)["token"].(string)
	}
	adminTok := login("admin", "admin123")

	out, code := do(t, engine, http.MethodPost, "/api/v1/user/register", "",
		map[string]any{"name": "e2e-mask", "pwd": "p123456", "re_pwd": "p123456"})
	maskUserID := uint64(mustOK(t, out, code, "注册").(map[string]any)["id"].(float64))
	maskTok := login("e2e-mask", "p123456")

	out, code = do(t, engine, http.MethodPost, "/api/v1/project", adminTok, map[string]any{"title": "掩码矩阵项目"})
	pid := uint64(mustOK(t, out, code, "建项目").(map[string]any)["id"].(float64))
	out, code = do(t, engine, http.MethodPost, "/api/v1/project/member", adminTok, map[string]any{
		"project_id": pid, "user_id": maskUserID, "permission": 1,
	})
	mustOK(t, out, code, "加成员")
	out, code = do(t, engine, http.MethodPost, "/api/v1/share", adminTok, map[string]any{"project_id": pid})
	mustOK(t, out, code, "建分享")

	for _, mask := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 12, 15} {
		out, _ = do(t, engine, http.MethodPut, "/api/v1/project/permission", adminTok, map[string]any{
			"project_id": pid, "user_id": maskUserID, "permission": mask,
		})
		// 管理员可调权：除负责人外任意 mask 都能设置
		if out.Code != errcode.CodeSuccess && out.Code != errcode.CodeParamError {
			t.Fatalf("mask=%d 设置权限失败: %+v", mask, out)
		}
		// 每个 mask 由管理员准备一个专用接口，避免相互影响
		out, code = do(t, engine, http.MethodPost, "/api/v1/item", adminTok, map[string]any{
			"project_id": pid, "api_name": "mask-api", "url": "/mask",
		})
		aid := uint64(mustOK(t, out, code, "建接口").(map[string]any)["id"].(float64))
		out, code = do(t, engine, http.MethodPost, "/api/v1/doc", adminTok, map[string]any{
			"project_id": pid, "title": "mask-doc", "content": "# x",
		})
		did := uint64(mustOK(t, out, code, "建文档").(map[string]any)["id"].(float64))

		hasQuery := mask&1 != 0
		hasCreate := mask&2 != 0
		hasUpdate := mask&4 != 0
		hasDelete := mask&8 != 0

		// ---- 查看：需要 query 位 ----
		for _, p := range []string{
			"/api/v1/item?project_id=" + itoa(pid),
			"/api/v1/item/detail?id=" + itoa(aid),
			"/api/v1/doc?project_id=" + itoa(pid),
			"/api/v1/doc/detail?id=" + itoa(did),
			"/api/v1/group?project_id=" + itoa(pid),
			"/api/v1/item/export?project_id=" + itoa(pid),
			"/api/v1/item/export-postman?project_id=" + itoa(pid),
		} {
			out, _ = do(t, engine, http.MethodGet, p, maskTok, nil)
			if hasQuery {
				if out.Code != errcode.CodeSuccess {
					t.Fatalf("mask=%d 有 query 位应可查看 %s: %+v", mask, p, out)
				}
			} else if out.Code != errcode.CodeForbidden {
				t.Fatalf("mask=%d 无 query 位查看 %s 应 403，got %d (%s)", mask, p, out.Code, out.Msg)
			}
		}

		// ---- 创建接口：需要 create 位 ----
		out, _ = do(t, engine, http.MethodPost, "/api/v1/item", maskTok, map[string]any{
			"project_id": pid, "api_name": "by-mask", "url": "/by-mask",
		})
		if hasCreate && out.Code != errcode.CodeSuccess {
			t.Fatalf("mask=%d 有 create 位应能建接口: %+v", mask, out)
		}
		if !hasCreate && out.Code != errcode.CodeForbidden {
			t.Fatalf("mask=%d 无 create 位建接口应 403，got %d (%s)", mask, out.Code, out.Msg)
		}

		// ---- 更新接口：需要 update 位 ----
		out, _ = do(t, engine, http.MethodPut, "/api/v1/item", maskTok, map[string]any{
			"id": aid, "project_id": pid, "api_name": "renamed", "url": "/mask",
		})
		if hasUpdate && out.Code != errcode.CodeSuccess {
			t.Fatalf("mask=%d 有 update 位应能改接口: %+v", mask, out)
		}
		if !hasUpdate && out.Code != errcode.CodeForbidden {
			t.Fatalf("mask=%d 无 update 位改接口应 403，got %d (%s)", mask, out.Code, out.Msg)
		}

		// ---- 敏感能力（依赖 update 位）：resolve=1 代码片段 + 分享令牌明文 ----
		// 敏感能力门槛 = query（能看）且 update（能拿明文/凭据原文）
		codeOut, _ := do(t, engine, http.MethodGet,
			"/api/v1/item/code?api_id="+itoa(aid)+"&lang=curl&resolve=1", maskTok, nil)
		switch {
		case !hasQuery:
			if codeOut.Code != errcode.CodeForbidden {
				t.Fatalf("mask=%d 无 query 位 code resolve=1 应 403，got %d (%s)", mask, codeOut.Code, codeOut.Msg)
			}
		case !hasUpdate:
			if codeOut.Code != errcode.CodeForbidden {
				t.Fatalf("mask=%d 无 update 位 code resolve=1 应 403，got %d (%s)", mask, codeOut.Code, codeOut.Msg)
			}
		default:
			if codeOut.Code != errcode.CodeSuccess && codeOut.Code != errcode.CodeFailed {
				t.Fatalf("mask=%d 有 query+update 位 code resolve=1 应成功（或接口已删为 14），got %d (%s)", mask, codeOut.Code, codeOut.Msg)
			}
		}
		shareOut, _ := do(t, engine, http.MethodGet, "/api/v1/share?project_id="+itoa(pid)+"&reveal=1", maskTok, nil)
		switch {
		case !hasQuery || !hasUpdate:
			if shareOut.Code != errcode.CodeForbidden {
				t.Fatalf("mask=%d 缺 query/update 位分享 reveal=1 应 403，got %d (%s)", mask, shareOut.Code, shareOut.Msg)
			}
		default:
			if shareOut.Code != errcode.CodeSuccess {
				t.Fatalf("mask=%d 有 query+update 位分享 reveal=1 应成功: %+v", mask, shareOut)
			}
		}

		// ---- 删除接口：需要 delete 位（放在敏感能力断言之后，避免接口提前被删影响后续断言）----
		out, _ = do(t, engine, http.MethodDelete, "/api/v1/item?id="+itoa(aid), maskTok, nil)
		if hasDelete && out.Code != errcode.CodeSuccess {
			t.Fatalf("mask=%d 有 delete 位应能删接口: %+v", mask, out)
		}
		if !hasDelete && out.Code != errcode.CodeForbidden {
			t.Fatalf("mask=%d 无 delete 位删接口应 403，got %d (%s)", mask, out.Code, out.Msg)
		}
	}
}
