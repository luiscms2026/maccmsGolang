package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestService 构造使用内存 SQLite + 内存索引/缓存的 Service，仅合成数据。
func newTestService(t *testing.T) (*Service, *gorm.DB, *MapIndex, *MapCache) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// 单连接保持内存库存活，避免连接池各自持独立内存库。
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	// 仅建本服务触及的列，避免迁移 GVA 全部关联表。
	stmts := []string{
		`CREATE TABLE sys_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			username TEXT,
			password TEXT,
			enable INTEGER DEFAULT 1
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
	index := NewMapIndex()
	cache := NewMapCache()
	return New(db, index, cache), db, index, cache
}

func seedUser(t *testing.T, db *gorm.DB, username, password string) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password) VALUES (?, ?, NULL, ?, ?)`,
		now, now, username, utils.BcryptHash(password),
	).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

func currentHash(t *testing.T, db *gorm.DB, userID uint) string {
	t.Helper()
	var pwd string
	if err := db.Raw(`SELECT password FROM sys_users WHERE id = ?`, userID).Scan(&pwd).Error; err != nil {
		t.Fatalf("read hash: %v", err)
	}
	return pwd
}

func TestChangePasswordInvalidatesOldTokens(t *testing.T) {
	svc, db, index, cache := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "old-secret")

	// 模拟登录成功签发两个 token（两设备）。
	if err := svc.RecordIssuedToken(ctx, uid, "token-a", time.Hour); err != nil {
		t.Fatalf("record token-a: %v", err)
	}
	if err := svc.RecordIssuedToken(ctx, uid, "token-b", time.Hour); err != nil {
		t.Fatalf("record token-b: %v", err)
	}

	if err := svc.ChangePassword(ctx, uid, "old-secret", "new-secret"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}

	// 密码已切换：旧口令不再匹配，新口令匹配。
	hash := currentHash(t, db, uid)
	if utils.BcryptCheck("old-secret", hash) {
		t.Errorf("旧密码仍可校验通过，预期失败")
	}
	if !utils.BcryptCheck("new-secret", hash) {
		t.Errorf("新密码未能校验通过")
	}

	// 旧 token 全部失效。
	for _, token := range []string{"token-a", "token-b"} {
		revoked, err := svc.IsTokenRevoked(ctx, token)
		if err != nil {
			t.Fatalf("IsTokenRevoked(%s): %v", token, err)
		}
		if !revoked {
			t.Errorf("token %s 改密后仍有效，预期已撤销", token)
		}
		if !cache.Get(token) {
			t.Errorf("token %s 未加入进程缓存", token)
		}
	}

	// 反向索引已清空。
	members, _ := index.Members(ctx, uid)
	if len(members) != 0 {
		t.Errorf("反向索引未清空，残留 %v", members)
	}

	// 黑名单已持久化到 jwt_blacklists。
	var n int64
	if err := db.Model(&system.JwtBlacklist{}).Where("jwt IN ?", []string{"token-a", "token-b"}).Count(&n).Error; err != nil {
		t.Fatalf("count blacklist: %v", err)
	}
	if n != 2 {
		t.Errorf("jwt_blacklists 中预期 2 条，实际 %d", n)
	}
}

func TestChangePasswordWrongOldPasswordNoSideEffect(t *testing.T) {
	svc, db, index, _ := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "old-secret")

	if err := svc.RecordIssuedToken(ctx, uid, "token-a", time.Hour); err != nil {
		t.Fatalf("record token-a: %v", err)
	}

	err := svc.ChangePassword(ctx, uid, "wrong-old", "new-secret")
	if err == nil {
		t.Fatal("预期 ErrWrongPassword，实际 nil")
	}

	// 密码未改动。
	hash := currentHash(t, db, uid)
	if !utils.BcryptCheck("old-secret", hash) {
		t.Errorf("旧密码被错误改动")
	}

	// token 未被撤销。
	revoked, err := svc.IsTokenRevoked(ctx, "token-a")
	if err != nil {
		t.Fatalf("IsTokenRevoked: %v", err)
	}
	if revoked {
		t.Errorf("旧密码错误时不应撤销 token")
	}
	members, _ := index.Members(ctx, uid)
	if len(members) != 1 {
		t.Errorf("旧密码错误时反向索引不应被清空，实际 %v", members)
	}
}

func TestChangePasswordSamePasswordRejected(t *testing.T) {
	svc, db, _, _ := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "same-secret")

	if err := svc.ChangePassword(ctx, uid, "same-secret", "same-secret"); err == nil {
		t.Fatal("预期 ErrSamePassword，实际 nil")
	}
}

func TestChangePasswordWeakPasswordRejected(t *testing.T) {
	svc, db, _, _ := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "old-secret")

	if err := svc.ChangePassword(ctx, uid, "old-secret", ""); err == nil {
		t.Fatal("预期 ErrWeakPassword，实际 nil")
	}
}

func TestChangePasswordUserNotFound(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()
	// 不播种用户，直接改密不存在的 id。
	if err := svc.ChangePassword(ctx, 999, "old-secret", "new-secret"); err == nil {
		t.Fatal("预期 ErrUserNotFound，实际 nil")
	}
}

func TestInvalidateAllTokensNoTokens(t *testing.T) {
	svc, db, _, _ := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "old-secret")

	n, err := svc.InvalidateAllTokens(ctx, uid)
	if err != nil {
		t.Fatalf("InvalidateAllTokens: %v", err)
	}
	if n != 0 {
		t.Errorf("无 token 时应撤销 0 条，实际 %d", n)
	}
}

// TestChangePasswordBlacklistFailureRollsBackPassword 注入黑名单写入故障：
// 密码更新必须与 token 入黑名单同事务回滚，不能出现“密码已改但旧授权仍有效”。
func TestChangePasswordBlacklistFailureRollsBackPassword(t *testing.T) {
	svc, db, index, _ := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "old-secret")

	if err := svc.RecordIssuedToken(ctx, uid, "token-a", time.Hour); err != nil {
		t.Fatalf("record token-a: %v", err)
	}
	if err := db.Exec(`CREATE TRIGGER fail_blacklist_insert BEFORE INSERT ON jwt_blacklists BEGIN SELECT RAISE(ABORT, 'injected blacklist failure'); END`).Error; err != nil {
		t.Fatalf("create fault trigger: %v", err)
	}

	if err := svc.ChangePassword(ctx, uid, "old-secret", "new-secret"); err == nil {
		t.Fatal("预期黑名单写入失败返回错误，实际 nil")
	}

	hash := currentHash(t, db, uid)
	if !utils.BcryptCheck("old-secret", hash) {
		t.Errorf("事务回滚后旧密码应保持不变")
	}
	if utils.BcryptCheck("new-secret", hash) {
		t.Errorf("事务回滚后新密码不应生效")
	}
	revoked, err := svc.IsTokenRevoked(ctx, "token-a")
	if err != nil {
		t.Fatalf("IsTokenRevoked: %v", err)
	}
	if revoked {
		t.Errorf("事务回滚后 token 不应被标记撤销")
	}
	members, _ := index.Members(ctx, uid)
	if len(members) != 1 || members[0] != "token-a" {
		t.Errorf("事务回滚后反向索引应保留原 token，实际 %v", members)
	}
}

func TestIsTokenRevokedDbFallback(t *testing.T) {
	svc, db, _, cache := newTestService(t)
	ctx := context.Background()

	// token 仅存在于 DB 黑名单，进程缓存未命中，应回查 DB 并回填缓存。
	if err := db.Exec(`INSERT INTO jwt_blacklists (created_at, updated_at, deleted_at, jwt) VALUES (?, ?, NULL, ?)`,
		time.Now(), time.Now(), "db-only-token").Error; err != nil {
		t.Fatalf("insert blacklist: %v", err)
	}

	revoked, err := svc.IsTokenRevoked(ctx, "db-only-token")
	if err != nil {
		t.Fatalf("IsTokenRevoked: %v", err)
	}
	if !revoked {
		t.Errorf("DB 黑名单中的 token 应判定为已撤销")
	}
	if !cache.Get("db-only-token") {
		t.Errorf("命中 DB 后应回填进程缓存")
	}

	// 未知 token 不撤销。
	revoked, err = svc.IsTokenRevoked(ctx, "unknown-token")
	if err != nil {
		t.Fatalf("IsTokenRevoked(unknown): %v", err)
	}
	if revoked {
		t.Errorf("未知 token 不应判定为已撤销")
	}
}

// TestCheckEnabledRejectsDisabledAdmin 覆盖「管理员禁用后旧身份拒绝」：禁用不主动撤销 token，
// 而是由 CheckEnabled 现查 enable 拒绝旧身份，符合 v11「禁用不需主动失效 token」语义。
func TestCheckEnabledRejectsDisabledAdmin(t *testing.T) {
	svc, db, _, _ := newTestService(t)
	ctx := context.Background()
	uid := seedUser(t, db, "admin", "old-secret")

	// 模拟登录签发 token（旧身份）。
	if err := svc.RecordIssuedToken(ctx, uid, "token-a", time.Hour); err != nil {
		t.Fatalf("record token-a: %v", err)
	}

	// 启用状态下旧身份可通过 enable 门禁。
	if err := svc.CheckEnabled(ctx, uid); err != nil {
		t.Fatalf("启用状态 CheckEnabled 应通过，实际 %v", err)
	}

	// 管理员被禁用（GVA enable=2）。
	if err := db.Exec(`UPDATE sys_users SET enable = 2 WHERE id = ?`, uid).Error; err != nil {
		t.Fatalf("disable user: %v", err)
	}

	// 旧 token 仍不在黑名单（禁用不主动失效 token）。
	revoked, err := svc.IsTokenRevoked(ctx, "token-a")
	if err != nil {
		t.Fatalf("IsTokenRevoked: %v", err)
	}
	if revoked {
		t.Errorf("禁用不应主动把旧 token 写入黑名单")
	}

	// 但 enable 门禁现查后拒绝旧身份。
	if err := svc.CheckEnabled(ctx, uid); !errors.Is(err, ErrAdminDisabled) {
		t.Errorf("禁用后 CheckEnabled 应返回 ErrAdminDisabled，实际 %v", err)
	}
}

func TestCheckEnabledUserNotFound(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	if err := svc.CheckEnabled(ctx, 999); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("不存在的用户应返回 ErrUserNotFound，实际 %v", err)
	}
}

func TestCheckEnabledEmptyUserID(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	if err := svc.CheckEnabled(ctx, 0); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("userID 为空应返回 ErrEmptyUserID，实际 %v", err)
	}
}
