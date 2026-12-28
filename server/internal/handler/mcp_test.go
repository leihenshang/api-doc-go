package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"apidoc/internal/config"
	"apidoc/internal/database"
	"apidoc/internal/dto"
	"apidoc/internal/middleware"
	"apidoc/internal/model"
	"apidoc/internal/repository"
	"apidoc/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newMCPEngine 起真实 handler + service + SQLite，只挂 /mcp 路由与登录路由（供创建令牌）。
func newMCPEngine(t *testing.T) (*gin.Engine, *service.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := filepath.Join(t.TempDir(), "mcp_handler.db")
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
	engine.POST("/api/user/login", h.Login)
	engine.POST("/mcp", h.MCP)
	return engine, svc
}

// postMCP 发一次 MCP 请求，返回 HTTP 状态码与解析后的 body。
func postMCP(t *testing.T, engine *gin.Engine, token string, body any, origin string) (int, map[string]any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// TestMCPRequiresMCPScopeToken /mcp 只接受带 mcp 作用域的 PAT：无令牌、sync 令牌、JWT 均拒绝；
// 带 mcp 作用域的令牌可正常 initialize。
func TestMCPRequiresMCPScopeToken(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	initReq := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2024-11-05"},
	}

	// 无令牌 → 401
	if code, _ := postMCP(t, engine, "", initReq, ""); code != http.StatusUnauthorized {
		t.Fatalf("无令牌应 401，got %d", code)
	}

	// 登录拿 JWT：JWT 不能调用 MCP（MCP 只认 PAT，避免浏览器登录态被外借）
	login := call(t, engine, http.MethodPost, "/api/user/login", "", map[string]any{"name": "admin", "pwd": "admin123"})
	if login.Code != 200 {
		t.Fatalf("login 失败: %+v", login)
	}
	data, _ := login.Data.(map[string]any)
	jwtTok, _ := data["token"].(string)
	if code, _ := postMCP(t, engine, jwtTok, initReq, ""); code != http.StatusUnauthorized {
		t.Fatalf("JWT 应被 MCP 拒绝，got %d", code)
	}

	// sync 作用域的 PAT：不能调用 MCP
	syncTok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "sync-only", Scopes: service.TokenScopeSync})
	if err != nil {
		t.Fatalf("CreateToken sync: %v", err)
	}
	if code, _ := postMCP(t, engine, syncTok.Token, initReq, ""); code != http.StatusUnauthorized {
		t.Fatalf("sync 令牌应被 MCP 拒绝，got %d", code)
	}

	// mcp 作用域的 PAT：可以 initialize
	mcpTok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "mcp-client", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken mcp: %v", err)
	}
	code, out := postMCP(t, engine, mcpTok.Token, initReq, "")
	if code != http.StatusOK {
		t.Fatalf("mcp 令牌应通过，got %d body=%v", code, out)
	}
	if out["result"] == nil {
		t.Fatalf("initialize 应返回 result: %v", out)
	}

	// all 作用域也包含 mcp
	allTok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "all", Scopes: service.TokenScopeAll})
	if err != nil {
		t.Fatalf("CreateToken all: %v", err)
	}
	if code, _ := postMCP(t, engine, allTok.Token, initReq, ""); code != http.StatusOK {
		t.Fatalf("all 作用域令牌应通过 MCP，got %d", code)
	}
}

// TestMCPRevokedTokenRejected 已吊销/禁用用户的 mcp 令牌失效。
func TestMCPRevokedTokenRejected(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	tok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "mcp", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	initReq := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}}
	if code, _ := postMCP(t, engine, tok.Token, initReq, ""); code != http.StatusOK {
		t.Fatalf("有效令牌应通过，got %d", code)
	}
	if err := svc.DeleteToken(ctx, admin.ID, tok.Info.ID); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if code, _ := postMCP(t, engine, tok.Token, initReq, ""); code != http.StatusUnauthorized {
		t.Fatalf("吊销后的令牌应 401，got %d", code)
	}
}

// TestMCPOriginRejected 带 Origin 的浏览器请求默认被拒（防跨站盗用令牌）。
func TestMCPOriginRejected(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	tok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "mcp", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	initReq := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}}
	if code, _ := postMCP(t, engine, tok.Token, initReq, "https://evil.example"); code != http.StatusForbidden {
		t.Fatalf("未在白名单的 Origin 应 403，got %d", code)
	}
	if code, _ := postMCP(t, engine, tok.Token, initReq, ""); code != http.StatusOK {
		t.Fatalf("无 Origin 的非浏览器客户端应通过，got %d", code)
	}
}

// 保证 middleware 包被引用（签订与 API 侧一致的鉴权约定）。
var _ = middleware.CtxPrincipal

// TestMCPWriteIsolationOverHTTP 端到端：只读成员通过 /mcp 写被拒，成员读成功，非成员被拒。
func TestMCPWriteIsolationOverHTTP(t *testing.T) {
	t.Parallel()
	engine, svc := newMCPEngine(t)
	ctx := context.Background()
	admin, err := svc.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	proj, err := svc.CreateProject(ctx, admin.ID, dto.ProjectCreateReq{Title: "mcp-proj"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	// 只读成员
	reader, err := svc.Register(ctx, dto.RegisterReq{Name: "mcp-reader", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := svc.AddMember(ctx, admin.ID, admin.Type, dto.MemberAddReq{
		ProjectID: proj.ID, UserID: reader.ID, Permission: model.PermReadonly,
	}); err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	// 非成员
	outsider, err := svc.Register(ctx, dto.RegisterReq{Name: "mcp-outsider", Pwd: "p123456", RePwd: "p123456"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	readerTok, err := svc.CreateToken(ctx, reader.ID, &service.CreateTokenReq{Name: "mcp", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken reader: %v", err)
	}
	outsiderTok, err := svc.CreateToken(ctx, outsider.ID, &service.CreateTokenReq{Name: "mcp", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken outsider: %v", err)
	}
	adminTok, err := svc.CreateToken(ctx, admin.ID, &service.CreateTokenReq{Name: "mcp", Scopes: service.TokenScopeMCP})
	if err != nil {
		t.Fatalf("CreateToken admin: %v", err)
	}

	callTool := func(tok, name string, args map[string]any) (bool, map[string]any) {
		_, out := postMCP(t, engine, tok, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		}, "")
		res, _ := out["result"].(map[string]any)
		isErr, _ := res["isError"].(bool)
		sc, _ := res["structuredContent"].(map[string]any)
		return isErr, sc
	}

	// 管理员创建接口
	isErr, sc := callTool(adminTok.Token, "create_api", map[string]any{"project_id": proj.ID, "api_name": "admin-api"})
	if isErr {
		t.Fatalf("管理员建接口应成功: %v", sc)
	}

	// 只读成员读成功、写被拒
	if isErr, _ := callTool(readerTok.Token, "check_project_access", map[string]any{"project_id": proj.ID}); isErr {
		t.Fatal("只读成员查权限应成功")
	}
	if isErr, sc := callTool(readerTok.Token, "create_api", map[string]any{"project_id": proj.ID, "api_name": "x"}); !isErr || sc["code"] != "FORBIDDEN" {
		t.Fatalf("只读成员写应 FORBIDDEN，got isErr=%v sc=%v", isErr, sc)
	}

	// 非成员读被拒
	if isErr, sc := callTool(outsiderTok.Token, "list_apis", map[string]any{"project_id": proj.ID}); !isErr || sc["code"] != "FORBIDDEN" {
		t.Fatalf("非成员读应 FORBIDDEN，got isErr=%v sc=%v", isErr, sc)
	}
}
