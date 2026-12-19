package staticbuild

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 migrations' column shapes (type.id smallint identity,
// type.status tinyint default 1, type.pid smallint default 0, type.en non-null;
// vod.id integer identity, vod.type_id smallint, vod.status tinyint,
// vod.recycled_at nullable datetime; config.scope/name/value strings). The
// adapter never AutoMigrates; the schema here is test-owned.
var schemaDDL = []string{
	`CREATE TABLE type (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '',
		sort INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 1,
		pid INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		type_id INTEGER NOT NULL DEFAULT 0,
		type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1,
		recycled_at TEXT
	)`,
	`CREATE INDEX idx_vod_recycle ON vod (recycled_at)`,
	`CREATE TABLE config (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		scope TEXT NOT NULL,
		name TEXT NOT NULL,
		value TEXT,
		updated_at TEXT
	)`,
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "static-build.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedType(t *testing.T, db *gorm.DB, id, pid, status int64, en string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO type (id, name, en, pid, status) VALUES (?, '', ?, ?, ?)", id, en, pid, status,
	).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

func seedVod(t *testing.T, db *gorm.DB, id, typeID, status int64, en, recycledAt string) {
	t.Helper()
	if recycledAt == "" {
		if err := db.Exec(
			"INSERT INTO vod (id, type_id, name, en, status, recycled_at) VALUES (?, ?, '', ?, ?, NULL)",
			id, typeID, en, status,
		).Error; err != nil {
			t.Fatalf("seed vod %d: %v", id, err)
		}
		return
	}
	if err := db.Exec(
		"INSERT INTO vod (id, type_id, name, en, status, recycled_at) VALUES (?, ?, '', ?, ?, ?)",
		id, typeID, en, status, recycledAt,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

func seedConfig(t *testing.T, db *gorm.DB, name, value string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO config (scope, name, value) VALUES ('static', ?, ?)", name, value,
	).Error; err != nil {
		t.Fatalf("seed config %s: %v", name, err)
	}
}

func typeIDs(rows []TypeRow) []int64 {
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

func vodIDs(rows []VodRow) []int64 {
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ——— FetchTypes ———

func TestGormStoreFetchTypesStatusFilter(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedType(t, db, 1, 0, 1, "visible")
	seedType(t, db, 2, 0, 0, "hidden")
	seedType(t, db, 3, 0, 1, "visible2")

	rows, err := s.FetchTypes(ctx, 0, 10)
	if err != nil {
		t.Fatalf("FetchTypes: %v", err)
	}
	if !equalIDs(typeIDs(rows), []int64{1, 3}) {
		t.Fatalf("FetchTypes = %v, want [1 3] (status=0 excluded)", typeIDs(rows))
	}
}

// ——— FetchVods visibility red line ———

func TestGormStoreFetchVodsStatusFilter(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedType(t, db, 5, 0, 1, "t")
	seedVod(t, db, 1, 5, 1, "", "")
	seedVod(t, db, 2, 5, 0, "", "") // off-shelf
	seedVod(t, db, 3, 5, 1, "", "")

	rows, err := s.FetchVods(ctx, 0, 10)
	if err != nil {
		t.Fatalf("FetchVods: %v", err)
	}
	if !equalIDs(vodIDs(rows), []int64{1, 3}) {
		t.Fatalf("FetchVods = %v, want [1 3] (status=0 excluded)", vodIDs(rows))
	}
}

func TestGormStoreFetchVodsRecycledFilter(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedType(t, db, 5, 0, 1, "t")
	seedVod(t, db, 1, 5, 1, "", "")
	seedVod(t, db, 2, 5, 1, "", "2026-12-20 00:00:00") // recycled
	seedVod(t, db, 3, 5, 1, "", "")

	rows, err := s.FetchVods(ctx, 0, 10)
	if err != nil {
		t.Fatalf("FetchVods: %v", err)
	}
	if !equalIDs(vodIDs(rows), []int64{1, 3}) {
		t.Fatalf("FetchVods = %v, want [1 3] (recycled excluded)", vodIDs(rows))
	}
}

func TestGormStoreFetchVodsDisabledCategoryExclusion(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	// type 10 disabled; type 11 is its enabled child (excluded via issue #1707);
	// type 12 enabled and unrelated (included).
	seedType(t, db, 10, 0, 0, "disabled")
	seedType(t, db, 11, 10, 1, "child-of-disabled")
	seedType(t, db, 12, 0, 1, "enabled")

	seedVod(t, db, 1, 10, 1, "", "") // disabled category → excluded
	seedVod(t, db, 2, 11, 1, "", "") // child of disabled → excluded
	seedVod(t, db, 3, 12, 1, "", "") // enabled → included

	rows, err := s.FetchVods(ctx, 0, 10)
	if err != nil {
		t.Fatalf("FetchVods: %v", err)
	}
	if !equalIDs(vodIDs(rows), []int64{3}) {
		t.Fatalf("FetchVods = %v, want [3] (disabled + child excluded)", vodIDs(rows))
	}
}

func TestGormStoreFetchCursorPagination(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	ctx := context.Background()

	seedType(t, db, 5, 0, 1, "t")
	for i := int64(1); i <= 5; i++ {
		seedVod(t, db, i, 5, 1, "", "")
	}

	first, err := s.FetchVods(ctx, 0, 2)
	if err != nil {
		t.Fatalf("FetchVods(page1): %v", err)
	}
	if !equalIDs(vodIDs(first), []int64{1, 2}) {
		t.Fatalf("page1 = %v, want [1 2]", vodIDs(first))
	}
	second, err := s.FetchVods(ctx, 2, 2)
	if err != nil {
		t.Fatalf("FetchVods(page2): %v", err)
	}
	if !equalIDs(vodIDs(second), []int64{3, 4}) {
		t.Fatalf("page2 = %v, want [3 4]", vodIDs(second))
	}
	third, err := s.FetchVods(ctx, 4, 2)
	if err != nil {
		t.Fatalf("FetchVods(page3): %v", err)
	}
	if !equalIDs(vodIDs(third), []int64{5}) {
		t.Fatalf("page3 = %v, want [5]", vodIDs(third))
	}
}

// ——— StaticConfig ———

func TestGormStoreStaticConfigDefaults(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	cfg, err := s.StaticConfig(context.Background())
	if err != nil {
		t.Fatalf("StaticConfig: %v", err)
	}
	if cfg.Enabled || cfg.ObjectPrefix != DefaultPrefix || cfg.DefaultLimitType != 500 || cfg.DefaultLimitVod != 500 {
		t.Fatalf("StaticConfig defaults = %+v, want enabled=false prefix=static limits=500", cfg)
	}
}

func TestGormStoreStaticConfigOverrides(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	seedConfig(t, db, "enabled", `true`)
	seedConfig(t, db, "object_prefix", `"seo/snap"`)
	seedConfig(t, db, "default_limit_type", `10`)
	seedConfig(t, db, "default_limit_vod", `20`)

	cfg, err := s.StaticConfig(context.Background())
	if err != nil {
		t.Fatalf("StaticConfig: %v", err)
	}
	if !cfg.Enabled || cfg.ObjectPrefix != "seo/snap" || cfg.DefaultLimitType != 10 || cfg.DefaultLimitVod != 20 {
		t.Fatalf("StaticConfig = %+v", cfg)
	}
}

func TestGormStoreStaticConfigMistypedFallsBack(t *testing.T) {
	db := openDB(t)
	s := NewGormStore(db)
	seedConfig(t, db, "enabled", `"not-a-bool"`)
	seedConfig(t, db, "default_limit_type", `"abc"`)

	cfg, err := s.StaticConfig(context.Background())
	if err != nil {
		t.Fatalf("StaticConfig: %v", err)
	}
	if cfg.Enabled || cfg.DefaultLimitType != 500 {
		t.Fatalf("StaticConfig mistyped = %+v, want defaults (enabled=false, limit_type=500)", cfg)
	}
}

// ——— nil db fails closed ———

func TestGormStoreNilDBFailsClosed(t *testing.T) {
	s := NewGormStore(nil)
	ctx := context.Background()
	if _, err := s.FetchTypes(ctx, 0, 10); !errors.Is(err, errMissingDB) {
		t.Fatalf("FetchTypes(nil db) err = %v, want errMissingDB", err)
	}
	if _, err := s.FetchVods(ctx, 0, 10); !errors.Is(err, errMissingDB) {
		t.Fatalf("FetchVods(nil db) err = %v, want errMissingDB", err)
	}
	if _, err := s.StaticConfig(ctx); !errors.Is(err, errMissingDB) {
		t.Fatalf("StaticConfig(nil db) err = %v, want errMissingDB", err)
	}
}
