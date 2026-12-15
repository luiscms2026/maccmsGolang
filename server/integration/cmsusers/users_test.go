package cmsusers

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture aggregates the composed slice plus the shared isolated SQLite
// database and the identity reverse-index / revocation-cache stand-ins.
type fixture struct {
	db    *gorm.DB
	u     *Users
	index *identity.MapIndex
	cache *identity.MapCache
}

// openCMSUsersDB opens a temp-file SQLite DB handle. `_txlock=immediate`
// acquires the write lock at BEGIN (SQLite's closest analogue to MySQL's
// FOR UPDATE) and busy_timeout makes concurrent transactions wait instead of
// failing.
func openCMSUsersDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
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
	return db
}

// createCMSUsersSchema creates only the columns the composed services touch
// (sys_users + jwt_blacklists).
func createCMSUsersSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	stmts := []string{
		`CREATE TABLE sys_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			username TEXT,
			password TEXT,
			enable INTEGER NOT NULL DEFAULT 1,
			authority_id INTEGER NOT NULL DEFAULT 888
		)`,
		`CREATE TABLE jwt_blacklists (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			jwt TEXT
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
}

// newFixture opens a temp-file SQLite DB and creates the minimal schema. All
// data is synthetic; the file lives in t.TempDir() and is removed
// automatically.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cmsusers.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db := openCMSUsersDB(t, dsn)
	createCMSUsersSchema(t, db)

	index := identity.NewMapIndex()
	cache := identity.NewMapCache()
	return &fixture{db: db, u: New(db, index, cache), index: index, cache: cache}
}

// seed inserts a user with the given enable/authority_id and a bcrypt password.
func (f *fixture) seed(t *testing.T, username, password string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := f.db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, utils.BcryptHash(password), enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := f.db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

// seedSuper inserts an enabled super-admin (enable=1, authority_id=888).
func (f *fixture) seedSuper(t *testing.T, username, password string) uint {
	t.Helper()
	return f.seed(t, username, password, superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)
}

// login simulates a successful login by registering a token on the reverse
// index (real JWT issuance stays with the GVA login chain — 待联调).
func (f *fixture) login(t *testing.T, userID uint, token string) {
	t.Helper()
	if err := f.u.RecordIssuedToken(context.Background(), userID, token, time.Hour); err != nil {
		t.Fatalf("RecordIssuedToken(%d, %s): %v", userID, token, err)
	}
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

func rowExists(t *testing.T, db *gorm.DB, id uint) bool {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT count(*) FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&n).Error; err != nil {
		t.Fatalf("rowExists(%d): %v", id, err)
	}
	return n > 0
}

// TestD01 is the D01 domain entry. It runs the two acceptance slices this
// integration package owns: G03 (last-enabled-super-admin protection,
// 01-admin A6/G3) and N01 (the disable-identity chain, 01-admin C — a
// supplementary item not numbered in the G list).
func TestD01(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("disable_last_super_admin_protected", testD01G03DisableLastSuperAdminProtected)
		t.Run("delete_last_super_admin_protected", testD01G03DeleteLastSuperAdminProtected)
		t.Run("demote_last_super_admin_protected", testD01G03DemoteLastSuperAdminProtected)
		t.Run("concurrent_disable_leaves_one_super_admin", testD01G03ConcurrentDisableLeavesOneSuperAdmin)
	})
	t.Run("N01", func(t *testing.T) {
		t.Run("disable_non_last_revokes_identity", testD01N01DisableNonLastRevokesIdentity)
		t.Run("disable_does_not_revoke_token", testD01N01DisableDoesNotRevokeToken)
		t.Run("delete_non_last_rejects_identity", testD01N01DeleteNonLastRejectsIdentity)
		t.Run("non_super_admin_mutations_not_protected", testD01N01NonSuperAdminMutationsNotProtected)
		t.Run("mutate_nonexistent_user_returns_not_found", testD01N01MutateNonexistentUserReturnsNotFound)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("change_password_cross_node_invalidates_old_token", testD01G02CrossNodeChangePasswordInvalidatesToken)
	})
	t.Run("N02", func(t *testing.T) {
		t.Run("disable_cross_node_rejects_old_identity", testD01N02CrossNodeDisableRejectsIdentity)
	})
}

// testD01G03DisableLastSuperAdminProtected verifies the disable path of the
// last-super-admin guard: disabling the only enabled super-admin is refused
// (ErrLastSuperAdmin) and rolled back, so the account stays enabled, its
// identity still passes the gate and the count stays 1.
func testD01G03DisableLastSuperAdminProtected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "only-super", "a-secret")
	f.login(t, a, "token-a")

	err := f.u.Disable(ctx, a)
	if !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("Disable(last) err = %v, want ErrLastSuperAdmin", err)
	}
	if got := rowEnable(t, f.db, a); got != superadmin.EnableNormal {
		t.Fatalf("受保护的禁用回滚后 enable = %d, want %d", got, superadmin.EnableNormal)
	}
	if err := f.u.CheckEnabled(ctx, a); err != nil {
		t.Errorf("受保护禁用后 CheckEnabled(A) = %v, want nil", err)
	}
	revoked, err := f.u.IsTokenRevoked(ctx, "token-a")
	if err != nil {
		t.Fatalf("IsTokenRevoked(token-a): %v", err)
	}
	if revoked {
		t.Errorf("受保护禁用被回滚，token-a 不应被撤销")
	}
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// testD01G03DeleteLastSuperAdminProtected verifies the delete path: deleting
// the only enabled super-admin is refused and rolled back, so the row survives,
// the identity gate still passes and the count stays 1.
func testD01G03DeleteLastSuperAdminProtected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "only-super", "a-secret")
	f.login(t, a, "token-a")

	if err := f.u.Delete(ctx, a); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("Delete(last) err = %v, want ErrLastSuperAdmin", err)
	}
	if !rowExists(t, f.db, a) {
		t.Fatal("受保护的删除回滚后目标应仍存在")
	}
	if err := f.u.CheckEnabled(ctx, a); err != nil {
		t.Errorf("受保护删除后 CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// testD01G03DemoteLastSuperAdminProtected verifies the demote path: reassigning
// the only enabled super-admin's role is refused and rolled back, so the role
// stays 888 and the count stays 1.
func testD01G03DemoteLastSuperAdminProtected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "only-super", "a-secret")

	if err := f.u.Demote(ctx, a, 9528); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("Demote(last) err = %v, want ErrLastSuperAdmin", err)
	}
	if got := rowAuthority(t, f.db, a); got != superadmin.SuperAdminAuthorityID {
		t.Fatalf("受保护的降级回滚后 authority_id = %d, want %d", got, superadmin.SuperAdminAuthorityID)
	}
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// testD01G03ConcurrentDisableLeavesOneSuperAdmin is the composition-level
// concurrency counter-example for 01-admin G3, combining the guard with the
// identity gate: two enabled super-admins A and B each disabling themselves in
// parallel must leave exactly one enabled super-admin — one disable succeeds,
// the other is refused with ErrLastSuperAdmin and rolled back; the survivor's
// identity stays valid while the disabled account is rejected.
func testD01G03ConcurrentDisableLeavesOneSuperAdmin(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "super-a", "a-secret")
	b := f.seedSuper(t, "super-b", "b-secret")
	f.login(t, a, "token-a")
	f.login(t, b, "token-b")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = f.u.Disable(ctx, a) }()
	go func() { defer wg.Done(); errs[1] = f.u.Disable(ctx, b) }()
	wg.Wait()

	var ok, protected int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, superadmin.ErrLastSuperAdmin):
			protected++
		default:
			t.Fatalf("并发禁用返回意外错误: %v", err)
		}
	}
	if ok != 1 || protected != 1 {
		t.Fatalf("并发禁用期望 1 成功 + 1 保护，实际成功 %d、保护 %d（errs=%v）", ok, protected, errs)
	}

	n, err := f.u.CountEnabledSuperAdmins(ctx)
	if err != nil {
		t.Fatalf("CountEnabledSuperAdmins(): %v", err)
	}
	if n != 1 {
		t.Fatalf("并发禁用后启用超管数 = %d, want 1", n)
	}

	// 联调断言：幸存者的身份仍有效，被禁用者立即被身份门禁拒绝。
	survivor, disabled := a, b
	if rowEnable(t, f.db, a) == superadmin.EnableFrozen {
		survivor, disabled = b, a
	}
	if err := f.u.CheckEnabled(ctx, survivor); err != nil {
		t.Errorf("幸存超管 CheckEnabled = %v, want nil", err)
	}
	if err := f.u.CheckEnabled(ctx, disabled); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("被禁用超管 CheckEnabled = %v, want ErrAdminDisabled", err)
	}
}

// testD01N01DisableNonLastRevokesIdentity verifies the disable-identity chain
// (01-admin C): disabling a non-last super-admin succeeds, and the disabled
// account is immediately rejected by the identity gate while the other enabled
// super-admin stays valid and the count drops to 1.
func testD01N01DisableNonLastRevokesIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "super-a", "a-secret")
	b := f.seedSuper(t, "super-b", "b-secret")
	f.login(t, a, "token-a")
	f.login(t, b, "token-b")

	if err := f.u.Disable(ctx, b); err != nil {
		t.Fatalf("Disable(non-last) err = %v, want nil", err)
	}
	if got := rowEnable(t, f.db, b); got != superadmin.EnableFrozen {
		t.Fatalf("禁用后 enable = %d, want %d", got, superadmin.EnableFrozen)
	}
	if err := f.u.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("禁用后 CheckEnabled(B) = %v, want ErrAdminDisabled", err)
	}
	if err := f.u.CheckEnabled(ctx, a); err != nil {
		t.Errorf("未禁用超管 CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// testD01N01DisableDoesNotRevokeToken verifies the v11 semantics that
// disabling an account does NOT proactively revoke its already-issued tokens
// (01-admin C「禁用不需主动失效 token」): the token stays off the blacklist,
// and the identity gate re-reads enable to refuse the account.
func testD01N01DisableDoesNotRevokeToken(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "super-a", "a-secret")
	b := f.seedSuper(t, "super-b", "b-secret")
	f.login(t, a, "token-a")
	f.login(t, b, "token-b")

	if err := f.u.Disable(ctx, b); err != nil {
		t.Fatalf("Disable(non-last) err = %v, want nil", err)
	}

	revoked, err := f.u.IsTokenRevoked(ctx, "token-b")
	if err != nil {
		t.Fatalf("IsTokenRevoked(token-b): %v", err)
	}
	if revoked {
		t.Errorf("禁用不应主动把旧 token 写入黑名单")
	}
	if err := f.u.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("禁用后 CheckEnabled(B) = %v, want ErrAdminDisabled", err)
	}
	// 反向索引也未清空（禁用不撤销，故不删索引）。
	if members, _ := f.index.Members(ctx, b); len(members) != 1 || members[0] != "token-b" {
		t.Errorf("禁用不应清空反向索引，残留 %v", members)
	}
}

// testD01N01NonSuperAdminMutationsNotProtected verifies the first branch of
// the v11 guard decision (01-admin C「目标不在锁定集合→放行」): a non-super
// admin (authority_id != 888) is not inside the locked enabled-super-admin
// set, so disable/delete/demote all proceed without triggering
// ErrLastSuperAdmin. The composition still routes the disabled account through
// the identity gate (停用后立即拒绝) while the surviving super-admin stays
// valid and the enabled-super-admin count stays 1.
func testD01N01NonSuperAdminMutationsNotProtected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	super := f.seedSuper(t, "super", "s-secret")
	toDisable := f.seed(t, "regular-disable", "d-secret", superadmin.EnableNormal, 9528)
	toDelete := f.seed(t, "regular-delete", "x-secret", superadmin.EnableNormal, 9528)
	toDemote := f.seed(t, "regular-demote", "m-secret", superadmin.EnableNormal, 9528)
	f.login(t, super, "token-super")
	f.login(t, toDisable, "token-disable")

	// 停用非超管：守卫放行（目标不在锁定集合），身份门禁立即拒绝。
	if err := f.u.Disable(ctx, toDisable); err != nil {
		t.Fatalf("Disable(non-super) err = %v, want nil", err)
	}
	if got := rowEnable(t, f.db, toDisable); got != superadmin.EnableFrozen {
		t.Fatalf("非超管停用后 enable = %d, want %d", got, superadmin.EnableFrozen)
	}
	if err := f.u.CheckEnabled(ctx, toDisable); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("非超管停用后 CheckEnabled = %v, want ErrAdminDisabled", err)
	}
	if err := f.u.CheckEnabled(ctx, super); err != nil {
		t.Errorf("幸存超管 CheckEnabled = %v, want nil", err)
	}

	// 删除非超管：守卫放行，软删除后身份门禁报 ErrUserNotFound。
	if err := f.u.Delete(ctx, toDelete); err != nil {
		t.Fatalf("Delete(non-super) err = %v, want nil", err)
	}
	if rowExists(t, f.db, toDelete) {
		t.Fatal("非超管删除后应不可见（软删除）")
	}
	if err := f.u.CheckEnabled(ctx, toDelete); !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("非超管删除后 CheckEnabled = %v, want ErrUserNotFound", err)
	}

	// 降级非超管：守卫放行，authority_id 更新为普通角色。
	if err := f.u.Demote(ctx, toDemote, 8888); err != nil {
		t.Fatalf("Demote(non-super) err = %v, want nil", err)
	}
	if got := rowAuthority(t, f.db, toDemote); got != 8888 {
		t.Fatalf("非超管降级后 authority_id = %d, want 8888", got)
	}

	// 全程启用超管数不变，仍为 1。
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// testD01N01MutateNonexistentUserReturnsNotFound verifies the ErrUserNotFound
// failure path through the composition slice for all three mutation entry
// points (disable/delete/demote): targeting an id that does not exist leaves
// the store unchanged and does not disturb the survivor invariant.
func testD01N01MutateNonexistentUserReturnsNotFound(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSuper(t, "only-super", "s-secret")

	if err := f.u.Disable(ctx, 9999); !errors.Is(err, superadmin.ErrUserNotFound) {
		t.Fatalf("Disable(nonexistent) err = %v, want ErrUserNotFound", err)
	}
	if err := f.u.Delete(ctx, 9999); !errors.Is(err, superadmin.ErrUserNotFound) {
		t.Fatalf("Delete(nonexistent) err = %v, want ErrUserNotFound", err)
	}
	if err := f.u.Demote(ctx, 9999, 8888); !errors.Is(err, superadmin.ErrUserNotFound) {
		t.Fatalf("Demote(nonexistent) err = %v, want ErrUserNotFound", err)
	}
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// testD01N01DeleteNonLastRejectsIdentity verifies that deleting a non-last
// super-admin succeeds, the row disappears (GVA soft delete), the identity
// gate reports ErrUserNotFound for the deleted account, and the surviving
// enabled super-admin stays valid with the count at 1.
func testD01N01DeleteNonLastRejectsIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "super-a", "a-secret")
	b := f.seedSuper(t, "super-b", "b-secret")
	f.login(t, a, "token-a")
	f.login(t, b, "token-b")

	if err := f.u.Delete(ctx, b); err != nil {
		t.Fatalf("Delete(non-last) err = %v, want nil", err)
	}
	if rowExists(t, f.db, b) {
		t.Fatal("删除后目标应不可见（软删除）")
	}
	if err := f.u.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("删除后 CheckEnabled(B) = %v, want ErrUserNotFound", err)
	}
	if err := f.u.CheckEnabled(ctx, a); err != nil {
		t.Errorf("幸存超管 CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.u.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}
