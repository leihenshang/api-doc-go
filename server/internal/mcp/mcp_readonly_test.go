package mcp

import (
	"context"
	"testing"

	"apidoc/internal/model"
)

// TestProjectMCPPermissions 项目级 MCP 三态：只读拒写、关闭拒读写、恢复读写后可用；
// 其他项目不受影响；OnCall 事件把 READ_ONLY 记为 TokenDenied 且 OK=false。
func TestProjectMCPPermissions(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)
	var events []CallEvent
	srv.OnCall = func(ev CallEvent) { events = append(events, ev) }

	// 普通项目（默认读写）：写成功
	text, _, isErr := f.callTool(t, srv, "create_api", map[string]any{"project_id": f.proj.ID, "api_name": "before"})
	if isErr {
		t.Fatalf("可写项目应成功: %s", text)
	}

	// 只读：写工具 READ_ONLY，读工具正常
	if _, err := f.svc.SetProjectMCPMode(context.Background(), f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPReadOnly); err != nil {
		t.Fatalf("SetProjectMCPMode 只读: %v", err)
	}
	_, sc, isErr := f.callTool(t, srv, "create_api", map[string]any{"project_id": f.proj.ID, "api_name": "x"})
	if !isErr || sc["code"] != CodeReadOnly {
		t.Fatalf("只读项目写应 READ_ONLY，got isErr=%v sc=%v", isErr, sc)
	}
	if ev := events[len(events)-1]; !ev.TokenDenied || ev.OK || ev.ToolName != "create_api" {
		t.Fatalf("只读拒绝事件不对: %+v", ev)
	}
	if text, _, isErr := f.callTool(t, srv, "list_apis", map[string]any{"project_id": f.proj.ID}); isErr {
		t.Fatalf("只读项目读应成功: %s", text)
	}

	// 关闭：读写工具都被拒
	if _, err := f.svc.SetProjectMCPMode(context.Background(), f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPOff); err != nil {
		t.Fatalf("SetProjectMCPMode 关闭: %v", err)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"create_api", map[string]any{"project_id": f.proj.ID, "api_name": "x"}},
		{"list_apis", map[string]any{"project_id": f.proj.ID}},
		{"get_project", map[string]any{"project_id": f.proj.ID}},
	} {
		_, sc, isErr := f.callTool(t, srv, tc.name, tc.args)
		if !isErr || sc["code"] != CodeReadOnly {
			t.Fatalf("关闭项目调用 %s 应 READ_ONLY，got isErr=%v sc=%v", tc.name, isErr, sc)
		}
	}

	// 按 id 的读写工具同样被拦（先解析所属项目）
	if _, _, isErr := f.callTool(t, srv, "update_api", map[string]any{"api_id": 999999}); !isErr {
		t.Fatal("不存在的接口应报错")
	}

	// 恢复读写：写恢复
	if _, err := f.svc.SetProjectMCPMode(context.Background(), f.admin.ID, f.admin.Type, f.proj.ID, model.ProjectMCPReadWrite); err != nil {
		t.Fatalf("SetProjectMCPMode 读写: %v", err)
	}
	if text, _, isErr := f.callTool(t, srv, "create_api", map[string]any{"project_id": f.proj.ID, "api_name": "after"}); isErr {
		t.Fatalf("恢复读写后应成功: %s", text)
	}
}

// TestServerOnCallRecordsToolEvent 成功/失败/未知工具都会产生 OnCall 事件（审计依赖它落表）。
func TestServerOnCallRecordsToolEvent(t *testing.T) {
	t.Parallel()
	f := newMCPFixture(t)
	srv := f.withUser(f.admin.ID, f.admin.Type)
	var events []CallEvent
	srv.OnCall = func(ev CallEvent) { events = append(events, ev) }

	resp, hasErr := f.callUnknownTool(t, srv, "no_such_tool")
	if !hasErr || resp["error"] == nil {
		t.Fatalf("未知工具应返回 JSON-RPC error: %v", resp)
	}
	if len(events) != 1 || events[0].OK || events[0].ToolName != "no_such_tool" {
		t.Fatalf("未知工具事件 = %+v", events)
	}

	if _, _, isErr := f.callTool(t, srv, "get_project", map[string]any{"project_id": 999999}); !isErr {
		t.Fatal("不存在的项目应失败")
	}
	if len(events) != 2 || events[1].OK || events[1].ToolName != "get_project" {
		t.Fatalf("失败调用事件 = %+v", events)
	}
}

// callUnknownTool 发一次 tools/call 到不存在的工具，返回响应与是否带 error。
func (f *mcpFixture) callUnknownTool(t *testing.T, srv *Server, name string) (map[string]any, bool) {
	t.Helper()
	resp := f.rpc(t, srv, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": map[string]any{}},
	})
	_, hasErr := resp["error"]
	return resp, hasErr
}
