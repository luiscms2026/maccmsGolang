package manga_chapter

import (
	"context"
	"errors"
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
// deliberately reused (not a dedicated MANGA_CHAPTER_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/annex).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, column/default/index and unique-key assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/annex's annex_mysql_test.go).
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
	name := fmt.Sprintf("mgo_manga_chapter_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior manga_chapter / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS manga_chapter`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D03 schema acceptance for the manga_chapter
// table: on an isolated empty MySQL 8.4 database, applying Migrations() through
// the versionledger service creates the table with the v11 shape (the 8 columns,
// id BIGINT AUTO_INCREMENT PK, the v11 defaults, UNIQUE KEY uk_manga_sid_nid, no
// soft-delete column, no foreign key), a second Up applies nothing and does not
// drift the schema fingerprint, the unique index is present and enforced (the
// (manga_id, sid, nid) triple), a full row and a pages-NULL row insert cleanly,
// a duplicate triple is MySQL 1062, a NULL manga_id is MySQL 1048, and an
// out-of-range sid is rejected in strict mode.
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
	if !db.Migrator().HasTable("manga_chapter") {
		t.Fatal("manga_chapter table missing after first Up")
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

	// Column-shape verification: every owned column exists, no soft-delete
	// column, no updated_at, and id is the BIGINT auto-increment primary key.
	cols, err := db.Migrator().ColumnTypes("manga_chapter")
	if err != nil {
		t.Fatalf("ColumnTypes(manga_chapter): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("manga_chapter missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("manga_chapter must have no deleted_at (章节硬删除)")
	}
	if present["recycled_at"] {
		t.Errorf("manga_chapter must have no recycled_at (章节不进回收站)")
	}
	if present["updated_at"] {
		t.Errorf("manga_chapter must have no updated_at (v11 仅 created_at)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); !inc {
				t.Errorf("id must be AUTO_INCREMENT (v11 identity)")
			}
			if dt := c.DatabaseTypeName(); !strings.EqualFold(dt, "BIGINT") {
				t.Errorf("id database type = %q, want BIGINT (v11 biginteger identity)", dt)
			}
		}
	}

	// Index verification: uk_manga_sid_nid is the unique key and the only
	// secondary index (v11 declares exactly one UNIQUE KEY).
	idxs, err := db.Migrator().GetIndexes("manga_chapter")
	if err != nil {
		t.Fatalf("GetIndexes(manga_chapter): %v", err)
	}
	foundUK := false
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue
		}
		if ix.Name() == "uk_manga_sid_nid" {
			if unique, _ := ix.Unique(); !unique {
				t.Fatalf("uk_manga_sid_nid must be a unique index (同一漫画同一线路章节序号唯一): %+v", ix)
			}
			foundUK = true
			continue
		}
		t.Fatalf("unexpected secondary index %s (v11 manga_chapter has only uk_manga_sid_nid): %v", ix.Name(), idxs)
	}
	if !foundUK {
		t.Fatalf("uk_manga_sid_nid unique index not found among %v", idxs)
	}

	// Positive 1: a full chapter row with a JSON pages array inserts cleanly.
	if err := db.Exec(
		`INSERT INTO manga_chapter (manga_id, sid, nid, name, url, pages, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		1, 0, 1, "第 1 话", "https://img.test/m/1/1", `["https://img.test/m/1/1/01.jpg","https://img.test/m/1/1/02.jpg"]`, "2026-12-20 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive full insert: %v", err)
	}

	// Positive 2: a chapter with pages NULL (v11 default) inserts cleanly; the
	// defaults land (sid/nid omitted → 0, name/url omitted → '').
	if err := db.Exec(
		`INSERT INTO manga_chapter (manga_id) VALUES (1)`).Error; err != nil {
		t.Fatalf("positive minimal insert: %v", err)
	}
	var got struct {
		ID        int64
		MangaID   uint32
		SID       uint8
		NID       uint16
		Name      string
		URL       string
		Pages     *string
		CreatedAt *string
	}
	if err := db.Raw(
		`SELECT id, manga_id, sid, nid, name, url, pages, created_at FROM manga_chapter WHERE manga_id = 1 AND sid = 0 AND nid = 0`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal row: %v", err)
	}
	if got.ID == 0 || got.MangaID != 1 || got.SID != 0 || got.NID != 0 ||
		got.Name != "" || got.URL != "" || got.Pages != nil || got.CreatedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want id>0 manga_id=1 sid=0 nid=0 name='' url='' pages=nil created_at=nil)", got)
	}

	// Negative 1: duplicate (manga_id, sid, nid) triple is MySQL 1062 (the
	// UNIQUE KEY uk_manga_sid_nid is enforced).
	dupErr := db.Exec(
		`INSERT INTO manga_chapter (manga_id, sid, nid, name) VALUES (1, 0, 1, '重复章节')`).Error
	if dupErr == nil {
		t.Fatal("duplicate (manga_id,sid,nid) insert succeeded, want MySQL 1062 (unique key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate triple insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative 2: manga_id is NOT NULL without a default — an explicit NULL must
	// be rejected (MySQL 1048).
	nullErr := db.Exec(
		`INSERT INTO manga_chapter (manga_id, name) VALUES (NULL, 'x')`).Error
	if nullErr == nil || !strings.Contains(nullErr.Error(), "cannot be null") {
		t.Fatalf("NULL manga_id insert error = %v, want MySQL 1048 cannot be null", nullErr)
	}

	// Negative 3: sid is TINYINT UNSIGNED (0-255) — an out-of-range value must be
	// rejected in strict mode (MySQL 1264 out of range).
	rangeErr := db.Exec(
		`INSERT INTO manga_chapter (manga_id, sid, nid) VALUES (1, 256, 1)`).Error
	if rangeErr == nil || !strings.Contains(rangeErr.Error(), "Out of range") {
		t.Fatalf("out-of-range sid insert error = %v, want MySQL 1264 out of range", rangeErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("manga_chapter") {
		t.Fatal("manga_chapter table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("manga_chapter") {
		t.Fatal("manga_chapter table not recreated after rollback + Up")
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
// a crash mid-apply that left manga_chapter created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(mangaChapterUp[0]).Error; err != nil {
		t.Fatalf("partial create manga_chapter: %v", err)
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
