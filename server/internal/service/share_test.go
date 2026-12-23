package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
)

// TestShareLinkFlow 覆盖分享链接：生成 → 免登录读取 → 过期 → 失效。
func TestShareLinkFlow(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	api := f.newAPI(t, "share-api", "https://api/share/list", "")
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeRequest, ProjectID: f.proj.ID, ApiID: api.ID, Name: "token", Value: strPtr("t")})

	link, err := f.s.CreateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkReq{
		ProjectID: f.proj.ID, Remark: "给前端", ExpireDays: 7,
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if len(link.Token) != 32 || link.ExpireTime == nil {
		t.Fatalf("令牌与有效期不符：%+v", link)
	}

	view, err := f.s.SharePayload(ctx, link.Token)
	if err != nil {
		t.Fatalf("SharePayload: %v", err)
	}
	// 注意：分组可选，夹具项目没有分组，这里只校验项目与接口。
	if view.Project.ID != f.proj.ID || len(view.Apis) != 1 || view.Remark != "给前端" {
		t.Fatalf("分享数据不完整：%+v", view)
	}

	// 过期令牌：直接改库，模拟时间流逝。
	past := time.Now().Add(-time.Hour)
	if err := f.s.repo.DB().Model(&model.ShareLink{}).Where("id = ?", link.ID).
		Update("expire_time", past).Error; err != nil {
		t.Fatalf("设置过期时间: %v", err)
	}
	_, err = f.s.SharePayload(ctx, link.Token)
	var be *BizError
	if !errors.As(err, &be) || !strings.Contains(be.Msg, "已过期") {
		t.Fatalf("过期令牌应被拒绝，got %v", err)
	}

	// 失效后不可读。
	if err := f.s.DeleteShareLink(ctx, f.admin.ID, f.admin.Type, link.ID); err != nil {
		t.Fatalf("DeleteShareLink: %v", err)
	}
	if _, err := f.s.SharePayload(ctx, link.Token); err == nil {
		t.Fatal("已删除的分享链接不应可读")
	}
}

// TestMockResponse 覆盖 mock：按方法+路径命中、变量渲染、未命中 404、方法兜底。
func TestMockResponse(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	if _, err := f.s.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, ApiName: "mock-api", HttpMethodType: "GET",
		URL:              "https://api.example.com/mock/users?id=1",
		HttpReturnSample: json.RawMessage(`{"code":200,"data":{"env":"{{mockenv}}","tok":"{{mocksecret}}"}}`),
	}); err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "mockenv", Value: strPtr("mock-dev")})
	// 审核 C-1 回归：/mock 免鉴权，明文 secret 变量不得参与渲染（占位符保留原样）。
	f.newVar(t, dto.VariableReq{Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "mocksecret", Value: strPtr("s3cr3t-token"), IsSecret: 1})

	res, err := f.s.MockResponse(ctx, f.proj.ID, "GET", "/mock/users")
	if err != nil {
		t.Fatalf("MockResponse: %v", err)
	}
	if res.Status != 200 || !strings.Contains(res.Body, "mock-dev") {
		t.Fatalf("应命中样例并渲染变量，got %d %s", res.Status, res.Body)
	}
	if strings.Contains(res.Body, "s3cr3t-token") || !strings.Contains(res.Body, "{{mocksecret}}") {
		t.Fatalf("secret 变量不得在免鉴权 /mock 泄出明文，got %s", res.Body)
	}

	// 方法不同 → 兜底返回同路径接口。
	if res, err = f.s.MockResponse(ctx, f.proj.ID, "POST", "/mock/users"); err != nil || res.Status != 200 {
		t.Fatalf("同路径不同方法应兜底命中，got %v %+v", err, res)
	}

	// 路径未命中 → 404。
	res, err = f.s.MockResponse(ctx, f.proj.ID, "GET", "/mock/absent")
	if err != nil {
		t.Fatalf("MockResponse(未命中): %v", err)
	}
	if res.Status != 404 || !strings.Contains(res.Body, "未匹配到接口") {
		t.Fatalf("未命中应返回 404 提示，got %d %s", res.Status, res.Body)
	}
}

// TestPostmanRoundTrip 覆盖 Postman 导出 → 导入另一个项目 → 重复导入去重。
func TestPostmanRoundTrip(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	grp, err := f.s.CreateGroup(ctx, f.admin.ID, f.admin.Type, dto.GroupCreateReq{
		ProjectID: f.proj.ID, Title: "用户", Type: model.GroupTypeAPI,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if _, err := f.s.CreateApi(ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
		ProjectID: f.proj.ID, GroupID: grp.ID, ApiName: "列表", HttpMethodType: "POST",
		URL:               "https://api.example.com/user/list?page=1",
		HttpRequestHeader: json.RawMessage(`[{"name":"X-A","value":"1"}]`),
		HttpRequestParams: json.RawMessage(`[{"fieldName":"name","type":"string","example":"tzq"}]`),
		HttpReturnSample:  json.RawMessage(`{"code":200}`),
	}); err != nil {
		t.Fatalf("CreateApi: %v", err)
	}

	col, err := f.s.ExportPostman(ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0)
	if err != nil {
		t.Fatalf("ExportPostman: %v", err)
	}
	items, _ := col["item"].([]map[string]any)
	if len(items) != 1 || items[0]["name"] != "用户" {
		t.Fatalf("分组应导出为文件夹，got %+v", items)
	}

	target, err := f.s.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "pm-target"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	raw, err := json.Marshal(col)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	res, err := f.s.ImportPostman(ctx, f.admin.ID, f.admin.Type, target.ID, "append", raw)
	if err != nil {
		t.Fatalf("ImportPostman: %v", err)
	}
	if res.Imported != 1 {
		t.Fatalf("应导入 1 个接口，got %+v", res)
	}
	apis, err := f.s.repo.ListApisByProject(ctx, target.ID)
	if err != nil {
		t.Fatalf("ListApisByProject: %v", err)
	}
	if len(apis) != 1 || apis[0].Source != SourcePostman {
		t.Fatalf("导入结果不符，got %+v", apis)
	}
	if !strings.Contains(apis[0].HttpRequestParams, "page") || !strings.Contains(strings.ToLower(apis[0].HttpRequestHeader), "x-a") {
		t.Fatalf("查询参数与请求头应被解析，got params=%s headers=%s", apis[0].HttpRequestParams, apis[0].HttpRequestHeader)
	}

	// 重复导入：按方法 + URL 去重。
	again, err := f.s.ImportPostman(ctx, f.admin.ID, f.admin.Type, target.ID, "append", raw)
	if err != nil {
		t.Fatalf("ImportPostman(重复): %v", err)
	}
	if again.Imported != 0 || again.Skipped == 0 {
		t.Fatalf("重复导入应全部跳过，got %+v", again)
	}

	// 非法内容：不合法 JSON 报参数错误。
	_, err = f.s.ImportPostman(ctx, f.admin.ID, f.admin.Type, target.ID, "append", []byte("{oops"))
	var be *BizError
	if !errors.As(err, &be) || be.Code != errcode.CodeParamError {
		t.Fatalf("非法 JSON 应报参数错误，got %v", err)
	}
}

// TestListShareLinksReveal 列表默认脱敏、reveal=true 回原文。
//
// 这条是「分享链接复制出来变星号」的回归防线：前端复制时依赖 reveal 拿原文，
// 若把 reveal 分支去掉，用户会再次复制到 e8f0c1******** 这种不可访问的地址。
func TestListShareLinksReveal(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()

	link, err := f.s.CreateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkReq{
		ProjectID: f.proj.ID, Remark: "复制用",
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}

	masked, err := f.s.ListShareLinks(ctx, f.admin.ID, f.admin.Type, f.proj.ID, false)
	if err != nil {
		t.Fatalf("ListShareLinks(masked): %v", err)
	}
	if len(masked) != 1 {
		t.Fatalf("应有 1 条分享链接，got %d", len(masked))
	}
	if masked[0].Token == link.Token || !strings.Contains(masked[0].Token, "*") {
		t.Fatalf("默认应脱敏，got %q", masked[0].Token)
	}

	revealed, err := f.s.ListShareLinks(ctx, f.admin.ID, f.admin.Type, f.proj.ID, true)
	if err != nil {
		t.Fatalf("ListShareLinks(reveal): %v", err)
	}
	if revealed[0].Token != link.Token {
		t.Fatalf("reveal=true 应回原文令牌：want %q got %q", link.Token, revealed[0].Token)
	}
}

// TestShareAllowExport 分享链接的导出开关：缺省禁止、显式开启后随 SharePayload 下发、非法值归一为 0。
func TestShareAllowExport(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()

	// 缺省（不传）：allow_export=0，只读页不应出现导出入口。
	off, err := f.s.CreateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkReq{ProjectID: f.proj.ID})
	if err != nil {
		t.Fatalf("CreateShareLink(默认): %v", err)
	}
	if off.AllowExport != 0 {
		t.Fatalf("缺省应禁止导出，got %d", off.AllowExport)
	}
	viewOff, err := f.s.SharePayload(ctx, off.Token)
	if err != nil {
		t.Fatalf("SharePayload(off): %v", err)
	}
	if viewOff.AllowExport != 0 {
		t.Fatalf("SharePayload 应回 allow_export=0，got %d", viewOff.AllowExport)
	}

	// 开启：allow_export=1，随公开数据下发。
	on, err := f.s.CreateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkReq{ProjectID: f.proj.ID, AllowExport: 1})
	if err != nil {
		t.Fatalf("CreateShareLink(开启导出): %v", err)
	}
	if on.AllowExport != 1 {
		t.Fatalf("开启后 allow_export 应为 1，got %d", on.AllowExport)
	}
	viewOn, err := f.s.SharePayload(ctx, on.Token)
	if err != nil {
		t.Fatalf("SharePayload(on): %v", err)
	}
	if viewOn.AllowExport != 1 {
		t.Fatalf("SharePayload 应回 allow_export=1，got %d", viewOn.AllowExport)
	}

	// 非法值（非 0/1）归一为 0，不因客户端乱传而打开导出。
	bad, err := f.s.CreateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkReq{ProjectID: f.proj.ID, AllowExport: 9})
	if err != nil {
		t.Fatalf("CreateShareLink(非法值): %v", err)
	}
	if bad.AllowExport != 0 {
		t.Fatalf("非法值应归一为 0，got %d", bad.AllowExport)
	}
}

// TestUpdateShareLinkExport 列表内联开关：切换 allow_export 后，SharePayload 同步变化；无权限者不可切换。
func TestUpdateShareLinkExport(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()

	link, err := f.s.CreateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkReq{ProjectID: f.proj.ID, Remark: "开关"})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if link.AllowExport != 0 {
		t.Fatalf("缺省应禁止导出，got %d", link.AllowExport)
	}

	// 打开开关 → 公开数据里 allow_export=1。
	on, err := f.s.UpdateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkUpdateReq{ID: link.ID, AllowExport: 1})
	if err != nil {
		t.Fatalf("UpdateShareLink(开): %v", err)
	}
	if on.AllowExport != 1 {
		t.Fatalf("打开后应为 1，got %d", on.AllowExport)
	}
	view, err := f.s.SharePayload(ctx, link.Token)
	if err != nil {
		t.Fatalf("SharePayload: %v", err)
	}
	if view.AllowExport != 1 {
		t.Fatalf("公开数据应回 allow_export=1，got %d", view.AllowExport)
	}

	// 关闭开关 → 恢复 0。
	off, err := f.s.UpdateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkUpdateReq{ID: link.ID, AllowExport: 0})
	if err != nil {
		t.Fatalf("UpdateShareLink(关): %v", err)
	}
	if off.AllowExport != 0 {
		t.Fatalf("关闭后应为 0，got %d", off.AllowExport)
	}
	if v2, _ := f.s.SharePayload(ctx, link.Token); v2 == nil || v2.AllowExport != 0 {
		t.Fatalf("关闭后公开数据应回 allow_export=0")
	}

	// 非法值归一为 0。
	if bad, err := f.s.UpdateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkUpdateReq{ID: link.ID, AllowExport: 5}); err != nil || bad.AllowExport != 0 {
		t.Fatalf("非法值应归一为 0，got %v err=%v", bad, err)
	}

	// 普通用户（无项目 update 权限）不可切换。
	outsider, err := f.s.Register(ctx, dto.RegisterReq{Name: "share-plain", Pwd: "p123456", RePwd: "p123456", Email: "share-plain@e.com"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := f.s.UpdateShareLink(ctx, outsider.ID, outsider.Type, dto.ShareLinkUpdateReq{ID: link.ID, AllowExport: 1}); err == nil {
		t.Fatal("无项目更新权限者不应能切换导出开关")
	}

	// 不存在的链接 id 报错。
	if _, err := f.s.UpdateShareLink(ctx, f.admin.ID, f.admin.Type, dto.ShareLinkUpdateReq{ID: 999999, AllowExport: 1}); err == nil {
		t.Fatal("不存在的分享链接应报错")
	}
}
