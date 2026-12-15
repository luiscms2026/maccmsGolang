// Package store is the D07 persistence slice for the built-in plugin lifecycle:
// it provides the GORM models for the `plugin` main table and the 15 business
// tables owned by the four migrating plugins, a migration ledger and runner,
// the real lifecycle.Store (GormStore) and lifecycle.Migrator (Migrator), plus
// the per-slug lock and conditional-update primitives that make concurrent
// install/enable/disable/uninstall safe against half-installed states.
//
// It plugs into the already-verified lifecycle state machine without changing
// it: wire a *lifecycle.Manager with store.NewGormStore(db) and
// store.NewMigrator(db) (via lifecycle.WithMigrator), and wrap the manager with
// store.NewLockedManager when concurrent lifecycle actions on one slug are
// possible. Production uses MySQL; tests use an isolated SQLite file so no
// external service is involved.
package store

import (
	"gorm.io/gorm"
)

// EnsureCoreSchema creates the `plugin` lifecycle table and the
// `plugin_migration_ledger` table if they are absent. It is idempotent
// (AutoMigrate) and safe to call on every startup, matching v11's
// up-twice-with-no-surprises requirement. The plugin business tables are NOT
// created here — they belong to each plugin's migrations and appear only after
// that plugin is installed.
func EnsureCoreSchema(db *gorm.DB) error {
	return db.AutoMigrate(&PluginModel{}, &migrationLedgerRow{})
}
