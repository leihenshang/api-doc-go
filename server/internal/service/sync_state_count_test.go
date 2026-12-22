package service

import (
	"testing"

	"apidoc/internal/dto"
	"apidoc/internal/model"
)

// The pending-update count must count change rows, not the ID gap: change_log
// IDs are global across projects, so other projects' writes inflate the
// cursor difference but not this project's pending items.
func TestSyncStateSinceCountsActualRowsNotCursorGap(t *testing.T) {
	t.Parallel()
	f := newVarFixture(t)
	before, err := f.s.SyncState(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID)
	if err != nil {
		t.Fatalf("SyncState before: %v", err)
	}

	// Other project's change rows fall between the tracked project's two
	// cursors, widening the global ID gap without adding this project's items.
	other, err := f.s.CreateProject(f.ctx, f.admin.ID, dto.ProjectCreateReq{Title: "other-project"})
	if err != nil {
		t.Fatalf("CreateProject other: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := f.s.CreateApi(f.ctx, f.admin.ID, f.admin.Type, dto.ApiCreateReq{
			ProjectID: other.ID, ApiName: "noise", URL: "https://example.test/noise", HttpMethodType: "GET",
		}); err != nil {
			t.Fatalf("CreateApi other: %v", err)
		}
	}
	// Exactly one change on the tracked project...
	f.newAPI(t, "counted-api", "https://example.test/api", "")
	// ...and one global variable change.
	val := "global-value"
	if _, err := f.s.CreateVariable(f.ctx, f.admin.ID, f.admin.Type, dto.VariableReq{
		Scope: model.VarScopeGlobal, Name: "count_global", Value: &val,
	}); err != nil {
		t.Fatalf("CreateVariable global: %v", err)
	}

	after, err := f.s.SyncState(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID)
	if err != nil {
		t.Fatalf("SyncState after: %v", err)
	}
	if after.Cursor-before.Cursor <= 1 {
		t.Fatalf("test setup: cursor gap = %d, want > 1 from other project's log IDs", after.Cursor-before.Cursor)
	}

	got, err := f.s.SyncStateSince(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, before.Cursor, before.GlobalCursor)
	if err != nil {
		t.Fatalf("SyncStateSince: %v", err)
	}
	if got.Cursor != after.Cursor || got.GlobalCursor != after.GlobalCursor {
		t.Errorf("cursors = %d/%d, want %d/%d", got.Cursor, got.GlobalCursor, after.Cursor, after.GlobalCursor)
	}
	if got.PendingCount != 1 {
		t.Errorf("PendingCount = %d, want 1 (row count, not cursor gap %d)", got.PendingCount, after.Cursor-before.Cursor)
	}
	if got.PendingGlobalCount != 1 {
		t.Errorf("PendingGlobalCount = %d, want 1", got.PendingGlobalCount)
	}

	// Asking from the current cursors yields zero, not 1.
	clean, err := f.s.SyncStateSince(f.ctx, f.admin.ID, f.admin.Type, f.proj.ID, after.Cursor, after.GlobalCursor)
	if err != nil {
		t.Fatalf("SyncStateSince clean: %v", err)
	}
	if clean.PendingCount != 0 || clean.PendingGlobalCount != 0 {
		t.Errorf("clean counts = %d/%d, want 0/0", clean.PendingCount, clean.PendingGlobalCount)
	}
}
