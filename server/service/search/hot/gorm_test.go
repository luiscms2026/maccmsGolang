// GormRepository adapter tests. They exercise the production GormRepository
// (the search_query_log + legacy.search_hot config replacement for the
// in-memory memRepo) against an isolated temp-file SQLite database whose
// search_query_log and config tables are created from hand-built DDL mirroring
// the v11 migrations (20260910000013_create_search_seo_ai_tables.php:15 for
// search_query_log; 20260910000001_create_config_tables.php:15 for config).
// `_txlock=immediate` serialises writes under SQLite; all data is synthetic and
// lives in t.TempDir() — no MySQL, network or real data is involved.
//
// The acceptance surface mirrors 04-search.md A3 + G7 (TestD04 in d04_test.go):
// the rolling created_at >= since window with the non-empty-keyword push-down, and
// the legacy.search_hot manual words read as count-always-0 config items.
package hot

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// hotDDL is the minimal synthetic schema for the GormRepository tests,
// mirroring the v11 column shapes the adapter reads: search_query_log is the
// append-only log (keyword/created_at are the only columns the adapter
// touches), and config carries the (scope,name) unique key and a JSON value
// column.
var hotDDL = []string{
	`CREATE TABLE search_query_log (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id    INTEGER NOT NULL DEFAULT 0,
		mid        INTEGER NOT NULL DEFAULT 0,
		keyword    TEXT NOT NULL DEFAULT '',
		lang       TEXT NOT NULL DEFAULT '',
		created_at DATETIME
	)`,
	`CREATE TABLE config (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		scope      TEXT NOT NULL DEFAULT '',
		name       TEXT NOT NULL DEFAULT '',
		value      TEXT,
		remark     TEXT NOT NULL DEFAULT '',
		updated_at DATETIME,
		UNIQUE (scope, name)
	)`,
}

// openHotDB opens a temp-file SQLite DB and creates the v11-shaped tables from
// the hand-built DDL above.
func openHotDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "hot.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	sqlDB.SetMaxOpenConns(8)
	for _, stmt := range hotDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

// seedLogRow inserts one search_query_log row with an explicit keyword and
// created_at.
func seedLogRow(t *testing.T, db *gorm.DB, keyword string, createdAt time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO search_query_log (keyword, created_at) VALUES (?, ?)`,
		keyword, createdAt,
	).Error; err != nil {
		t.Fatalf("seed log row %q: %v", keyword, err)
	}
}

// seedConfig inserts one config row.
func seedConfig(t *testing.T, db *gorm.DB, scope, name, value string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO config (scope, name, value) VALUES (?, ?, ?)`,
		scope, name, value,
	).Error; err != nil {
		t.Fatalf("seed config %s.%s: %v", scope, name, err)
	}
}

func TestGormRepositoryLogRowsWindowAndKeywordFilter(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	repo := NewGormRepository(db)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	since := now.Add(-30 * 24 * time.Hour)

	seedLogRow(t, db, "hero", now.Add(-time.Hour))
	seedLogRow(t, db, "hero", now.Add(-2*time.Hour))
	seedLogRow(t, db, "", now.Add(-time.Hour))            // empty keyword must be dropped
	seedLogRow(t, db, "stale", now.Add(-31*24*time.Hour)) // outside window

	got, err := repo.LogRows(ctx, since)
	if err != nil {
		t.Fatalf("LogRows: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LogRows len = %d, want 2 (empty keyword and stale row dropped)", len(got))
	}
	seen := map[string]int{}
	for _, r := range got {
		seen[r.Keyword]++
	}
	if seen["hero"] != 2 {
		t.Fatalf("LogRows hero count = %d, want 2", seen["hero"])
	}
	if seen[""] != 0 || seen["stale"] != 0 {
		t.Fatalf("LogRows must drop empty keyword and stale rows, got %#v", got)
	}

	// The window and keyword predicates must be pushed into the WHERE clause.
	sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return repo.logRowsQuery(tx, since).Find(&[]logRowScan{})
	})
	for _, frag := range []string{"search_query_log", "created_at >=", "keyword <> ''"} {
		if !strings.Contains(sql, frag) {
			t.Fatalf("LogRows SQL missing %q: %s", frag, sql)
		}
	}
}

func TestGormRepositoryLogRowsBoundaryInclusive(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	repo := NewGormRepository(db)

	since := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	seedLogRow(t, db, "at-boundary", since)
	seedLogRow(t, db, "just-before", since.Add(-time.Nanosecond))

	got, err := repo.LogRows(ctx, since)
	if err != nil {
		t.Fatalf("LogRows: %v", err)
	}
	if len(got) != 1 || got[0].Keyword != "at-boundary" {
		t.Fatalf("LogRows = %+v, want only the row exactly at since (>= is inclusive)", got)
	}
}

func TestGormRepositoryConfigHotWords(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	repo := NewGormRepository(db)

	// v11 stores legacy.search_hot as a JSON string_list; each item may carry a
	// full-width comma that ParseConfigWords folds/splits later.
	seedConfig(t, db, "legacy", "search_hot", `["动作片，喜剧", "科幻,悬疑"]`)
	// An unrelated scope/name must not interfere.
	seedConfig(t, db, "search", "hot_cache_sec", `3600`)

	got, err := repo.ConfigHotWords(ctx)
	if err != nil {
		t.Fatalf("ConfigHotWords: %v", err)
	}
	want := []string{"动作片，喜剧", "科幻,悬疑"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ConfigHotWords = %#v, want %#v", got, want)
	}
}

func TestGormRepositoryConfigHotWordsAbsentAndNull(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	repo := NewGormRepository(db)

	t.Run("missing_row", func(t *testing.T) {
		got, err := repo.ConfigHotWords(ctx)
		if err != nil {
			t.Fatalf("ConfigHotWords (no row): %v", err)
		}
		if got != nil && len(got) != 0 {
			t.Fatalf("ConfigHotWords (no row) = %#v, want empty", got)
		}
	})

	t.Run("null_value", func(t *testing.T) {
		if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES ('legacy', 'search_hot', NULL)`).Error; err != nil {
			t.Fatalf("seed null config: %v", err)
		}
		got, err := repo.ConfigHotWords(ctx)
		if err != nil {
			t.Fatalf("ConfigHotWords (null): %v", err)
		}
		if got != nil && len(got) != 0 {
			t.Fatalf("ConfigHotWords (null) = %#v, want empty", got)
		}
	})

	t.Run("json_null_value", func(t *testing.T) {
		if err := db.Exec(`UPDATE config SET value = 'null' WHERE scope = 'legacy' AND name = 'search_hot'`).Error; err != nil {
			t.Fatalf("update null config: %v", err)
		}
		got, err := repo.ConfigHotWords(ctx)
		if err != nil {
			t.Fatalf("ConfigHotWords (JSON null): %v", err)
		}
		if got != nil && len(got) != 0 {
			t.Fatalf("ConfigHotWords (JSON null) = %#v, want empty", got)
		}
	})
}

func TestGormRepositoryConfigHotWordsSingleString(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	repo := NewGormRepository(db)

	// Defensive: a top-level JSON string is accepted as a single item (v11's
	// `(array)` cast would wrap it).
	seedConfig(t, db, "legacy", "search_hot", `"单个词,含逗号"`)
	got, err := repo.ConfigHotWords(ctx)
	if err != nil {
		t.Fatalf("ConfigHotWords: %v", err)
	}
	if want := []string{"单个词,含逗号"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ConfigHotWords = %#v, want %#v", got, want)
	}
}

func TestGormRepositoryConfigHotWordsInvalidFailsLoud(t *testing.T) {
	ctx := context.Background()

	t.Run("malformed_json", func(t *testing.T) {
		db := openHotDB(t)
		repo := NewGormRepository(db)
		seedConfig(t, db, "legacy", "search_hot", `{not-json`)
		if _, err := repo.ConfigHotWords(ctx); err == nil {
			t.Fatal("ConfigHotWords with corrupt JSON must error")
		}
	})

	t.Run("wrong_top_level_type", func(t *testing.T) {
		db := openHotDB(t)
		repo := NewGormRepository(db)
		seedConfig(t, db, "legacy", "search_hot", `{"k":"v"}`)
		if _, err := repo.ConfigHotWords(ctx); err == nil {
			t.Fatal("ConfigHotWords with a JSON object must error")
		}
	})
}

// TestGormRepositoryErrorPropagation is the fault-injection negative case: a
// storage failure must surface as an error (mapping to an internal 500 at the
// HTTP layer), never as a silent empty list that would fake a passing
// aggregation. Dropping the backing tables is the reversible injection.
func TestGormRepositoryErrorPropagation(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	repo := NewGormRepository(db)

	if err := db.Exec(`DROP TABLE search_query_log`).Error; err != nil {
		t.Fatalf("drop search_query_log: %v", err)
	}
	if _, err := repo.LogRows(ctx, time.Now()); err == nil {
		t.Fatal("LogRows after DROP TABLE = nil error, want a propagated DB error")
	}

	if err := db.Exec(`DROP TABLE config`).Error; err != nil {
		t.Fatalf("drop config: %v", err)
	}
	if _, err := repo.ConfigHotWords(ctx); err == nil {
		t.Fatal("ConfigHotWords after DROP TABLE = nil error, want a propagated DB error")
	}
}

// TestGormRepositoryServiceIntegration drives the real hot.Service over the
// production GormRepository (not the in-memory memRepo), proving the closed
// loop: search_query_log rows aggregate into count-ordered hot words, and the
// legacy.search_hot config words merge as count-always-0 config items.
func TestGormRepositoryServiceIntegration(t *testing.T) {
	ctx := context.Background()
	db := openHotDB(t)
	svc := New(NewGormRepository(db))
	svc.now = func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) }

	seedLogRow(t, db, "hero", time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	seedLogRow(t, db, "hero", time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	seedLogRow(t, db, "world", time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	seedConfig(t, db, "legacy", "search_hot", `["变形金刚，火影忍者"]`)

	got, err := svc.Hot(ctx, 15, 30)
	if err != nil {
		t.Fatalf("Hot: %v", err)
	}

	wantItems := []HotWord{{Keyword: "hero", Count: 2}, {Keyword: "world", Count: 1}}
	if !reflect.DeepEqual(got.Items, wantItems) {
		t.Fatalf("Hot().Items = %#v, want %#v", got.Items, wantItems)
	}
	wantConfig := []HotWord{{Keyword: "变形金刚", Count: 0}, {Keyword: "火影忍者", Count: 0}}
	if !reflect.DeepEqual(got.ConfigItems, wantConfig) {
		t.Fatalf("Hot().ConfigItems = %#v, want %#v", got.ConfigItems, wantConfig)
	}
}
