package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/pkg/page"
	"apidoc/internal/repository"
)

// ---- 分组 ----

// appendChangeTx 在**同一事务**内写变更流水并推进条目版本，两步必须同时成功。
// 分开写会留下「流水已落库、last_change_id 未前进」的不一致：客户端下轮按旧 revision 比对，
// 会把其实已经更新的条目误判成冲突（B-12 / B-15）。
// ctx 经 context.WithoutCancel 脱钩：审计数据不因请求取消而丢，但保留请求内的取值
// （裸 context.Background() 会把这些上下文一并丢掉）。
//
// r 为调用方已开启的事务句柄时直接复用，**不再嵌套开事务**：SQLite 是单写者，
// 事务里再开事务会自我阻塞；只有 r 为 nil 时才由本函数自己开一个。
func (s *Service) appendChangeTx(ctx context.Context, r *repository.Repository, entityType, extUID string, projectID, id uint64, op string, actor uint64, device string) (int64, error) {
	ctx = context.WithoutCancel(ctx)
	write := func(tx *repository.Repository) (int64, error) {
		cid, err := tx.AppendChange(nil, projectID, entityType, extUID, op, actor, device)
		if err != nil {
			return 0, err
		}
		if err := tx.SetLastChange(nil, entityType, id, cid); err != nil {
			return 0, err
		}
		return cid, nil
	}
	if r != nil {
		return write(r)
	}
	var cid int64
	err := s.repo.Transaction(ctx, func(tx *repository.Repository) error {
		var e error
		cid, e = write(tx)
		return e
	})
	return cid, err
}

// recordChange 在 Web 写路径落变更流水（S3：覆盖 Web 与 sync 两个入口）。
// 失败不回滚已落库的实体——回滚会让用户以为没保存而重复提交。因为改成单事务写入，
// 失败意味着「流水与版本号都没写」，不会留下半截状态，下轮同步仍能按旧 revision 重新拉到该条目。
// ext_uid 为空时直接跳过（无 uid 的条目无法参与同步配对）。
func (s *Service) recordChange(entityType, extUID string, projectID uint64, id uint64, op string, actor uint64) int64 {
	if extUID == "" {
		return 0
	}
	cid, _ := s.appendChangeTx(context.Background(), nil, entityType, extUID, projectID, id, op, actor, "web")
	return cid
}

// ensureExtUID 条目缺 uid 时补一个（Web 新建也分配，便于后续同步）。
func ensureExtUID(cur string) string {
	if cur != "" {
		return cur
	}
	return newExtUID()
}

// newExtUID 生成客户端风格的 UUIDv4 字符串。
func newExtUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ensureGroupInProject 校验分组 id 属于指定项目（0 表示未分组，直接通过）。
// 防止把接口/文档/子分组挂到其它项目的分组上，造成跨项目数据错挂与越权访问。
func (s *Service) ensureGroupInProject(ctx context.Context, projectID, groupID uint64) error {
	if groupID == 0 {
		return nil
	}
	g, err := s.repo.GetGroup(ctx, groupID)
	if err != nil {
		return err
	}
	if g.ProjectID != projectID {
		return newBiz(errcode.CodeParamError, "分组不属于该项目")
	}
	return nil
}

// CreateGroup 新建分组。
func (s *Service) CreateGroup(ctx context.Context, userID uint64, typ int8, req dto.GroupCreateReq) (*model.Group, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, req.ProjectID, model.PermCreate); err != nil {
		return nil, err
	}
	if err := s.ensureGroupInProject(ctx, req.ProjectID, req.PID); err != nil {
		return nil, err
	}
	g := &model.Group{ProjectID: req.ProjectID, PID: req.PID, Title: req.Title, Type: req.Type, Priority: req.Priority}
	g.ExtUID = ensureExtUID("")
	if err := s.repo.CreateGroup(ctx, g); err != nil {
		return nil, err
	}
	s.recordChange(model.SyncTypeGroup, g.ExtUID, g.ProjectID, g.ID, model.SyncOpUpsert, userID)
	return g, nil
}

// UpdateGroup 更新分组。
func (s *Service) UpdateGroup(ctx context.Context, userID uint64, typ int8, req dto.GroupUpdateReq) (*model.Group, error) {
	g, err := s.repo.GetGroup(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, g.ProjectID, model.PermUpdate); err != nil {
		return nil, err
	}
	if req.PID > 0 {
		if err := s.ensureGroupInProject(ctx, g.ProjectID, req.PID); err != nil {
			return nil, err
		}
	}
	if req.Title != "" {
		g.Title = req.Title
	}
	// 审核 H-4：更新父级前先做环检测（以前只写不查，能直接把 p_id 造成环，后续排序永久卡死）。
	if cyclic, err := s.groupMoveCyclic(ctx, g.ID, req.PID); err != nil {
		return nil, err
	} else if cyclic {
		return nil, newBiz(errcode.CodeParamError, "不能把分组移动到其自身或其子分组下")
	}
	g.PID = req.PID
	g.Priority = req.Priority
	g.ExtUID = ensureExtUID(g.ExtUID)
	if err := s.repo.UpdateGroup(ctx, g); err != nil {
		return nil, err
	}
	s.recordChange(model.SyncTypeGroup, g.ExtUID, g.ProjectID, g.ID, model.SyncOpUpsert, userID)
	return g, nil
}

// ListGroups 列出分组（groupType<0 不过滤类型）。P0-1：需项目读权限。
func (s *Service) ListGroups(ctx context.Context, userID uint64, userType int8, projectID uint64, groupType int8) ([]model.Group, error) {
	if err := s.ensureProjectPermission(ctx, userID, userType, projectID, model.PermQuery); err != nil {
		return nil, err
	}
	return s.repo.ListGroups(ctx, projectID, groupType)
}

// ListDocGroups 文档分组树（B19 / Web 展示）：返回「含文档的分组 + 其祖先链」，
// 每项带 doc_count；不再按 type 过滤（客户端文档可与接口共用分组）。
func (s *Service) ListDocGroups(ctx context.Context, userID uint64, typ int8, projectID uint64) ([]dto.DocGroupItem, int64, error) {
	if projectID == 0 {
		return nil, 0, newBiz(errcode.CodeParamError, "缺少 project_id")
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return nil, 0, err
	}
	counts, ungrouped, err := s.repo.DocGroupCounts(ctx, projectID)
	if err != nil {
		return nil, 0, err
	}
	if len(counts) == 0 {
		return nil, ungrouped, nil
	}
	groups, err := s.repo.ListGroups(ctx, projectID, -1)
	if err != nil {
		return nil, 0, err
	}
	// 需要展示的分组 = 有文档的分组 + 它们的祖先（否则树会断链）
	keep := make(map[uint64]bool, len(counts))
	byID := make(map[uint64]model.Group, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	for id := range counts {
		cur := id
		for cur != 0 {
			if keep[cur] {
				break
			}
			keep[cur] = true
			parent, ok := byID[cur]
			if !ok || parent.PID == cur {
				break
			}
			cur = parent.PID
		}
	}
	out := make([]dto.DocGroupItem, 0, len(keep))
	for _, g := range groups {
		if !keep[g.ID] {
			continue
		}
		out = append(out, dto.DocGroupItem{
			ID: g.ID, PID: g.PID, Title: g.Title, Type: g.Type,
			Priority: g.Priority, DocCount: counts[g.ID],
		})
	}
	return out, ungrouped, nil
}

// DeleteGroup 删除分组。
func (s *Service) DeleteGroup(ctx context.Context, userID uint64, typ int8, id uint64) error {
	g, err := s.repo.GetGroup(ctx, id)
	if err != nil {
		return err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, g.ProjectID, model.PermDelete); err != nil {
		return err
	}
	// 分组变量先删并逐条写删除流水，再删分组：与同步删除路径一致（变量在前、分组在后），
	// 且整个删除在同一事务里完成——分组删成功而变量漏删会留下永远解析不到的孤儿变量。
	return s.repo.Transaction(ctx, func(tx *repository.Repository) error {
		vars, err := tx.ListVariables(ctx, repository.VariableFilter{
			ProjectID: g.ProjectID, Scope: model.VarScopeFolder, GroupID: g.ID,
		})
		if err != nil {
			return err
		}
		for _, v := range vars {
			if err := tx.DeleteVariableCascade(ctx, v.ID); err != nil {
				return err
			}
			if v.ExtUID == "" {
				continue
			}
			if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeVariable, v.ExtUID, g.ProjectID, v.ID, model.SyncOpDelete, userID, "web"); err != nil {
				return err
			}
		}
		if err := tx.DeleteGroup(ctx, id); err != nil {
			return err
		}
		if g.ExtUID == "" {
			return nil
		}
		_, err = s.appendChangeTx(ctx, tx, model.SyncTypeGroup, g.ExtUID, g.ProjectID, g.ID, model.SyncOpDelete, userID, "web")
		return err
	})
}

// ---- 接口文档 ----

// CreateApi 新建接口；应用字段映射后落库。
func (s *Service) CreateApi(ctx context.Context, userID uint64, typ int8, req dto.ApiCreateReq) (*model.Api, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, req.ProjectID, model.PermCreate); err != nil {
		return nil, err
	}
	if err := s.ensureGroupInProject(ctx, req.ProjectID, req.GroupID); err != nil {
		return nil, err
	}
	if err := s.ensureGroupInProject(ctx, req.ProjectID, req.GroupIDSecond); err != nil {
		return nil, err
	}
	if err := validateApiLifecycle(req.Status, req.Version); err != nil {
		return nil, err
	}
	a := apiFromCreate(req)
	applyApiLifecycle(a, nil)
	a.ExtUID = ensureExtUID("")
	s.applyFieldMapping(ctx, req.ProjectID, a)
	if err := s.repo.CreateApi(ctx, a); err != nil {
		return nil, err
	}
	cid := s.recordChange(model.SyncTypeAPI, a.ExtUID, a.ProjectID, a.ID, model.SyncOpUpsert, userID)
	// 回写内存对象：DB 里的 last_change_id 已由 SetLastChange 更新，但返回体用的是这个对象，
	// 不赋值会让调用方拿到 0（与 sync push 的处理保持一致）。
	a.LastChangeID = cid
	s.saveSnapshot(ctx, a.ProjectID, model.SnapshotEntityAPI, a.ID, cid, userID, model.SnapshotActionCreate, a)
	s.recordOp(ctx, req.ProjectID, userID, a.ID, model.LogObjectAPI, "create", "接口:"+a.ApiName)
	return a, nil
}

// UpdateApi 更新接口。
func (s *Service) UpdateApi(ctx context.Context, userID uint64, typ int8, req dto.ApiUpdateReq) (*model.Api, error) {
	a, err := s.repo.GetApi(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, a.ProjectID, model.PermUpdate); err != nil {
		return nil, err
	}
	// 目标分组必须属于接口所属项目（GroupID 为 0 表示未分组）。
	if err := s.ensureGroupInProject(ctx, a.ProjectID, req.GroupID); err != nil {
		return nil, err
	}
	if err := s.ensureGroupInProject(ctx, a.ProjectID, req.GroupIDSecond); err != nil {
		return nil, err
	}
	// 乐观锁：客户端载入后若他人已保存，则拒绝覆盖（未传 expected_update_time 时不做校验）。
	if err := ensureNotStale(req.ExpectedUpdateTime, a.UpdateTime, "接口"); err != nil {
		return nil, err
	}
	if err := validateApiLifecycle(req.Status, req.Version); err != nil {
		return nil, err
	}
	updated := apiFromCreate(req.ApiCreateReq)
	applyApiLifecycle(updated, a)
	if updated.Version == "" {
		updated.Version = a.Version
	}
	updated.ID = a.ID
	updated.BaseModel = a.BaseModel
	// 项目归属不可经更新接口更改：否则有权限 A 项目的成员可把接口改挂到 B 项目，造成越权迁移。
	updated.ProjectID = a.ProjectID
	updated.ExtUID = ensureExtUID(a.ExtUID)
	updated.LastChangeID = a.LastChangeID
	s.applyFieldMapping(ctx, a.ProjectID, updated)
	if err := s.repo.UpdateApi(ctx, updated); err != nil {
		return nil, err
	}
	cid := s.recordChange(model.SyncTypeAPI, updated.ExtUID, updated.ProjectID, updated.ID, model.SyncOpUpsert, userID)
	updated.LastChangeID = cid // 返回体带最新 revision（同 CreateApi）
	s.saveSnapshot(ctx, updated.ProjectID, model.SnapshotEntityAPI, updated.ID, cid, userID, model.SnapshotActionUpdate, updated)
	return updated, nil
}

// GetApi 接口详情。P0-1：需所属项目读权限（此前任意登录用户可按 id 枚举）。
func (s *Service) GetApi(ctx context.Context, userID uint64, userType int8, id uint64) (*model.Api, error) {
	a, err := s.repo.GetApi(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, userType, a.ProjectID, model.PermQuery); err != nil {
		return nil, err
	}
	return a, nil
}

// ListApis 分页查询接口。P0-1：需项目读权限。
func (s *Service) ListApis(ctx context.Context, userID uint64, userType int8, q dto.ApiListQuery) (page.Result[model.Api], error) {
	if err := s.ensureProjectPermission(ctx, userID, userType, q.ProjectID, model.PermQuery); err != nil {
		return page.Result[model.Api]{}, err
	}
	pq := page.Query{PageNum: q.PageNum, PageSize: q.PageSize}
	pq.Normalize()
	items, total, err := s.repo.ListApis(ctx, q.ProjectID, q.GroupID, q.Deleted, q.Status, q.Keyword, pq)
	if err != nil {
		return page.Result[model.Api]{}, err
	}
	return page.NewResult(items, total, pq), nil
}

// DeleteApi 软删除接口：同一事务内级联软删响应示例与请求级变量，并逐条写删除流水。
func (s *Service) DeleteApi(ctx context.Context, userID uint64, typ int8, id uint64) error {
	a, err := s.repo.GetApi(ctx, id)
	if err != nil {
		return err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, a.ProjectID, model.PermDelete); err != nil {
		return err
	}
	return s.repo.Transaction(ctx, func(tx *repository.Repository) error {
		samples, err := tx.ListApiReturnSamples(ctx, id)
		if err != nil {
			return err
		}
		for _, ex := range samples {
			if err := tx.DeleteApiReturnSample(ctx, ex.ID); err != nil {
				return err
			}
			if ex.ExtUID != "" {
				if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeExample, ex.ExtUID, a.ProjectID, ex.ID, model.SyncOpDelete, userID, "web"); err != nil {
					return err
				}
			}
		}
		vars, err := tx.ListVariables(ctx, repository.VariableFilter{ProjectID: a.ProjectID, Scope: model.VarScopeRequest, ApiID: id})
		if err != nil {
			return err
		}
		for _, v := range vars {
			if err := tx.DeleteVariableCascade(ctx, v.ID); err != nil {
				return err
			}
			if v.ExtUID != "" {
				if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeVariable, v.ExtUID, a.ProjectID, v.ID, model.SyncOpDelete, userID, "web"); err != nil {
					return err
				}
			}
		}
		if err := tx.DeleteApi(ctx, id); err != nil {
			return err
		}
		if a.ExtUID == "" {
			return nil
		}
		_, err = s.appendChangeTx(ctx, tx, model.SyncTypeAPI, a.ExtUID, a.ProjectID, a.ID, model.SyncOpDelete, userID, "web")
		return err
	})
}

// ---- 回收站（恢复 / 彻底删除）----

// batchMax 批量操作单次上限：与分页上限（200）对齐，防止一次请求把库打满。
const batchMax = 200

// normalizeIDs 去重并校验批量 id：非空、不超上限、不含 0。
func normalizeIDs(ids []uint64) ([]uint64, error) {
	if len(ids) == 0 {
		return nil, newBiz(errcode.CodeParamError, "缺少 id")
	}
	if len(ids) > batchMax {
		return nil, newBiz(errcode.CodeParamError, "单次最多处理 %d 条", batchMax)
	}
	seen := make(map[uint64]struct{}, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			return nil, newBiz(errcode.CodeParamError, "id 不能为 0")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// ensureAllPresent 校验请求的 id 全部命中；缺一即拒绝，避免「部分成功」难以对账。
func ensureAllPresent(want, have []uint64) error {
	if len(want) == len(have) {
		return nil
	}
	got := make(map[uint64]struct{}, len(have))
	for _, id := range have {
		got[id] = struct{}{}
	}
	for _, id := range want {
		if _, ok := got[id]; !ok {
			return newBiz(errcode.CodeParamError, "条目 %d 不存在", id)
		}
	}
	return nil
}

// ensureTrashed 校验条目确实在回收站，防止「彻底删除」误抹活数据。
func ensureTrashed[T any](items []T, isDeleted func(T) int8, name string) error {
	for _, it := range items {
		if isDeleted(it) != 1 {
			return newBiz(errcode.CodeParamError, "%s不在回收站，请先删除再彻底删除", name)
		}
	}
	return nil
}

// restoreAncestors 把条目所在分组中「已软删的祖先链」一并还原，返回还原的分组数。
// 不还原祖先会导致条目还原后仍挂在已删目录下而不可见；随分组被级联软删的分组变量
// 一并还原并按 upsert 广播（先分组后变量），否则分组回来了变量却永远缺失。
// 必须在调用方事务内执行：分组、变量与变更流水同生共死。
func (s *Service) restoreAncestors(ctx context.Context, tx *repository.Repository, userID uint64, projectIDs, groupIDs []uint64) (int64, error) {
	if len(groupIDs) == 0 {
		return 0, nil
	}
	groups, err := tx.GroupsByProjectsAny(ctx, projectIDs, -1)
	if err != nil {
		return 0, err
	}
	need := deletedGroupChain(groups, groupIDs)
	if len(need) == 0 {
		return 0, nil
	}
	n, err := tx.RestoreGroups(ctx, need)
	if err != nil {
		return 0, err
	}
	byID := make(map[uint64]model.Group, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	for _, id := range need {
		if g, ok := byID[id]; ok && g.ExtUID != "" && g.Type == model.GroupTypeAPI {
			if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeGroup, g.ExtUID, g.ProjectID, g.ID, model.SyncOpUpsert, userID, "web"); err != nil {
				return n, err
			}
		}
	}
	vars, err := tx.ListDeletedVariablesByGroups(ctx, need)
	if err != nil {
		return n, err
	}
	for _, v := range vars {
		if rerr := tx.RestoreVariable(ctx, v.ID); rerr != nil {
			log.Printf("restore group variable %d skipped: %v", v.ID, rerr)
			continue
		}
		if v.ExtUID != "" {
			if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeVariable, v.ExtUID, v.ProjectID, v.ID, model.SyncOpUpsert, userID, "web"); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// RestoreApis 从回收站恢复接口：需项目写权限，祖先分组与技术级联变量一并还原（单事务）。
func (s *Service) RestoreApis(ctx context.Context, userID uint64, typ int8, ids []uint64) (*dto.RestoreResult, error) {
	ids, err := normalizeIDs(ids)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ApisByIDsAny(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := make([]uint64, 0, len(items))
	for _, a := range items {
		found = append(found, a.ID)
	}
	if err := ensureAllPresent(ids, found); err != nil {
		return nil, err
	}
	projectIDs, groupIDs := collectParents(items, func(a model.Api) (uint64, uint64) { return a.ProjectID, a.GroupID })
	if err := s.ensureProjectsUpdate(ctx, userID, typ, projectIDs); err != nil {
		return nil, err
	}
	var out *dto.RestoreResult
	err = s.repo.Transaction(ctx, func(tx *repository.Repository) error {
		groups, err := s.restoreAncestors(ctx, tx, userID, projectIDs, groupIDs)
		if err != nil {
			return err
		}
		n, err := tx.RestoreApis(ctx, ids)
		if err != nil {
			return err
		}
		// 恢复按 upsert 广播：客户端 applyUpsert 会把 Deleted 置回 false，条目自然复活。
		for _, a := range items {
			if a.ExtUID == "" {
				continue
			}
			if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeAPI, a.ExtUID, a.ProjectID, a.ID, model.SyncOpUpsert, userID, "web"); err != nil {
				return err
			}
		}
		// 随接口被级联软删的请求级变量一并还原并广播（逐条跳过同名冲突）。
		rvars, err := tx.ListDeletedRequestVariablesByApis(ctx, ids)
		if err != nil {
			return err
		}
		for _, v := range rvars {
			if rerr := tx.RestoreVariable(ctx, v.ID); rerr != nil {
				log.Printf("restore request variable %d skipped: %v", v.ID, rerr)
				continue
			}
			if v.ExtUID != "" {
				if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeVariable, v.ExtUID, v.ProjectID, v.ID, model.SyncOpUpsert, userID, "web"); err != nil {
					return err
				}
			}
		}
		out = &dto.RestoreResult{Restored: n, Groups: groups}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PurgeApis 彻底删除接口：需项目删除权限，且仅允许处理回收站内的条目。
func (s *Service) PurgeApis(ctx context.Context, userID uint64, typ int8, ids []uint64) (*dto.PurgeResult, error) {
	ids, err := normalizeIDs(ids)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ApisByIDsAny(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := make([]uint64, 0, len(items))
	for _, a := range items {
		found = append(found, a.ID)
	}
	if err := ensureAllPresent(ids, found); err != nil {
		return nil, err
	}
	if err := ensureTrashed(items, func(a model.Api) int8 { return a.IsDeleted }, "接口"); err != nil {
		return nil, err
	}
	projectIDs, _ := collectParents(items, func(a model.Api) (uint64, uint64) { return a.ProjectID, a.GroupID })
	if err := s.ensureProjectsPerm(ctx, userID, typ, projectIDs, model.PermDelete); err != nil {
		return nil, err
	}
	n, err := s.repo.PurgeApis(ctx, ids)
	if err != nil {
		return nil, err
	}
	// 再广播一次 delete：覆盖「客户端尚未收到首次删除」的情况，重复消费是幂等的。
	for _, a := range items {
		s.recordChange(model.SyncTypeAPI, a.ExtUID, a.ProjectID, a.ID, model.SyncOpDelete, userID)
	}
	return &dto.PurgeResult{Purged: n}, nil
}

// collectParents 汇总条目所属的项目 id 与分组 id（去重）。
func collectParents[T any](items []T, pick func(T) (uint64, uint64)) ([]uint64, []uint64) {
	projects := make([]uint64, 0, len(items))
	groups := make([]uint64, 0, len(items))
	seen := map[uint64]struct{}{}
	for _, it := range items {
		pid, gid := pick(it)
		if _, ok := seen[pid]; !ok {
			seen[pid] = struct{}{}
			projects = append(projects, pid)
		}
		if gid > 0 {
			groups = append(groups, gid)
		}
	}
	return projects, groups
}

// ensureProjectsUpdate / ensureProjectsPerm 批量校验多个项目的权限（任一不通过即拒绝）。
func (s *Service) ensureProjectsUpdate(ctx context.Context, userID uint64, typ int8, projectIDs []uint64) error {
	return s.ensureProjectsPerm(ctx, userID, typ, projectIDs, model.PermUpdate)
}

func (s *Service) ensureProjectsPerm(ctx context.Context, userID uint64, typ int8, projectIDs []uint64, need int8) error {
	for _, pid := range projectIDs {
		if err := s.ensureProjectPermission(ctx, userID, typ, pid, need); err != nil {
			return err
		}
	}
	return nil
}

// deletedGroupChain 从 from 出发沿 p_id 向上收集「已删除」的分组 id（去重升序），用于恢复时补齐祖先链。
func deletedGroupChain(groups []model.Group, from []uint64) []uint64 {
	byID := make(map[uint64]model.Group, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	need := map[uint64]struct{}{}
	for _, id := range from {
		cur, guard := id, 0
		for cur != 0 && guard < 32 {
			g, ok := byID[cur]
			if !ok {
				break
			}
			if g.IsDeleted == 1 {
				need[g.ID] = struct{}{}
			}
			cur = g.PID
			guard++
		}
	}
	out := make([]uint64, 0, len(need))
	for id := range need {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// apiFromCreate 将 DTO 映射为实体（原始 JSON 存为文本列）。
func apiFromCreate(req dto.ApiCreateReq) *model.Api {
	return &model.Api{
		ProjectID: req.ProjectID, GroupID: req.GroupID, GroupIDSecond: req.GroupIDSecond,
		ApiName: req.ApiName, ProtocolType: req.ProtocolType, HttpMethodType: req.HttpMethodType,
		URL: req.URL, Description: req.Description, ObjectName: req.ObjectName,
		FunctionName: req.FunctionName, DevelopLanguage: req.DevelopLanguage, HttpReturnType: req.HttpReturnType,
		HttpRequestHeader: rawString(req.HttpRequestHeader), HttpRequestParams: rawString(req.HttpRequestParams),
		HttpReturnParams: rawString(req.HttpReturnParams), HttpReturnSample: rawString(req.HttpReturnSample),
		// 结构化列：DTO 传 JSON 值，落库统一成 JSON 文本（空=清空该列）。
		HttpRequestBodyForm: rawColumn(req.HttpRequestBodyForm), HttpRequestBodyDescs: rawColumn(req.HttpRequestBodyDescs),
		HttpRequestBodyFields: rawColumn(req.HttpRequestBodyFields), HttpAuth: rawColumn(req.HttpAuth),
		RequestSettings: rawColumn(req.RequestSettings), HttpScript: rawColumn(req.HttpScript),
		ScriptAsserts: rawColumn(req.ScriptAsserts),
		// 纯文本列。
		HttpRequestBodyType: req.HttpRequestBodyType, HttpRequestBody: req.HttpRequestBody,
		HttpRequestSummary: req.HttpRequestSummary, HttpReturnContentType: req.HttpReturnContentType,
		Status: req.Status, Version: strings.TrimSpace(req.Version), DeprecatedAt: req.DeprecatedAt,
	}
}

// validateApiLifecycle 校验接口生命周期字段；0 表示未提供（新建默认发布/更新保持原值）。
func validateApiLifecycle(status int8, version string) error {
	if status < 0 || status > model.ApiStatusDeprecated {
		return newBiz(errcode.CodeParamError, "接口状态取值非法")
	}
	if len(strings.TrimSpace(version)) > 50 {
		return newBiz(errcode.CodeParamError, "接口版本过长（最多 50 字符）")
	}
	return nil
}

// applyApiLifecycle 归一状态与废弃时间：新建默认已发布，更新时 0/空值保持原值。
func applyApiLifecycle(a *model.Api, prev *model.Api) {
	if a.Status == 0 {
		if prev != nil && prev.Status != 0 {
			a.Status = prev.Status
		} else {
			a.Status = model.ApiStatusPublished
		}
	}
	if a.Status != model.ApiStatusDeprecated {
		a.DeprecatedAt = nil
		return
	}
	if a.DeprecatedAt != nil {
		return
	}
	if prev != nil && prev.Status == model.ApiStatusDeprecated && prev.DeprecatedAt != nil {
		a.DeprecatedAt = prev.DeprecatedAt
		return
	}
	now := time.Now()
	a.DeprecatedAt = &now
}

// applyFieldMapping 依据项目字段字典回填返回参数的 type/description。
func (s *Service) applyFieldMapping(ctx context.Context, projectID uint64, a *model.Api) {
	if a.HttpReturnParams == "" {
		return
	}
	var params []map[string]any
	if err := json.Unmarshal([]byte(a.HttpReturnParams), &params); err != nil {
		return
	}
	changed := false
	for _, p := range params {
		field, _ := p["fieldName"].(string)
		if field == "" {
			continue
		}
		fm, err := s.repo.FieldMappingByField(ctx, projectID, field)
		if err != nil {
			continue
		}
		p["type"] = fm.Type
		if d, _ := p["description"].(string); d == "" {
			p["description"] = fm.Description
		}
		changed = true
	}
	if changed {
		if b, err := json.Marshal(params); err == nil {
			a.HttpReturnParams = string(b)
		}
	}
}

// rawString 将原始 JSON 转为字符串（空则返回空串）。
func rawString(r json.RawMessage) string { return string(r) }

// rawColumn 将 DTO 的结构化 JSON 值落成列文本：null/空白统一视为空串（清空该列），
// 其余原样保留 JSON 文本。
func rawColumn(r json.RawMessage) string {
	v := strings.TrimSpace(string(r))
	if v == "" || v == "null" {
		return ""
	}
	return v
}

// ---- 文档 ----

// CreateDoc 新建文档。
func (s *Service) CreateDoc(ctx context.Context, userID uint64, typ int8, req dto.DocCreateReq) (*model.Doc, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, req.ProjectID, model.PermCreate); err != nil {
		return nil, err
	}
	if err := s.ensureGroupInProject(ctx, req.ProjectID, req.GroupID); err != nil {
		return nil, err
	}
	d := &model.Doc{
		ProjectID: req.ProjectID, GroupID: req.GroupID, UserID: userID,
		Title: req.Title, Content: req.Content, Icon: req.Icon,
	}
	d.ExtUID = ensureExtUID("")
	if err := s.repo.CreateDoc(ctx, d); err != nil {
		return nil, err
	}
	cid := s.recordChange(model.SyncTypeDoc, d.ExtUID, d.ProjectID, d.ID, model.SyncOpUpsert, userID)
	d.LastChangeID = cid // 返回体带最新 revision（此前恒为 0，客户端据此算 base_rev 会失真）
	s.saveSnapshot(ctx, d.ProjectID, model.SnapshotEntityDoc, d.ID, cid, userID, model.SnapshotActionCreate, d)
	s.recordOp(ctx, req.ProjectID, userID, d.ID, model.LogObjectDoc, "create", "文档:"+d.Title)
	return d, nil
}

// UpdateDoc 更新文档。
func (s *Service) UpdateDoc(ctx context.Context, userID uint64, typ int8, req dto.DocUpdateReq) (*model.Doc, error) {
	d, err := s.repo.GetDoc(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, d.ProjectID, model.PermUpdate); err != nil {
		return nil, err
	}
	// 目标分组必须属于文档所属项目（GroupID 为 0 表示未分组）。
	if err := s.ensureGroupInProject(ctx, d.ProjectID, req.GroupID); err != nil {
		return nil, err
	}
	// 乐观锁：与接口保存一致（未传 expected_update_time 时不做校验）。
	if err := ensureNotStale(req.ExpectedUpdateTime, d.UpdateTime, "文档"); err != nil {
		return nil, err
	}
	if req.Title != "" {
		d.Title = req.Title
	}
	d.Content = req.Content
	d.GroupID = req.GroupID
	d.IsTop = req.IsTop
	// 图标以请求值为准：空串表示清除图标。
	d.Icon = req.Icon
	d.ExtUID = ensureExtUID(d.ExtUID)
	if err := s.repo.UpdateDoc(ctx, d); err != nil {
		return nil, err
	}
	cid := s.recordChange(model.SyncTypeDoc, d.ExtUID, d.ProjectID, d.ID, model.SyncOpUpsert, userID)
	d.LastChangeID = cid // 返回体带最新 revision（同 CreateDoc）
	s.saveSnapshot(ctx, d.ProjectID, model.SnapshotEntityDoc, d.ID, cid, userID, model.SnapshotActionUpdate, d)
	return d, nil
}

// GetDoc 文档详情（浏览数 +1）。P0-1：需所属项目读权限。
func (s *Service) GetDoc(ctx context.Context, userID uint64, userType int8, id uint64) (*model.Doc, error) {
	d, err := s.repo.GetDoc(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, userType, d.ProjectID, model.PermQuery); err != nil {
		return nil, err
	}
	_ = s.repo.IncrDocView(ctx, id)
	d.ViewCount++
	return d, nil
}

// ListDocs 分页查询文档。deleted=1 查回收站。P0-1：需项目读权限。
func (s *Service) ListDocs(ctx context.Context, userID uint64, userType int8, projectID, groupID uint64, keyword string, deleted int8, q page.Query) (page.Result[model.Doc], error) {
	if err := s.ensureProjectPermission(ctx, userID, userType, projectID, model.PermQuery); err != nil {
		return page.Result[model.Doc]{}, err
	}
	q.Normalize()
	items, total, err := s.repo.ListDocs(ctx, projectID, groupID, keyword, deleted, q)
	if err != nil {
		return page.Result[model.Doc]{}, err
	}
	return page.NewResult(items, total, q), nil
}

// DeleteDoc 软删除文档。
func (s *Service) DeleteDoc(ctx context.Context, userID uint64, typ int8, id uint64) error {
	d, err := s.repo.GetDoc(ctx, id)
	if err != nil {
		return err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, d.ProjectID, model.PermDelete); err != nil {
		return err
	}
	if err := s.repo.DeleteDoc(ctx, id); err != nil {
		return err
	}
	s.recordChange(model.SyncTypeDoc, d.ExtUID, d.ProjectID, d.ID, model.SyncOpDelete, userID)
	return nil
}

// RestoreDocs 从回收站恢复文档：需项目写权限，祖先分组一并还原（单事务）。
func (s *Service) RestoreDocs(ctx context.Context, userID uint64, typ int8, ids []uint64) (*dto.RestoreResult, error) {
	ids, err := normalizeIDs(ids)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.DocsByIDsAny(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := make([]uint64, 0, len(items))
	for _, d := range items {
		found = append(found, d.ID)
	}
	if err := ensureAllPresent(ids, found); err != nil {
		return nil, err
	}
	projectIDs, groupIDs := collectParents(items, func(d model.Doc) (uint64, uint64) { return d.ProjectID, d.GroupID })
	if err := s.ensureProjectsUpdate(ctx, userID, typ, projectIDs); err != nil {
		return nil, err
	}
	var out *dto.RestoreResult
	err = s.repo.Transaction(ctx, func(tx *repository.Repository) error {
		groups, err := s.restoreAncestors(ctx, tx, userID, projectIDs, groupIDs)
		if err != nil {
			return err
		}
		n, err := tx.RestoreDocs(ctx, ids)
		if err != nil {
			return err
		}
		for _, d := range items {
			if d.ExtUID == "" {
				continue
			}
			if _, err := s.appendChangeTx(ctx, tx, model.SyncTypeDoc, d.ExtUID, d.ProjectID, d.ID, model.SyncOpUpsert, userID, "web"); err != nil {
				return err
			}
		}
		out = &dto.RestoreResult{Restored: n, Groups: groups}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PurgeDocs 彻底删除文档：需项目删除权限，且仅允许处理回收站内的条目。
func (s *Service) PurgeDocs(ctx context.Context, userID uint64, typ int8, ids []uint64) (*dto.PurgeResult, error) {
	ids, err := normalizeIDs(ids)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.DocsByIDsAny(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := make([]uint64, 0, len(items))
	for _, d := range items {
		found = append(found, d.ID)
	}
	if err := ensureAllPresent(ids, found); err != nil {
		return nil, err
	}
	if err := ensureTrashed(items, func(d model.Doc) int8 { return d.IsDeleted }, "文档"); err != nil {
		return nil, err
	}
	projectIDs, _ := collectParents(items, func(d model.Doc) (uint64, uint64) { return d.ProjectID, d.GroupID })
	if err := s.ensureProjectsPerm(ctx, userID, typ, projectIDs, model.PermDelete); err != nil {
		return nil, err
	}
	n, err := s.repo.PurgeDocs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, d := range items {
		s.recordChange(model.SyncTypeDoc, d.ExtUID, d.ProjectID, d.ID, model.SyncOpDelete, userID)
	}
	return &dto.PurgeResult{Purged: n}, nil
}

// LikeDoc 点赞。
func (s *Service) LikeDoc(ctx context.Context, userID uint64, typ int8, id uint64) error {
	d, err := s.repo.GetDoc(ctx, id)
	if err != nil {
		return err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, d.ProjectID, model.PermQuery); err != nil {
		return err
	}
	return s.repo.IncrDocLike(ctx, id)
}

// ---- 拖拽排序 ----

// SortNodes 批量保存拖拽后的顺序：分组改 p_id/priority；接口、文档改 group_id/priority。
func (s *Service) SortNodes(ctx context.Context, userID uint64, typ int8, req dto.SortReq) error {
	if err := s.ensureProjectPermission(ctx, userID, typ, req.ProjectID, model.PermUpdate); err != nil {
		return err
	}
	for _, it := range req.Items {
		if err := s.sortNode(ctx, userID, req, it); err != nil {
			return err
		}
	}
	return nil
}

// sortNode 依据 kind 落库单个节点的新父级与同级顺序。
//
// 为什么每种类型都要 recordChange：拖拽改的不只是「顺序」，还有**归属**
// （api/doc 的 group_id、group 的 p_id）。这些字段都在同步载荷里
// （group_uid / parent_uid / priority / doc_seq），不记流水就等于「Web 端挪动了、
// 客户端永远不知道」—— 而 Web 是这类操作的唯一入口（客户端没有跨目录拖拽到服务端的路径）。
func (s *Service) sortNode(ctx context.Context, userID uint64, req dto.SortReq, it dto.SortItem) error {
	// 混排模式（Kind=mixed）下每条自带类型；单类型请求沿用 req.Kind（旧前端不带 Kind）。
	kind := it.Kind
	if kind == "" {
		kind = req.Kind
	}
	if kind == "mixed" {
		return newBiz(errcode.CodeParamError, "混排排序必须逐条指定类型")
	}
	switch kind {
	case "group":
		g, err := s.sortGroup(ctx, req.ProjectID, it)
		if err != nil {
			return err
		}
		s.recordChange(model.SyncTypeGroup, g.ExtUID, req.ProjectID, g.ID, model.SyncOpUpsert, userID)
		return nil
	case "api":
		a, err := s.repo.GetApi(ctx, it.ID)
		if err != nil {
			return err
		}
		if a.ProjectID != req.ProjectID {
			return newBiz(errcode.CodeParamError, "接口不属于该项目")
		}
		if err := s.ensureGroupInProject(ctx, req.ProjectID, it.ParentID); err != nil {
			return err
		}
		if err := s.repo.UpdateApiSort(ctx, it.ID, it.ParentID, it.Priority); err != nil {
			return err
		}
		s.recordChange(model.SyncTypeAPI, a.ExtUID, req.ProjectID, a.ID, model.SyncOpUpsert, userID)
		return nil
	case "doc":
		d, err := s.repo.GetDoc(ctx, it.ID)
		if err != nil {
			return err
		}
		if d.ProjectID != req.ProjectID {
			return newBiz(errcode.CodeParamError, "文档不属于该项目")
		}
		if err := s.ensureGroupInProject(ctx, req.ProjectID, it.ParentID); err != nil {
			return err
		}
		if err := s.repo.UpdateDocSort(ctx, it.ID, it.ParentID, it.Priority); err != nil {
			return err
		}
		s.recordChange(model.SyncTypeDoc, d.ExtUID, req.ProjectID, d.ID, model.SyncOpUpsert, userID)
		return nil
	default:
		return newBiz(errcode.CodeParamError, "未知排序类型")
	}
}

// sortGroup 移动/排序分组；禁止挂到自身或后代下，避免成环。返回被移动的分组（供调用方记变更流水）。
func (s *Service) sortGroup(ctx context.Context, projectID uint64, it dto.SortItem) (*model.Group, error) {
	g, err := s.repo.GetGroup(ctx, it.ID)
	if err != nil {
		return nil, err
	}
	if g.ProjectID != projectID {
		return nil, newBiz(errcode.CodeParamError, "分组不属于该项目")
	}
	if err := s.ensureGroupInProject(ctx, projectID, it.ParentID); err != nil {
		return nil, err
	}
	cyclic, err := s.groupMoveCyclic(ctx, it.ID, it.ParentID)
	if err != nil {
		return nil, err
	}
	if cyclic {
		return nil, newBiz(errcode.CodeParamError, "不能把分组移动到其自身或子分组下")
	}
	if err := s.repo.UpdateGroupSort(ctx, it.ID, it.ParentID, it.Priority); err != nil {
		return nil, err
	}
	return g, nil
}

// groupMoveCyclic 判断把 id 挂到 parentID 下是否成环（parentID 为 id 自身或其后代）。
//
// 审核 H-4：以前无访问集合也无深度上限，库里一旦已有环就永久循环、每轮一条 SQL；
// 且把数据库错误也当成「父级不存在」。现在：visited 防重复节点、深度上限保守拒绝、
// 仅 ErrNotFound 视为到达根，其余错误向上传播。
func (s *Service) groupMoveCyclic(ctx context.Context, id, parentID uint64) (bool, error) {
	visited := make(map[uint64]struct{}, 16)
	for pid := parentID; pid > 0; {
		if pid == id {
			return true, nil
		}
		if _, seen := visited[pid]; seen {
			return true, nil // 链上已有环：保守判定为成环
		}
		visited[pid] = struct{}{}
		if len(visited) > 64 {
			return true, nil // 异常深链：保守拒绝，避免打库
		}
		g, err := s.repo.GetGroup(ctx, pid)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return false, nil // 父级已到根（不存在）：无环
			}
			return false, err // 数据库错误必须上报，不能静默当成无环
		}
		pid = g.PID
	}
	return false, nil
}

// ---- 字段映射 ----

// CreateFieldMapping 新建字段映射。
func (s *Service) CreateFieldMapping(ctx context.Context, userID uint64, typ int8, req dto.FieldMappingReq) (*model.FieldMapping, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, req.ProjectID, model.PermCreate); err != nil {
		return nil, err
	}
	if _, err := s.repo.FieldMappingByField(ctx, req.ProjectID, req.Field); err == nil {
		return nil, newBiz(errcode.CodeFailed, "字段重复")
	}
	fm := &model.FieldMapping{ProjectID: req.ProjectID, ExtUID: ensureExtUID(""), Field: req.Field, Type: req.Type, Description: req.Description}
	if err := s.repo.CreateFieldMapping(ctx, fm); err != nil {
		return nil, err
	}
	s.recordChange(model.SyncTypeFieldMapping, fm.ExtUID, fm.ProjectID, fm.ID, model.SyncOpUpsert, userID)
	return fm, nil
}

// ListFieldMappings 列出项目字段映射。P0-1：需项目读权限。
func (s *Service) ListFieldMappings(ctx context.Context, userID uint64, userType int8, projectID uint64) ([]model.FieldMapping, error) {
	if err := s.ensureProjectPermission(ctx, userID, userType, projectID, model.PermQuery); err != nil {
		return nil, err
	}
	return s.repo.ListFieldMappings(ctx, projectID)
}

// UpdateFieldMapping 更新字段映射。
func (s *Service) UpdateFieldMapping(ctx context.Context, userID uint64, typ int8, req dto.FieldMappingReq) (*model.FieldMapping, error) {
	fm, err := s.repo.GetFieldMapping(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, fm.ProjectID, model.PermUpdate); err != nil {
		return nil, err
	}
	fm.ExtUID = ensureExtUID(fm.ExtUID)
	fm.Field, fm.Type, fm.Description = req.Field, req.Type, req.Description
	if err := s.repo.UpdateFieldMapping(ctx, fm); err != nil {
		return nil, err
	}
	s.recordChange(model.SyncTypeFieldMapping, fm.ExtUID, fm.ProjectID, fm.ID, model.SyncOpUpsert, userID)
	return fm, nil
}

// DeleteFieldMapping 删除字段映射。
func (s *Service) DeleteFieldMapping(ctx context.Context, userID uint64, typ int8, id uint64) error {
	fm, err := s.repo.GetFieldMapping(ctx, id)
	if err != nil {
		return err
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, fm.ProjectID, model.PermDelete); err != nil {
		return err
	}
	if err := s.repo.DeleteFieldMapping(ctx, id); err != nil {
		return err
	}
	s.recordChange(model.SyncTypeFieldMapping, fm.ExtUID, fm.ProjectID, fm.ID, model.SyncOpDelete, userID)
	return nil
}

// 保证 repository 被引用（避免后续重构误删依赖）。
var _ = repository.ErrNotFound
