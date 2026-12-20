package alert_event

import (
	"context"
	"os"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// openMySQL connects to the isolated synthetic MySQL 8.4 instance, gated on
// ALERT_EVENT_TEST_MYSQL_DSN exactly like the established OPENAPP_TEST_MYSQL_DSN
// / ACCESS_ANOMALY_TEST_MYSQL_DSN pattern: unset → skip (the pure unit run has
// no external service); set but unreachable → fail (never silently pass). The
// DSN must point at an empty, disposable database; the test drops alert_event
// and schema_migrations first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("ALERT_EVENT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ALERT_EVENT_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、索引与回滚断言")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	return db
}

// resetEmpty drops any prior alert_event / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS alert_event`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayIndexesAndRollback is the D15 schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the alert_event table, a second Up applies
// nothing and does not drift the schema fingerprint, the three non-unique
// indexes (idx_alert_event_rule_created / idx_alert_event_rule_end /
// idx_alert_event_status_start) are all present and ordinary (not unique), a
// full row inserts cleanly while a row missing the NOT NULL alert_rule_id is
// rejected (strict-mode 1364), and RollbackLast drops the table so a
// subsequent Up replays it.
func TestEmptyDBReplayIndexesAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single alert_event migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("alert_event") {
		t.Fatal("alert_event table missing after first Up")
	}
	// Isolation: this slice creates only alert_event, never alert_rule.
	if db.Migrator().HasTable("alert_rule") {
		t.Fatal("alert_rule table must NOT be created by the alert_event slice (sibling F01118 owns it)")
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

	// Index verification: all three indexes exist and are ordinary (non-unique),
	// read from live MySQL metadata via the Migrator.
	idxs, err := db.Migrator().GetIndexes("alert_event")
	if err != nil {
		t.Fatalf("GetIndexes(alert_event): %v", err)
	}
	names := map[string]bool{}
	for _, ix := range idxs {
		names[ix.Name()] = true
		if pk, _ := ix.PrimaryKey(); pk {
			continue // PRIMARY is expected to be unique/primary; skip it
		}
		if u, _ := ix.Unique(); u {
			t.Fatalf("index %s is unique, want ordinary: %+v", ix.Name(), ix)
		}
	}
	for _, want := range []string{
		"idx_alert_event_rule_created",
		"idx_alert_event_rule_end",
		"idx_alert_event_status_start",
	} {
		if !names[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// Positive: a full row (every NOT NULL column supplied) inserts cleanly.
	insert := `INSERT INTO alert_event
  (alert_rule_id, rule_name, metric, severity, status, value, baseline, threshold,
   summary, start_ts, last_ts, end_ts, notify_ts, notify_cnt, notify_result, created_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if err := db.Exec(insert,
		1, "http-error-alert", "http_error", 2, "triggered", 1.0000, 0.0000, 1.0000,
		"count(http_error, 5m) = 1", 1734567890, 1734567890, 0, 1734567890, 1, "sent:notify", "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}

	// Negative: alert_rule_id is NOT NULL with no default, so a row that omits
	// it must be rejected by MySQL strict mode (error 1364) rather than
	// silently writing a zero/empty value.
	omitRuleID := `INSERT INTO alert_event (rule_name, created_at) VALUES (?, ?)`
	omitErr := db.Exec(omitRuleID, "missing-rule", "2026-12-19 00:00:00").Error
	if omitErr == nil || !strings.Contains(omitErr.Error(), "alert_rule_id") {
		t.Fatalf("omit alert_rule_id insert error = %v, want MySQL 1364 mentioning alert_rule_id", omitErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("alert_event") {
		t.Fatal("alert_event table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("alert_event") {
		t.Fatal("alert_event table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
