package service

// 应用级「全局变量」（scope=3）已移除：
//   - Web 端创建 scope=3 变量返回参数错误；
//   - 客户端同步推送 scope=3 变量被拒绝（invalid）；
//   - 同步状态不再推进 global_cursor（兼容字段恒为 0）。
//
// 另保留「删除接口级联删除响应示例」的同步回归。

import (
	"encoding/json"
	"errors"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

func TestGlobalVariableScopeRemoved(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	val := "https://api.example.com"
	_, err := f.s.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: 3, Name: "global_host", Value: &val,
	})
	if err == nil {
		t.Fatal("scope=3（全局变量）应被拒绝")
	}
	var be *BizError
	if !errors.As(err, &be) || be.Msg != "变量作用域不合法" {
		t.Fatalf("期望参数错误「变量作用域不合法」，got %v", err)
	}

	// 客户端同步推送 scope=3 的变量 → rejected/invalid。
	up, err := f.s.SyncPush(ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID,
		Ops: []SyncOpIn{{
			OpID: "global-upsert", Op: model.SyncOpUpsert, Type: model.SyncTypeVariable, UID: "global-uid",
			Payload: mustJSON(t, SyncPayload{Scope: 3, Name: "new_global", Value: "x"}),
		}},
	})
	if err != nil {
		t.Fatalf("SyncPush: %v", err)
	}
	if up.Results[0].Status != SyncStatusRejected || up.Results[0].Reason != "invalid" {
		t.Fatalf("scope=3 推送应 rejected/invalid，got %+v", up.Results[0])
	}

	// 同步状态不再带回全局游标。
	st, err := f.s.SyncState(ctx, f.admin.ID, f.admin.Type, f.proj.ID)
	if err != nil {
		t.Fatalf("SyncState: %v", err)
	}
	if st.GlobalCursor != 0 {
		t.Fatalf("GlobalCursor 应恒为 0（全局变量已移除），got %d", st.GlobalCursor)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Deleting an API through sync cascades soft-deleting its response samples and
// writes delete change rows for both, so other devices converge together.
func TestSyncAPIDeleteCascadesResponseExamples(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	api := f.newAPI(t, "cascade", "https://example.test/api", "")
	ex := &model.ApiReturnSample{ProjectID: f.proj.ID, ApiID: api.ID, ExtUID: "sample-cascade", Name: "s", SampleText: "{}", Status: 200}
	if err := f.s.repo.CreateApiReturnSample(f.ctx, ex); err != nil {
		t.Fatalf("CreateApiReturnSample: %v", err)
	}
	resp, err := f.s.SyncPush(f.ctx, f.admin.ID, f.admin.Type, &SyncPushReq{
		ProjectID: f.proj.ID,
		Ops: []SyncOpIn{{
			OpID: "cascade-api-del", Op: model.SyncOpDelete, Type: model.SyncTypeAPI, UID: api.ExtUID,
		}},
	})
	if err != nil || len(resp.Results) != 1 || resp.Results[0].Status != SyncStatusOK {
		t.Fatalf("delete api: resp=%+v err=%v", resp, err)
	}
	if _, err := f.s.repo.GetApiReturnSample(f.ctx, ex.ID); err == nil {
		t.Error("response example should be soft-deleted with its API")
	}
	ch, err := f.s.SyncChanges(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, 0, 200)
	if err != nil {
		t.Fatalf("SyncChanges: %v", err)
	}
	gotExampleDelete := false
	for _, it := range ch.Items {
		if it.Type == model.SyncTypeExample && it.UID == "sample-cascade" && (it.Deleted || it.Op == model.SyncOpDelete) {
			gotExampleDelete = true
		}
	}
	if !gotExampleDelete {
		t.Errorf("changes missing cascaded example delete: %+v", ch.Items)
	}
}
