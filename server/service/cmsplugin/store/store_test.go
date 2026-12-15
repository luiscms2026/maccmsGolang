// Package store_test exercises the D07 plugin persistence slice against an
// isolated SQLite file (synthetic data only, no external service). It wires the
// already-verified lifecycle state machine to the real GORM store and migrator
// and asserts the four acceptance properties for the store slice:
//
//  1. an empty database migrated up twice has an identical schema and no
//     surprise tables;
//  2. an install survives a process restart (status is re-read from disk);
//  3. concurrent install/enable of one slug resolves to a single effective
//     transition;
//  4. drop_data uninstall rolls the migrations back and deletes the config
//     scope, while a default uninstall only clears status and keeps tables.
package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/store"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), name) + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	return db
}

// recordingDeleter is a lifecycle.ConfigDeleter double that records the scopes
// it was asked to delete. The real ConfigService is owned by the cmsplugin
// config slice; this slice only verifies the manager passes the exact
// "plugin.<slug>" scope.
type recordingDeleter struct {
	mu     sync.Mutex
	scopes []string
}

func (d *recordingDeleter) DeleteScope(_ context.Context, scope string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.scopes = append(d.scopes, scope)
	return nil
}

func (d *recordingDeleter) snapshots() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.scopes...)
}

// newLockedManager builds a lifecycle.Manager wired to the real GORM store and
// migrator, wrapped for per-slug serialization, with an optional config
// deleter double.
func newLockedManager(t *testing.T, db *gorm.DB, deleter lifecycle.ConfigDeleter) *store.LockedManager {
	t.Helper()
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	opts := []lifecycle.Option{lifecycle.WithMigrator(store.NewMigrator(db))}
	if deleter != nil {
		opts = append(opts, lifecycle.WithConfigDeleter(deleter))
	}
	return store.NewLockedManager(lifecycle.New(lifecycle.Builtin(), store.NewGormStore(db), opts...))
}

// schemaSnapshot returns the canonical table→columns map (table name → sorted
// "column:type" strings) so two runs can be compared byte-for-byte.
func schemaSnapshot(t *testing.T, db *gorm.DB) map[string][]string {
	t.Helper()
	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name").Scan(&tables).Error; err != nil {
		t.Fatalf("list tables: %v", err)
	}
	out := make(map[string][]string, len(tables))
	for _, tbl := range tables {
		var cols []struct {
			Name string
			Type string
		}
		if err := db.Raw("PRAGMA table_info('" + tbl + "')").Scan(&cols).Error; err != nil {
			t.Fatalf("table_info(%s): %v", tbl, err)
		}
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			names = append(names, c.Name+":"+c.Type)
		}
		sort.Strings(names)
		out[tbl] = names
	}
	return out
}

func hasTable(t *testing.T, db *gorm.DB, name string) bool {
	t.Helper()
	return db.Migrator().HasTable(name)
}

func ledgerCount(t *testing.T, db *gorm.DB, slug string) int64 {
	t.Helper()
	var n int64
	if err := db.Table("plugin_migration_ledger").Where("slug = ?", slug).Count(&n).Error; err != nil {
		t.Fatalf("count ledger for %s: %v", slug, err)
	}
	return n
}

// expectedTables is the complete set of tables this slice owns after all seven
// built-in plugins migrate up once: the `plugin` main table, the migration
// ledger, and the 15 business tables.
var expectedTables = []string{
	"plugin",
	"plugin_migration_ledger",
	"plugin_adminloginbg_image",
	"plugin_aivideo_task",
	"plugin_mpt_rule",
	"plugin_mpt_unlock",
	"plugin_kanjutheme_playlist",
	"plugin_kanjutheme_playlist_item",
	"plugin_kanjutheme_ai_session",
	"plugin_kanjutheme_ai_message",
	"plugin_kanjutheme_watch_calendar_snapshot",
	"plugin_kanjutheme_watch_calendar_item",
	"plugin_kanjutheme_playlist_favorite",
	"plugin_kanjutheme_report_event",
	"plugin_kanjutheme_skip_setting",
	"plugin_kanjutheme_preference_label",
	"plugin_kanjutheme_ai_image_job",
}

func migrateAll(t *testing.T, db *gorm.DB, m *store.Migrator) {
	t.Helper()
	for _, slug := range lifecycle.Builtin().Slugs() {
		p, ok := lifecycle.Builtin().Get(slug)
		if !ok {
			t.Fatalf("builtin registry missing %s", slug)
		}
		if err := m.MigrateUp(context.Background(), p); err != nil {
			t.Fatalf("MigrateUp(%s): %v", slug, err)
		}
	}
}

// TestEmptyDBUpTwiceNoUnexpectedChange: an empty database migrated up twice has
// an identical schema (idempotent) and contains exactly the expected tables.
func TestEmptyDBUpTwiceNoUnexpectedChange(t *testing.T) {
	db := openDB(t, "up-twice.db")
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	m := store.NewMigrator(db)

	migrateAll(t, db, m)
	first := schemaSnapshot(t, db)

	// Second pass must be a no-op at the schema level.
	migrateAll(t, db, m)
	second := schemaSnapshot(t, db)

	if !reflect.DeepEqual(first, second) {
		t.Fatalf("schema changed on second up:\nfirst:  %v\nsecond: %v", first, second)
	}

	// Exactly the expected table set — no leftover or surprise tables.
	got := make([]string, 0, len(first))
	for tbl := range first {
		got = append(got, tbl)
	}
	sort.Strings(got)
	want := append([]string(nil), expectedTables...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("table set mismatch:\ngot:  %v\nwant: %v", got, want)
	}

	// The ledger recorded each plugin's migrations exactly once.
	if n := ledgerCount(t, db, "adminloginbg"); n != 1 {
		t.Errorf("adminloginbg ledger = %d, want 1", n)
	}
	if n := ledgerCount(t, db, "mpt"); n != 2 {
		t.Errorf("mpt ledger = %d, want 2", n)
	}
	if n := ledgerCount(t, db, "kanjutheme"); n != 7 {
		t.Errorf("kanjutheme ledger = %d, want 7", n)
	}
}

// TestPluginTableHasV11MarketColumns asserts the plugin main table model covers
// the full v11 schema described in 07-plugin.md section B: the six market
// columns plus routes_snapshot/intro/image. Built-in lifecycle rows fill the
// builtin defaults while preserving market columns on conflict updates.
func TestPluginTableHasV11MarketColumns(t *testing.T) {
	db := openDB(t, "plugin-columns.db")
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	for _, col := range []string{
		"source", "market_version", "package_hash", "entry_class",
		"signature_verified", "catalog_item_id", "routes_snapshot", "intro", "image",
	} {
		if !db.Migrator().HasColumn("plugin", col) {
			t.Errorf("plugin table missing v11 column %q", col)
		}
	}
	if _, err := store.NewGormStore(db).Save(context.Background(), &lifecycle.Row{
		Slug: "mpt", Name: "mpt", Version: "1.0.0", Author: "cmsai",
		Status: lifecycle.StatusInstalled, HooksJSON: "[]",
	}); err != nil {
		t.Fatalf("Save builtin row: %v", err)
	}
	var source string
	var verified bool
	if err := db.Table("plugin").Select("source, signature_verified").Where("slug = ?", "mpt").Row().Scan(&source, &verified); err != nil {
		t.Fatalf("read builtin defaults: %v", err)
	}
	if source != "builtin" || !verified {
		t.Fatalf("builtin defaults = (%q, %v), want (builtin, true)", source, verified)
	}
}

// TestInstallSurvivesRestart: status written by install is re-read from disk by
// a fresh store over the same database file (process-restart persistence).
func TestInstallSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	dsn := filepath.Join(dir, "plugins.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"

	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB(): %v", err)
		}
		sqlDB.SetMaxOpenConns(8)
		return db
	}

	db1 := open()
	lm := newLockedManager(t, db1, nil)
	if _, err := lm.Install(context.Background(), "mpt"); err != nil {
		t.Fatalf("install mpt: %v", err)
	}
	if !hasTable(t, db1, "plugin_mpt_rule") || !hasTable(t, db1, "plugin_mpt_unlock") {
		t.Fatal("mpt business tables not created on install")
	}
	sql1, _ := db1.DB()
	_ = sql1.Close() // simulate process shutdown

	// "Restart": a brand-new store over the same file.
	db2 := open()
	if err := store.EnsureCoreSchema(db2); err != nil {
		t.Fatalf("EnsureCoreSchema on reopen: %v", err)
	}
	row, err := store.NewGormStore(db2).FindBySlug(context.Background(), "mpt")
	if err != nil {
		t.Fatalf("FindBySlug after restart: %v", err)
	}
	if row == nil {
		t.Fatal("install did not survive restart: no row for mpt")
	}
	if row.Status != lifecycle.StatusInstalled {
		t.Fatalf("status after restart = %v, want installed(1)", row.Status)
	}
	if !hasTable(t, db2, "plugin_mpt_rule") {
		t.Fatal("mpt business table missing after restart")
	}
}

// TestConcurrentInstallOnlyOnce: many goroutines installing the same slug
// resolve to exactly one successful install; the rest observe already-installed.
func TestConcurrentInstallOnlyOnce(t *testing.T) {
	db := openDB(t, "concurrent-install.db")
	lm := newLockedManager(t, db, nil)

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = lm.Install(context.Background(), "mpt")
		}(i)
	}
	wg.Wait()

	ok, already := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, lifecycle.ErrAlreadyInstalled):
			already++
		default:
			t.Errorf("unexpected install error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("successful installs = %d, want 1", ok)
	}
	if already != n-1 {
		t.Errorf("already-installed rejections = %d, want %d", already, n-1)
	}

	row, err := store.NewGormStore(db).FindBySlug(context.Background(), "mpt")
	if err != nil {
		t.Fatalf("FindBySlug: %v", err)
	}
	if row == nil || row.Status != lifecycle.StatusInstalled {
		t.Fatalf("final state = %+v, want one installed row", row)
	}
}

// TestConcurrentEnableTransitionOnce: the conditional-update CAS primitive
// moves status 1→2 exactly once under concurrency (the cross-node "UPDATE ...
// WHERE status = 条件" contract from 07-plugin.md section C).
func TestConcurrentEnableTransitionOnce(t *testing.T) {
	db := openDB(t, "concurrent-enable.db")
	lm := newLockedManager(t, db, nil)
	if _, err := lm.Install(context.Background(), "aivideo"); err != nil {
		t.Fatalf("install aivideo: %v", err)
	}

	gs := store.NewGormStore(db)
	target := &lifecycle.Row{
		Slug:      "aivideo",
		Name:      "AI 短视频",
		Version:   "1.0.0",
		Author:    "MagicBlack",
		Status:    lifecycle.StatusEnabled,
		HooksJSON: "[]",
	}

	const n = 20
	var wg sync.WaitGroup
	hits := make([]bool, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			ok, err := gs.SaveIfStatus(context.Background(), target, lifecycle.StatusInstalled)
			if err != nil {
				t.Errorf("SaveIfStatus: %v", err)
				return
			}
			hits[i] = ok
		}(i)
	}
	wg.Wait()

	effective := 0
	for _, h := range hits {
		if h {
			effective++
		}
	}
	if effective != 1 {
		t.Errorf("effective 1→2 transitions = %d, want 1", effective)
	}

	row, err := gs.FindBySlug(context.Background(), "aivideo")
	if err != nil {
		t.Fatalf("FindBySlug: %v", err)
	}
	if row == nil || row.Status != lifecycle.StatusEnabled {
		t.Fatalf("final status = %+v, want enabled(2)", row)
	}
}

// TestConcurrentEnableViaLockedManager: enable under the per-slug lock leaves a
// consistent enabled state with a single row (no torn/half-enabled state).
func TestConcurrentEnableViaLockedManager(t *testing.T) {
	db := openDB(t, "concurrent-enable-lock.db")
	lm := newLockedManager(t, db, nil)
	if _, err := lm.Install(context.Background(), "socialws"); err != nil {
		t.Fatalf("install socialws: %v", err)
	}

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = lm.Enable(context.Background(), "socialws")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("enable #%d errored: %v", i, err)
		}
	}

	row, err := store.NewGormStore(db).FindBySlug(context.Background(), "socialws")
	if err != nil {
		t.Fatalf("FindBySlug: %v", err)
	}
	if row == nil || row.Status != lifecycle.StatusEnabled {
		t.Fatalf("final state = %+v, want one enabled row", row)
	}
}

// TestUninstallDropDataRollsBackAndDeletesConfig: an explicit drop_data
// uninstall drops the plugin's business tables, deletes plugin.<slug> config,
// clears the migration ledger, and keeps the plugin row at status=0.
func TestUninstallDropDataRollsBackAndDeletesConfig(t *testing.T) {
	db := openDB(t, "uninstall-drop.db")
	del := &recordingDeleter{}
	lm := newLockedManager(t, db, del)

	if _, err := lm.Install(context.Background(), "mpt"); err != nil {
		t.Fatalf("install mpt: %v", err)
	}
	if !hasTable(t, db, "plugin_mpt_rule") || !hasTable(t, db, "plugin_mpt_unlock") {
		t.Fatal("mpt tables should exist after install")
	}

	if _, err := lm.Uninstall(context.Background(), "mpt", true); err != nil {
		t.Fatalf("uninstall drop_data: %v", err)
	}

	if hasTable(t, db, "plugin_mpt_rule") || hasTable(t, db, "plugin_mpt_unlock") {
		t.Fatal("mpt business tables should be dropped by drop_data uninstall")
	}
	if n := ledgerCount(t, db, "mpt"); n != 0 {
		t.Errorf("mpt ledger after drop = %d, want 0 (down cleared versions)", n)
	}
	if scopes := del.snapshots(); len(scopes) != 1 || scopes[0] != "plugin.mpt" {
		t.Errorf("deleted scopes = %v, want [plugin.mpt]", scopes)
	}

	row, err := store.NewGormStore(db).FindBySlug(context.Background(), "mpt")
	if err != nil {
		t.Fatalf("FindBySlug: %v", err)
	}
	if row == nil || row.Status != lifecycle.StatusNotInstalled {
		t.Fatalf("plugin row after drop = %+v, want status=0 (row kept)", row)
	}
}

// TestUninstallDefaultKeepsTables: a default uninstall (no drop_data) only
// clears status to 0 and keeps the business tables and config scope untouched.
func TestUninstallDefaultKeepsTables(t *testing.T) {
	db := openDB(t, "uninstall-default.db")
	del := &recordingDeleter{}
	lm := newLockedManager(t, db, del)

	if _, err := lm.Install(context.Background(), "kanjutheme"); err != nil {
		t.Fatalf("install kanjutheme: %v", err)
	}
	if !hasTable(t, db, "plugin_kanjutheme_playlist") {
		t.Fatal("kanjutheme table should exist after install")
	}

	if _, err := lm.Uninstall(context.Background(), "kanjutheme", false); err != nil {
		t.Fatalf("uninstall default: %v", err)
	}

	if !hasTable(t, db, "plugin_kanjutheme_playlist") {
		t.Fatal("default uninstall must keep business tables")
	}
	if scopes := del.snapshots(); len(scopes) != 0 {
		t.Errorf("default uninstall must not delete config; got %v", scopes)
	}

	row, err := store.NewGormStore(db).FindBySlug(context.Background(), "kanjutheme")
	if err != nil {
		t.Fatalf("FindBySlug: %v", err)
	}
	if row == nil || row.Status != lifecycle.StatusNotInstalled {
		t.Fatalf("status after default uninstall = %+v, want 0", row)
	}
}

// TestNoMigrationPluginsAreNoOps: installing a plugin without migrations
// (socialws) still writes the plugin row and succeeds in both directions.
func TestNoMigrationPluginsAreNoOps(t *testing.T) {
	db := openDB(t, "no-migration.db")
	lm := newLockedManager(t, db, nil)

	if _, err := lm.Install(context.Background(), "socialws"); err != nil {
		t.Fatalf("install socialws: %v", err)
	}
	if n := ledgerCount(t, db, "socialws"); n != 0 {
		t.Errorf("socialws ledger = %d, want 0 (no migrations)", n)
	}
	row, _ := store.NewGormStore(db).FindBySlug(context.Background(), "socialws")
	if row == nil || row.Status != lifecycle.StatusInstalled {
		t.Fatalf("socialws row = %+v, want installed", row)
	}
	if _, err := lm.Uninstall(context.Background(), "socialws", true); err != nil {
		t.Fatalf("drop_data uninstall socialws: %v", err)
	}
	row, _ = store.NewGormStore(db).FindBySlug(context.Background(), "socialws")
	if row == nil || row.Status != lifecycle.StatusNotInstalled {
		t.Fatalf("socialws row after uninstall = %+v, want status=0", row)
	}
}
