package service

// 修订历史来源：RevisionItem 除 action 外还要能看到「来源入口（web/sync）」与「来源设备」。
// 设备来自快照 revision 对应的 change_log.device（写入时与业务同事务落库），无需新迁移。

import (
	"encoding/json"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

func TestRevisionSourceAndDevice(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)

	// ① Web 保存：source=web，device 留空（change_log.device 固定为 "web"，不当设备名展示）。
	a, err := f.s.CreateApi(f.ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "Web 接口", URL: "/web", HttpMethodType: "GET",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	items, err := f.s.ListRevisions(f.ctx, f.admin.ID, f.admin.Type, model.SnapshotEntityAPI, a.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("ListRevisions web: %v %+v", err, items)
	}
	if items[0].Source != "web" || items[0].Device != "" || items[0].Action != model.SnapshotActionCreate {
		t.Fatalf("Web 保存来源字段异常: %+v", items[0])
	}

	// ② 客户端同步写入（带 device_name）：action=sync，source=sync，device=设备名。
	const apiUID = "rev-src-api-1"
	body, _ := json.Marshal(SyncPayload{Name: "客户端接口", Method: "POST", URL: "/sync"})
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-1", DeviceName: "测试设备",
		Ops: []SyncOpIn{{OpID: "rev-src-op-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: apiUID, Payload: body}},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}
	synced, err := f.s.repo.FindApiByExtUID(f.ctx, f.proj.ID, apiUID)
	if err != nil || synced == nil {
		t.Fatalf("同步后应能查到接口: %v", err)
	}
	items, err = f.s.ListRevisions(f.ctx, f.admin.ID, f.admin.Type, model.SnapshotEntityAPI, synced.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("ListRevisions sync api: %v %+v", err, items)
	}
	if items[0].Action != model.SnapshotActionSync || items[0].Source != "sync" || items[0].Device != "测试设备" {
		t.Fatalf("同步快照来源字段异常: %+v", items[0])
	}

	// ③ 只传 device_id（未传 device_name）：device 回落 device_id。
	const docUID = "rev-src-doc-1"
	dbody, _ := json.Marshal(SyncPayload{Name: "客户端文档", Content: "正文"})
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-only-id",
		Ops: []SyncOpIn{{OpID: "rev-src-op-2", Op: model.SyncOpUpsert, Type: model.SyncTypeDoc, UID: docUID, Payload: dbody}},
	}); err != nil {
		t.Fatalf("SyncPush doc: %v", err)
	}
	doc, err := f.s.repo.FindDocByExtUID(f.ctx, f.proj.ID, docUID)
	if err != nil || doc == nil {
		t.Fatalf("同步后应能查到文档: %v", err)
	}
	ditems, err := f.s.ListRevisions(f.ctx, f.admin.ID, f.admin.Type, model.SnapshotEntityDoc, doc.ID)
	if err != nil || len(ditems) != 1 {
		t.Fatalf("ListRevisions sync doc: %v %+v", err, ditems)
	}
	if ditems[0].Source != "sync" || ditems[0].Device != "dev-only-id" {
		t.Fatalf("device 应回落 device_id: %+v", ditems[0])
	}

	// ④ RevisionDiff 内嵌的历史项同样带来源字段（diff 页也要能显示「来自设备 X」）。
	diff, err := f.s.RevisionDiff(f.ctx, f.admin.ID, f.admin.Type, model.SnapshotEntityAPI, synced.ID, items[0].ID)
	if err != nil {
		t.Fatalf("RevisionDiff: %v", err)
	}
	if diff.Revision.Source != "sync" || diff.Revision.Device != "测试设备" {
		t.Fatalf("RevisionDiff 来源字段缺失: %+v", diff.Revision)
	}

	// ⑤ Web 回滚留下的快照：action=restore，source=web，device 为空。
	if err := f.s.RestoreRevision(f.ctx, f.admin.ID, f.admin.Type, model.SnapshotEntityAPI, synced.ID, items[0].ID); err != nil {
		t.Fatalf("RestoreRevision: %v", err)
	}
	items, err = f.s.ListRevisions(f.ctx, f.admin.ID, f.admin.Type, model.SnapshotEntityAPI, synced.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("回滚后应再留 1 份快照: %v %+v", err, items)
	}
	if items[0].Action != model.SnapshotActionRestore || items[0].Source != "web" || items[0].Device != "" {
		t.Fatalf("回滚快照来源字段异常: %+v", items[0])
	}
}
