package content

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newContentTestDB opens a temp-file SQLite database and creates the six
// catalog content tables plus the actor-related tables the cleanup test needs.
//
// Test limitation: SQLite stands in for MySQL 8.4 here to exercise the adapter's
// SQL shape, whitelist guard and transaction semantics (all-or-nothing reject,
// related-row cleanup, de-association). It does NOT validate MySQL-specific
// SELECT ... FOR UPDATE locking behaviour — that is covered by the shared
// MySQL/Valkey integration run owned by the integrator. This test is the
// production adapter (GormStore), never the in-memory MemoryStore.
func newContentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "content.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	ddl := []string{
		`CREATE TABLE actor (id INTEGER PRIMARY KEY, status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
		`CREATE TABLE art (id INTEGER PRIMARY KEY, status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
		`CREATE TABLE manga (id INTEGER PRIMARY KEY, status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
		`CREATE TABLE role (id INTEGER PRIMARY KEY, status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME, actor_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE topic (id INTEGER PRIMARY KEY, status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
		`CREATE TABLE website (id INTEGER PRIMARY KEY, status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
		// actor-related rows exercised by the cleanup test.
		`CREATE TABLE actor_i18n (actor_id INTEGER NOT NULL, lang TEXT NOT NULL, PRIMARY KEY (actor_id, lang))`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
		`CREATE TABLE vod_person (id INTEGER PRIMARY KEY AUTOINCREMENT, actor_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create test schema %q: %v", stmt, err)
		}
	}
	return db
}

// seedActor inserts a main actor row (recycled or not) and returns its id.
func seedActor(t *testing.T, db *gorm.DB, id int32, recycledAt *time.Time) {
	t.Helper()
	stmt := `INSERT INTO actor (id, status, recycled_at) VALUES (?, 1, ?)`
	if err := db.Exec(stmt, id, recycledAt).Error; err != nil {
		t.Fatalf("seed actor %d: %v", id, err)
	}
}

func TestGormStoreRecycleRestore(t *testing.T) {
	db := newContentTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 17, 0, 0, time.UTC)

	seedActor(t, db, 1, nil)
	seedActor(t, db, 2, nil)

	n, err := store.Recycle(ctx, "actor", []int32{1, 2}, now)
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if n != 2 {
		t.Fatalf("Recycle count = %d, want 2", n)
	}

	// Re-recycle is idempotent (already recycled → not counted).
	n, err = store.Recycle(ctx, "actor", []int32{1, 2}, now)
	if err != nil || n != 0 {
		t.Fatalf("Recycle replay = (%d, %v), want (0, nil)", n, err)
	}

	n, err = store.Restore(ctx, "actor", []int32{1})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if n != 1 {
		t.Fatalf("Restore count = %d, want 1", n)
	}

	// Re-restore is idempotent.
	n, err = store.Restore(ctx, "actor", []int32{1})
	if err != nil || n != 0 {
		t.Fatalf("Restore replay = (%d, %v), want (0, nil)", n, err)
	}
}

// TestTableSpecsPinV11DeleteRelatedRows pins the six-entity related-row cleanup
// against v11's per-entity deleteRelatedRows so the shared implementation never
// silently drops or invents a cascade.
func TestTableSpecsPinV11DeleteRelatedRows(t *testing.T) {
	want := map[string]struct {
		tag, class, relation bool
		chapters             string
		deassociate          []string
	}{
		"art":     {tag: true, class: true, relation: true},
		"manga":   {tag: true, class: true, relation: true, chapters: "manga_chapter"},
		"actor":   {tag: true, class: true, deassociate: []string{"vod_person.actor_id", "role.actor_id"}},
		"role":    {},
		"topic":   {tag: true, relation: true},
		"website": {tag: true, class: true},
	}
	if len(tableSpecs) != len(want) {
		t.Fatalf("tableSpecs has %d entries, want %d", len(tableSpecs), len(want))
	}
	for name, w := range want {
		spec, ok := tableSpecs[name]
		if !ok {
			t.Fatalf("tableSpecs missing %q", name)
		}
		if spec.tag != w.tag || spec.class != w.class || spec.relation != w.relation || spec.chapters != w.chapters {
			t.Fatalf("%s spec = (tag=%v class=%v relation=%v chapters=%q), want (tag=%v class=%v relation=%v chapters=%q)",
				name, spec.tag, spec.class, spec.relation, spec.chapters, w.tag, w.class, w.relation, w.chapters)
		}
		var got []string
		for _, d := range spec.deassociate {
			got = append(got, d.table+"."+d.column)
		}
		if strings.Join(got, ",") != strings.Join(w.deassociate, ",") {
			t.Fatalf("%s deassociate = %v, want %v", name, got, w.deassociate)
		}
	}
}

func TestGormStoreRejectUnknownTable(t *testing.T) {
	db := newContentTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	if _, err := store.Recycle(ctx, "user", []int32{1}, time.Now()); err != ErrUnknownTable {
		t.Fatalf("Recycle(unknown) err = %v, want ErrUnknownTable", err)
	}
	if _, err := store.Restore(ctx, "user", []int32{1}); err != ErrUnknownTable {
		t.Fatalf("Restore(unknown) err = %v, want ErrUnknownTable", err)
	}
	if _, _, err := store.PurgeRecycled(ctx, "user", []int32{1}); err != ErrUnknownTable {
		t.Fatalf("PurgeRecycled(unknown) err = %v, want ErrUnknownTable", err)
	}
}

func TestGormStorePurgeRejectsWholeBatchWhenLive(t *testing.T) {
	db := newContentTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 17, 0, 0, time.UTC)

	seedActor(t, db, 1, &now) // recycled
	seedActor(t, db, 2, nil)  // live → rejects the whole batch
	// Related rows that must survive the rejected batch.
	db.Exec(`INSERT INTO actor_i18n (actor_id, lang) VALUES (1, 'en')`)

	deleted, hasLive, err := store.PurgeRecycled(ctx, "actor", []int32{1, 2})
	if err != nil {
		t.Fatalf("PurgeRecycled: %v", err)
	}
	if !hasLive || len(deleted) != 0 {
		t.Fatalf("PurgeRecycled = (deleted=%v hasLive=%v), want (empty, true)", deleted, hasLive)
	}

	// Nothing deleted: main row 1 still present, related row intact.
	var count int64
	if err := db.Table("actor").Where("id = ?", 1).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("actor 1 count = %d err=%v, want 1", count, err)
	}
	if err := db.Table("actor_i18n").Where("actor_id = ?", 1).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("actor_i18n count = %d err=%v, want 1 (not cleaned on reject)", count, err)
	}
}

func TestGormStorePurgeCleansRelatedRowsAndDeassociates(t *testing.T) {
	db := newContentTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 17, 0, 0, time.UTC)

	seedActor(t, db, 1, &now) // recycled
	// Related rows for actor 1.
	db.Exec(`INSERT INTO actor_i18n (actor_id, lang) VALUES (1, 'en'), (1, 'zh-Hans')`)
	db.Exec(`INSERT INTO content_tag (mid, rid, tag_id) VALUES (8, 1, 10)`)
	db.Exec(`INSERT INTO content_class (mid, rid, class_id) VALUES (8, 1, 20)`)
	db.Exec(`INSERT INTO vod_person (id, actor_id, name) VALUES (1, 1, '原文')`)
	db.Exec(`INSERT INTO role (id, actor_id, name) VALUES (1, 1, '原文角色')`)

	deleted, hasLive, err := store.PurgeRecycled(ctx, "actor", []int32{1})
	if err != nil {
		t.Fatalf("PurgeRecycled: %v", err)
	}
	if hasLive || len(deleted) != 1 || deleted[0].ID != 1 {
		t.Fatalf("PurgeRecycled = (deleted=%v hasLive=%v), want ([1], false)", deleted, hasLive)
	}

	var count int64
	// Main row gone.
	if err := db.Table("actor").Where("id = ?", 1).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("actor 1 still present (count=%d), want 0", count)
	}
	// i18n / tag / class rows deleted.
	for _, q := range []string{
		`SELECT COUNT(*) FROM actor_i18n WHERE actor_id = 1`,
		`SELECT COUNT(*) FROM content_tag WHERE mid = 8 AND rid = 1`,
		`SELECT COUNT(*) FROM content_class WHERE mid = 8 AND rid = 1`,
	} {
		if err := db.Raw(q).Scan(&count).Error; err != nil || count != 0 {
			t.Fatalf("%q count = %d err=%v, want 0", q, count, err)
		}
	}
	// De-association: vod_person.actor_id and role.actor_id reset to 0, name kept.
	var vp struct {
		ActorID int32
		Name    string
	}
	if err := db.Raw(`SELECT actor_id, name FROM vod_person WHERE id = 1`).Scan(&vp).Error; err != nil {
		t.Fatalf("read vod_person: %v", err)
	}
	if vp.ActorID != 0 || vp.Name != "原文" {
		t.Fatalf("vod_person = (actor_id=%d name=%q), want (0, 原文)", vp.ActorID, vp.Name)
	}
	var rl struct {
		ActorID int32
		Name    string
	}
	if err := db.Raw(`SELECT actor_id, name FROM role WHERE id = 1`).Scan(&rl).Error; err != nil {
		t.Fatalf("read role: %v", err)
	}
	if rl.ActorID != 0 || rl.Name != "原文角色" {
		t.Fatalf("role = (actor_id=%d name=%q), want (0, 原文角色)", rl.ActorID, rl.Name)
	}
}

func TestGormStorePurgeMissingIDsReturnsEmpty(t *testing.T) {
	db := newContentTestDB(t)
	store := NewGormStore(db)
	deleted, hasLive, err := store.PurgeRecycled(context.Background(), "actor", []int32{404, 405})
	if err != nil {
		t.Fatalf("PurgeRecycled(missing): %v", err)
	}
	if hasLive || len(deleted) != 0 {
		t.Fatalf("PurgeRecycled(missing) = (%v, %v), want (empty, false)", deleted, hasLive)
	}
}
