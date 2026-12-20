package typeschema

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
// TYPE_TEST_MYSQL_DSN exactly like the established ACTOR_TEST_MYSQL_DSN /
// OPENAPP_TEST_MYSQL_DSN pattern: unset → skip (the pure unit run has no
// external service); set but unreachable → fail (never silently pass). The DSN
// must point at an empty, disposable database; the test drops type and
// schema_migrations first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TYPE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TYPE_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、索引与回滚断言")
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

// resetEmpty drops any prior type / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS type`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayIndexesAndRollback is the D03 type schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the type table, a second Up applies nothing
// and does not drift the schema fingerprint, the three v11 KEYs are present
// (all ordinary, none unique — type.en is application-level unique), a full
// row and a minimal row insert cleanly while a NULL name (NOT NULL column) and
// an over-long name (VARCHAR(60)) are both rejected, and RollbackLast drops the
// table so a subsequent Up replays it.
func TestEmptyDBReplayIndexesAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single type migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("type") {
		t.Fatal("type table missing after first Up")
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

	// Index verification: the three v11 KEYs are present and none of them is
	// UNIQUE (type.en is application-level unique, not a DB constraint).
	idxs, err := db.Migrator().GetIndexes("type")
	if err != nil {
		t.Fatalf("GetIndexes(type): %v", err)
	}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue // PRIMARY is unique by definition; the v11 no-UK fact is about the secondary keys
		}
		if u, _ := ix.Unique(); u {
			t.Fatalf("type secondary index %s is UNIQUE, want ordinary (v11 type.en is application-level unique)", ix.Name())
		}
		ordinary[ix.Name()] = true
	}
	for _, want := range []string{
		"idx_mid_status_sort", "idx_pid", "idx_en",
	} {
		if !ordinary[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// insert is a full 21-column INSERT (id auto-increment excluded) so each
	// call binds exactly one value per column, keeping the positive cases 1:1
	// with the v11 column list.
	insert := `INSERT INTO type
  (name, en, sort, mid, pid, status, tpl, tpl_list, tpl_detail, tpl_play,
   tpl_down, seo_key, seo_des, seo_title, union_ids, extend, logo, pic,
   jump_url, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	// Positive 1: a full top-level vod category with JSON columns filled.
	if err := db.Exec(insert,
		// name, en, sort, mid, pid, status
		"电视剧", "drama", 1, 1, 0, 1,
		// tpl, tpl_list, tpl_detail, tpl_play, tpl_down
		"", "", "", "", "",
		// seo_key, seo_des, seo_title
		"电视剧,剧集", "电视剧分类", "电视剧",
		// union_ids, extend, logo, pic, jump_url
		"[2,3]", "{\"area\":[\"内地\"]}", "https://img.test/drama.png", "", "",
		// created_at, updated_at
		"2026-12-20 00:00:00", "2026-12-20 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive full insert: %v", err)
	}

	// Positive 2: a minimal child category (mid=1, pid set) with JSON columns
	// NULL (union_ids/extend are nullable).
	if err := db.Exec(insert,
		// name, en, sort, mid, pid, status
		"悬疑", "xuanyi", 0, 1, 1, 1,
		// tpl, tpl_list, tpl_detail, tpl_play, tpl_down
		"", "", "", "", "",
		// seo_key, seo_des, seo_title
		"", "", "",
		// union_ids, extend, logo, pic, jump_url
		nil, nil, "", "", "",
		// created_at, updated_at
		"2026-12-20 01:00:00", "2026-12-20 01:00:00",
	).Error; err != nil {
		t.Fatalf("positive minimal insert: %v", err)
	}

	// Positive 3 (v11 no-unique-en fact): two rows may share the same `en`
	// (idx_en is ordinary, not unique) — the DB must accept the duplicate.
	if err := db.Exec(`INSERT INTO type (name, en, mid) VALUES ('同名二', 'drama', 1)`).Error; err != nil {
		t.Fatalf("duplicate en insert error = %v, want nil (idx_en is ordinary, not unique)", err)
	}

	// Negative 1: name is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO type (name) VALUES (NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL name insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: name is VARCHAR(60) — a 61-character value must be rejected
	// by strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO type (name) VALUES ('` + strings.Repeat("a", 61) + `')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long name insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("type") {
		t.Fatal("type table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("type") {
		t.Fatal("type table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
