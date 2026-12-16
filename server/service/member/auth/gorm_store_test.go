package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// authUserSchemaDDL is the minimal synthetic schema for the GormStore
// regression tests, mirroring the v11 `user` column shapes this adapter reads
// and writes (database/migrations/20260910000008_create_user_tables.php). The
// migration layer owns creating the real table; these tests inline the schema
// so the adapter is exercised against a real SQL database (SQLite) without
// touching the migration layer. login_at/last_login_at are datetime in v11 and
// round-trip as the second-precision "2006-01-02 15:04:05" strings the adapter
// writes.
var authUserSchemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		password TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		login_ip TEXT NOT NULL DEFAULT '',
		last_login_ip TEXT NOT NULL DEFAULT '',
		login_count INTEGER NOT NULL DEFAULT 0,
		login_at datetime NULL,
		last_login_at datetime NULL
	)`,
	`CREATE UNIQUE INDEX uk_name ON user (name)`,
	`CREATE INDEX idx_email ON user (email)`,
}

// openAuthTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing.
func openAuthTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "auth.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range authUserSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedAuthUser inserts a `user` row. loginAt/lastLoginAt are nullable datetime
// strings (pass nil for NULL).
func seedAuthUser(t *testing.T, db *gorm.DB, id uint32, name, password, email string, status uint8, loginIP, lastLoginIP string, loginCount uint32, loginAt, lastLoginAt any) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO user (id, name, password, email, status, login_ip, last_login_ip, login_count, login_at, last_login_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		id, name, password, email, status, loginIP, lastLoginIP, loginCount, loginAt, lastLoginAt,
	).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

// authLoginStats is the login-stat columns read back for assertions.
type authLoginStats struct {
	LoginIP     string
	LastLoginIP string
	LoginCount  uint32
	LoginAt     string
	LastLoginAt string
}

func readAuthLoginStats(t *testing.T, db *gorm.DB, id uint32) authLoginStats {
	t.Helper()
	var s authLoginStats
	if err := db.Raw(
		"SELECT login_ip, last_login_ip, login_count, COALESCE(login_at, ''), COALESCE(last_login_at, '') FROM user WHERE id = ?",
		id,
	).Row().Scan(&s.LoginIP, &s.LastLoginIP, &s.LoginCount, &s.LoginAt, &s.LastLoginAt); err != nil {
		t.Fatalf("read login stats %d: %v", id, err)
	}
	return s
}

func fixedNow(ts string) func() time.Time {
	t, _ := time.Parse("2006-01-02 15:04:05", ts)
	return func() time.Time { return t }
}

// ——— 验收（TestD08） ———

// TestD08 is the D08 domain acceptance entry for the auth GORM adapter
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the S20802 acceptance over the real GormStore against a real SQL
// database (SQLite): a successful login writes back last_login/count and still
// issues the token; FindByName of an absent account returns nil; FindByID still
// reads the three-state status of a banned account; and the email-form login
// name resolves by email. Each subtest runs a real assertion so an empty or
// skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("login_writes_back_stats_and_issues_token", testLoginWritesBackStatsAndIssuesToken)
	t.Run("find_by_name_absent_returns_nil", testFindByNameAbsentReturnsNil)
	t.Run("find_by_id_reads_banned_three_state_status", testFindByIDReadsBannedThreeStateStatus)
	t.Run("match_email_resolves_by_email_active_smallest_id", testMatchEmailResolvesByEmail)
}

func testLoginWritesBackStatsAndIssuesToken(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 1, "alice01", bcryptHash(t, "pass1234"), "", StatusActive,
		"10.0.0.1", "9.9.9.9", 3, "2020-01-01 00:00:00", "2019-06-06 06:06:06")

	store := NewGormStore(db)
	store.now = fixedNow("2024-05-06 07:08:09")
	tokens := NewMemoryTokenStore()
	svc := New(store, tokens, nil, Deps{})

	out, err := svc.Login(context.Background(), "alice01", "pass1234", "203.0.113.7", nil, nil)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !tokenRe.MatchString(out.Token) {
		t.Fatalf("token %q is not a 64-hex string", out.Token)
	}
	if got := tokens.LiveTokens()[out.Token]; got != 1 {
		t.Fatalf("token store has %d for the issued token, want 1", got)
	}

	s := readAuthLoginStats(t, db, 1)
	if s.LoginCount != 4 {
		t.Fatalf("login_count = %d, want 4", s.LoginCount)
	}
	if s.LoginIP != "203.0.113.7" {
		t.Fatalf("login_ip = %q, want 203.0.113.7", s.LoginIP)
	}
	if s.LastLoginIP != "10.0.0.1" {
		t.Fatalf("last_login_ip = %q, want 10.0.0.1 (the previous login_ip)", s.LastLoginIP)
	}
	if s.LoginAt != "2024-05-06 07:08:09" {
		t.Fatalf("login_at = %q, want 2024-05-06 07:08:09", s.LoginAt)
	}
	if s.LastLoginAt != "2020-01-01 00:00:00" {
		t.Fatalf("last_login_at = %q, want 2020-01-01 00:00:00 (the previous login_at)", s.LastLoginAt)
	}
}

func testFindByNameAbsentReturnsNil(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 1, "alice01", bcryptHash(t, "pass1234"), "", StatusActive, "", "", 0, nil, nil)

	store := NewGormStore(db)
	got, err := store.FindByName(context.Background(), "nobody99")
	if err != nil {
		t.Fatalf("FindByName(nobody99): %v", err)
	}
	if got != nil {
		t.Fatalf("FindByName(nobody99) = %+v, want nil", got)
	}
}

func testFindByIDReadsBannedThreeStateStatus(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 7, "banned01", bcryptHash(t, "pass1234"), "", StatusBanned, "", "", 0, nil, nil)

	store := NewGormStore(db)
	got, err := store.FindByID(context.Background(), 7)
	if err != nil {
		t.Fatalf("FindByID(7): %v", err)
	}
	if got == nil {
		t.Fatal("FindByID(7) = nil, want the banned member with its three-state status")
	}
	if got.Status != StatusBanned {
		t.Fatalf("status = %d, want %d (three-state status readable after ban)", got.Status, StatusBanned)
	}
}

func testMatchEmailResolvesByEmail(t *testing.T) {
	db := openAuthTestDB(t)
	// Same email shared by three accounts: id 10 banned, 20 active, 30 active.
	// The status=1 filter + smallest id must pick 20, case-insensitively.
	seedAuthUser(t, db, 10, "dup-banned", bcryptHash(t, "pw"), "dup@x.com", StatusBanned, "", "", 0, nil, nil)
	seedAuthUser(t, db, 20, "dup-a1", bcryptHash(t, "pass1234"), "dup@x.com", StatusActive, "", "", 0, nil, nil)
	seedAuthUser(t, db, 30, "dup-a2", bcryptHash(t, "pass1234"), "dup@x.com", StatusActive, "", "", 0, nil, nil)

	store := NewGormStore(db)
	got, err := store.FindByEmail(context.Background(), "DUP@X.COM")
	if err != nil {
		t.Fatalf("FindByEmail: %v", err)
	}
	if got == nil || got.ID != 20 {
		t.Fatalf("FindByEmail(DUP@X.COM) = %+v, want id 20 (smallest active)", got)
	}

	// A banned-only email resolves to nil (the status=1 filter).
	db2 := openAuthTestDB(t)
	seedAuthUser(t, db2, 11, "banned-email", bcryptHash(t, "pw"), "banned@x.com", StatusBanned, "", "", 0, nil, nil)
	store2 := NewGormStore(db2)
	got2, err := store2.FindByEmail(context.Background(), "banned@x.com")
	if err != nil {
		t.Fatalf("FindByEmail(banned@x.com): %v", err)
	}
	if got2 != nil {
		t.Fatalf("FindByEmail(banned@x.com) = %+v, want nil (status=1 filter)", got2)
	}
}

// ——— 适配器读取/写入路径 ———

// TestGormStoreFindByNameIsCaseInsensitive pins the _ci-collation lookup: a
// lower-cased login name resolves to the canonical stored row.
func TestGormStoreFindByNameIsCaseInsensitive(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 1, "Alice01", bcryptHash(t, "pass1234"), "", StatusActive, "", "", 0, nil, nil)

	store := NewGormStore(db)
	got, err := store.FindByName(context.Background(), "alice01")
	if err != nil {
		t.Fatalf("FindByName: %v", err)
	}
	if got == nil || got.Name != "Alice01" {
		t.Fatalf("FindByName(alice01) = %+v, want Alice01", got)
	}
}

// TestGormStoreRewritePassword verifies the password column is replaced
// (legacy v10 md5 -> bcrypt after a successful legacy login).
func TestGormStoreRewritePassword(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 1, "alice01", "old-hash", "", StatusActive, "", "", 0, nil, nil)

	store := NewGormStore(db)
	if err := store.RewritePassword(context.Background(), 1, "$2a$10$newhash"); err != nil {
		t.Fatalf("RewritePassword: %v", err)
	}
	var pw string
	if err := db.Raw("SELECT password FROM user WHERE id = 1").Row().Scan(&pw); err != nil {
		t.Fatalf("read password: %v", err)
	}
	if pw != "$2a$10$newhash" {
		t.Fatalf("password = %q, want $2a$10$newhash", pw)
	}
}

// TestGormStoreLoginByEmailFormName exercises the matchEmail wiring through the
// full Login service: a member whose email differs from their name logs in by
// submitting the email form, which must resolve by email and succeed.
func TestGormStoreLoginByEmailFormName(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 1, "alice01", bcryptHash(t, "pass1234"), "alice@example.com", StatusActive, "", "", 0, nil, nil)

	store := NewGormStore(db)
	tokens := NewMemoryTokenStore()
	svc := New(store, tokens, nil, Deps{})

	out, err := svc.Login(context.Background(), "alice@example.com", "pass1234", "1.2.3.4", nil, nil)
	if err != nil {
		t.Fatalf("Login by email: %v", err)
	}
	if out.User == nil || out.User.ID != 1 {
		t.Fatalf("User = %+v, want id 1", out.User)
	}
}

// TestGormStoreConcurrentLoginStatsNeverLoseCount races several successful
// logins and asserts login_count increments by exactly one per login — the
// atomic `login_count = login_count + 1` in WriteMemberLoginStats, never a
// read-then-write loop.
func TestGormStoreConcurrentLoginStatsNeverLoseCount(t *testing.T) {
	db := openAuthTestDB(t)
	seedAuthUser(t, db, 1, "alice01", bcryptHash(t, "pass1234"), "", StatusActive, "", "", 0, nil, nil)

	store := NewGormStore(db)
	store.now = fixedNow("2024-05-06 07:08:09")
	tokens := NewMemoryTokenStore()
	svc := New(store, tokens, nil, Deps{})

	const n = 8
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := svc.Login(context.Background(), "alice01", "pass1234", "1.2.3.4", nil, nil)
			results <- err
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-results; err != nil {
			t.Fatalf("concurrent Login: %v", err)
		}
	}

	if s := readAuthLoginStats(t, db, 1); s.LoginCount != n {
		t.Fatalf("login_count = %d, want %d (no lost updates)", s.LoginCount, n)
	}
}

// TestIsEmailLoginName pins the V10_EMAIL_LOGIN_PATTERN port: an unanchored
// email-form match, the same positive/negative shapes the v11 regex accepts.
func TestIsEmailLoginName(t *testing.T) {
	positive := []string{
		"alice@example.com",
		"a+b@x.co",
		"first.last@sub.domain.org",
		"prefix_alice@example.com",
	}
	for _, in := range positive {
		if !isEmailLoginName(in) {
			t.Fatalf("isEmailLoginName(%q) = false, want true", in)
		}
	}
	negative := []string{
		"alice01",
		"",
		"@example.com",
		"alice@",
		"alice@com", // no dot in the domain
	}
	for _, in := range negative {
		if isEmailLoginName(in) {
			t.Fatalf("isEmailLoginName(%q) = true, want false", in)
		}
	}
}
