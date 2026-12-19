package playfailadmin

import (
	"context"
	"errors"
	"testing"
)

// grantAuthorizer is a deterministic Authorizer stub for the service tests.
type grantAuthorizer struct {
	allowed map[int64]map[Permission]bool
}

func newGrantAuthorizer(adminID int64, perms ...Permission) *grantAuthorizer {
	a := &grantAuthorizer{allowed: map[int64]map[Permission]bool{}}
	a.grant(adminID, perms...)
	return a
}

func (a *grantAuthorizer) grant(adminID int64, perms ...Permission) {
	if a.allowed[adminID] == nil {
		a.allowed[adminID] = map[Permission]bool{}
	}
	for _, p := range perms {
		a.allowed[adminID][p] = true
	}
}

func (a *grantAuthorizer) Assert(_ context.Context, adminID int64, perm Permission) error {
	if a.allowed[adminID][perm] {
		return nil
	}
	return errors.New("denied")
}

// strp returns a pointer to s (a nullable datetime literal helper).
func strp(s string) *string { return &s }

// TestD02 is the domain-02 entry for this slice, grouping the five admin
// endpoints under their trace V ids so `go test -run '^TestD02$'` selects them
// instead of silently matching zero tests. The issue #2054 batch endpoints
// (V13943/V13988/V14033/V14078) are a separate slice and deliberately absent.
func TestD02(t *testing.T) {
	t.Run("V13698", func(t *testing.T) {
		t.Run("list_paginates_and_filters", testListPaginatesAndFilters)
		t.Run("list_unknown_key_422", testListUnknownKey)
		t.Run("list_invalid_filter_422", testListInvalidFilter)
		t.Run("list_order_time_sorts_by_last_fail_at", testListOrderTime)
		t.Run("list_no_permission_403", testListNoPermission)
	})
	t.Run("V13819", func(t *testing.T) {
		t.Run("update_status_0_to_1_preserves_count_columns", testUpdateStatus)
		t.Run("update_status_invalid_422", testUpdateStatusInvalid)
		t.Run("update_status_missing_404", testUpdateStatusMissing)
		t.Run("update_status_no_permission_403", testUpdateStatusNoPermission)
	})
	t.Run("V13900", func(t *testing.T) {
		t.Run("cleanup_deletes_only_handled_aged", testCleanupDeletesOnlyHandledAged)
		t.Run("cleanup_concurrent_status_revert_not_deleted", testCleanupStatusChanged)
		t.Run("cleanup_per_item_error_isolation", testCleanupErrorIsolation)
		t.Run("cleanup_before_required_422", testCleanupBeforeRequired)
		t.Run("cleanup_no_permission_403", testCleanupNoPermission)
	})
	t.Run("V13862", func(t *testing.T) {
		t.Run("clear_all_deletes_every_row", testClearAll)
		t.Run("clear_all_no_permission_403", testClearAllNoPermission)
	})
	t.Run("V13777", func(t *testing.T) {
		t.Run("batch_delete_by_ids", testBatchDelete)
		t.Run("batch_delete_validation_422", testBatchDeleteValidation)
		t.Run("batch_delete_no_permission_403", testBatchDeleteNoPermission)
	})
}

func testListPaginatesAndFilters(t *testing.T) {
	store := NewMemoryStore(
		Seed{VodID: 10, SID: 1, Status: StatusUnhandled, VodName: "片A", FailCount: 1},
		Seed{VodID: 10, SID: 2, Status: StatusHandled, VodName: "片B", FailCount: 2},
		Seed{VodID: 20, SID: 1, Status: StatusUnhandled, VodName: "片C", FailCount: 3},
	)
	svc := New(store, newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	byVod := mustList(t, svc, ctx, map[string]string{"vod_id": "10"})
	if byVod.Total != 2 {
		t.Fatalf("vod_id=10 total = %d, want 2", byVod.Total)
	}

	byStatus := mustList(t, svc, ctx, map[string]string{"status": "1"})
	if byStatus.Total != 1 {
		t.Fatalf("status=1 total = %d, want 1", byStatus.Total)
	}

	byVodSid := mustList(t, svc, ctx, map[string]string{"vod_id": "10", "sid": "2"})
	if byVodSid.Total != 1 {
		t.Fatalf("vod_id=10&sid=2 total = %d, want 1", byVodSid.Total)
	}

	// Item shape: the only writable field is status; count columns ride along.
	if len(byVod.Items) != 2 {
		t.Fatalf("vod_id=10 items = %d, want 2", len(byVod.Items))
	}
}

func testListUnknownKey(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	if _, err := svc.List(ctx, 1, map[string]string{"bogus": "1"}); Code(err) != CodeValidationFailed {
		t.Fatalf("unknown key code = %q, err = %v; want validation_failed", Code(err), err)
	}
}

func testListInvalidFilter(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	for _, q := range []map[string]string{
		{"fail_count_min": "0"},    // min is 1
		{"flag": ""},               // empty flag
		{"last_fail_from": "不是日期"}, // unparseable
		{"status": "2"},            // out of range
		{"page": "0"},              // page < 1
		{"per_page": "101"},        // per_page > 100
		{"order": "bogus"},         // unknown order
	} {
		if _, err := svc.List(ctx, 1, q); Code(err) != CodeValidationFailed {
			t.Fatalf("List(%v) code = %q, err = %v; want validation_failed", q, Code(err), err)
		}
	}
}

func testListOrderTime(t *testing.T) {
	store := NewMemoryStore(
		Seed{VodID: 1, SID: 1, FailCount: 5, LastFailAt: strp("2026-01-10 00:00:00"), VodName: "早"},
		Seed{VodID: 2, SID: 1, FailCount: 5, LastFailAt: strp("2026-02-10 00:00:00"), VodName: "晚"},
		Seed{VodID: 3, SID: 1, FailCount: 5, LastFailAt: strp("2026-03-10 00:00:00"), VodName: "最晚"},
	)
	svc := New(store, newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	// order=time: last_fail_at DESC — the most recent failure first.
	page := mustList(t, svc, ctx, map[string]string{"order": "time"})
	if len(page.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(page.Items))
	}
	want := []uint32{3, 2, 1}
	for i, w := range want {
		if page.Items[i].VodID != w {
			t.Fatalf("order=time items[%d].VodID = %d, want %d", i, page.Items[i].VodID, w)
		}
	}

	// default order=count: fail_count DESC; equal fail_count then last_fail_at DESC.
	pageCount := mustList(t, svc, ctx, map[string]string{})
	if pageCount.Items[0].VodID != 3 {
		t.Fatalf("order=count items[0].VodID = %d, want 3", pageCount.Items[0].VodID)
	}
}

func testListNoPermission(t *testing.T) {
	// Admin 1 holds no playfail.read (only update).
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	_, err := svc.List(ctx, 1, map[string]string{})
	if Code(err) != CodeForbidden {
		t.Fatalf("List code = %q, err = %v; want forbidden", Code(err), err)
	}
}

func testUpdateStatus(t *testing.T) {
	store := NewMemoryStore(Seed{VodID: 10, SID: 1, Status: StatusUnhandled, FailCount: 7})
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	item, err := svc.UpdateStatus(ctx, 1, 1, StatusHandled)
	if err != nil {
		t.Fatalf("UpdateStatus err = %v, want nil", err)
	}
	if item.Status != StatusHandled {
		t.Fatalf("status = %d, want 1", item.Status)
	}
	if item.FailCount != 7 {
		t.Fatalf("fail_count = %d, want 7 (count columns must not change)", item.FailCount)
	}
	if got := store.StatusOf(1); got != int(StatusHandled) {
		t.Fatalf("store status = %d, want 1", got)
	}
}

func testUpdateStatusInvalid(t *testing.T) {
	svc := New(NewMemoryStore(Seed{VodID: 10, SID: 1}), newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	if _, err := svc.UpdateStatus(ctx, 1, 1, 2); Code(err) != CodeValidationFailed {
		t.Fatalf("status=2 code = %q, err = %v; want validation_failed", Code(err), err)
	}
	if _, err := svc.UpdateStatus(ctx, 1, 1, 255); Code(err) != CodeValidationFailed {
		t.Fatalf("status=255 code = %q, err = %v; want validation_failed", Code(err), err)
	}
}

func testUpdateStatusMissing(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	if _, err := svc.UpdateStatus(ctx, 1, 999999, StatusHandled); Code(err) != CodeNotFound {
		t.Fatalf("missing id code = %q, err = %v; want not_found", Code(err), err)
	}
}

func testUpdateStatusNoPermission(t *testing.T) {
	svc := New(NewMemoryStore(Seed{VodID: 10, SID: 1}), newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	if _, err := svc.UpdateStatus(ctx, 1, 1, StatusHandled); Code(err) != CodeForbidden {
		t.Fatalf("UpdateStatus code = %q, err = %v; want forbidden", Code(err), err)
	}
}

func testCleanupDeletesOnlyHandledAged(t *testing.T) {
	old := strp("2020-01-01 00:00:00")
	recent := strp("2026-01-10 00:00:00")
	store := NewMemoryStore(
		Seed{VodID: 1, SID: 1, Status: StatusHandled, LastFailAt: old},
		Seed{VodID: 2, SID: 1, Status: StatusHandled, LastFailAt: recent},
		Seed{VodID: 3, SID: 1, Status: StatusUnhandled, LastFailAt: old},
	)
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	res, err := svc.Cleanup(ctx, 1, "2021-01-01 00:00:00")
	if err != nil {
		t.Fatalf("Cleanup err = %v, want nil", err)
	}
	if res.Deleted != 1 || len(res.Failed) != 0 {
		t.Fatalf("Cleanup = deleted %d failed %v, want deleted 1 failed []", res.Deleted, res.Failed)
	}
	if store.StatusOf(1) != -1 {
		t.Fatalf("handled+aged row should be deleted")
	}
	if store.StatusOf(2) != int(StatusHandled) {
		t.Fatalf("handled+recent row should remain")
	}
	if store.StatusOf(3) != int(StatusUnhandled) {
		t.Fatalf("unhandled+aged row should remain")
	}
}

func testCleanupStatusChanged(t *testing.T) {
	old := strp("2020-01-01 00:00:00")
	store := NewMemoryStore(
		Seed{ID: 11, VodID: 1, SID: 1, Status: StatusHandled, LastFailAt: old},
		Seed{ID: 12, VodID: 2, SID: 1, Status: StatusHandled, LastFailAt: old},
		Seed{ID: 13, VodID: 3, SID: 1, Status: StatusHandled, LastFailAt: old},
	)
	// Simulate a concurrent PUT .../status flipping row 12 back to 0 between the
	// candidate SELECT and its conditional DELETE. The hook runs under the store
	// lock (see MemoryStore.DeleteIfStatus), so it may mutate rows directly.
	store.BeforeDeleteIfStatus(func(id uint32) {
		if id == 12 {
			if r, ok := store.rows[id]; ok {
				r.row.Status = StatusUnhandled
			}
		}
	})
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	res, err := svc.Cleanup(ctx, 1, "2021-01-01 00:00:00")
	if err != nil {
		t.Fatalf("Cleanup err = %v, want nil", err)
	}
	if res.Deleted != 2 {
		t.Fatalf("deleted = %d, want 2", res.Deleted)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != 12 || res.Failed[0].Reason != CleanupReasonStatusChanged {
		t.Fatalf("failed = %v, want [{12 status_changed}]", res.Failed)
	}
	if store.StatusOf(12) != int(StatusUnhandled) {
		t.Fatalf("concurrently-reverted row must not be deleted")
	}
}

func testCleanupErrorIsolation(t *testing.T) {
	old := strp("2020-01-01 00:00:00")
	store := NewMemoryStore(
		Seed{ID: 21, VodID: 1, SID: 1, Status: StatusHandled, LastFailAt: old},
		Seed{ID: 22, VodID: 2, SID: 1, Status: StatusHandled, LastFailAt: old},
		Seed{ID: 23, VodID: 3, SID: 1, Status: StatusHandled, LastFailAt: old},
	)
	// Row 22 raises a real (injected) error; the other candidates still get
	// deleted and the batch is not failed wholesale.
	store.FailDeleteIfStatus(func(id uint32) error {
		if id == 22 {
			return errors.New("lock wait timeout")
		}
		return nil
	})
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	res, err := svc.Cleanup(ctx, 1, "2021-01-01 00:00:00")
	if err != nil {
		t.Fatalf("Cleanup err = %v, want nil", err)
	}
	if res.Deleted != 2 {
		t.Fatalf("deleted = %d, want 2", res.Deleted)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != 22 || res.Failed[0].Reason != CleanupReasonError {
		t.Fatalf("failed = %v, want [{22 error}]", res.Failed)
	}
	if store.StatusOf(22) != int(StatusHandled) {
		t.Fatalf("errored row must be preserved")
	}
}

func testCleanupBeforeRequired(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	for _, before := range []string{"", "   ", "不是日期"} {
		if _, err := svc.Cleanup(ctx, 1, before); Code(err) != CodeValidationFailed {
			t.Fatalf("Cleanup(%q) code = %q, err = %v; want validation_failed", before, Code(err), err)
		}
	}
}

func testCleanupNoPermission(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	if _, err := svc.Cleanup(ctx, 1, "2021-01-01 00:00:00"); Code(err) != CodeForbidden {
		t.Fatalf("Cleanup code = %q, err = %v; want forbidden", Code(err), err)
	}
}

func testClearAll(t *testing.T) {
	store := NewMemoryStore(
		Seed{VodID: 1, SID: 1, Status: StatusUnhandled},
		Seed{VodID: 2, SID: 1, Status: StatusHandled},
	)
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	n, err := svc.ClearAll(ctx, 1)
	if err != nil {
		t.Fatalf("ClearAll err = %v, want nil", err)
	}
	if n != 2 {
		t.Fatalf("ClearAll = %d, want 2", n)
	}
	if store.Count() != 0 {
		t.Fatalf("store count = %d, want 0", store.Count())
	}
}

func testClearAllNoPermission(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	if _, err := svc.ClearAll(ctx, 1); Code(err) != CodeForbidden {
		t.Fatalf("ClearAll code = %q, err = %v; want forbidden", Code(err), err)
	}
}

func testBatchDelete(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 31, VodID: 1, SID: 1, Status: StatusUnhandled},
		Seed{ID: 32, VodID: 2, SID: 1, Status: StatusHandled},
		Seed{ID: 33, VodID: 3, SID: 1, Status: StatusUnhandled},
	)
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	// deletes regardless of status; unknown ids ignored.
	n, err := svc.BatchDelete(ctx, 1, []uint32{31, 32, 999})
	if err != nil {
		t.Fatalf("BatchDelete err = %v, want nil", err)
	}
	if n != 2 {
		t.Fatalf("BatchDelete = %d, want 2", n)
	}
	if store.StatusOf(31) != -1 || store.StatusOf(32) != -1 || store.StatusOf(33) == -1 {
		t.Fatalf("ids 31/32 should be gone, 33 must remain")
	}
}

func testBatchDeleteValidation(t *testing.T) {
	svc := New(NewMemoryStore(), newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	tooMany := make([]uint32, BatchDeleteMax+1)
	for i := range tooMany {
		tooMany[i] = uint32(i + 1)
	}
	for _, ids := range [][]uint32{nil, {}, {0}, tooMany} {
		if _, err := svc.BatchDelete(ctx, 1, ids); Code(err) != CodeValidationFailed {
			t.Fatalf("BatchDelete(%v) code = %q, err = %v; want validation_failed", ids, Code(err), err)
		}
	}
}

func testBatchDeleteNoPermission(t *testing.T) {
	svc := New(NewMemoryStore(Seed{ID: 1}), newGrantAuthorizer(1, PermRead))
	ctx := context.Background()

	if _, err := svc.BatchDelete(ctx, 1, []uint32{1}); Code(err) != CodeForbidden {
		t.Fatalf("BatchDelete code = %q, err = %v; want forbidden", Code(err), err)
	}
}

// mustList runs List and fails the test on error.
func mustList(t *testing.T, svc *Service, ctx context.Context, query map[string]string) Page {
	t.Helper()
	page, err := svc.List(ctx, 1, query)
	if err != nil {
		t.Fatalf("List(%v) err = %v, want nil", query, err)
	}
	return page
}
