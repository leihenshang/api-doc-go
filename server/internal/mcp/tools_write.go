package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

// writeTools 写入工具：每个工具都直接调用 service 层方法，由 service 用
// 调用者身份校验项目权限位（create/update/delete）；未授权时返回 FORBIDDEN。
func (t *Toolset) writeTools() []Tool {
	return []Tool{
		// ---- 项目 ----
		writeTool("create_project", "创建项目",
			"新建项目并把当前用户设为负责人。需要登录身份。",
			schema(map[string]any{
				"title":       prop("string", "项目名称（唯一）"),
				"description": prop("string", "项目描述"),
				"version":     prop("string", "版本"),
				"type":        prop("string", "项目类型"),
			}, "title"),
			t.createProject,
		),
		writeTool("update_project", "更新项目",
			"局部更新项目基本信息（只覆盖传入字段，未传字段保持不变）；需项目更新权限。",
			schema(map[string]any{
				"project_id":           prop("number", "项目 id"),
				"title":                prop("string", "新标题"),
				"description":          prop("string", "项目描述"),
				"version":              prop("string", "版本"),
				"type":                 prop("string", "类型"),
				"client_write_enabled": prop("boolean", "是否允许客户端写入"),
			}, "project_id"),
			t.updateProject,
		),

		// ---- 分组 ----
		writeTool("create_group", "创建分组",
			"在项目下新建分组（可嵌套，p_id 为父分组）；需项目创建权限。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"title":      prop("string", "分组标题"),
				"p_id":       prop("number", "父分组 id，0 为根"),
				"type":       prop("number", "分组类型：0 未分类 / 1 接口目录 / 2 项目目录 / 3 文档目录"),
				"priority":   prop("number", "排序值，越小越靠前"),
			}, "project_id", "title"),
			t.createGroup,
		),
		writeTool("update_group", "更新分组",
			"局部更新分组标题/父级/排序（只覆盖传入字段）；需项目更新权限。",
			schema(map[string]any{
				"group_id": prop("number", "分组 id"),
				"title":    prop("string", "新标题"),
				"p_id":     prop("number", "新父分组 id"),
				"priority": prop("number", "排序值"),
			}, "group_id"),
			t.updateGroup,
		),
		destructiveTool("delete_group", "删除分组",
			"删除分组（连同其分组级变量）；需项目删除权限。软删除，可在回收站恢复。",
			schema(map[string]any{"group_id": prop("number", "分组 id")}, "group_id"),
			t.deleteGroup,
		),

		// ---- 接口 ----
		writeTool("create_api", "创建接口",
			"在项目下新建接口文档；需项目创建权限。",
			schema(map[string]any{
				"project_id":           prop("number", "项目 id"),
				"api_name":             prop("string", "接口名称"),
				"group_id":             prop("number", "所属分组 id"),
				"http_method_type":     prop("string", "HTTP 方法，如 GET/POST"),
				"url":                  prop("string", "接口路径或 URL"),
				"description":          prop("string", "接口描述"),
				"protocol_type":        prop("string", "协议类型"),
				"http_request_summary": prop("string", "接口概述"),
				"status":               prop("number", "生命周期状态：1 草稿 / 2 已发布 / 3 已废弃"),
				"version":              prop("string", "版本号"),
			}, "project_id", "api_name"),
			t.createApi,
		),
		writeTool("update_api", "更新接口",
			"更新接口文档；会整体覆盖未传字段（先 get_api 读取后修改）。需项目更新权限。",
			schema(map[string]any{
				"api_id":                 prop("number", "接口 id"),
				"api_name":               prop("string", "接口名称"),
				"group_id":               prop("number", "所属分组 id"),
				"http_method_type":       prop("string", "HTTP 方法"),
				"url":                    prop("string", "接口路径或 URL"),
				"description":            prop("string", "接口描述"),
				"protocol_type":          prop("string", "协议类型"),
				"http_request_summary":   prop("string", "接口概述"),
				"http_request_header":    prop("string", "请求头 JSON 数组"),
				"http_request_params":    prop("string", "请求参数 JSON 数组"),
				"http_request_body_type": prop("string", "请求体类型"),
				"http_request_body":      prop("string", "请求体原文"),
				"http_return_params":     prop("string", "返回参数 JSON 数组"),
				"http_return_sample":     prop("string", "响应示例 JSON"),
				"http_return_type":       prop("string", "返回类型"),
				"status":                 prop("number", "生命周期状态：1 草稿 / 2 已发布 / 3 已废弃"),
				"version":                prop("string", "版本号"),
				"expected_update_time":   prop("string", "载入时的 update_time（RFC3339），用于乐观锁冲突检查"),
			}, "api_id"),
			t.updateApi,
		),
		destructiveTool("delete_api", "删除接口",
			"删除接口（软删除，进回收站，可恢复）；需项目删除权限。",
			schema(map[string]any{"api_id": prop("number", "接口 id")}, "api_id"),
			t.deleteApi,
		),

		// ---- 文档 ----
		writeTool("create_doc", "创建文档",
			"在项目下新建 Markdown 文档；需项目创建权限。",
			schema(map[string]any{
				"project_id": prop("number", "项目 id"),
				"title":      prop("string", "文档标题"),
				"content":    prop("string", "Markdown 正文"),
				"group_id":   prop("number", "所属分组 id"),
				"icon":       prop("string", "图标（emoji 或图片地址）"),
			}, "project_id", "title"),
			t.createDoc,
		),
		writeTool("update_doc", "更新文档",
			"整体更新文档（标题/正文/分组/置顶/图标）；需项目更新权限。",
			schema(map[string]any{
				"doc_id":               prop("number", "文档 id"),
				"title":                prop("string", "文档标题；留空不改"),
				"content":              prop("string", "Markdown 正文"),
				"group_id":             prop("number", "所属分组 id"),
				"is_top":               prop("boolean", "是否置顶"),
				"icon":                 prop("string", "图标"),
				"expected_update_time": prop("string", "载入时的 update_time，用于乐观锁"),
			}, "doc_id"),
			t.updateDoc,
		),
		destructiveTool("delete_doc", "删除文档",
			"删除文档（软删除，进回收站，可恢复）；需项目删除权限。",
			schema(map[string]any{"doc_id": prop("number", "文档 id")}, "doc_id"),
			t.deleteDoc,
		),

		// ---- 环境 ----
		writeTool("create_variable_env", "创建环境",
			"在项目下新建变量环境（项目首个环境自动为默认）；需项目创建权限。",
			schema(map[string]any{
				"project_id":  prop("number", "项目 id"),
				"name":        prop("string", "环境名称"),
				"description": prop("string", "描述"),
				"color":       prop("string", "颜色"),
				"priority":    prop("number", "排序值"),
			}, "project_id", "name"),
			t.createVariableEnv,
		),
		writeTool("update_variable_env", "更新环境",
			"局部更新环境名称/描述/颜色/排序（只覆盖传入字段）；需项目更新权限。",
			schema(map[string]any{
				"env_id":      prop("number", "环境 id"),
				"name":        prop("string", "环境名称"),
				"description": prop("string", "描述"),
				"color":       prop("string", "颜色"),
				"priority":    prop("number", "排序值"),
			}, "env_id"),
			t.updateVariableEnv,
		),
		writeTool("set_default_variable_env", "设置默认环境",
			"把某环境设为项目默认环境；需项目更新权限。",
			schema(map[string]any{"env_id": prop("number", "环境 id")}, "env_id"),
			t.setDefaultVariableEnv,
		),
		destructiveTool("delete_variable_env", "删除环境",
			"删除环境（默认环境且仍有其它环境时、或被变量引用时拒绝）；需项目删除权限。",
			schema(map[string]any{"env_id": prop("number", "环境 id")}, "env_id"),
			t.deleteVariableEnv,
		),

		// ---- 变量 ----
		writeTool("create_variable", "创建变量",
			"新建变量（请求级/项目级/分组级）；需项目创建权限。敏感值在返回中只显示掩码。",
			schema(map[string]any{
				"project_id":  prop("number", "项目 id"),
				"scope":       prop("number", "作用域：1 请求级 / 2 项目级 / 3 分组级"),
				"name":        prop("string", "变量名"),
				"value":       prop("string", "变量值（可选）"),
				"api_id":      prop("number", "请求级变量所属接口 id"),
				"env_id":      prop("number", "项目级变量所属环境 id，0 为通用"),
				"group_id":    prop("number", "分组级变量所属分组 id"),
				"description": prop("string", "描述"),
				"is_secret":   prop("boolean", "是否敏感值"),
				"enabled":     prop("boolean", "是否启用"),
				"priority":    prop("number", "排序值"),
			}, "project_id", "scope", "name"),
			t.createVariable,
		),
		writeTool("update_variable", "更新变量",
			"修改变量（作用域不可变更；未传 value 时保留原值）；需项目更新权限。",
			schema(map[string]any{
				"variable_id":          prop("number", "变量 id"),
				"name":                 prop("string", "变量名"),
				"value":                prop("string", "新值；不传则保留原值"),
				"description":          prop("string", "描述"),
				"is_secret":            prop("boolean", "是否敏感值"),
				"enabled":              prop("boolean", "是否启用"),
				"priority":             prop("number", "排序值"),
				"expected_update_time": prop("string", "载入时的 update_time，用于乐观锁"),
			}, "variable_id", "name"),
			t.updateVariable,
		),
		destructiveTool("delete_variable", "删除变量",
			"删除变量；请求级变量需项目更新权限，项目/分组级需删除权限。",
			schema(map[string]any{"variable_id": prop("number", "变量 id")}, "variable_id"),
			t.deleteVariable,
		),

		// ---- 字段映射 ----
		writeTool("create_field_mapping", "创建字段映射",
			"在项目字段字典中新增字段类型/说明；需项目创建权限。",
			schema(map[string]any{
				"project_id":  prop("number", "项目 id"),
				"field":       prop("string", "字段名"),
				"type":        prop("string", "字段类型"),
				"description": prop("string", "字段说明"),
			}, "project_id", "field", "type"),
			t.createFieldMapping,
		),
		writeTool("update_field_mapping", "更新字段映射",
			"局部更新字段映射（只覆盖传入字段）；需项目更新权限。",
			schema(map[string]any{
				"mapping_id":  prop("number", "字段映射 id"),
				"field":       prop("string", "字段名"),
				"type":        prop("string", "字段类型"),
				"description": prop("string", "字段说明"),
			}, "mapping_id"),
			t.updateFieldMapping,
		),
		destructiveTool("delete_field_mapping", "删除字段映射",
			"删除字段映射；需项目删除权限。",
			schema(map[string]any{"mapping_id": prop("number", "字段映射 id")}, "mapping_id"),
			t.deleteFieldMapping,
		),
	}
}

// ---- 写入实现 ----

func (t *Toolset) createProject(ctx context.Context, args map[string]any) (string, error) {
	title, err := argRequired(args, "title")
	if err != nil {
		return "", err
	}
	p, err := t.svc.CreateProject(ctx, t.id.userID, dto.ProjectCreateReq{
		Title: title, Description: argString(args, "description"),
		Version: argString(args, "version"), Type: argString(args, "type"),
	})
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(p)
}

func (t *Toolset) updateProject(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	cur, err := t.svc.GetProject(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	req := dto.ProjectUpdateReq{
		ID: id, Title: cur.Title, Description: cur.Description,
		Version: cur.Version, Type: cur.Type, ClientWriteEnabled: cur.ClientWriteEnabled,
	}
	if _, ok := args["title"]; ok {
		req.Title = argString(args, "title")
	}
	if _, ok := args["description"]; ok {
		req.Description = argString(args, "description")
	}
	if _, ok := args["version"]; ok {
		req.Version = argString(args, "version")
	}
	if _, ok := args["type"]; ok {
		req.Type = argString(args, "type")
	}
	if v, ok := argBool(args, "client_write_enabled"); ok {
		req.ClientWriteEnabled = &v
	}
	p, err := t.svc.UpdateProject(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(p)
}

func (t *Toolset) createGroup(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	title, err := argRequired(args, "title")
	if err != nil {
		return "", err
	}
	g, err := t.svc.CreateGroup(ctx, t.id.userID, t.id.typ, dto.GroupCreateReq{
		ProjectID: pid, PID: uint64(argIntDefault(args, "p_id", 0)), Title: title,
		Type: int8(argIntDefault(args, "type", 0)), Priority: int(argIntDefault(args, "priority", 0)),
	})
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(g)
}

func (t *Toolset) updateGroup(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "group_id")
	if err != nil {
		return "", err
	}
	cur, err := t.svc.GetGroup(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	req := dto.GroupUpdateReq{ID: id, Title: cur.Title, PID: cur.PID, Priority: cur.Priority}
	if _, ok := args["title"]; ok {
		req.Title = argString(args, "title")
	}
	if v, ok := argInt(args, "p_id"); ok {
		req.PID = uint64(v)
	}
	if v, ok := argInt(args, "priority"); ok {
		req.Priority = int(v)
	}
	g, err := t.svc.UpdateGroup(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(g)
}

func (t *Toolset) deleteGroup(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "group_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.DeleteGroup(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"deleted": true, "group_id": id})
}

func (t *Toolset) createApi(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	name, err := argRequired(args, "api_name")
	if err != nil {
		return "", err
	}
	req := dto.ApiCreateReq{
		ProjectID: pid, GroupID: uint64(argIntDefault(args, "group_id", 0)),
		ApiName: name, HttpMethodType: argString(args, "http_method_type"),
		URL: argString(args, "url"), Description: argString(args, "description"),
		ProtocolType:       argString(args, "protocol_type"),
		HttpRequestSummary: argString(args, "http_request_summary"),
		Status:             int8(argIntDefault(args, "status", 0)), Version: argString(args, "version"),
	}
	a, err := t.svc.CreateApi(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(a)
}

func (t *Toolset) updateApi(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "api_id")
	if err != nil {
		return "", err
	}
	existing, err := t.svc.GetApi(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	// 更新是整体覆盖：以现有记录为底，按参数覆盖，避免漏传字段把已有内容清空。
	req := dto.ApiUpdateReq{ID: id, ExpectedUpdateTime: argString(args, "expected_update_time")}
	req.ApiCreateReq = apiCreateFromModel(existing)
	if err := applyApiArgs(&req.ApiCreateReq, args); err != nil {
		return "", err
	}
	a, err := t.svc.UpdateApi(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(a)
}

// apiCreateFromModel 把现有接口还原为 CreateReq 底稿（保证更新不丢字段）。
func apiCreateFromModel(a *model.Api) dto.ApiCreateReq {
	return dto.ApiCreateReq{
		ProjectID: a.ProjectID, GroupID: a.GroupID, GroupIDSecond: a.GroupIDSecond,
		ApiName: a.ApiName, ProtocolType: a.ProtocolType, HttpMethodType: a.HttpMethodType,
		URL: a.URL, Description: a.Description, ObjectName: a.ObjectName,
		FunctionName: a.FunctionName, DevelopLanguage: a.DevelopLanguage,
		HttpRequestHeader:     headersToRaw(a.HttpRequestHeader),
		HttpRequestParams:     headersToRaw(a.HttpRequestParams),
		HttpReturnType:        a.HttpReturnType,
		HttpReturnParams:      headersToRaw(a.HttpReturnParams),
		HttpReturnSample:      headersToRaw(a.HttpReturnSample),
		HttpRequestBodyForm:   headersToRaw(a.HttpRequestBodyForm),
		HttpRequestBodyDescs:  headersToRaw(a.HttpRequestBodyDescs),
		HttpRequestBodyFields: headersToRaw(a.HttpRequestBodyFields),
		HttpAuth:              headersToRaw(a.HttpAuth), RequestSettings: headersToRaw(a.RequestSettings),
		HttpScript: headersToRaw(a.HttpScript), ScriptAsserts: headersToRaw(a.ScriptAsserts),
		HttpRequestBodyType: a.HttpRequestBodyType, HttpRequestBody: a.HttpRequestBody,
		HttpRequestSummary: a.HttpRequestSummary, HttpReturnContentType: a.HttpReturnContentType,
		Status: a.Status, Version: a.Version, DeprecatedAt: a.DeprecatedAt,
	}
}

// headersToRaw 把存库的 JSON 文本转为 RawMessage（空串保持 nil，避免把空串当 JSON 值）。
func headersToRaw(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	if !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

// applyApiArgs 按参数覆盖接口字段（仅覆盖调用方显式传入的键）。
func applyApiArgs(req *dto.ApiCreateReq, args map[string]any) error {
	if _, ok := args["api_name"]; ok {
		if s := argString(args, "api_name"); s != "" {
			req.ApiName = s
		}
	}
	if _, ok := args["group_id"]; ok {
		if n, ok := argInt(args, "group_id"); ok {
			req.GroupID = uint64(n)
		}
	}
	overwriteString(&req.HttpMethodType, args, "http_method_type")
	overwriteString(&req.URL, args, "url")
	overwriteString(&req.Description, args, "description")
	overwriteString(&req.ProtocolType, args, "protocol_type")
	overwriteString(&req.HttpRequestSummary, args, "http_request_summary")
	overwriteString(&req.HttpRequestBodyType, args, "http_request_body_type")
	overwriteString(&req.HttpRequestBody, args, "http_request_body")
	overwriteString(&req.HttpReturnType, args, "http_return_type")
	overwriteString(&req.Version, args, "version")
	for key, dst := range map[string]*json.RawMessage{
		"http_request_header": &req.HttpRequestHeader, "http_request_params": &req.HttpRequestParams,
		"http_return_params": &req.HttpReturnParams, "http_return_sample": &req.HttpReturnSample,
	} {
		if err := overwriteRaw(dst, args, key); err != nil {
			return err
		}
	}
	if n, ok := argInt(args, "status"); ok {
		req.Status = int8(n)
	}
	return nil
}

// overwriteString 显式传了键才覆盖（允许传空串清空文本字段）。
func overwriteString(dst *string, args map[string]any, key string) {
	if _, ok := args[key]; ok {
		*dst = argString(args, key)
	}
}

// overwriteRaw 显式传了键才覆盖为新的 JSON 值（空串/null 视为清空）。
func overwriteRaw(dst *json.RawMessage, args map[string]any, key string) error {
	if _, ok := args[key]; !ok {
		return nil
	}
	raw, present, err := argRawJSON(args, key)
	if err != nil {
		return err
	}
	if !present {
		*dst = nil
		return nil
	}
	*dst = raw
	return nil
}

func (t *Toolset) deleteApi(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "api_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.DeleteApi(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"deleted": true, "api_id": id})
}

func (t *Toolset) createDoc(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	title, err := argRequired(args, "title")
	if err != nil {
		return "", err
	}
	d, err := t.svc.CreateDoc(ctx, t.id.userID, t.id.typ, dto.DocCreateReq{
		ProjectID: pid, GroupID: uint64(argIntDefault(args, "group_id", 0)),
		Title: title, Content: argString(args, "content"), Icon: argString(args, "icon"),
	})
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(d)
}

func (t *Toolset) updateDoc(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "doc_id")
	if err != nil {
		return "", err
	}
	existing, err := t.svc.GetDocForGuard(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	req := dto.DocUpdateReq{
		ID: id, Title: existing.Title, Content: existing.Content,
		GroupID: existing.GroupID, IsTop: existing.IsTop, Icon: existing.Icon,
		ExpectedUpdateTime: argString(args, "expected_update_time"),
	}
	if _, ok := args["title"]; ok {
		req.Title = argString(args, "title")
	}
	if _, ok := args["content"]; ok {
		req.Content = argString(args, "content")
	}
	if v, ok := argInt(args, "group_id"); ok {
		req.GroupID = uint64(v)
	}
	if v, ok := argBool(args, "is_top"); ok {
		if v {
			req.IsTop = 1
		} else {
			req.IsTop = 0
		}
	}
	if _, ok := args["icon"]; ok {
		req.Icon = argString(args, "icon")
	}
	d, err := t.svc.UpdateDoc(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(d)
}

func (t *Toolset) deleteDoc(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "doc_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.DeleteDoc(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"deleted": true, "doc_id": id})
}

func (t *Toolset) createVariableEnv(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	name, err := argRequired(args, "name")
	if err != nil {
		return "", err
	}
	env, err := t.svc.CreateVariableEnv(ctx, t.id.userID, t.id.typ, dto.VariableEnvReq{
		ProjectID: pid, Name: name, Description: argString(args, "description"),
		Color: argString(args, "color"), Priority: int(argIntDefault(args, "priority", 0)),
	})
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(env)
}

func (t *Toolset) updateVariableEnv(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "env_id")
	if err != nil {
		return "", err
	}
	cur, err := t.svc.GetVariableEnv(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	req := dto.VariableEnvReq{
		ID: id, ProjectID: cur.ProjectID, Name: cur.Name, Description: cur.Description,
		Color: cur.Color, Priority: cur.Priority,
	}
	if _, ok := args["name"]; ok {
		req.Name = argString(args, "name")
	}
	if _, ok := args["description"]; ok {
		req.Description = argString(args, "description")
	}
	if _, ok := args["color"]; ok {
		req.Color = argString(args, "color")
	}
	if v, ok := argInt(args, "priority"); ok {
		req.Priority = int(v)
	}
	env, err := t.svc.UpdateVariableEnv(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(env)
}

func (t *Toolset) setDefaultVariableEnv(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "env_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.SetDefaultVariableEnv(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"default": true, "env_id": id})
}

func (t *Toolset) deleteVariableEnv(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "env_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.DeleteVariableEnv(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"deleted": true, "env_id": id})
}

// isSecretArg 解析 is_secret：支持布尔与 0/1，缺省为 0（非敏感）。
func isSecretArg(args map[string]any) int8 {
	if v, ok := argFlag(args, "is_secret"); ok {
		return v
	}
	return 0
}

// buildVariableReq 组装变量创建/更新入参（未传的可选字段保持 nil 语义）。
func buildVariableReq(args map[string]any) dto.VariableReq {
	req := dto.VariableReq{
		Scope:              int8(argIntDefault(args, "scope", 0)),
		ProjectID:          uint64(argIntDefault(args, "project_id", 0)),
		ApiID:              uint64(argIntDefault(args, "api_id", 0)),
		EnvID:              uint64(argIntDefault(args, "env_id", 0)),
		GroupID:            uint64(argIntDefault(args, "group_id", 0)),
		Name:               argString(args, "name"),
		Value:              argStringPtr(args, "value"),
		Description:        argString(args, "description"),
		IsSecret:           isSecretArg(args),
		Enabled:            argBoolPtr(args, "enabled"),
		Priority:           int(argIntDefault(args, "priority", 0)),
		ExpectedUpdateTime: argString(args, "expected_update_time"),
	}
	return req
}

func (t *Toolset) createVariable(ctx context.Context, args map[string]any) (string, error) {
	if _, err := argID(args, "project_id"); err != nil {
		return "", err
	}
	if _, err := argRequired(args, "name"); err != nil {
		return "", err
	}
	v, err := t.svc.CreateVariable(ctx, t.id.userID, t.id.typ, buildVariableReq(args))
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(v)
}

func (t *Toolset) updateVariable(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "variable_id")
	if err != nil {
		return "", err
	}
	name, err := argRequired(args, "name")
	if err != nil {
		return "", err
	}
	// 作用域不可变更：先按调用者权限读取当前变量，沿用其 scope/归属，避免要求客户端重复传。
	cur, err := t.svc.GetVariable(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	// 以现有值为底稿，只覆盖显式传入的字段：漏传 is_secret/enabled 不会把敏感变量
	// 意外降级为明文，也不会把启用状态改掉。
	req := dto.VariableReq{
		ID: id, Scope: cur.Scope, ProjectID: cur.ProjectID,
		ApiID: cur.ApiID, EnvID: cur.EnvID, GroupID: cur.GroupID,
		Name: name, Description: cur.Description, IsSecret: cur.IsSecret,
		Priority:           cur.Priority,
		ExpectedUpdateTime: argString(args, "expected_update_time"),
	}
	if _, ok := args["description"]; ok {
		req.Description = argString(args, "description")
	}
	if v, ok := argFlag(args, "is_secret"); ok {
		req.IsSecret = v
	}
	if v, ok := argInt(args, "priority"); ok {
		req.Priority = int(v)
	}
	if _, ok := args["value"]; ok {
		// 显式传 value 才覆盖；nil 表示保留原值。
		req.Value = argStringPtr(args, "value")
	}
	if v, ok := argBool(args, "enabled"); ok {
		if v {
			req.Enabled = int8Ptr(1)
		} else {
			req.Enabled = int8Ptr(0)
		}
	} else {
		req.Enabled = int8Ptr(cur.Enabled)
	}
	result, err := t.svc.UpdateVariable(ctx, t.id.userID, t.id.typ, req)
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(result)
}

func (t *Toolset) deleteVariable(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "variable_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.DeleteVariable(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"deleted": true, "variable_id": id})
}

func (t *Toolset) createFieldMapping(ctx context.Context, args map[string]any) (string, error) {
	pid, err := argID(args, "project_id")
	if err != nil {
		return "", err
	}
	field, err := argRequired(args, "field")
	if err != nil {
		return "", err
	}
	typ, err := argRequired(args, "type")
	if err != nil {
		return "", err
	}
	return t.mappingResult(t.svc.CreateFieldMapping(ctx, t.id.userID, t.id.typ, dto.FieldMappingReq{
		ProjectID: pid, Field: field, Type: typ, Description: argString(args, "description"),
	}))
}

func (t *Toolset) updateFieldMapping(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "mapping_id")
	if err != nil {
		return "", err
	}
	cur, err := t.svc.GetFieldMapping(ctx, t.id.userID, t.id.typ, id)
	if err != nil {
		return "", fromBiz(err)
	}
	req := dto.FieldMappingReq{
		ID: id, ProjectID: cur.ProjectID, Field: cur.Field, Type: cur.Type, Description: cur.Description,
	}
	if _, ok := args["field"]; ok {
		req.Field = argString(args, "field")
	}
	if _, ok := args["type"]; ok {
		req.Type = argString(args, "type")
	}
	if _, ok := args["description"]; ok {
		req.Description = argString(args, "description")
	}
	return t.mappingResult(t.svc.UpdateFieldMapping(ctx, t.id.userID, t.id.typ, req))
}

// mappingResult 统一把字段映射返回/错误转为文本。
func (t *Toolset) mappingResult(fm *model.FieldMapping, err error) (string, error) {
	if err != nil {
		return "", fromBiz(err)
	}
	return jsonText(fm)
}

func (t *Toolset) deleteFieldMapping(ctx context.Context, args map[string]any) (string, error) {
	id, err := argID(args, "mapping_id")
	if err != nil {
		return "", err
	}
	if err := t.svc.DeleteFieldMapping(ctx, t.id.userID, t.id.typ, id); err != nil {
		return "", fromBiz(err)
	}
	return jsonText(map[string]any{"deleted": true, "mapping_id": id})
}
