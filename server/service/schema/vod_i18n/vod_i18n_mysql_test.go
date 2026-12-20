package vod_i18n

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and composite-PK assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/vod's vod_mysql_test.go).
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
	name := fmt.Sprintf("mgo_vod_i18n_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayCompositeKeyAndRollback is the vod_i18n schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates vod_i18n, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the final v11 shape (composite PRIMARY KEY
// (vod_id, lang), no surrogate auto-increment id, secondary non-unique index
// idx_lang_name (lang, name(64)), nullable MEDIUMTEXT content, nullable
// updated_at, the six merged 20261010110001 ALTER columns as NOT NULL
// empty-string-default VARCHAR(255), no created_at, no foreign key) holds
// against the live schema, the composite key is enforced (duplicate
// (vod_id, lang) → MySQL 1062), and RollbackLast drops the table then a
// subsequent Up replays it to the identical fingerprint.
func TestEmptyDBApplyReplayCompositeKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("vod_i18n") {
		t.Fatal("vod_i18n missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: 0 increment, no drift.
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
	fp3, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after restart: %v", err)
	}
	if fp1 != fp3 {
		t.Fatalf("restart drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}

	// Column fidelity: the final v11 shape (16 columns — 10 base + 6 merged
	// ALTER columns — updated_at present, no created_at, no soft-delete
	// column).
	cols, err := db.Migrator().ColumnTypes("vod_i18n")
	if err != nil {
		t.Fatalf("ColumnTypes(vod_i18n): %v", err)
	}
	for _, want := range ownedColumns {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("vod_i18n.%s column missing (base/ALTER not merged): %v", want, colNames(cols))
		}
	}
	for _, bad := range []string{"id", "deleted_at", "recycled_at", "created_at"} {
		if _, ok := findColumn(cols, bad); ok {
			t.Fatalf("vod_i18n.%s must not exist (composite PK, 拆表物理删除, v11 未声明): %v", bad, colNames(cols))
		}
	}
	// content and updated_at are the two nullable columns (v11 text/datetime
	// null default null); the rest — including the six merged ALTER columns —
	// are NOT NULL.
	for _, c := range cols {
		name := c.Name()
		switch name {
		case "content", "updated_at":
			nullable, _ := c.Nullable()
			if !nullable {
				t.Fatalf("vod_i18n.%s must be nullable (v11 null default null): %+v", name, c)
			}
		default:
			n, _ := c.Nullable()
			if n {
				t.Fatalf("vod_i18n.%s must be NOT NULL: %+v", name, c)
			}
		}
	}
	// No surrogate auto-increment id: the PK is composite (vod_id, lang).
	for _, c := range cols {
		autoinc, _ := c.AutoIncrement()
		if autoinc {
			t.Fatalf("vod_i18n.%s is auto-increment; the table must have none (PK is (vod_id, lang))", c.Name())
		}
	}

	// Indexes: PK (vod_id, lang) is primary; idx_lang_name (lang, name) is the
	// sole non-unique secondary index (v11 addIndex name(64)).
	idxs, err := db.Migrator().GetIndexes("vod_i18n")
	if err != nil {
		t.Fatalf("GetIndexes(vod_i18n): %v", err)
	}
	pkOK := false
	idxOK := false
	seen := map[string]bool{}
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		unique, _ := ix.Unique()
		seen[ix.Name()] = true
		switch ix.Name() {
		case "PRIMARY":
			if primary && len(ix.Columns()) == 2 &&
				strings.EqualFold(ix.Columns()[0], "vod_id") &&
				strings.EqualFold(ix.Columns()[1], "lang") {
				pkOK = true
			}
		case "idx_lang_name":
			if unique {
				t.Fatalf("idx_lang_name must be non-unique: %+v", ix)
			}
			if len(ix.Columns()) == 2 &&
				strings.EqualFold(ix.Columns()[0], "lang") &&
				strings.EqualFold(ix.Columns()[1], "name") {
				idxOK = true
			}
		default:
			if unique {
				t.Fatalf("vod_i18n has an unexpected unique index %s (v11 has only the composite PK): %+v", ix.Name(), ix)
			}
		}
	}
	if !pkOK {
		t.Fatalf("vod_i18n primary key is not (vod_id, lang): %v", idxs)
	}
	if !idxOK {
		t.Fatalf("vod_i18n.idx_lang_name (lang, name) not found among %v", idxs)
	}

	// Default-value insert shape: a minimal insert (vod_id, lang) must land the
	// v11 defaults — name/sub/blurb/remarks '', content NULL, status 0,
	// source 'manual', updated_at NULL, and the six merged ALTER columns ''.
	if err := db.Exec(`INSERT INTO vod_i18n (vod_id, lang) VALUES (1, 'en')`).Error; err != nil {
		t.Fatalf("insert minimal vod_i18n row: %v", err)
	}
	var got struct {
		VodID     uint32
		Lang      string
		Name      string
		Sub       string
		Blurb     string
		Remarks   string
		Content   *string
		Status    uint8
		Source    string
		UpdatedAt *time.Time
		Tag       string
		Class     string
		Area      string
		Language  string
		Version   string
		State     string
	}
	if err := db.Raw(
		`SELECT vod_id, lang, name, sub, blurb, remarks, content, status, source, updated_at, tag, class, area, language, version, state FROM vod_i18n WHERE vod_id = 1 AND lang = 'en'`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal vod_i18n row: %v", err)
	}
	if got.VodID != 1 || got.Lang != "en" || got.Name != "" || got.Sub != "" || got.Blurb != "" || got.Remarks != "" || got.Content != nil || got.Status != 0 || got.Source != "manual" || got.UpdatedAt != nil {
		t.Fatalf("minimal row base defaults mismatch: %+v (want vod_id=1 lang='en' name/sub/blurb/remarks='' content=NULL status=0 source='manual' updated_at=NULL)", got)
	}
	if got.Tag != "" || got.Class != "" || got.Area != "" || got.Language != "" || got.Version != "" || got.State != "" {
		t.Fatalf("minimal row ALTER defaults mismatch: tag=%q class=%q area=%q language=%q version=%q state=%q (all want '')", got.Tag, got.Class, got.Area, got.Language, got.Version, got.State)
	}

	// Positive: distinct (vod_id, lang) rows insert fine, including a
	// MEDIUMTEXT content, a manual-status override, and the six merged ALTER
	// columns.
	seedRows := []string{
		`INSERT INTO vod_i18n (vod_id, lang, name, content, status, source) VALUES (1, 'zh-Hant', '片名', '詳情', 1, 'manual')`,
		`INSERT INTO vod_i18n (vod_id, lang, name) VALUES (2, 'en', 'Title')`,
		`INSERT INTO vod_i18n (vod_id, lang, name, source, tag, class, area, language, version, state) VALUES (2, 'ja', 'タイトル', 'mt', 'アニメ,映画', '劇場版', '日本', '日本語', 'BD', '正片')`,
	}
	for _, s := range seedRows {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed insert %q: %v", s, err)
		}
	}
	// The merged ALTER columns hold the seeded values verbatim (no truncation
	// to the narrower main-table widths).
	var ja struct {
		Tag      string
		Class    string
		Area     string
		Language string
		Version  string
		State    string
	}
	if err := db.Raw(
		`SELECT tag, class, area, language, version, state FROM vod_i18n WHERE vod_id = 2 AND lang = 'ja'`).Scan(&ja).Error; err != nil {
		t.Fatalf("read seeded ALTER columns: %v", err)
	}
	if ja.Tag != "アニメ,映画" || ja.Class != "劇場版" || ja.Area != "日本" || ja.Language != "日本語" || ja.Version != "BD" || ja.State != "正片" {
		t.Fatalf("seeded ALTER columns mismatch: %+v", ja)
	}

	// Negative: duplicate (vod_id, lang) is rejected as MySQL 1062 (surfaced
	// as gorm.ErrDuplicatedKey under TranslateError).
	dupErr := db.Exec(`INSERT INTO vod_i18n (vod_id, lang) VALUES (1, 'en')`).Error
	if dupErr == nil {
		t.Fatal("duplicate (vod_id, lang) insert succeeded, want MySQL 1062 (composite PK not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative: NULL vod_id / lang are rejected (NOT NULL primary-key columns).
	for _, s := range []string{
		`INSERT INTO vod_i18n (vod_id, lang) VALUES (NULL, 'en')`,
		`INSERT INTO vod_i18n (vod_id, lang) VALUES (9, NULL)`,
	} {
		if err := db.Exec(s).Error; err == nil {
			t.Fatalf("NULL PK-column insert %q succeeded, want MySQL 1048", s)
		}
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("vod_i18n") {
		t.Fatal("vod_i18n still exists after RollbackLast")
	}
	n4, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("replay Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("replay Up applied = %d, want 1", n4)
	}
	fp4, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback replay: %v", err)
	}
	if fp1 != fp4 {
		t.Fatalf("rollback+replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp4)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left the `vod_i18n` table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(vodI18nTableUp[0]).Error; err != nil {
		t.Fatalf("partial create vod_i18n: %v", err)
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

func colNames(cols []gorm.ColumnType) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name())
	}
	return out
}

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
