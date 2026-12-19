package playfailadmin

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose vod_play_fail table is
// created from the VodPlayFail model (so the test runs the same column/unique
// contracts the adapter queries). All data is synthetic and lives in
// t.TempDir() — no MySQL, network or real data is involved.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "playfailadmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&VodPlayFail{}); err != nil {
		t.Fatalf("automigrate vod_play_fail: %v", err)
	}
	return db
}

// seed inserts one synthetic row, returning its id.
func seed(t *testing.T, db *gorm.DB, r VodPlayFail) uint32 {
	t.Helper()
	if err := db.Create(&r).Error; err != nil {
		t.Fatalf("seed vod_play_fail: %v", err)
	}
	return r.ID
}

// newGormService returns a db backed by the GORM adapter plus a Service with
// both permission points granted, for end-to-end adapter tests.
func newGormService(t *testing.T) (*gorm.DB, *Service) {
	t.Helper()
	db := newTestDB(t)
	return db, New(NewGormStore(db), newGrantAuthorizer(1, PermRead, PermUpdate))
}

// TestGormStoreModelBindsStatusColumn pins the merged DDL: the model carries the
// later-ALTER `status` column and the (vod_id,sid,nid) unique key.
func TestGormStoreModelBindsStatusColumn(t *testing.T) {
	db := newTestDB(t)
	if got := (VodPlayFail{}).TableName(); got != "vod_play_fail" {
		t.Fatalf("TableName() = %q, want vod_play_fail", got)
	}
	seed(t, db, VodPlayFail{ID: 1, VodID: 10, SID: 1, NID: 0, Status: StatusHandled, VodName: "片"})

	var got VodPlayFail
	if err := db.First(&got, 1).Error; err != nil {
		t.Fatalf("read back row: %v", err)
	}
	if got.Status != StatusHandled {
		t.Fatalf("status = %d, want 1 (status column must round-trip)", got.Status)
	}

	// unique key (vod_id, sid, nid): a duplicate triple must fail.
	dup := VodPlayFail{VodID: 10, SID: 1, NID: 0}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatalf("duplicate (vod_id,sid,nid) insert must fail on uk_vod_sid_nid")
	}
}

// TestGormStoreListMatchesFilterAndOrder drives the real adapter through the
// same filter/order the service validates, proving the SQL and the in-memory
// store agree on the contract.
func TestGormStoreListMatchesFilterAndOrder(t *testing.T) {
	db, svc := newGormService(t)
	ctx := context.Background()

	seed(t, db, VodPlayFail{ID: 1, VodID: 10, SID: 1, Status: 0, Flag: "qq", FailCount: 1, LastFailAt: strp("2026-01-10 00:00:00"), VodName: "片A"})
	seed(t, db, VodPlayFail{ID: 2, VodID: 10, SID: 2, Status: 1, Flag: "qq", FailCount: 9, LastFailAt: strp("2026-02-10 00:00:00"), VodName: "片B"})
	seed(t, db, VodPlayFail{ID: 3, VodID: 20, SID: 1, Status: 0, Flag: "pp", FailCount: 5, LastFailAt: strp("2026-01-10 00:00:00"), VodName: "片C"})

	if page := mustList(t, svc, ctx, map[string]string{"vod_id": "10"}); page.Total != 2 {
		t.Fatalf("vod_id=10 total = %d, want 2", page.Total)
	}
	if page := mustList(t, svc, ctx, map[string]string{"fail_count_min": "5", "flag": "qq"}); page.Total != 1 {
		t.Fatalf("fail_count_min=5&flag=qq total = %d, want 1", page.Total)
	}
	if page := mustList(t, svc, ctx, map[string]string{"last_fail_from": "2026-01-01 00:00:00", "last_fail_to": "2026-01-31 23:59:59"}); page.Total != 2 {
		t.Fatalf("time window total = %d, want 2", page.Total)
	}
	if page := mustList(t, svc, ctx, map[string]string{"order": "time"}); page.Items[0].ID != 2 {
		t.Fatalf("order=time first id = %d, want 2 (latest last_fail_at)", page.Items[0].ID)
	}
}

// TestGormStoreFindAndUpdateStatus drives Find/UpdateStatus on the adapter.
func TestGormStoreFindAndUpdateStatus(t *testing.T) {
	store := NewGormStore(newTestDB(t))
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	if _, err := svc.UpdateStatus(ctx, 1, 999, StatusHandled); Code(err) != CodeNotFound {
		t.Fatalf("missing id code = %q, want not_found", Code(err))
	}

	_ = seed(t, store.db, VodPlayFail{ID: 7, VodID: 1, SID: 1, Status: 0, FailCount: 3})
	item, err := svc.UpdateStatus(ctx, 1, 7, StatusHandled)
	if err != nil {
		t.Fatalf("UpdateStatus err = %v, want nil", err)
	}
	if item.Status != StatusHandled || item.FailCount != 3 {
		t.Fatalf("item = %+v, want status 1 fail_count 3", item)
	}
}

// TestGormStoreCleanupEndToEnd proves the production adapter + service perform
// the conditional cleanup: only handled+aged rows are deleted, the recent
// handled row and the unhandled aged row both survive.
func TestGormStoreCleanupEndToEnd(t *testing.T) {
	db, svc := newGormService(t)
	ctx := context.Background()

	old := strp("2020-01-01 00:00:00")
	recent := strp("2026-01-10 00:00:00")
	seed(t, db, VodPlayFail{ID: 1, VodID: 1, SID: 1, Status: 1, LastFailAt: old})
	seed(t, db, VodPlayFail{ID: 2, VodID: 2, SID: 1, Status: 1, LastFailAt: recent})
	seed(t, db, VodPlayFail{ID: 3, VodID: 3, SID: 1, Status: 0, LastFailAt: old})

	res, err := svc.Cleanup(ctx, 1, "2021-01-01 00:00:00")
	if err != nil {
		t.Fatalf("Cleanup err = %v, want nil", err)
	}
	if res.Deleted != 1 || len(res.Failed) != 0 {
		t.Fatalf("Cleanup = %+v, want deleted 1 failed []", res)
	}

	var n int64
	if err := db.Model(&VodPlayFail{}).Where("id IN ?", []uint32{1, 2, 3}).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 2 {
		t.Fatalf("remaining rows = %d, want 2 (recent + unhandled)", n)
	}
}

// TestGormStoreDeleteIfStatusConditional pins the TOCTOU guard at the adapter
// level: a row whose status is not 1 is not deleted (false, not an error).
func TestGormStoreDeleteIfStatusConditional(t *testing.T) {
	store := NewGormStore(newTestDB(t))
	ctx := context.Background()

	seed(t, store.db, VodPlayFail{ID: 5, VodID: 1, SID: 1, Status: 0})

	deleted, err := store.DeleteIfStatus(ctx, 5, StatusHandled)
	if err != nil {
		t.Fatalf("DeleteIfStatus err = %v, want nil", err)
	}
	if deleted {
		t.Fatalf("DeleteIfStatus on status=0 row = true, want false (status_changed)")
	}
	var n int64
	if err := store.db.Model(&VodPlayFail{}).Where("id = 5").Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("unhandled row must not be deleted")
	}
}

// ——— P1 回归：parseTime=true 读回必须归一化成 v11 TimeLayout 字面量 ———

// TestNormalizeTimeTextAcceptsBothFormats locks the datetime read path (the
// S41203 P1): the production MySQL dialector (parseTime=true) scans DATETIME
// columns as time.Time, which database/sql re-formats to RFC3339/RFC3339Nano
// when the destination is a string field; the SQLite regression schema returns
// the bare v11 'Y-m-d H:i:s' literal. Both must normalize to the TimeLayout
// literal in UTC.
func TestNormalizeTimeTextAcceptsBothFormats(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"v11 literal", "2026-12-16 04:23:35", "2026-12-16 04:23:35"},
		{"rfc3339 z", "2026-12-16T04:23:35Z", "2026-12-16 04:23:35"},
		{"rfc3339 nano z", "2026-12-16T04:23:35.000000000Z", "2026-12-16 04:23:35"},
		{"rfc3339 local offset", "2026-12-16T12:23:35+08:00", "2026-12-16 04:23:35"},
		{"rfc3339 nano local offset", "2026-12-16T12:23:35.123456789+08:00", "2026-12-16 04:23:35"},
		{"empty", "", ""},
		{"unparseable", "not a time", "not a time"},
	}
	for _, tc := range cases {
		if got := normalizeTimeText(tc.in); got != tc.want {
			t.Errorf("%s: normalizeTimeText(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

// TestGormStoreReadBackNormalizesRFC3339 drives the P1 fix at the store level:
// a row whose first_fail_at / last_fail_at come back as RFC3339 text (what the
// production parseTime=true read produces) must be normalized to the v11
// TimeLayout literal by List (and Find via UpdateStatus) — otherwise the admin
// list would return "2026-01-01T01:02:03Z" instead of "2026-01-01 01:02:03".
func TestGormStoreReadBackNormalizesRFC3339(t *testing.T) {
	store := NewGormStore(newTestDB(t))
	svc := New(store, newGrantAuthorizer(1, PermRead, PermUpdate))
	ctx := context.Background()

	// Seed the row with RFC3339 datetime text via raw SQL so the text is stored
	// verbatim (the model fields are *string, so the read-back path exercises
	// exactly the text database/sql produces under parseTime=true).
	if err := store.db.Exec(
		`INSERT INTO vod_play_fail (id, vod_id, sid, nid, flag, vod_name, fail_count, switch_count, first_fail_at, last_fail_at, last_fail_ip, status)
		 VALUES (1, 10, 1, 0, 'qq', '片', 1, 0, '2026-01-01T01:02:03Z', '2026-01-10T04:05:06Z', '', 0)`,
	).Error; err != nil {
		t.Fatalf("seed rfc3339 row: %v", err)
	}

	const wantFirst = "2026-01-01 01:02:03"
	const wantLast = "2026-01-10 04:05:06"

	page := mustList(t, svc, ctx, map[string]string{"vod_id": "10"})
	if len(page.Items) != 1 {
		t.Fatalf("List items = %d, want 1", len(page.Items))
	}
	if page.Items[0].FirstFailAt == nil || *page.Items[0].FirstFailAt != wantFirst {
		t.Fatalf("List FirstFailAt = %v, want %q", page.Items[0].FirstFailAt, wantFirst)
	}
	if page.Items[0].LastFailAt == nil || *page.Items[0].LastFailAt != wantLast {
		t.Fatalf("List LastFailAt = %v, want %q", page.Items[0].LastFailAt, wantLast)
	}

	item, err := svc.UpdateStatus(ctx, 1, 1, StatusHandled)
	if err != nil {
		t.Fatalf("UpdateStatus err = %v, want nil", err)
	}
	if item.FirstFailAt == nil || *item.FirstFailAt != wantFirst {
		t.Fatalf("UpdateStatus FirstFailAt = %v, want %q", item.FirstFailAt, wantFirst)
	}
	if item.LastFailAt == nil || *item.LastFailAt != wantLast {
		t.Fatalf("UpdateStatus LastFailAt = %v, want %q", item.LastFailAt, wantLast)
	}
}

// TestGormStoreDeleteByIDsAndClearBatch drives the remaining two mutators.
func TestGormStoreDeleteByIDsAndClearBatch(t *testing.T) {
	store := NewGormStore(newTestDB(t))
	svc := New(store, newGrantAuthorizer(1, PermUpdate))
	ctx := context.Background()

	seed(t, store.db, VodPlayFail{ID: 1, VodID: 1, SID: 1})
	seed(t, store.db, VodPlayFail{ID: 2, VodID: 2, SID: 1})
	seed(t, store.db, VodPlayFail{ID: 3, VodID: 3, SID: 1})

	n, err := svc.BatchDelete(ctx, 1, []uint32{1, 2, 999})
	if err != nil || n != 2 {
		t.Fatalf("BatchDelete = %d, %v; want 2, nil", n, err)
	}

	n, err = svc.ClearAll(ctx, 1)
	if err != nil || n != 1 {
		t.Fatalf("ClearAll = %d, %v; want 1, nil", n, err)
	}
	var remaining int64
	if err := store.db.Model(&VodPlayFail{}).Count(&remaining).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining = %d, want 0", remaining)
	}
}
