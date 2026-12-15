package superadmin

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database shared by multiple connections so
// concurrent transactions genuinely overlap. `_txlock=immediate` makes each
// transaction acquire the write lock at BEGIN (the closest SQLite analogue to
// MySQL's row-level FOR UPDATE), and busy_timeout makes contenders wait instead
// of failing immediately. All data is synthetic; the file lives in t.TempDir()
// and is removed automatically.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "superadmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	// Only the columns this service touches, mirroring the sys_users shape the
	// service reads/writes (id, enable, authority_id) plus GVA soft-delete.
	stmt := `CREATE TABLE sys_users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		username TEXT,
		enable INTEGER NOT NULL DEFAULT 1,
		authority_id INTEGER NOT NULL DEFAULT 888
	)`
	if err := db.Exec(stmt).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	return db
}

func seedUser(t *testing.T, db *gorm.DB, username string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, enable, authority_id) VALUES (?, ?, NULL, ?, ?, ?)`,
		now, now, username, enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

func rowExists(t *testing.T, db *gorm.DB, id uint) bool {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT count(*) FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&n).Error; err != nil {
		t.Fatalf("rowExists(%d): %v", id, err)
	}
	return n > 0
}

func rowEnable(t *testing.T, db *gorm.DB, id uint) int {
	t.Helper()
	var enable int
	if err := db.Raw(`SELECT enable FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&enable).Error; err != nil {
		t.Fatalf("rowEnable(%d): %v", id, err)
	}
	return enable
}

func rowAuthority(t *testing.T, db *gorm.DB, id uint) uint {
	t.Helper()
	var authorityID uint
	if err := db.Raw(`SELECT authority_id FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&authorityID).Error; err != nil {
		t.Fatalf("rowAuthority(%d): %v", id, err)
	}
	return authorityID
}

func TestDeleteLastSuperAdminProtected(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	id := seedUser(t, db, "only-super", EnableNormal, SuperAdminAuthorityID)

	err := svc.Delete(ctx, id)
	if !errors.Is(err, ErrLastSuperAdmin) {
		t.Fatalf("Delete() err = %v, want ErrLastSuperAdmin", err)
	}
	// 事务回滚：目标仍存在且仍是启用超管。
	if !rowExists(t, db, id) {
		t.Fatal("受保护的删除回滚后目标应仍存在")
	}
	if n, err := svc.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestDisableLastSuperAdminProtected(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	id := seedUser(t, db, "only-super", EnableNormal, SuperAdminAuthorityID)

	err := svc.SetEnable(ctx, id, EnableFrozen)
	if !errors.Is(err, ErrLastSuperAdmin) {
		t.Fatalf("SetEnable() err = %v, want ErrLastSuperAdmin", err)
	}
	if got := rowEnable(t, db, id); got != EnableNormal {
		t.Fatalf("受保护的禁用回滚后 enable = %d, want %d", got, EnableNormal)
	}
}

func TestDemoteLastSuperAdminProtected(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	id := seedUser(t, db, "only-super", EnableNormal, SuperAdminAuthorityID)

	err := svc.SetAuthority(ctx, id, 9528)
	if !errors.Is(err, ErrLastSuperAdmin) {
		t.Fatalf("SetAuthority() err = %v, want ErrLastSuperAdmin", err)
	}
	if got := rowAuthority(t, db, id); got != SuperAdminAuthorityID {
		t.Fatalf("受保护的降级回滚后 authority_id = %d, want %d", got, SuperAdminAuthorityID)
	}
}

func TestDeleteOneOfTwoSuperAdminsAllowed(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	a := seedUser(t, db, "super-a", EnableNormal, SuperAdminAuthorityID)
	seedUser(t, db, "super-b", EnableNormal, SuperAdminAuthorityID)

	if err := svc.Delete(ctx, a); err != nil {
		t.Fatalf("Delete() err = %v, want nil", err)
	}
	if n, err := svc.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestNonSuperAdminMutationsNotProtected(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	// 存在一个超管，另有普通角色用户：普通用户可被删除/禁用/降级而不触发保护。
	seedUser(t, db, "super", EnableNormal, SuperAdminAuthorityID)
	regular := seedUser(t, db, "regular", EnableNormal, 9528)

	if err := svc.Delete(ctx, regular); err != nil {
		t.Fatalf("Delete(regular) err = %v, want nil", err)
	}
	if n, err := svc.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestSetEnableValidation(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	id := seedUser(t, db, "super", EnableNormal, SuperAdminAuthorityID)

	if err := svc.SetEnable(ctx, 0, EnableFrozen); !errors.Is(err, ErrEmptyID) {
		t.Fatalf("SetEnable(0) err = %v, want ErrEmptyID", err)
	}
	if err := svc.SetEnable(ctx, id, 42); !errors.Is(err, ErrInvalidEnable) {
		t.Fatalf("SetEnable(42) err = %v, want ErrInvalidEnable", err)
	}
	if err := svc.SetAuthority(ctx, id, 0); !errors.Is(err, ErrInvalidRole) {
		t.Fatalf("SetAuthority(0) err = %v, want ErrInvalidRole", err)
	}
}

func TestDeleteNotFound(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	seedUser(t, db, "super", EnableNormal, SuperAdminAuthorityID)

	if err := svc.Delete(ctx, 9999); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("Delete(9999) err = %v, want ErrUserNotFound", err)
	}
}

// TestConcurrentDeleteLastSuperAdminProtected is the concurrency counter-example
// required by 01-admin G3: two enabled super-admins A and B deleted in parallel
// must leave at least one enabled super-admin (exactly one delete succeeds, the
// other is refused with ErrLastSuperAdmin and rolled back).
func TestConcurrentDeleteLastSuperAdminProtected(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	a := seedUser(t, db, "super-a", EnableNormal, SuperAdminAuthorityID)
	b := seedUser(t, db, "super-b", EnableNormal, SuperAdminAuthorityID)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = svc.Delete(ctx, a) }()
	go func() { defer wg.Done(); errs[1] = svc.Delete(ctx, b) }()
	wg.Wait()

	var ok, protected int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrLastSuperAdmin):
			protected++
		default:
			t.Fatalf("并发删除返回意外错误: %v", err)
		}
	}
	if ok != 1 || protected != 1 {
		t.Fatalf("并发删除期望 1 成功 + 1 保护，实际成功 %d、保护 %d（errs=%v）", ok, protected, errs)
	}

	n, err := svc.Count(ctx)
	if err != nil {
		t.Fatalf("Count(): %v", err)
	}
	if n != 1 {
		t.Fatalf("并发删除后启用超管数 = %d, want 1", n)
	}
}

// TestConcurrentDisableLastSuperAdminProtected exercises the same survivor
// invariant through a second mutating path (disable), so the guard is proven
// across two of the three v11 paths under concurrency.
func TestConcurrentDisableLastSuperAdminProtected(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()
	a := seedUser(t, db, "super-a", EnableNormal, SuperAdminAuthorityID)
	b := seedUser(t, db, "super-b", EnableNormal, SuperAdminAuthorityID)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = svc.SetEnable(ctx, a, EnableFrozen) }()
	go func() { defer wg.Done(); errs[1] = svc.SetEnable(ctx, b, EnableFrozen) }()
	wg.Wait()

	var ok, protected int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrLastSuperAdmin):
			protected++
		default:
			t.Fatalf("并发禁用返回意外错误: %v", err)
		}
	}
	if ok != 1 || protected != 1 {
		t.Fatalf("并发禁用期望 1 成功 + 1 保护，实际成功 %d、保护 %d（errs=%v）", ok, protected, errs)
	}

	n, err := svc.Count(ctx)
	if err != nil {
		t.Fatalf("Count(): %v", err)
	}
	if n != 1 {
		t.Fatalf("并发禁用后启用超管数 = %d, want 1", n)
	}
}
