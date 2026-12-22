package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestHealthIncludesBackupStatus 校验健康检查带 backup 状态块（PostgreSQL 缺 pg_dump 时
// 可由此查询到 available=false + reason「备份未启用」），且不暴露密钥等敏感字段。
func TestHealthIncludesBackupStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	h.Health(c)

	var body struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Code != 200 || body.Data["status"] != "ok" {
		t.Fatalf("unexpected health body: %s", w.Body.String())
	}
	backup, ok := body.Data["backup"].(map[string]interface{})
	if !ok {
		t.Fatalf("health response missing backup block: %s", w.Body.String())
	}
	for _, key := range []string{"enabled", "driver", "available", "reason"} {
		if _, ok := backup[key]; !ok {
			t.Fatalf("backup block missing %q: %s", key, w.Body.String())
		}
	}
	if _, leaked := backup["last_error"]; leaked {
		t.Fatalf("backup block must not expose internals: %s", w.Body.String())
	}
}
