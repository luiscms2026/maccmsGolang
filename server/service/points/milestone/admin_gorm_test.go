package milestone

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// adminGormSchemaDDL is the minimal synthetic sign_milestone /
// sign_milestone_log schema this test touches, mirroring the v11 migration
// shapes (20260910000009_create_points_trade_tables.php and the
// SignMilestoneStep / SignMilestoneLogStep transforms). created_at/updated_at
// are the v11 datetime strings; the composite primary key of
// sign_milestone_log is (user_id, milestone_id).
var adminGormSchemaDDL = []string{
	`CREATE TABLE sign_milestone (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		icon TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		sort INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE sign_milestone_log (
		user_id INTEGER NOT NULL,
		milestone_id INTEGER NOT NULL,
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (user_id, milestone_id)
	)`,
}

// openAdminGormDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so a concurrent-delete race
// genuinely overlaps the row-lock + reference-check + delete unit of work.
func openAdminGormDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "admin_milestone.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range adminGormSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedAdminMilestone inserts a full row directly, bypassing the service, for
// tests that need a pre-existing row (e.g. a reference).
func seedAdminMilestone(t *testing.T, db *gorm.DB, m AdminMilestone) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO sign_milestone (name, days, points, icon, description, sort, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		m.Name, m.Days, m.Points, m.Icon, m.Description, m.Sort, m.Status, m.CreatedAt, m.UpdatedAt,
	).Error; err != nil {
		t.Fatalf("seed milestone: %v", err)
	}
}

func countAdminMilestones(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sign_milestone").Row().Scan(&n); err != nil {
		t.Fatalf("count sign_milestone: %v", err)
	}
	return n
}

// TestGormAdminStoreCRUDRoundTrip drives the GORM adapter against real SQLite:
// Create → Find → List → Update(Save) → Delete round-trips the full row.
func TestGormAdminStoreCRUDRoundTrip(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	created, err := svc.Create(ctx, WriteInput{
		Name:   strp("连签 7 天"),
		Days:   intp(7),
		Points: i64p(100),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == 0 {
		t.Fatalf("Create() id = 0, want auto-increment assigned")
	}

	got, err := svc.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.Name != "连签 7 天" || got.Days != 7 || got.Points != 100 || got.Status != StatusEnabled {
		t.Fatalf("Detail() = %+v, want round-tripped row", got)
	}

	items, total, err := svc.List(ctx, nil, 1, 20)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("List() = total %d items %+v, want 1 row id %d", total, items, created.ID)
	}

	// Partial update over the real store: only days changes.
	updated, err := svc.Update(ctx, created.ID, WriteInput{Days: intp(9)})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Days != 9 || updated.Name != "连签 7 天" || updated.Points != 100 {
		t.Fatalf("Update() = %+v, want days 9 / name/pints preserved", updated)
	}

	if err := svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if n := countAdminMilestones(t, db); n != 0 {
		t.Fatalf("sign_milestone rows = %d, want 0", n)
	}
}

// TestGormAdminStoreSameValueUpdateNoPhantom404 pins the MySQL
// no-CLIENT_FOUND_ROWS behaviour: rewriting the row with identical values
// updates 0 rows but must still return the row, not not_found.
func TestGormAdminStoreSameValueUpdateNoPhantom404(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, WriteInput{Name: strp("连签 3 天"), Days: intp(3), Points: i64p(30)})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// A same-value update (re-submitting the unchanged days) must succeed and
	// return the unchanged row.
	updated, err := svc.Update(ctx, m.ID, WriteInput{Days: intp(3)})
	if err != nil {
		t.Fatalf("Update(same days) error = %v, want nil", err)
	}
	if updated.ID != m.ID || updated.Days != 3 || updated.Name != "连签 3 天" {
		t.Fatalf("Update(same days) = %+v, want id %d days 3 name preserved", updated, m.ID)
	}
}

// TestGormAdminStoreDeleteProtection drives the atomic delete over real SQLite:
// a referenced milestone is rejected with sign_milestone_in_use and retained; a
// missing id returns not_found (priority over in_use).
func TestGormAdminStoreDeleteProtection(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, WriteInput{Name: strp("连签 3 天"), Days: intp(3), Points: i64p(30)})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Reference the milestone from sign_milestone_log.
	if err := db.Exec(
		"INSERT INTO sign_milestone_log (user_id, milestone_id, days, points, created_at) VALUES (?, ?, ?, ?, ?)",
		1, m.ID, 3, 30, "2026-12-01 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed claim log: %v", err)
	}

	if err := svc.Delete(ctx, m.ID); AdminCode(err) != CodeSignMilestoneInUse {
		t.Fatalf("Delete(referenced) error = %v, want sign_milestone_in_use", err)
	}
	if n := countAdminMilestones(t, db); n != 1 {
		t.Fatalf("sign_milestone rows = %d, want 1 (referenced row retained)", n)
	}

	if err := svc.Delete(ctx, 9999); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(missing) error = %v, want not_found", err)
	}

	// Removing the reference lets the delete succeed.
	if err := db.Exec("DELETE FROM sign_milestone_log WHERE milestone_id = ?", m.ID).Error; err != nil {
		t.Fatalf("clear claim log: %v", err)
	}
	if err := svc.Delete(ctx, m.ID); err != nil {
		t.Fatalf("Delete(unreferenced) error = %v, want nil", err)
	}
	if n := countAdminMilestones(t, db); n != 0 {
		t.Fatalf("sign_milestone rows = %d, want 0", n)
	}
}

// TestGormAdminStoreConcurrentDeleteSerializes races several deletes of the
// same unreferenced milestone over the real GORM adapter and asserts exactly
// one succeeds while the rest report not_found — the row-lock + delete unit of
// work, not an in-memory mutex.
func TestGormAdminStoreConcurrentDeleteSerializes(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, WriteInput{Name: strp("连签 1 天"), Days: intp(1), Points: i64p(10)})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = svc.Delete(ctx, m.ID)
		}(i)
	}
	wg.Wait()

	success, notFound := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case AdminCode(err) == CodeAdminNotFound:
			notFound++
		default:
			t.Fatalf("unexpected delete error: %v", err)
		}
	}
	if success != 1 || notFound != n-1 {
		t.Fatalf("success/notFound = %d/%d, want 1/%d", success, notFound, n-1)
	}
	if c := countAdminMilestones(t, db); c != 0 {
		t.Fatalf("sign_milestone rows = %d, want 0", c)
	}
}

// TestGormAdminStoreConcurrentDeleteReferencedRejected races deletes of a
// referenced milestone and asserts every attempt is rejected with
// sign_milestone_in_use (the row is never deleted).
func TestGormAdminStoreConcurrentDeleteReferencedRejected(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	svc := NewAdminService(NewGormAdminStore(db))

	m, err := svc.Create(ctx, WriteInput{Name: strp("连签 2 天"), Days: intp(2), Points: i64p(20)})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := db.Exec(
		"INSERT INTO sign_milestone_log (user_id, milestone_id, days, points, created_at) VALUES (?, ?, ?, ?, ?)",
		1, m.ID, 2, 20, "2026-12-01 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed claim log: %v", err)
	}

	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = svc.Delete(ctx, m.ID)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if AdminCode(err) != CodeSignMilestoneInUse {
			t.Fatalf("delete[%d] error = %v, want sign_milestone_in_use", i, err)
		}
	}
	if c := countAdminMilestones(t, db); c != 1 {
		t.Fatalf("sign_milestone rows = %d, want 1 (referenced row retained)", c)
	}
}

// claimGormStore is a minimal milestone.Store adapter over the real SQLite
// sign_milestone table, used only to compose the disable → Claim acceptance
// over a real database (not the in-memory double).
type claimGormStore struct {
	db *gorm.DB
}

func (s *claimGormStore) Milestone(_ context.Context, id int64) (*Milestone, bool, error) {
	var m Milestone
	err := s.db.Raw("SELECT id, name, days, points, status FROM sign_milestone WHERE id = ?", id).
		Row().Scan(&m.ID, &m.Name, &m.Days, &m.Points, &m.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &m, true, nil
}

func (s *claimGormStore) Claimed(_ context.Context, userID, milestoneID int64) (*ClaimRecord, bool, error) {
	var r ClaimRecord
	err := s.db.Raw("SELECT days, points FROM sign_milestone_log WHERE user_id = ? AND milestone_id = ?", userID, milestoneID).
		Row().Scan(&r.Days, &r.Points)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &r, true, nil
}

func (s *claimGormStore) RecordClaim(_ context.Context, userID int64, m *Milestone) (int64, error) {
	res := s.db.Exec(
		"INSERT INTO sign_milestone_log (user_id, milestone_id, days, points, created_at) VALUES (?, ?, ?, ?, ?)",
		userID, m.ID, m.Days, m.Points, "2026-12-01 00:00:00",
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return m.Points, nil
}

// TestGormAdminDisableThenClaimNotFound is the task's positive acceptance over
// a real database: after the GORM admin service disables a milestone, the
// milestone claim service (wired to the same sign_milestone table) returns
// sign_milestone_not_found.
func TestGormAdminDisableThenClaimNotFound(t *testing.T) {
	db := openAdminGormDB(t)
	ctx := context.Background()
	admin := NewAdminService(NewGormAdminStore(db))
	claim := NewService(&claimGormStore{db: db})

	m, err := admin.Create(ctx, WriteInput{
		Name:   strp("连签 7 天"),
		Days:   intp(7),
		Points: i64p(100),
		Status: intp(StatusEnabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Enabled: a 7-day streak claims cleanly (Milestone read returns status=1).
	if _, err := claim.Claim(ctx, 1, m.ID, 7); err != nil {
		t.Fatalf("Claim(enabled) error = %v, want nil", err)
	}

	// Disable via the admin GORM service.
	if _, err := admin.Update(ctx, m.ID, WriteInput{Status: intp(StatusDisabled)}); err != nil {
		t.Fatalf("Update(status=0) error = %v", err)
	}

	// The claim service re-reads the now-disabled row from SQLite.
	_, err = claim.Claim(ctx, 2, m.ID, 7)
	if NotFoundCode(err) != CodeNotFound {
		t.Fatalf("Claim(disabled) error = %v, want sign_milestone_not_found", err)
	}
}
