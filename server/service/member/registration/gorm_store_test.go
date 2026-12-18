package registration

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// registrationUserSchemaDDL is the minimal synthetic schema for the GormStore
// regression tests, mirroring the v11 `user` column shapes this adapter reads
// and writes (database/migrations/20260910000008_create_user_tables.php). The
// migration layer owns creating the real table; these tests inline the schema
// so the adapter is exercised against a real SQL database (SQLite) without
// touching the migration layer. created_at/updated_at are declared TEXT here
// (not v11's datetime) so the second-precision "2006-01-02 15:04:05" strings
// the adapter writes round-trip exactly; SQLite's datetime affinity makes the
// glebarez driver scan the column back as time.Time, while the adapter compares
// created_at as a string literal (production MySQL datetime -> Go string scan
// yields the same "YYYY-MM-DD HH:MM:SS" form). uk_name is the unique index that
// makes concurrent duplicates fail.
var registrationUserSchemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		password TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		phone TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		reg_ip TEXT NOT NULL DEFAULT '',
		created_at TEXT NULL,
		updated_at TEXT NULL
	)`,
	`CREATE UNIQUE INDEX uk_name ON user (name)`,
	`CREATE INDEX idx_email ON user (email)`,
	`CREATE INDEX idx_phone ON user (phone)`,
}

// openGormTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so concurrent Create calls
// serialize and the losers observe the uk_name violation.
func openGormTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "registration.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range registrationUserSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedUserRow inserts a `user` row with a fixed password hash and matching
// created_at/updated_at for test setup (e.g. to occupy a name/phone/email or
// to seed the reg_num count).
func seedUserRow(t *testing.T, db *gorm.DB, id uint32, name string, status uint8, phone, email, regIP, createdAt string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO user (id, name, password, status, phone, email, reg_ip, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		id, name, "hash", status, phone, email, regIP, createdAt, createdAt,
	).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func countUserRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table("user").Count(&n).Error; err != nil {
		t.Fatalf("count user: %v", err)
	}
	return n
}

// ——— 验收（TestD08） ———

// TestD08 is the D08 domain acceptance entry for the registration GORM adapter
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the S40811 acceptance over the real GormStore against a real SQL
// database (SQLite): concurrent same-name creates collapse to a single row
// (uk_name backs the duplicate), the reg_num count respects ip and the day
// boundary, and email/phone existence is correct. Each subtest runs a real
// assertion so an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("concurrent_same_name_creates_single_row", testConcurrentSameNameCreatesSingleRow)
	t.Run("reg_num_count_respects_ip_and_day", testRegNumCountRespectsIPAndDay)
	t.Run("email_phone_existence_correct", testEmailPhoneExistenceCorrect)
}

func testConcurrentSameNameCreatesSingleRow(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)

	const n = 8
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := store.Create(context.Background(), &User{
				Name:      "alice01",
				Password:  "hash",
				Status:    StatusActive,
				RegIP:     "1.2.3.4",
				CreatedAt: "2026-12-15 10:00:00",
				UpdatedAt: "2026-12-15 10:00:00",
			})
			results <- err
		}()
	}

	var ok, dup int
	for i := 0; i < n; i++ {
		switch err := <-results; {
		case err == nil:
			ok++
		case errors.Is(err, ErrUserNameDuplicate):
			dup++
		default:
			t.Fatalf("unexpected Create error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("successful creates = %d, want 1", ok)
	}
	if dup != n-1 {
		t.Fatalf("duplicate-name errors = %d, want %d", dup, n-1)
	}
	if got := countUserRows(t, db); got != 1 {
		t.Fatalf("user rows = %d, want exactly 1", got)
	}
}

func testRegNumCountRespectsIPAndDay(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)

	// Same IP, same day (counted); different IP, same day (not counted);
	// same IP, previous day (not counted).
	seedUserRow(t, db, 1, "a01", StatusActive, "", "", "1.2.3.4", "2026-12-15 09:00:00")
	seedUserRow(t, db, 2, "a02", StatusActive, "", "", "1.2.3.4", "2026-12-15 10:00:00")
	seedUserRow(t, db, 3, "a03", StatusActive, "", "", "9.9.9.9", "2026-12-15 10:00:00")
	seedUserRow(t, db, 4, "a04", StatusActive, "", "", "1.2.3.4", "2026-12-14 23:59:59")

	since := time.Date(2026, 12, 15, 0, 0, 0, 0, time.Local)
	n, err := store.CountRegistrationsSince(context.Background(), "1.2.3.4", since)
	if err != nil {
		t.Fatalf("CountRegistrationsSince: %v", err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2 (same IP + same day only)", n)
	}

	// The lower bound is inclusive: created_at == since must be counted.
	seedUserRow(t, db, 5, "a05", StatusActive, "", "", "1.2.3.4", "2026-12-15 00:00:00")
	n, err = store.CountRegistrationsSince(context.Background(), "1.2.3.4", since)
	if err != nil {
		t.Fatalf("CountRegistrationsSince after boundary seed: %v", err)
	}
	if n != 3 {
		t.Fatalf("count after boundary seed = %d, want 3 (created_at == since inclusive)", n)
	}
}

func testEmailPhoneExistenceCorrect(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)

	seedUserRow(t, db, 1, "a01", StatusActive, "13800000000", "a@qq.com", "1.2.3.4", "2026-12-15 09:00:00")

	if ok, err := store.PhoneExists(context.Background(), "13800000000"); err != nil || !ok {
		t.Fatalf("PhoneExists(existing) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := store.PhoneExists(context.Background(), "13900000000"); err != nil || ok {
		t.Fatalf("PhoneExists(absent) = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := store.EmailExists(context.Background(), "a@qq.com"); err != nil || !ok {
		t.Fatalf("EmailExists(existing) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := store.EmailExists(context.Background(), "b@qq.com"); err != nil || ok {
		t.Fatalf("EmailExists(absent) = (%v, %v), want (false, nil)", ok, err)
	}
}

// ——— 适配器读取/写入路径 ———

// TestGormStoreCreateAssignsID verifies Create persists every mapped column
// and returns the database-assigned auto-increment id.
func TestGormStoreCreateAssignsID(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)

	created, err := store.Create(context.Background(), &User{
		Name:      "alice01",
		Password:  "hash",
		Status:    StatusPending,
		Phone:     "13800000000",
		Email:     "a@qq.com",
		RegIP:     "1.2.3.4",
		CreatedAt: "2026-12-15 10:00:00",
		UpdatedAt: "2026-12-15 10:00:00",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create must assign a non-zero id")
	}

	var row userRow
	if err := db.Table("user").Where("id = ?", created.ID).Take(&row).Error; err != nil {
		t.Fatalf("read back row: %v", err)
	}
	if row.Name != "alice01" || row.Password != "hash" || row.Status != StatusPending ||
		row.Phone != "13800000000" || row.Email != "a@qq.com" || row.RegIP != "1.2.3.4" ||
		row.CreatedAt != "2026-12-15 10:00:00" || row.UpdatedAt != "2026-12-15 10:00:00" {
		t.Fatalf("row = %+v, want every mapped column persisted", row)
	}
}

// TestGormStoreCreateDuplicateName verifies a pre-existing name is mapped to
// ErrUserNameDuplicate (the uk_name unique-index defence).
func TestGormStoreCreateDuplicateName(t *testing.T) {
	db := openGormTestDB(t)
	seedUserRow(t, db, 1, "alice01", StatusActive, "", "", "1.2.3.4", "2026-12-15 09:00:00")

	store := NewGormStore(db)
	_, err := store.Create(context.Background(), &User{
		Name:      "alice01",
		Password:  "hash",
		Status:    StatusActive,
		RegIP:     "2.3.4.5",
		CreatedAt: "2026-12-15 10:00:00",
		UpdatedAt: "2026-12-15 10:00:00",
	})
	if !errors.Is(err, ErrUserNameDuplicate) {
		t.Fatalf("Create duplicate name err = %v, want ErrUserNameDuplicate", err)
	}
	if got := countUserRows(t, db); got != 1 {
		t.Fatalf("user rows = %d, want 1 (no second row written)", got)
	}
}

// TestGormStoreServiceRegisterPersistsRow drives the full Service.Register
// through the GormStore and asserts the row lands with the service-decided
// fields (name, status, reg_ip, timestamps).
func TestGormStoreServiceRegisterPersistsRow(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)
	svc := newSvc(openCfg(), store, Deps{})

	res, err := svc.Register(ctx(), validReq())
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if res.UserID == 0 {
		t.Fatal("Register must assign a user id")
	}

	var row userRow
	if err := db.Table("user").Where("id = ?", res.UserID).Take(&row).Error; err != nil {
		t.Fatalf("read back row: %v", err)
	}
	if row.Name != "alice01" || row.Status != StatusActive || row.RegIP != "1.2.3.4" {
		t.Fatalf("row = %+v, want name alice01 / status 1 / reg_ip 1.2.3.4", row)
	}
	if row.CreatedAt == "" || row.UpdatedAt == "" {
		t.Fatalf("timestamps must be persisted, got created_at=%q updated_at=%q", row.CreatedAt, row.UpdatedAt)
	}
}

// TestGormStoreServiceRegNumLimit drives the reg_num daily cap through the
// Service: a same-IP same-day seed saturates the cap and rejects the next
// registration with user_register_ip_daily_limit_exceeded.
func TestGormStoreServiceRegNumLimit(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)
	cfg := openCfg()
	cfg.RegNum = 1
	svc := newSvc(cfg, store, Deps{})
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }

	seedUserRow(t, db, 1, "other01", StatusActive, "", "", "1.2.3.4", "2026-12-15 09:00:00")

	_, err := svc.Register(ctx(), validReq())
	wantCode(t, err, CodeRegisterIpDailyLimitExceeded)
	if got := countUserRows(t, db); got != 1 {
		t.Fatalf("user rows = %d, want 1 (no row written on rejection)", got)
	}
}

// TestGormStoreServicePhoneEmailDuplicate drives the phone/email duplicate
// pre-check through the Service (the non-unique-column existence probes).
func TestGormStoreServicePhoneEmailDuplicate(t *testing.T) {
	db := openGormTestDB(t)
	store := NewGormStore(db)

	cfg := openCfg()
	cfg.RegPhoneSms = true
	svc := newSvc(cfg, store, Deps{Sms: fakeSms{ok: true}})

	seedUserRow(t, db, 1, "other01", StatusActive, "13800000000", "", "1.2.3.4", "2026-12-15 09:00:00")

	req := validReq()
	req.Phone, req.SmsCode = "13800000000", "123456"
	_, err := svc.Register(ctx(), req)
	wantCode(t, err, CodePhoneDuplicate)

	cfg2 := openCfg()
	cfg2.RegEmailSms = true
	svc2 := newSvc(cfg2, store, Deps{Mail: fakeMail{ok: true}})
	seedUserRow(t, db, 2, "other02", StatusActive, "", "dup@qq.com", "1.2.3.4", "2026-12-15 09:00:00")
	req2 := validReq()
	req2.Email, req2.MailCode = "dup@qq.com", "123456"
	_, err = svc2.Register(ctx(), req2)
	wantCode(t, err, CodeEmailDuplicate)
}
