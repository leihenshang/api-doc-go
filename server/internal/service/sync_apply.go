package service

// upsert / delete 的落库分支（P2-14：从 sync.go 拆出）。
// 六种实体的字段映射都在本文件；协议结构见 share/syncapi。

import (
	"context"
	"encoding/json"
	"time"

	"apidoc/internal/model"
	"apidoc/internal/repository"
	"strings"
)

func (s *Service) applyUpsert(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn) SyncOpOut {
	var p SyncPayload
	if len(op.Payload) > 0 {
		// P0-3：解析失败必须拒收（rejected），不能用零值覆盖存量数据——
		// 否则一次畸形 payload 就会把服务端上的标题/内容/请求参数静默清空。
		if err := json.Unmarshal(op.Payload, &p); err != nil {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "bad payload"}
		}
	}
	e, ok := lookupSyncEntity(op.Type)
	if !ok || e.upsert == nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	return e.upsert(s, ctx, r, userID, req, op, &p)
}

// deviceNameOf 记录变更流水里的设备名：优先 device_name，回落 device_id。
func deviceNameOf(req *SyncPushReq) string {
	if req.DeviceName != "" {
		return req.DeviceName
	}
	return req.DeviceID
}

// upsertDefaults 集合级公共参数：项目级单例、服务端权威。客户端一般不回推；
// 若载荷带了 defaults（Web / 其它端），按原文落库（服务端不解释结构）。
func (s *Service) upsertDefaults(ctx context.Context, r *repository.Repository, _ uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	if strings.TrimSpace(p.Defaults) == "" {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK}
	}
	proj, perr := r.ProjectByID(ctx, req.ProjectID)
	if perr != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "project_missing"}
	}
	proj.Defaults = p.Defaults
	if perr := r.UpdateProject(ctx, proj); perr != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	// 不写 change_log：defaults 没有独立实体表（SetLastChange 无从落 revision），
	// 而且它的下发本来就是「每轮附带当前值」，不需要游标参与。
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK}
}

// upsertGroup 落库分组 upsert。
func (s *Service) upsertGroup(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	e, lerr := r.FindGroupByExtUID(ctx, req.ProjectID, op.UID)
	// P1-3：查询出错（非「不存在」）必须中止，否则会被当成新建导致重复/覆盖
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	if e == nil {
		e = &model.Group{ProjectID: req.ProjectID, Type: model.GroupTypeAPI}
	}
	e.ExtUID = op.UID
	e.Title = p.Title
	e.Priority = p.Priority
	if p.PID != "" {
		if pg, _ := r.FindGroupByExtUID(ctx, req.ProjectID, p.PID); pg != nil {
			e.PID = pg.ID
		} else {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "parent_missing"}
		}
	} else {
		e.PID = 0
	}
	var err error
	if e.ID == 0 {
		err = r.CreateGroup(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateGroup(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeGroup, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// upsertAPI 落库接口 upsert，并留历史快照。
func (s *Service) upsertAPI(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	e, lerr := r.FindApiByExtUID(ctx, req.ProjectID, op.UID)
	// P1-3：查询出错（非「不存在」）必须中止，否则会被当成新建导致重复/覆盖
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	if e == nil {
		e = &model.Api{ProjectID: req.ProjectID}
	}
	e.ExtUID = op.UID
	e.ApiName = p.Name
	e.HttpMethodType = p.Method
	e.URL = p.URL
	if p.GroupUID != "" {
		if g, _ := r.FindGroupByExtUID(ctx, req.ProjectID, p.GroupUID); g != nil {
			e.GroupID = g.ID
		} else {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "parent_missing"}
		}
	} else {
		e.GroupID = 0
	}
	applyApiExtra(e, p.Extra)
	// 生命周期元数据：服务端权威，键缺失即不改（客户端一般不回推这三个键）。
	if p.ApiStatus != 0 {
		e.Status = int8(p.ApiStatus)
	}
	if p.Version != "" {
		e.Version = p.Version
	}
	if p.DeprecatedAt != "" {
		if t, perr := time.Parse(time.RFC3339, p.DeprecatedAt); perr == nil {
			e.DeprecatedAt = &t
		}
	}
	var err error
	if e.ID == 0 {
		err = r.CreateApi(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateApi(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeAPI, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	// R1：客户端同步写入也要留历史快照。payload 与 Web 保存路径同构（model.Api），
	// 因此 Web 端「历史修订 / 字段级 diff / 回滚」对客户端的改动同样成立 ——
	// 否则 Web 回滚到旧版本会把客户端的改动一起吞掉。
	s.saveSnapshotWith(ctx, r, req.ProjectID, model.SnapshotEntityAPI, e.ID, cid, userID, model.SnapshotActionSync, e)
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// upsertDoc 落库文档 upsert，并留历史快照。
func (s *Service) upsertDoc(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	e, lerr := r.FindDocByExtUID(ctx, req.ProjectID, op.UID)
	// P1-3：查询出错（非「不存在」）必须中止，否则会被当成新建导致重复/覆盖
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	if e == nil {
		e = &model.Doc{ProjectID: req.ProjectID, UserID: userID}
	}
	e.ExtUID = op.UID
	// 文档名：客户端历史上发 name（group 才用 title）。name 优先、title 兜底，
	// 与「新客户端（两个键都发）/ 旧客户端（只发 name）」双向兼容。
	e.Title = p.Name
	if e.Title == "" {
		e.Title = p.Title
	}
	e.Content = p.Content
	e.Icon = p.Icon
	// 同层排序权重（缺键不改：0 = 未设置）。
	if p.DocSeq != 0 {
		e.Priority = p.DocSeq
	}
	if p.GroupUID != "" {
		if g, _ := r.FindGroupByExtUID(ctx, req.ProjectID, p.GroupUID); g != nil {
			e.GroupID = g.ID
		} else {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "parent_missing"}
		}
	} else {
		e.GroupID = 0
	}
	var err error
	if e.ID == 0 {
		err = r.CreateDoc(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateDoc(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeDoc, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	// R1：文档同样留快照（payload 为 model.Doc，与 Web 保存路径同构）。
	s.saveSnapshotWith(ctx, r, req.ProjectID, model.SnapshotEntityDoc, e.ID, cid, userID, model.SnapshotActionSync, e)
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// upsertExample 落库响应示例 upsert。
func (s *Service) upsertExample(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	e, lerr := r.FindApiReturnSampleByExtUID(ctx, req.ProjectID, op.UID)
	// P1-3：查询出错（非「不存在」）必须中止，否则会被当成新建导致重复/覆盖
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	if e == nil {
		e = &model.ApiReturnSample{ProjectID: req.ProjectID}
	}
	e.ExtUID = op.UID
	e.Name = p.Name
	e.SampleText = p.Sample
	e.Status = p.Status
	e.ContentType = p.ContentType
	e.Seq = p.Seq
	if p.APIUID != "" {
		if a, _ := r.FindApiByExtUID(ctx, req.ProjectID, p.APIUID); a != nil {
			e.ApiID = a.ID
		} else {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "parent_missing"}
		}
	}
	var err error
	if e.ID == 0 {
		err = r.CreateApiReturnSample(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateApiReturnSample(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeExample, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// upsertVarEnv 落库环境 upsert。
func (s *Service) upsertVarEnv(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	// 环境：Name 复用载荷字段；仅建/改同步身份与名称，颜色/描述等 Web 侧属性不覆盖。
	e, lerr := r.FindVarEnvByExtUID(ctx, req.ProjectID, op.UID)
	// P1-3：查询出错（非「不存在」）必须中止，否则会被当成新建导致重复/覆盖
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	if e == nil {
		e = &model.VariableEnv{ProjectID: req.ProjectID}
	}
	e.ExtUID = op.UID
	if p.Name != "" {
		e.Name = p.Name
	}
	var err error
	if e.ID == 0 {
		err = r.CreateVariableEnv(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateVariableEnv(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeVarEnv, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// upsertVariable 落库变量 upsert。
func (s *Service) upsertVariable(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	// 变量：项目级、挂到 env_uid 对应环境；Value 原样存（secret 为 enc:v1: 密文，服务端不解析）。
	e, lerr := r.FindVariableByExtUID(ctx, req.ProjectID, op.UID)
	// P1-3：查询出错（非「不存在」）必须中止，否则会被当成新建导致重复/覆盖
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	// 客户端可写的变量作用域：项目级（scope=2，缺省视为 2）与分组级（scope=3，必须带 group_uid）。
	// 应用级全局变量已移除：scope=3 且没有 group_uid 的旧形态一律拒绝。
	scope := int8(p.Scope)
	if scope == 0 {
		scope = model.VarScopeProject
	}
	if scope != model.VarScopeProject && scope != model.VarScopeFolder {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	var groupID uint64
	if scope == model.VarScopeFolder {
		if p.GroupUID == "" || p.Secret {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
		}
		g, _ := r.FindGroupByExtUID(ctx, req.ProjectID, p.GroupUID)
		if g == nil {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "parent_missing"}
		}
		groupID = g.ID
		if e == nil {
			// 客户端以 <groupUID>:<name> 作 ext_uid；Web 建的变量 ext_uid 是随机 UUID。
			// 同分组同名已存在时复用它，避免撞 uk_variable_group_key。
			existing, qerr := r.FindVariableByGroupName(ctx, req.ProjectID, groupID, p.Name)
			if out, bad := lookupRejected(op, qerr); bad {
				return out
			}
			e = existing
		}
	}
	if e == nil {
		e = &model.Variable{ProjectID: req.ProjectID}
	}
	e.Scope = scope
	e.ExtUID = op.UID
	e.Name = p.Name
	e.Value = p.Value
	e.IsSecret = model.VarNotSecret
	if p.Secret {
		e.IsSecret = model.VarSecret
	}
	e.Enabled = model.VarEnabled
	if p.Enabled != nil && !*p.Enabled {
		e.Enabled = model.VarDisabled
	}
	e.ApiID = 0
	e.EnvID = 0
	e.GroupID = 0
	if scope == model.VarScopeFolder {
		e.GroupID = groupID
		e.Description = p.Description
	} else if p.EnvUID != "" {
		env, _ := r.FindVarEnvByExtUID(ctx, req.ProjectID, p.EnvUID)
		if env == nil {
			return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "parent_missing"}
		}
		e.EnvID = env.ID
	}
	var err error
	if e.ID == 0 {
		err = r.CreateVariable(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateVariable(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeVariable, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// upsertFieldMapping 落库项目字段字典 upsert。
func (s *Service) upsertFieldMapping(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn, p *SyncPayload) SyncOpOut {
	device := deviceNameOf(req)
	// 字段字典：项目级、无父依赖；field 在项目内必须唯一（Web 新建同样拦截重复）。
	e, lerr := r.FindFieldMappingByExtUID(ctx, req.ProjectID, op.UID)
	if out, bad := lookupRejected(op, lerr); bad {
		return out
	}
	if e == nil {
		e = &model.FieldMapping{ProjectID: req.ProjectID}
	}
	if other, oerr := r.FieldMappingByField(ctx, req.ProjectID, p.Field); oerr == nil && other.ExtUID != op.UID {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "field_duplicate"}
	}
	e.ExtUID = op.UID
	e.Field = p.Field
	e.Type = p.FieldType
	e.Description = p.Description
	var err error
	if e.ID == 0 {
		err = r.CreateFieldMapping(ctx, e)
	} else {
		e.IsDeleted = model.IsDeletedNo
		err = r.UpdateFieldMapping(ctx, e)
	}
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	cid, err := s.appendChangeTx(ctx, r, model.SyncTypeFieldMapping, op.UID, req.ProjectID, e.ID, model.SyncOpUpsert, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	e.LastChangeID = cid
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

func (s *Service) applyDelete(ctx context.Context, r *repository.Repository, userID uint64, req *SyncPushReq, op SyncOpIn) SyncOpOut {
	device := deviceNameOf(req)
	e, ok := lookupSyncEntity(op.Type)
	if !ok || e.remove == nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "invalid"}
	}
	id, bad := e.remove(s, ctx, r, req.ProjectID, op.UID)
	if bad != nil {
		bad.OpID = op.OpID
		return *bad
	}
	if id == 0 {
		// 条目不存在：删除是幂等的，直接返回 ok。
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: 0}
	}
	// 删除接口时级联删除其响应示例，并逐条写删除流水，其他设备才能同步移除。
	if op.Type == model.SyncTypeAPI {
		if bad := s.cascadeDeleteAPISamples(ctx, r, req.ProjectID, id, userID, device); bad != nil {
			bad.OpID = op.OpID
			return *bad
		}
	}
	// 删除分组时级联删除其分组变量，并逐条写删除流水。
	if op.Type == model.SyncTypeGroup {
		if bad := s.cascadeDeleteGroupVariables(ctx, r, req.ProjectID, id, userID, device); bad != nil {
			bad.OpID = op.OpID
			return *bad
		}
	}
	cid, err := s.appendChangeTx(ctx, r, op.Type, op.UID, req.ProjectID, id, model.SyncOpDelete, userID, device)
	if err != nil {
		return SyncOpOut{OpID: op.OpID, Status: SyncStatusRejected, Reason: "变更流水写入失败"}
	}
	return SyncOpOut{OpID: op.OpID, Status: SyncStatusOK, ItemRev: cid}
}

// cascadeDeleteGroupVariables soft-deletes every active folder-scope variable of a
// group and appends a delete change per variable, so clients remove them with the folder.
func (s *Service) cascadeDeleteGroupVariables(ctx context.Context, r *repository.Repository, projectID, groupID, userID uint64, device string) *SyncOpOut {
	vars, err := r.ListVariables(ctx, repository.VariableFilter{ProjectID: projectID, Scope: model.VarScopeFolder, GroupID: groupID})
	if err != nil {
		out := SyncOpOut{Status: SyncStatusRejected, Reason: "lookup failed"}
		return &out
	}
	for _, v := range vars {
		if err := r.DeleteVariable(ctx, v.ID); err != nil {
			out := SyncOpOut{Status: SyncStatusRejected, Reason: "invalid"}
			return &out
		}
		if v.ExtUID == "" {
			continue
		}
		if _, err := s.appendChangeTx(ctx, r, model.SyncTypeVariable, v.ExtUID, projectID, v.ID, model.SyncOpDelete, userID, device); err != nil {
			out := SyncOpOut{Status: SyncStatusRejected, Reason: "变更流水写入失败"}
			return &out
		}
	}
	return nil
}

// cascadeDeleteAPISamples soft-deletes every active response example of apiID
// and appends a delete change per example. Runs inside the delete op's
// transaction so API and examples disappear together.
func (s *Service) cascadeDeleteAPISamples(ctx context.Context, r *repository.Repository, projectID, apiID, userID uint64, device string) *SyncOpOut {
	samples, err := r.ListApiReturnSamples(ctx, apiID)
	if err != nil {
		out := SyncOpOut{Status: SyncStatusRejected, Reason: "lookup failed"}
		return &out
	}
	for _, ex := range samples {
		if err := r.DeleteApiReturnSample(ctx, ex.ID); err != nil {
			out := SyncOpOut{Status: SyncStatusRejected, Reason: "invalid"}
			return &out
		}
		if ex.ExtUID == "" {
			continue
		}
		if _, err := s.appendChangeTx(ctx, r, model.SyncTypeExample, ex.ExtUID, projectID, ex.ID, model.SyncOpDelete, userID, device); err != nil {
			out := SyncOpOut{Status: SyncStatusRejected, Reason: "变更流水写入失败"}
			return &out
		}
	}
	return nil
}
