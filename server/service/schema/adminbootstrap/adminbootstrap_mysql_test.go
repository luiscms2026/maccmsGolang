package adminbootstrap

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"

	sysModel "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	cmsbootstrap "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/bootstrap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openMySQL connects to the isolated synthetic MySQL 8.4 instance. It is gated
// on ADMINBOOTSTRAP_TEST_MYSQL_DSN exactly like the established
// OPENAPP_TEST_MYSQL_DSN pattern: unset → skip (the unit run has no external
// service); set but unreachable → fail (never silently pass). The DSN must
// point at an empty, disposable database; the test drops its tables first so it
// is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("ADMINBOOTSTRAP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ADMINBOOTSTRAP_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放/并发失败回滚")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		TranslateError:                           true,
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(16)
	sqlDB.SetMaxIdleConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	return db
}

// resetSchema drops the adminbootstrap-owned tables plus sys_users (which the
// test AutoMigrates afresh) so every scenario starts from a genuinely empty
// database.
func resetSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS admin_audit`,
		`DROP TABLE IF EXISTS schema_migrations`,
		`DROP TABLE IF EXISTS sys_users`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndUsernameUK is the adminbootstrap schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates admin_audit and adds the sys_users.username
// UNIQUE KEY, a second Up applies nothing and does not drift the schema
// fingerprint, and the username UNIQUE KEY both exists and is enforced
// (duplicate username insert is rejected as MySQL error 1062).
func TestEmptyDBReplayAndUsernameUK(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetSchema(t, db)

	// The GVA schema owns sys_users: AutoMigrate reproduces the real table,
	// including its non-unique username index (model tags it "index").
	if err := db.AutoMigrate(&sysModel.SysUser{}); err != nil {
		t.Fatalf("AutoMigrate SysUser: %v", err)
	}

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies both migrations.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 2 {
		t.Fatalf("first Up applied = %d, want 2", n1)
	}
	if !db.Migrator().HasTable("admin_audit") {
		t.Fatal("admin_audit table missing after first Up")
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

	// The username UNIQUE KEY exists and is UNIQUE in the live MySQL metadata.
	idxs, err := db.Migrator().GetIndexes("sys_users")
	if err != nil {
		t.Fatalf("GetIndexes(sys_users): %v", err)
	}
	found := false
	for _, ix := range idxs {
		if ix.Name() == "uk_sys_users_username" {
			unique, _ := ix.Unique()
			if !unique {
				t.Fatalf("uk_sys_users_username is not unique: %+v", ix)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("uk_sys_users_username index not found among %v", idxs)
	}

	// Enforce at the DB level: a duplicate username insert is rejected as 1062
	// (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	seedUsername := "dup-probe"
	if err := db.Exec(`INSERT INTO sys_users (username, authority_id, enable) VALUES (?, 888, 1)`, seedUsername).Error; err != nil {
		t.Fatalf("seed username %s: %v", seedUsername, err)
	}
	dupErr := db.Exec(`INSERT INTO sys_users (username, authority_id, enable) VALUES (?, 888, 1)`, seedUsername).Error
	if dupErr == nil {
		t.Fatal("duplicate username insert succeeded, want MySQL 1062 (unique key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate username insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
}

// TestBootstrapAgainstGVASchema verifies the actual assembly path: against the
// real GVA AutoMigrate sys_users schema plus the migrated admin_audit and
// username UNIQUE KEY, bootstrap.Initialize mints exactly one enabled
// super-admin and one system audit row, repeated initialization is idempotent,
// and racing initializations roll back the losers so at most one super-admin
// survives (并发失败回滚).
func TestBootstrapAgainstGVASchema(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	run := func(t *testing.T) {
		t.Helper()
		resetSchema(t, db)
		if err := db.AutoMigrate(&sysModel.SysUser{}); err != nil {
			t.Fatalf("AutoMigrate SysUser: %v", err)
		}
		if _, err := versionledger.New(versionledger.NewGormStore(db)).Up(ctx, Migrations()); err != nil {
			t.Fatalf("apply migrations: %v", err)
		}
	}

	svc := cmsbootstrap.New(db)
	inputFor := func(username string) cmsbootstrap.Input {
		return cmsbootstrap.Input{Username: username, PasswordHash: "bcrypt-synthetic-hash", NickName: "Super Admin"}
	}
	countSuperAdmins := func() int {
		var n int64
		if err := db.Raw(`SELECT COUNT(*) FROM sys_users WHERE authority_id = ? AND enable = ? AND deleted_at IS NULL`,
			cmsbootstrap.SuperAdminAuthorityID, cmsbootstrap.EnableNormal).Scan(&n).Error; err != nil {
			t.Fatalf("countSuperAdmins: %v", err)
		}
		return int(n)
	}
	countAudit := func() int {
		var n int64
		if err := db.Raw(`SELECT COUNT(*) FROM admin_audit`).Scan(&n).Error; err != nil {
			t.Fatalf("countAudit: %v", err)
		}
		return int(n)
	}

	t.Run("first_initialization_and_idempotent_replay", func(t *testing.T) {
		run(t)
		first, err := svc.Initialize(ctx, inputFor("admin"))
		if err != nil {
			t.Fatalf("first Initialize: %v", err)
		}
		if !first.Created {
			t.Fatal("first Initialize Created = false, want true")
		}
		if countSuperAdmins() != 1 || countAudit() != 1 {
			t.Fatalf("after first init super=%d audit=%d, want 1/1", countSuperAdmins(), countAudit())
		}
		second, err := svc.Initialize(ctx, inputFor("admin"))
		if err != nil {
			t.Fatalf("replay Initialize: %v", err)
		}
		if second.Created {
			t.Fatal("replay Initialize Created = true, want false")
		}
		if countSuperAdmins() != 1 || countAudit() != 1 {
			t.Fatalf("after replay super=%d audit=%d, want 1/1", countSuperAdmins(), countAudit())
		}
	})

	t.Run("concurrent_rollback", func(t *testing.T) {
		run(t)
		const goroutines = 8
		created := make([]bool, goroutines)
		errs := make([]error, goroutines)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < goroutines; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				res, err := svc.Initialize(ctx, inputFor("admin"))
				if err == nil {
					created[i] = res.Created
				} else {
					errs[i] = err
				}
			}(i)
		}
		close(start)
		wg.Wait()

		// Safety invariant regardless of individual errors: exactly one
		// super-admin and one audit row. Losers either converge idempotently or
		// return an error whose transaction rolled back (no partial state).
		if countSuperAdmins() != 1 {
			t.Fatalf("concurrent init super-admins = %d, want 1", countSuperAdmins())
		}
		if countAudit() != 1 {
			t.Fatalf("concurrent init audit rows = %d, want 1", countAudit())
		}
		// Exactly one goroutine may report Created == true (the single winner).
		createdCount := 0
		for i := 0; i < goroutines; i++ {
			if errs[i] == nil && created[i] {
				createdCount++
			}
		}
		if createdCount != 1 {
			t.Fatalf("Created=true count = %d, want 1", createdCount)
		}
	})

	t.Run("different_usernames_still_one_super_admin", func(t *testing.T) {
		run(t)
		const goroutines = 8
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < goroutines; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				_, _ = svc.Initialize(ctx, inputFor("admin-"+strconv.Itoa(i)))
			}(i)
		}
		close(start)
		wg.Wait()
		if countSuperAdmins() != 1 {
			t.Fatalf("different-usernames concurrent init super-admins = %d, want 1", countSuperAdmins())
		}
		if countAudit() != 1 {
			t.Fatalf("different-usernames concurrent init audit rows = %d, want 1", countAudit())
		}
	})
}
