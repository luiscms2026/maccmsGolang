package openapp

import (
	"context"
	"errors"
	"os"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// openMySQL connects to the isolated synthetic MySQL 8.4 instance. It is gated
// on OPENAPP_TEST_MYSQL_DSN exactly like the established VALKEY_ADDR pattern in
// service/cmsadmin/identity: unset → skip (the unit run has no external
// service); set but unreachable → fail (never silently pass). The DSN must
// point at an empty, disposable database; the test drops open_app and
// schema_migrations first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("OPENAPP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("OPENAPP_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放与唯一键断言")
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

// resetEmpty drops any prior open_app / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS open_app`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndUniqueKey is the D17 schema acceptance: on an isolated
// empty MySQL 8.4 database, applying Migrations() through the versionledger
// service creates the open_app table, a second Up applies nothing and does not
// drift the schema fingerprint, and the UNIQUE KEY idx_app_key both exists and
// is enforced (a duplicate app_key insert is rejected as MySQL error 1062,
// surfaced by the credentials GORM store as ErrDuplicateKey).
func TestEmptyDBReplayAndUniqueKey(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single open_app migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("open_app") {
		t.Fatal("open_app table missing after first Up")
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

	// Unique-key verification, part 1: idx_app_key exists and is UNIQUE in the
	// live MySQL metadata (read from information_schema via the Migrator).
	idxs, err := db.Migrator().GetIndexes("open_app")
	if err != nil {
		t.Fatalf("GetIndexes(open_app): %v", err)
	}
	found := false
	for _, ix := range idxs {
		if ix.Name() == "idx_app_key" {
			unique, _ := ix.Unique()
			if !unique {
				t.Fatalf("idx_app_key is not unique: %+v", ix)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("idx_app_key index not found among %v", idxs)
	}

	// Unique-key verification, part 2 (对接 credentials 模型): the credentials
	// GORM store writes into the migrated table; a duplicate app_key is
	// rejected by the DB unique constraint and surfaced as ErrDuplicateKey.
	credStore := credentials.NewGormStore(db)
	base := credentials.Row{
		Name:       "synthetic-app",
		AppKey:     "0123456789abcdef0123456789abcdef", // 16 bytes hex = 32 chars
		AppSecret:  "v1:protected-representation",
		Status:     credentials.StatusEnabled,
		Scope:      []string{credentials.ScopeContentRead},
		DailyQuota: 10000,
		Remark:     "",
		CreatedAt:  "2026-12-16 00:00:00",
		UpdatedAt:  "2026-12-16 00:00:00",
	}
	if _, err := credStore.Insert(ctx, base); err != nil {
		t.Fatalf("first insert via credentials store: %v", err)
	}

	dup := base
	dup.Name = "synthetic-dup"
	if _, err := credStore.Insert(ctx, dup); !errors.Is(err, credentials.ErrDuplicateKey) {
		t.Fatalf("duplicate app_key insert error = %v, want credentials.ErrDuplicateKey (MySQL 1062)", err)
	}
}
