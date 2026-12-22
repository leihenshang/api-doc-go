package service

// 同步活动：把 change_log（项目变更流水）整理成可读的操作时间线，
// 供 Web/客户端展示「谁、哪台设备、什么时候、改了哪个条目」。

import (
	"context"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
)

const (
	syncActivityDefaultLimit = 50
	syncActivityMaxLimit     = 200
)

// clampSyncActivityLimit 收敛活动列表 limit：默认 50，上限 200。
func clampSyncActivityLimit(limit int) int {
	switch {
	case limit <= 0:
		return syncActivityDefaultLimit
	case limit > syncActivityMaxLimit:
		return syncActivityMaxLimit
	default:
		return limit
	}
}

// SyncActivity 查询项目最近的同步/变更活动（倒序，按项目读权限校验）。
func (s *Service) SyncActivity(ctx context.Context, userID uint64, typ int8, projectID uint64, limit int) ([]dto.SyncActivityItem, error) {
	if projectID == 0 {
		return nil, newBiz(errcode.CodeParamError, "project_id 必填")
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListSyncActivity(ctx, projectID, clampSyncActivityLimit(limit))
	if err != nil {
		return nil, err
	}
	out := make([]dto.SyncActivityItem, 0, len(rows))
	for _, r := range rows {
		result := r.SyncOpStatus
		if result == "" {
			// change_log 只记录已生效的写入，未关联 sync_op（Web 写入等）同样视为成功。
			result = SyncStatusOK
		}
		out = append(out, dto.SyncActivityItem{
			ID:         r.ID,
			ProjectID:  r.ProjectID,
			CreateTime: r.CreateTime,
			ActorID:    r.Actor,
			ActorName:  r.ActorName,
			Device:     r.Device,
			EntityType: r.EntityType,
			EntityUID:  r.ExtUID,
			Op:         r.Op,
			SyncOpID:   r.SyncOpID,
			Result:     result,
		})
	}
	return out, nil
}
