package service

// 同步幂等键必须按项目隔离：不同项目复用同一个客户端 op_id 时，
// 不能命中另一个项目的「已处理」缓存而跳过落库。

import (
	"context"
	"encoding/json"
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

func TestSyncPushSameOpIDDifferentProjects(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := context.Background()
	proj2, err := f.s.CreateProject(ctx, f.admin.ID, dto.ProjectCreateReq{Title: "scope2"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	push := func(pid uint64, uid string) *SyncPushResp {
		resp, err := f.s.SyncPush(ctx, f.admin.ID, model.UserTypeSuperuser, &SyncPushReq{
			ProjectID: pid, DeviceID: "dev",
			Ops: []SyncOpIn{{
				OpID: "shared-op-id", Op: model.SyncOpUpsert, Type: model.SyncTypeAPI, UID: uid,
				Payload: json.RawMessage(`{"name":"跨项目","method":"GET","url":"/shared"}`),
			}},
		})
		if err != nil {
			t.Fatalf("SyncPush project %d: %v", pid, err)
		}
		return resp
	}
	for _, step := range []struct {
		pid uint64
		uid string
	}{{f.proj.ID, "uid-a"}, {proj2.ID, "uid-b"}} {
		resp := push(step.pid, step.uid)
		if len(resp.Results) != 1 || resp.Results[0].Status != "ok" {
			t.Fatalf("project %d: results=%+v", step.pid, resp.Results)
		}
	}

	for _, pid := range []uint64{f.proj.ID, proj2.ID} {
		var n int64
		if err := f.s.repo.DB().Model(&model.Api{}).Where("project_id = ?", pid).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("project %d has %d api rows, want 1 (cached op skipped the write)", pid, n)
		}
		var ops int64
		if err := f.s.repo.DB().Model(&model.SyncOp{}).Where("project_id = ? AND op_id = ?", pid, "shared-op-id").Count(&ops).Error; err != nil {
			t.Fatal(err)
		}
		if ops != 1 {
			t.Errorf("project %d has %d idempotency rows, want 1", pid, ops)
		}
	}

	// 同一项目重复推送同一 op 仍应幂等，不能多出一条接口。
	before := countAPIs(t, f, f.proj.ID)
	resp := push(f.proj.ID, "uid-a")
	if resp.Results[0].Status != "ok" || countAPIs(t, f, f.proj.ID) != before {
		t.Errorf("retry changed data: status=%s before=%d after=%d", resp.Results[0].Status, before, countAPIs(t, f, f.proj.ID))
	}
}

func countAPIs(t *testing.T, f *varFixture, pid uint64) int64 {
	t.Helper()
	var n int64
	if err := f.s.repo.DB().Model(&model.Api{}).Where("project_id = ?", pid).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}
