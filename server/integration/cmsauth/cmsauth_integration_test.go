// Package cmsauth_test 提供 D01「管理员身份与停用保护」的跨包集成测试。
//
// 它组合两个已实现的服务包，在共享的 GVA sys_users 数据上验证二者衔接语义：
//
//   - identity（server/service/cmsadmin/identity）：后台管理员的身份门禁——
//     登录后登记 token、改密后旧 token 全量失效、CheckEnabled 现查 enable
//     拒绝已禁用账号（禁用不主动撤销 token）。
//   - superadmin（server/service/cmsadmin/superadmin）：末位启用超管保护——
//     delete / disable / demote 三条路径在同一事务内判定并回滚，保证至少
//     剩一个启用超管（authority_id == 888 且 enable == 1）。
//
// 这里只做服务层契约级集成（无 HTTP 接线）：用隔离 SQLite + 合成数据，
// 不改任何服务、公共文件、注册表或依赖。真实登录签发 JWT 后调用
// identity.RecordIssuedToken、鉴权中间件调用 CheckEnabled/IsTokenRevoked
// 属后续接线，见包注释与简报「待联调」清单。
package cmsauth_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture 聚合两个被测服务与共享的隔离 SQLite 数据库，以及 identity 的反向索引/进程缓存。
type fixture struct {
	db    *gorm.DB
	ident *identity.Service
	sa    *superadmin.Service
	index *identity.MapIndex
	cache *identity.MapCache
}

// newFixture 打开临时文件 SQLite，并只建两个服务触及的列（sys_users + jwt_blacklists）。
// `_txlock=immediate` 让每笔事务在 BEGIN 时取得写锁（SQLite 下最接近 MySQL 行锁的近似），
// busy_timeout 让并发事务等待而非立刻失败。全部数据合成，文件在 t.TempDir 内自动回收。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cmsauth.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	index := identity.NewMapIndex()
	cache := identity.NewMapCache()
	return &fixture{
		db:    db,
		ident: identity.New(db, index, cache),
		sa:    superadmin.New(db),
		index: index,
		cache: cache,
	}
}

// seedSuper 插入一个启用超管（enable=1、authority_id=888），密码用 bcrypt 存储。
func (f *fixture) seedSuper(t *testing.T, username, password string) uint {
	t.Helper()
	now := time.Now()
	if err := f.db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, utils.BcryptHash(password),
		superadmin.EnableNormal, superadmin.SuperAdminAuthorityID,
	).Error; err != nil {
		t.Fatalf("seed super %s: %v", username, err)
	}
	var id uint
	if err := f.db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

// seedRegular 插入一个普通角色用户（非超管），用于反例对照。
func (f *fixture) seedRegular(t *testing.T, username, password string, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := f.db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, utils.BcryptHash(password),
		superadmin.EnableNormal, authorityID,
	).Error; err != nil {
		t.Fatalf("seed regular %s: %v", username, err)
	}
	var id uint
	if err := f.db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

// login 模拟登录成功后登记 token（真实 JWT 签发由 GVA 登录链完成，此处只登记契约所需 token）。
func (f *fixture) login(t *testing.T, userID uint, token string) {
	t.Helper()
	if err := f.ident.RecordIssuedToken(context.Background(), userID, token, time.Hour); err != nil {
		t.Fatalf("RecordIssuedToken(%d, %s): %v", userID, token, err)
	}
}

func TestDisableNonLastSuperAdminRevokesIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "super-a", "a-secret")
	b := f.seedSuper(t, "super-b", "b-secret")
	f.login(t, a, "token-a")
	f.login(t, b, "token-b")

	// 禁用 B（还剩 A 启用超管）→ 保护放行。
	if err := f.sa.SetEnable(ctx, b, superadmin.EnableFrozen); err != nil {
		t.Fatalf("SetEnable(B, frozen) err = %v, want nil", err)
	}

	// B 的旧身份被身份门禁拒绝（CheckEnabled 现查 enable）。
	if err := f.ident.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("禁用后 CheckEnabled(B) = %v, want ErrAdminDisabled", err)
	}
	// 禁用不主动撤销 token：token-b 不在黑名单，但门禁已拒绝。
	revoked, err := f.ident.IsTokenRevoked(ctx, "token-b")
	if err != nil {
		t.Fatalf("IsTokenRevoked(token-b): %v", err)
	}
	if revoked {
		t.Errorf("禁用不应主动把旧 token 写入黑名单")
	}
	// A 仍是启用超管，身份有效。
	if err := f.ident.CheckEnabled(ctx, a); err != nil {
		t.Errorf("未禁用超管 CheckEnabled(A) = %v, want nil", err)
	}
	// 超管计数回到 1。
	if n, err := f.sa.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestDisableLastSuperAdminProtectedKeepsIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "only-super", "a-secret")
	f.login(t, a, "token-a")

	// 末位启用超管禁用被保护：返回 ErrLastSuperAdmin 并回滚。
	if err := f.sa.SetEnable(ctx, a, superadmin.EnableFrozen); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("SetEnable(last, frozen) err = %v, want ErrLastSuperAdmin", err)
	}

	// 保护生效：身份仍有效、token 未被撤销、计数仍为 1。
	if err := f.ident.CheckEnabled(ctx, a); err != nil {
		t.Errorf("受保护禁用后 CheckEnabled(A) = %v, want nil", err)
	}
	revoked, err := f.ident.IsTokenRevoked(ctx, "token-a")
	if err != nil {
		t.Fatalf("IsTokenRevoked(token-a): %v", err)
	}
	if revoked {
		t.Errorf("受保护禁用被回滚，token-a 不应被撤销")
	}
	if n, err := f.sa.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestDeleteLastSuperAdminProtectedAcrossServices(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "only-super", "a-secret")
	f.login(t, a, "token-a")

	// 删除末位启用超管被保护。
	if err := f.sa.Delete(ctx, a); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("Delete(last) err = %v, want ErrLastSuperAdmin", err)
	}
	// 身份门禁与超管计数保持一致：仍可用、仍剩 1 个启用超管。
	if err := f.ident.CheckEnabled(ctx, a); err != nil {
		t.Errorf("受保护删除后 CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.sa.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestDemoteLastSuperAdminProtectedAcrossServices(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "only-super", "a-secret")
	f.login(t, a, "token-a")

	// 降级末位启用超管（authority_id 从 888 改到普通角色）被保护。
	if err := f.sa.SetAuthority(ctx, a, 9528); !errors.Is(err, superadmin.ErrLastSuperAdmin) {
		t.Fatalf("SetAuthority(last, 9528) err = %v, want ErrLastSuperAdmin", err)
	}
	if err := f.ident.CheckEnabled(ctx, a); err != nil {
		t.Errorf("受保护降级后 CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.sa.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1", n, err)
	}
}

func TestChangePasswordInvalidatesTokensThenReLoginRestoresIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.seedSuper(t, "super-a", "old-secret")
	f.login(t, a, "token-1")
	f.login(t, a, "token-2")

	// 改密成功：旧 token 全部失效、反向索引清空。
	if err := f.ident.ChangePassword(ctx, a, "old-secret", "new-secret"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	for _, token := range []string{"token-1", "token-2"} {
		revoked, err := f.ident.IsTokenRevoked(ctx, token)
		if err != nil {
			t.Fatalf("IsTokenRevoked(%s): %v", token, err)
		}
		if !revoked {
			t.Errorf("改密后 token %s 仍有效，want revoked", token)
		}
	}
	if members, _ := f.index.Members(ctx, a); len(members) != 0 {
		t.Errorf("改密后反向索引未清空，残留 %v", members)
	}

	// 改密不改变 enable：身份门禁仍通过（只是旧授权失效，需重新登录）。
	if err := f.ident.CheckEnabled(ctx, a); err != nil {
		t.Errorf("改密后 CheckEnabled(A) = %v, want nil", err)
	}

	// 重新登录签发新 token：身份恢复可用，新 token 不在黑名单。
	f.login(t, a, "token-new")
	if err := f.ident.CheckEnabled(ctx, a); err != nil {
		t.Errorf("重新登录后 CheckEnabled(A) = %v, want nil", err)
	}
	revoked, err := f.ident.IsTokenRevoked(ctx, "token-new")
	if err != nil {
		t.Fatalf("IsTokenRevoked(token-new): %v", err)
	}
	if revoked {
		t.Errorf("重新登录的新 token 不应被撤销")
	}
}

// TestDisableRegularUserDoesNotTouchSuperAdminCount 反例：禁用普通用户不触发超管保护，
// 也不影响超管计数；身份门禁仅按 enable 拒绝该普通用户自身。
func TestDisableRegularUserDoesNotTouchSuperAdminCount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedSuper(t, "super-a", "a-secret")
	regular := f.seedRegular(t, "regular", "r-secret", 9528)
	f.login(t, regular, "token-r")

	if err := f.sa.SetEnable(ctx, regular, superadmin.EnableFrozen); err != nil {
		t.Fatalf("SetEnable(regular, frozen) err = %v, want nil", err)
	}
	if err := f.ident.CheckEnabled(ctx, regular); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("禁用普通用户后 CheckEnabled = %v, want ErrAdminDisabled", err)
	}
	if n, err := f.sa.Count(ctx); err != nil || n != 1 {
		t.Fatalf("Count() = %d, %v; want 1（超管计数不受普通用户禁用影响）", n, err)
	}
}
