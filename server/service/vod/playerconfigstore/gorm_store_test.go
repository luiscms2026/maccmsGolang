package playerconfigstore

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 player / play_server / downloader shapes (uk_code unique
// index) and the vod_play_source / vod_down_source reference columns. The
// code unique index is declared COLLATE NOCASE so SQLite reproduces the
// case-insensitive utf8mb4_0900_ai_ci uniqueness the production uk_code index
// enforces.
var schemaDDL = []string{
	`CREATE TABLE player (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		code TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		show_name TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1,
		sort INTEGER NOT NULL DEFAULT 0,
		target INTEGER NOT NULL DEFAULT 0,
		parse_url TEXT NOT NULL DEFAULT '',
		is_parse INTEGER NOT NULL DEFAULT 0,
		tip TEXT NOT NULL DEFAULT '',
		options TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_code_player ON player (code COLLATE NOCASE)`,
	`CREATE TABLE play_server (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		code TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1,
		sort INTEGER NOT NULL DEFAULT 0,
		options TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_code_play_server ON play_server (code COLLATE NOCASE)`,
	`CREATE TABLE downloader (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		code TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		show_name TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1,
		sort INTEGER NOT NULL DEFAULT 0,
		options TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_code_downloader ON downloader (code COLLATE NOCASE)`,
	`CREATE TABLE vod_play_source (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		vod_id INTEGER NOT NULL DEFAULT 0,
		sid INTEGER NOT NULL DEFAULT 0,
		flag TEXT NOT NULL DEFAULT '',
		server TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		episode_num INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE vod_down_source (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		vod_id INTEGER NOT NULL DEFAULT 0,
		sid INTEGER NOT NULL DEFAULT 0,
		flag TEXT NOT NULL DEFAULT '',
		server TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		episode_num INTEGER NOT NULL DEFAULT 0
	)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "playerconfig.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

func newGormService(db *gorm.DB) *playerconfig.Service {
	return playerconfig.New(NewGormStore(db), playerconfig.LangPolicy{})
}

func wantCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want machine code %q", want)
	}
	if got := playerconfig.Code(err); got != want {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", got, want, err)
	}
}

func seedPlaySource(t *testing.T, db *gorm.DB, table, flag, server string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO "+table+" (vod_id, sid, flag, server) VALUES (?, ?, ?, ?)",
		1, 1, flag, server,
	).Error; err != nil {
		t.Fatalf("seed %s: %v", table, err)
	}
}

// TestD02 is the domain-02 entry for the production adapter. It owns the three
// task acceptance criteria under stable sub-test names on SQLite+GORM:
//
//	V10559 POST /admin/players duplicate code → 422 player_code_duplicate
//	V10635 DELETE player referenced by vod_play_source.flag → 422 player_in_use
//	V10918 PATCH /admin/players/sorts one-shot per-code ordering
//
// so `go test ./service/vod/playerconfigstore -run '^TestD02$'` selects them,
// the GORM counterpart of the in-memory TestD02 in package playerconfig.
func TestD02(t *testing.T) {
	t.Run("V10559", func(t *testing.T) {
		t.Run("duplicate_code_422", func(t *testing.T) {
			db := openTestDB(t)
			svc := newGormService(db)
			ctx := context.Background()
			if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "dplayer", "name": "DPlayer"}); err != nil {
				t.Fatalf("first create err = %v", err)
			}
			_, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "dplayer"})
			wantCode(t, err, playerconfig.CodePlayerCodeDuplicate)
		})
		t.Run("case_insensitive_duplicate", func(t *testing.T) {
			db := openTestDB(t)
			svc := newGormService(db)
			ctx := context.Background()
			if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "dplayer"}); err != nil {
				t.Fatal(err)
			}
			_, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "DPLAYER"})
			wantCode(t, err, playerconfig.CodePlayerCodeDuplicate)
		})
	})
	t.Run("V10635", func(t *testing.T) {
		t.Run("referenced_delete_422_in_use", func(t *testing.T) {
			db := openTestDB(t)
			svc := newGormService(db)
			ctx := context.Background()
			if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "a"}); err != nil {
				t.Fatal(err)
			}
			seedPlaySource(t, db, "vod_play_source", "a", "")
			err := svc.Delete(ctx, playerconfig.KindPlayer, []string{"a"})
			wantCode(t, err, playerconfig.CodePlayerInUse)
		})
		t.Run("unreferenced_delete_ok", func(t *testing.T) {
			db := openTestDB(t)
			svc := newGormService(db)
			ctx := context.Background()
			if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "a"}); err != nil {
				t.Fatal(err)
			}
			if err := svc.Delete(ctx, playerconfig.KindPlayer, []string{"a"}); err != nil {
				t.Fatalf("Delete(a) err = %v, want nil", err)
			}
			if _, err := svc.Show(ctx, playerconfig.KindPlayer, "a"); playerconfig.Code(err) != playerconfig.CodeNotFound {
				t.Fatalf("Show(a) after delete err = %v, want not_found", err)
			}
		})
	})
	t.Run("V10918", func(t *testing.T) {
		t.Run("one_shot_sort", func(t *testing.T) {
			db := openTestDB(t)
			svc := newGormService(db)
			ctx := context.Background()
			for _, c := range []string{"a", "b", "c"} {
				if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": c}); err != nil {
					t.Fatal(err)
				}
			}
			updated, err := svc.Sorts(ctx, playerconfig.KindPlayer, []playerconfig.SortItem{
				{Code: "a", Sort: 30}, {Code: "b", Sort: 10}, {Code: "c", Sort: 20},
			})
			if err != nil || updated != 3 {
				t.Fatalf("Sorts = %d, %v, want 3, nil", updated, err)
			}
			res, err := svc.List(ctx, playerconfig.KindPlayer, 1, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Items) != 3 || res.Items[0]["code"] != "b" || res.Items[1]["code"] != "c" || res.Items[2]["code"] != "a" {
				t.Fatalf("List order = %v, want [b c a]", res.Items)
			}
		})
	})
}

// TestGormStoreUniqueConflictFallback pins the uk_code unique-index fallback at
// the store level: a direct Insert that collides (bypassing the service
// pre-check) maps to ErrCodeConflict, the analogue of v11 insertRow() catching
// the MySQL 1062 DuplicateException.
func TestGormStoreUniqueConflictFallback(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	row := playerconfig.Row{Code: "dplayer", Name: "DPlayer", Status: 1}
	if err := store.Insert(ctx, playerconfig.KindPlayer, row); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	// Same case and a different case both hit the COLLATE NOCASE uk_code index.
	if err := store.Insert(ctx, playerconfig.KindPlayer, row); !errors.Is(err, playerconfig.ErrCodeConflict) {
		t.Fatalf("same-case Insert err = %v, want ErrCodeConflict", err)
	}
	if err := store.Insert(ctx, playerconfig.KindPlayer, playerconfig.Row{Code: "DPLAYER", Name: "x", Status: 1}); !errors.Is(err, playerconfig.ErrCodeConflict) {
		t.Fatalf("case-variant Insert err = %v, want ErrCodeConflict", err)
	}
}

// TestGormStoreCaseInsensitiveMatching pins case-insensitive lookups across
// FindByCode, Show, LockedFind and List, mirroring the utf8mb4_0900_ai_ci code
// column.
func TestGormStoreCaseInsensitiveMatching(t *testing.T) {
	db := openTestDB(t)
	svc := newGormService(db)
	store := NewGormStore(db)
	ctx := context.Background()

	if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": "dplayer", "name": "DPlayer"}); err != nil {
		t.Fatal(err)
	}

	// Show with a different case finds the stored row and keeps original case.
	got, err := svc.Show(ctx, playerconfig.KindPlayer, "DPLAYER")
	if err != nil || got["code"] != "dplayer" {
		t.Fatalf("Show(DPLAYER) = %v, %v, want code dplayer", got, err)
	}

	// FindByCode is case-insensitive and returns the stored original case.
	row, found, err := store.FindByCode(ctx, playerconfig.KindPlayer, "DpLaYeR")
	if err != nil || !found || row.Code != "dplayer" {
		t.Fatalf("FindByCode = %+v, %v, %v, want found code dplayer", row, found, err)
	}

	// LockedFind returns the stored original-case code in request order.
	stored, err := store.LockedFind(ctx, playerconfig.KindPlayer, []string{"DPLAYER", "missing"})
	if err != nil || len(stored) != 1 || stored[0] != "dplayer" {
		t.Fatalf("LockedFind = %v, %v, want [dplayer]", stored, err)
	}
}

// TestGormStorePlayServerReferenceBothTables pins the play_server in-use check
// against both vod_play_source.server and vod_down_source.server, and its
// case-insensitive reference matching.
func TestGormStorePlayServerReferenceBothTables(t *testing.T) {
	db := openTestDB(t)
	svc := newGormService(db)
	ctx := context.Background()

	if _, err := svc.Create(ctx, playerconfig.KindPlayServer, map[string]any{"code": "srv1", "name": "Server 1"}); err != nil {
		t.Fatal(err)
	}

	seedPlaySource(t, db, "vod_play_source", "", "srv1")
	if err := svc.Delete(ctx, playerconfig.KindPlayServer, []string{"srv1"}); playerconfig.Code(err) != playerconfig.CodePlayServerInUse {
		t.Fatalf("delete via vod_play_source.server err = %v, want play_server_in_use", err)
	}

	if err := db.Exec("DELETE FROM vod_play_source").Error; err != nil {
		t.Fatal(err)
	}
	// Case-variant reference: server "SRV1" still blocks the lowercase code.
	seedPlaySource(t, db, "vod_down_source", "", "SRV1")
	if err := svc.Delete(ctx, playerconfig.KindPlayServer, []string{"srv1"}); playerconfig.Code(err) != playerconfig.CodePlayServerInUse {
		t.Fatalf("delete via case-variant vod_down_source.server err = %v, want play_server_in_use", err)
	}
}

// TestGormStoreDownloaderBatchIsParse pins the downloader options.is_parse
// batch path: the JSON options round-trip preserves the i18n/target values and
// rewrites is_parse in place.
func TestGormStoreDownloaderBatchIsParse(t *testing.T) {
	db := openTestDB(t)
	svc := newGormService(db)
	ctx := context.Background()

	if _, err := svc.Create(ctx, playerconfig.KindDownloader, map[string]any{
		"code": "d1", "name": "Down 1",
		"options": map[string]any{"target": 1, "is_parse": 0, "parse_url": "https://e.com/p"},
	}); err != nil {
		t.Fatal(err)
	}

	n, err := svc.Batch(ctx, playerconfig.KindDownloader, []string{"d1"}, map[string]any{"codes": []string{"d1"}, "is_parse": 1})
	if err != nil || n != 1 {
		t.Fatalf("Batch is_parse = %d, %v, want 1, nil", n, err)
	}
	got, err := svc.Show(ctx, playerconfig.KindDownloader, "d1")
	if err != nil {
		t.Fatal(err)
	}
	opts := got["options"].(map[string]any)
	if opts["is_parse"] != 1 || opts["target"] != 1 || opts["parse_url"] != "https://e.com/p" {
		t.Fatalf("options after batch = %v, want is_parse=1 target=1 parse_url preserved", opts)
	}
}

// TestGormStoreOptionsRoundTrip pins the typed options round-trip: js /
// description / i18n survive a database round-trip with the exact types the
// playerconfig formatter expects (string js, I18n i18n).
func TestGormStoreOptionsRoundTrip(t *testing.T) {
	db := openTestDB(t)
	svc := newGormService(db)
	ctx := context.Background()

	if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{
		"code": "dplayer", "name": "DPlayer",
		"options": map[string]any{
			"description": "desc",
			"js":          "console.log(1)",
			"i18n":        map[string]any{"en": map[string]any{"show_name": "DPlayer EN"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Show(ctx, playerconfig.KindPlayer, "dplayer")
	if err != nil {
		t.Fatal(err)
	}
	opts := got["options"].(map[string]any)
	if opts["js"] != "console.log(1)" || opts["description"] != "desc" {
		t.Fatalf("options = %v, want js/description preserved", opts)
	}
	i18n, ok := opts["i18n"].(playerconfig.I18n)
	if !ok {
		t.Fatalf("options.i18n type = %T, want playerconfig.I18n", opts["i18n"])
	}
	if i18n["en"]["show_name"] != "DPlayer EN" {
		t.Fatalf("i18n.en = %v, want DPlayer EN", i18n)
	}
}

// TestGormStoreImportExportUpsert pins the import/export slice over the GORM
// adapter: import creates a new code and upserts an existing one (v11
// unconditional-overwrite semantics), export returns the same JSON shape as
// show.
func TestGormStoreImportExportUpsert(t *testing.T) {
	db := openTestDB(t)
	svc := newGormService(db)
	ctx := context.Background()

	// Import creates a new row.
	imp, err := svc.Import(ctx, playerconfig.KindPlayer, map[string]any{"code": "p1", "sort": 10})
	if err != nil || imp["code"] != "p1" || imp["sort"] != 10 {
		t.Fatalf("import create = %v, %v, want code p1 sort 10", imp, err)
	}
	// Import the same code upserts (unconditional overwrite), not a second row.
	imp2, err := svc.Import(ctx, playerconfig.KindPlayer, map[string]any{"code": "p1", "sort": 99})
	if err != nil || imp2["sort"] != 99 {
		t.Fatalf("import upsert = %v, %v, want sort 99", imp2, err)
	}
	if n, _ := svc.List(ctx, playerconfig.KindPlayer, 1, 10); n.Total != 1 {
		t.Fatalf("total after upsert = %d, want 1", n.Total)
	}
	// Export returns the same shape as show.
	exp, err := svc.Export(ctx, playerconfig.KindPlayer, "p1")
	if err != nil || exp["code"] != "p1" || exp["sort"] != 99 {
		t.Fatalf("export = %v, %v, want code p1 sort 99", exp, err)
	}
}

// TestGormStoreSortSingleCommitRollback is the fault injection proving Sorts is
// a single commit: a trigger aborts the second update, and the whole
// transaction rolls back so no row keeps a partial sort.
func TestGormStoreSortSingleCommitRollback(t *testing.T) {
	db := openTestDB(t)
	svc := newGormService(db)
	ctx := context.Background()

	for _, c := range []string{"a", "b"} {
		if _, err := svc.Create(ctx, playerconfig.KindPlayer, map[string]any{"code": c}); err != nil {
			t.Fatal(err)
		}
	}
	// Abort any UPDATE that would set sort = 99999.
	if err := db.Exec(`
		CREATE TRIGGER fail_sort BEFORE UPDATE ON player
		WHEN NEW.sort = 99999
		BEGIN
			SELECT RAISE(ABORT, 'injected sort failure');
		END`).Error; err != nil {
		t.Fatal(err)
	}

	_, err := svc.Sorts(ctx, playerconfig.KindPlayer, []playerconfig.SortItem{
		{Code: "a", Sort: 5}, {Code: "b", Sort: 99999},
	})
	if err == nil {
		t.Fatalf("Sorts err = nil, want injected failure")
	}

	// The earlier update rolled back: both rows keep their original sort 0.
	res, err := svc.List(ctx, playerconfig.KindPlayer, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range res.Items {
		if item["sort"] != 0 {
			t.Fatalf("partial sort leaked: %v has sort %v, want 0 (rolled back)", item["code"], item["sort"])
		}
	}
}
