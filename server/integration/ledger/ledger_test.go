package ledger

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// testMigrations is a synthetic, reentrant MySQL DDL list (three versions, each
// with Down for isolated rollback). Every Up statement uses IF NOT EXISTS
// because MySQL DDL is not transactional — exactly the reentrancy contract the
// versionledger requires (see service/schema/versionledger/ledger.go).
var testMigrations = []versionledger.Migration{
	{
		Version: 1,
		Name:    "biz_core",
		Up:      []string{"CREATE TABLE IF NOT EXISTS biz_core (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY, name VARCHAR(64) NOT NULL) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"},
		Down:    []string{"DROP TABLE IF EXISTS biz_core"},
	},
	{
		Version: 2,
		Name:    "biz_extra",
		Up:      []string{"CREATE TABLE IF NOT EXISTS biz_extra (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY, core_id BIGINT NOT NULL, note VARCHAR(128) NOT NULL, KEY idx_extra_core (core_id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"},
		Down:    []string{"DROP TABLE IF EXISTS biz_extra"},
	},
	{
		Version: 3,
		Name:    "biz_meta",
		Up:      []string{"CREATE TABLE IF NOT EXISTS biz_meta (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY, k VARCHAR(64) NOT NULL, v VARCHAR(255) NOT NULL, UNIQUE KEY uk_meta_k (k)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"},
		Down:    []string{"DROP TABLE IF EXISTS biz_meta"},
	},
}

// mysqlFixture holds one dedicated synthetic MySQL database plus the DSN needed
// to open further connections to it (the second node).
type mysqlFixture struct {
	db   *gorm.DB
	name string
	dsn  string
}

// skipMsg is the reason recorded when the isolated synthetic MySQL instance is
// not configured; the gate keeps the unit run green without a MySQL while the
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for dual-node ledger assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a fixture. The test is skipped when MYSQL_DSN is unset (so the unit
// run stays green without a MySQL) but fails — not skips — when it is set and
// unreachable, per the anti-empty-run convention.
func openMySQL(t *testing.T) *mysqlFixture {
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

	// Server-level connection to create the dedicated database.
	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("mgo_ledger_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	// Dedicated-database connection.
	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"

	db, err := gorm.Open(gormmysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
	}
	f := &mysqlFixture{db: db, name: name, dsn: cfg.FormatDSN()}
	t.Cleanup(func() {
		// Drop first (the dedicated DB may still be selected by other
		// connections), then close this handle.
		if err := db.Exec("DROP DATABASE IF EXISTS `" + name + "`").Error; err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	return f
}

// open returns a second, independent *gorm.DB connection to the same database
// (the second application node).
func (f *mysqlFixture) open(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gormmysql.Open(f.dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open second mysql connection: %v", err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	return db
}

func mustAppliedVersions(t *testing.T, n *Node) []int {
	t.Helper()
	v, err := n.AppliedVersions(context.Background())
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	return v
}

func hasTable(t *testing.T, db *gorm.DB, name string) bool {
	t.Helper()
	return db.Migrator().HasTable(name)
}

// TestLedgerDualNodeSerialMigration verifies the F00 M0 acceptance over real
// MySQL: node A applies all three versions; node B (a second connection to the
// same database, modelling an application restart / second replica) applies
// nothing further and observes the identical schema fingerprint; both nodes
// read the same ledger and the same business rows.
func TestLedgerDualNodeSerialMigration(t *testing.T) {
	fx := openMySQL(t)
	nodeA := NewNode(fx.db)
	nodeB := NewNode(fx.open(t))

	appliedA, fpA, err := nodeA.Migrate(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("node A Migrate: %v", err)
	}
	if appliedA != 3 {
		t.Fatalf("node A applied = %d, want 3", appliedA)
	}

	appliedB, fpB, err := nodeB.Migrate(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("node B Migrate: %v", err)
	}
	if appliedB != 0 {
		t.Fatalf("node B applied = %d, want 0 (already migrated, reentrant no-op)", appliedB)
	}
	if fpB != fpA {
		t.Fatalf("node B fingerprint differs from node A after serial migration:\nA=%s\nB=%s", fpA, fpB)
	}

	want := []int{1, 2, 3}
	if got := mustAppliedVersions(t, nodeA); !reflect.DeepEqual(got, want) {
		t.Fatalf("node A applied versions = %v, want %v", got, want)
	}
	if got := mustAppliedVersions(t, nodeB); !reflect.DeepEqual(got, want) {
		t.Fatalf("node B applied versions = %v, want %v", got, want)
	}

	// Both nodes share the same business tables: a row written by A is visible
	// to B (dual-node single source of truth).
	if err := fx.db.Exec(`INSERT INTO biz_core (name) VALUES ('dual-node')`).Error; err != nil {
		t.Fatalf("insert via node A: %v", err)
	}
	var n int64
	if err := nodeB.DB().Raw(`SELECT COUNT(*) FROM biz_core WHERE name = 'dual-node'`).Scan(&n).Error; err != nil {
		t.Fatalf("read via node B: %v", err)
	}
	if n != 1 {
		t.Fatalf("node B row count = %d, want 1", n)
	}
}

// TestLedgerRestartDoesNotChangeBusinessTables verifies the M0 "application
// restart does not alter business tables" acceptance: after migration and a
// seed row, a fresh connection (restart) applies nothing and leaves both the
// seed row and the fingerprint intact.
func TestLedgerRestartDoesNotChangeBusinessTables(t *testing.T) {
	fx := openMySQL(t)
	nodeA := NewNode(fx.db)

	_, fpA, err := nodeA.Migrate(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := fx.db.Exec(`INSERT INTO biz_core (name) VALUES ('seed')`).Error; err != nil {
		t.Fatalf("seed insert: %v", err)
	}

	// Simulate restart: a brand-new connection + Service over the same DB.
	restarted := NewNode(fx.open(t))
	applied, fpRestart, err := restarted.Migrate(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("restart Migrate: %v", err)
	}
	if applied != 0 {
		t.Fatalf("restart applied = %d, want 0", applied)
	}
	if fpRestart != fpA {
		t.Fatalf("restart fingerprint differs:\nbefore=%s\nafter=%s", fpA, fpRestart)
	}
	var n int64
	if err := restarted.DB().Raw(`SELECT COUNT(*) FROM biz_core WHERE name = 'seed'`).Scan(&n).Error; err != nil {
		t.Fatalf("restart read: %v", err)
	}
	if n != 1 {
		t.Fatalf("restart seed row count = %d, want 1 (business table must be untouched)", n)
	}
}

// TestLedgerRollbackThenReplayConsistent verifies the M0 "isolated rollback then
// replay yields the identical schema" acceptance over MySQL: roll back both
// versions, then re-apply, and the fingerprint returns to the original.
func TestLedgerRollbackThenReplayConsistent(t *testing.T) {
	fx := openMySQL(t)
	node := NewNode(fx.db)

	_, fpOriginal, err := node.Migrate(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	// Roll back v3, v2, v1 in turn; each rollback removes the head version's
	// table and its ledger record.
	for wantHead := 3; wantHead >= 1; wantHead-- {
		m, err := node.RollbackLast(context.Background(), testMigrations)
		if err != nil {
			t.Fatalf("RollbackLast (head %d): %v", wantHead, err)
		}
		if m.Version != wantHead {
			t.Fatalf("rolled back version = %d, want %d", m.Version, wantHead)
		}
	}

	// The ledger is empty now; rollback must be refused with the
	// migration_not_applied sentinel (R07 T55 P1 fix).
	_, err = node.RollbackLast(context.Background(), testMigrations)
	if versionledger.Code(err) != "migration_not_applied" {
		t.Fatalf("rollback on empty ledger = %v, want migration_not_applied", err)
	}

	// Replay after full rollback restores the identical schema.
	applied, fpReplay, err := node.Migrate(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("replay Migrate: %v", err)
	}
	if applied != 3 {
		t.Fatalf("replay applied = %d, want 3", applied)
	}
	if fpReplay != fpOriginal {
		t.Fatalf("replay fingerprint differs from original:\noriginal=%s\nreplay=%s", fpOriginal, fpReplay)
	}
}

// TestLedgerDriftRejection verifies 校验漂移拒绝: a drifted schema is refused,
// never silently accepted. Three drift classes are pinned over real MySQL.
func TestLedgerDriftRejection(t *testing.T) {
	// Skip the whole test (not just each subtest) when MySQL is absent, so the
	// parent never reports PASS with zero executed assertions.
	if os.Getenv("MYSQL_DSN") == "" {
		t.Skip(skipMsg)
	}
	t.Run("out_of_order_gap_fill", func(t *testing.T) {
		fx := openMySQL(t)
		nodeA := NewNode(fx.db)

		// Node A applies a gapped subset (v1, v3) — version 2 was not in its
		// list, so the ledger head is 3 with a hole at 2.
		applied, _, err := nodeA.Migrate(context.Background(), []versionledger.Migration{testMigrations[0], testMigrations[2]})
		if err != nil {
			t.Fatalf("node A Migrate [1,3]: %v", err)
		}
		if applied != 2 {
			t.Fatalf("node A applied = %d, want 2", applied)
		}

		// Node B supplies the full list; the backward gap-fill (v2 below the
		// applied head 3) must be rejected before any write.
		nodeB := NewNode(fx.open(t))
		_, _, err = nodeB.Migrate(context.Background(), testMigrations)
		if versionledger.Code(err) != "migration_out_of_order" {
			t.Fatalf("gap-fill Migrate error = %v (code %q), want migration_out_of_order", err, versionledger.Code(err))
		}
		if hasTable(t, nodeB.DB(), "biz_extra") {
			t.Fatal("biz_extra must not exist: the rejected gap-fill must write nothing")
		}
	})

	t.Run("unknown_ledger_head", func(t *testing.T) {
		fx := openMySQL(t)
		nodeA := NewNode(fx.db)

		if _, _, err := nodeA.Migrate(context.Background(), []versionledger.Migration{testMigrations[0], testMigrations[2]}); err != nil {
			t.Fatalf("node A Migrate [1,3]: %v", err)
		}

		// Node B runs a different migration set ([1,2]) that does not contain
		// the ledger head (3); rolling back must refuse with unknown_version
		// rather than guessing.
		nodeB := NewNode(fx.open(t))
		_, err := nodeB.RollbackLast(context.Background(), []versionledger.Migration{testMigrations[0], testMigrations[1]})
		if versionledger.Code(err) != "migration_unknown_version" {
			t.Fatalf("RollbackLast unknown head error = %v (code %q), want migration_unknown_version", err, versionledger.Code(err))
		}
	})

	t.Run("schema_fingerprint_drift", func(t *testing.T) {
		fx := openMySQL(t)
		node := NewNode(fx.db)

		_, baseline, err := node.Migrate(context.Background(), testMigrations)
		if err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		if err := node.CheckDrift(context.Background(), baseline); err != nil {
			t.Fatalf("CheckDrift on unchanged schema = %v, want nil", err)
		}

		// Out-of-band alteration drifts the physical schema.
		if err := fx.db.Exec(`ALTER TABLE biz_core ADD COLUMN extra VARCHAR(16) NULL`).Error; err != nil {
			t.Fatalf("drift ALTER: %v", err)
		}
		err = node.CheckDrift(context.Background(), baseline)
		if !errors.Is(err, ErrSchemaDrift) {
			t.Fatalf("CheckDrift after out-of-band ALTER = %v, want ErrSchemaDrift", err)
		}

		// A second node that started from the drifted database also refuses.
		nodeB := NewNode(fx.open(t))
		if err := nodeB.CheckDrift(context.Background(), baseline); !errors.Is(err, ErrSchemaDrift) {
			t.Fatalf("node B CheckDrift = %v, want ErrSchemaDrift", err)
		}
	})
}
