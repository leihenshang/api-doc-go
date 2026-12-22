package service

// R2：全局变量（scope=3，跨项目）必须随同步下发到客户端。
// 不下发的话，客户端解析 {{var}} 拿不到管理员配的全局变量 ——
// 同一请求在 Web 与客户端会跑出不同结果。

import (
	"encoding/json"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

func TestSyncGlobalVariablesAreDelivered(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	val := "https://api.example.com"
	if _, err := f.s.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeGlobal, Name: "global_host", Value: &val,
	}); err != nil {
		t.Fatalf("CreateVariable 全局变量: %v", err)
	}

	// ① 增量响应必须附带全局变量。
	ch, err := f.s.SyncChanges(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 200)
	if err != nil {
		t.Fatalf("SyncChanges: %v", err)
	}
	if !hasGlobalVar(ch.Items, "global_host") {
		t.Fatalf("增量响应未附带全局变量: %+v", ch.Items)
	}

	// ② 全量快照同样要附带（首次拉取即可拿到，不必等下一轮增量）。
	sn, err := f.s.SyncSnapshot(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 500)
	if err != nil {
		t.Fatalf("SyncSnapshot: %v", err)
	}
	if !hasGlobalVar(sn.Items, "global_host") {
		t.Fatalf("全量快照未附带全局变量: %+v", sn.Items)
	}
}

// hasGlobalVar 判断条目里是否有指定名字的全局变量（载荷 scope=3）。
func hasGlobalVar(items []SyncItem, name string) bool {
	for _, it := range items {
		if it.Type != model.SyncTypeVariable || len(it.Payload) == 0 {
			continue
		}
		var p SyncPayload
		if err := json.Unmarshal(it.Payload, &p); err != nil {
			continue
		}
		if p.Scope == int(model.VarScopeGlobal) && p.Name == name {
			return true
		}
	}
	return false
}

// Admin can delete a global variable through sync; the tombstone is delivered
// in both incremental changes and snapshot so other clients remove it, while a
// non-admin project member is refused and client upserts of globals rejected.
func TestSyncGlobalVariableDeleteTombstoneAndPermissions(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	val := "global-value"
	v, err := f.s.CreateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeGlobal, Name: "global_del", Value: &val,
	})
	if err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}
	_ = v
	vars, err := f.s.repo.ListGlobalVariablesAll(f.ctx)
	if err != nil || len(vars) == 0 {
		t.Fatalf("list globals: %+v / %v", vars, err)
	}
	uid := vars[0].ExtUID

	// A non-admin project member with full project permissions still cannot
	// delete the shared global variable through sync.
	bob, err := f.s.Register(f.ctx, dto.RegisterReq{Name: "globalbob", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.AddMember(f.ctx, f.admin.ID, f.admin.Type, dto.MemberAddReq{
		ProjectID: f.proj.ID, UserID: bob.ID, Permission: model.PermAll,
	}); err != nil {
		t.Fatal(err)
	}
	deny, err := f.s.SyncPush(f.ctx, bob.ID, bob.Type, &SyncPushReq{
		ProjectID: f.proj.ID,
		Ops:       []SyncOpIn{{OpID: "bob-global-del", Op: model.SyncOpDelete, Type: model.SyncTypeVariable, UID: uid}},
	})
	if err != nil {
		t.Fatalf("SyncPush bob: %v", err)
	}
	if len(deny.Results) != 1 || deny.Results[0].Status != SyncStatusRejected || deny.Results[0].Reason != "forbidden" {
		t.Fatalf("non-admin global delete = %+v, want rejected forbidden", deny.Results)
	}

	// Client-side global upsert is rejected: globals stay server/admin owned.
	up, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID,
		Ops: []SyncOpIn{{
			OpID: "global-upsert-ro", Op: model.SyncOpUpsert, Type: model.SyncTypeVariable, UID: "new-global-uid",
			Payload: mustJSON(t, SyncPayload{Scope: int(model.VarScopeGlobal), Name: "new_global", Value: "x"}),
		}},
	})
	if err != nil {
		t.Fatalf("SyncPush upsert: %v", err)
	}
	if up.Results[0].Status != SyncStatusRejected || up.Results[0].Reason != "global_readonly" {
		t.Fatalf("global upsert = %+v, want rejected global_readonly", up.Results[0])
	}

	okResp, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID,
		Ops:       []SyncOpIn{{OpID: "admin-global-del", Op: model.SyncOpDelete, Type: model.SyncTypeVariable, UID: uid}},
	})
	if err != nil {
		t.Fatalf("SyncPush admin delete: %v", err)
	}
	if okResp.Results[0].Status != SyncStatusOK {
		t.Fatalf("admin global delete = %+v", okResp.Results[0])
	}
	row, err := f.s.repo.FindVariableByExtUID(f.ctx, f.proj.ID, uid)
	if err != nil || row == nil || row.IsDeleted != model.IsDeletedYes {
		t.Fatalf("global variable should be soft deleted: %+v err=%v", row, err)
	}

	ch, err := f.s.SyncChanges(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 200)
	if err != nil {
		t.Fatalf("SyncChanges: %v", err)
	}
	if !hasGlobalVarDelete(ch.Items, uid) {
		t.Errorf("incremental changes missing global delete tombstone: %+v", ch.Items)
	}
	sn, err := f.s.SyncSnapshot(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 500)
	if err != nil {
		t.Fatalf("SyncSnapshot: %v", err)
	}
	if !hasGlobalVarDelete(sn.Items, uid) {
		t.Errorf("snapshot missing global delete tombstone: %+v", sn.Items)
	}
}

func hasGlobalVarDelete(items []SyncItem, uid string) bool {
	for _, it := range items {
		if it.Type == model.SyncTypeVariable && it.UID == uid && (it.Op == model.SyncOpDelete || it.Deleted) {
			return true
		}
	}
	return false
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Deleting an API through sync cascades soft-deleting its response samples and
// writes delete change rows for both, so other devices converge together.
func TestSyncAPIDeleteCascadesResponseExamples(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	api := f.newAPI(t, "cascade", "https://example.test/api", "")
	ex := &model.ApiReturnSample{ProjectID: f.proj.ID, ApiID: api.ID, ExtUID: "sample-cascade", Name: "s", SampleText: "{}", Status: 200}
	if err := f.s.repo.CreateApiReturnSample(f.ctx, ex); err != nil {
		t.Fatalf("CreateApiReturnSample: %v", err)
	}
	resp, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID,
		Ops: []SyncOpIn{{
			OpID: "cascade-api-del", Op: model.SyncOpDelete, Type: model.SyncTypeAPI, UID: api.ExtUID,
		}},
	})
	if err != nil || len(resp.Results) != 1 || resp.Results[0].Status != SyncStatusOK {
		t.Fatalf("delete api: resp=%+v err=%v", resp, err)
	}
	if _, err := f.s.repo.GetApiReturnSample(f.ctx, ex.ID); err == nil {
		t.Error("response example should be soft-deleted with its API")
	}
	ch, err := f.s.SyncChanges(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 200)
	if err != nil {
		t.Fatalf("SyncChanges: %v", err)
	}
	gotExampleDelete := false
	for _, it := range ch.Items {
		if it.Type == model.SyncTypeExample && it.UID == "sample-cascade" && (it.Deleted || it.Op == model.SyncOpDelete) {
			gotExampleDelete = true
		}
	}
	if !gotExampleDelete {
		t.Errorf("changes missing cascaded example delete: %+v", ch.Items)
	}
}
