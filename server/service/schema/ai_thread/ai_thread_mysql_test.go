package ai_thread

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
// AI_THREAD_TEST_MYSQL_DSN exactly like the established
// OPENAPP_TEST_MYSQL_DSN / AI_CLIENT_ACTION_TEST_MYSQL_DSN pattern: unset →
// skip (the pure unit run has no external service); set but unreachable → fail
// (never silently pass). The DSN must point at an empty, disposable database;
// the test drops ai_thread and schema_migrations first so it is reentrant and
// never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("AI_THREAD_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("AI_THREAD_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、唯一键与回滚断言")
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

// resetEmpty drops any prior ai_thread / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ai_thread`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayUniqueKeyAndRollback is the D14 schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the ai_thread table, a second Up applies
// nothing and does not drift the schema fingerprint, the UNIQUE KEY uk_uid is
// both present and enforced (a duplicate uid insert is rejected as MySQL error
// 1062), and RollbackLast drops the table so a subsequent Up replays it.
func TestEmptyDBReplayUniqueKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single ai_thread migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("ai_thread") {
		t.Fatal("ai_thread table missing after first Up")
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

	// Index verification: uk_uid is UNIQUE, idx_user / idx_client are present
	// (read from live MySQL metadata via the Migrator).
	idxs, err := db.Migrator().GetIndexes("ai_thread")
	if err != nil {
		t.Fatalf("GetIndexes(ai_thread): %v", err)
	}
	unique := map[string]bool{}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if u, _ := ix.Unique(); u {
			unique[ix.Name()] = true
		} else {
			ordinary[ix.Name()] = true
		}
	}
	if !unique["uk_uid"] {
		t.Fatalf("uk_uid missing or not unique among indexes: %v", idxs)
	}
	for _, want := range []string{"idx_user", "idx_client"} {
		if !ordinary[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// Column-shape verification: every owned column exists, and deleted_at does
	// not (v11 无软删除).
	cols, err := db.Migrator().ColumnTypes("ai_thread")
	if err != nil {
		t.Fatalf("ColumnTypes(ai_thread): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{
		"id", "uid", "user_id", "client_id", "title", "search_mode",
		"status", "message_count", "last_response_id", "created_at", "updated_at",
	} {
		if !present[col] {
			t.Errorf("ai_thread missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ai_thread must have no deleted_at (v11 无软删除)")
	}

	// Positive: a full member thread (all NOT NULL columns supplied) inserts
	// cleanly; client_id is '' for a member, user_id is non-zero.
	insert := `INSERT INTO ai_thread
  (uid, user_id, client_id, title, search_mode, status, message_count, last_response_id, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if err := db.Exec(insert,
		"thr_0123456789abcdef01234567", 1, "", "科幻片推荐", "fast", 1, 0, "",
		"2026-12-19 00:00:00", "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive member insert: %v", err)
	}

	// Positive: a full guest thread (user_id=0, client_id non-empty) inserts.
	if err := db.Exec(insert,
		"thr_aaaaaaaaaaaaaaaaaaaaaaaa", 0, "guest-client-12345678", "找部科幻片", "thinking", 1, 0, "",
		"2026-12-19 00:01:00", "2026-12-19 00:01:00",
	).Error; err != nil {
		t.Fatalf("positive guest insert: %v", err)
	}

	// Negative: the same uid must be rejected by uk_uid (MySQL 1062).
	dupErr := db.Exec(insert,
		"thr_0123456789abcdef01234567", 2, "", "另一标题", "fast", 1, 0, "",
		"2026-12-19 00:02:00", "2026-12-19 00:02:00",
	).Error
	if dupErr == nil || !strings.Contains(dupErr.Error(), "Duplicate entry") {
		t.Fatalf("duplicate uid insert error = %v, want MySQL 1062 Duplicate entry", dupErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("ai_thread") {
		t.Fatal("ai_thread table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("ai_thread") {
		t.Fatal("ai_thread table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
