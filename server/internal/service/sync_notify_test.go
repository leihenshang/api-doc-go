package service

// 窄范围站内通知：sync push 真正落库变更后，向项目其他成员发一条聚合通知
// （「设备 X 在项目「Y」同步了 N 项更新」）；操作者本人不收、空变更不发、通知失败不影响 push。

import (
	"encoding/json"
	"strings"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/page"
)

func listNotifs(t *testing.T, f *varFixture, userID uint64) []model.Notification {
	t.Helper()
	res, err := f.s.ListNotifications(f.ctx, userID, page.Query{PageNum: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	return res.Items
}

func TestSyncPushNotifiesOtherMembers(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	bob := f.registerReadonly(t, "notify-bob")

	body, _ := json.Marshal(SyncPayload{Name: "通知接口", Method: "GET", URL: "/n"})
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-n", DeviceName: "办公机",
		Ops: []SyncOpIn{{OpID: "notify-op-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: "notify-uid-1", Payload: body}},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}

	// 其他成员收到一条聚合通知，内容含设备名/项目名/条数。
	got := listNotifs(t, f, bob.ID)
	if len(got) != 1 {
		t.Fatalf("bob 应收到 1 条通知，got %d: %+v", len(got), got)
	}
	if got[0].Title != "同步更新" || !strings.Contains(got[0].Content, "办公机") ||
		!strings.Contains(got[0].Content, "1 项") || !strings.Contains(got[0].Content, f.proj.Title) {
		t.Fatalf("通知内容异常: %+v", got[0])
	}
	if got[0].IsRead != 0 {
		t.Fatalf("新通知应为未读: %+v", got[0])
	}

	// 操作者本人不收。
	if own := listNotifs(t, f, f.admin.ID); len(own) != 0 {
		t.Fatalf("操作者本人不应收到通知: %+v", own)
	}
}

func TestSyncPushNotificationAggregatesOps(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	bob := f.registerReadonly(t, "notify-agg-bob")

	b1, _ := json.Marshal(SyncPayload{Name: "A", Method: "GET", URL: "/a"})
	b2, _ := json.Marshal(SyncPayload{Name: "B", Method: "GET", URL: "/b"})
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-agg", DeviceName: "批量设备",
		Ops: []SyncOpIn{
			{OpID: "notify-agg-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: "notify-agg-uid-1", Payload: b1},
			{OpID: "notify-agg-2", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: "notify-agg-uid-2", Payload: b2},
		},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}
	got := listNotifs(t, f, bob.ID)
	if len(got) != 1 {
		t.Fatalf("同一次 push 应聚合为 1 条通知，got %d", len(got))
	}
	if !strings.Contains(got[0].Content, "2 项") {
		t.Fatalf("通知应含聚合条数 2: %q", got[0].Content)
	}
}

func TestSyncPushNoNotificationOnEmptyOrRejected(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	bob := f.registerReadonly(t, "notify-empty-bob")

	// 空 ops：不发通知。
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-empty",
	}); err != nil {
		t.Fatalf("SyncPush empty: %v", err)
	}
	// 全部 rejected（未知类型）：不发通知。
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-rej",
		Ops: []SyncOpIn{{OpID: "notify-rej-1", Op: model.SyncOpUpsert, Type: "bogus", UID: "x", Payload: json.RawMessage(`{}`)}},
	}); err != nil {
		t.Fatalf("SyncPush rejected: %v", err)
	}
	if got := listNotifs(t, f, bob.ID); len(got) != 0 {
		t.Fatalf("空变更/全部拒绝不应发通知: %+v", got)
	}

	// 正常 push 发 1 条；同一 op_id 幂等重放不再发。
	body, _ := json.Marshal(SyncPayload{Name: "幂等接口", Method: "GET", URL: "/idem"})
	req := &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-idem", DeviceName: "幂等设备",
		Ops: []SyncOpIn{{OpID: "notify-idem-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: "notify-idem-uid", Payload: body}},
	}
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, req); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}
	if got := listNotifs(t, f, bob.ID); len(got) != 1 {
		t.Fatalf("首次 push 应发 1 条通知，got %d", len(got))
	}
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, req); err != nil {
		t.Fatalf("SyncPush replay: %v", err)
	}
	if got := listNotifs(t, f, bob.ID); len(got) != 1 {
		t.Fatalf("幂等重放不应重复通知，got %d", len(got))
	}
}

// TestSyncPushNotifiesAllOtherMembers 多成员时每人一条聚合通知；未加入项目的用户不收。
func TestSyncPushNotifiesAllOtherMembers(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	bob := f.registerReadonly(t, "notify-m-bob")
	carol := f.registerReadonly(t, "notify-m-carol")
	outsider, err := f.s.Register(f.ctx, dto.RegisterReq{Name: "notify-m-out", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register outsider: %v", err)
	}

	body, _ := json.Marshal(SyncPayload{Name: "多成员接口", Method: "GET", URL: "/multi"})
	if _, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-m", DeviceName: "多成员设备",
		Ops: []SyncOpIn{{OpID: "notify-m-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: "notify-m-uid", Payload: body}},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}
	for _, uid := range []uint64{bob.ID, carol.ID} {
		if got := listNotifs(t, f, uid); len(got) != 1 {
			t.Fatalf("成员 %d 应收到 1 条通知，got %d", uid, len(got))
		}
	}
	if got := listNotifs(t, f, outsider.ID); len(got) != 0 {
		t.Fatalf("非成员不应收到通知: %+v", got)
	}
}
