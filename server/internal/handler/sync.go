package handler

import (
	"strconv"

	"apidoc/internal/pkg/errcode"
	"apidoc/internal/pkg/response"
	"apidoc/internal/service"

	"github.com/gin-gonic/gin"
)

// Meta 能力协商 GET /api/meta（免登录亦可，挂在受保护组内 + 公共组）。
func (h *Handler) Meta(c *gin.Context) {
	response.OK(c, h.svc.Meta(c.Request.Context()))
}

// SyncState GET /api/sync/state?project_id=
func (h *Handler) SyncState(c *gin.Context) {
	pid, _ := strconv.ParseUint(c.Query("project_id"), 10, 64)
	if pid == 0 {
		response.Fail(c, errcode.CodeParamError, "project_id 必填")
		return
	}
	p := principal(c)
	// Optional cursor hints: when the client sends them, the reply also carries
	// how many change rows are pending (accurate count, not cursor arithmetic).
	if c.Query("since") != "" || c.Query("global_since") != "" {
		since, _ := strconv.ParseInt(c.Query("since"), 10, 64)
		globalSince, _ := strconv.ParseInt(c.Query("global_since"), 10, 64)
		out, err := h.svc.SyncStateSince(c.Request.Context(), p.UserID, p.Type, pid, since, globalSince)
		if err != nil {
			fail(c, err)
			return
		}
		response.OK(c, out)
		return
	}
	out, err := h.svc.SyncState(c.Request.Context(), p.UserID, p.Type, pid)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// SyncChanges GET /api/sync/changes?project_id=&since=&limit=
func (h *Handler) SyncChanges(c *gin.Context) {
	pid, _ := strconv.ParseUint(c.Query("project_id"), 10, 64)
	if pid == 0 {
		response.Fail(c, errcode.CodeParamError, "project_id 必填")
		return
	}
	since, _ := strconv.ParseInt(c.Query("since"), 10, 64)
	limit, _ := strconv.Atoi(c.Query("limit"))
	p := principal(c)
	out, err := h.svc.SyncChanges(c.Request.Context(), p.UserID, p.Type, pid, since, limit)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// SyncSnapshot GET /api/sync/snapshot?project_id=&offset=&limit=
func (h *Handler) SyncSnapshot(c *gin.Context) {
	pid, _ := strconv.ParseUint(c.Query("project_id"), 10, 64)
	if pid == 0 {
		response.Fail(c, errcode.CodeParamError, "project_id 必填")
		return
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	p := principal(c)
	out, err := h.svc.SyncSnapshot(c.Request.Context(), p.UserID, p.Type, pid, offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// SyncActivity GET /api/v1/sync/activity?project_id=&limit=
// 返回项目最近的同步/变更活动（change_log 视角，含操作者用户名、设备、条目与结果）。
func (h *Handler) SyncActivity(c *gin.Context) {
	pid, _ := strconv.ParseUint(c.Query("project_id"), 10, 64)
	if pid == 0 {
		response.Fail(c, errcode.CodeParamError, "project_id 必填")
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	p := principal(c)
	out, err := h.svc.SyncActivity(c.Request.Context(), p.UserID, p.Type, pid, limit)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}

// SyncPush POST /api/sync/push
func (h *Handler) SyncPush(c *gin.Context) {
	var req service.SyncPushReq
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	out, err := h.svc.SyncPush(c.Request.Context(), p.UserID, p.Type, &req)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, out)
}
