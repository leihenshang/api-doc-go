package service

// 同步活动 API：GET /api/v1/sync/activity?project_id=&limit=
// 数据源 change_log，关联操作者用户名与成功的 sync_op，按项目读权限校验。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
)

// newActivityFixture 管理员 + 项目 + 只读成员 bob + 无权限局外人 charlie。
func newActivityFixture(t *testing.T) (*varFixture, *model.UserInfo, *model.UserInfo) {
	t.Helper()
	f := newVarFixture(t)
	bob := f.registerReadonly(t, "act-bob")
	charlie, err := f.s.Register(f.ctx, dto.RegisterReq{Name: "act-charlie", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register charlie: %v", err)
	}
	return f, bob, charlie
}

func TestSyncActivityFieldsAndFilters(t *testing.T) {
	t.Parallel()
	f, bob, charlie := newActivityFixture(t)
	ctx := f.ctx

	// 夹具建环境等也会产生变更流水，先记基线，后面只断言本次新增的条目。
	base, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0)
	if err != nil {
		t.Fatalf("SyncActivity baseline: %v", err)
	}

	// Web 建接口 → 一条 web 来源流水。
	webApi, err := f.s.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "Web 接口", URL: "/web", HttpMethodType: "GET",
	})
	if err != nil {
		t.Fatalf("CreateApi: %v", err)
	}

	// 客户端 push → 一条带设备名与幂等键的同步流水。
	const uid = "act-uid-1"
	body, _ := json.Marshal(SyncPayload{Name: "同步接口", Method: "POST", URL: "/sync"})
	if _, err := f.s.SyncPush(ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-act", DeviceName: "设备甲",
		Ops: []SyncOpIn{{OpID: "act-op-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: uid, Payload: body}},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}

	items, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0)
	if err != nil {
		t.Fatalf("SyncActivity: %v", err)
	}
	if len(items) != len(base)+2 {
		t.Fatalf("应在基线 %d 条上新增 2 条（web + sync），got %d: %+v", len(base), len(items), items)
	}
	// 倒序：最新的是 push 那条。
	top := items[0]
	if top.EntityType != model.SyncTypeAPI || top.EntityUID != uid || top.Op != model.SyncOpUpsert {
		t.Fatalf("活动条目内容异常: %+v", top)
	}
	if top.Device != "设备甲" || top.ActorID != f.admin.ID || top.ActorName != "admin" {
		t.Fatalf("活动条目操作者/设备异常: %+v", top)
	}
	if top.SyncOpID != "act-op-1" || top.Result != SyncStatusOK {
		t.Fatalf("活动条目结果/幂等键异常: %+v", top)
	}
	if top.ProjectID != f.proj.ID || top.ID == 0 || top.CreateTime.IsZero() {
		t.Fatalf("活动条目元信息异常: %+v", top)
	}
	// Web 那条：device=web，无 sync_op 关联。
	web := items[1]
	if web.EntityType != model.SyncTypeAPI || web.EntityUID != webApi.ExtUID || web.Device != "web" || web.SyncOpID != "" || web.Result != SyncStatusOK {
		t.Fatalf("Web 活动条目异常: %+v", web)
	}

	// 只读成员（PermQuery）可读。
	if got, err := f.s.SyncActivity(ctx, bob.ID, bob.Type, f.proj.ID, 0); err != nil || len(got) != len(items) {
		t.Fatalf("只读成员应可查看同步活动: %v %+v", err, got)
	}

	// 非成员一律 403。
	_, err = f.s.SyncActivity(ctx, charlie.ID, charlie.Type, f.proj.ID, 0)
	var be *BizError
	if !errors.As(err, &be) || be.Code != errcode.CodeForbidden {
		t.Fatalf("非成员应返回 403，got %v", err)
	}

	// 项目过滤：另一个项目只看得到自己的活动。
	proj2, err := f.s.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "活动项目2"})
	if err != nil {
		t.Fatalf("CreateProject2: %v", err)
	}
	if _, err := f.s.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: proj2.ID, ApiName: "项目2接口", URL: "/p2", HttpMethodType: "GET",
	}); err != nil {
		t.Fatalf("CreateApi p2: %v", err)
	}
	p2items, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, proj2.ID, 0)
	if err != nil || len(p2items) != 1 || p2items[0].ProjectID != proj2.ID {
		t.Fatalf("项目2 活动应仅 1 条且属于项目2: %v %+v", err, p2items)
	}
	for _, it := range items {
		if it.ProjectID != f.proj.ID || strings.HasPrefix(it.EntityUID, "p2") {
			t.Fatalf("项目1 活动混入其它项目: %+v", it)
		}
	}
	if p2items[0].EntityUID == items[0].EntityUID {
		t.Fatalf("项目2 活动不应与项目1 相同: %+v", p2items[0])
	}

	// limit 截断为最新 N 条。
	limited, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != top.ID {
		t.Fatalf("limit=1 应只返回最新一条: %v %+v", err, limited)
	}

	// project_id 必填。
	if _, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, 0, 0); err == nil {
		t.Fatal("缺少 project_id 应报参数错误")
	}
}

func TestSyncActivityLimitClamp(t *testing.T) {
	t.Parallel()
	cases := map[int]int{0: 50, -5: 50, 1: 1, 50: 50, 200: 200, 201: 200, 9999: 200}
	for in, want := range cases {
		if got := clampSyncActivityLimit(in); got != want {
			t.Errorf("clampSyncActivityLimit(%d) = %d, want %d", in, got, want)
		}
	}
}

// TestSyncActivityExcludesRejectedAndConflictSyncOps 失败/冲突的 push 不落 change_log，
// 也不应出现在活动列表里（不能把 conflict 的 sync_op 错挂到上一条成功流水）。
func TestSyncActivityExcludesRejectedAndConflictSyncOps(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	base, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0)
	if err != nil {
		t.Fatalf("SyncActivity baseline: %v", err)
	}

	const uid = "act-conflict-uid"
	body, _ := json.Marshal(SyncPayload{Name: "v1", Method: "GET", URL: "/c"})
	if _, err := f.s.SyncPush(ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-c",
		Ops: []SyncOpIn{{OpID: "act-c-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: uid, Payload: body}},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}
	// 以过期 base_rev 再推 → conflict（写 sync_op 但不写 change_log）。
	if _, err := f.s.SyncPush(ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID, DeviceID: "dev-c",
		Ops: []SyncOpIn{{OpID: "act-c-2", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: uid, BaseRev: 999999, Payload: body}},
	}); err != nil {
		t.Fatalf("SyncPush conflict: %v", err)
	}
	items, err := f.s.SyncActivity(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0)
	if err != nil {
		t.Fatalf("SyncActivity: %v", err)
	}
	if len(items) != len(base)+1 {
		t.Fatalf("冲突不应新增活动条目（基线 %d，期望 %d，got %d）: %+v", len(base), len(base)+1, len(items), items)
	}
	if items[0].EntityUID != uid {
		t.Fatalf("最新活动应是首次 push 的条目: %+v", items[0])
	}
	if items[0].SyncOpID != "act-c-1" {
		t.Fatalf("活动条目不应关联到 conflict 的 sync_op，got %q", items[0].SyncOpID)
	}
}
