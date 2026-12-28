package service

import (
	"context"

	"apidoc/internal/model"
)

// 单条读取的权限化入口：供 MCP 更新工具以「现有记录为底稿」做局部覆盖，
// 避免只传部分字段时把未传字段清空。全部按调用者身份校验所属项目读权限。

// GetGroup 读取单个分组；需所属项目读权限。
func (s *Service) GetGroup(ctx context.Context, userID uint64, typ int8, id uint64) (*model.Group, error) {
	g, err := s.repo.GetGroup(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, g.ProjectID, model.PermQuery); err != nil {
		return nil, err
	}
	return g, nil
}

// GetVariableEnv 读取单个环境；需所属项目读权限。
func (s *Service) GetVariableEnv(ctx context.Context, userID uint64, typ int8, id uint64) (*model.VariableEnv, error) {
	env, err := s.repo.GetVariableEnv(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, env.ProjectID, model.PermQuery); err != nil {
		return nil, err
	}
	return env, nil
}

// GetFieldMapping 读取单个字段映射；需所属项目读权限。
func (s *Service) GetFieldMapping(ctx context.Context, userID uint64, typ int8, id uint64) (*model.FieldMapping, error) {
	fm, err := s.repo.GetFieldMapping(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, fm.ProjectID, model.PermQuery); err != nil {
		return nil, err
	}
	return fm, nil
}
