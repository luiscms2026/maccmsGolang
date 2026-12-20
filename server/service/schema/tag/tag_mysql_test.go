package tag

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
// TAG_TEST_MYSQL_DSN exactly like the established ACTOR_TEST_MYSQL_DSN /
// OPENAPP_TEST_MYSQL_DSN / TYPE_TEST_MYSQL_DSN pattern: unset → skip (the pure
// unit run has no external service); set but unreachable → fail (never silently
// pass). The DSN must point at an empty, disposable database; the test drops
// tag and schema_migrations first so it is reentrant and never touches real
// data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TAG_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TAG_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、唯一键与回滚断言")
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

// resetEmpty drops any prior tag / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS tag`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayIndexesAndRollback is the D03 tag schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the tag table, a second Up applies nothing and
// does not drift the schema fingerprint, the final v11 shape holds (PK id,
// UNIQUE KEY uk_name, UNIQUE KEY uk_slug from the merged 20260911000001 ALTER,
// ordinary KEY idx_use_count), a full row and a minimal row insert cleanly
// while a duplicate name and a duplicate slug are both rejected as MySQL 1062,
// a NULL name and an over-long name are rejected, and RollbackLast drops the
// table so a subsequent Up replays it.
func TestEmptyDBReplayIndexesAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single tag migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("tag") {
		t.Fatal("tag table missing after first Up")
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

	// Column fidelity: the final v11 shape (5 columns, no updated_at).
	cols, err := db.Migrator().ColumnTypes("tag")
	if err != nil {
		t.Fatalf("ColumnTypes(tag): %v", err)
	}
	got := map[string]bool{}
	for _, c := range cols {
		got[c.Name()] = true
	}
	for _, want := range []string{"id", "name", "slug", "use_count", "created_at"} {
		if !got[want] {
			t.Fatalf("tag.%s column missing: %v", want, got)
		}
	}
	if got["updated_at"] {
		t.Fatal("tag has an unexpected updated_at column (v11 tag only has created_at)")
	}

	// Index verification: PRIMARY (id) is primary; uk_name and uk_slug are
	// UNIQUE; idx_use_count is the only ordinary secondary key.
	idxs, err := db.Migrator().GetIndexes("tag")
	if err != nil {
		t.Fatalf("GetIndexes(tag): %v", err)
	}
	uniq := map[string]bool{}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		u, _ := ix.Unique()
		switch ix.Name() {
		case "PRIMARY":
			continue // PRIMARY is unique by definition
		case "uk_name", "uk_slug":
			if !u {
				t.Fatalf("tag secondary index %s is not UNIQUE, want UNIQUE (v11 uk_name/uk_slug)", ix.Name())
			}
			uniq[ix.Name()] = true
		default:
			if u {
				t.Fatalf("tag secondary index %s is UNIQUE, want ordinary (v11 idx_use_count is ordinary)", ix.Name())
			}
			ordinary[ix.Name()] = true
		}
	}
	for _, want := range []string{"uk_name", "uk_slug"} {
		if !uniq[want] {
			t.Fatalf("index %s missing among unique indexes: %v", want, idxs)
		}
	}
	if !ordinary["idx_use_count"] {
		t.Fatalf("index idx_use_count missing among ordinary indexes: %v", idxs)
	}

	// insert is a full 4-column INSERT (id auto-increment excluded) so each
	// call binds exactly one value per column, keeping the positive cases 1:1
	// with the v11 column list.
	insert := `INSERT INTO tag (name, slug, use_count, created_at) VALUES (?, ?, ?, ?)`

	// Positive 1: a full tag row.
	if err := db.Exec(insert, "动作", "dongzuo", 3, "2026-12-20 00:00:00").Error; err != nil {
		t.Fatalf("positive full insert: %v", err)
	}

	// Positive 2: a minimal tag row (name only, slug/use_count defaulted).
	if err := db.Exec(`INSERT INTO tag (name) VALUES ('科幻')`).Error; err != nil {
		t.Fatalf("positive minimal insert: %v", err)
	}

	// Negative 1: duplicate name must be rejected as MySQL 1062 (uk_name).
	if err := db.Exec(`INSERT INTO tag (name, slug) VALUES ('动作', 'dongzuo-2')`).Error; err == nil || !strings.Contains(err.Error(), "Duplicate entry") {
		t.Fatalf("duplicate name insert error = %v, want MySQL 1062 Duplicate entry (uk_name)", err)
	}

	// Negative 2: duplicate slug must be rejected as MySQL 1062 (uk_slug from
	// the merged 20260911000001 ALTER).
	if err := db.Exec(`INSERT INTO tag (name, slug) VALUES ('其他', 'dongzuo')`).Error; err == nil || !strings.Contains(err.Error(), "Duplicate entry") {
		t.Fatalf("duplicate slug insert error = %v, want MySQL 1062 Duplicate entry (uk_slug)", err)
	}

	// Negative 3: name is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO tag (name) VALUES (NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL name insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 4: name is VARCHAR(60) — a 61-character value must be rejected
	// by strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO tag (name) VALUES ('` + strings.Repeat("a", 61) + `')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long name insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("tag") {
		t.Fatal("tag table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("tag") {
		t.Fatal("tag table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left the `tag` table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(tagUp[0]).Error; err != nil {
		t.Fatalf("partial create tag: %v", err)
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
