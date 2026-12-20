package pluginmigrate

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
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

// seedInstalledRow inserts a builtin plugin row with status>=1 WITHOUT running
// migrations — the exact "installed before the new migration shipped" state the
// plugin:migrate command back-fills.
func seedInstalledRow(t *testing.T, db *gorm.DB, slug string, status lifecycle.Status) {
	t.Helper()
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	if _, err := store.NewGormStore(db).Save(context.Background(), &lifecycle.Row{
		Slug: slug, Name: slug, Version: "1.0.0", Author: "cmsai",
		Status: status, HooksJSON: "[]",
	}); err != nil {
		t.Fatalf("seed row %s: %v", slug, err)
	}
}

func ledgerVersions(t *testing.T, db *gorm.DB, slug string) []int64 {
	t.Helper()
	var versions []int64
	if err := db.Table("plugin_migration_ledger").Where("slug = ?", slug).Pluck("version", &versions).Error; err != nil {
		t.Fatalf("read ledger %s: %v", slug, err)
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })
	return versions
}

func hasTable(t *testing.T, db *gorm.DB, name string) bool {
	t.Helper()
	return db.Migrator().HasTable(name)
}

// TestGormMigrateAppliesRealMigrations wires the real GormStore + GormMigrator
// (store.Migrator) and asserts the command actually creates the business tables
// and records the ledger — the "real processor, no fake success" contract.
func TestGormMigrateAppliesRealMigrations(t *testing.T) {
	db := openDB(t, "real-migrate.db")
	seedInstalledRow(t, db, "mpt", lifecycle.StatusInstalled)

	// Nothing migrated yet (simulating code upgrade before plugin:migrate).
	if hasTable(t, db, "plugin_mpt_rule") || hasTable(t, db, "plugin_mpt_unlock") {
		t.Fatal("mpt business tables must not exist before plugin:migrate")
	}

	svc := New(lifecycle.Builtin(), NewGormStore(db), NewGormMigrator(db))
	res, err := svc.Migrate(context.Background(), "mpt")
	if err != nil {
		t.Fatalf("Migrate(mpt): %v", err)
	}
	if len(res) != 1 || res[0].State != StateDone {
		t.Fatalf("results = %+v, want one done result", res)
	}
	if len(res[0].Versions) != 2 {
		t.Errorf("applied versions = %v, want 2", res[0].Versions)
	}
	if !hasTable(t, db, "plugin_mpt_rule") || !hasTable(t, db, "plugin_mpt_unlock") {
		t.Fatal("plugin:migrate did not create the mpt business tables (fake success)")
	}
	if got := ledgerVersions(t, db, "mpt"); !slices.Equal(got, builtinMigrationVersions["mpt"]) {
		t.Errorf("ledger = %v, want %v", got, builtinMigrationVersions["mpt"])
	}

	// Re-run is idempotent and reports no newly-applied versions.
	res2, err := svc.Migrate(context.Background(), "mpt")
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(res2) != 1 || len(res2[0].Versions) != 0 {
		t.Errorf("second migrate = %+v, want done with empty versions (idempotent)", res2)
	}

	// check now reports no pending (exit 0).
	if code, out := svc.Run(context.Background(), "mpt", true); code != 0 {
		t.Errorf("check after migrate exit = %d, want 0; output:\n%s", code, out)
	}
}

// TestMigrationVersionCatalogMatchesStore pins builtinMigrationVersions against
// the real store migrations: after store.Migrator applies each catalog slug on a
// fresh DB, the recorded ledger versions must equal the catalog; the three
// non-migrating plugins must be absent from the catalog and apply nothing.
func TestMigrationVersionCatalogMatchesStore(t *testing.T) {
	db := openDB(t, "catalog.db")
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	m := store.NewMigrator(db)

	// Catalog slugs must match store's real migrations exactly.
	for _, slug := range lifecycle.Builtin().Slugs() {
		p, ok := lifecycle.Builtin().Get(slug)
		if !ok {
			t.Fatalf("builtin registry missing %s", slug)
		}
		if err := m.MigrateUp(context.Background(), p); err != nil {
			t.Fatalf("store MigrateUp(%s): %v", slug, err)
		}
		got := ledgerVersions(t, db, slug)
		want := builtinMigrationVersions[slug]
		if !slices.Equal(got, want) {
			t.Errorf("catalog drift for %s:\nstore applied %v\ncatalog has   %v", slug, got, want)
		}
	}

	// Every catalog slug must actually be a registered built-in plugin.
	for slug := range builtinMigrationVersions {
		if !lifecycle.Builtin().Has(slug) {
			t.Errorf("catalog slug %q not in the built-in registry", slug)
		}
	}
}

// TestGormPendingVersions: on a fresh DB every catalog version is pending; after
// store.Migrator applies them nothing is pending.
func TestGormPendingVersions(t *testing.T) {
	db := openDB(t, "pending.db")
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	gm := NewGormMigrator(db)

	pending, err := gm.PendingVersions(context.Background(), "kanjutheme")
	if err != nil {
		t.Fatalf("PendingVersions: %v", err)
	}
	if !slices.Equal(pending, builtinMigrationVersions["kanjutheme"]) {
		t.Errorf("pending = %v, want full catalog %v", pending, builtinMigrationVersions["kanjutheme"])
	}

	p, _ := lifecycle.Builtin().Get("kanjutheme")
	if err := store.NewMigrator(db).MigrateUp(context.Background(), p); err != nil {
		t.Fatalf("store MigrateUp: %v", err)
	}
	pending, err = gm.PendingVersions(context.Background(), "kanjutheme")
	if err != nil {
		t.Fatalf("PendingVersions after apply: %v", err)
	}
	if len(pending) != 0 {
		t.Errorf("pending after apply = %v, want empty", pending)
	}
}

// TestGormStoreInstalledBuiltinSlugs: only builtin rows with status>=1 are
// listed (sorted); uninstalled (status=0) and market rows are excluded.
func TestGormStoreInstalledBuiltinSlugs(t *testing.T) {
	db := openDB(t, "store.db")
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	gs := store.NewGormStore(db)

	seed := func(slug string, status lifecycle.Status) {
		if _, err := gs.Save(context.Background(), &lifecycle.Row{
			Slug: slug, Name: slug, Version: "1.0.0", Author: "cmsai",
			Status: status, HooksJSON: "[]",
		}); err != nil {
			t.Fatalf("save %s: %v", slug, err)
		}
	}
	seed("kanjutheme", lifecycle.StatusInstalled)
	seed("mpt", lifecycle.StatusEnabled)
	seed("socialws", lifecycle.StatusNotInstalled) // status 0 → excluded

	slugs, err := NewGormStore(db).InstalledBuiltinSlugs(context.Background())
	if err != nil {
		t.Fatalf("InstalledBuiltinSlugs: %v", err)
	}
	want := []string{"kanjutheme", "mpt"}
	if !slices.Equal(slugs, want) {
		t.Errorf("InstalledBuiltinSlugs = %v, want %v", slugs, want)
	}

	if ok, err := NewGormStore(db).IsInstalled(context.Background(), "socialws"); err != nil || ok {
		t.Errorf("IsInstalled(socialws) = %v, %v; want false, nil", ok, err)
	}
	if ok, err := NewGormStore(db).IsInstalled(context.Background(), "mpt"); err != nil || !ok {
		t.Errorf("IsInstalled(mpt) = %v, %v; want true, nil", ok, err)
	}
}

// TestGormMigrateAllInstalledEndToEnd: with several builtin rows seeded as
// installed (migrations not yet run), the command migrates each in slug order
// and the run exits 0; the business tables exist afterwards.
func TestGormMigrateAllInstalledEndToEnd(t *testing.T) {
	db := openDB(t, "e2e.db")
	seedInstalledRow(t, db, "adminloginbg", lifecycle.StatusInstalled)
	seedInstalledRow(t, db, "aivideo", lifecycle.StatusEnabled)
	seedInstalledRow(t, db, "socialws", lifecycle.StatusInstalled) // no migrations

	svc := New(lifecycle.Builtin(), NewGormStore(db), NewGormMigrator(db))
	code, out := svc.Run(context.Background(), "", false)
	if code != 0 {
		t.Fatalf("Run exit = %d, want 0; output:\n%s", code, out)
	}
	if !hasTable(t, db, "plugin_adminloginbg_image") {
		t.Error("adminloginbg table missing after migrate")
	}
	if !hasTable(t, db, "plugin_aivideo_task") {
		t.Error("aivideo table missing after migrate")
	}
	if n := len(ledgerVersions(t, db, "socialws")); n != 0 {
		t.Errorf("socialws ledger = %d rows, want 0 (no migrations)", n)
	}
}
