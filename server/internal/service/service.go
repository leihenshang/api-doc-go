// Package service 业务逻辑层：规则校验、事务编排、调用 repository。对外暴露方法，
// 业务失败以 *BizError 返回以携带错误码，供 handler 直接映射统一响应。
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"apidoc/internal/config"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/repository"
)

// Repository 定义 service 依赖的数据访问接口（便于测试替换）。
type Repository interface {
	CreateUser(ctx context.Context, u *model.UserInfo) error
	UserByID(ctx context.Context, id uint64) (*model.UserInfo, error)
	UserByName(ctx context.Context, name string) (*model.UserInfo, error)
	UserTaken(ctx context.Context, name, email, nick string, excludeID uint64) (bool, error)
	UpdateUser(ctx context.Context, u *model.UserInfo) error
	ListUsers(ctx context.Context, q pageQuery, keyword string) ([]model.UserInfo, int64, error)

	Member(ctx context.Context, userID, projectID uint64) (*model.UserProject, error)
	SaveMember(ctx context.Context, m *model.UserProject) error
	CreateLog(ctx context.Context, v *model.OperationLog) error
}

// pageQuery 与 repository/page.Query 对齐的别名（避免 service 直接依赖包名冲突）。
type pageQuery = struct {
	PageNum  int
	PageSize int
}

// BizError 是带业务错误码的失败。Cause 保留底层错误，仅供日志排查，不返回给客户端。
type BizError struct {
	Code  int
	Msg   string
	Cause error
}

// Error 实现 error 接口。
func (e *BizError) Error() string { return e.Msg }

// Unwrap 暴露底层错误，使 errors.Is/As 能穿透业务错误。
func (e *BizError) Unwrap() error { return e.Cause }

// newBiz 构造业务错误。
func newBiz(code int, format string, args ...any) *BizError {
	return &BizError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// wrapBiz 构造带底层错误的业务错误。
func wrapBiz(code int, cause error, format string, args ...any) *BizError {
	return &BizError{Code: code, Msg: fmt.Sprintf(format, args...), Cause: cause}
}

// Service 聚合依赖。
type Service struct {
	repo *repository.Repository
	cfg  *config.Config
}

// New 构造 Service。
func New(repo *repository.Repository, cfg *config.Config) *Service {
	return &Service{repo: repo, cfg: cfg}
}

// recordOp 尽力写操作日志，失败不影响主流程。
func (s *Service) recordOp(ctx context.Context, projectID, userID, objectID uint64, typ int8, action, content string) {
	// 操作日志是旁路审计：写失败不能让一次已成功的业务操作变成失败（否则用户会重复提交）。
	_ = s.repo.CreateLog(ctx, &model.OperationLog{
		ProjectID: projectID, UserID: userID, ObjectID: objectID, Type: typ, Action: action, Content: content,
	})
}

// isAdmin 判断主体是否管理员/超管（可越过项目成员校验）。
func isAdmin(typ int8) bool {
	return typ == model.UserTypeAdmin || typ == model.UserTypeSuperuser
}

// ensureNotStale 乐观锁校验：客户端传了 expected（载入时的 update_time）时，
// 若库中记录已被他人改动（update_time 不同）则拒绝保存，避免静默覆盖。
// 兼容策略：expected 为空（老客户端）时不做校验，保持原行为。
func ensureNotStale(expected string, current time.Time, what string) error {
	if strings.TrimSpace(expected) == "" {
		return nil
	}
	want, err := time.Parse(time.RFC3339Nano, expected)
	if err != nil {
		if want, err = time.Parse(time.RFC3339, expected); err != nil {
			return newBiz(errcode.CodeParamError, "expected_update_time 格式不正确")
		}
	}
	if !want.Equal(current) {
		return newBiz(errcode.CodeFailed, "该%s已被他人修改，请重新载入最新内容后再保存", what)
	}
	return nil
}

// ensureSuperuser 校验主体为超级管理员（根管理员）：用户角色、集合权限等系统级管理仅超管可做。
func (s *Service) ensureSuperuser(typ int8) error {
	if typ == model.UserTypeSuperuser {
		return nil
	}
	return newBiz(errcode.CodeForbidden, "仅根管理员可执行该操作")
}

// ensureProjectPermission 校验用户对项目的操作权限；管理员放行。
// 项目本身必须存在且未软删除：否则已删除项目的接口/文档仍会被成员/管理员读到，
// 也会允许在不存在的项目下创建孤儿数据（#项目软删防护）。
func (s *Service) ensureProjectPermission(ctx context.Context, userID uint64, typ int8, projectID uint64, need int8) error {
	if err := s.ensureProjectActive(ctx, projectID); err != nil {
		return err
	}
	if isAdmin(typ) {
		return nil
	}
	m, err := s.repo.Member(ctx, userID, projectID)
	if err == repository.ErrNotFound {
		return newBiz(errcode.CodeForbidden, "没有该项目的操作权限")
	}
	if err != nil {
		return err
	}
	if m.IsLeader == 1 || model.Has(m.Permission, need) {
		return nil
	}
	return newBiz(errcode.CodeForbidden, "权限不足")
}

// ensureProjectActive 校验项目存在且未被软删除。
// 项目不存在或已删除时返回 403：数据不可再被读写，也不允许在其下创建新数据。
func (s *Service) ensureProjectActive(ctx context.Context, projectID uint64) error {
	if projectID == 0 {
		return newBiz(errcode.CodeParamError, "缺少 project_id")
	}
	if _, err := s.repo.ProjectByID(ctx, projectID); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return newBiz(errcode.CodeForbidden, "项目不存在或已删除")
		}
		return err
	}
	return nil
}
