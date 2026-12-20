package live_url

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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and unique-key assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/link's link_mysql_test.go).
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
	name := fmt.Sprintf("mgo_live_url_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayUniqueKeyAndRollback is the live_url schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates live_url, a second Up (and a fresh Service —
// the restart equivalent) applies nothing and does not drift the schema
// fingerprint, the final v11 shape (six columns, auto-increment BIGINT UNSIGNED
// PK, the UNIQUE KEY uk_live_sort (live_id, sort), no foreign key) holds
// against the live schema, the unsigned sort and NOT NULL / width contracts are
// enforced, the unique key rejects duplicate (live_id, sort), and RollbackLast
// drops the table then a subsequent Up replays it to the identical fingerprint.
func TestEmptyDBApplyReplayUniqueKeyAndRollback(t *testing.T) {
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
	if !db.Migrator().HasTable("live_url") {
		t.Fatal("live_url missing after first Up")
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

	// Column fidelity: the final v11 shape (six columns).
	cols, err := db.Migrator().ColumnTypes("live_url")
	if err != nil {
		t.Fatalf("ColumnTypes(live_url): %v", err)
	}
	for _, want := range []string{"id", "live_id", "sort", "quality", "protocol", "url"} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("live_url.%s column missing: %v", want, colNames(cols))
		}
	}
	// Exactly one auto-increment column (the PK id); no other proxy key.
	for _, c := range cols {
		autoinc, _ := c.AutoIncrement()
		if strings.EqualFold(c.Name(), "id") {
			if !autoinc {
				t.Fatalf("live_url.id must be AUTO_INCREMENT (v11 identity=>true)")
			}
		} else if autoinc {
			t.Fatalf("live_url.%s is auto-increment; only the PK id must be", c.Name())
		}
	}

	// Indexes: PK (id) is primary; uk_live_sort exists and is unique; there is
	// no other secondary index and no foreign key.
	idxs, err := db.Migrator().GetIndexes("live_url")
	if err != nil {
		t.Fatalf("GetIndexes(live_url): %v", err)
	}
	pkOK := false
	ukOK := false
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "PRIMARY":
			if primary && strings.EqualFold(ix.Columns()[0], "id") {
				pkOK = true
			}
		case "uk_live_sort":
			ukOK = true
			if !unique {
				t.Fatalf("uk_live_sort must be unique: %+v", ix)
			}
			if len(ix.Columns()) != 2 || !strings.EqualFold(ix.Columns()[0], "live_id") || !strings.EqualFold(ix.Columns()[1], "sort") {
				t.Fatalf("uk_live_sort columns = %v, want (live_id, sort)", ix.Columns())
			}
		default:
			// Only PRIMARY and uk_live_sort are allowed (no other secondary index).
			t.Fatalf("live_url has an unexpected index %s (v11 has only PK + uk_live_sort): %+v", ix.Name(), ix)
		}
	}
	if !pkOK {
		t.Fatalf("live_url primary key is not (id): %v", idxs)
	}
	if !ukOK {
		t.Fatalf("live_url.uk_live_sort not found among %v", idxs)
	}

	// Positive 1: a full row inserts and protocol/quality default contract is
	// observable (protocol defaults to 'hls' when omitted).
	if err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, url) VALUES (1, 1, '高清', 'https://synthetic.test/live/1.m3u8')`).Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}
	var proto string
	if err := db.Raw(`SELECT protocol FROM live_url WHERE live_id = 1 AND sort = 1`).Scan(&proto).Error; err != nil {
		t.Fatalf("read back protocol: %v", err)
	}
	if proto != "hls" {
		t.Fatalf("protocol default = %q, want \"hls\" (v11 default)", proto)
	}

	// Positive 2: distinct sorts under the same live_id insert fine (保号 keeps
	// gaps uncompressed — the v11 (1,3,7) gap semantics).
	for _, s := range []string{
		`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, 3, '标清', 'flv', 'https://synthetic.test/live/1-3.flv')`,
		`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, 7, '流畅', 'hls', 'https://synthetic.test/live/1-7.m3u8')`,
	} {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("distinct sort insert %q: %v", s, err)
		}
	}

	// Positive 3: sort is UNSIGNED SMALLINT (v11 signed=>false) — 40000 fits an
	// unsigned SMALLINT but overflows a signed one, locking the v11 signedness.
	if err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (2, 40000, '', 'hls', '')`).Error; err != nil {
		t.Fatalf("sort=40000 insert error = %v, want success (unsigned SMALLINT)", err)
	}

	// Negative 1: duplicate (live_id, sort) is rejected as MySQL 1062 (surfaced
	// as gorm.ErrDuplicatedKey under TranslateError).
	dupErr := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, 3, '超清', 'hls', 'https://synthetic.test/live/1-3-other.m3u8')`).Error
	if dupErr == nil {
		t.Fatal("duplicate (live_id, sort) insert succeeded, want MySQL 1062 (uk_live_sort not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative 2: live_id is NOT NULL — an explicit NULL must be rejected
	// (MySQL 1048 cannot be null).
	if err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (NULL, 1, '', 'hls', '')`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL live_id insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 3: sort is UNSIGNED — a negative value must be rejected (MySQL
	// 1264 out of range, a signed SMALLINT would accept -1).
	if err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, -1, '', 'hls', '')`).Error; err == nil || !strings.Contains(err.Error(), "Out of range") {
		t.Fatalf("sort=-1 insert error = %v, want MySQL 1264 out of range (unsigned SMALLINT)", err)
	}

	// Negative 4: protocol is VARCHAR(10) — an 11-char value must be rejected
	// by strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO live_url (live_id, sort, protocol) VALUES (1, 9, '` + strings.Repeat("p", 11) + `')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long protocol insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("live_url") {
		t.Fatal("live_url still exists after RollbackLast")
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
// a crash mid-apply that left the `live_url` table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(liveURLUp[0]).Error; err != nil {
		t.Fatalf("partial create live_url: %v", err)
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
