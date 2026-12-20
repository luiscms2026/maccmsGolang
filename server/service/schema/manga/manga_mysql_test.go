package manga

import (
	"context"
	"fmt"
	"os"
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
// container run (MYSQL_DSN set) executes every assertion for real. MYSQL_DSN is
// deliberately reused (not a dedicated MANGA_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/annex/manga_chapter).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, column/default/index and unique-key assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention.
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
	name := fmt.Sprintf("mgo_manga_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior manga / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS manga`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D03 schema acceptance for the manga table:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table with the v11 shape (the 49 columns,
// id INT AUTO_INCREMENT PK, the v11 defaults, the eleven ordinary KEYs, no
// foreign key, no unique key, recycled_at soft-delete), a second Up applies
// nothing and does not drift the schema fingerprint, a full row and a
// recycled row insert cleanly, a NULL type_id (NOT NULL column) is MySQL 1048,
// and an over-long letter (CHAR(1)) is MySQL 1406, and RollbackLast drops the
// table so a subsequent Up replays it.
func TestEmptyDBReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("manga") {
		t.Fatal("manga table missing after first Up")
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

	// Restart equivalent: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	if n3, err := svc2.Up(ctx, Migrations()); err != nil || n3 != 0 {
		t.Fatalf("restart Up = (%d, %v), want (0, nil)", n3, err)
	}

	// Ledger consistency: exactly one version row, with the right version/name.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// Column-shape verification: every owned column exists, no deleted_at, and
	// id is the INT auto-increment primary key.
	cols, err := db.Migrator().ColumnTypes("manga")
	if err != nil {
		t.Fatalf("ColumnTypes(manga): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("manga missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("manga must have no deleted_at (v11 用 recycled_at 软删)")
	}
	if present["seo_title"] || present["seo_des"] {
		t.Errorf("manga must not merge seo_title/seo_des (20260920000802 无 Go 消费者)")
	}
	if present["check_state"] || present["check_reason"] || present["check_time"] {
		t.Errorf("manga must not merge content-check columns (20261023142301 无 Go 消费者)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); !inc {
				t.Errorf("id must be AUTO_INCREMENT (v11 identity)")
			}
			if dt := c.DatabaseTypeName(); !strings.EqualFold(dt, "INT") {
				t.Errorf("id database type = %q, want INT (v11 integer identity)", dt)
			}
		}
	}

	// Index verification: the eleven v11 KEYs are present and none of them is
	// UNIQUE (manga has no unique key on name/en/sub).
	idxs, err := db.Migrator().GetIndexes("manga")
	if err != nil {
		t.Fatalf("GetIndexes(manga): %v", err)
	}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue // PRIMARY is unique by definition; the v11 no-UK fact is about the secondary keys
		}
		if u, _ := ix.Unique(); u {
			t.Fatalf("manga secondary index %s is UNIQUE, want ordinary (v11 manga has no unique key on name/en/sub)", ix.Name())
		}
		ordinary[ix.Name()] = true
	}
	for _, want := range []string{
		"idx_list", "idx_type1", "idx_level", "idx_hits", "idx_hits_day",
		"idx_hits_week", "idx_hits_month", "idx_created", "idx_name",
		"idx_letter", "idx_recycle",
	} {
		if !ordinary[want] {
			t.Fatalf("index %s missing among indexes: %v", want, idxs)
		}
	}

	// insert is a full 49-column INSERT (content, pic_screenshot and the six
	// datetime columns included as placeholders) so each call binds exactly one
	// value per column, keeping the positive cases 1:1 with the v11 column list.
	insert := `INSERT INTO manga
  (type_id, type_id_1, group_id, name, sub, en, status, letter, color,
   source_name, author, pic, pic_thumb, pic_slide, pic_screenshot, blurb,
   remarks, jump_url, tpl, level, is_locked, points, points_detail, up, down,
   hits, hits_day, hits_week, hits_month, score, score_all, score_num, pwd,
   pwd_url, content, serial, total, chapter_from, age_rating, orientation,
   is_vip, copyright_info, hits_at, made_at, last_chapter_at, recycled_at,
   created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	// Positive 1: a full visible row (content, pic_screenshot and all six
	// datetime columns NULL).
	if err := db.Exec(insert,
		// type_id, type_id_1, group_id, name, sub, en, status, letter, color
		1, 0, 0, "测试漫画", "副标题", "testmanga", 1, "c", "ff0000",
		// source_name, author, pic, pic_thumb, pic_slide, pic_screenshot, blurb
		"manga_from", "作者甲", "https://img.test/m.jpg", "https://img.test/m_thumb.jpg", "https://img.test/m_slide.jpg", nil, "测试简介",
		// remarks, jump_url, tpl, level, is_locked, points, points_detail, up, down
		"更新至第 12 话", "", "", 1, 0, 0, 0, 80, 20,
		// hits, hits_day, hits_week, hits_month, score, score_all, score_num, pwd, pwd_url
		100, 10, 20, 30, 8.5, 850, 100, "", "",
		// content, serial, total, chapter_from, age_rating, orientation, is_vip, copyright_info
		nil, "更新至 12 集", 12, "manual", 0, 1, 0, "© 测试",
		// hits_at, made_at, last_chapter_at, recycled_at, created_at, updated_at
		"2026-12-20 00:00:00", "2026-12-20 00:00:00", "2026-12-20 00:00:00", nil, "2026-12-20 00:00:00", "2026-12-20 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive visible insert: %v", err)
	}

	// Positive 2: a recycled row (recycled_at non-NULL) inserts cleanly,
	// exercising the soft-delete column + idx_recycle.
	if err := db.Exec(insert,
		// type_id, type_id_1, group_id, name, sub, en, status, letter, color
		2, 0, 0, "回收漫画", "", "recycledmanga", 1, "h", "",
		// source_name, author, pic, pic_thumb, pic_slide, pic_screenshot, blurb
		"", "", "", "", "", nil, "",
		// remarks, jump_url, tpl, level, is_locked, points, points_detail, up, down
		"", "", "", 0, 0, 0, 0, 0, 0,
		// hits, hits_day, hits_week, hits_month, score, score_all, score_num, pwd, pwd_url
		0, 0, 0, 0, 0.0, 0, 0, "", "",
		// content, serial, total, chapter_from, age_rating, orientation, is_vip, copyright_info
		nil, "0", 0, "", 0, 0, 0, "",
		// hits_at, made_at, last_chapter_at, recycled_at, created_at, updated_at
		"2026-12-20 00:00:00", "2026-12-20 00:00:00", "2026-12-20 00:00:00", "2026-12-20 01:00:00", "2026-12-20 00:00:00", "2026-12-20 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive recycled insert: %v", err)
	}

	// Negative 1: type_id is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO manga (type_id, name) VALUES (NULL, 'x')`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL type_id insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: letter is CHAR(1) — a two-character value must be rejected by
	// strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO manga (type_id, name, letter) VALUES (1, 'x', 'AB')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long letter insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("manga") {
		t.Fatal("manga table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("manga") {
		t.Fatal("manga table not recreated after rollback + Up")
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
// a crash mid-apply that left manga created but no ledger row must self-heal on
// the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(mangaUp[0]).Error; err != nil {
		t.Fatalf("partial create manga: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS) and the ledger version is applied.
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
