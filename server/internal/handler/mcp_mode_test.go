package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"apidoc/internal/config"
	"apidoc/internal/dto"
	"apidoc/internal/middleware"
	"apidoc/internal/model"
	"apidoc/internal/pkg/page"
	"apidoc/internal/service"

	"github.com/gin-gonic/gin"
)

// TestMCPProjectReadOnlyRejectsWrites 端到端：项目设为 MCP 只读后写工具被 READ_ONLY 拒绝，
// 调用记录落库；只读工具正常；关闭只读后写恢复。
func TestMCPProjectReadOnlyRejectsWrites(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	proj, err := svc.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "mcp-ro-proj"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	tok, err := svc.EnsureDefaultMCPToken(ctx, admin.ID)
	if err != nil || tok.Token == "" {
		t.Fatalf("EnsureDefaultMCPToken: %+v %v", tok, err)
	}

	if _, err := svc.SetProjectMCPMode(ctx, admin.ID, admin.Type, proj.ID, model.ProjectMCPReadOnly); err != nil {
		t.Fatalf("SetProjectMCPMode: %v", err)
	}
	_, out := postMCP(t, engine, tok.Token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "create_api", "arguments": map[string]any{"project_id": proj.ID, "api_name": "x"}},
	}, "")
	res, _ := out["result"].(map[string]any)
	if isErr, _ := res["isError"].(bool); !isErr {
		t.Fatalf("只读项目写应失败: %v", out)
	}
	sc, _ := res["structuredContent"].(map[string]any)
	if sc["code"] != "READ_ONLY" {
		t.Fatalf("错误码应为 READ_ONLY，got %v", sc)
	}

	_, out = postMCP(t, engine, tok.Token, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "list_projects", "arguments": map[string]any{}},
	}, "")
	res, _ = out["result"].(map[string]any)
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("只读工具应成功: %v", out)
	}

	logs, err := svc.ListMCPCallLogs(ctx, admin.ID, tok.Info.ID, "", "", -1, page.Query{PageNum: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListMCPCallLogs: %v", err)
	}
	if logs.Total != 2 {
		t.Fatalf("调用记录应 2 条，got %d (%+v)", logs.Total, logs.Items)
	}
	byTool := map[string]model.MCPCallLog{}
	for _, lg := range logs.Items {
		byTool[lg.ToolName] = lg
	}
	if lg, ok := byTool["create_api"]; !ok || lg.OK != model.MCPCallFailed || lg.GroupName != "write" {
		t.Fatalf("create_api 记录不对: %+v", byTool)
	}

	if _, err := svc.SetProjectMCPMode(ctx, admin.ID, admin.Type, proj.ID, model.ProjectMCPReadWrite); err != nil {
		t.Fatalf("恢复读写: %v", err)
	}
	_, out = postMCP(t, engine, tok.Token, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "create_api", "arguments": map[string]any{"project_id": proj.ID, "api_name": "ok"}},
	}, "")
	res, _ = out["result"].(map[string]any)
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("关闭只读后写应成功: %v", out)
	}
}

// newMCPUserEngine 起带 /api/user 路由的引擎：登录、默认令牌、项目权限、调用记录查询。
func newMCPUserEngine(t *testing.T) (*gin.Engine, *service.Service) {
	t.Helper()
	engine, svc := newMCPEngine(t)
	h := New(&config.Config{}, svc)
	auth := engine.Group("/api", middleware.AuthOrPAT("mcp-handler-secret", h.VerifyPAT))
	auth.GET("/user/token", h.ListTokens)
	auth.POST("/user/token/mcp/ensure", h.EnsureMCPToken)
	auth.GET("/user/mcp/logs", h.ListMCPCallLogs)
	auth.GET("/user/mcp/projects", h.ListOwnedProjects)
	auth.PUT("/user/mcp/project", h.SetProjectMCPMode)
	return engine, svc
}

// TestMCPTokenAndProjectEndpoints 默认 MCP 令牌确保、项目级读写权限设置与调用记录查询接口。
func TestMCPTokenAndProjectEndpoints(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPUserEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	proj, err := svc.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "mcp-endpoint-proj"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	reqBody, _ := json.Marshal(map[string]any{"name": "admin", "pwd": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/user/login", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	var loginOut struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &loginOut); err != nil || loginOut.Data.Token == "" {
		t.Fatalf("login 失败: %s", w.Body.String())
	}
	jwt := loginOut.Data.Token

	callAPI := func(method, path string, body any) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		r := httptest.NewRequest(method, path, &buf)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+jwt)
		ww := httptest.NewRecorder()
		engine.ServeHTTP(ww, r)
		var out map[string]any
		_ = json.Unmarshal(ww.Body.Bytes(), &out)
		return out
	}

	ensure := callAPI(http.MethodPost, "/api/user/token/mcp/ensure", nil)
	data, _ := ensure["data"].(map[string]any)
	if ensure["code"] != float64(200) || data == nil || data["token"] == "" {
		t.Fatalf("首次 ensure 应返回明文: %v", ensure)
	}
	rawToken, _ := data["token"].(string)

	owned := callAPI(http.MethodGet, "/api/user/mcp/projects", nil)
	if owned["code"] != float64(200) {
		t.Fatalf("项目列表失败: %v", owned)
	}
	put := callAPI(http.MethodPut, "/api/user/mcp/project", map[string]any{"project_id": proj.ID, "mcp_mode": 1})
	if put["code"] != float64(200) {
		t.Fatalf("设置项目 MCP 只读失败: %v", put)
	}
	pdata, _ := put["data"].(map[string]any)
	if pdata == nil || pdata["mcp_mode"] != float64(1) {
		t.Fatalf("项目 mcp_mode 应为 1: %v", put)
	}

	_, out := postMCP(t, engine, rawToken, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "create_project", "arguments": map[string]any{"title": "x"}},
	}, "")
	if res, _ := out["result"].(map[string]any); res != nil && res["isError"] == true {
		t.Fatalf("create_project 不受项目只读限制，应成功: %v", out)
	}
	_, out = postMCP(t, engine, rawToken, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "create_api", "arguments": map[string]any{"project_id": proj.ID, "api_name": "x"}},
	}, "")
	if res, _ := out["result"].(map[string]any); res == nil || res["isError"] != true {
		t.Fatalf("只读项目写应失败: %v", out)
	}

	logsOut := callAPI(http.MethodGet, "/api/user/mcp/logs?page_num=1&page_size=10", nil)
	if logsOut["code"] != float64(200) {
		t.Fatalf("查询调用记录失败: %v", logsOut)
	}
	ldata, _ := logsOut["data"].(map[string]any)
	if ldata == nil || ldata["total"].(float64) < 2 {
		t.Fatalf("应有调用记录: %v", logsOut)
	}
}
