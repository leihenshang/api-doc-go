package handler

import (
	"net/http"
	"strings"

	"apidoc/internal/mcp"

	"github.com/gin-gonic/gin"
)

// MCP 处理 POST /mcp：MCP（Model Context Protocol）JSON-RPC 端点。
//
// 鉴权与 REST 不同：MCP 只接受带 mcp 作用域的个人访问令牌（PAT，Authorization: Bearer pat_...），
// 普通 sync 令牌或已吊销/过期的令牌一律 401。调用者身份来自令牌，工具参数无法指定身份；
// 每个工具都以该身份调用 service，由 service 的项目权限位做隔离（非成员、只读成员写均被拒）。
// 用户管理、权限管理、系统设置等平台管理功能不注册为工具。
// MCP 读写权限按项目配置（project.mcp_readonly，仅项目负责人/管理员可改）：只读项目的
// 写入类工具返回 READ_ONLY；每次工具调用写一条 mcp_call_log 调用记录供个人中心查询。
func (h *Handler) MCP(c *gin.Context) {
	raw := bearerToken(c.GetHeader("Authorization"))
	if raw == "" {
		writeMCPUnauthorized(c)
		return
	}
	info, err := h.svc.VerifyMCPTokenInfo(c.Request.Context(), raw)
	if err != nil {
		writeMCPUnauthorized(c)
		return
	}
	// 每次请求按调用者身份构造工具集（工具闭包绑定 uid/typ），协议层按请求处理。
	// 读写权限按项目（project.mcp_readonly）在写工具入口检查，不再挂在令牌上。
	srv := mcp.NewServer()
	srv.Origins = h.cfg.MCP.Origins
	srv.SetTools(mcp.NewToolset(h.svc, info.UserID, info.Type).Tools())
	srv.OnCall = func(ev mcp.CallEvent) {
		h.svc.RecordMCPCall(c.Request.Context(), info.UserID, info.TokenID,
			ev.ToolName, ev.Group, ev.OK && !ev.TokenDenied, ev.ReadOnly, ev.DurationMs)
	}
	srv.ServeHTTP(c.Writer, c.Request)
}

// writeMCPUnauthorized 返回 MCP 约定形态的 401（JSON-RPC error 不用于传输层鉴权失败）。
func writeMCPUnauthorized(c *gin.Context) {
	c.Header("WWW-Authenticate", `Bearer realm="api-doc-go-mcp"`)
	c.JSON(http.StatusUnauthorized, gin.H{
		"jsonrpc": "2.0",
		"id":      nil,
		"error":   gin.H{"code": -32001, "message": "unauthorized: 需要带 mcp 作用域的 PAT"},
	})
}

// bearerToken 从 Authorization 头提取 Bearer 令牌。
func bearerToken(h string) string {
	const prefix = "Bearer "
	if len(h) >= len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return ""
}
