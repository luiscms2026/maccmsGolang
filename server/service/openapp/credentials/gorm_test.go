package credentials

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newGormService opens a temp-file SQLite database, AutoMigrates the open_app
// table from the GORM model tags (PK id, UK idx_app_key, status index, no
// DeletedAt column), and returns the real Service wired to the GormStore plus
// the recording cache and the AES protector. Only synthetic data in
// t.TempDir() is used.
func newGormService(t *testing.T) (*Service, *gorm.DB, *MemoryCache, *AESProtector) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "open_app.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&openAppRow{}); err != nil {
		t.Fatalf("AutoMigrate open_app: %v", err)
	}
	// Assert the model never gains a soft-delete column: hard delete required.
	if db.Migrator().HasColumn(&openAppRow{}, "deleted_at") {
		t.Fatal("open_app model gained a deleted_at column; hard delete must stay")
	}

	cache := NewMemoryCache()
	prot, err := NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	svc := New(NewGormStore(db), cache, nil, prot)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }
	return svc, db, cache, prot
}

// TestGormStoreCRUD drives the full Service over the real SQLite-backed GormStore,
// verifying the persistence boundary: protected secret at rest, JSON scope,
// hard delete and the lock-mutation writes.
func TestGormStoreCRUD(t *testing.T) {
	svc, db, cache, prot := newGormService(t)
	svc.random = scriptCreate(secretA, keyA)

	out, err := svc.Create(context.Background(), CreateInput{Name: "app-one"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out.AppSecret != secretA {
		t.Fatalf("Create AppSecret = %q, want plaintext", out.AppSecret)
	}

	// At rest the secret must not be plaintext; reveal round-trips.
	var row openAppRow
	if err := db.Where("id = ?", out.ID).Take(&row).Error; err != nil {
		t.Fatalf("read row: %v", err)
	}
	if row.AppSecret == secretA {
		t.Fatal("gorm store persisted plaintext app_secret")
	}
	revealed, err := prot.Reveal(context.Background(), row.AppSecret)
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if revealed != secretA {
		t.Fatalf("revealed = %q, want %q", revealed, secretA)
	}
	if row.Scope != `["content:read"]` {
		t.Fatalf("scope column = %q, want JSON array", row.Scope)
	}

	// Detail masks.
	d, err := svc.Detail(context.Background(), out.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if d.AppSecret != SecretMask {
		t.Fatalf("Detail AppSecret = %q, want SecretMask", d.AppSecret)
	}

	// Update via lock-mutation.
	scope := []string{ScopeContentRead, ScopeContentIngest}
	if _, err := svc.Update(context.Background(), out.ID, UpdateInput{Name: strPtr("renamed"), Scope: &scope}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := db.Where("id = ?", out.ID).Take(&row).Error; err != nil {
		t.Fatalf("read updated row: %v", err)
	}
	if row.Name != "renamed" {
		t.Fatalf("name = %q, want renamed", row.Name)
	}
	if row.Scope != `["content:read","content:ingest"]` {
		t.Fatalf("scope = %q", row.Scope)
	}

	// UpdateStatus.
	if _, err := svc.UpdateStatus(context.Background(), out.ID, StatusDisabled); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if err := db.Where("id = ?", out.ID).Take(&row).Error; err != nil {
		t.Fatalf("read row: %v", err)
	}
	if row.Status != StatusDisabled {
		t.Fatalf("status = %d, want disabled", row.Status)
	}

	// ResetSecret rotates the protected secret.
	newSecret := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	svc.random = &scriptedRandom{chunks: [][]byte{mustHexNop(newSecret)}}
	r, err := svc.ResetSecret(context.Background(), out.ID)
	if err != nil {
		t.Fatalf("ResetSecret: %v", err)
	}
	if r.AppSecret != newSecret {
		t.Fatalf("ResetSecret AppSecret = %q, want plaintext %q", r.AppSecret, newSecret)
	}
	if err := db.Where("id = ?", out.ID).Take(&row).Error; err != nil {
		t.Fatalf("read row: %v", err)
	}
	if row.AppSecret == newSecret {
		t.Fatal("reset persisted plaintext secret")
	}
	revealed, err = prot.Reveal(context.Background(), row.AppSecret)
	if err != nil || revealed != newSecret {
		t.Fatalf("revealed after reset = %q (err %v), want %q", revealed, err, newSecret)
	}

	// GetEffective populates the cache.
	if _, err := svc.GetEffective(context.Background(), out.ID); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}
	if !cache.Has(out.ID) {
		t.Fatal("cache should hold the app")
	}

	// Delete is a hard delete.
	if err := svc.Delete(context.Background(), out.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	var n int64
	if err := db.Model(&openAppRow{}).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("rows after delete = %d, want 0 (hard delete)", n)
	}
	if cache.Has(out.ID) {
		t.Fatal("cache should be invalidated after Delete")
	}
}

// TestGormStoreLockWriteNotFound verifies the lock-mutation path folds a missing
// row into ErrNotFound (v11 lock(true) find null → not_found).
func TestGormStoreLockWriteNotFound(t *testing.T) {
	svc, _, _, _ := newGormService(t)
	if err := svc.Delete(context.Background(), 4242); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(missing) = %v, want ErrNotFound", err)
	}
	if _, err := svc.Update(context.Background(), 4242, UpdateInput{Name: strPtr("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(missing) = %v, want ErrNotFound", err)
	}
	if _, err := svc.UpdateStatus(context.Background(), 4242, StatusDisabled); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateStatus(missing) = %v, want ErrNotFound", err)
	}
	if _, err := svc.ResetSecret(context.Background(), 4242); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResetSecret(missing) = %v, want ErrNotFound", err)
	}
}

// TestIsDeadlock covers the classification gating the retry loop (gorm.go
// isDeadlock): only MySQL 1213 or SQLSTATE 40001 is retryable.
func TestIsDeadlock(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"mysql 1213", &mysql.MySQLError{Number: 1213}, true},
		{"mysql 1213 wrapped", fmt.Errorf("tx: %w", &mysql.MySQLError{Number: 1213}), true},
		{"sqlstate 40001", &mysql.MySQLError{Number: 40001, SQLState: [5]byte{'4', '0', '0', '0', '1'}}, true},
		{"mysql 1062 duplicate", &mysql.MySQLError{Number: 1062}, false},
		{"non mysql", errors.New("boom"), false},
	}
	for _, tc := range cases {
		if got := isDeadlock(tc.err); got != tc.want {
			t.Errorf("%s: isDeadlock = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestIsDuplicateKey covers the app_key insert classification (gorm.go
// isDuplicateKey): only MySQL 1062 routes to ErrDuplicateKey.
func TestIsDuplicateKey(t *testing.T) {
	if !isDuplicateKey(&mysql.MySQLError{Number: 1062}) {
		t.Fatal("1062 should be a duplicate key")
	}
	if isDuplicateKey(&mysql.MySQLError{Number: 1213}) {
		t.Fatal("1213 (deadlock) must not be a duplicate key")
	}
	if isDuplicateKey(errors.New("boom")) {
		t.Fatal("non-mysql error must not be a duplicate key")
	}
}

// TestDeadlockBackoffBounds pins the v11 backoff contract (DeadlockRetry
// usleep(random_int(5000, 20000) * attempt)): [5ms*attempt, 20ms*attempt].
func TestDeadlockBackoffBounds(t *testing.T) {
	for attempt := 1; attempt <= deadlockRetryLimit; attempt++ {
		min := time.Duration(5000*attempt) * time.Microsecond
		max := time.Duration(20000*attempt) * time.Microsecond
		got := deadlockBackoff(attempt)
		if got < min || got > max {
			t.Fatalf("deadlockBackoff(%d) = %v, want in [%v, %v]", attempt, got, min, max)
		}
	}
}

// TestRunWithDeadlockRetryRetriesThenSucceeds exercises the retry loop against a
// real transaction: the first two attempts fail with a retryable MySQL 1213,
// the third succeeds.
func TestRunWithDeadlockRetryRetriesThenSucceeds(t *testing.T) {
	db := openTestDB(t)
	attempts := 0
	err := runWithDeadlockRetry(context.Background(), db, func(tx *gorm.DB) error {
		attempts++
		if attempts < deadlockRetryLimit {
			return &mysql.MySQLError{Number: 1213, Message: "Deadlock found when trying to get lock; try restarting transaction"}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("runWithDeadlockRetry() error = %v, want nil after retry", err)
	}
	if attempts != deadlockRetryLimit {
		t.Fatalf("attempts = %d, want %d", attempts, deadlockRetryLimit)
	}
}

// TestRunWithDeadlockRetryExhaustsLimit verifies the retry ceiling: when every
// attempt fails with a retryable deadlock, the error surfaces as-is after
// exactly deadlockRetryLimit attempts.
func TestRunWithDeadlockRetryExhaustsLimit(t *testing.T) {
	db := openTestDB(t)
	attempts := 0
	err := runWithDeadlockRetry(context.Background(), db, func(tx *gorm.DB) error {
		attempts++
		return &mysql.MySQLError{Number: 1213, Message: "Deadlock"}
	})
	if err == nil {
		t.Fatal("runWithDeadlockRetry() error = nil, want the deadlock error")
	}
	if attempts != deadlockRetryLimit {
		t.Fatalf("attempts = %d, want %d", attempts, deadlockRetryLimit)
	}
	if !isDeadlock(err) {
		t.Fatalf("returned error = %v, want a retryable deadlock", err)
	}
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "retry.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}
