package service

// 本地删除传播的服务端契约（方案 §4.3 / 实现细节 §14）：
// 删除操作带上次版本号；被改过就判冲突并回传当前版本；base_rev=0 强制删除；
// 删除后同一编号的 upsert 能复活条目；删除是软删，进回收站可还原。

import (
	"context"
	"encoding/json"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

// pushDelete submits one delete op and returns its verdict.
func pushDelete(t *testing.T, s *Service, userID, projectID uint64, opID, typ, uid string, baseRev int64) SyncOpOut {
	t.Helper()
	resp, err := s.SyncPush(context.Background(), userID, model.UserTypeSuperuser, &SyncPushReq{
		ProjectID: projectID, DeviceID: "dev-test", DeviceName: "测试设备",
		Ops: []SyncOpIn{{OpID: opID, Op: model.SyncOpDelete, Type: typ, UID: uid, BaseRev: baseRev}},
	})
	if err != nil {
		t.Fatalf("SyncPush delete: %v", err)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("delete 结果异常: %+v", resp.Results)
	}
	return resp.Results[0]
}

// TestSyncDeleteConflictWhenEdited 删除前被别人改过 → conflict，且回传当前版本号与内容；
// 实体不能被删掉。
func TestSyncDeleteConflictWhenEdited(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	created := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-conflict", "op-dc-create", SyncPayload{
		Name: "用户列表", Method: "GET", URL: "/v1/users",
	})
	// 本机上次见到的是 created.ItemRev，之后别人又改了一次。
	edited := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-conflict", "op-dc-edit", SyncPayload{
		Name: "用户列表（别人改过）", Method: "GET", URL: "/v1/users",
	})
	if edited.ItemRev <= created.ItemRev {
		t.Fatalf("第二次修改应产生更大的修订号: %d -> %d", created.ItemRev, edited.ItemRev)
	}

	out := pushDelete(t, f.s, f.admin.ID, f.proj.ID, "op-dc-delete", model.SyncTypeAPI, "api-del-conflict", created.ItemRev)
	if out.Status != "conflict" {
		t.Fatalf("删除前被改过应判 conflict，got %+v", out)
	}
	if out.ItemRev != edited.ItemRev {
		t.Errorf("conflict 的 item_rev = %d, want %d", out.ItemRev, edited.ItemRev)
	}
	var server SyncPayload
	if len(out.Server) == 0 || json.Unmarshal(out.Server, &server) != nil {
		t.Fatalf("conflict 应回传服务端当前版本: %s", out.Server)
	}
	if server.Name != "用户列表（别人改过）" {
		t.Errorf("回传的服务端版本不对: %+v", server)
	}
	// 冲突后实体必须还在（软删未发生）。
	a, err := f.s.repo.FindApiByExtUID(ctx, f.proj.ID, "api-del-conflict")
	if err != nil || a == nil || a.IsDeleted == model.IsDeletedYes {
		t.Fatalf("冲突的删除不应改动实体: %v %+v", err, a)
	}
}

// TestSyncDeleteForceOverwrite 用户明确选「用我的」时以 base_rev = 0 强制删除：
// 即使服务器上这条已经改过也照删；被删后进入回收站（软删）。
func TestSyncDeleteForceOverwrite(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-force", "op-df-create", SyncPayload{Name: "忘掉", Method: "GET", URL: "/v1/x"})
	pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-force", "op-df-edit", SyncPayload{Name: "被别人改名", Method: "GET", URL: "/v1/x"})

	out := pushDelete(t, f.s, f.admin.ID, f.proj.ID, "op-df-delete", model.SyncTypeAPI, "api-del-force", 0)
	if out.Status != "ok" {
		t.Fatalf("base_rev=0 应强制删除，got %+v", out)
	}
	a, err := f.s.repo.FindApiByExtUID(ctx, f.proj.ID, "api-del-force")
	if err != nil || a == nil || a.IsDeleted != model.IsDeletedYes {
		t.Fatalf("强制删除后应为软删（进回收站）: %v %+v", err, a)
	}
}

// TestSyncDeleteMarksTombstoneAndIsIdempotent 删除正常路径：带正确版本号成功、
// 写删除流水，重复提交同一 op 不二次生效。
func TestSyncDeleteMarksTombstoneAndIsIdempotent(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	created := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-ok", "op-dok-create", SyncPayload{Name: "可删", Method: "GET", URL: "/v1/y"})
	out := pushDelete(t, f.s, f.admin.ID, f.proj.ID, "op-dok-delete", model.SyncTypeAPI, "api-del-ok", created.ItemRev)
	if out.Status != "ok" {
		t.Fatalf("带正确版本号的删除应成功: %+v", out)
	}
	a, err := f.s.repo.FindApiByExtUID(ctx, f.proj.ID, "api-del-ok")
	if err != nil || a == nil || a.IsDeleted != model.IsDeletedYes {
		t.Fatalf("删除后应为软删墓碑: %v %+v", err, a)
	}
	changes := changeCount(t, f)

	// 同一 op_id 重放：命中幂等，返回同一结果且不再写流水。
	again := pushDelete(t, f.s, f.admin.ID, f.proj.ID, "op-dok-delete", model.SyncTypeAPI, "api-del-ok", created.ItemRev)
	if again.Status != "ok" || again.ItemRev != out.ItemRev {
		t.Fatalf("重放应返回同一结果: %+v vs %+v", again, out)
	}
	if after := changeCount(t, f); after != changes {
		t.Fatalf("重放不应写新流水: before=%d after=%d", changes, after)
	}
}

// TestSyncUpsertRevivesDeletedItem 删除后，同一编号的 upsert 能把条目复活
// （例如另一台设备并不知道删除，或者用户从回收站恢复后继续编辑）。
func TestSyncUpsertRevivesDeletedItem(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	created := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-revive", "op-dr-create", SyncPayload{Name: "旧名", Method: "GET", URL: "/v1/z"})
	out := pushDelete(t, f.s, f.admin.ID, f.proj.ID, "op-dr-delete", model.SyncTypeAPI, "api-del-revive", created.ItemRev)
	if out.Status != "ok" {
		t.Fatalf("删除应成功: %+v", out)
	}

	revived := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-revive", "op-dr-revive", SyncPayload{Name: "新名", Method: "POST", URL: "/v2/z"})
	if revived.Status != "ok" {
		t.Fatalf("复活请求应成功: %+v", revived)
	}
	a, err := f.s.repo.FindApiByExtUID(ctx, f.proj.ID, "api-del-revive")
	if err != nil || a == nil {
		t.Fatalf("FindApiByExtUID: %v", err)
	}
	if a.IsDeleted == model.IsDeletedYes || a.ApiName != "新名" || a.HttpMethodType != "POST" || a.URL != "/v2/z" {
		t.Fatalf("upsert 应把软删条目复活并更新: %+v", a)
	}
}

// TestSyncDeleteRequiresDeletePermission 只有 update 位、没有 delete 位的成员
// 发删除会被权限拦截（整批拒绝，不进入逐条结果）；他有 update 位时普通 upsert 仍可用。
func TestSyncDeleteRequiresDeletePermission(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	bob, err := f.s.Register(ctx, dto.RegisterReq{Name: "bob", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("register bob: %v", err)
	}
	if err := f.s.AddMember(ctx, f.admin.ID, f.admin.Type, dto.MemberAddReq{
		ProjectID: f.proj.ID, UserID: bob.ID, Permission: model.PermUpdate,
	}); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	created := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-perm", "op-dp-create", SyncPayload{Name: "权限", Method: "GET", URL: "/v1/p"})

	// 用 bob（有 update、无 delete）提交删除。
	_, err = f.s.SyncPush(ctx, bob.ID, bob.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev",
		Ops: []SyncOpIn{{OpID: "op-dp-delete", Op: model.SyncOpDelete, Type: model.SyncTypeAPI, UID: "api-del-perm", BaseRev: created.ItemRev}},
	})
	if err == nil {
		t.Fatal("没有删除权限的成员发删除应被拒")
	}
	a, _ := f.s.repo.FindApiByExtUID(ctx, f.proj.ID, "api-del-perm")
	if a == nil || a.IsDeleted == model.IsDeletedYes {
		t.Fatalf("被权限拦截的删除不应改动实体: %+v", a)
	}

	// 同一成员改个名字仍可以（update 位够用）。
	if _, err := f.s.SyncPush(ctx, bob.ID, bob.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev",
		Ops: []SyncOpIn{{OpID: "op-dp-edit", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: "api-del-perm", BaseRev: created.ItemRev,
			Payload: json.RawMessage(`{"name":"bob 改的","method":"GET","url":"/v1/p"}`)}},
	}); err != nil {
		t.Fatalf("有 update 位的普通更新应放行: %v", err)
	}
}

// TestSyncDeleteReadonlyProject 项目关闭客户端写入后，删除同样被拒绝（readonly）。
func TestSyncDeleteReadonlyProject(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	created := pushAPI(t, f.s, f.admin.ID, f.proj.ID, "api-del-ro", "op-dro-create", SyncPayload{Name: "只读", Method: "GET", URL: "/v1/r"})
	off := false
	if _, err := f.s.UpdateProject(ctx, f.admin.ID, f.admin.Type, dto.ProjectUpdateReq{ID: f.proj.ID, ClientWriteEnabled: &off}); err != nil {
		t.Fatalf("disable client writes: %v", err)
	}
	out := pushDelete(t, f.s, f.admin.ID, f.proj.ID, "op-dro-delete", model.SyncTypeAPI, "api-del-ro", created.ItemRev)
	if out.Status != "rejected" || out.Reason != "readonly" {
		t.Fatalf("关闭客户端写入后删除应 rejected/readonly，got %+v", out)
	}
	a, _ := f.s.repo.FindApiByExtUID(ctx, f.proj.ID, "api-del-ro")
	if a == nil || a.IsDeleted == model.IsDeletedYes {
		t.Fatalf("只读项目里的删除不应生效: %+v", a)
	}
}
