package actor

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
// ACTOR_TEST_MYSQL_DSN exactly like the established OPENAPP_TEST_MYSQL_DSN /
// ACCESS_ANOMALY_TEST_MYSQL_DSN pattern: unset → skip (the pure unit run has
// no external service); set but unreachable → fail (never silently pass). The
// DSN must point at an empty, disposable database; the test drops actor and
// schema_migrations first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("ACTOR_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ACTOR_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、索引与回滚断言")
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

// resetEmpty drops any prior actor / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS actor`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayIndexesAndRollback is the D03 actor schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the actor table, a second Up applies nothing
// and does not drift the schema fingerprint, the eight v11 KEYs are present
// (all ordinary, none unique), a full visible row and a recycled row insert
// cleanly while a NULL type_id (NOT NULL column) and an over-long letter
// (CHAR(1)) are both rejected, and RollbackLast drops the table so a subsequent
// Up replays it.
func TestEmptyDBReplayIndexesAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single actor migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("actor") {
		t.Fatal("actor table missing after first Up")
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

	// Index verification: the eight v11 KEYs are present and none of them is
	// UNIQUE (actor has no unique key on name/en/alias).
	idxs, err := db.Migrator().GetIndexes("actor")
	if err != nil {
		t.Fatalf("GetIndexes(actor): %v", err)
	}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue // PRIMARY is unique by definition; the v11 no-UK fact is about the secondary keys
		}
		if u, _ := ix.Unique(); u {
			t.Fatalf("actor secondary index %s is UNIQUE, want ordinary (v11 actor has no unique key on name/en/alias)", ix.Name())
		}
		ordinary[ix.Name()] = true
	}
	for _, want := range []string{
		"idx_list", "idx_level", "idx_name", "idx_en",
		"idx_letter", "idx_area_sex", "idx_hits", "idx_recycle",
	} {
		if !ordinary[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// insert is a full 40-column INSERT (content and recycled_at included as
	// placeholders) so each call binds exactly one value per column, keeping the
	// positive cases 1:1 with the v11 column list.
	insert := `INSERT INTO actor
  (type_id, type_id_1, name, en, alias, status, is_locked, letter, sex, color,
   pic, blurb, remarks, area, height, weight, birthday, birth_area, blood,
   starsign, school, works, level, hits, hits_day, hits_week, hits_month,
   score, score_all, score_num, up, down, tpl, jump_url, content, hits_at,
   made_at, created_at, updated_at, recycled_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	// Positive 1: a full visible row (content and recycled_at both NULL).
	if err := db.Exec(insert,
		// type_id, type_id_1, name, en, alias, status, is_locked, letter, sex, color
		1, 0, "张三", "zhangsan", "三哥", 1, 0, "z", "男", "ff0000",
		// pic, blurb, remarks, area, height, weight, birthday, birth_area, blood, starsign
		"https://img.test/zhangsan.jpg", "测试演员简介", "", "内地", "175cm", "60kg", "1990-01-01", "北京", "O", "摩羯",
		// school, works, level, hits, hits_day, hits_week, hits_month, score, score_all, score_num, up, down
		"北电", "代表作", 1, 100, 10, 20, 30, 8.5, 850, 100, 80, 20,
		// tpl, jump_url, content, hits_at, made_at, created_at, updated_at, recycled_at
		"", "", nil, "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", nil,
	).Error; err != nil {
		t.Fatalf("positive visible insert: %v", err)
	}

	// Positive 2: a recycled row (recycled_at non-NULL) inserts cleanly,
	// exercising the merged 20260912000001 soft-delete column + idx_recycle.
	if err := db.Exec(insert,
		// type_id, type_id_1, name, en, alias, status, is_locked, letter, sex, color
		2, 0, "李四", "lisi", "", 1, 0, "l", "", "",
		// pic, blurb, remarks, area, height, weight, birthday, birth_area, blood, starsign
		"https://img.test/lisi.jpg", "", "", "", "", "", "", "", "", "",
		// school, works, level, hits, hits_day, hits_week, hits_month, score, score_all, score_num, up, down
		"", "", 0, 0, 0, 0, 0, 0.0, 0, 0, 0, 0,
		// tpl, jump_url, content, hits_at, made_at, created_at, updated_at, recycled_at
		"", "", nil, "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 01:00:00",
	).Error; err != nil {
		t.Fatalf("positive recycled insert: %v", err)
	}

	// Negative 1: type_id is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO actor (type_id, name) VALUES (NULL, 'x')`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL type_id insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: letter is CHAR(1) — a two-character value must be rejected by
	// strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO actor (type_id, name, letter) VALUES (1, 'x', 'AB')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long letter insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("actor") {
		t.Fatal("actor table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("actor") {
		t.Fatal("actor table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
