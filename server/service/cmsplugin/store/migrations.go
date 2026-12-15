package store

import (
	"sort"
	"time"

	"gorm.io/gorm"
)

// migrationLedgerRow maps the Go migration ledger table
// `plugin_migration_ledger`. It records which plugin migration versions have
// been applied, keyed by (slug, version) so version numbers only need to be
// unique within one plugin — mirroring v11 PluginMigrationRunner's "每个插件
// 一张独立版本表" decision, expressed here as a single composite-key table
// (the runner is not Phinx, so the per-plugin Phinx table names are not
// replayed verbatim; the isolation semantics are identical).
type migrationLedgerRow struct {
	Slug      string    `gorm:"column:slug;type:varchar(64);not null;primaryKey"`
	Version   int64     `gorm:"column:version;not null;primaryKey"`
	Name      string    `gorm:"column:name;type:varchar(255);not null"`
	AppliedAt time.Time `gorm:"column:applied_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (migrationLedgerRow) TableName() string { return "plugin_migration_ledger" }

// Migration is one versioned, reversible plugin schema step. Up creates the
// table(s) a plugin owns; Down drops them (the only way to reach Down is an
// explicit drop_data uninstall, mirroring v11 "卸载默认保留数据表").
type Migration struct {
	Version int64
	Name    string
	Up      func(tx *gorm.DB) error
	Down    func(tx *gorm.DB) error
}

// createTable returns an Up step that auto-creates the model's table
// (idempotent at the DDL level, though the ledger short-circuits re-runs).
func createTable(model any) func(*gorm.DB) error {
	return func(tx *gorm.DB) error { return tx.AutoMigrate(model) }
}

// dropTable returns a Down step that drops the model's table.
func dropTable(model any) func(*gorm.DB) error {
	return func(tx *gorm.DB) error { return tx.Migrator().DropTable(model) }
}

// combine runs several steps in order and stops at the first error.
func combine(steps ...func(*gorm.DB) error) func(*gorm.DB) error {
	return func(tx *gorm.DB) error {
		for _, s := range steps {
			if err := s(tx); err != nil {
				return err
			}
		}
		return nil
	}
}

// builtinMigrations is the compile-time migration table for the seven built-in
// plugins, keyed by slug. aicontent, lulutheme and socialws ship no migrations
// (their entries are absent, so MigrateUp/MigrateDown are no-ops for them).
// Versions reuse the v11 create-migration numbers for traceability; kanjutheme
// post-create ALTERs are folded into the create step (net schema), documented
// in model.go.
var builtinMigrations = map[string][]Migration{
	"adminloginbg": {
		{
			Version: 20260922000201,
			Name:    "create_plugin_adminloginbg_image_table",
			Up:      createTable(&AdminLoginBgImageModel{}),
			Down:    dropTable(&AdminLoginBgImageModel{}),
		},
	},
	"aivideo": {
		{
			Version: 20261010230101,
			Name:    "create_plugin_aivideo_task_table",
			Up:      createTable(&AivideoTaskModel{}),
			Down:    dropTable(&AivideoTaskModel{}),
		},
	},
	"mpt": {
		{
			Version: 20260922000401,
			Name:    "create_plugin_mpt_rule_table",
			Up:      createTable(&MptRuleModel{}),
			Down:    dropTable(&MptRuleModel{}),
		},
		{
			Version: 20260922000402,
			Name:    "create_plugin_mpt_unlock_table",
			Up:      createTable(&MptUnlockModel{}),
			Down:    dropTable(&MptUnlockModel{}),
		},
	},
	"kanjutheme": {
		{
			Version: 20261011223001,
			Name:    "create_plugin_kanjutheme_playlist_table",
			Up:      createTable(&KanjuPlaylistModel{}),
			Down:    dropTable(&KanjuPlaylistModel{}),
		},
		{
			Version: 20261011223002,
			Name:    "create_plugin_kanjutheme_playlist_item_table",
			Up:      createTable(&KanjuPlaylistItemModel{}),
			Down:    dropTable(&KanjuPlaylistItemModel{}),
		},
		{
			Version: 20261011223003,
			Name:    "create_plugin_kanjutheme_ai_session_table",
			Up:      createTable(&KanjuAiSessionModel{}),
			Down:    dropTable(&KanjuAiSessionModel{}),
		},
		{
			Version: 20261011223004,
			Name:    "create_plugin_kanjutheme_ai_message_table",
			Up:      createTable(&KanjuAiMessageModel{}),
			Down:    dropTable(&KanjuAiMessageModel{}),
		},
		{
			Version: 20261014213000,
			Name:    "create_plugin_kanjutheme_watch_calendar_tables",
			Up:      combine(createTable(&KanjuWatchCalendarSnapshotModel{}), createTable(&KanjuWatchCalendarItemModel{})),
			Down:    combine(dropTable(&KanjuWatchCalendarItemModel{}), dropTable(&KanjuWatchCalendarSnapshotModel{})),
		},
		{
			Version: 20261014240000,
			Name:    "create_plugin_kanjutheme_remaining_api_tables",
			Up: combine(
				createTable(&KanjuReportEventModel{}),
				createTable(&KanjuSkipSettingModel{}),
				createTable(&KanjuPreferenceLabelModel{}),
				createTable(&KanjuAiImageJobModel{}),
			),
			Down: combine(
				dropTable(&KanjuAiImageJobModel{}),
				dropTable(&KanjuPreferenceLabelModel{}),
				dropTable(&KanjuSkipSettingModel{}),
				dropTable(&KanjuReportEventModel{}),
			),
		},
		{
			Version: 20261124217301,
			Name:    "create_plugin_kanjutheme_playlist_favorite_table",
			Up:      createTable(&KanjuPlaylistFavoriteModel{}),
			Down:    dropTable(&KanjuPlaylistFavoriteModel{}),
		},
	},
}

// migrationsFor returns the plugin's migrations in ascending version order, or
// nil when the plugin ships none.
func migrationsFor(slug string) []Migration {
	ms, ok := builtinMigrations[slug]
	if !ok {
		return nil
	}
	out := append([]Migration(nil), ms...)
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

// appliedVersions returns the set of ledger versions already applied for slug.
func appliedVersions(tx *gorm.DB, slug string) (map[int64]bool, error) {
	var rows []migrationLedgerRow
	if err := tx.Where("slug = ?", slug).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(rows))
	for _, r := range rows {
		out[r.Version] = true
	}
	return out, nil
}
