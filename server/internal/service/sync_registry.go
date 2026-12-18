package service

// 同步实体注册表：每个实体类型（group / api / doc / example / variable_env /
// variable / field_mapping / defaults）在这里声明自己的「查存在与版本 / 生成载荷 /
// 落库 upsert / 删除」，`sync_push.go` 的冲突检测、`sync_apply.go` 的分派与
// `sync_payload.go` 的载荷回读都只查这张表，新增实体类型时不必再改 5 处 switch。

import (
	"context"
	"encoding/json"
	"errors"

	"apidoc/internal/model"
	"apidoc/internal/repository"
)

// syncEntity 一个同步实体类型的全部服务端动作。
type syncEntity struct {
	// locate 按 (项目, uid) 查实体，返回「是否存在」与当前版本号（last_change_id）。
	// 不存在返回 (false, 0, nil)，查询失败返回 err。
	locate func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (exists bool, rev int64, err error)

	// payload 构造该实体的同步载荷（增量与快照共用同一份实现）。
	payload func(s *Service, ctx context.Context, projectID uint64, uid string, reveal bool) (SyncPayload, error)

	// upsert 把载荷应用到服务端（新建或更新）。落库后返回实体 id（用于写流水）与校验结果。
	upsert func(s *Service, ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut

	// remove 删除（软删）该实体，返回被删实体 id（用于写流水）。
	remove func(s *Service, ctx context.Context, r *repository.Repository, projectID uint64, uid string) (id uint64, out *SyncOpOut)
}

// syncPayloadImpl 默认载荷构造：用 payload 字段的返回值再 json.Marshal。
func syncPayloadImpl(fn func(s *Service, ctx context.Context, projectID uint64, uid string, reveal bool) (SyncPayload, error)) func(*Service, context.Context, uint64, string, bool) (SyncPayload, error) {
	return fn
}

// errSyncNotFound 实体不存在时的统一错误（与 sync_payload.go 的 "not found" 同口径）。
var errSyncNotFound = errors.New("not found")

// syncRegistry 实体类型 → 动作表。显式声明全部已知类型；新增实体只加一条。
var syncRegistry = map[string]syncEntity{
	model.SyncTypeGroup: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindGroupByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, _ bool) (SyncPayload, error) {
			g, err := s.repo.FindGroupByExtUID(ctx, projectID, uid)
			if err != nil || g == nil {
				return SyncPayload{}, errSyncNotFound
			}
			p := SyncPayload{Title: g.Title, Priority: g.Priority}
			if g.PID > 0 {
				p.PID = s.repo.GroupExtUID(ctx, g.PID)
			}
			return p, nil
		},
		upsert: (*Service).upsertGroup,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindGroupByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteGroup(ctx, e.ID)
		}),
	},
	model.SyncTypeAPI: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindApiByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, _ bool) (SyncPayload, error) {
			a, err := s.repo.FindApiByExtUID(ctx, projectID, uid)
			if err != nil || a == nil {
				return SyncPayload{}, errSyncNotFound
			}
			return s.apiSyncPayload(ctx, a), nil
		},
		upsert: (*Service).upsertAPI,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindApiByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteApi(ctx, e.ID)
		}),
	},
	model.SyncTypeDoc: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindDocByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, _ bool) (SyncPayload, error) {
			return s.docSyncPayload(ctx, projectID, uid), nil
		},
		upsert: (*Service).upsertDoc,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindDocByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteDoc(ctx, e.ID)
		}),
	},
	model.SyncTypeExample: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindApiReturnSampleByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, _ bool) (SyncPayload, error) {
			ex, err := s.repo.FindApiReturnSampleByExtUID(ctx, projectID, uid)
			if err != nil || ex == nil {
				return SyncPayload{}, errSyncNotFound
			}
			return s.exampleSyncPayload(ctx, ex), nil
		},
		upsert: (*Service).upsertExample,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindApiReturnSampleByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteApiReturnSample(ctx, e.ID)
		}),
	},
	model.SyncTypeVarEnv: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindVarEnvByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, _ bool) (SyncPayload, error) {
			e, err := s.repo.FindVarEnvByExtUID(ctx, projectID, uid)
			if err != nil || e == nil {
				return SyncPayload{}, errSyncNotFound
			}
			return SyncPayload{Name: e.Name}, nil
		},
		upsert: (*Service).upsertVarEnv,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindVarEnvByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteVariableEnv(ctx, e.ID)
		}),
	},
	model.SyncTypeVariable: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindVariableByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, reveal bool) (SyncPayload, error) {
			v, err := s.repo.FindVariableByExtUID(ctx, projectID, uid)
			if err != nil || v == nil {
				return SyncPayload{}, errSyncNotFound
			}
			return s.varSyncPayload(ctx, v, reveal), nil
		},
		upsert: (*Service).upsertVariable,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindVariableByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteVariable(ctx, e.ID)
		}),
	},
	model.SyncTypeFieldMapping: {
		locate: func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (bool, int64, error) {
			e, err := r.FindFieldMappingByExtUID(ctx, projectID, uid)
			if err != nil {
				return false, 0, err
			}
			if e == nil {
				return false, 0, nil
			}
			return true, e.LastChangeID, nil
		},
		payload: func(s *Service, ctx context.Context, projectID uint64, uid string, _ bool) (SyncPayload, error) {
			fm, err := s.repo.FindFieldMappingByExtUID(ctx, projectID, uid)
			if err != nil || fm == nil {
				return SyncPayload{}, errSyncNotFound
			}
			return fieldMappingSyncPayload(fm), nil
		},
		upsert: (*Service).upsertFieldMapping,
		remove: syncRemoveImpl(func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error) {
			e, err := r.FindFieldMappingByExtUID(ctx, projectID, uid)
			if err != nil {
				return 0, err
			}
			if e == nil {
				return 0, nil
			}
			return e.ID, r.DeleteFieldMapping(ctx, e.ID)
		}),
	},
	// 集合级公共参数：项目级单例、没有独立 revision（总是可覆盖），也不写 change_log。
	model.SyncTypeDefaults: {
		locate: func(context.Context, *repository.Repository, uint64, string) (bool, int64, error) {
			return false, 0, nil
		},
		payload: func(*Service, context.Context, uint64, string, bool) (SyncPayload, error) {
			return SyncPayload{}, errSyncNotFound
		},
		upsert: (*Service).upsertDefaults,
		remove: func(*Service, context.Context, *repository.Repository, uint64, string) (uint64, *SyncOpOut) {
			out := SyncOpOut{Status: SyncStatusRejected, Reason: "invalid"}
			return 0, &out
		},
	},
}

// syncRemoveImpl 把「查实体 + 软删」适配成 remove 回调：不存在返回 (0, nil)。
func syncRemoveImpl(fn func(ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, error)) func(*Service, context.Context, *repository.Repository, uint64, string) (uint64, *SyncOpOut) {
	return func(_ *Service, ctx context.Context, r *repository.Repository, projectID uint64, uid string) (uint64, *SyncOpOut) {
		id, err := fn(ctx, r, projectID, uid)
		if err != nil {
			out := SyncOpOut{Status: SyncStatusRejected, Reason: "invalid"}
			return 0, &out
		}
		return id, nil
	}
}

// lookupSyncEntity 按类型取实体动作；不存在返回 false。
func lookupSyncEntity(typ string) (syncEntity, bool) {
	e, ok := syncRegistry[typ]
	return e, ok
}

// syncEntityPayload 构造实体同步载荷并序列化（loadPayload 的统一入口）。
func (s *Service) syncEntityPayload(ctx context.Context, projectID uint64, entityType, uid string, reveal bool) (json.RawMessage, error) {
	e, ok := syncRegistry[entityType]
	if !ok {
		return nil, errSyncNotFound
	}
	p, err := e.payload(s, ctx, projectID, uid, reveal)
	if err != nil {
		return nil, err
	}
	return json.Marshal(p)
}
