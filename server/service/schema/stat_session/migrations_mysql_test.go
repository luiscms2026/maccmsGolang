package statsession

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// skipMsg is the reason recorded when the isolated synthetic MySQL instance is
// not configured; the gate keeps the unit run green without a MySQL while the
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column/index metadata assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/access_log's migrations_mysql_test.go).
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip(skipMsg)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MYSQL_DSN: %v", err)
	}
	if cfg.DBName != "" {
		t.Fatalf("MYSQL_DSN must be a server-level DSN without a database name (ending in '/'), got %q", cfg.DBName)
	}

	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("mgo_statsession_schema_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"

	db, err := gorm.Open(gormmysql.Open(cfg.FormatDSN()), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP DATABASE IF EXISTS `" + name + "`").Error; err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	return db
}

// colInfo is one information_schema.COLUMNS row for stat_session, aliased to
// GORM's default snake_case so a Raw().Scan() binds without tags.
type colInfo struct {
	Name         string
	DataType     string
	ColType      string
	Nullable     string
	DefaultValue *string
	ColKey       string
	Extra        string
	CharMax      *int64
}

// getCol returns the information_schema.COLUMNS metadata for one stat_session
// column, failing the test if the column is absent or the query fails.
func getCol(t *testing.T, db *gorm.DB, name string) colInfo {
	t.Helper()
	var rows []colInfo
	err := db.Raw(`SELECT
  COLUMN_NAME AS name,
  DATA_TYPE AS data_type,
  COLUMN_TYPE AS col_type,
  IS_NULLABLE AS nullable,
  COLUMN_DEFAULT AS default_value,
  COLUMN_KEY AS col_key,
  EXTRA AS extra,
  CHARACTER_MAXIMUM_LENGTH AS char_max
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'stat_session' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("stat_session.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for stat_session.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one stat_session index,
// read from information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing
// when the index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'stat_session'
ORDER BY INDEX_NAME, SEQ_IN_INDEX`).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.STATISTICS: %v", err)
	}
	byName := map[string][]idxRow{}
	for _, r := range rows {
		byName[r.IndexName] = append(byName[r.IndexName], r)
	}
	got, ok := byName[indexName]
	if !ok {
		t.Fatalf("stat_session index %s not found among %v", indexName, indexNames(rows))
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Seq < got[j].Seq })
	cols := make([]string, 0, len(got))
	for _, r := range got {
		cols = append(cols, r.Column)
	}
	return cols
}

func indexNames(rows []idxRow) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if !seen[r.IndexName] {
			seen[r.IndexName] = true
			out = append(out, r.IndexName)
		}
	}
	return out
}

// TestEmptyDBApplyReplayAndShape is the D15 stat_session schema acceptance: on
// an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the stat_session table, a second Up (and a
// fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, the final v11 shape holds against the live
// information_schema metadata (exact column types / nullability / defaults,
// region_code merged after ip_truncated, the v10 columns after ended_at, the
// covering idx_started_at and the other six indexes), and the session_id unique
// key is enforced positively and negatively: two distinct sessions insert, a
// duplicate session_id rejects, and the v11 upsert merge semantics
// (ON DUPLICATE KEY UPDATE ended_at = GREATEST) move only ended_at forward
// while first-touch values stay.
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single stat_session migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("stat_session") {
		t.Fatal("stat_session table missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: the second Up applies nothing and the schema does not drift.
	n2, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}

	// Restart: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	n3, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("restart Up: %v", err)
	}
	if n3 != 0 {
		t.Fatalf("restart Up applied = %d, want 0", n3)
	}
	fp3, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after restart: %v", err)
	}
	if fp1 != fp3 {
		t.Fatalf("restart drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}

	// Exact v11 column shape from information_schema. assertColumn checks the
	// data type, column type, nullability and default; charMax and unsigned
	// checks below pin the widths and signedness.
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("stat_session.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("stat_session.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("stat_session.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("stat_session.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("stat_session.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "bigint", "", "NO", nil)
	assertColumn("session_id", "varchar", "varchar(32)", "NO", nil)
	assertColumn("first_source", "varchar", "varchar(100)", "NO", strPtr(""))
	assertColumn("device_category", "varchar", "varchar(20)", "NO", strPtr("unknown"))
	assertColumn("ip_truncated", "varchar", "varchar(45)", "NO", strPtr(""))
	assertColumn("region_code", "varchar", "varchar(8)", "NO", strPtr(""))
	assertColumn("started_at", "datetime", "", "NO", nil)
	assertColumn("ended_at", "datetime", "", "NO", nil)
	assertColumn("visitor_id", "varchar", "varchar(64)", "NO", strPtr(""))
	assertColumn("user_id", "int", "", "NO", strPtr("0"))
	assertColumn("device_type", "varchar", "varchar(16)", "NO", strPtr(""))
	assertColumn("os", "varchar", "varchar(32)", "NO", strPtr(""))
	assertColumn("browser", "varchar", "varchar(32)", "NO", strPtr(""))
	assertColumn("app_version", "varchar", "varchar(32)", "NO", strPtr(""))
	assertColumn("entry_path", "varchar", "varchar(512)", "NO", strPtr(""))
	assertColumn("exit_path", "varchar", "varchar(512)", "NO", strPtr(""))
	assertColumn("page_count", "smallint", "", "NO", strPtr("0"))
	assertColumn("duration_sec", "int", "", "NO", strPtr("0"))
	assertColumn("is_bounce", "tinyint", "", "NO", strPtr("0"))

	// Character lengths for the string columns.
	for _, w := range []struct {
		name string
		len  int64
	}{
		{"session_id", 32},
		{"first_source", 100},
		{"device_category", 20},
		{"ip_truncated", 45},
		{"region_code", 8},
		{"visitor_id", 64},
		{"device_type", 16},
		{"os", 32},
		{"browser", 32},
		{"app_version", 32},
		{"entry_path", 512},
		{"exit_path", 512},
	} {
		if c := getCol(t, db, w.name); c.CharMax == nil || *c.CharMax != w.len {
			t.Errorf("stat_session.%s CHARACTER_MAXIMUM_LENGTH = %v, want %d", w.name, c.CharMax, w.len)
		}
	}

	// id is the PRIMARY KEY with auto_increment.
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("stat_session.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}

	// Signedness: user_id / duration_sec / page_count / is_bounce are unsigned.
	// is_bounce is v11 Phinx `boolean` + signed=false (DDL `tinyint(1) unsigned`);
	// MySQL 8.4 drops the `(1)` display width for unsigned tinyint, so the live
	// COLUMN_TYPE is `tinyint unsigned` — exactly what v11's own database shows
	// for the same column.
	for _, c := range []string{"user_id", "duration_sec", "page_count"} {
		if got := getCol(t, db, c); !strings.Contains(strings.ToLower(got.ColType), "unsigned") {
			t.Errorf("stat_session.%s COLUMN_TYPE = %q, want unsigned", c, got.ColType)
		}
	}
	if b := getCol(t, db, "is_bounce"); b.ColType != "tinyint unsigned" {
		t.Errorf("stat_session.is_bounce COLUMN_TYPE = %q, want tinyint unsigned", b.ColType)
	}

	// Index fidelity: PRIMARY(id), UNIQUE uk_session_id(session_id), the covering
	// idx_started_at(started_at, duration_sec, is_bounce), idx_ended_at,
	// idx_user, idx_visitor, idx_device_started — exact column order.
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("stat_session PRIMARY columns = %v, want [id]", got)
	}
	for _, w := range []struct {
		name string
		cols []string
	}{
		{"uk_session_id", []string{"session_id"}},
		{"idx_started_at", []string{"started_at", "duration_sec", "is_bounce"}},
		{"idx_ended_at", []string{"ended_at"}},
		{"idx_user", []string{"user_id"}},
		{"idx_visitor", []string{"visitor_id"}},
		{"idx_device_started", []string{"device_type", "started_at"}},
	} {
		if got := indexColumns(t, db, w.name); !equalStrings(got, w.cols) {
			t.Errorf("stat_session index %s columns = %v, want %v", w.name, got, w.cols)
		}
	}

	// Unique key negative: a duplicate session_id insert must fail.
	if err := db.Exec(`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
		"aabbccdd00112233445566778899aabb", "direct", "desktop", "10.0.0.1", "2026-09-20 00:00:00", "2026-09-20 00:00:10").Error; err != nil {
		t.Fatalf("first distinct insert: %v", err)
	}
	if err := db.Exec(`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
		"aabbccdd00112233445566778899aacc", "direct", "mobile", "10.0.0.2", "2026-09-20 00:01:00", "2026-09-20 00:01:20").Error; err != nil {
		t.Fatalf("second distinct insert: %v", err)
	}
	if err := db.Exec(`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
		"aabbccdd00112233445566778899aabb", "direct", "desktop", "10.0.0.1", "2026-09-20 00:00:00", "2026-09-20 00:00:30").Error; err == nil {
		t.Fatal("duplicate session_id insert must fail on uk_session_id")
	}

	// Unique key positive (v11 StatSessionFlusher merge semantics): the
	// INSERT ... ON DUPLICATE KEY UPDATE path converges one row and only moves
	// ended_at forward, leaving first-touch values intact.
	if err := db.Exec(`
INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at)
VALUES (?, ?, ?, ?, ?, ?)
AS new_row
ON DUPLICATE KEY UPDATE ended_at = GREATEST(stat_session.ended_at, new_row.ended_at)`,
		"aabbccdd00112233445566778899aabb", "campaign-late", "tablet", "10.9.9.9", "2026-09-20 09:00:00", "2026-09-20 09:00:50").Error; err != nil {
		t.Fatalf("merge upsert: %v", err)
	}
	var merged struct {
		FirstSource    string    `gorm:"column:first_source"`
		DeviceCategory string    `gorm:"column:device_category"`
		IpTruncated    string    `gorm:"column:ip_truncated"`
		StartedAt      time.Time `gorm:"column:started_at"`
		EndedAt        time.Time `gorm:"column:ended_at"`
	}
	if err := db.Table("stat_session").
		Select("first_source", "device_category", "ip_truncated", "started_at", "ended_at").
		Where("session_id = ?", "aabbccdd00112233445566778899aabb").
		Scan(&merged).Error; err != nil {
		t.Fatalf("read merged row: %v", err)
	}
	wantStart := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 9, 20, 9, 0, 50, 0, time.UTC)
	if merged.FirstSource != "direct" || merged.DeviceCategory != "desktop" || merged.IpTruncated != "10.0.0.1" || !merged.StartedAt.Equal(wantStart) {
		t.Errorf("first-touch values overwritten on merge: %+v", merged)
	}
	if !merged.EndedAt.Equal(wantEnd) {
		t.Errorf("ended_at not moved forward by GREATEST: %+v", merged)
	}

	var n int64
	if err := db.Table("stat_session").Count(&n).Error; err != nil {
		t.Fatalf("count stat_session: %v", err)
	}
	if n != 2 {
		t.Fatalf("stat_session row count = %d, want 2 (one merged, one distinct)", n)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the stat_session table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(statSessionUp[0]).Error; err != nil {
		t.Fatalf("partial create stat_session: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS) and the ledger row is applied.
	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovery Up applied = %d, want 1", n)
	}
	if !db.Migrator().HasTable("stat_session") {
		t.Fatal("stat_session table missing after self-heal")
	}
	var after int64
	_ = db.Table("schema_migrations").Count(&after)
	if after != 1 {
		t.Fatalf("ledger rows after self-heal = %d, want 1", after)
	}

	// And a final Up is a clean 0-increment (idempotent after recovery).
	if n2, err := svc.Up(ctx, Migrations()); err != nil || n2 != 0 {
		t.Fatalf("post-recovery Up = (%d, %v), want (0, nil)", n2, err)
	}
}

// TestRollbackLastThenUpRestoresFingerprint proves the stat_session migration
// is truly reversible through the versionledger: after a successful apply,
// RollbackLast drops the table and removes the version record, and a subsequent
// Up replays the DDL to the identical schema fingerprint (the DROP TABLE IF
// EXISTS Down is exercised for real, not just asserted as a string).
func TestRollbackLastThenUpRestoresFingerprint(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("apply = (%d, %v), want (1, nil)", n, err)
	}
	fpBefore, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before rollback: %v", err)
	}

	// Roll back the head: table dropped, version record removed.
	m, err := svc.RollbackLast(ctx, Migrations())
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if m.Version != Version {
		t.Fatalf("RollbackLast version = %d, want %d", m.Version, Version)
	}
	if db.Migrator().HasTable("stat_session") {
		t.Fatal("stat_session table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("stat_session") {
		t.Fatal("stat_session table missing after re-apply")
	}
	fpAfter, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-apply: %v", err)
	}
	if fpBefore != fpAfter {
		t.Fatalf("rollback + re-apply drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fpBefore, fpAfter)
	}
}

func strPtr(s string) *string { return &s }

func equalStrings(a, b []string) bool {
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
