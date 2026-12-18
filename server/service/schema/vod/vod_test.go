package vod

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly four
// migrations in ascending, unique version order that pass the versionledger's
// list validation, each with non-empty Up/Down (reversible).
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 4 {
		t.Fatalf("len(Migrations()) = %d, want 4", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	wantVersions := []int{
		VersionConfigTables,
		VersionVodTables,
		VersionContentQuality,
		VersionAuditRuleHit,
	}
	for i, m := range ms {
		if m.Version != wantVersions[i] {
			t.Fatalf("ms[%d].Version = %d, want %d", i, m.Version, wantVersions[i])
		}
		if m.Name == "" {
			t.Fatalf("ms[%d] name is empty", i)
		}
		if len(m.Up) == 0 {
			t.Fatalf("ms[%d] Up is empty: its tables would never be created", i)
		}
		if len(m.Down) == 0 {
			t.Fatalf("ms[%d] Down is empty: RollbackLast would report ErrNotReversible", i)
		}
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees against the vod slice specifically: a duplicate version and a
// non-ascending (out-of-order) list are rejected before any storage is touched.
func TestMigrationsRejectDuplicateAndOutOfOrder(t *testing.T) {
	ms := Migrations()

	dup := append([]versionledger.Migration{}, ms...)
	dup[1].Version = dup[0].Version // duplicate version
	if got := versionledger.Code(versionledger.Validate(dup)); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
		t.Fatalf("Validate(duplicate) code = %q, want %q", got, versionledger.Code(versionledger.ErrDuplicateVersion))
	}

	rev := append([]versionledger.Migration{}, ms...)
	rev[0], rev[1] = rev[1], rev[0] // swap first two → non-ascending
	if got := versionledger.Code(versionledger.Validate(rev)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}
}

// joinDDL concatenates several DDL statement slices into one newline-joined
// string, used by the shape assertions (avoids nested-append paren mistakes).
func joinDDL(parts ...[]string) string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return strings.Join(out, "\n")
}

// tableNames is the authoritative list of the fifteen vod-domain tables the
// slice owns, in no particular order (used by the shape and replay tests).
var tableNames = []string{
	"vod", "vod_i18n", "vod_person",
	"vod_play_source", "vod_play_url",
	"vod_down_source", "vod_down_url",
	"vod_plot", "vod_audit_rule", "vod_audit_rule_hit",
	"vod_play_fail", "content_quality_score",
	"player", "play_server", "downloader",
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the vod DDL: every
// table is created by an explicit CREATE TABLE IF NOT EXISTS (never
// AutoMigrate), the engine/charset is InnoDB/utf8mb4, and each table's primary
// key, unique keys and secondary indexes mirror v11 (see domains/02-vod.md §B
// and the v11 migrations they cite).
func TestDDLMatchesV11Shape(t *testing.T) {
	all := joinDDL(configTablesUp, vodTablesUp, contentQualityUp, auditRuleHitUp)

	for _, want := range []string{
		// Tables (all fifteen).
		"CREATE TABLE IF NOT EXISTS vod",
		"CREATE TABLE IF NOT EXISTS vod_i18n",
		"CREATE TABLE IF NOT EXISTS vod_person",
		"CREATE TABLE IF NOT EXISTS vod_play_source",
		"CREATE TABLE IF NOT EXISTS vod_play_url",
		"CREATE TABLE IF NOT EXISTS vod_down_source",
		"CREATE TABLE IF NOT EXISTS vod_down_url",
		"CREATE TABLE IF NOT EXISTS vod_plot",
		"CREATE TABLE IF NOT EXISTS vod_audit_rule",
		"CREATE TABLE IF NOT EXISTS vod_audit_rule_hit",
		"CREATE TABLE IF NOT EXISTS vod_play_fail",
		"CREATE TABLE IF NOT EXISTS content_quality_score",
		"CREATE TABLE IF NOT EXISTS player",
		"CREATE TABLE IF NOT EXISTS play_server",
		"CREATE TABLE IF NOT EXISTS downloader",
		// vod main-table shape and indexes.
		"PRIMARY KEY (id)",
		"pic_screenshot JSON NULL",
		"recycled_at DATETIME NULL",
		"KEY idx_list (type_id, status, updated_at)",
		"KEY idx_type1 (type_id_1, status, updated_at)",
		"KEY idx_level (level, status, updated_at)",
		"KEY idx_hits (status, hits)",
		"KEY idx_hits_day (status, hits_day)",
		"KEY idx_hits_week (status, hits_week)",
		"KEY idx_hits_month (status, hits_month)",
		"KEY idx_score (status, score)",
		"KEY idx_created (created_at)",
		"KEY idx_published (status, published_at)",
		"KEY idx_name (name(64))",
		"KEY idx_en (en(64))",
		"KEY idx_letter (letter)",
		"KEY idx_filter (type_id, year, area, lang)",
		"KEY idx_recycle (recycled_at)",
		"KEY idx_group (group_id)",
		// Split-table primary keys and unique keys.
		"PRIMARY KEY (vod_id, lang)",
		"KEY idx_lang_name (lang, name(64))",
		"UNIQUE KEY uk_vod_role_name (vod_id, role, name)",
		"KEY idx_actor (actor_id, role)",
		"UNIQUE KEY uk_vod_sid (vod_id, sid)",
		"UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid)",
		"UNIQUE KEY uk_vod_nid (vod_id, nid)",
		// vod_audit_rule signed sort + status_sort index.
		"sort INT NOT NULL DEFAULT 0",
		"KEY idx_status_sort (status, sort)",
		// vod_play_fail merged ALTER: status column + idx_status.
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"KEY idx_status (status)",
		"KEY idx_fail_count (fail_count)",
		"KEY idx_last_fail (last_fail_at)",
		// content_quality_score merged v10 shape.
		"PRIMARY KEY (mid, rid)",
		"total_score DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00",
		"score_behavior DECIMAL(5,2) UNSIGNED NOT NULL DEFAULT 0.00",
		"is_cold_start TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"KEY idx_mid_score (mid, total_score)",
		"KEY idx_score (total_score)",
		"KEY idx_cold_score (is_cold_start, total_score)",
		// vod_audit_rule_hit.
		"KEY idx_rule_id_created_at (rule_id, created_at)",
		"KEY idx_created_at (created_at)",
		// Config tables.
		"UNIQUE KEY uk_code (code)",
		// Dialect markers.
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("vod DDL missing %q", want)
		}
	}
	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("vod migration must be explicit DDL, not AutoMigrate")
	}

	// Every owned table must have a matching reversible DROP TABLE IF EXISTS.
	down := joinDDL(configTablesDown, vodTablesDown, contentQualityDown, auditRuleHitDown)
	for _, tbl := range tableNames {
		if !strings.Contains(down, "DROP TABLE IF EXISTS "+tbl) {
			t.Errorf("Down missing DROP TABLE IF EXISTS %s", tbl)
		}
	}
}

// openSQLite opens a temp-file SQLite database (the dialect the versionledger
// unit tests run on) for the slice's SQLite compatibility checks.
func openSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "schema.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// sqliteProbeMigrations mirrors Migrations()'s version numbering and names with
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// application/replay/rejection behaviors can be exercised without a MySQL
// server (the MySQL dialect of the real DDL is proven by vod_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	probe := func(i int) ([]string, []string) {
		tbl := "vod_probe_" + string(rune('a'+i))
		return []string{`CREATE TABLE IF NOT EXISTS ` + tbl + ` (id INTEGER PRIMARY KEY)`},
			[]string{`DROP TABLE IF EXISTS ` + tbl}
	}
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		up, down := probe(i)
		out[i] = versionledger.Migration{Version: m.Version, Name: m.Name, Up: up, Down: down}
	}
	return out
}

// TestVersionLedgerSQLiteCompatibility drives the vod slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies all
// four versions, a second Up applies nothing and keeps the fingerprint stable
// (replay 0), and duplicate / out-of-order versions are rejected before any
// write. This is the SQLite-compatibility half of the acceptance; the real
// MySQL DDL and unique-key enforcement are covered by vod_mysql_test.go.
func TestVersionLedgerSQLiteCompatibility(t *testing.T) {
	ctx := context.Background()

	t.Run("apply_then_replay_zero_increment", func(t *testing.T) {
		svc := versionledger.New(versionledger.NewGormStore(openSQLite(t)))
		probes := sqliteProbeMigrations()

		n1, err := svc.Up(ctx, probes)
		if err != nil {
			t.Fatalf("first Up: %v", err)
		}
		if n1 != len(probes) {
			t.Fatalf("first Up applied = %d, want %d", n1, len(probes))
		}
		fp1, err := svc.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after first Up: %v", err)
		}

		n2, err := svc.Up(ctx, probes)
		if err != nil {
			t.Fatalf("second Up: %v", err)
		}
		if n2 != 0 {
			t.Fatalf("second Up applied = %d, want 0 (幂等)", n2)
		}
		fp2, err := svc.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after second Up: %v", err)
		}
		if fp1 != fp2 {
			t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
		}

		applied, err := svc.AppliedVersions(ctx)
		if err != nil {
			t.Fatalf("AppliedVersions: %v", err)
		}
		if len(applied) != len(probes) {
			t.Fatalf("recorded versions = %v, want %d entries", applied, len(probes))
		}
	})

	t.Run("duplicate_version_rejected_before_write", func(t *testing.T) {
		svc := versionledger.New(versionledger.NewGormStore(openSQLite(t)))
		probes := sqliteProbeMigrations()
		probes[1].Version = probes[0].Version
		_, err := svc.Up(ctx, probes)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
			t.Fatalf("Up(duplicate) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrDuplicateVersion), err)
		}
	})

	t.Run("out_of_order_version_rejected_before_write", func(t *testing.T) {
		svc := versionledger.New(versionledger.NewGormStore(openSQLite(t)))
		probes := sqliteProbeMigrations()
		probes[0], probes[1] = probes[1], probes[0]
		_, err := svc.Up(ctx, probes)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(out-of-order) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
	})
}
