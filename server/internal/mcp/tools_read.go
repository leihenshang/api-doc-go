package mcp

import (
	"context"

	"apidoc/internal/dto"
	"apidoc/internal/pkg/page"
)

// readTools 只读工具：列表/详情/搜索/导出，全部以调用者身份走 service 权限校验。
func (t *Toolset) readTools() []Tool {
	return []Tool{
		// ---- 项目 ----
		readTool("list_projects", "列出项目",
			"列出当前用户可访问的项目（管理员可见全部，普通用户仅参与的项目）。支持分页。",
			schema(map[string]any{
				"page_num":  prop("number", "页码，默认 1"),
				"page_size": prop("number", "每页条数，默认 20，上限 200"),
			}),
			t.listProjects,
		),
		readTool("get_project", "读取项目详情",
			"读取单个项目详情；非项目成员会被拒绝。",
			schema(map[string]any{"project_id": prop("number", "项目 id")}, "project_id"),
			t.getProject,
		),
		readTool("check_project_access", "查看我在项目的访问级别",
			"返回当前用户在该项目的权限位（1 查询 / 2 创建 / 4 更新 / 8 删除；15 为全权限，1 为只读，0 为非成员），仅反映调用者自身。",
			schema(map[string]any{"project_id": prop("number", "项目 id")}, "project_id"),
			t.getMyPermission,
		),
		readTool("list_project_members", "列出项目成员",
			"列出项目成员及各自权限位；需项目读权限。",
			schema(map[string]any{"project_id": prop("number", "项目 id")}, "project_id"),
			t.listMembers,
		),

		// ---- 分组 ----
		readTool("list_groups", "列出分组",
			"列出项目下的分组（可按类型过滤：0 未分类 / 1 接口目录 / 2 项目目录 / 3 文档目录，不传为全部）。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"type":       prop("number", "分组类型；留空为全部"),
			}, "project_id"),
			t.listGroups,
		),
		readTool("list_doc_groups", "列出文档分组树",
			"列出项目下含文档的分组及其祖先链，带每组的文档数。",
			schema(map[string]any{"project_id": prop("number", "项目 id")}, "project_id"),
			t.listDocGroups,
		),

		// ---- 接口 ----
		readTool("list_apis", "列出接口",
			"分页列出项目下的接口文档，可按分组、状态（1 草稿 / 2 已发布 / 3 已废弃）、关键词过滤，deleted=1 查回收站。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"group_id":   prop("number", "分组 id；留空为全部"),
				"status":     prop("number", "生命周期状态；留空为全部"),
				"keyword":    prop("string", "按接口名/URL 前缀过滤"),
				"deleted":    prop("boolean", "是否查询回收站，默认 false"),
				"page_num":   prop("number", "页码，默认 1"),
				"page_size":  prop("number", "每页条数，默认 20，上限 200"),
			}, "project_id"),
			t.listApis,
		),
		readTool("get_api", "读取接口详情",
			"读取单个接口的完整定义（URL、请求头、参数、请求体、响应等）；非项目成员不可读。",
			schema(map[string]any{"api_id": prop("number", "接口 id")}, "api_id"),
			t.getApi,
		),
		readTool("export_openapi", "导出 OpenAPI",
			"把项目（可选限定分组）的已发布接口导出为 OpenAPI 3.0 文档（JSON 对象）。草稿与已废弃接口不进导出。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"group_id":   prop("number", "分组 id；留空为整个项目"),
			}, "project_id"),
			t.exportOpenAPI,
		),

		// ---- 文档 ----
		readTool("list_docs", "列出文档",
			"分页列出项目下的 Markdown 文档，可按分组、标题前缀关键词过滤，deleted=1 查回收站。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"group_id":   prop("number", "分组 id；留空为全部"),
				"keyword":    prop("string", "按标题前缀过滤"),
				"deleted":    prop("boolean", "是否查询回收站，默认 false"),
				"page_num":   prop("number", "页码，默认 1"),
				"page_size":  prop("number", "每页条数，默认 20，上限 200"),
			}, "project_id"),
			t.listDocs,
		),
		readTool("get_doc", "读取文档",
			"读取单个文档的标题与 Markdown 正文；非项目成员不可读。",
			schema(map[string]any{"doc_id": prop("number", "文档 id")}, "doc_id"),
			t.getDoc,
		),

		// ---- 变量 / 环境 ----
		readTool("list_variable_envs", "列出环境",
			"列出项目下的变量环境（默认环境优先）。",
			schema(map[string]any{"project_id": prop("number", "项目 id")}, "project_id"),
			t.listVariableEnvs,
		),
		readTool("list_variables", "列出变量",
			"列出项目下的变量（请求级/项目级/分组级），敏感值只返回掩码。支持按作用域、接口、环境、分组、关键词过滤。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"scope":      prop("number", "作用域：1 请求级 / 2 项目级 / 3 分组级；留空为全部"),
				"api_id":     prop("number", "按接口过滤"),
				"env_id":     prop("number", "按环境过滤"),
				"group_id":   prop("number", "按分组过滤"),
				"keyword":    prop("string", "按名称/描述过滤"),
			}, "project_id"),
			t.listVariables,
		),
		readTool("resolve_variables", "解析接口变量",
			"按优先级解析某个接口在当前环境下的有效变量表（同名取最高优先级），敏感值只返回掩码。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"api_id":     prop("number", "接口 id；留空为项目级视图"),
				"env_id":     prop("number", "环境 id；留空按通用变量"),
			}, "project_id"),
			t.resolveVariables,
		),

		// ---- 字段映射 ----
		readTool("list_field_mappings", "列出字段映射",
			"列出项目的字段字典（返回参数自动回填的类型与说明）。",
			schema(map[string]any{"project_id": prop("number", "项目 id")}, "project_id"),
			t.listFieldMappings,
		),

		// ---- 搜索 ----
		readTool("search", "全局搜索",
			"在调用者可见的范围内搜索项目 / 接口 / 文档（文档含正文）。管理员范围全量，普通用户仅参与项目。",
			schema(map[string]any{
				"keyword": prop("string", "搜索词"),
				"limit":   prop("number", "每组返回上限，默认 10，上限 50"),
			}, "keyword"),
			t.search,
		),
	}
}

// ---- 读取实现 ----

func (t *Toolset) listProjects(ctx context.Context, args map[string]any) (string, error) {
	q := page.Query{
		PageNum:  int(argIntDefault(args, "page_num", 1)),
		PageSize: int(argIntDefault(args, "page_size", 20)),
	}
	res, err := t.svc.ListProjectsForMCP(ctx, t.id.userID, t.id.typ, q)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"total": res.Total, "items": res.Items})
}

func (t *Toolset) getProject(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	p, err := t.svc.GetProject(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(p)
}

func (t *Toolset) getMyPermission(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	return jsonText(map[string]any{
		"project_id": id,
		"permission": t.svc.MyPermission(ctx, t.id.userID, t.id.typ, id),
	})
}

func (t *Toolset) listMembers(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	items, err := t.svc.ListMembers(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(items)
}

func (t *Toolset) listGroups(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	typ := int8(argIntDefault(args, "type", -1))
	items, err := t.svc.ListGroups(ctx, t.id.userID, t.id.typ, pid, typ)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(items)
}

func (t *Toolset) listDocGroups(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	groups, ungrouped, err := t.svc.ListDocGroups(ctx, t.id.userID, t.id.typ, pid)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"groups": groups, "ungrouped": ungrouped})
}

func (t *Toolset) listApis(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	q := dto.ApiListQuery{
		ProjectID: pid,
		GroupID:   uint64(argIntDefault(args, "group_id", 0)),
		Status:    int8(argIntDefault(args, "status", 0)),
		Keyword:   argString(args, "keyword"),
		PageNum:   int(argIntDefault(args, "page_num", 1)),
		PageSize:  int(argIntDefault(args, "page_size", 20)),
	}
	if deleted, ok := argBool(args, "deleted"); ok && deleted {
		q.Deleted = 1
	}
	res, err := t.svc.ListApis(ctx, t.id.userID, t.id.typ, q)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(res)
}

func (t *Toolset) getApi(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "api_id")
	if err != nil {
		return "", err
	}
	a, err := t.svc.GetApi(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(a)
}

func (t *Toolset) exportOpenAPI(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	doc, err := t.svc.OpenAPIExport(ctx, t.id.userID, t.id.typ, pid, uint64(argIntDefault(args, "group_id", 0)))
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(doc)
}

func (t *Toolset) listDocs(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	deleted := int8(0)
	if v, ok := argBool(args, "deleted"); ok && v {
		deleted = 1
	}
	q := page.Query{
		PageNum:  int(argIntDefault(args, "page_num", 1)),
		PageSize: int(argIntDefault(args, "page_size", 20)),
	}
	res, err := t.svc.ListDocs(ctx, t.id.userID, t.id.typ, pid,
		uint64(argIntDefault(args, "group_id", 0)), argString(args, "keyword"), deleted, q)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(res)
}

func (t *Toolset) getDoc(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "doc_id")
	if err != nil {
		return "", err
	}
	d, err := t.svc.GetDoc(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(d)
}

func (t *Toolset) listVariableEnvs(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	items, err := t.svc.ListVariableEnvs(ctx, t.id.userID, t.id.typ, pid)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(items)
}

func (t *Toolset) listVariables(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	q := dto.VariableListQuery{
		ProjectID: pid,
		Scope:     int8(argIntDefault(args, "scope", 0)),
		ApiID:     uint64(argIntDefault(args, "api_id", 0)),
		GroupID:   uint64(argIntDefault(args, "group_id", 0)),
		Keyword:   argString(args, "keyword"),
	}
	if v, ok := argInt(args, "env_id"); ok {
		envID := uint64(v)
		q.EnvID = &envID
	}
	// withValue 恒为 false：MCP 不下发明文敏感值，只有掩码视图（与 REST 列表默认一致）。
	items, err := t.svc.ListVariables(ctx, t.id.userID, t.id.typ, q, false)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(items)
}

func (t *Toolset) resolveVariables(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	items, err := t.svc.ResolveVariables(ctx, t.id.userID, t.id.typ, pid,
		uint64(argIntDefault(args, "api_id", 0)), uint64(argIntDefault(args, "env_id", 0)))
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(items)
}

func (t *Toolset) listFieldMappings(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	items, err := t.svc.ListFieldMappings(ctx, t.id.userID, t.id.typ, pid)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(items)
}

func (t *Toolset) search(ctx context.Context, args map[string]any) (string, error) {
	kw, err := argRequired(args, "keyword")
	if err != nil {
		return "", err
	}
	res, err := t.svc.SearchMCP(ctx, t.id.userID, t.id.typ, kw, int(argIntDefault(args, "limit", 0)))
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(res)
}

// argIntDefault 取整数参数，缺省返回 def。
func argIntDefault(args map[string]any, key string, def int64) int64 {
	if v, ok := argInt(args, key); ok {
		return v
	}
	return def
}
