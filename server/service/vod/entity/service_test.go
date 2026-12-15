package entity

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables: the `type` category dictionary plus the eight vod tables. The vod
// tables are created from the GORM models (so the test exercises the same
// column/unique-index contracts the models declare); `type` is created inline
// because it belongs to D03/catalog and only id/mid/pid matter here.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vod_entity.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.Exec(`CREATE TABLE type (
		id INTEGER PRIMARY KEY,
		mid INTEGER NOT NULL DEFAULT 1,
		pid INTEGER NOT NULL DEFAULT 0
	)`).Error; err != nil {
		t.Fatalf("create type table: %v", err)
	}

	if err := db.AutoMigrate(
		&Vod{}, &VodI18n{}, &VodPerson{},
		&VodPlaySource{}, &VodPlayURL{},
		&VodDownSource{}, &VodDownURL{},
		&VodPlot{},
	); err != nil {
		t.Fatalf("automigrate vod tables: %v", err)
	}
	return db
}

// seedType inserts one synthetic vod category (mid=1).
func seedType(t *testing.T, db *gorm.DB, id uint16, mid, pid uint8) {
	t.Helper()
	if err := db.Exec("INSERT INTO type (id, mid, pid) VALUES (?, ?, ?)", id, mid, pid).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

// loadVod re-reads one vod row from the database (asserting actual DB state).
func loadVod(t *testing.T, db *gorm.DB, id uint32) Vod {
	t.Helper()
	var v Vod
	if err := db.Where("id = ?", id).First(&v).Error; err != nil {
		t.Fatalf("load vod %d: %v", id, err)
	}
	return v
}

func countRows(t *testing.T, db *gorm.DB, model interface{}) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func u16(v uint16) *uint16  { return &v }
func strp(v string) *string { return &v }

// postCommitRecorder counts the post-commit side effects so tests can assert
// that they fire exactly once per committed save and never on a rolled-back
// transaction.
type postCommitRecorder struct {
	bump, index, hook int
}

func (r *postCommitRecorder) sink() PostCommit {
	return PostCommit{
		BumpDomain: func(_ context.Context, _ string) { r.bump++ },
		SyncIndex:  func(_ context.Context, _ string, _ uint32) { r.index++ },
		AfterSave:  func(_ context.Context, _ *Vod) { r.hook++ },
	}
}

// TestD02 is the domain-02 entry for this slice, grouping the create+audit
// acceptance under stable sub-test names so `go test -run '^TestD02$'` selects
// them instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("scheduled_without_published_at_rejected_and_rolls_back", testScheduledWithoutPublishedAtRejected)
		t.Run("scheduled_with_future_published_at_succeeds_and_retains_status", testScheduledWithFuturePublishedAtSucceeds)
	})
}

// testScheduledWithoutPublishedAtRejected is domains/02-vod.md G01 positive:
// POST /admin/vods with a valid type_id and status=4 but no published_at must
// fail with vod_publish_time_required and leave no new row — the whole
// transaction (main table and split tables) rolls back, and no post-commit
// side effect fires.
func testScheduledWithoutPublishedAtRejected(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 1, 1, 0)
	rec := &postCommitRecorder{}
	svc := New(db, rec.sink())
	ctx := context.Background()

	status := 4
	in := VodInput{
		TypeID: u16(1),
		Name:   strp("测试片"),
		Status: &status,
		// A submitted split table proves the rollback covers children too.
		PlaySources: json.RawMessage(`[{"sid":1,"flag":"m3u8","urls":[{"nid":1,"name":"第1集","url":"http://example.com/1.m3u8"}]}]`),
	}

	if _, err := svc.Create(ctx, in); err == nil {
		t.Fatal("Create(status=4, no published_at) = nil error, want vod_publish_time_required")
	} else if got := CodeOf(err); got != "vod_publish_time_required" {
		t.Fatalf("Create code = %q, want vod_publish_time_required", got)
	}

	if n := countRows(t, db, &Vod{}); n != 0 {
		t.Fatalf("vod rows = %d, want 0 (transaction must roll back)", n)
	}
	if n := countRows(t, db, &VodPlaySource{}); n != 0 {
		t.Fatalf("vod_play_source rows = %d, want 0 (children roll back too)", n)
	}
	if rec.bump != 0 || rec.index != 0 || rec.hook != 0 {
		t.Fatalf("post-commit side effects fired on a rolled-back save: %+v", rec)
	}
}

// testScheduledWithFuturePublishedAtSucceeds is domains/02-vod.md G01 counter:
// adding a future published_at makes the same status=4 submit succeed, and the
// status stays 4 (scheduled) with the time retained.
func testScheduledWithFuturePublishedAtSucceeds(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 1, 1, 0)
	rec := &postCommitRecorder{}
	svc := New(db, rec.sink())
	ctx := context.Background()

	status := 4
	future := time.Now().Add(2 * time.Hour)
	in := VodInput{
		TypeID:      u16(1),
		Name:        strp("测试片"),
		Status:      &status,
		PublishedAt: &future,
	}

	detail, err := svc.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create(status=4, future published_at) error = %v, want nil", err)
	}
	if detail.ID == 0 {
		t.Fatal("Create returned id 0, want a real assigned id")
	}

	row := loadVod(t, db, detail.ID)
	if row.Status != 4 {
		t.Fatalf("vod status = %d, want 4 (scheduled retained)", row.Status)
	}
	if row.PublishedAt == nil || !row.PublishedAt.Equal(future) {
		t.Fatalf("vod published_at = %v, want retained %v", row.PublishedAt, future)
	}

	// Post-commit side effects fire exactly once, after commit.
	if rec.bump != 1 || rec.index != 1 || rec.hook != 1 {
		t.Fatalf("post-commit side effects = %+v, want 1/1/1", rec)
	}
}

// TestVodServiceSaveDeleteThenInsert pins the split-table "delete-then-insert"
// full-replace semantics: re-saving a vod with a different play_sources list
// replaces the old source/url rows rather than appending to them.
func TestVodServiceSaveDeleteThenInsert(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 1, 1, 0)
	svc := New(db, PostCommit{})
	ctx := context.Background()

	createIn := VodInput{
		TypeID:      u16(1),
		Name:        strp("片"),
		PlaySources: json.RawMessage(`[{"sid":1,"flag":"m3u8","urls":[{"nid":1,"name":"第1集","url":"http://example.com/1.m3u8"}]}]`),
	}
	detail, err := svc.Create(ctx, createIn)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if n := countRows(t, db, &VodPlaySource{}); n != 1 {
		t.Fatalf("play sources after create = %d, want 1", n)
	}
	if n := countRows(t, db, &VodPlayURL{}); n != 1 {
		t.Fatalf("play urls after create = %d, want 1", n)
	}

	updateIn := VodInput{
		PlaySources: json.RawMessage(`[{"sid":2,"flag":"mp4","urls":[{"nid":1,"name":"第1集","url":"http://example.com/2.mp4"}]}]`),
	}
	if _, err := svc.Update(ctx, detail.ID, updateIn); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if n := countRows(t, db, &VodPlaySource{}); n != 1 {
		t.Fatalf("play sources after update = %d, want 1 (replaced, not appended)", n)
	}
	if n := countRows(t, db, &VodPlayURL{}); n != 1 {
		t.Fatalf("play urls after update = %d, want 1", n)
	}
	var src VodPlaySource
	if err := db.Where("vod_id = ?", detail.ID).First(&src).Error; err != nil {
		t.Fatalf("load play source: %v", err)
	}
	if src.SID != 2 || src.Flag != "mp4" {
		t.Fatalf("play source after update = (sid=%d, flag=%q), want (2, mp4)", src.SID, src.Flag)
	}
}
