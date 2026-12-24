package service

import (
	"encoding/json"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/repository"
)

// 请求级变量统一走 variable 表：客户端以 scope=1 + api_uid 推送，服务端落库并
// 通过增量/快照回传 api_uid；删除接口时级联软删并写删除流水，恢复时一并还原。
func TestRequestVariableSyncAndCascade(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	api := f.newAPIGroup(t, "登录", "https://example.com/login", 0)
	uid := api.ExtUID + ":token"

	out := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-rv-1", model.SyncOpUpsert, model.SyncTypeVariable, uid, SyncPayload{
		Scope: int(model.VarScopeRequest), APIUID: api.ExtUID, Name: "token", Value: "t0",
		Description: "令牌", Enabled: boolPtr(true),
	})
	if out.Status != "ok" || out.UID != uid {
		t.Fatalf("推送请求变量失败: %+v", out)
	}
	vars, err := f.s.repo.ListVariables(f.ctx, repository.VariableFilter{
		ProjectID: f.proj.ID, Scope: model.VarScopeRequest, ApiID: api.ID,
	})
	if err != nil || len(vars) != 1 {
		t.Fatalf("请求变量落库异常: %v len=%d", err, len(vars))
	}
	if vars[0].ApiID != api.ID || vars[0].ExtUID != uid || vars[0].Value != "t0" || vars[0].Description != "令牌" {
		t.Fatalf("请求变量字段异常: %+v", vars[0])
	}

	// 增量载荷与快照路径都带 scope=1 + api_uid。
	raw, err := f.s.loadPayload(f.ctx, f.proj.ID, model.SyncTypeVariable, uid, true)
	if err != nil {
		t.Fatalf("loadPayload: %v", err)
	}
	var p SyncPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Scope != int(model.VarScopeRequest) || p.APIUID != api.ExtUID {
		t.Fatalf("增量载荷 scope=%d api_uid=%q", p.Scope, p.APIUID)
	}
	items, err := f.s.snapshotRows(f.ctx, f.proj.ID, &snapshotSlice{vars: vars}, true)
	if err != nil {
		t.Fatalf("snapshotRows: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("快照条目数 = %d", len(items))
	}
	var sp SyncPayload
	if err := json.Unmarshal(items[0].Payload, &sp); err != nil {
		t.Fatal(err)
	}
	if sp.Scope != int(model.VarScopeRequest) || sp.APIUID != api.ExtUID {
		t.Fatalf("快照载荷 scope=%d api_uid=%q", sp.Scope, sp.APIUID)
	}

	// 同步删除接口：级联软删请求变量并写删除流水（客户端才能收敛）。
	del := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-api-del-1", model.SyncOpDelete, model.SyncTypeAPI, api.ExtUID, SyncPayload{})
	if del.Status != "ok" {
		t.Fatalf("删除接口失败: %+v", del)
	}
	// 软删后常规列表为空；但回收站恢复应还原请求变量。
	res, err := f.s.RestoreApis(f.ctx, f.admin.ID, f.admin.Type, []uint64{api.ID})
	if err != nil || res.Restored != 1 {
		t.Fatalf("RestoreApis: %+v err=%v", res, err)
	}
	left, err := f.s.repo.ListVariables(f.ctx, repository.VariableFilter{
		ProjectID: f.proj.ID, Scope: model.VarScopeRequest, ApiID: api.ID,
	})
	if err != nil || len(left) != 1 || left[0].ExtUID != uid {
		t.Fatalf("恢复接口应连带恢复请求变量: %v len=%d", err, len(left))
	}

	// REST 删除接口同样级联；恢复同样还原。
	if err := f.s.DeleteApi(f.ctx, f.admin.ID, f.admin.Type, api.ID); err != nil {
		t.Fatalf("DeleteApi: %v", err)
	}
	if _, err := f.s.RestoreApis(f.ctx, f.admin.ID, f.admin.Type, []uint64{api.ID}); err != nil {
		t.Fatalf("RestoreApis after DeleteApi: %v", err)
	}
}

// 与 Web 已建行撞名时复用该行并返回服务端 UID（ext_uid 稳定）。
func TestSyncVariableReusesExistingRowAndKeepsUID(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	// Web 先建项目通用（集合级）变量。
	web, err := f.s.CreateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "region", Value: strPtr("web"),
	})
	if err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}
	out := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-col-1", model.SyncOpUpsert, model.SyncTypeVariable, "col-uid:region", SyncPayload{
		Scope: int(model.VarScopeProject), Name: "region", Value: "client", Enabled: boolPtr(true),
	})
	if out.Status != "ok" {
		t.Fatalf("推送集合变量失败: %+v", out)
	}
	if out.UID == "" || out.UID == "col-uid:region" {
		t.Fatalf("服务端应回传已有行的规范 uid，got %q", out.UID)
	}
	list, err := f.s.ListVariables(f.ctx, f.admin.ID, f.admin.Type, dto.VariableListQuery{
		ProjectID: f.proj.ID, Scope: model.VarScopeProject,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != web.ID || list[0].Value != "client" {
		t.Fatalf("应复用原行且保持 ext_uid: %+v", list)
	}
	gotRow, err := f.s.repo.GetVariable(f.ctx, list[0].ID)
	if err != nil || gotRow.ExtUID != out.UID {
		t.Fatalf("服务端应保留原 ext_uid %q，got %+v err=%v", out.UID, gotRow, err)
	}

	// 分组变量同理：Web 先建 → 客户端同名推送复用并保留原 ext_uid。
	g := f.newFolder(t, "分组", 0)
	fv := f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "token", Value: strPtr("web")})
	out2 := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-fv-5", model.SyncOpUpsert, model.SyncTypeVariable, g.ExtUID+":token", SyncPayload{
		Scope: int(model.VarScopeFolder), GroupUID: g.ExtUID, Name: "token", Value: "client", Enabled: boolPtr(true),
	})
	fvRow, err := f.s.repo.GetVariable(f.ctx, fv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if out2.Status != "ok" || out2.UID != fvRow.ExtUID {
		t.Fatalf("分组变量应回传原 uid %q，got %+v", fvRow.ExtUID, out2)
	}
}

// 分组变量敏感值：同步推送与 REST 创建都接受，载荷/列表只回掩码，明文仅有权回显。
func TestFolderVariableSecretSync(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	g := f.newFolder(t, "敏感分组", 0)
	out := pushOp(t, f.s, f.admin.ID, f.proj.ID, "op-fs-1", model.SyncOpUpsert, model.SyncTypeVariable, g.ExtUID+":apiKey", SyncPayload{
		Scope: int(model.VarScopeFolder), GroupUID: g.ExtUID, Name: "apiKey", Value: "enc:v1:abc", Secret: true, Enabled: boolPtr(true),
	})
	if out.Status != "ok" {
		t.Fatalf("推送分组敏感变量失败: %+v", out)
	}
	vars := f.folderVars(t)
	if len(vars) != 1 || vars[0].IsSecret != 1 || vars[0].Value != "••••••" || !vars[0].HasValue {
		t.Fatalf("分组敏感变量列表应掩码: %+v", vars)
	}
	raw, _ := f.s.loadPayload(f.ctx, f.proj.ID, model.SyncTypeVariable, out.UID, false)
	var p SyncPayload
	_ = json.Unmarshal(raw, &p)
	if !p.Secret || p.Redacted || p.Value != "enc:v1:abc" {
		t.Fatalf("密文应原样同步回传且不算 redacted: %+v", p)
	}
}

// 回收站恢复分组（通过恢复其下接口触发祖先链）时一并还原被级联软删的分组变量。
func TestRestoreGroupRestoresFolderVariables(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	g := f.newFolder(t, "待恢复分组", 0)
	api := f.newAPIGroup(t, "子接口", "https://example.com/a", g.ID)
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "host", Value: strPtr("h")})
	manual := f.newVar(t, dto.VariableReq{Scope: model.VarScopeFolder, ProjectID: f.proj.ID, GroupID: g.ID, Name: "gone", Value: strPtr("x")})
	// 用户先手工删掉的变量，不应随分组恢复被复活。
	if err := f.s.DeleteVariable(f.ctx, f.admin.ID, f.admin.Type, manual.ID); err != nil {
		t.Fatalf("DeleteVariable manual: %v", err)
	}
	if err := f.s.DeleteGroup(f.ctx, f.admin.ID, f.admin.Type, g.ID); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if vars := f.folderVars(t); len(vars) != 0 {
		t.Fatalf("删除分组后分组变量应被级联软删: %+v", vars)
	}
	if _, err := f.s.RestoreApis(f.ctx, f.admin.ID, f.admin.Type, []uint64{api.ID}); err != nil {
		t.Fatalf("RestoreApis: %v", err)
	}
	vars := f.folderVars(t)
	if len(vars) != 1 || vars[0].Name != "host" || vars[0].GroupID != g.ID {
		t.Fatalf("恢复分组应只恢复级联删除的分组变量: %+v", vars)
	}
}
