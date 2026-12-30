package service

// 变量解析与汇总（P2-14：从 variable.go 拆出）。
// 优先级：请求级 > 分组级（近者优先）> 项目级(通用) > 项目级(当前环境)，见 variable_view.go varRank。

import (
	"context"
	"errors"
	"sort"

	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/repository"

	"github.com/leihenshang/api-doc-go-share/varx"
)

// ResolveVariables 解析接口可见变量表：同名只保留最高优先级的一条，敏感值掩码。
func (s *Service) ResolveVariables(ctx context.Context, userID uint64, typ int8, projectID, apiID, envID uint64) ([]ResolveItem, error) {
	if projectID == 0 {
		return nil, newBiz(errcode.CodeParamError, "缺少 project_id")
	}
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return nil, err
	}
	// 指定接口/环境时必须属于本项目：否则 VariablesForResolve 的请求级变量分支会按
	// api_id 命中其它项目的请求变量（跨项目泄漏），env_id 也不该跨项目解析。
	if apiID > 0 {
		a, err := s.repo.GetApi(ctx, apiID)
		if err != nil {
			return nil, err
		}
		if a.ProjectID != projectID {
			return nil, newBiz(errcode.CodeParamError, "接口不属于该项目")
		}
	}
	if envID > 0 {
		env, err := s.repo.GetVariableEnv(ctx, envID)
		if err != nil {
			return nil, err
		}
		if env.ProjectID != projectID {
			return nil, newBiz(errcode.CodeParamError, "环境不属于该项目")
		}
	}

	vars, err := s.repo.VariablesForResolve(ctx, projectID, apiID)
	if err != nil {
		return nil, err
	}
	folderDepth, err := s.folderDepthForAPI(ctx, projectID, apiID)
	if err != nil {
		return nil, err
	}
	best := map[string]resolvedVar{}
	for _, v := range vars {
		rank, ok := varRank(v, envID, folderDepth)
		if !ok {
			continue
		}
		if cur, exists := best[v.Name]; !exists || rank < cur.rank {
			best[v.Name] = resolvedVar{v: v, rank: rank}
		}
	}
	names := make([]string, 0, len(best))
	for name := range best {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ResolveItem, 0, len(names))
	for _, name := range names {
		hit := best[name]
		out = append(out, ResolveItem{VarView: maskVariable(hit.v), Source: varSourceOf(hit.v)})
	}
	return out, nil
}

// SummarizeVariables 批量统计接口的变量使用情况（接口列表徽标）。
// defined = 该接口的请求变量名；undefined = 接口文本中引用但四层都未命中的变量名。
func (s *Service) SummarizeVariables(ctx context.Context, userID uint64, typ int8, projectID, envID uint64, apiIDs []uint64) (map[uint64]VarSummary, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return nil, err
	}
	out := map[uint64]VarSummary{}
	if projectID == 0 {
		return nil, newBiz(errcode.CodeParamError, "缺少 project_id")
	}
	if len(apiIDs) == 0 {
		return nil, newBiz(errcode.CodeParamError, "缺少 api_ids")
	}
	if len(apiIDs) > maxSummaryApiIDs {
		return nil, newBiz(errcode.CodeParamError, "单次最多查询 %d 个接口，请分批请求", maxSummaryApiIDs)
	}
	apis, err := s.repo.ApisByIDs(ctx, projectID, apiIDs)
	if err != nil {
		return nil, err
	}
	vars, err := s.repo.VariablesForApis(ctx, projectID, apiIDs)
	if err != nil {
		return nil, err
	}
	groups, err := s.repo.ListGroups(ctx, projectID, -1)
	if err != nil {
		return nil, err
	}
	// 共享层：项目级对所有接口一致；分组级只对该接口所在分组的祖先链生效；请求级按接口归组。
	shared := map[string]struct{}{}
	byGroup := map[uint64]map[string]struct{}{}
	byAPI := map[uint64]map[string]struct{}{}
	for _, v := range vars {
		if v.Enabled != model.VarEnabled {
			continue
		}
		if v.Scope == model.VarScopeRequest {
			if byAPI[v.ApiID] == nil {
				byAPI[v.ApiID] = map[string]struct{}{}
			}
			byAPI[v.ApiID][v.Name] = struct{}{}
			continue
		}
		if v.Scope == model.VarScopeFolder {
			if byGroup[v.GroupID] == nil {
				byGroup[v.GroupID] = map[string]struct{}{}
			}
			byGroup[v.GroupID][v.Name] = struct{}{}
			continue
		}
		if _, ok := varRank(v, envID, nil); ok {
			shared[v.Name] = struct{}{}
		}
	}
	for _, a := range apis {
		reqVars := byAPI[a.ID]
		depth := folderChainDepth(groups, a.GroupID)
		defined := make([]string, 0, len(reqVars))
		for name := range reqVars {
			defined = append(defined, name)
		}
		sort.Strings(defined)
		undefined := make([]string, 0)
		for _, name := range apiVarNames(&a) {
			if _, ok := reqVars[name]; ok {
				continue
			}
			if _, ok := shared[name]; ok {
				continue
			}
			if folderVarCovers(byGroup, depth, name) {
				continue
			}
			undefined = append(undefined, name)
		}
		out[a.ID] = VarSummary{
			Defined:        defined,
			Undefined:      undefined,
			RequestCount:   len(defined),
			UndefinedCount: len(undefined),
		}
	}
	return out, nil
}

// resolveTable 返回该接口在当前环境下同名**最高优先级**的变量（保留原文，含敏感值）。
// 审核 C-1：includeSecret 控制是否把明文 secret（is_secret=1）装进渲染表——
//   - code.go（cURL/代码片段）传 true：调用前已有 canRevealValues 门禁 + resolve=1 写审计；
//   - mock 路径传 false：免鉴权端点不得泄出明文机密，占位符保持原样。
//
// 指定 envID 时必须属于 projectID：否则会按其它项目的环境规则解析本项目变量，
// 造成环境串用（与 ResolveVariables 同口径校验）。
//
// 客户端加密的 secret（enc:v1: 前缀）一律跳过——服务端不解析密文，占位符保持原样。
func (s *Service) resolveTable(ctx context.Context, projectID, apiID, envID uint64, includeSecret bool) (map[string]model.Variable, error) {
	if envID > 0 && projectID > 0 {
		env, err := s.repo.GetVariableEnv(ctx, envID)
		if err != nil {
			return nil, err
		}
		if env.ProjectID != projectID {
			return nil, newBiz(errcode.CodeParamError, "环境不属于该项目")
		}
	}
	vars, err := s.repo.VariablesForResolve(ctx, projectID, apiID)
	if err != nil {
		return nil, err
	}
	folderDepth, err := s.folderDepthForAPI(ctx, projectID, apiID)
	if err != nil {
		return nil, err
	}
	best := map[string]resolvedVar{}
	for _, v := range vars {
		if isEncryptedValue(v.Value) {
			continue
		}
		if !includeSecret && v.IsSecret == 1 {
			continue // 免鉴权/低权限路径：明文 secret 不参与渲染
		}
		rank, ok := varRank(v, envID, folderDepth)
		if !ok {
			continue
		}
		if cur, exists := best[v.Name]; !exists || rank < cur.rank {
			best[v.Name] = resolvedVar{v: v, rank: rank}
		}
	}
	table := make(map[string]model.Variable, len(best))
	for name, hit := range best {
		table[name] = hit.v
	}
	return table, nil
}

// renderVars 把文本中的 {{name}} 替换为变量值：未定义保留占位符原文，空值替换为空串。
// table 为空时原样返回（resolve=false 的"保留占位符"模式，连内置变量也不渲染）。
// 表中保留敏感值原文：渲染结果只在服务端使用（cURL/代码片段），单条变量明文不对外回传。
func renderVars(text string, table map[string]model.Variable) string {
	if text == "" || len(table) == 0 {
		return text
	}
	vars := make([]varx.Var, 0, len(table))
	for _, v := range table {
		// 表内已按优先级去重，统一按请求级参与即可保持唯一胜出者。
		sv := toShareVar(v)
		sv.Scope = varx.ScopeRequest
		vars = append(vars, sv)
	}
	out, _ := varx.Build(vars, 0).Resolve(text)
	return out
}

// referencedSecretVars 返回文本引用中命中敏感变量的变量名（去重保序），供导出审计。
func referencedSecretVars(texts []string, table map[string]model.Variable) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, text := range texts {
		for _, name := range collectVarNames(text) {
			hit, ok := table[name]
			if !ok || hit.IsSecret != model.VarSecret {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	return out
}

// folderChainDepth 返回某分组及其祖先分组的深度表：接口所在分组 depth=0，父分组 1，以此类推。
// 用于分组变量的「近者优先」排序；apiGroupID 为 0（接口未分组）时返回 nil。
func folderChainDepth(groups []model.Group, apiGroupID uint64) map[uint64]int {
	if apiGroupID == 0 {
		return nil
	}
	byID := make(map[uint64]model.Group, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	depth := map[uint64]int{}
	id := apiGroupID
	for d := 0; id != 0; d++ {
		g, ok := byID[id]
		if !ok {
			break
		}
		if _, dup := depth[id]; dup {
			break
		}
		depth[id] = d
		id = g.PID
	}
	if len(depth) == 0 {
		return nil
	}
	return depth
}

// folderDepthForAPI 读接口所属分组，返回其祖先链深度表。
func (s *Service) folderDepthForAPI(ctx context.Context, projectID, apiID uint64) (map[uint64]int, error) {
	if projectID == 0 || apiID == 0 {
		return nil, nil
	}
	a, err := s.repo.GetApi(ctx, apiID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if a == nil || a.GroupID == 0 {
		return nil, nil
	}
	groups, err := s.repo.ListGroups(ctx, projectID, -1)
	if err != nil {
		return nil, err
	}
	return folderChainDepth(groups, a.GroupID), nil
}

// folderVarCovers 判断分组变量名是否被接口的某个祖先分组覆盖（摘要统计用）。
func folderVarCovers(byGroup map[uint64]map[string]struct{}, depth map[uint64]int, name string) bool {
	for gid := range depth {
		if names := byGroup[gid]; names != nil {
			if _, ok := names[name]; ok {
				return true
			}
		}
	}
	return false
}
