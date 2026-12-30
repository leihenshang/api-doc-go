package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"apidoc/internal/config"
	"apidoc/internal/database"
	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/repository"
	"apidoc/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// mcp_token_edge_test.go：MCP 端点的令牌边界与 HTTP 协议边界。
// 覆盖：过期/错误/非 Bearer/查询参数令牌、禁用用户、作用域组合、
// 方法限制、Origin 白名单、请求体过大、异步通知/空 id、未知工具、错误 JSON。

// mcpCall 发原始 HTTP 请求（可自定义头/方法），返回状态码与响应体。
func mcpCall(t *testing.T, engine http.Handler, method, token, origin, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, "/mcp", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

// newMCPEngineDB 与 newMCPEngine 相同，但额外返回 db 句柄（供测试直接改令牌过期时间等边界数据）。
func newMCPEngineDB(t *testing.T) (*gin.Engine, *service.Service, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := filepath.Join(t.TempDir(), "mcp_edge.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	cfg := &config.Config{}
	cfg.JWT.Secret = "mcp-handler-secret"
	cfg.JWT.ExpireHours = 1
	svc := service.New(repository.New(db, cfg), cfg)
	h := New(cfg, svc)
	engine := gin.New()
	// 用 Any 挂载，便于测试 Server 自身对非 POST 方法的 405 处理（真实路由只挂 POST）。
	engine.Any("/mcp", h.MCP)
	return engine, svc, db
}

// TestMCPTokenEdgeCases 令牌边界：过期、错误、非 Bearer（query 参数）、禁用用户、空作用域组合。
func TestMCPTokenEdgeCases(t *testing.T) {
	t.Parallel()
	engine, svc, db := newMCPEngineDB(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`

	// 1) 有效 mcp 令牌作为基线
	good, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "good", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if code, _ := mcpCall(t, engine, http.MethodPost, good.Token, "", initReq); code != http.StatusOK {
		t.Fatalf("有效 mcp 令牌应 200，got %d", code)
	}

	// 2) 错误格式令牌（非 pat_ 前缀也直接拒绝）
	for _, raw := range []string{"garbage", "pat_", "Bearer x", "pat_not_exists"} {
		if code, _ := mcpCall(t, engine, http.MethodPost, raw, "", initReq); code != http.StatusUnauthorized {
			t.Fatalf("错误令牌 %q 应 401，got %d", raw, code)
		}
	}

	// 3) 过期令牌：直接改库里的 expire_at 为过去时间
	expired, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "expired", Scopes: service.TokenScopeMCP, Days: 1})
	if err != nil {
		t.Fatalf("CreateToken expired: %v", err)
	}
	if err := db.Model(&model.UserToken{}).Where("id = ?", expired.Info.ID).
		Update("expire_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatalf("设置过期时间: %v", err)
	}
	if code, _ := mcpCall(t, engine, http.MethodPost, expired.Token, "", initReq); code != http.StatusUnauthorized {
		t.Fatalf("过期令牌应 401，got %d", code)
	}

	// 4) 查询参数里的令牌不被接受（MCP 只认 Authorization 头）
	req := httptest.NewRequest(http.MethodPost, "/mcp?token="+good.Token, bytes.NewBufferString(initReq))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("查询参数令牌应 401（MCP 只认 Authorization 头），got %d", w.Code)
	}

	// 5) 禁用用户：其 mcp 令牌立即失效
	user, err := svc.Register(ctx, dto.RegisterReq{Name: "mcp-disabled-user", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	userTok, err := svc.CreateToken(ctx, user.ID, &service.CreateTokenReq{Name: "u-mcp", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken user: %v", err)
	}
	if code, _ := mcpCall(t, engine, http.MethodPost, userTok.Token, "", initReq); code != http.StatusOK {
		t.Fatalf("禁用前用户令牌应 200，got %d", code)
	}
	if _, err := svc.UpdateUser(ctx, *admin, user.ID, dto.UserUpdateReq{State: model.UserStateDisabled}); err != nil {
		t.Fatalf("禁用用户: %v", err)
	}
	if code, _ := mcpCall(t, engine, http.MethodPost, userTok.Token, "", initReq); code != http.StatusUnauthorized {
		t.Fatalf("禁用用户的 MCP 令牌应 401，got %d", code)
	}

	// 6) 作用域组合：sync,mcp 可用 MCP
	combo, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "combo", Scopes: "sync,mcp"})
	if err != nil {
		t.Fatalf("CreateToken combo: %v", err)
	}
	if code, _ := mcpCall(t, engine, http.MethodPost, combo.Token, "", initReq); code != http.StatusOK {
		t.Fatalf("sync,mcp 组合应可调用 MCP，got %d", code)
	}
}

// TestMCPHTTPProtocolEdges HTTP 协议边界：方法限制、空体、非法 JSON、批次、未知工具、大请求体。
func TestMCPHTTPProtocolEdges(t *testing.T) {
	t.Parallel()
	engine, svc, _ := newMCPEngineDB(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	tok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "edge", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	// GET /mcp → 405（先过鉴权）
	if code, _ := mcpCall(t, engine, http.MethodGet, tok.Token, "", ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp 应 405，got %d", code)
	}
	// 非法 JSON → -32700（HTTP 200，JSON-RPC error）
	code, body := mcpCall(t, engine, http.MethodPost, tok.Token, "", "{not json")
	if code != http.StatusOK {
		t.Fatalf("非法 JSON 应 HTTP 200，got %d", code)
	}
	var out map[string]any
	_ = json.Unmarshal(body, &out)
	if e, _ := out["error"].(map[string]any); e == nil || e["code"] != float64(-32700) {
		t.Fatalf("非法 JSON 应返回 -32700: %s", body)
	}
	// 批次数组 → -32600
	code, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
	_ = json.Unmarshal(body, &out)
	if e, _ := out["error"].(map[string]any); e == nil || e["code"] != float64(-32600) {
		t.Fatalf("批次应返回 -32600: %s", body)
	}
	// 缺 jsonrpc 字段 → -32600
	code, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", `{"id":1,"method":"ping"}`)
	_ = json.Unmarshal(body, &out)
	if e, _ := out["error"].(map[string]any); e == nil || e["code"] != float64(-32600) {
		t.Fatalf("缺 jsonrpc 应返回 -32600: %s", body)
	}
	// 未知工具 → -32602 JSON-RPC error（不是 isError 结果）
	code, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"unknown_tool","arguments":{}}}`)
	_ = json.Unmarshal(body, &out)
	if e, _ := out["error"].(map[string]any); e == nil || e["code"] != float64(-32602) {
		t.Fatalf("未知工具应返回 -32602: %s", body)
	}
	// 通知（无 id）→ 202 空体
	code, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted || len(bytes.TrimSpace(body)) != 0 {
		t.Fatalf("通知应 202 空体，got %d %q", code, string(body))
	}
	// 超大请求体（>4MB）→ JSON-RPC error（仍 HTTP 200）
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + string(bytes.Repeat([]byte("a"), 4<<20+1024)) + `"}}`
	code, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", big)
	_ = json.Unmarshal(body, &out)
	if e, _ := out["error"].(map[string]any); e == nil || e["code"] != float64(-32700) {
		t.Fatalf("超大请求体应返回 -32700: %s", string(body[:min(len(body), 200)]))
	}
	// 空工具参数：tools/call 带 null arguments 不应崩溃
	code, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":null}}`)
	if code != http.StatusOK {
		t.Fatalf("null arguments 应 200，got %d", code)
	}
}

// TestMCPToolErrorShape 错误结果形状：isError=true + structuredContent.code/message，文本与结构一致。
func TestMCPToolErrorShape(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	tok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "shape", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	// 缺少必填参数 → MISSING_ARG
	_, body := mcpCall(t, engine, http.MethodPost, tok.Token, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_api","arguments":{}}}`)
	var out map[string]any
	_ = json.Unmarshal(body, &out)
	res, _ := out["result"].(map[string]any)
	if res == nil || res["isError"] != true {
		t.Fatalf("缺参应 isError=true: %s", body)
	}
	sc, _ := res["structuredContent"].(map[string]any)
	if sc == nil || sc["code"] != "MISSING_ARG" || sc["message"] == "" {
		t.Fatalf("缺参应 MISSING_ARG: %s", body)
	}
	// 不存在的资源 → NOT_FOUND
	_, body = mcpCall(t, engine, http.MethodPost, tok.Token, "", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_api","arguments":{"api_id":999999}}}`)
	_ = json.Unmarshal(body, &out)
	res, _ = out["result"].(map[string]any)
	sc, _ = res["structuredContent"].(map[string]any)
	if sc == nil || sc["code"] != "NOT_FOUND" {
		t.Fatalf("不存在资源应 NOT_FOUND: %s", body)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
