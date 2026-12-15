// Package t03 is the wave-6 cross-package / cross-module verification of the
// read-only integration slice server/integration/cmsusers (01-admin 末位超管
// 保护与停用身份门禁联调). It does not modify cmsusers; it consumes its
// exported surface from a different package and wires it together with the
// real authorization slice server/integration/cmsgrant into the single
// mutation flow a v11 admin-CRUD handler performs.
//
// v11 handler order being verified (01-admin.md A6 硬要求 1/5, C):
//
//	admin_target_exceeds_self (cmsgrant.Manage, 403)
//	  → admin_last_super_admin_protected (superadmin guard, 422)
//	  → 停用后旧身份即时拒绝 (cmsusers.Users.CheckEnabled 现查 enable，禁用不
//	    主动撤销 token)
//
// The existing cmsusers white-box test (package cmsusers) covers the guard +
// identity composition in isolation; cmsgrant's test covers authorization +
// guard without the identity gate. This package is the one place that composes
// both real slices over one synthetic store and asserts the full chain in
// v11 order. No rule is re-modeled and no implementation is fabricated: only
// synthetic SQLite data, the two existing slices and the in-memory identity
// stand-ins are used.
package t03

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsgrant"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// limitedRoleID is a non-super role seeded with admin.read + admin.update
	// (enough to PUT /admin/admins/:id but not to touch a super-admin target).
	limitedRoleID = 9528
	// plainRoleID is a non-super role used as a demotion target role.
	plainRoleID = 9527
)

// fixture aggregates the two real slices under test plus the shared isolated
// SQLite store and the identity reverse-index / revocation-cache stand-ins.
type fixture struct {
	db     *gorm.DB
	users  *cmsusers.Users
	manage *cmsgrant.Manage
	index  *identity.MapIndex
	cache  *identity.MapCache
}

// ruleResolver reads a role's permission set from the real casbin_rule table
// (GVA's Casbin storage: v0=role id, v1=path, v2=method), bridging to
// permissions.FromCasbinInfos exactly as production wiring would through
// system.CasbinServiceApp.GetPolicyPathByAuthorityId.
type ruleResolver struct{ db *gorm.DB }

func (r ruleResolver) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
	type row struct {
		V1 string
		V2 string
	}
	var rows []row
	if err := r.db.WithContext(ctx).Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	infos := make([]request.CasbinInfo, 0, len(rows))
	for _, rw := range rows {
		infos = append(infos, request.CasbinInfo{Path: rw.V1, Method: rw.V2})
	}
	return permissions.FromCasbinInfos(infos), nil
}

// newFixture opens a temp-file SQLite DB and wires the two real slices onto it.
// `_txlock=immediate` acquires the write lock at BEGIN (SQLite's closest
// analogue to MySQL's FOR UPDATE) and busy_timeout makes concurrent
// transactions wait instead of failing. All data is synthetic; the file lives
// in t.TempDir() and is removed automatically.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t03.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		`CREATE TABLE casbin_rule (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ptype TEXT,
			v0 TEXT,
			v1 TEXT,
			v2 TEXT,
			v3 TEXT,
			v4 TEXT,
			v5 TEXT
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}
	index := identity.NewMapIndex()
	cache := identity.NewMapCache()
	return &fixture{
		db:     db,
		users:  cmsusers.New(db, index, cache),
		manage: cmsgrant.New(db, cat, ruleResolver{db: db}),
		index:  index,
		cache:  cache,
	}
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

// seedRules writes raw Casbin `p` rules ([roleID, path, method]).
func (f *fixture) seedRules(t *testing.T, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if len(r) != 3 {
			t.Fatalf("bad casbin rule: %v", r)
		}
		if err := f.db.Exec(
			`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`,
			r[0], r[1], r[2],
		).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

// seedSuperRole seeds role 888 with the Wildcard action (the v11 "*" marker).
func (f *fixture) seedSuperRole(t *testing.T) {
	t.Helper()
	f.seedRules(t, permissions.NewSet(permissions.Wildcard).
		ToCasbinRules(strconv.FormatUint(uint64(superadmin.SuperAdminAuthorityID), 10)))
}

// seedRole seeds a non-super role with the given catalog points via the real
// catalog Resolve + Set.ToCasbinRules bridge.
func (f *fixture) seedRole(t *testing.T, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	f.seedRules(t, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

// login simulates a successful login by registering a token on the identity
// reverse index through the cmsusers exported surface (real JWT issuance stays
// with the GVA login chain — 待联调).
func (f *fixture) login(t *testing.T, userID uint, token string) {
	t.Helper()
	if err := f.users.RecordIssuedToken(context.Background(), userID, token, time.Hour); err != nil {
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

func rowExists(t *testing.T, db *gorm.DB, id uint) bool {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT count(*) FROM sys_users WHERE id = ? AND deleted_at IS NULL`, id).Scan(&n).Error; err != nil {
		t.Fatalf("rowExists(%d): %v", id, err)
	}
	return n > 0
}

// TestDisableChainAuthorizationThenGuardThenIdentity composes the two real
// slices into the v11 PUT /admin/admins/{id}/status (status:0) handler flow
// and asserts the full ordering: target-subset authorization first, then the
// last-super guard, then the disable identity gate.
func TestDisableChainAuthorizationThenGuardThenIdentity(t *testing.T) {
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}

	t.Run("authorization_precedes_guard", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		f.seedSuperRole(t)
		f.seedRole(t, cat, limitedRoleID, "admin.read", "admin.update")
		actor := f.seed(t, "limited", "a-secret", superadmin.EnableNormal, limitedRoleID)
		target := f.seedSuper(t, "super-target", "t-secret")
		f.login(t, target, "token-t")

		// 越权禁用：非超管对超管目标，target-subset 必须先于守卫触发。
		err := f.manage.SetEnable(ctx, actor, target, superadmin.EnableFrozen)
		if code := permissions.ViolationCode(err); code != permissions.CodeTargetExceedsSelf {
			t.Fatalf("SetEnable(limited→super) code = %q, want %q (err=%v)", code, permissions.CodeTargetExceedsSelf, err)
		}
		if got := rowEnable(t, f.db, target); got != superadmin.EnableNormal {
			t.Fatalf("越权禁用必须被拒绝，enable = %d, want %d", got, superadmin.EnableNormal)
		}
		// 身份门禁与未变更状态一致：目标仍有效。
		if err := f.users.CheckEnabled(ctx, target); err != nil {
			t.Errorf("越权禁用后 CheckEnabled(target) = %v, want nil", err)
		}
		if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
			t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1（守卫不得运行）", n, err)
		}
	})

	t.Run("super_disables_non_last_then_identity_rejected", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		f.seedSuperRole(t)
		a := f.seedSuper(t, "super-a", "a-secret")
		b := f.seedSuper(t, "super-b", "b-secret")
		f.login(t, a, "token-a")
		f.login(t, b, "token-b")

		if err := f.manage.SetEnable(ctx, a, b, superadmin.EnableFrozen); err != nil {
			t.Fatalf("SetEnable(A→B, frozen) err = %v, want nil", err)
		}
		if got := rowEnable(t, f.db, b); got != superadmin.EnableFrozen {
			t.Fatalf("禁用后 enable = %d, want %d", got, superadmin.EnableFrozen)
		}
		// 停用联调：被禁用者身份即时拒绝，未禁用超管仍有效。
		if err := f.users.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrAdminDisabled) {
			t.Errorf("禁用后 CheckEnabled(B) = %v, want ErrAdminDisabled", err)
		}
		if err := f.users.CheckEnabled(ctx, a); err != nil {
			t.Errorf("未禁用超管 CheckEnabled(A) = %v, want nil", err)
		}
		// 禁用不主动撤销 token（v11「禁用不需主动失效 token」）。
		if revoked, err := f.users.IsTokenRevoked(ctx, "token-b"); err != nil || revoked {
			t.Errorf("禁用不应主动撤销 token-b（revoked=%v, err=%v）", revoked, err)
		}
		if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
			t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
		}
	})

	t.Run("last_super_self_disable_protected_identity_intact", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		f.seedSuperRole(t)
		a := f.seedSuper(t, "only-super", "a-secret")
		f.login(t, a, "token-a")

		if err := f.manage.SetEnable(ctx, a, a, superadmin.EnableFrozen); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
			t.Fatalf("SetEnable(last, frozen) err = %v, want ErrLastSuperAdmin", err)
		}
		if got := rowEnable(t, f.db, a); got != superadmin.EnableNormal {
			t.Fatalf("受保护禁用回滚后 enable = %d, want %d", got, superadmin.EnableNormal)
		}
		if err := f.users.CheckEnabled(ctx, a); err != nil {
			t.Errorf("受保护禁用后 CheckEnabled(A) = %v, want nil", err)
		}
		if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
			t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
		}
	})
}

// TestDeleteChainGuardThenIdentity composes the two slices into the v11
// DELETE /admin/admins/{id} flow: target-subset authorization first, then the
// last-super guard, then the deleted account's identity gate reports
// ErrUserNotFound.
func TestDeleteChainGuardThenIdentity(t *testing.T) {
	t.Run("super_deletes_non_last_then_identity_not_found", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		f.seedSuperRole(t)
		a := f.seedSuper(t, "super-a", "a-secret")
		b := f.seedSuper(t, "super-b", "b-secret")
		f.login(t, a, "token-a")
		f.login(t, b, "token-b")

		if err := f.manage.Delete(ctx, a, b); err != nil {
			t.Fatalf("Delete(A→B) err = %v, want nil", err)
		}
		if rowExists(t, f.db, b) {
			t.Fatal("删除后目标应不可见（软删除）")
		}
		if err := f.users.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrUserNotFound) {
			t.Errorf("删除后 CheckEnabled(B) = %v, want ErrUserNotFound", err)
		}
		if err := f.users.CheckEnabled(ctx, a); err != nil {
			t.Errorf("幸存超管 CheckEnabled(A) = %v, want nil", err)
		}
		if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
			t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
		}
	})

	t.Run("last_super_self_delete_protected_identity_intact", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		f.seedSuperRole(t)
		a := f.seedSuper(t, "only-super", "a-secret")
		f.login(t, a, "token-a")

		if err := f.manage.Delete(ctx, a, a); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
			t.Fatalf("Delete(last) err = %v, want ErrLastSuperAdmin", err)
		}
		if !rowExists(t, f.db, a) {
			t.Fatal("受保护删除回滚后目标应仍存在")
		}
		if err := f.users.CheckEnabled(ctx, a); err != nil {
			t.Errorf("受保护删除后 CheckEnabled(A) = %v, want nil", err)
		}
		if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
			t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
		}
	})
}

// TestDemoteChainGuardThenIdentity composes the two slices into the v11 "改
// auth 导致降级" path: reassigning the last enabled super-admin's role is
// refused and rolled back, so the identity gate keeps passing.
func TestDemoteChainGuardThenIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSuperRole(t)
	a := f.seedSuper(t, "only-super", "a-secret")
	f.login(t, a, "token-a")

	if err := f.manage.SetAuthority(ctx, a, a, plainRoleID); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("SetAuthority(last, %d) err = %v, want ErrLastSuperAdmin", plainRoleID, err)
	}
	if err := f.users.CheckEnabled(ctx, a); err != nil {
		t.Errorf("受保护降级后 CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}

// TestConcurrentDisableChainLeavesOneSuperAdmin is the cross-module
// concurrency counter-example: two enabled super-admins each disabling
// themselves through the authorization slice in parallel must leave exactly
// one enabled super-admin, and the identity gate must agree — the survivor is
// valid, the disabled account is rejected. This is the composition-level
// counterpart of 01-admin G3, closing the loop between the guard and the
// identity gate that the single-slice tests leave open.
func TestConcurrentDisableChainLeavesOneSuperAdmin(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSuperRole(t)
	a := f.seedSuper(t, "super-a", "a-secret")
	b := f.seedSuper(t, "super-b", "b-secret")
	f.login(t, a, "token-a")
	f.login(t, b, "token-b")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = f.manage.SetEnable(ctx, a, a, superadmin.EnableFrozen) }()
	go func() { defer wg.Done(); errs[1] = f.manage.SetEnable(ctx, b, b, superadmin.EnableFrozen) }()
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
	if n, err := f.users.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("并发禁用后启用超管数 = %d, %v; want 1", n, err)
	}

	// 停用联调：幸存者身份有效，被禁用者被身份门禁拒绝。
	survivor, disabled := a, b
	if rowEnable(t, f.db, a) == superadmin.EnableFrozen {
		survivor, disabled = b, a
	}
	if err := f.users.CheckEnabled(ctx, survivor); err != nil {
		t.Errorf("幸存超管 CheckEnabled = %v, want nil", err)
	}
	if err := f.users.CheckEnabled(ctx, disabled); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("被禁用超管 CheckEnabled = %v, want ErrAdminDisabled", err)
	}
}
