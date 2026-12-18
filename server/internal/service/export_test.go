package service

// 审核 H-17：OpenAPI 导出必须包含全部接口，不能固定 PageSize=200 静默截断。

import (
	"encoding/json"
	"fmt"
	"testing"

	"apidoc/internal/model"
)

// TestExportSkipsDisabledRows 停用行（enabled:false）不进代码片段 / 请求体 / OpenAPI / 契约：
// 它们与客户端发送时的跳过口径一致，缺键仍按启用处理。
func TestExportSkipsDisabledRows(t *testing.T) {
	t.Parallel()
	const raw = `[{"fieldName":"a","example":"1"},{"fieldName":"b","example":"2","enabled":false}]`

	if params := openAPIParams(raw); len(params) != 1 || params[0].Name != "a" {
		t.Fatalf("OpenAPI 参数应只剩启用行, got %+v", params)
	}
	if rows := parseRows(`[{"name":"H","enabled":false}]`); len(rows) != 0 {
		t.Fatalf("停用请求头应被丢弃, got %+v", rows)
	}

	a := &model.Api{
		HttpRequestParams: `[{"fieldName":"a","type":"string"},{"fieldName":"b","type":"string","enabled":false}]`,
		HttpRequestHeader: `[{"name":"X-Off","enabled":false}]`,
	}
	if got := currentContractParams(a); len(got) != 1 || got["a"].Name != "a" {
		t.Fatalf("契约只应包含启用行, got %+v", got)
	}
}

// TestExportBodyFromSeparateColumns 查询参数与请求体分列存储：
// http_request_params 仅含 query 参数，请求体在 http_request_body（原文）或
// http_request_body_fields（字段表），exportBody 优先原文。
func TestExportBodyFromSeparateColumns(t *testing.T) {
	t.Parallel()
	const raw = `[{"fieldName":"action","type":"string","example":"query"}]`
	params := openAPIParams(raw)
	if len(params) != 1 || params[0].Name != "action" {
		t.Fatalf("OpenAPI 应导出 query 参数, got %+v", params)
	}
	a := &model.Api{
		HttpRequestParams:     raw,
		HttpRequestBodyType:   "json",
		HttpRequestBody:       `{"ips":["10.0.0.2"]}`,
		HttpRequestBodyFields: `[{"name":"ips","type":"array","example":""}]`,
	}
	if body := exportBody(a); body != a.HttpRequestBody {
		t.Fatalf("有原文时应优先返回 http_request_body, got %s", body)
	}
	// 无原文时由字段表示例构造请求体。
	fieldsOnly := &model.Api{
		HttpRequestBodyFields: `[{"name":"ips","type":"array","example":""},{"name":"name","type":"string","example":"alice"}]`,
	}
	var built map[string]any
	if body := exportBody(fieldsOnly); json.Unmarshal([]byte(body), &built) != nil ||
		built["name"] != "alice" || built["ips"] != "<array>" {
		t.Fatalf("应由字段表拼出请求体, got %s", body)
	}
	// 契约只认 query 参数列。
	got := currentContractParams(a)
	if len(got) != 1 || got["action"].Name != "action" {
		t.Fatalf("契约应只包含 query 参数, got %+v", got)
	}
}

func TestOpenAPIExportBeyondPageSize(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	const total = 205 // 原实现 PageSize=200，会静默丢掉最后 5 条

	for i := 0; i < total; i++ {
		a := &model.Api{
			ProjectID:      f.proj.ID,
			ApiName:        fmt.Sprintf("api-%03d", i),
			URL:            fmt.Sprintf("/export/%03d", i),
			HttpMethodType: "GET",
		}
		if err := f.s.repo.CreateApi(f.ctx, a); err != nil {
			t.Fatalf("CreateApi #%d: %v", i, err)
		}
	}

	doc, err := f.s.OpenAPIExport(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0)
	if err != nil {
		t.Fatalf("OpenAPIExport: %v", err)
	}
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatalf("导出结果缺少 paths: %#v", doc)
	}
	if len(paths) != total {
		t.Fatalf("导出接口数 = %d，want %d（不能按 200 截断）", len(paths), total)
	}
}
