package service

// 应用级全局变量移除后：/sync/state 的 global_cursor 恒为 0（兼容字段），
// 项目游标只随本项目变更前进。

import (
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

func TestSyncStateHasNoGlobalCursor(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	ctx := f.ctx

	before, err := f.s.SyncState(ctx, f.admin.ID, f.admin.Type, f.proj.ID)
	if err != nil {
		t.Fatalf("SyncState: %v", err)
	}
	if before.GlobalCursor != 0 {
		t.Fatalf("GlobalCursor 应恒为 0，got %d", before.GlobalCursor)
	}

	// 项目内变量变更应推进项目游标，但不产生全局游标。
	val := "https://dev.example.com"
	if _, err := f.s.CreateVariable(ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: f.proj.ID, Name: "g_state", Value: &val,
	}); err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}

	after, err := f.s.SyncState(ctx, f.admin.ID, f.admin.Type, f.proj.ID)
	if err != nil {
		t.Fatalf("SyncState after: %v", err)
	}
	if after.GlobalCursor != 0 {
		t.Fatalf("GlobalCursor 应仍为 0，got %d", after.GlobalCursor)
	}
	if after.Cursor <= before.Cursor {
		t.Fatalf("项目变量变更应推进项目游标：%d → %d", before.Cursor, after.Cursor)
	}
}
