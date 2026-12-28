package handler

import (
	"context"
	"strconv"
	"strings"

	"apidoc/internal/pkg/errcode"
	"apidoc/internal/pkg/page"
	"apidoc/internal/pkg/response"
	"apidoc/internal/service"

	"github.com/gin-gonic/gin"
)

// CreateToken POST /api/user/token
func (h *Handler) CreateToken(c *gin.Context) {
	var req service.CreateTokenReq
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	out, err := h.svc.CreateToken(c.Request.Context(), p.UserID, &req)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// ListTokens GET /api/user/token
func (h *Handler) ListTokens(c *gin.Context) {
	p := principal(c)
	out, err := h.svc.ListTokens(c.Request.Context(), p.UserID)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// RevokeToken DELETE /api/user/token?id=（删除，不可恢复）
func (h *Handler) RevokeToken(c *gin.Context) {
	id := idParam(c)
	if id == 0 {
		response.Fail(c, errcode.CodeParamError, "id 必填")
		return
	}
	p := principal(c)
	if err := h.svc.DeleteToken(c.Request.Context(), p.UserID, id); err != nil {
		fail(c, err)
		return
	}
	response.OK(c, nil)
}

// RevealToken GET /api/user/token/reveal?id=（查看本人 PAT 明文，服务端解密）
func (h *Handler) RevealToken(c *gin.Context) {
	id := idParam(c)
	if id == 0 {
		response.Fail(c, errcode.CodeParamError, "id 必填")
		return
	}
	p := principal(c)
	raw, err := h.svc.RevealToken(c.Request.Context(), p.UserID, id)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, gin.H{"token": raw})
}

// EnsureMCPToken POST /api/user/token/mcp/ensure（确保并返回本人默认 MCP 令牌；无则自动创建）。
func (h *Handler) EnsureMCPToken(c *gin.Context) {
	p := principal(c)
	out, err := h.svc.EnsureDefaultMCPToken(c.Request.Context(), p.UserID)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// RegenerateMCPToken POST /api/user/token/mcp/regenerate（重新生成默认 MCP 令牌，旧令牌失效）。
func (h *Handler) RegenerateMCPToken(c *gin.Context) {
	p := principal(c)
	out, err := h.svc.RegenerateDefaultMCPToken(c.Request.Context(), p.UserID)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// ListOwnedProjects GET /api/user/mcp/projects（当前用户负责的项目及 MCP 只读开关）。
func (h *Handler) ListOwnedProjects(c *gin.Context) {
	p := principal(c)
	items, err := h.svc.ListOwnedProjects(c.Request.Context(), p.UserID, p.Type)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, items)
}

// SetProjectMCPMode PUT /api/user/mcp/project（按项目设置 MCP 访问权限，仅负责人/管理员）。
// 请求体：{"project_id":1,"mcp_mode":0|1|2}（0 读写 / 1 只读 / 2 关闭）。
func (h *Handler) SetProjectMCPMode(c *gin.Context) {
	var req struct {
		ProjectID uint64 `json:"project_id"`
		MCPMode   *int8  `json:"mcp_mode"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.ProjectID == 0 || req.MCPMode == nil {
		response.Fail(c, errcode.CodeParamError, "project_id 与 mcp_mode 必填")
		return
	}
	p := principal(c)
	out, err := h.svc.SetProjectMCPMode(c.Request.Context(), p.UserID, p.Type, req.ProjectID, *req.MCPMode)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// ListMCPCallLogs GET /api/user/mcp/logs（当前用户 MCP 调用记录，分页）。
// 参数：token_id / group / tool / ok（1 成功 0 失败，缺省不过滤）/ page_num / page_size。
func (h *Handler) ListMCPCallLogs(c *gin.Context) {
	var q page.Query
	_ = c.ShouldBindQuery(&q)
	tokenID := idQuery(c, "token_id")
	ok := int8(-1)
	if v, err := strconv.Atoi(c.Query("ok")); err == nil && (v == 0 || v == 1) {
		ok = int8(v)
	}
	p := principal(c)
	res, err := h.svc.ListMCPCallLogs(c.Request.Context(), p.UserID, tokenID,
		strings.TrimSpace(c.Query("group")), strings.TrimSpace(c.Query("tool")), ok, q)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, res)
}

// VerifyPAT 供鉴权中间件回调（S7）：返回用户 ID 与其真实类型，状态异常即拒绝。
func (h *Handler) VerifyPAT(raw string) (uint64, int8, error) {
	return h.svc.VerifyToken(context.Background(), raw)
}

// LoadPrincipal 供鉴权中间件回调（审核 H-1）：按 JWT 里的用户 ID 回源校验账号状态并取最新类型。
// 返回 ok=false 表示账号不存在或已禁用 → 中间件直接拒绝（存量令牌立即失效）。
func (h *Handler) LoadPrincipal(c *gin.Context, userID uint64) (int8, bool) {
	typ, err := h.svc.LoadPrincipal(c.Request.Context(), userID)
	if err != nil {
		return 0, false
	}
	return typ, true
}
