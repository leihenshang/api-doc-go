package service

import (
	"context"
	"encoding/json"
	"strings"

	shopenapi "github.com/leihenshang/api-doc-go-share/openapi"

	"apidoc/internal/model"
)

// OpenAPIExport 将项目（可选限定分组）下的接口生成标准 OpenAPI 3.0 文档（可 JSON 序列化）。
// 与导入（ImportOpenAPI）互逆：summary=接口名、tags=分组名、parameters=请求参数、
// responses.200.content 取响应样例。
func (s *Service) OpenAPIExport(ctx context.Context, userID uint64, typ int8, projectID, groupID uint64) (map[string]any, error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return nil, err
	}

	// 审核 H-17：导出必须包含全部接口，不能固定 PageSize=200 静默截断。
	apis, err := s.repo.ListApisForExport(ctx, projectID, groupID)
	if err != nil {
		return nil, err
	}
	titles := map[uint64]string{}
	if groups, err := s.repo.ListGroups(ctx, projectID, -1); err == nil {
		for _, g := range groups {
			titles[g.ID] = g.Title
		}
	}
	docTitle, docVersion := "apidoc", "1.0"
	if p, err := s.repo.ProjectByID(ctx, projectID); err == nil {
		docTitle = p.Title
		if p.Version != "" {
			docVersion = p.Version
		}
	}

	doc := &shopenapi.Document{Title: docTitle, Version: docVersion}
	for i := range apis {
		// RM-04：草稿与已废弃接口不进对外 OpenAPI；0 为历史数据，按已发布处理。
		if apis[i].Status == model.ApiStatusDraft || apis[i].Status == model.ApiStatusDeprecated {
			continue
		}
		doc.Ops = append(doc.Ops, openAPIOperation(&apis[i], titles[apis[i].GroupID]))
	}
	return doc.Encode(), nil
}

// openAPIOperation 接口记录 → 中立操作（分组名进 tags；方法空则按 GET 导出）。
func openAPIOperation(a *model.Api, groupTitle string) shopenapi.Operation {
	op := shopenapi.Operation{
		Path:        a.URL,
		Method:      strings.TrimSpace(a.HttpMethodType),
		Summary:     a.ApiName,
		Description: a.Description,
		Params:      openAPIParams(a.HttpRequestParams),
		Responses:   openAPIResponses(a),
	}
	if op.Method == "" {
		op.Method = "get"
	}
	if groupTitle != "" {
		op.Tags = []string{groupTitle}
	}
	return op
}

// openAPIParams 存储的 JSON 参数数组 → OpenAPI parameters；解析失败返回 nil。
// 停用行（enabled:false）由 parseRows 统一丢弃：它们不会被真正发出，也不该出现在对外文档里。
// http_request_params 现在只存查询参数；请求体字段在 http_request_body_fields 里。
func openAPIParams(raw string) []shopenapi.Param {
	items := parseRows(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]shopenapi.Param, 0, len(items))
	for _, it := range items {
		name, _ := it["fieldName"].(string)
		if name == "" {
			continue
		}
		p := shopenapi.Param{Name: name, In: "query", Required: it["required"] == true}
		if d, ok := it["description"].(string); ok {
			p.Description = d
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// openAPIResponses 响应样例 → 中立响应（样例原文交给内核判断能否作为 JSON 示例）。
func openAPIResponses(a *model.Api) []shopenapi.Response {
	return []shopenapi.Response{{
		Code:        "200",
		Description: a.HttpReturnType,
		ExampleJSON: a.HttpReturnSample,
	}}
}

// ExportCurl 依据接口记录生成可执行的 cURL 命令。
// envID/resolve 为真时用当前环境变量值替换 {{占位符}}（resolve=false 保持历史行为：占位符原样保留）。
func (s *Service) ExportCurl(ctx context.Context, userID uint64, typ int8, apiID, envID uint64, resolve bool) (string, error) {
	return s.CodeSnippet(ctx, userID, typ, apiID, envID, CodeLangCurl, resolve)
}

// parseRows 解析对象数组列；失败返回 nil。
func parseRows(raw string) []map[string]any {
	if raw == "" {
		return nil
	}
	var out []map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	// 丢掉停用行（enabled:false）：语义与客户端发送时跳过一致，
	// 因此代码片段、请求体与 OpenAPI 导出都不该带上它们。缺键按启用处理。
	kept := out[:0]
	for _, it := range out {
		if v, ok := it["enabled"].(bool); ok && !v {
			continue
		}
		kept = append(kept, it)
	}
	return kept
}

// exportBody 导出用的请求体文本：优先 http_request_body 原文，没有原文时由
// http_request_body_fields 的示例值（缺省用类型占位）拼出 JSON 对象。
func exportBody(a *model.Api) string {
	if strings.TrimSpace(a.HttpRequestBody) != "" {
		return a.HttpRequestBody
	}
	fields := parseBodyFields(a.HttpRequestBodyFields)
	if len(fields) == 0 {
		return ""
	}
	body := map[string]any{}
	for _, it := range fields {
		name, _ := it["name"].(string)
		if name == "" {
			continue
		}
		if ex, ok := it["example"].(string); ok && ex != "" {
			body[name] = ex
			continue
		}
		t, _ := it["type"].(string)
		body[name] = "<" + t + ">"
	}
	if len(body) == 0 {
		return ""
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return ""
	}
	return string(buf)
}

// parseBodyFields 解析请求体字段表格列；失败返回 nil。
func parseBodyFields(raw string) []map[string]any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []map[string]any
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}
