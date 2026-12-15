package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database shared by multiple connections
// so concurrent transactions genuinely overlap. `_txlock=immediate` makes each
// transaction acquire the write lock at BEGIN (the closest SQLite analogue to
// MySQL's row-level FOR UPDATE), and busy_timeout makes contenders wait instead
// of failing immediately. TranslateError maps duplicate-key violations to
// gorm.ErrDuplicatedKey so the unique-constraint backstop is observable. All
// data is synthetic; the file lives in t.TempDir() and is removed automatically.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "bootstrap.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)

	stmts := []string{
		`CREATE TABLE sys_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			username TEXT NOT NULL UNIQUE,
			password TEXT,
			nick_name TEXT,
			header_img TEXT,
			authority_id INTEGER NOT NULL DEFAULT 888,
			phone TEXT,
			email TEXT,
			enable INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE admin_audit (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			admin_id INTEGER NOT NULL DEFAULT 0,
			admin_username TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			target_mid INTEGER,
			target_rid INTEGER,
			target_resource TEXT,
			target_id INTEGER,
			request_summary TEXT,
			success INTEGER NOT NULL DEFAULT 1,
			error_code TEXT,
			ip_truncated TEXT NOT NULL DEFAULT '',
			ua_category TEXT NOT NULL DEFAULT 'unknown',
			created_at DATETIME
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

// newTestDBNoUsernameUnique mirrors GVA's stock sys_users schema where
// username is only indexed, not UNIQUE (server/model/system/sys_user.go).
func newTestDBNoUsernameUnique(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "bootstrap-nouq.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	stmts := []string{
		`CREATE TABLE sys_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			username TEXT NOT NULL,
			password TEXT,
			nick_name TEXT,
			header_img TEXT,
			authority_id INTEGER NOT NULL DEFAULT 888,
			phone TEXT,
			email TEXT,
			enable INTEGER NOT NULL DEFAULT 1
		)`,
		`CREATE TABLE admin_audit (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			admin_id INTEGER NOT NULL DEFAULT 0,
			admin_username TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			target_mid INTEGER,
			target_rid INTEGER,
			target_resource TEXT,
			target_id INTEGER,
			request_summary TEXT,
			success INTEGER NOT NULL DEFAULT 1,
			error_code TEXT,
			ip_truncated TEXT NOT NULL DEFAULT '',
			ua_category TEXT NOT NULL DEFAULT 'unknown',
			created_at DATETIME
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func countSuperAdmins(t *testing.T, db *gorm.DB) int {
	t.Helper()
	var n int
	if err := db.Raw(`SELECT count(*) FROM sys_users WHERE authority_id = ? AND enable = ? AND deleted_at IS NULL`,
		SuperAdminAuthorityID, EnableNormal).Scan(&n).Error; err != nil {
		t.Fatalf("countSuperAdmins: %v", err)
	}
	return n
}

func countAudit(t *testing.T, db *gorm.DB) int {
	t.Helper()
	var n int
	if err := db.Raw(`SELECT count(*) FROM admin_audit`).Scan(&n).Error; err != nil {
		t.Fatalf("countAudit: %v", err)
	}
	return n
}

// querySuperAdminRow returns authority_id and enable of the given username, or
// (0, 0, false) when the row is absent.
func querySuperAdminRow(t *testing.T, db *gorm.DB, username string) (authorityID uint, enable int, ok bool) {
	t.Helper()
	row := db.Raw(`SELECT authority_id, enable FROM sys_users WHERE username = ? AND deleted_at IS NULL`, username).Row()
	if err := row.Scan(&authorityID, &enable); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, false
		}
		t.Fatalf("querySuperAdminRow(%s): %v", username, err)
	}
	return authorityID, enable, true
}

// seedNonSuperAdmin inserts a regular (non-super-admin) user directly, used to
// prove the username unique constraint and the ErrUsernameTaken path.
func seedNonSuperAdmin(t *testing.T, db *gorm.DB, username string) {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, nick_name, header_img, authority_id, phone, email, enable)
		 VALUES (?, ?, NULL, ?, '', '', '', 9528, '', '', ?)`,
		now, now, username, EnableNormal,
	).Error; err != nil {
		t.Fatalf("seed non-super-admin %s: %v", username, err)
	}
}

func inputFor(username string) Input {
	return Input{
		Username:     username,
		PasswordHash: "bcrypt-placeholder",
		NickName:     "Super Admin",
	}
}

func TestInitializeCreatesSingleEnabledSuperAdmin(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	res, err := svc.Initialize(ctx, inputFor("admin"))
	if err != nil {
		t.Fatalf("Initialize() err = %v, want nil", err)
	}
	if !res.Created {
		t.Fatal("首次初始化 Created = false, want true")
	}
	if res.AdminID == 0 {
		t.Fatal("首次初始化 AdminID = 0, want 非零")
	}
	if res.Username != "admin" {
		t.Fatalf("首次初始化 Username = %q, want %q", res.Username, "admin")
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("启用超管数 = %d, want 1", n)
	}
	authorityID, enable, ok := querySuperAdminRow(t, db, "admin")
	if !ok {
		t.Fatal("未找到 admin 行")
	}
	if authorityID != SuperAdminAuthorityID {
		t.Fatalf("authority_id = %d, want %d", authorityID, SuperAdminAuthorityID)
	}
	if enable != EnableNormal {
		t.Fatalf("enable = %d, want %d", enable, EnableNormal)
	}

	// 审计：首次建号写一行 system/admin:create 审计。
	if n := countAudit(t, db); n != 1 {
		t.Fatalf("审计行数 = %d, want 1", n)
	}
	row := db.Raw(`SELECT admin_id, action, target_resource, target_id, request_summary, success FROM admin_audit LIMIT 1`).Row()
	var adminID int
	var action, targetResource, summary string
	var targetID int
	var success int
	if err := row.Scan(&adminID, &action, &targetResource, &targetID, &summary, &success); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if action != AuditActionBootstrap {
		t.Fatalf("audit action = %q, want %q", action, AuditActionBootstrap)
	}
	if adminID != AuditSystemAdminID {
		t.Fatalf("audit admin_id = %d, want %d", adminID, AuditSystemAdminID)
	}
	if targetResource != AuditTargetResourceAdmin {
		t.Fatalf("audit target_resource = %q, want %q", targetResource, AuditTargetResourceAdmin)
	}
	if targetID != int(res.AdminID) {
		t.Fatalf("audit target_id = %d, want %d", targetID, res.AdminID)
	}
	if success != 1 {
		t.Fatalf("audit success = %d, want 1", success)
	}
	if summary != `{"name":"admin"}` {
		t.Fatalf("audit request_summary = %q, want %q", summary, `{"name":"admin"}`)
	}
}

func TestInitializeIdempotent(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	first, err := svc.Initialize(ctx, inputFor("admin"))
	if err != nil {
		t.Fatalf("首次 Initialize() err = %v", err)
	}
	second, err := svc.Initialize(ctx, inputFor("admin"))
	if err != nil {
		t.Fatalf("重复 Initialize() err = %v", err)
	}
	if !first.Created || second.Created {
		t.Fatalf("首次 Created=%v（want true），重复 Created=%v（want false）", first.Created, second.Created)
	}
	if second.AdminID != first.AdminID {
		t.Fatalf("重复初始化 AdminID = %d, want %d", second.AdminID, first.AdminID)
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("重复初始化后启用超管数 = %d, want 1", n)
	}
	if n := countAudit(t, db); n != 1 {
		t.Fatalf("重复初始化后审计行数 = %d, want 1（不重复写审计）", n)
	}
}

func TestInitializeIdempotentDifferentUsername(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	if _, err := svc.Initialize(ctx, inputFor("admin")); err != nil {
		t.Fatalf("首次 Initialize() err = %v", err)
	}
	second, err := svc.Initialize(ctx, inputFor("root"))
	if err != nil {
		t.Fatalf("换名重复 Initialize() err = %v", err)
	}
	if second.Created {
		t.Fatal("已存在超管时换名重复初始化 Created = true, want false")
	}
	if second.Username != "admin" {
		t.Fatalf("重复初始化应返回既有超管 admin, got %q", second.Username)
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("启用超管数 = %d, want 1", n)
	}
}

// TestConcurrentInitializeAtMostOneSuperAdmin is the concurrency guarantee:
// many racing initializations (same configured username) leave exactly one
// enabled super-admin and one audit row.
func TestConcurrentInitializeAtMostOneSuperAdmin(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	const goroutines = 8
	var wg sync.WaitGroup
	results := make([]*Result, goroutines)
	errs := make([]error, goroutines)
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = svc.Initialize(ctx, inputFor("admin"))
		}(i)
	}
	wg.Wait()

	var created int
	for i := 0; i < goroutines; i++ {
		if errs[i] != nil {
			t.Fatalf("并发 Initialize 返回错误: %v", errs[i])
		}
		if results[i].Created {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("并发初始化 Created 次数 = %d, want 1", created)
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("并发初始化后启用超管数 = %d, want 1", n)
	}
	if n := countAudit(t, db); n != 1 {
		t.Fatalf("并发初始化后审计行数 = %d, want 1", n)
	}
}

// TestGuardSuperAdminRole proves the "unauthorized path" rejection: any general
// admin-creation entry point must call GuardSuperAdminRole, and authority_id
// 888 is refused outside the controlled bootstrap path.
func TestGuardSuperAdminRole(t *testing.T) {
	if err := GuardSuperAdminRole(SuperAdminAuthorityID); !errors.Is(err, ErrSuperAdminForbidden) {
		t.Fatalf("GuardSuperAdminRole(888) = %v, want ErrSuperAdminForbidden", err)
	}
	if err := GuardSuperAdminRole(9528); err != nil {
		t.Fatalf("GuardSuperAdminRole(9528) = %v, want nil", err)
	}
}

// TestUniqueConstraintBackstop proves the second line of defense: even if the
// SELECT ... FOR UPDATE were bypassed, a second insert of the same username is
// rejected by the unique constraint (v11 admin.name UK), surfacing as
// gorm.ErrDuplicatedKey.
func TestUniqueConstraintBackstop(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	if _, err := svc.Initialize(ctx, inputFor("admin")); err != nil {
		t.Fatalf("Initialize() err = %v", err)
	}
	// 绕过 Service，直接以同一用户名再插入一条超管，模拟唯一约束兜底。
	now := time.Now()
	err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, nick_name, header_img, authority_id, phone, email, enable)
		 VALUES (?, ?, NULL, 'admin', 'x', '', '', ?, '', '', ?)`,
		now, now, SuperAdminAuthorityID, EnableNormal,
	).Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("重复用户名插入 err = %v, want gorm.ErrDuplicatedKey", err)
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("唯一约束兜底后启用超管数 = %d, want 1", n)
	}
}

// TestUsernameTakenByNonSuperAdmin covers the duplicate-key mapping when the
// name is already held by a non-super-admin and no super-admin exists: the
// first super-admin must not silently reuse a taken login name.
func TestUsernameTakenByNonSuperAdmin(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	seedNonSuperAdmin(t, db, "admin")

	res, err := svc.Initialize(ctx, inputFor("admin"))
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("Initialize() err = %v, want ErrUsernameTaken", err)
	}
	if res != nil {
		t.Fatalf("Initialize() res = %+v, want nil", res)
	}
	if n := countSuperAdmins(t, db); n != 0 {
		t.Fatalf("未授权路径后启用超管数 = %d, want 0", n)
	}
}

func TestInitializeValidation(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	if _, err := svc.Initialize(ctx, inputFor("  ")); !errors.Is(err, ErrEmptyUsername) {
		t.Fatalf("空用户名 err = %v, want ErrEmptyUsername", err)
	}
	in := inputFor("admin")
	in.PasswordHash = ""
	if _, err := svc.Initialize(ctx, in); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("空密码 err = %v, want ErrEmptyPassword", err)
	}
	if n := countSuperAdmins(t, db); n != 0 {
		t.Fatalf("校验失败后启用超管数 = %d, want 0", n)
	}
}

// TestUsernameTakenWithoutUniqueConstraint exercises the actual GVA schema
// shape (username merely indexed, not UNIQUE): Initialize must still refuse to
// mint a duplicate-username super-admin.
func TestUsernameTakenWithoutUniqueConstraint(t *testing.T) {
	db := newTestDBNoUsernameUnique(t)
	svc := New(db)
	seedNonSuperAdmin(t, db, "admin")

	res, err := svc.Initialize(context.Background(), inputFor("admin"))
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("Initialize() err = %v, want ErrUsernameTaken", err)
	}
	if res != nil {
		t.Fatalf("Initialize() res = %+v, want nil", res)
	}
	if n := countSuperAdmins(t, db); n != 0 {
		t.Fatalf("启用超管数 = %d, want 0", n)
	}
	var users int
	if err := db.Raw(`SELECT count(*) FROM sys_users WHERE username = 'admin'`).Scan(&users).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if users != 1 {
		t.Fatalf("username 'admin' 行数 = %d, want 1 (no duplicate account)", users)
	}
}

// TestConcurrentInitializeDifferentUsernamesAtMostOneSuperAdmin covers racing
// first-boot calls with different candidate usernames; at most one account may
// win and become the single enabled super-admin.
func TestConcurrentInitializeDifferentUsernamesAtMostOneSuperAdmin(t *testing.T) {
	db := newTestDBNoUsernameUnique(t)
	svc := New(db)
	const goroutines = 8
	var wg sync.WaitGroup
	results := make([]*Result, goroutines)
	errs := make([]error, goroutines)
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = svc.Initialize(context.Background(), inputFor(fmt.Sprintf("admin-%d", i)))
		}(i)
	}
	wg.Wait()

	created := 0
	for i := 0; i < goroutines; i++ {
		if errs[i] != nil {
			t.Fatalf("并发 Initialize(%d) 返回错误: %v", i, errs[i])
		}
		if results[i].Created {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("并发初始化 Created 次数 = %d, want 1", created)
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("并发初始化后启用超管数 = %d, want 1", n)
	}
	if n := countAudit(t, db); n != 1 {
		t.Fatalf("并发初始化后审计行数 = %d, want 1", n)
	}
}
