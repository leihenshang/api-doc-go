// HTTP 集成测试：根管理员用户管理与集合权限接口（路由 + 鉴权 + 统一响应）。
package handler

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/middleware"
	"apidoc/internal/pkg/errcode"

	"github.com/gin-gonic/gin"
)

// registerBob 注册一个普通用户（bob）供权限断言使用。
func registerBob() dto.RegisterReq {
	return dto.RegisterReq{Name: "bob", Pwd: "p123456", RePwd: "p123456", Email: "bob@example.com"}
}

// itoa 把 uint64 转成十进制字符串。
func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func TestAdminUserAndPermissionRoutes(t *testing.T) {
	t.Parallel()
	h, _, svc := newTestHandler(t)
	engine := gin.New()
	engine.POST("/api/user/login", h.Login)
	auth := engine.Group("/api", middleware.AuthOrPAT(h.cfg.JWT.Secret, h.VerifyPAT))
	auth.GET("/user/admin/permissions", h.AdminPermissionOverview)
	auth.POST("/user/admin/create", h.AdminCreateUser)
	auth.POST("/user/admin/reset-pwd", h.AdminResetUserPwd)
	auth.DELETE("/user/admin", h.AdminDeleteUser)
	auth.GET("/user/admin/perms", h.AdminUserProjectPerms)
	auth.POST("/user/admin/perm", h.AdminSetUserProjectPerm)
	auth.POST("/project", h.CreateProject)
	ctx := context.Background()
	if _, err := svc.InitAdmin(ctx, "root", "root123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	if _, err := svc.Register(ctx, registerBob()); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// 超管登录。
	out := call(t, engine, http.MethodPost, "/api/user/login", "", map[string]any{"name": "root", "pwd": "root123"})
	rootToken := out.Data.(map[string]any)["token"].(string)

	// 普通用户登录（用于权限拒绝断言）。
	out = call(t, engine, http.MethodPost, "/api/user/login", "", map[string]any{"name": "bob", "pwd": "p123456"})
	bobToken := out.Data.(map[string]any)["token"].(string)

	// 普通用户调用管理员接口 → 403。
	out = call(t, engine, http.MethodGet, "/api/user/admin/permissions", bobToken, nil)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("普通用户看权限矩阵应 403，got %d (%s)", out.Code, out.Msg)
	}

	// 超管看权限矩阵成功。
	out = call(t, engine, http.MethodGet, "/api/user/admin/permissions", rootToken, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("超管看权限矩阵应成功: %+v", out)
	}
	m, _ := out.Data.(map[string]any)
	if users, _ := m["users"].([]any); len(users) != 1 {
		t.Fatalf("权限矩阵应只含 1 位普通用户（bob，不含超管 root）: %+v", m)
	}

	// 超管直接建用户。
	out = call(t, engine, http.MethodPost, "/api/user/admin/create", rootToken, map[string]any{
		"name": "carol", "pwd": "carol123", "nick_name": "Carol",
	})
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("超管建用户应成功: %+v", out)
	}
	carol := out.Data.(map[string]any)
	carolID := uint64(carol["id"].(float64))

	// 重置口令。
	out = call(t, engine, http.MethodPost, "/api/user/admin/reset-pwd", rootToken, map[string]any{
		"user_id": carolID, "pwd": "carol999",
	})
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("重置口令应成功: %+v", out)
	}

	// 建项目 → 授权给 carol。
	out = call(t, engine, http.MethodPost, "/api/project", rootToken, map[string]any{"title": "权限项目"})
	projID := uint64(out.Data.(map[string]any)["id"].(float64))

	out = call(t, engine, http.MethodPost, "/api/user/admin/perm", rootToken, map[string]any{
		"user_id": carolID, "project_id": projID, "permission": 15,
	})
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("根管理员授权应成功: %+v", out)
	}

	out = call(t, engine, http.MethodGet, "/api/user/admin/perms?id="+itoa(carolID), rootToken, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("查用户权限应成功: %+v", out)
	}
	if perms, _ := out.Data.([]any); len(perms) != 1 {
		t.Fatalf("carol 应有 1 条项目权限: %+v", out.Data)
	}

	// 删除用户。
	out = call(t, engine, http.MethodDelete, "/api/user/admin?id="+itoa(carolID), rootToken, nil)
	if out.Code != errcode.CodeSuccess {
		t.Fatalf("删除用户应成功: %+v", out)
	}
}
