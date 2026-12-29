// HTTP 集成测试：超管系统数据导出 / 导入（路由 + 鉴权 + 附件头 + 统一响应）。
package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"apidoc/internal/middleware"
	"apidoc/internal/pkg/errcode"

	"github.com/gin-gonic/gin"
)

// TestSystemDataRoutes 覆盖导出附件头、非超管 403、导入成功与错误路径。
func TestSystemDataRoutes(t *testing.T) {
	t.Parallel()
	h, baseEngine, svc := newTestHandler(t)
	// 单独装配带系统数据路由的引擎（复用 h 与 svc）。
	engine := gin.New()
	engine.POST("/api/user/login", h.Login)
	auth := engine.Group("/api", middleware.AuthOrPAT(h.cfg.JWT.Secret, h.VerifyPAT))
	auth.GET("/user/admin/system/export", h.ExportSystemData)
	auth.POST("/user/admin/system/import", h.ImportSystemData)
	_ = baseEngine

	ctx := context.Background()
	if _, err := svc.InitAdmin(ctx, "root", "root123"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	if _, err := svc.Register(ctx, registerBob()); err != nil {
		t.Fatalf("Register bob: %v", err)
	}

	out := call(t, engine, http.MethodPost, "/api/user/login", "", map[string]any{"name": "root", "pwd": "root123"})
	rootToken := out.Data.(map[string]any)["token"].(string)
	out = call(t, engine, http.MethodPost, "/api/user/login", "", map[string]any{"name": "bob", "pwd": "p123456"})
	bobToken := out.Data.(map[string]any)["token"].(string)

	// 普通用户导出 → 403（走统一响应）。
	out = call(t, engine, http.MethodGet, "/api/user/admin/system/export", bobToken, nil)
	if out.Code != errcode.CodeForbidden {
		t.Fatalf("普通用户导出应 403，got %d (%s)", out.Code, out.Msg)
	}

	// 超管导出：HTTP 200 + 附件头 + 合法 JSON。
	req := httptest.NewRequest(http.MethodGet, "/api/user/admin/system/export", nil)
	req.Header.Set("Authorization", "Bearer "+rootToken)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("超管导出 HTTP 应 200，got %d", w.Code)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "api-doc-go-system-") {
		t.Fatalf("导出应带附件头，got %q", cd)
	}
	if enc := w.Header().Get("X-Encrypted"); enc != "false" {
		t.Fatalf("明文导出 X-Encrypted 应为 false，got %q", enc)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/zip") {
		t.Fatalf("导出 Content-Type 应为 application/zip，got %q", ct)
	}
	// ZIP 容器应包含 manifest.json。
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatalf("导出响应应为合法 ZIP: %v", err)
	}
	var manifest []byte
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			rc, oerr := f.Open()
			if oerr != nil {
				t.Fatalf("open manifest: %v", oerr)
			}
			manifest, _ = io.ReadAll(rc)
			_ = rc.Close()
		}
	}
	if len(manifest) == 0 {
		t.Fatal("导出 ZIP 缺少 manifest.json")
	}
	var pkg map[string]any
	if err := json.Unmarshal(manifest, &pkg); err != nil {
		t.Fatalf("manifest 应为合法 JSON: %v", err)
	}
	if pkg["format"] != "api-doc-go/system-data" {
		t.Fatalf("导出 format 错误: %v", pkg["format"])
	}
	if _, ok := pkg["checksum"].(string); !ok {
		t.Fatal("导出缺 checksum")
	}
	exported := w.Body.Bytes()

	// 超管导入同一份数据（replace 模式）：应成功并返回统计。
	ireq := httptest.NewRequest(http.MethodPost, "/api/user/admin/system/import?mode=replace", bytes.NewReader(exported))
	ireq.Header.Set("Authorization", "Bearer "+rootToken)
	ireq.Header.Set("Content-Type", "application/json")
	iw := httptest.NewRecorder()
	engine.ServeHTTP(iw, ireq)
	if iw.Code != http.StatusOK {
		t.Fatalf("导入 HTTP 应 200，got %d", iw.Code)
	}
	var iout struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(iw.Body.Bytes(), &iout); err != nil {
		t.Fatalf("解析导入响应失败: %v", err)
	}
	if iout.Code != errcode.CodeSuccess {
		t.Fatalf("超管导入应成功，got code=%d body=%s", iout.Code, iw.Body.String())
	}
	if n, _ := iout.Data["imported_rows"].(float64); n <= 0 {
		t.Fatalf("导入结果应有行数，got %s", iw.Body.String())
	}

	// 非超管导入 → 403。
	body, _ := json.Marshal(map[string]any{"x": 1})
	ireq2 := httptest.NewRequest(http.MethodPost, "/api/user/admin/system/import", bytes.NewReader(body))
	ireq2.Header.Set("Authorization", "Bearer "+bobToken)
	ireq2.Header.Set("Content-Type", "application/json")
	iw2 := httptest.NewRecorder()
	engine.ServeHTTP(iw2, ireq2)
	var iout2 struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(iw2.Body.Bytes(), &iout2)
	if iout2.Code != errcode.CodeForbidden {
		t.Fatalf("普通用户导入应 403，got %d (%s)", iout2.Code, iw2.Body.String())
	}
}
