package service

import (
	"encoding/json"
	"github.com/leihenshang/api-doc-go-share/varx"
	"strings"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/repository"
)

// newFolder 在夹具项目下建一个目录分组（parentID 0 = 顶层）。
func (f *varFixture) newFolder(t *testing.T, title string, parentID uint64) *model.Group {
	t.Helper()
	g, err := f.s.CreateGroup(f.ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, PID: parentID, Title: title, Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup %s: %v", title, err)
	}
	return g
}

// newAPIGroup 建一个带所属分组的接口。
func (f *varFixture) newAPIGroup(t *testing.T, name, apiURL string, groupID uint64) *model.Api {
	t.Helper()
	a, err := f.s.CreateApi(f.ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, GroupID: groupID, ApiName: name, URL: apiURL, HttpMethodType: "GET",
	})
	if err != nil {
		t.Fatalf("CreateApi %s: %v", name, err)
	}
	return a
}

func (f *varFixture) folderVars(t *testing.T) []VarView {
	t.Helper()
	list, err := f.s.ListVariables(f.ctx, f.admin.ID, f.admin.Type, dto.VariableListQuery{
		ProjectID: f.proj.ID, Scope: model.VarScopeFolder,
	}, false)
	if err != nil {
		t.Fatalf("ListVariables: %v", err)
	}
	return list
}

// TestFolderVariablePrecedence 分组变量优先级：请求 > 近分组 > 远分组 > 通用 > 环境；
// 不在接口祖先链上的分组变量不参与解析。
func TestFolderVariablePrecedence(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	parent := f.newFolder(t, "父分组", 0)
	child := f.newFolder(t, "子分组", parent.ID)
	other := f.newFolder(t, "别的分组", 0)
	api := f.newAPIGroup(t, "in-child", "https://{{v}}/{{host}}", child.ID)

	f.newVar(t, dto.VariableReq{Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "v", Value: strPtr("common")})
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeProject, ProjectID: f.proj.ID, EnvID: f.dev.ID, Name: "v", Value: strPtr("env")})
	parentVar := f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: parent.ID, Name: "v", Value: strPtr("parent")})
	childVar := f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: child.ID, Name: "v", Value: strPtr("child")})
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: other.ID, Name: "v", Value: strPtr("other")})
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: child.ID, Name: "host", Value: strPtr("folder-host")})
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeProject, ProjectID: f.proj.ID, EnvID: f.dev.ID, Name: "host", Value: strPtr("env-host")})

	resolve := func() (string, string) {
		items, err := f.s.ResolveVariables(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, api.ID, f.dev.ID)
		if err != nil {
			t.Fatalf("ResolveVariables: %v", err)
		}
		v, src, ok := resolveValue(items, "v")
		if !ok {
			return "", ""
		}
		return v, src
	}

	// 子分组（最近）胜出；host 由分组变量压过同名环境变量。
	if v, src := resolve(); v != "child" || src != varSourceFolder {
		t.Fatalf("子分组应胜出（folder），got %q/%q", v, src)
	}
	items, _ := f.s.ResolveVariables(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, api.ID, f.dev.ID)
	if v, src, _ := resolveValue(items, "host"); v != "folder-host" || src != varSourceFolder {
		t.Fatalf("host 应取分组值 folder-host/folder，got %q/%q", v, src)
	}

	// 删掉子分组变量 -> 父分组胜出。
	if err := f.s.DeleteVariable(f.ctx, f.admin.ID, f.admin.Type, childVar.ID); err != nil {
		t.Fatalf("DeleteVariable: %v", err)
	}
	if v, _ := resolve(); v != "parent" {
		t.Fatalf("删掉子分组后应由父分组胜出，got %q", v)
	}

	// 删掉父分组变量 -> 通用（集合级）胜出，而不是环境。
	if err := f.s.DeleteVariable(f.ctx, f.admin.ID, f.admin.Type, parentVar.ID); err != nil {
		t.Fatalf("DeleteVariable parent: %v", err)
	}
	if v, src := resolve(); v != "common" || src != varSourceProject {
		t.Fatalf("无分组变量时应由通用胜出（通用 > 环境），got %q/%q", v, src)
	}

	// 请求变量压过分组变量（另一个分组变量 host 仍在）。
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeRequest, ProjectID: f.proj.ID, ApiID: api.ID, Name: "v", Value: strPtr("request")})
	if v, src := resolve(); v != "request" || src != varSourceRequest {
		t.Fatalf("请求变量应优先，got %q/%q", v, src)
	}
	items, _ = f.s.ResolveVariables(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, api.ID, f.dev.ID)
	if v, _, _ := resolveValue(items, "host"); v != "folder-host" {
		t.Fatalf("host 分组变量不应受请求变量 v 影响，got %q", v)
	}
}

// TestFolderVariableSummaryAndPayload 摘要统计与同步载荷：分组变量只覆盖其子分组接口；
// 增量与快照载荷都带 scope=3 + group_uid。
func TestFolderVariableSummaryAndPayload(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	parent := f.newFolder(t, "父分组", 0)
	child := f.newFolder(t, "子分组", parent.ID)
	inChild := f.newAPIGroup(t, "in-child", "https://{{folderOnly}}/x", child.ID)
	outside := f.newAPIGroup(t, "outside", "https://{{folderOnly}}/y", 0)

	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: parent.ID, Name: "folderOnly", Value: strPtr("folder")})

	summary, err := f.s.SummarizeVariables(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, f.dev.ID, []uint64{inChild.ID, outside.ID})
	if err != nil {
		t.Fatalf("SummarizeVariables: %v", err)
	}
	if got := summary[inChild.ID]; len(got.Undefined) != 0 {
		t.Errorf("父分组变量应覆盖子分组接口，undefined=%v", got.Undefined)
	}
	if got := summary[outside.ID]; len(got.Undefined) != 1 || got.Undefined[0] != "folderOnly" {
		t.Errorf("不在分组链上的接口不应看到分组变量，got %+v", got.Undefined)
	}

	vars := f.folderVars(t)
	if len(vars) != 1 {
		t.Fatalf("分组变量数量 = %d，期望 1", len(vars))
	}
	var gv model.Variable
	{
		v, err := f.s.repo.GetVariable(f.ctx, vars[0].ID)
		if err != nil {
			t.Fatalf("GetVariable: %v", err)
		}
		gv = *v
	}
	raw, err := f.s.loadPayload(f.ctx, f.proj.ID, model.SyncTypeVariable, gv.ExtUID, true)
	if err != nil {
		t.Fatalf("loadPayload: %v", err)
	}
	var p SyncPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if p.Scope != int(model.VarScopeFolder) || p.GroupUID != parent.ExtUID {
		t.Fatalf("载荷 scope=%d group_uid=%q，期望 3/%s", p.Scope, p.GroupUID, parent.ExtUID)
	}

	// 快照路径也带 group_uid。
	items, err := f.s.snapshotRows(f.ctx, f.proj.ID, &snapshotSlice{vars: []model.Variable{gv}}, true)
	if err != nil {
		t.Fatalf("snapshotRows: %v", err)
	}
	found := false
	for _, it := range items {
		if it.Type != model.SyncTypeVariable || it.UID != gv.ExtUID {
			continue
		}
		found = true
		var sp SyncPayload
		if err := json.Unmarshal(it.Payload, &sp); err != nil {
			t.Fatalf("快照载荷解析: %v", err)
		}
		if sp.Scope != int(model.VarScopeFolder) || sp.GroupUID != parent.ExtUID {
			t.Fatalf("快照载荷 scope=%d group_uid=%q", sp.Scope, sp.GroupUID)
		}
	}
	if !found {
		t.Fatal("快照中未找到分组变量")
	}
}

// TestSyncFolderVariablePush 客户端推送分组变量：带 group_uid 才接受；
// 与 Web 创建的同名变量复用同一行；无 group_uid 的旧全局形态被拒。
func TestSyncFolderVariablePush(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	g := f.newFolder(t, "分组", 0)
	uid := g.ExtUID + ":token"

	out := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-fv-1", model.SyncOpUpsert, model.SyncTypeVariable, uid, SyncPayload{
		Scope: int(model.VarScopeFolder), GroupUID: g.ExtUID, Name: "token", Value: "from-client", Enabled: boolPtr(true),
	})
	if out.Status != "ok" {
		t.Fatalf("推送分组变量失败: %+v", out)
	}
	vars := f.folderVars(t)
	if len(vars) != 1 || vars[0].GroupID != g.ID || vars[0].Value != "from-client" {
		t.Fatalf("落库结果异常: %+v", vars)
	}

	// 无 group_uid 的 scope=3（旧全局变量形态）被拒。
	bad := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-fv-2", model.SyncOpUpsert, model.SyncTypeVariable, "legacy-global", SyncPayload{
		Scope: 3, Name: "legacy", Value: "x",
	})
	if bad.Status != "rejected" || bad.Reason != "invalid" {
		t.Fatalf("无 group_uid 的 scope=3 应被拒，got %+v", bad)
	}
	// 不存在的分组 → parent_missing。
	missing := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-fv-3", model.SyncOpUpsert, model.SyncTypeVariable, "ghost:token", SyncPayload{
		Scope: 3, GroupUID: "no-such-group", Name: "token", Value: "x",
	})
	if missing.Status != "rejected" || missing.Reason != "parent_missing" {
		t.Fatalf("未知分组应 parent_missing，got %+v", missing)
	}

	// Web 先建同名变量（随机 ext_uid），客户端用 <groupUID>:<name> 推送同一名字 → 复用同一行而不是撞唯一键。
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "shared", Value: strPtr("from-web")})
	out2 := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-fv-4", model.SyncOpUpsert, model.SyncTypeVariable, g.ExtUID+":shared", SyncPayload{
		Scope: 3, GroupUID: g.ExtUID, Name: "shared", Value: "from-client",
	})
	if out2.Status != "ok" {
		t.Fatalf("同名分组变量推送应复用已有行，got %+v", out2)
	}
	count := 0
	for _, v := range f.folderVars(t) {
		if v.Name == "shared" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("同名分组变量出现 %d 行（应复用 1 行）", count)
	}
}

// TestDeleteGroupCascadesFolderVariables 删除分组时级联软删分组变量。
func TestDeleteGroupCascadesFolderVariables(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	g := f.newFolder(t, "待删分组", 0)
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "a", Value: strPtr("1")})
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "b", Value: strPtr("2")})
	if err := f.s.DeleteGroup(f.ctx, f.admin.ID, f.admin.Type, g.ID); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if left := f.folderVars(t); len(left) != 0 {
		t.Fatalf("删除分组后仍有 %d 个分组变量未删: %+v", len(left), left)
	}
}

func boolPtr(b bool) *bool { return &b }

// TestFolderVariableValidationAndUniqueness 分组变量校验：同一分组重名被拒、不同分组可同名、
// 不允许敏感值、只接受接口目录、列表可按分组过滤、更新时 group_id 可回落原值。
func TestFolderVariableValidationAndUniqueness(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	g1 := f.newFolder(t, "分组一", 0)
	g2 := f.newFolder(t, "分组二", 0)
	docGroup, err := f.s.CreateGroup(f.ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, Title: "文档目录", Type: model.GroupTypeDoc,
	})
	if err != nil {
		t.Fatalf("CreateGroup doc: %v", err)
	}
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g1.ID, Name: "dup", Value: strPtr("a")})

	if _, err := f.s.CreateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g1.ID, Name: "dup", Value: strPtr("b"),
	}); err == nil || !strings.Contains(err.Error(), "同名变量") {
		t.Fatalf("同分组同名应被拒，got %v", err)
	}
	// 不同分组允许同名。
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g2.ID, Name: "dup", Value: strPtr("c")})

	// 分组变量支持敏感值：列表/解析只回掩码，明文仅写权限回显（与项目变量一致）。
	sec, err := f.s.CreateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g1.ID, Name: "sec", Value: strPtr("s3cret"), IsSecret: 1,
	})
	if err != nil {
		t.Fatalf("分组变量敏感值应被允许: %v", err)
	}
	if sec.IsSecret != 1 || sec.Value != varx.MaskedValue || !sec.HasValue {
		t.Fatalf("分组敏感值视图应脱敏: %+v", sec)
	}
	if err := f.s.DeleteVariable(f.ctx, f.admin.ID, f.admin.Type, sec.ID); err != nil {
		t.Fatalf("DeleteVariable sec: %v", err)
	}
	// 文档目录不能挂分组变量。
	if _, err := f.s.CreateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: docGroup.ID, Name: "inDoc", Value: strPtr("x"),
	}); err == nil || !strings.Contains(err.Error(), "接口目录") {
		t.Fatalf("文档目录应被拒，got %v", err)
	}

	// 列表按分组过滤。
	list, err := f.s.ListVariables(f.ctx, f.admin.ID, f.admin.Type, dto.VariableListQuery{
		ProjectID: f.proj.ID, Scope: model.VarScopeFolder, GroupID: g1.ID,
	}, false)
	if err != nil {
		t.Fatalf("ListVariables: %v", err)
	}
	if len(list) != 1 || list[0].Name != "dup" || list[0].GroupID != g1.ID {
		t.Fatalf("按分组过滤结果异常: %+v", list)
	}

	// 更新时不传 group_id 沿用原分组；值/启用可改。
	upd, err := f.s.UpdateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		ID: list[0].ID, Scope: model.VarScopeFolder, ProjectID: f.proj.ID, Name: "dup", Value: strPtr("a2"),
	})
	if err != nil {
		t.Fatalf("UpdateVariable: %v", err)
	}
	if upd.GroupID != g1.ID || upd.Value != "a2" {
		t.Fatalf("更新后字段异常: %+v", upd)
	}
}

// TestSyncDeleteGroupCascadesFolderVariables 通过同步删除分组：分组与其分组变量都软删，
// 并为每个分组变量写删除流水（客户端才能收敛）。
func TestSyncDeleteGroupCascadesFolderVariables(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	g := f.newFolder(t, "同步删分组", 0)
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "a", Value: strPtr("1")})
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "b", Value: strPtr("2")})
	before, err := f.s.repo.ListVariables(f.ctx, repository.VariableFilter{ProjectID: f.proj.ID, Scope: model.VarScopeFolder, GroupID: g.ID})
	if err != nil || len(before) != 2 {
		t.Fatalf("fixture vars: %v len=%d", err, len(before))
	}

	out := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-grp-del-1", model.SyncOpDelete, model.SyncTypeGroup, g.ExtUID, SyncPayload{})
	if out.Status != "ok" {
		t.Fatalf("删除分组失败: %+v", out)
	}
	if left, _ := f.s.repo.ListVariables(f.ctx, repository.VariableFilter{ProjectID: f.proj.ID, Scope: model.VarScopeFolder}); len(left) != 0 {
		t.Fatalf("同步删除分组后仍残留分组变量: %+v", left)
	}
	ch, err := f.s.SyncChanges(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 200)
	if err != nil {
		t.Fatalf("SyncChanges: %v", err)
	}
	gotVarDel := map[string]bool{}
	gotGroupDel := false
	for _, it := range ch.Items {
		if it.Op != model.SyncOpDelete && !it.Deleted {
			continue
		}
		if it.Type == model.SyncTypeGroup && it.UID == g.ExtUID {
			gotGroupDel = true
		}
		if it.Type == model.SyncTypeVariable {
			gotVarDel[it.UID] = true
		}
	}
	for _, v := range before {
		if !gotVarDel[v.ExtUID] {
			t.Errorf("变更流水缺少分组变量删除：%s", v.ExtUID)
		}
	}
	if !gotGroupDel {
		t.Error("变更流水缺少分组删除")
	}
}
