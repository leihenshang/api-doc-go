// 分享链接：为项目生成**免登录只读**访问入口（令牌随机、可设有效期、可随时失效）。
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
)

// ShareProject 分享页展示的项目信息（不含权限等内部字段）。
type ShareProject struct {
	ID          uint64 `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Version     string `json:"version"`
}

// ShareView 分享只读数据：项目 + 分组 + 接口 + 文档。
type ShareView struct {
	Project     ShareProject  `json:"project"`
	Groups      []model.Group `json:"groups"`
	Apis        []model.Api   `json:"apis"`
	Docs        []model.Doc   `json:"docs"`
	Remark      string        `json:"remark"`
	ExpireTime  *time.Time    `json:"expire_time"`
	AllowExport int8          `json:"allow_export"`
}

// CreateShareLink 生成分享令牌；expire_days > 0 时按天数设置有效期（0 = 永久）。
func (s *Service) CreateShareLink(ctx context.Context, userID uint64, typ int8, req dto.ShareLinkReq) (*model.ShareLink, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, req.ProjectID, model.PermUpdate); err != nil {
		return nil, err
	}
	token, err := shareToken()
	if err != nil {
		return nil, err
	}
	link := &model.ShareLink{
		ProjectID:   req.ProjectID,
		UserID:      userID,
		Token:       token,
		Remark:      strings.TrimSpace(req.Remark),
		AllowExport: normalizeAllowExport(req.AllowExport),
	}
	if req.ExpireDays > 0 {
		expire := time.Now().AddDate(0, 0, req.ExpireDays)
		link.ExpireTime = &expire
	}
	if err := s.repo.CreateShareLink(ctx, link); err != nil {
		return nil, err
	}
	s.recordOp(ctx, link.ProjectID, userID, link.ID, model.LogObjectProject, "share", "分享链接:"+link.Remark)
	return link, nil
}

// ListShareLinks 项目下的分享链接（P0-2：需项目读权限）。
//
// 默认回掩码：列表场景不需要原文，回原文等于把「可访问该项目的凭据」交给任何能读到接口的人。
// reveal=true 时才回原文 —— 供「复制分享链接」使用（否则复制到的是星号，链接根本无法分发）。
// reveal 需项目 update 权限（与创建/失效分享链接同口径，canRevealValues 语义）：
// 只读成员可看列表与备注，但不能拿到可访问项目的凭据原文。
// 走同一条接口而不是新开一个，是为了避免 /share/:token 公共路由与静态段冲突。
func (s *Service) ListShareLinks(ctx context.Context, userID uint64, typ int8, projectID uint64, reveal bool) ([]model.ShareLink, error) {
	if projectID == 0 {
		return nil, newBiz(errcode.CodeParamError, "缺少 project_id")
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return nil, err
	}
	if reveal && !s.canRevealValues(ctx, userID, typ, projectID) {
		return nil, newBiz(errcode.CodeForbidden, "无权查看分享链接明文")
	}
	links, err := s.repo.ListShareLinks(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if !reveal {
		for i := range links {
			links[i].Token = maskToken(links[i].Token)
		}
	}
	return links, nil
}

// maskToken 令牌脱敏：保留前 6 位便于识别，其余以 * 代替。
func maskToken(tok string) string {
	if len(tok) <= 6 {
		return "******"
	}
	return tok[:6] + strings.Repeat("*", len(tok)-6)
}

// DeleteShareLink 失效一个分享链接（软删除）。
func (s *Service) DeleteShareLink(ctx context.Context, userID uint64, typ int8, id uint64) error {
	link, err := s.repo.ShareLinkByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, link.ProjectID, model.PermUpdate); err != nil {
		return err
	}
	if err := s.repo.DeleteShareLink(ctx, id); err != nil {
		return err
	}
	s.recordOp(ctx, link.ProjectID, userID, link.ID, model.LogObjectProject, "share-delete", "分享链接:"+link.Remark)
	return nil
}

// UpdateShareLink 更新分享链接的导出开关（列表内联开关直接切换）。
// 需项目 update 权限；allow_export 仅认 0/1（其余归一为 0）。
func (s *Service) UpdateShareLink(ctx context.Context, userID uint64, typ int8, req dto.ShareLinkUpdateReq) (*model.ShareLink, error) {
	link, err := s.repo.ShareLinkByID(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, link.ProjectID, model.PermUpdate); err != nil {
		return nil, err
	}
	link.AllowExport = normalizeAllowExport(req.AllowExport)
	if err := s.repo.UpdateShareLink(ctx, link); err != nil {
		return nil, err
	}
	action := "share-export-off"
	desc := "禁止导出"
	if link.AllowExport == 1 {
		action, desc = "share-export-on", "允许导出"
	}
	s.recordOp(ctx, link.ProjectID, userID, link.ID, model.LogObjectProject, action, "分享链接:"+link.Remark+" "+desc)
	return link, nil
}

// SharePayload 公开只读数据（免登录）：校验令牌与有效期后返回项目/分组/接口/文档。
func (s *Service) SharePayload(ctx context.Context, token string) (*ShareView, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, newBiz(errcode.CodeParamError, "缺少分享令牌")
	}
	link, err := s.repo.ShareLinkByToken(ctx, token)
	if err != nil {
		return nil, newBiz(errcode.CodeFailed, "分享链接不存在或已失效")
	}
	if link.ExpireTime != nil && time.Now().After(*link.ExpireTime) {
		return nil, newBiz(errcode.CodeFailed, "分享链接已过期")
	}
	p, err := s.repo.ProjectByID(ctx, link.ProjectID)
	if err != nil {
		return nil, newBiz(errcode.CodeFailed, "分享的项目不存在或已删除")
	}
	groups, err := s.repo.ListGroups(ctx, link.ProjectID, -1)
	if err != nil {
		return nil, err
	}
	apis, err := s.repo.ListApisByProject(ctx, link.ProjectID)
	if err != nil {
		return nil, err
	}
	docs, err := s.repo.DocsByProject(ctx, link.ProjectID)
	if err != nil {
		return nil, err
	}
	return &ShareView{
		Project: ShareProject{
			ID: p.ID, Title: p.Title, Description: p.Description, Version: p.Version,
		},
		Groups:      groups,
		Apis:        apis,
		Docs:        docs,
		Remark:      link.Remark,
		ExpireTime:  link.ExpireTime,
		AllowExport: link.AllowExport,
	}, nil
}

// normalizeAllowExport 导出开关归一化：只接受 0/1（非 1 视为不允许）。
func normalizeAllowExport(v int8) int8 {
	if v == 1 {
		return 1
	}
	return 0
}

// shareToken 生成 16 字节随机令牌（32 位十六进制）。
func shareToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
