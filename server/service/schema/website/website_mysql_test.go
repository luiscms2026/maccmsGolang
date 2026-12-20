package website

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
// WEBSITE_TEST_MYSQL_DSN exactly like the established ACTOR_TEST_MYSQL_DSN /
// TOPIC_TEST_MYSQL_DSN pattern: unset → skip (the pure unit run has no
// external service); set but unreachable → fail (never silently pass). The DSN
// must point at an empty, disposable database; the test drops website and
// schema_migrations first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WEBSITE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("WEBSITE_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、索引与回滚断言")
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

// resetEmpty drops any prior website / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS website`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayIndexesAndRollback is the D03 website schema acceptance: on
// an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the website table, a second Up applies nothing
// and does not drift the schema fingerprint, the seven v11 KEYs are present
// (all ordinary, none unique), a full visible row and a recycled row insert
// cleanly (including the JSON pic_screenshot column and the MEDIUMTEXT content
// column) while a NULL name (NOT NULL column) and an over-long letter (CHAR(1))
// are both rejected, and RollbackLast drops the table so a subsequent Up
// replays it.
func TestEmptyDBReplayIndexesAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single website migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("website") {
		t.Fatal("website table missing after first Up")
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

	// Index verification: the seven v11 KEYs are present and none of them is
	// UNIQUE (website has no unique key on name/en).
	idxs, err := db.Migrator().GetIndexes("website")
	if err != nil {
		t.Fatalf("GetIndexes(website): %v", err)
	}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue // PRIMARY is unique by definition; the v11 no-UK fact is about the secondary keys
		}
		if u, _ := ix.Unique(); u {
			t.Fatalf("website secondary index %s is UNIQUE, want ordinary (v11 website has no unique key on name/en)", ix.Name())
		}
		ordinary[ix.Name()] = true
	}
	for _, want := range []string{
		"idx_list", "idx_level", "idx_hits", "idx_referer",
		"idx_name", "idx_letter", "idx_recycle",
	} {
		if !ordinary[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// insert is a full 40-column INSERT (pic_screenshot, content and
	// recycled_at included as placeholders) so each call binds exactly one
	// value per column, keeping the positive cases 1:1 with the v11 column
	// list (id is auto-increment and omitted).
	insert := `INSERT INTO website
  (type_id, type_id_1, name, sub, en, status, letter, color, is_locked, sort,
   jump_url, pic, pic_screenshot, logo, area, lang, level, hits, hits_day,
   hits_week, hits_month, referer, referer_day, referer_week, referer_month,
   score, score_all, score_num, up, down, remarks, tpl, blurb, content,
   hits_at, made_at, referer_at, created_at, updated_at, recycled_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	// Positive 1: a full visible row (pic_screenshot, content and recycled_at
	// all NULL).
	if err := db.Exec(insert,
		// type_id, type_id_1, name, sub, en, status, letter, color, is_locked, sort
		1, 0, "好看网", "高清影视导航", "haokan", 1, "h", "ff0000", 0, 0,
		// jump_url, pic, pic_screenshot, logo, area, lang, level
		"", "https://img.test/haokan.jpg", nil, "https://img.test/haokan_logo.png", "内地", "zh-Hans", 1,
		// hits, hits_day, hits_week, hits_month, referer, referer_day, referer_week, referer_month
		100, 10, 20, 30, 200, 20, 40, 60,
		// score, score_all, score_num, up, down, remarks, tpl, blurb
		8.5, 850, 100, 80, 20, "", "", "测试网址导航简介",
		// content, hits_at, made_at, referer_at, created_at, updated_at, recycled_at
		nil, "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", nil,
	).Error; err != nil {
		t.Fatalf("positive visible insert: %v", err)
	}

	// Positive 2: a recycled row (recycled_at non-NULL) with a valid JSON
	// pic_screenshot and MEDIUMTEXT content, exercising the merged
	// 20260912000002 soft-delete column + idx_recycle and the JSON column.
	if err := db.Exec(insert,
		// type_id, type_id_1, name, sub, en, status, letter, color, is_locked, sort
		2, 0, "回收站", "", "recycled", 0, "r", "", 0, 0,
		// jump_url, pic, pic_screenshot, logo, area, lang, level
		"", "https://img.test/recycled.jpg", `["https://img.test/s1.png","https://img.test/s2.png"]`, "", "", "", 0,
		// hits, hits_day, hits_week, hits_month, referer, referer_day, referer_week, referer_month
		0, 0, 0, 0, 0, 0, 0, 0,
		// score, score_all, score_num, up, down, remarks, tpl, blurb
		0.0, 0, 0, 0, 0, "", "", "",
		// content, hits_at, made_at, referer_at, created_at, updated_at, recycled_at
		"<p>站点介绍</p>", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 01:00:00",
	).Error; err != nil {
		t.Fatalf("positive recycled insert: %v", err)
	}

	// Negative 1: name is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO website (type_id, name) VALUES (1, NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL name insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: letter is CHAR(1) — a two-character value must be rejected by
	// strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO website (type_id, name, letter) VALUES (1, 'x', 'AB')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long letter insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("website") {
		t.Fatal("website table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("website") {
		t.Fatal("website table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
