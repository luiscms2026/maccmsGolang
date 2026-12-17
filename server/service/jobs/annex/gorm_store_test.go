package annex

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// annexSchemaDDL is the SQLite-compatible rendering of the v11 `annex` table
// (the production MySQL DDL lives in migrations.go; SQLite rejects the MySQL
// ENGINE/COMMENT/TINYINT UNSIGNED/KEY syntax, so the regression schema is a
// faithful translation). The nullable columns hash/mid/rid/created_at mirror
// v11's NULL semantics, and the uk_hash unique index permits multiple NULLs —
// the properties the GormStore NULL mapping relies on.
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
	`CREATE INDEX idx_path ON annex (path)`,
	`CREATE INDEX idx_created ON annex (created_at)`,
	`CREATE INDEX idx_mid_rid ON annex (mid, rid)`,
	`CREATE INDEX idx_mid_created ON annex (mid, created_at)`,
}

// openAnnexTestDB opens a temp-file SQLite database with the synthetic annex
// schema.
func openAnnexTestDB(t *testing.T) *gorm.DB {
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
	return db
}

// TestGormStoreCRUDIdempotent is the acceptance "合成 SQLite 内
// Create→FindByID→UpdateObject→Delete 幂等": a full CRUD round-trip on the
// GormStore, plus idempotent re-delete and UpdateObject-on-missing → ErrNotFound.
func TestGormStoreCRUDIdempotent(t *testing.T) {
	db := openAnnexTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	// Create → FindByID round-trips every field, including the NULL-mapped ones.
	created, err := store.Create(ctx, &Record{
		Disk:         "s3",
		Path:         "uploads/2026/a.txt",
		Hash:         "abc123",
		Size:         3,
		MIME:         "text/plain",
		Ext:          "txt",
		OriginalName: "a.txt",
		MID:          MidNone,
		RID:          0,
		CreatedAt:    fixedNow,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create did not assign an id")
	}

	got, err := store.FindByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got == nil {
		t.Fatal("FindByID returned nil for a created row")
	}
	if got.Disk != "s3" || got.Path != "uploads/2026/a.txt" || got.Hash != "abc123" ||
		got.Size != 3 || got.MIME != "text/plain" || got.Ext != "txt" ||
		got.OriginalName != "a.txt" || got.MID != MidNone || got.RID != 0 {
		t.Fatalf("FindByID round-trip mismatch: %+v", got)
	}
	if !got.CreatedAt.Equal(fixedNow) {
		t.Fatalf("CreatedAt = %v, want %v", got.CreatedAt, fixedNow)
	}

	// UpdateObject switches the object reference and returns the full row.
	updated, err := store.UpdateObject(ctx, created.ID, "uploads/2026/b.txt", "def456", 4, "text/plain", "txt")
	if err != nil {
		t.Fatalf("UpdateObject: %v", err)
	}
	if updated.Path != "uploads/2026/b.txt" || updated.Hash != "def456" || updated.Size != 4 {
		t.Fatalf("UpdateObject returned %+v, want switched path/hash/size", updated)
	}
	if updated.Disk != "s3" || updated.OriginalName != "a.txt" || updated.MID != MidNone {
		t.Fatalf("UpdateObject clobbered unrelated fields: %+v", updated)
	}

	// Delete removes the row; a second Delete is a no-op (idempotent).
	if err := store.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got, err := store.FindByID(ctx, created.ID); err != nil || got != nil {
		t.Fatalf("FindByID after Delete = (%v, %v), want (nil, nil)", got, err)
	}
	if err := store.Delete(ctx, created.ID); err != nil {
		t.Fatalf("second Delete should be a no-op, got %v", err)
	}

	// UpdateObject on a missing row reports ErrNotFound.
	if _, err := store.UpdateObject(ctx, created.ID, "x", "y", 1, "m", "e"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateObject(missing) err = %v, want ErrNotFound", err)
	}
}

// TestGormStoreListUnreferenced is the acceptance "ListUnreferenced 按 mid=0
// 且 before 过滤": only unreferenced rows strictly older than the threshold are
// returned, ordered by id ascending. Referenced and LegacyUpload rows are
// excluded regardless of age, and recent unreferenced rows are excluded too.
func TestGormStoreListUnreferenced(t *testing.T) {
	db := openAnnexTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	before := fixedNow
	old := fixedNow.Add(-3 * 24 * time.Hour)

	rows := []Record{
		{Disk: "s3", Path: "p1", Hash: "h1", Size: 1, MIME: "t", Ext: "txt", MID: MidNone, RID: 0, CreatedAt: old},         // want: old unreferenced
		{Disk: "s3", Path: "p2", Hash: "h2", Size: 1, MIME: "t", Ext: "txt", MID: MidVod, RID: 1, CreatedAt: old},          // exclude: referenced
		{Disk: "s3", Path: "p3", Hash: "h3", Size: 1, MIME: "t", Ext: "txt", MID: MidLegacyUpload, RID: 0, CreatedAt: old}, // exclude: legacy (mid != 0)
		{Disk: "s3", Path: "p4", Hash: "h4", Size: 1, MIME: "t", Ext: "txt", MID: MidNone, RID: 0, CreatedAt: fixedNow},    // exclude: not before threshold
	}
	var ids []int64
	for _, r := range rows {
		rec, err := store.Create(ctx, &r)
		if err != nil {
			t.Fatalf("Create %q: %v", r.Path, err)
		}
		ids = append(ids, rec.ID)
	}

	got, err := store.ListUnreferenced(ctx, before)
	if err != nil {
		t.Fatalf("ListUnreferenced: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListUnreferenced returned %d rows (%+v), want 1", len(got), got)
	}
	if got[0].Path != "p1" || got[0].ID != ids[0] {
		t.Fatalf("ListUnreferenced returned %+v, want the old unreferenced row", got[0])
	}

	// The strict-before bound: a row exactly at `before` is excluded.
	exact, err := store.Create(ctx, &Record{Disk: "s3", Path: "p5", Hash: "h5", Size: 1, MIME: "t", Ext: "txt", MID: MidNone, RID: 0, CreatedAt: before})
	if err != nil {
		t.Fatalf("Create exact-bound: %v", err)
	}
	got, err = store.ListUnreferenced(ctx, before)
	if err != nil {
		t.Fatalf("ListUnreferenced (exact bound): %v", err)
	}
	for _, r := range got {
		if r.ID == exact.ID {
			t.Fatalf("ListUnreferenced returned row with created_at == before (%+v), want strictly before", r)
		}
	}
}

// TestGormStoreNullMapping locks the v11-aligned NULL round-trip: empty hash,
// mid 0 and rid 0 are persisted as SQL NULL and read back as the Go zero
// values, while non-zero values round-trip verbatim. This is the annextool
// back-fill contract (doc.go) and the basis of `mid IS NULL` pruning.
func TestGormStoreNullMapping(t *testing.T) {
	db := openAnnexTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	// Zero sentinels → NULL → back to zero values.
	empty, err := store.Create(ctx, &Record{Disk: "s3", Path: "p1", Hash: "", Size: 1, MIME: "", Ext: "", MID: MidNone, RID: 0, CreatedAt: fixedNow})
	if err != nil {
		t.Fatalf("Create(empty): %v", err)
	}
	var rawHash, rawMid, rawRid any
	if err := db.Raw("SELECT hash, mid, rid FROM annex WHERE id = ?", empty.ID).Row().Scan(&rawHash, &rawMid, &rawRid); err != nil {
		t.Fatalf("raw scan: %v", err)
	}
	if rawHash != nil || rawMid != nil || rawRid != nil {
		t.Fatalf("zero sentinels not persisted as NULL: hash=%v mid=%v rid=%v", rawHash, rawMid, rawRid)
	}
	got, err := store.FindByID(ctx, empty.ID)
	if err != nil || got == nil {
		t.Fatalf("FindByID(empty): (%v, %v)", got, err)
	}
	if got.Hash != "" || got.MID != MidNone || got.RID != 0 {
		t.Fatalf("NULL not folded back to zero values: %+v", got)
	}

	// Non-zero values round-trip verbatim (no NULL folding).
	full, err := store.Create(ctx, &Record{Disk: "s3", Path: "p2", Hash: "hash", Size: 2, MIME: "image/png", Ext: "png", OriginalName: "o", MID: MidVod, RID: 7, CreatedAt: fixedNow})
	if err != nil {
		t.Fatalf("Create(full): %v", err)
	}
	gotFull, err := store.FindByID(ctx, full.ID)
	if err != nil || gotFull == nil {
		t.Fatalf("FindByID(full): (%v, %v)", gotFull, err)
	}
	if gotFull.Hash != "hash" || gotFull.MID != MidVod || gotFull.RID != 7 || gotFull.OriginalName != "o" {
		t.Fatalf("non-zero values did not round-trip: %+v", gotFull)
	}
}

// TestGormStoreUniqueHashBackfill proves the uk_hash unique index behaves like
// MySQL: repeated back-fill of hash-less rows (empty hash → NULL) does NOT
// collide, while a duplicate non-NULL hash is rejected. This is the exact
// failure the NULL mapping prevents (annextool/doc.go).
func TestGormStoreUniqueHashBackfill(t *testing.T) {
	db := openAnnexTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := store.Create(ctx, &Record{Disk: "s3", Path: "p" + string(rune('a'+i)), Hash: "", Size: 1, MIME: "", Ext: "", MID: MidNone, RID: 0, CreatedAt: fixedNow}); err != nil {
			t.Fatalf("back-fill Create #%d (empty hash) collided on uk_hash: %v", i, err)
		}
	}

	if _, err := store.Create(ctx, &Record{Disk: "s3", Path: "px", Hash: "dup", Size: 1, MIME: "", Ext: "", MID: MidNone, RID: 0, CreatedAt: fixedNow}); err != nil {
		t.Fatalf("Create(dup first): %v", err)
	}
	if _, err := store.Create(ctx, &Record{Disk: "s3", Path: "py", Hash: "dup", Size: 1, MIME: "", Ext: "", MID: MidNone, RID: 0, CreatedAt: fixedNow}); err == nil {
		t.Fatal("duplicate non-NULL hash was not rejected by uk_hash")
	}
}

// TestGormStoreForceDelete is the acceptance "带真实引用 Delete 需 force=1"
// over the production GormStore + the Service: a referenced row is refused
// without force (ErrInUse, nothing touched), and cleared with force=1.
func TestGormStoreForceDelete(t *testing.T) {
	db := openAnnexTestDB(t)
	store := NewGormStore(db)
	objects := NewMemoryObjectStore()
	svc := New(store, objects, WithNow(func() time.Time { return fixedNow }))

	rec, err := svc.Create(context.Background(), NewInput{MIME: "image/jpeg", Ext: "jpg", MID: MidVod, RID: 5}, []byte("cover"))
	if err != nil {
		t.Fatalf("svc.Create: %v", err)
	}

	if err := svc.Delete(context.Background(), rec.ID, false); !errors.Is(err, ErrInUse) {
		t.Fatalf("Delete(referenced, no force) = %v, want ErrInUse", err)
	}
	if r, err := store.FindByID(context.Background(), rec.ID); err != nil || r == nil {
		t.Fatalf("referenced row mutated on refused delete: (%v, %v)", r, err)
	}
	if !objects.Has(rec.Path) {
		t.Fatal("referenced object deleted on refused delete")
	}

	if err := svc.Delete(context.Background(), rec.ID, true); err != nil {
		t.Fatalf("Delete(referenced, force) = %v, want nil", err)
	}
	if r, err := store.FindByID(context.Background(), rec.ID); err != nil || r != nil {
		t.Fatalf("row still present after force delete: (%v, %v)", r, err)
	}
	if objects.Has(rec.Path) {
		t.Fatal("object still present after force delete")
	}
}
