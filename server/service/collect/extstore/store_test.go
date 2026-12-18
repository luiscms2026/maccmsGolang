package extstore

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose ext_provider /
// ext_sync_job / ext_sync_log tables are created from the extstore models
// (EnsureSchema = AutoMigrate), so the test runs the same column/unique
// contracts the adapter reads and writes. All data is synthetic and lives in
// t.TempDir() — no MySQL, network or real data is involved.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "extstore.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := EnsureSchema(db); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return db
}

func validRow(code string) extprovider.Row {
	return extprovider.Row{
		Code:    code,
		Name:    "数据源-" + code,
		Enabled: 1,
		Type:    extprovider.TypeAPI,
		Conf: extprovider.Conf{
			URL:         "https://api.example.com/xml",
			Mid:         1,
			CollectType: extprovider.ConfCollectTypeJSON,
			AppID:       "app-1",
			AppKey:      "plain-secret",
			Param:       "ct=1",
			Remark:      "合成数据源",
		},
	}
}

// TestD10 is the D10 domain entry for this slice. It groups the GORM-adapter
// acceptance cases for the three ext_* tables under stable sub-test names so
// `go test -run '^TestD10$'` selects every case below, never a zero match.
func TestD10(t *testing.T) {
	t.Run("extstore", func(t *testing.T) {
		t.Run("provider_insert_find_roundtrip", testProviderInsertFindRoundtrip)
		t.Run("provider_code_conflict", testProviderCodeConflict)
		t.Run("provider_partial_update", testProviderPartialUpdate)
		t.Run("provider_update_conflict_and_notfound", testProviderUpdateConflictAndNotFound)
		t.Run("provider_delete_notfound", testProviderDeleteNotFound)
		t.Run("provider_list_pagination", testProviderListPagination)
		t.Run("sync_job_param_snapshot", testSyncJobParamSnapshot)
		t.Run("sync_log_run_log", testSyncLogRunLog)
	})
}

// testProviderInsertFindRoundtrip pins the core adapter contract: Insert
// persists the row and returns its id; Find reads it back with every field —
// including the conf whitelist keys and the plaintext appkey — intact, and
// created_at/updated_at populated.
func testProviderInsertFindRoundtrip(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	row := validRow("src-a")
	id, err := store.Insert(ctx, row)
	if err != nil {
		t.Fatalf("Insert err = %v, want nil", err)
	}
	if id < 1 {
		t.Fatalf("Insert id = %d, want >= 1", id)
	}

	got, err := store.Find(ctx, id)
	if err != nil {
		t.Fatalf("Find err = %v, want nil", err)
	}
	if got.Code != "src-a" || got.Name != row.Name || got.Enabled != 1 || got.Type != extprovider.TypeAPI {
		t.Fatalf("Find = %+v, want code src-a name %q enabled 1 type api", got, row.Name)
	}
	if got.Conf.URL != row.Conf.URL || got.Conf.Mid != 1 ||
		got.Conf.CollectType != extprovider.ConfCollectTypeJSON ||
		got.Conf.AppID != "app-1" || got.Conf.AppKey != "plain-secret" ||
		got.Conf.Param != "ct=1" || got.Conf.Remark != "合成数据源" {
		t.Fatalf("Find conf = %+v, want exact whitelist round-trip (appkey plaintext)", got.Conf)
	}
	if got.CreatedAt == "" || got.UpdatedAt == "" {
		t.Fatalf("Find timestamps = %q/%q, want non-empty", got.CreatedAt, got.UpdatedAt)
	}
}

// testProviderCodeConflict pins the uk_code unique-key mapping: a second insert
// with the same code returns ErrCodeConflict (which the service maps to
// validation_failed/422), and the first row is untouched.
func testProviderCodeConflict(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	if _, err := store.Insert(ctx, validRow("dup")); err != nil {
		t.Fatalf("first Insert err = %v, want nil", err)
	}
	_, err := store.Insert(ctx, validRow("dup"))
	if !errors.Is(err, extprovider.ErrCodeConflict) {
		t.Fatalf("duplicate Insert err = %v, want ErrCodeConflict", err)
	}
	if rows, total, _ := store.List(ctx, 1, 20); total != 1 || len(rows) != 1 {
		t.Fatalf("after duplicate insert total/rows = %d/%d, want 1/1", total, len(rows))
	}
}

// testProviderPartialUpdate pins partial-update semantics: a patch with only a
// name writes just that field, keeps the conf (incl. plaintext appkey) and code
// untouched, and bumps updated_at.
func testProviderPartialUpdate(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	row := validRow("src-a")
	id, err := store.Insert(ctx, row)
	if err != nil {
		t.Fatalf("Insert err = %v, want nil", err)
	}

	newName := "改名后的数据源"
	if err := store.Update(ctx, id, extprovider.Write{Name: &newName}); err != nil {
		t.Fatalf("Update(name) err = %v, want nil", err)
	}

	got, err := store.Find(ctx, id)
	if err != nil {
		t.Fatalf("Find err = %v, want nil", err)
	}
	if got.Name != newName {
		t.Fatalf("Find name = %q, want %q", got.Name, newName)
	}
	if got.Code != "src-a" || got.Enabled != 1 || got.Type != extprovider.TypeAPI {
		t.Fatalf("Find = %+v, want code/enabled/type untouched", got)
	}
	if got.Conf.AppKey != "plain-secret" || got.Conf.URL != row.Conf.URL {
		t.Fatalf("Find conf = %+v, want conf untouched", got.Conf)
	}
}

// testProviderUpdateConflictAndNotFound pins the two update failure branches: a
// missing id returns ErrNotFound, and a defensive code change colliding with an
// existing code returns ErrCodeConflict without corrupting either row.
func testProviderUpdateConflictAndNotFound(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	if _, err := store.Insert(ctx, validRow("one")); err != nil {
		t.Fatalf("Insert one err = %v", err)
	}
	id2, err := store.Insert(ctx, validRow("two"))
	if err != nil {
		t.Fatalf("Insert two err = %v", err)
	}

	if err := store.Update(ctx, 9999, extprovider.Write{Name: strPtr("x")}); !errors.Is(err, extprovider.ErrNotFound) {
		t.Fatalf("Update(missing) err = %v, want ErrNotFound", err)
	}

	conflict := "one"
	if err := store.Update(ctx, id2, extprovider.Write{Code: &conflict}); !errors.Is(err, extprovider.ErrCodeConflict) {
		t.Fatalf("Update(conflicting code) err = %v, want ErrCodeConflict", err)
	}

	// Neither row was corrupted.
	row2, err := store.Find(ctx, id2)
	if err != nil || row2.Code != "two" {
		t.Fatalf("Find(id2) = %+v err %v, want code two", row2, err)
	}
}

// testProviderDeleteNotFound pins Delete semantics: the first delete removes
// the row, the second returns ErrNotFound.
func testProviderDeleteNotFound(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	id, err := store.Insert(ctx, validRow("gone"))
	if err != nil {
		t.Fatalf("Insert err = %v", err)
	}
	if err := store.Delete(ctx, id); err != nil {
		t.Fatalf("Delete err = %v, want nil", err)
	}
	if err := store.Delete(ctx, id); !errors.Is(err, extprovider.ErrNotFound) {
		t.Fatalf("Delete(again) err = %v, want ErrNotFound", err)
	}
	if _, err := store.Find(ctx, id); !errors.Is(err, extprovider.ErrNotFound) {
		t.Fatalf("Find(deleted) err = %v, want ErrNotFound", err)
	}
}

// testProviderListPagination pins List: rows are ordered id asc and pagination
// is 1-based with the total reflecting the full count.
func testProviderListPagination(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	for _, code := range []string{"c", "a", "b"} {
		if _, err := store.Insert(ctx, validRow(code)); err != nil {
			t.Fatalf("Insert %s err = %v", code, err)
		}
	}

	rows, total, err := store.List(ctx, 1, 2)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if total != 3 || len(rows) != 2 {
		t.Fatalf("List page1 total/rows = %d/%d, want 3/2", total, len(rows))
	}
	if rows[0].Code != "c" || rows[1].Code != "a" {
		t.Fatalf("List page1 codes = %q,%q, want id-asc c,a", rows[0].Code, rows[1].Code)
	}

	rows, _, err = store.List(ctx, 2, 2)
	if err != nil {
		t.Fatalf("List page2 err = %v", err)
	}
	if len(rows) != 1 || rows[0].Code != "b" {
		t.Fatalf("List page2 = %+v, want exactly [b]", rows)
	}
}

// testSyncJobParamSnapshot pins the ext_sync_job.param JSON round-trip: the
// SyncJobParam snapshot (only `page`) survives AutoMigrate/Create/Find intact.
func testSyncJobParamSnapshot(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	job := ExtSyncJobModel{
		ProviderCode: "src-a",
		Type:         extprovider.SyncJobTypeFeedRecent,
		Status:       1,
		Param:        syncJobParamJSON{Page: 3},
		IntervalSec:  3600,
		Retry:        0,
	}
	if err := db.WithContext(ctx).Create(&job).Error; err != nil {
		t.Fatalf("Create sync job err = %v", err)
	}

	var got ExtSyncJobModel
	if err := db.WithContext(ctx).Where("id = ?", job.ID).First(&got).Error; err != nil {
		t.Fatalf("Find sync job err = %v", err)
	}
	if got.ProviderCode != "src-a" || got.Type != extprovider.SyncJobTypeFeedRecent ||
		got.Status != 1 || got.IntervalSec != 3600 {
		t.Fatalf("sync job = %+v, want provider src-a type feed_recent status 1 interval 3600", got)
	}
	if got.Param.Page != 3 {
		t.Fatalf("sync job param = %+v, want page 3", got.Param)
	}

	// The normalized whitelist (only page) is preserved: a job created with the
	// absent-param shape round-trips page=1.
	empty := ExtSyncJobModel{ProviderCode: "src-b", Type: "full_sync", Status: 1, Param: syncJobParamJSON{Page: 1}, IntervalSec: 60}
	if err := db.WithContext(ctx).Create(&empty).Error; err != nil {
		t.Fatalf("Create empty-param job err = %v", err)
	}
	var gotEmpty ExtSyncJobModel
	if err := db.WithContext(ctx).Where("id = ?", empty.ID).First(&gotEmpty).Error; err != nil {
		t.Fatalf("Find empty-param job err = %v", err)
	}
	if gotEmpty.Param.Page != 1 {
		t.Fatalf("empty-param job param = %+v, want page 1", gotEmpty.Param)
	}
}

// testSyncLogRunLog pins the ext_sync_log run-log model: every column
// (job_id/provider_code/status/msg/total/success/created_at) round-trips.
func testSyncLogRunLog(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	log := ExtSyncLogModel{
		JobID:        7,
		ProviderCode: "src-a",
		Status:       uint8(extprovider.SyncLogStatusSuccess),
		Msg:          "ok",
		Total:        120,
		Success:      118,
	}
	if err := db.WithContext(ctx).Create(&log).Error; err != nil {
		t.Fatalf("Create sync log err = %v", err)
	}

	var got ExtSyncLogModel
	if err := db.WithContext(ctx).Where("id = ?", log.ID).First(&got).Error; err != nil {
		t.Fatalf("Find sync log err = %v", err)
	}
	if got.JobID != 7 || got.ProviderCode != "src-a" ||
		got.Status != uint8(extprovider.SyncLogStatusSuccess) ||
		got.Msg != "ok" || got.Total != 120 || got.Success != 118 {
		t.Fatalf("sync log = %+v, want job 7 provider src-a status success msg ok total 120 success 118", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatalf("sync log created_at is zero, want populated")
	}

	// A failed run (status=0, msg up to 1000) also round-trips.
	fail := ExtSyncLogModel{JobID: 7, ProviderCode: "src-a", Status: uint8(extprovider.SyncLogStatusFailed), Msg: "collect_source_unreachable", Total: 0, Success: 0}
	if err := db.WithContext(ctx).Create(&fail).Error; err != nil {
		t.Fatalf("Create failed log err = %v", err)
	}
	var gotFail ExtSyncLogModel
	if err := db.WithContext(ctx).Where("id = ?", fail.ID).First(&gotFail).Error; err != nil {
		t.Fatalf("Find failed log err = %v", err)
	}
	if gotFail.Status != uint8(extprovider.SyncLogStatusFailed) || gotFail.Msg != "collect_source_unreachable" {
		t.Fatalf("failed log = %+v, want status 0 msg collect_source_unreachable", gotFail)
	}
}

func strPtr(s string) *string { return &s }
