package handler

// GET /api/v1/sync/activity 的 HTTP 层契约：必填校验、无权限拒绝、字段与 limit 透传。

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/service"
)

// TestSyncActivityHandler 校验路由参数与返回结构。
func TestSyncActivityHandler(t *testing.T) {
	t.Parallel()
	_, engine, svc := newTestHandler(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	proj, err := svc.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "活动项目"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	// 一条真实变更流水，供活动接口返回。
	body, _ := json.Marshal(service.SyncPayload{Name: "接口A", Method: "GET", URL: "/a"})
	if _, err := svc.SyncPush(ctx, admin.ID, admin.Type, &service.SyncPushReq{
		ProjectID: proj.ID, DeviceID: "dev-h", DeviceName: "处理器甲",
		Ops: []service.SyncOpIn{{
			OpID: "handler-act-op-1", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI,
			UID: "handler-act-uid-1", Payload: body,
		}},
	}); err != nil {
		t.Fatalf("SyncPush: %v", err)
	}

	out := call(t, engine, http.MethodPost, "/api/user/login", "", dto.LoginReq{Name: "admin", Pwd: "admin123"})
	token := out.Data.(map[string]any)["token"].(string)
	if token == "" {
		t.Fatalf("登录未返回 token: %+v", out)
	}

	// 缺 project_id → 22。
	out = call(t, engine, http.MethodGet, "/api/sync/activity", token, nil)
	if out.Code != errcode.CodeParamError {
		t.Fatalf("缺 project_id 应返回 22，got %d (%s)", out.Code, out.Msg)
	}

	// 正常返回：字段齐全，按项目过滤。
	path := "/api/sync/activity?project_id=" + strconv.FormatUint(proj.ID, 10)
	out = call(t, engine, http.MethodGet, path, token, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("同步活动查询失败: %+v", out)
	}
	items, _ := out.Data.([]any)
	if len(items) != 1 {
		t.Fatalf("应返回 1 条活动，got %d: %+v", len(items), out.Data)
	}
	first := items[0].(map[string]any)
	for k, want := range map[string]any{
		"entity_type": model.SyncTypeAPI,
		"entity_uid":  "handler-act-uid-1",
		"op":          model.SyncOpUpsert,
		"device":      "处理器甲",
		"actor_name":  "admin",
		"sync_op_id":  "handler-act-op-1",
		"result":      service.SyncStatusOK,
	} {
		if first[k] != want {
			t.Errorf("字段 %s = %v，应为 %v（完整: %+v）", k, first[k], want, first)
		}
	}
	if first["actor_id"] != float64(admin.ID) || first["project_id"] != float64(proj.ID) {
		t.Errorf("actor_id/project_id 异常: %+v", first)
	}

	// limit=1 透传并可截断。
	out = call(t, engine, http.MethodGet, path+"&limit=1", token, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("limit 查询失败: %+v", out)
	}
	if got, _ := out.Data.([]any); len(got) != 1 {
		t.Fatalf("limit=1 应返回 1 条，got %d", len(got))
	}

	// 非成员（bob）被拒 403。
	if _, err := svc.Register(ctx, dto.RegisterReq{Name: "bob", Pwd: "p123456", RePwd: "p123456"}); err != nil {
		t.Fatalf("Register bob: %v", err)
	}
	out = call(t, engine, http.MethodPost, "/api/user/login", "", dto.LoginReq{Name: "bob", Pwd: "p123456"})
	bobToken := out.Data.(map[string]any)["token"].(string)
	out = call(t, engine, http.MethodGet, path, bobToken, nil)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("非成员应返回 403，got %d (%s)", out.Code, out.Msg)
	}

	// 未登录 34。
	out = call(t, engine, http.MethodGet, path, "", nil)
	if out.Code != errcode.CodeUnauthorized {
		t.Fatalf("未登录应返回 34，got %d", out.Code)
	}
}
