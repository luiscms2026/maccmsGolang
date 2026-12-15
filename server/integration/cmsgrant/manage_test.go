package cmsgrant

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// limitedRoleID is a non-super role seeded with admin.read + admin.update.
	limitedRoleID = 9528
	// narrowRoleID is a non-super role seeded with admin.read only (a strict
	// subset of limitedRoleID), used as an in-scope mutation target.
	narrowRoleID = 9527
)

// ruleResolver reads role permission sets from the real casbin_rule table
// (GVA's Casbin storage format: v0=role id, v1=path, v2=method), bridging to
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

// newTestDB opens a temp-file SQLite database shared by multiple connections so
// concurrent transactions genuinely overlap. `_txlock=immediate` acquires the
// write lock at BEGIN (the closest SQLite analogue to MySQL row-level FOR
// UPDATE) and busy_timeout makes contenders wait instead of failing. All data
// is synthetic; the file lives in t.TempDir() and is removed automatically.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cmsgrant.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		// Only the columns superadmin.Service and this slice touch, mirroring
		// the sys_users shape (id, enable, authority_id) plus GVA soft-delete.
		`CREATE TABLE sys_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			username TEXT,
			enable INTEGER NOT NULL DEFAULT 1,
			authority_id INTEGER NOT NULL DEFAULT 888
		)`,
		// GVA's casbin_rule shape (v0=role, v1=path, v2=method).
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
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func newManage(t *testing.T) (*Manage, *gorm.DB, *permissions.Catalog) {
	t.Helper()
	db := newTestDB(t)
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}
	return New(db, cat, ruleResolver{db: db}), db, cat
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

func seedRules(t *testing.T, db *gorm.DB, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if len(r) != 3 {
			t.Fatalf("bad casbin rule: %v", r)
		}
		if err := db.Exec(
			`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`,
			r[0], r[1], r[2],
		).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

// seedSuperRole seeds role 888 with the Wildcard action (the v11 "*" marker).
func seedSuperRole(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedRules(t, db, permissions.NewSet(permissions.Wildcard).
		ToCasbinRules(strconv.FormatUint(uint64(superadmin.SuperAdminAuthorityID), 10)))
}

// seedRole seeds a non-super role with the given catalog points.
func seedRole(t *testing.T, db *gorm.DB, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	seedRules(t, db, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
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

// ——— 授权子集（grant/target/self subset）反例 ———

func TestCreateGrantEscalationRejected(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read", "admin.update")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)

	t.Run("grant wildcard", func(t *testing.T) {
		err := m.Create(ctx, actor, []string{"*"})
		if code := permissions.ViolationCode(err); code != permissions.CodeGrantExceedsSelf {
			t.Fatalf("Create(['*']) code = %q, want %q (err=%v)", code, permissions.CodeGrantExceedsSelf, err)
		}
	})

	t.Run("grant point beyond self", func(t *testing.T) {
		err := m.Create(ctx, actor, []string{"admin.delete"})
		if code := permissions.ViolationCode(err); code != permissions.CodeGrantExceedsSelf {
			t.Fatalf("Create(['admin.delete']) code = %q, want %q", code, permissions.CodeGrantExceedsSelf)
		}
	})

	t.Run("unknown point rejected", func(t *testing.T) {
		err := m.Create(ctx, actor, []string{"admin.nope"})
		if !errors.Is(err, permissions.ErrUnknownPoint) {
			t.Fatalf("Create(['admin.nope']) err = %v, want ErrUnknownPoint", err)
		}
	})
}

func TestCreateGrantSubsetAllowed(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read", "admin.update")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)

	for _, points := range [][]string{{"admin.read"}, {"admin.read", "admin.update"}, {}} {
		if err := m.Create(ctx, actor, points); err != nil {
			t.Fatalf("Create(%v) = %v, want nil", points, err)
		}
	}
}

func TestChangeAuthSelfForbidden(t *testing.T) {
	m, db, _ := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	super := seedUser(t, db, "only-super", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.ChangeAuth(ctx, super, super, []string{"admin.read"})
	if code := permissions.ViolationCode(err); code != permissions.CodeSelfAuthForbidden {
		t.Fatalf("ChangeAuth(self) code = %q, want %q (err=%v)", code, permissions.CodeSelfAuthForbidden, err)
	}
}

func TestChangeAuthTargetExceedsSelf(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)
	superTarget := seedUser(t, db, "super-target", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.ChangeAuth(ctx, actor, superTarget, []string{"admin.read"})
	if code := permissions.ViolationCode(err); code != permissions.CodeTargetExceedsSelf {
		t.Fatalf("ChangeAuth(super target) code = %q, want %q (err=%v)", code, permissions.CodeTargetExceedsSelf, err)
	}
}

func TestChangeAuthGrantEscalationRejected(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read", "admin.update")
	seedRole(t, db, cat, narrowRoleID, "admin.read")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)
	target := seedUser(t, db, "narrow", superadmin.EnableNormal, narrowRoleID)

	err := m.ChangeAuth(ctx, actor, target, []string{"admin.delete"})
	if code := permissions.ViolationCode(err); code != permissions.CodeGrantExceedsSelf {
		t.Fatalf("ChangeAuth(escalation) code = %q, want %q (err=%v)", code, permissions.CodeGrantExceedsSelf, err)
	}
}

// TestChangeAuthTargetBeforeGrant pins the v11 check order: when both
// admin_target_exceeds_self and admin_auth_grant_exceeds_self would fire, the
// target check must win (v11 update() checks target-subset before
// grant-subset).
func TestChangeAuthTargetBeforeGrant(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)
	superTarget := seedUser(t, db, "super-target", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.ChangeAuth(ctx, actor, superTarget, []string{"*"})
	if code := permissions.ViolationCode(err); code != permissions.CodeTargetExceedsSelf {
		t.Fatalf("ChangeAuth(super, ['*']) code = %q, want %q (target check must precede grant check)", code, permissions.CodeTargetExceedsSelf)
	}
}

// ——— 末位超管保护反例 ———

func TestSetEnableLastSuperAdminProtected(t *testing.T) {
	m, db, _ := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	super := seedUser(t, db, "only-super", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.SetEnable(ctx, super, super, superadmin.EnableFrozen)
	if !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("SetEnable() err = %v, want ErrLastSuperAdmin", err)
	}
	if got := rowEnable(t, db, super); got != superadmin.EnableNormal {
		t.Fatalf("受保护的禁用回滚后 enable = %d, want %d", got, superadmin.EnableNormal)
	}
}

func TestSetAuthorityLastSuperAdminProtected(t *testing.T) {
	m, db, _ := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	super := seedUser(t, db, "only-super", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.SetAuthority(ctx, super, super, limitedRoleID)
	if !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("SetAuthority() err = %v, want ErrLastSuperAdmin", err)
	}
	if got := rowAuthority(t, db, super); got != superadmin.SuperAdminAuthorityID {
		t.Fatalf("受保护的降级回滚后 authority_id = %d, want %d", got, superadmin.SuperAdminAuthorityID)
	}
}

func TestDeleteSuperBySuperAllowed(t *testing.T) {
	m, db, _ := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	a := seedUser(t, db, "super-a", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)
	b := seedUser(t, db, "super-b", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	if err := m.Delete(ctx, a, b); err != nil {
		t.Fatalf("Delete() err = %v, want nil", err)
	}
	n, err := m.CountEnabledSuperAdmins(ctx)
	if err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
	if !rowExists(t, db, a) {
		t.Fatal("actor super-a 应存活")
	}
	if rowExists(t, db, b) {
		t.Fatal("目标 super-b 应已软删除")
	}
}

// TestConcurrentDisableLeavesOneSuperAdmin is the composition-level
// concurrency counter-example for 01-admin G3: two enabled super-admins A and
// B each disabling themselves in parallel must leave exactly one enabled
// super-admin — one disable succeeds, the other is refused with
// ErrLastSuperAdmin and rolled back. Disable-self (v11 updateStatus) has no
// self-forbidden rule, so both requests reach the guard; the guard's row lock
// serializes them and the survivor invariant holds. (Delete is not used here:
// with a super-admin actor the actor always survives a non-self delete, so the
// deterministic last-super failure is the self-disable path.)
func TestConcurrentDisableLeavesOneSuperAdmin(t *testing.T) {
	m, db, _ := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	a := seedUser(t, db, "super-a", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)
	b := seedUser(t, db, "super-b", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = m.SetEnable(ctx, a, a, superadmin.EnableFrozen) }()
	go func() { defer wg.Done(); errs[1] = m.SetEnable(ctx, b, b, superadmin.EnableFrozen) }()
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
	n, err := m.CountEnabledSuperAdmins(ctx)
	if err != nil {
		t.Fatalf("CountEnabledSuperAdmins(): %v", err)
	}
	if n != 1 {
		t.Fatalf("并发禁用后启用超管数 = %d, want 1", n)
	}
}

func TestDeleteSuperTargetByNonSuperRejected(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read", "admin.update")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)
	superTarget := seedUser(t, db, "super-target", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.Delete(ctx, actor, superTarget)
	if code := permissions.ViolationCode(err); code != permissions.CodeTargetExceedsSelf {
		t.Fatalf("Delete(super target) code = %q, want %q (target-subset must precede the guard)", code, permissions.CodeTargetExceedsSelf)
	}
	n, err := m.CountEnabledSuperAdmins(ctx)
	if err != nil || n != 1 {
		t.Fatalf("CountEnabledSuperAdmins() = %d, %v; want 1 (guard must not have run)", n, err)
	}
}

func TestSetEnableSuperTargetByNonSuperRejected(t *testing.T) {
	m, db, cat := newManage(t)
	ctx := context.Background()
	seedSuperRole(t, db)
	seedRole(t, db, cat, limitedRoleID, "admin.read", "admin.update")
	actor := seedUser(t, db, "limited", superadmin.EnableNormal, limitedRoleID)
	superTarget := seedUser(t, db, "super-target", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	err := m.SetEnable(ctx, actor, superTarget, superadmin.EnableFrozen)
	if code := permissions.ViolationCode(err); code != permissions.CodeTargetExceedsSelf {
		t.Fatalf("SetEnable(super target) code = %q, want %q (target-subset must precede the guard)", code, permissions.CodeTargetExceedsSelf)
	}
	if got := rowEnable(t, db, superTarget); got != superadmin.EnableNormal {
		t.Fatalf("越权禁用必须被拒绝，enable = %d, want %d", got, superadmin.EnableNormal)
	}
}
