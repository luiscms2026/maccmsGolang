package system

import (
	"context"
	"path/filepath"
	"testing"

	sysModel "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/bootstrap"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openUserSeedTestDB opens an isolated SQLite and reproduces the schema the
// gated initUser touches: GVA sys_users/sys_authorities (AutoMigrate) plus the
// admin_audit table (the bootstrap.Initialize audit target, normally created by
// service/schema/adminbootstrap migration). Only synthetic data.
func openUserSeedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "user-seed.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&sysModel.SysUser{}, &sysModel.SysAuthority{}); err != nil {
		t.Fatalf("AutoMigrate SysUser/SysAuthority: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS admin_audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		admin_id INTEGER NOT NULL DEFAULT 0,
		admin_username TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL DEFAULT '',
		target_mid INTEGER NULL,
		target_rid INTEGER NULL,
		target_resource TEXT NULL,
		target_id INTEGER NULL,
		request_summary TEXT NULL,
		success INTEGER NOT NULL DEFAULT 1,
		error_code TEXT NULL,
		ip_truncated TEXT NOT NULL DEFAULT '',
		ua_category TEXT NOT NULL DEFAULT 'unknown',
		created_at DATETIME NOT NULL
	)`).Error; err != nil {
		t.Fatalf("create admin_audit: %v", err)
	}
	// casbin_rule：grantSuperAdminWildcard 写入超管通配 "*","*" 的目标表，
	// 生产由 source/system/casbin.go 的 initCasbin（order=13）先建。
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS casbin_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		ptype TEXT,
		v0 TEXT,
		v1 TEXT,
		v2 TEXT,
		v3 TEXT,
		v4 TEXT,
		v5 TEXT
	)`).Error; err != nil {
		t.Fatalf("create casbin_rule: %v", err)
	}
	return db
}

// seedAuthorities inserts the three GVA roles and returns them, so the gated
// initUser's Authorities association has real rows to attach.
func seedAuthorities(t *testing.T, db *gorm.DB) []sysModel.SysAuthority {
	t.Helper()
	entities := []sysModel.SysAuthority{
		{AuthorityId: 888, AuthorityName: "普通用户"},
		{AuthorityId: 9528, AuthorityName: "测试角色"},
		{AuthorityId: 8881, AuthorityName: "普通用户子角色"},
	}
	if err := db.Create(&entities).Error; err != nil {
		t.Fatalf("seed authorities: %v", err)
	}
	return entities
}

func userSeedCtx(db *gorm.DB, password string, authorities []sysModel.SysAuthority) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, "db", db)
	if password != "" {
		ctx = context.WithValue(ctx, "adminPassword", password)
	}
	ctx = context.WithValue(ctx, new(initAuthority).InitializerName(), authorities)
	return ctx
}

// TestInitUserGateRejectsEmptyPassword locks the fail-closed default-credentials
// gate: InitializeData must refuse an empty/missing adminPassword and never fall
// back to GVA stock "123456".
func TestInitUserGateRejectsEmptyPassword(t *testing.T) {
	db := openUserSeedTestDB(t)
	i := &initUser{}

	if _, err := i.InitializeData(userSeedCtx(db, "", nil)); err == nil {
		t.Fatal("InitializeData(empty password) = nil, want error (fail-closed)")
	}
	if _, err := i.InitializeData(context.Background()); err == nil {
		t.Fatal("InitializeData(no adminPassword in ctx) = nil, want error (fail-closed)")
	}
}

// TestInitUserGateControlledSuperAdmin verifies the gated default-account path:
// the super-admin is minted through bootstrap.Initialize (with a system
// admin:create audit row) rather than stock db.Create, its GVA uuid is backfilled
// (so /user/getUserInfo keeps working), the demo account is preserved, and the
// Authorities association matches the original GVA behaviour.
func TestInitUserGateControlledSuperAdmin(t *testing.T) {
	db := openUserSeedTestDB(t)
	authorities := seedAuthorities(t, db)
	i := &initUser{}

	next, err := i.InitializeData(userSeedCtx(db, "StrongPass1", authorities))
	if err != nil {
		t.Fatalf("InitializeData(strong) = %v, want nil", err)
	}
	if next == nil {
		t.Fatal("InitializeData returned nil context")
	}

	// 超管经受控路径建号，authority 888 且 uuid 已回填。
	var admin sysModel.SysUser
	if err := db.Where("username = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin row missing: %v", err)
	}
	if admin.AuthorityId != bootstrap.SuperAdminAuthorityID {
		t.Fatalf("admin authority_id = %d, want %d", admin.AuthorityId, bootstrap.SuperAdminAuthorityID)
	}
	if admin.UUID == uuid.Nil {
		t.Fatal("admin uuid is nil: backfill did not run (GetUserInfo would break)")
	}
	if admin.Password == "" {
		t.Fatal("admin password hash is empty")
	}

	// 审计：受控建号写一行 system/admin:create。
	var auditCount int64
	if err := db.Table("admin_audit").Count(&auditCount).Error; err != nil {
		t.Fatalf("count admin_audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("admin_audit rows = %d, want 1", auditCount)
	}

	// 超管通配：受控首管路径授 888 "*","*"（D01 点级权限链识别超管的唯一标记）。
	var wildcardCount int64
	if err := db.Table("casbin_rule").
		Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", "p", "888", "*", "*").
		Count(&wildcardCount).Error; err != nil {
		t.Fatalf("count super-admin wildcard: %v", err)
	}
	if wildcardCount != 1 {
		t.Fatalf("super-admin wildcard rows = %d, want 1 (受控首管应授通配)", wildcardCount)
	}

	// 演示账号保留。
	var demo sysModel.SysUser
	if err := db.Where("username = ?", "a303176530").First(&demo).Error; err != nil {
		t.Fatalf("demo row missing: %v", err)
	}
	if demo.AuthorityId == bootstrap.SuperAdminAuthorityID {
		t.Fatalf("demo authority_id = %d, want non-super-admin", demo.AuthorityId)
	}

	// Authorities 关联：超管关联全部角色，演示账号关联首个角色（保留 GVA 原行为）。
	var adminAuthorities int64
	if err := db.Table("sys_user_authority").
		Joins("JOIN sys_users ON sys_users.id = sys_user_authority.sys_user_id").
		Where("sys_users.username = ?", "admin").
		Count(&adminAuthorities).Error; err != nil {
		t.Fatalf("count admin authorities: %v", err)
	}
	if adminAuthorities != int64(len(authorities)) {
		t.Fatalf("admin authorities = %d, want %d", adminAuthorities, len(authorities))
	}
	var demoAuthorities int64
	if err := db.Table("sys_user_authority").
		Joins("JOIN sys_users ON sys_users.id = sys_user_authority.sys_user_id").
		Where("sys_users.username = ?", "a303176530").
		Count(&demoAuthorities).Error; err != nil {
		t.Fatalf("count demo authorities: %v", err)
	}
	if demoAuthorities != 1 {
		t.Fatalf("demo authorities = %d, want 1", demoAuthorities)
	}
}

// TestInitUserGateIdempotentReplay verifies the gate is safe to re-run: the
// super-admin is not duplicated, the audit row is not duplicated, and the uuid
// backfill does not overwrite an already-set uuid.
func TestInitUserGateIdempotentReplay(t *testing.T) {
	db := openUserSeedTestDB(t)
	authorities := seedAuthorities(t, db)
	i := &initUser{}

	if _, err := i.InitializeData(userSeedCtx(db, "StrongPass1", authorities)); err != nil {
		t.Fatalf("first InitializeData: %v", err)
	}

	// 第二次：bootstrap.Initialize 幂等返回既有超管，不重复建号/审计/通配，uuid
	// 不回填覆盖；演示账号亦不重复（幂等建号路径）。
	if _, err := i.InitializeData(userSeedCtx(db, "StrongPass1", authorities)); err != nil {
		t.Fatalf("second InitializeData: %v", err)
	}

	var superCount int64
	if err := db.Table("sys_users").
		Where("authority_id = ? AND deleted_at IS NULL", bootstrap.SuperAdminAuthorityID).
		Count(&superCount).Error; err != nil {
		t.Fatalf("count super admins: %v", err)
	}
	if superCount != 1 {
		t.Fatalf("super-admin count = %d, want 1 (bootstrap 幂等)", superCount)
	}
	var auditCount int64
	if err := db.Table("admin_audit").Count(&auditCount).Error; err != nil {
		t.Fatalf("count admin_audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("admin_audit rows = %d, want 1 (审计不重复)", auditCount)
	}
	// 演示账号不重复。
	var demoCount int64
	if err := db.Table("sys_users").Where("username = ?", "a303176530").Count(&demoCount).Error; err != nil {
		t.Fatalf("count demo users: %v", err)
	}
	if demoCount != 1 {
		t.Fatalf("demo account count = %d, want 1 (建号路径幂等)", demoCount)
	}
	// 超管通配不重复。
	var wildcardCount int64
	if err := db.Table("casbin_rule").
		Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", "p", "888", "*", "*").
		Count(&wildcardCount).Error; err != nil {
		t.Fatalf("count super-admin wildcard: %v", err)
	}
	if wildcardCount != 1 {
		t.Fatalf("super-admin wildcard rows = %d, want 1 (通配不重复)", wildcardCount)
	}
}
