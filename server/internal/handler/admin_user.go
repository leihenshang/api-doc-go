// 根管理员用户管理与集合权限管理接口（仅超级管理员可调用）。
package handler

import (
	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/response"

	"github.com/gin-gonic/gin"
)

// principalUser 把中间件里的主体转成 model.UserInfo（携带 ID 与角色，供 service 校验）。
func principalUser(c *gin.Context) model.UserInfo {
	p := principal(c)
	return model.UserInfo{BaseModel: model.BaseModel{ID: p.UserID}, Type: p.Type}
}

// AdminCreateUser 处理 POST /api/user/admin/create。
func (h *Handler) AdminCreateUser(c *gin.Context) {
	var req dto.AdminUserCreateReq
	if !bindJSON(c, &req) {
		return
	}
	u, err := h.svc.AdminCreateUser(c.Request.Context(), principalUser(c), req)
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, u)
}

// AdminResetUserPwd 处理 POST /api/user/admin/reset-pwd。
func (h *Handler) AdminResetUserPwd(c *gin.Context) {
	var req dto.AdminUserResetPwdReq
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.AdminResetUserPwd(c.Request.Context(), principalUser(c), req); err != nil {
		fail(c, err)
		return
	}
	response.OK(c, nil)
}

// AdminDeleteUser 处理 DELETE /api/user/admin?id=。
func (h *Handler) AdminDeleteUser(c *gin.Context) {
	if err := h.svc.AdminDeleteUser(c.Request.Context(), principalUser(c), idParam(c)); err != nil {
		fail(c, err)
		return
	}
	response.OK(c, nil)
}

// AdminPermissionOverview 处理 GET /api/user/admin/permissions（用户 × 项目权限矩阵）。
func (h *Handler) AdminPermissionOverview(c *gin.Context) {
	res, err := h.svc.PermissionOverview(c.Request.Context(), principalUser(c))
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, res)
}

// AdminUserProjectPerms 处理 GET /api/user/admin/perms?user_id=。
func (h *Handler) AdminUserProjectPerms(c *gin.Context) {
	res, err := h.svc.ListUserProjectPerms(c.Request.Context(), principalUser(c), idParam(c))
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, res)
}

// AdminSetUserProjectPerm 处理 POST /api/user/admin/perm（用户某项目权限位）。
func (h *Handler) AdminSetUserProjectPerm(c *gin.Context) {
	var req dto.AdminUserProjectPermReq
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.SetUserProjectPerm(c.Request.Context(), principalUser(c), req); err != nil {
		fail(c, err)
		return
	}
	response.OK(c, nil)
}
