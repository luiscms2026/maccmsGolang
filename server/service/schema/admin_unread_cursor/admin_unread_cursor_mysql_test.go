package admin_unread_cursor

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
// ADMIN_UNREAD_CURSOR_TEST_MYSQL_DSN exactly like the established
// ACCESS_ANOMALY_TEST_MYSQL_DSN pattern: unset → skip (the pure unit run has no
// external service); set but unreachable → fail (never silently pass). The DSN
// must point at an empty, disposable database; the test drops
// admin_unread_cursor and schema_migrations first so it is reentrant and never
// touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("ADMIN_UNREAD_CURSOR_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ADMIN_UNREAD_CURSOR_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、复合主键与回滚断言")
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

// resetEmpty drops any prior admin_unread_cursor / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS admin_unread_cursor`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayCompositeKeyAndRollback is the D12 schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the admin_unread_cursor table, a second Up
// applies nothing and does not drift the schema fingerprint, the composite
// PRIMARY KEY (admin_id, kind) is both present and enforced (a duplicate
// (admin_id, kind) insert is rejected as MySQL error 1062), and RollbackLast
// drops the table so a subsequent Up replays it.
func TestEmptyDBReplayCompositeKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single admin_unread_cursor
	// migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("admin_unread_cursor") {
		t.Fatal("admin_unread_cursor table missing after first Up")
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

	// Index verification: the composite PK (admin_id, kind) is the PRIMARY key
	// and spans exactly those two columns (read from live MySQL metadata via the
	// Migrator). No surrogate auto-increment id exists.
	idxs, err := db.Migrator().GetIndexes("admin_unread_cursor")
	if err != nil {
		t.Fatalf("GetIndexes(admin_unread_cursor): %v", err)
	}
	var primaryColumns []string
	foundPrimary := false
	for _, ix := range idxs {
		pk, _ := ix.PrimaryKey()
		if pk {
			foundPrimary = true
			primaryColumns = ix.Columns()
		}
	}
	if !foundPrimary {
		t.Fatalf("composite PRIMARY KEY missing among indexes: %v", idxs)
	}
	if len(primaryColumns) != 2 || primaryColumns[0] != "admin_id" || primaryColumns[1] != "kind" {
		t.Fatalf("PRIMARY KEY columns = %v, want [admin_id kind]", primaryColumns)
	}
	if db.Migrator().HasColumn("admin_unread_cursor", "id") {
		t.Fatal("admin_unread_cursor must not have a surrogate id column (v11 id=>false)")
	}

	// Positive: a primary-key kind row (last_read_at NULL) and a playfail kind
	// row (last_read_at populated) both insert cleanly.
	insert := `INSERT INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at)
  VALUES (?, ?, ?, ?, ?)`
	if err := db.Exec(insert, 1, "comment", 0, nil, "2026-12-19 00:00:00").Error; err != nil {
		t.Fatalf("positive comment insert: %v", err)
	}
	if err := db.Exec(insert, 1, "playfail", 0, "2026-12-19 00:00:00", "2026-12-19 00:00:00").Error; err != nil {
		t.Fatalf("positive playfail insert: %v", err)
	}
	if err := db.Exec(insert, 2, "comment", 5, nil, "2026-12-19 00:01:00").Error; err != nil {
		t.Fatalf("positive second-admin comment insert: %v", err)
	}

	// Negative: the same (admin_id, kind) must be rejected by the composite PK.
	dupErr := db.Exec(insert, 1, "comment", 99, nil, "2026-12-19 00:02:00").Error
	if dupErr == nil || !strings.Contains(dupErr.Error(), "Duplicate entry") {
		t.Fatalf("duplicate (admin_id, kind) insert error = %v, want MySQL 1062 Duplicate entry", dupErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("admin_unread_cursor") {
		t.Fatal("admin_unread_cursor table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("admin_unread_cursor") {
		t.Fatal("admin_unread_cursor table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
