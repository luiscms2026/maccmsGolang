package themedisplaysyncannex

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// annexSchemaDDL is the SQLite-compatible rendering of the `annex` table columns
// this package's GormStore touches (the production MySQL DDL lives in the annex
// package's migrations.go; SQLite rejects the MySQL ENGINE/COMMENT syntax). The
// nullable mid/rid columns mirror v11's NULL semantics.
var annexSchemaDDL = []string{
	`CREATE TABLE annex (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		disk TEXT NOT NULL DEFAULT 'oss',
		path TEXT NOT NULL DEFAULT '',
		hash TEXT,
		size INTEGER NOT NULL DEFAULT 0,
		mime TEXT NOT NULL DEFAULT '',
		ext TEXT NOT NULL DEFAULT '',
		original_name TEXT NOT NULL DEFAULT '',
		mid INTEGER,
		rid INTEGER,
		created_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_hash ON annex (hash)`,
	`CREATE INDEX idx_mid_rid ON annex (mid, rid)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic annex schema
// and inserts the given rows. The reference columns follow v11's exact SQL
// convention: an unreferenced row (MID==0) is stored as mid=NULL, rid=NULL; a
// referenced row (MID!=0) stores mid and rid literally — including the
// theme-display rid=0 that claimReference writes as the literal 0.
func openTestDB(t *testing.T, rows ...annex.Record) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "annex.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range annexSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create annex schema (%q): %v", s, err)
		}
	}
	for _, r := range rows {
		if err := seedRow(db, r); err != nil {
			t.Fatalf("seed annex row %d: %v", r.ID, err)
		}
	}
	return db
}

// seedRow inserts one annex row with v11's mid/rid NULL-vs-literal convention.
func seedRow(db *gorm.DB, r annex.Record) error {
	var mid, rid any
	if r.MID == annex.MidNone {
		mid, rid = nil, nil
	} else {
		mid, rid = r.MID, r.RID
	}
	return db.Exec(
		"INSERT INTO annex (id, disk, path, mid, rid) VALUES (?, ?, ?, ?, ?)",
		r.ID, r.Disk, r.Path, mid, rid,
	).Error
}

func TestGormStoreFindByDiskPath(t *testing.T) {
	db := openTestDB(t, annex.Record{ID: 1, Disk: "s3", Path: "uploads/a.jpg", MID: annex.MidThemeDisplay, RID: 0})
	store := NewGormStore(db)
	ctx := context.Background()

	got, err := store.FindByDiskPath(ctx, "s3", "uploads/a.jpg")
	if err != nil || got == nil {
		t.Fatalf("FindByDiskPath hit = (%v, %v), want (row, nil)", got, err)
	}
	if got.ID != 1 || got.Disk != "s3" || got.Path != "uploads/a.jpg" {
		t.Fatalf("FindByDiskPath = %+v, want id 1 s3 uploads/a.jpg", got)
	}
	if got.MID != annex.MidThemeDisplay || got.RID != 0 {
		t.Fatalf("FindByDiskPath ref = (mid=%d, rid=%d), want (36, 0)", got.MID, got.RID)
	}

	miss, err := store.FindByDiskPath(ctx, "s3", "uploads/none.jpg")
	if err != nil || miss != nil {
		t.Fatalf("FindByDiskPath miss = (%v, %v), want (nil, nil)", miss, err)
	}
}

func TestGormStoreListByMID(t *testing.T) {
	db := openTestDB(t,
		annex.Record{ID: 3, Disk: "s3", Path: "c.jpg", MID: annex.MidThemeDisplay, RID: 0},
		annex.Record{ID: 1, Disk: "s3", Path: "a.jpg", MID: annex.MidThemeDisplay, RID: 0},
		annex.Record{ID: 2, Disk: "s3", Path: "b.jpg", MID: annex.MidVod, RID: 9},
	)
	store := NewGormStore(db)

	got, err := store.ListByMID(context.Background(), annex.MidThemeDisplay)
	if err != nil {
		t.Fatalf("ListByMID: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListByMID returned %d rows (%+v), want 2", len(got), got)
	}
	if got[0].ID != 1 || got[1].ID != 3 {
		t.Fatalf("ListByMID order = %+v, want id ascending [1 3]", got)
	}
}

// TestGormStoreListByMIDLimit verifies the safety-cap bound: a runaway ledger
// (more than MaxReferences rows) returns at most MaxReferences+1 rows, never the
// full table.
func TestGormStoreListByMIDLimit(t *testing.T) {
	rows := make([]annex.Record, 0, MaxReferences+2)
	for i := 0; i < MaxReferences+2; i++ {
		rows = append(rows, annex.Record{ID: int64(i + 1), Disk: "s3", Path: "p.jpg", MID: annex.MidThemeDisplay, RID: 0})
	}
	db := openTestDB(t, rows...)
	store := NewGormStore(db)

	got, err := store.ListByMID(context.Background(), annex.MidThemeDisplay)
	if err != nil {
		t.Fatalf("ListByMID: %v", err)
	}
	if len(got) != MaxReferences+1 {
		t.Fatalf("ListByMID returned %d rows, want %d (limit)", len(got), MaxReferences+1)
	}
}

func TestGormStoreClaimReferenceConditional(t *testing.T) {
	// Row 1 is unreferenced (mid/rid NULL); row 2 is already referenced by vod.
	db := openTestDB(t,
		annex.Record{ID: 1, Disk: "s3", Path: "free.jpg"},
		annex.Record{ID: 2, Disk: "s3", Path: "taken.jpg", MID: annex.MidVod, RID: 5},
	)
	store := NewGormStore(db)
	ctx := context.Background()

	claimed, err := store.ClaimReference(ctx, 1, annex.MidThemeDisplay, 0)
	if err != nil || !claimed {
		t.Fatalf("ClaimReference(unreferenced) = (%v, %v), want (true, nil)", claimed, err)
	}
	var mid int32
	var rid int64
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 1").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan claimed row: %v", err)
	}
	if mid != annex.MidThemeDisplay || rid != 0 {
		t.Fatalf("claimed row = (mid=%d, rid=%d), want (36, 0)", mid, rid)
	}

	// Already referenced: not stolen, values unchanged.
	claimed, err = store.ClaimReference(ctx, 2, annex.MidThemeDisplay, 0)
	if err != nil || claimed {
		t.Fatalf("ClaimReference(referenced) = (%v, %v), want (false, nil)", claimed, err)
	}
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 2").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan taken row: %v", err)
	}
	if mid != annex.MidVod || rid != 5 {
		t.Fatalf("taken row = (mid=%d, rid=%d), want unchanged (1, 5)", mid, rid)
	}

	// Missing row: no-op, false.
	claimed, err = store.ClaimReference(ctx, 999, annex.MidThemeDisplay, 0)
	if err != nil || claimed {
		t.Fatalf("ClaimReference(missing) = (%v, %v), want (false, nil)", claimed, err)
	}
}

func TestGormStoreReleaseReferenceConditional(t *testing.T) {
	db := openTestDB(t,
		annex.Record{ID: 1, Disk: "s3", Path: "td.jpg", MID: annex.MidThemeDisplay, RID: 0},
		annex.Record{ID: 2, Disk: "s3", Path: "vod.jpg", MID: annex.MidVod, RID: 9},
	)
	store := NewGormStore(db)
	ctx := context.Background()

	// Exact (mid, rid) match: released to NULL.
	released, err := store.ReleaseReference(ctx, 1, annex.MidThemeDisplay, 0)
	if err != nil || !released {
		t.Fatalf("ReleaseReference(exact) = (%v, %v), want (true, nil)", released, err)
	}
	var mid, rid any
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 1").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan released row: %v", err)
	}
	if mid != nil || rid != nil {
		t.Fatalf("released row = (mid=%v, rid=%v), want (NULL, NULL)", mid, rid)
	}

	// Wrong mid: not released.
	released, err = store.ReleaseReference(ctx, 2, annex.MidThemeDisplay, 0)
	if err != nil || released {
		t.Fatalf("ReleaseReference(wrong mid) = (%v, %v), want (false, nil)", released, err)
	}
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 2").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan vod row: %v", err)
	}
	if mid == nil || rid == nil {
		t.Fatalf("vod row = (mid=%v, rid=%v), want unchanged (1, 9)", mid, rid)
	}

	// Missing row: no-op, false.
	released, err = store.ReleaseReference(ctx, 999, annex.MidThemeDisplay, 0)
	if err != nil || released {
		t.Fatalf("ReleaseReference(missing) = (%v, %v), want (false, nil)", released, err)
	}
}

// TestGormStoreReleaseReferenceExactRID locks the exact-(mid, rid) contract
// (review P2.3): a theme-display row whose rid is NULL (not the literal 0 this
// package's claim writes) is NOT released — mirroring v11's
// `(int)($annex['rid'] ?? -1) === $rid` which refuses a NULL rid.
func TestGormStoreReleaseReferenceExactRID(t *testing.T) {
	db := openTestDB(t)
	if err := db.Exec("INSERT INTO annex (id, disk, path, mid, rid) VALUES (1, 's3', 'td-null.jpg', ?, NULL)", annex.MidThemeDisplay).Error; err != nil {
		t.Fatalf("seed mid=36 rid=NULL row: %v", err)
	}
	store := NewGormStore(db)

	released, err := store.ReleaseReference(context.Background(), 1, annex.MidThemeDisplay, 0)
	if err != nil || released {
		t.Fatalf("ReleaseReference(mid=36, rid=NULL) = (%v, %v), want (false, nil)", released, err)
	}
	var mid, rid any
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 1").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan row: %v", err)
	}
	if mid == nil || rid != nil {
		t.Fatalf("row = (mid=%v, rid=%v), want unchanged (36, NULL)", mid, rid)
	}
}

// TestGormStoreWithinTxRollback verifies the transaction boundary (review P2.1):
// a mid-pass error rolls the whole claim/release pass back, so no partial claim
// survives a failed reconcile.
func TestGormStoreWithinTxRollback(t *testing.T) {
	db := openTestDB(t, annex.Record{ID: 1, Disk: "s3", Path: "a.jpg"})
	store := NewGormStore(db)

	want := errors.New("boom")
	err := store.WithinTx(context.Background(), func(st Store) error {
		claimed, err := st.ClaimReference(context.Background(), 1, annex.MidThemeDisplay, 0)
		if err != nil {
			return err
		}
		if !claimed {
			return errors.New("expected claim to succeed")
		}
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("WithinTx err = %v, want %v", err, want)
	}

	var mid, rid any
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 1").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan rolled-back row: %v", err)
	}
	if mid != nil || rid != nil {
		t.Fatalf("row after rollback = (mid=%v, rid=%v), want (NULL, NULL)", mid, rid)
	}
}

// TestGormStoreWithinTxCommit verifies a successful transaction commits.
func TestGormStoreWithinTxCommit(t *testing.T) {
	db := openTestDB(t, annex.Record{ID: 1, Disk: "s3", Path: "a.jpg"})
	store := NewGormStore(db)

	if err := store.WithinTx(context.Background(), func(st Store) error {
		claimed, err := st.ClaimReference(context.Background(), 1, annex.MidThemeDisplay, 0)
		if err != nil {
			return err
		}
		if !claimed {
			return errors.New("expected claim to succeed")
		}
		return nil
	}); err != nil {
		t.Fatalf("WithinTx err = %v, want nil", err)
	}

	var mid int32
	var rid int64
	if err := db.Raw("SELECT mid, rid FROM annex WHERE id = 1").Row().Scan(&mid, &rid); err != nil {
		t.Fatalf("scan committed row: %v", err)
	}
	if mid != annex.MidThemeDisplay || rid != 0 {
		t.Fatalf("row after commit = (mid=%d, rid=%d), want (36, 0)", mid, rid)
	}
}
