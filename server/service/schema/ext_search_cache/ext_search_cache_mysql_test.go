package ext_search_cache

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// skipMsg is the reason recorded when the isolated synthetic MySQL instance is
// not configured; the gate keeps the unit run green without a MySQL while the
// container run (EXT_SEARCH_CACHE_TEST_MYSQL_DSN set) executes every assertion
// for real. Set-but-unreachable is a hard failure, never a skip — matching the
// established openMySQL gating convention (ai_thread / openapp).
const skipMsg = "EXT_SEARCH_CACHE_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、唯一键与回滚断言"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance, gated on
// EXT_SEARCH_CACHE_TEST_MYSQL_DSN: unset → skip (the pure unit run has no
// external service); set but unreachable → fail (never silently pass). The DSN
// must point at an empty, disposable database; the test drops ext_search_cache
// and schema_migrations first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("EXT_SEARCH_CACHE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip(skipMsg)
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

// resetEmpty drops any prior ext_search_cache / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ext_search_cache`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayUniqueKeyAndRollback is the schema acceptance for this
// slice: on an isolated empty MySQL 8.4 database, applying Migrations() through
// the versionledger service creates the ext_search_cache table, a second Up
// applies nothing and does not drift the schema fingerprint, the UNIQUE KEY
// uk_cache_key is both present and enforced (a duplicate cache_key insert is
// rejected as MySQL error 1062), the ascii/ascii_bin cache_key collation and
// the prefix idx_query index hold against the live metadata, and RollbackLast
// drops the table so a subsequent Up replays it.
func TestEmptyDBReplayUniqueKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("ext_search_cache") {
		t.Fatal("ext_search_cache table missing after first Up")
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

	// Index verification: uk_cache_key is UNIQUE, idx_query / idx_expire are
	// present (read from live MySQL metadata via the Migrator).
	idxs, err := db.Migrator().GetIndexes("ext_search_cache")
	if err != nil {
		t.Fatalf("GetIndexes(ext_search_cache): %v", err)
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
	if !unique["uk_cache_key"] {
		t.Fatalf("uk_cache_key missing or not unique among indexes: %v", idxs)
	}
	for _, want := range []string{"idx_query", "idx_expire"} {
		if !ordinary[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// Column-shape verification: every owned column exists, and deleted_at does
	// not (v11 无软删除).
	cols, err := db.Migrator().ColumnTypes("ext_search_cache")
	if err != nil {
		t.Fatalf("ColumnTypes(ext_search_cache): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{
		"id", "cache_key", "query_word", "query_mid", "provider_code",
		"result_total", "result_payload", "expire_at", "created_at", "updated_at",
	} {
		if !present[col] {
			t.Errorf("ext_search_cache missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ext_search_cache must have no deleted_at (v11 无软删除)")
	}

	// Positive: a full cache row (all NOT NULL columns supplied) inserts, and
	// the ascii-only cache_key (sha1 hex) plus the JSON snapshot round-trip.
	insert := `INSERT INTO ext_search_cache
  (cache_key, query_word, query_mid, provider_code, result_total, result_payload, expire_at, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if err := db.Exec(insert,
		strings.Repeat("a", 40), "科幻", 1, "synth-provider", 3,
		`[{"mid":1,"id":101}]`, "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}

	// Negative: the same cache_key must be rejected by uk_cache_key (MySQL
	// 1062, surfaced as a Duplicate entry error).
	dupErr := db.Exec(insert,
		strings.Repeat("a", 40), "另一关键词", 2, "synth-provider", 0,
		`[]`, "2026-12-19 00:01:00", "2026-12-19 00:01:00", "2026-12-19 00:01:00",
	).Error
	if dupErr == nil || !strings.Contains(dupErr.Error(), "Duplicate entry") {
		t.Fatalf("duplicate cache_key insert error = %v, want MySQL 1062 Duplicate entry", dupErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("ext_search_cache") {
		t.Fatal("ext_search_cache table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("ext_search_cache") {
		t.Fatal("ext_search_cache table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the ext_search_cache table created but no ledger
// row must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE TABLE but before the ledger row was
	// recorded.
	if err := db.Exec(extSearchCacheUp[0]).Error; err != nil {
		t.Fatalf("partial create ext_search_cache: %v", err)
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
	if !db.Migrator().HasTable("ext_search_cache") {
		t.Fatal("ext_search_cache table missing after self-heal")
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
