package pluginmigrate

import (
	"context"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/store"
	"gorm.io/gorm"
)

// GormStore is the real Store over GORM: it reads the `plugin` lifecycle ledger
// (store.PluginModel) to find the installed built-in plugins. It never writes
// the plugin table — plugin:migrate applies migrations, it does not change the
// lifecycle status.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore over db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// InstalledBuiltinSlugs implements Store (v11 BuiltinPluginMigrateService::targets:
// `where source='builtin' and status>=1 order by slug asc`).
func (s *GormStore) InstalledBuiltinSlugs(ctx context.Context) ([]string, error) {
	var slugs []string
	err := s.db.WithContext(ctx).
		Model(&store.PluginModel{}).
		Where("source = ? AND status >= ?", "builtin", int8(lifecycle.StatusInstalled)).
		Order("slug ASC").
		Pluck("slug", &slugs).Error
	if err != nil {
		return nil, err
	}
	return slugs, nil
}

// IsInstalled implements Store.
func (s *GormStore) IsInstalled(ctx context.Context, slug string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Model(&store.PluginModel{}).
		Where("slug = ? AND source = ? AND status >= ?", slug, "builtin", int8(lifecycle.StatusInstalled)).
		Count(&n).Error
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// GormMigrator is the real Migrator over GORM: it wraps store.Migrator (the
// genuine plugin migration runner that applies the built-in migrations and
// records them in the plugin_migration_ledger table). MigrateUp reports the
// versions applied by a call by diffing the ledger before and after, so it
// never re-derives or duplicates the migration definitions. PendingVersions
// computes the pending set from the ledger against the migration version
// catalog below (a compile-time transcription of store.builtinMigrations,
// pinned by a test that cross-checks it against store's real migrations).
type GormMigrator struct {
	db       *gorm.DB
	migrator *store.Migrator
}

// NewGormMigrator returns a GormMigrator over db. It reuses store.NewMigrator,
// so the applied migrations are the real DDL from the cmsplugin/store slice.
func NewGormMigrator(db *gorm.DB) *GormMigrator {
	return &GormMigrator{db: db, migrator: store.NewMigrator(db)}
}

// builtinMigrationVersions is the compile-time version catalog of the four
// built-in plugins that ship migrations, transcribed from store.builtinMigrations
// (server/service/cmsplugin/store/migrations.go). It exists only because the
// store slice keeps the migration list unexported: the plugin:migrate command's
// read-only `--check` must know the full version list to compute the pending
// set without applying anything. The running (MigrateUp) never consults this
// catalog — it delegates to store.Migrator and reports the applied versions via
// a ledger diff — so a drift here only affects `--check`, and is caught by
// TestMigrationVersionCatalogMatchesStore.
//
// Plugins absent from the map (aicontent, lulutheme, socialws) ship no
// migrations and are no-ops in both directions.
var builtinMigrationVersions = map[string][]int64{
	"adminloginbg": {20260922000201},
	"aivideo":      {20261010230101},
	"mpt":          {20260922000401, 20260922000402},
	"kanjutheme": {
		20261011223001,
		20261011223002,
		20261011223003,
		20261011223004,
		20261014213000,
		20261014240000,
		20261124217301,
	},
}

// MigrateUp implements Migrator: applies the pending migrations for slug via the
// real store.Migrator and returns the version numbers applied by this call
// (ascending), computed as the ledger diff before/after. It fails closed on an
// unknown slug rather than silently migrating nothing.
func (m *GormMigrator) MigrateUp(ctx context.Context, slug string) ([]int64, error) {
	p, ok := lifecycle.Builtin().Get(slug)
	if !ok {
		return nil, fmt.Errorf("plugin-migrate: unknown plugin slug %q", slug)
	}
	// The ledger table is created together with the `plugin` table by the core
	// schema; ensure it exists before reading so the diff never fails on a
	// half-initialized database.
	if err := store.EnsureCoreSchema(m.db); err != nil {
		return nil, err
	}
	before, err := m.appliedVersions(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := m.migrator.MigrateUp(ctx, p); err != nil {
		return nil, err
	}
	after, err := m.appliedVersions(ctx, slug)
	if err != nil {
		return nil, err
	}
	applied := make(map[int64]bool)
	for v := range after {
		if !before[v] {
			applied[v] = true
		}
	}
	return sortedInt64(applied), nil
}

// PendingVersions implements Migrator: the catalog versions not yet recorded in
// the ledger (ascending), read-only.
func (m *GormMigrator) PendingVersions(ctx context.Context, slug string) ([]int64, error) {
	if err := store.EnsureCoreSchema(m.db); err != nil {
		return nil, err
	}
	applied, err := m.appliedVersions(ctx, slug)
	if err != nil {
		return nil, err
	}
	var pending []int64
	for _, v := range builtinMigrationVersions[slug] {
		if !applied[v] {
			pending = append(pending, v)
		}
	}
	return pending, nil
}

// appliedVersions returns the ledger-recorded version set for slug.
func (m *GormMigrator) appliedVersions(ctx context.Context, slug string) (map[int64]bool, error) {
	var versions []int64
	err := m.db.WithContext(ctx).
		Table("plugin_migration_ledger").
		Where("slug = ?", slug).
		Pluck("version", &versions).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(versions))
	for _, v := range versions {
		out[v] = true
	}
	return out, nil
}
