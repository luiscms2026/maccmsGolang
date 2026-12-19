package invite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// userDDL is the inline SQLite DDL for the synthetic `user` table this adapter
// reads. It mirrors only the columns the invite slice consumes — id unsigned
// PK, invite_code varchar(20) NOT NULL DEFAULT empty string, status tinyint
// unsigned (0/1/2), pid/pid_2 integer unsigned NOT NULL DEFAULT 0. The real
// v11 schema (and the rest of the table) is owned by the migration layer.
const userDDL = `
CREATE TABLE user (
	id          INTEGER PRIMARY KEY,
	invite_code TEXT    NOT NULL DEFAULT '',
	status      INTEGER NOT NULL DEFAULT 0,
	pid         INTEGER NOT NULL DEFAULT 0,
	pid_2       INTEGER NOT NULL DEFAULT 0
)`

// seedUser is one synthetic member row for the adapter tests.
type seedUser struct {
	ID         uint32
	InviteCode string
	Status     uint8
	PID        uint32
	PID2       uint32
}

// newGormTestDB opens a temp-file SQLite database, creates the synthetic user
// table with the inline DDL and inserts the given rows. All data is synthetic
// and the file lives in t.TempDir().
func newGormTestDB(t *testing.T, seed ...seedUser) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "invite.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(userDDL).Error; err != nil {
		t.Fatalf("create user table: %v", err)
	}
	for _, s := range seed {
		if err := db.Exec(
			`INSERT INTO user (id, invite_code, status, pid, pid_2) VALUES (?, ?, ?, ?, ?)`,
			s.ID, s.InviteCode, s.Status, s.PID, s.PID2,
		).Error; err != nil {
			t.Fatalf("seed user %d: %v", s.ID, err)
		}
	}
	return db
}

// TestGormRepoFindByInviteCodeCaseFolding proves the production adapter
// resolves invite codes case-insensitively (LOWER(invite_code) = LOWER(?),
// approximating utf8mb4_0900_ai_ci for the ASCII alphabet) in both directions,
// and returns nil,nil for an unknown code.
func TestGormRepoFindByInviteCodeCaseFolding(t *testing.T) {
	repo := NewGormRepo(newGormTestDB(t,
		seedUser{ID: 1, InviteCode: "ABC12345", Status: StatusActive},
		seedUser{ID: 2, InviteCode: "lower999", Status: StatusActive}, // stored lowercase (legacy)
	))
	ctx := context.Background()

	cases := []struct {
		name   string
		code   string
		wantID uint32
		wantOK bool
	}{
		{name: "exact uppercase", code: "ABC12345", wantID: 1, wantOK: true},
		{name: "lowercase submission matches uppercase stored", code: "abc12345", wantID: 1, wantOK: true},
		{name: "mixed case submission matches", code: "AbC12345", wantID: 1, wantOK: true},
		{name: "uppercase submission matches lowercase stored", code: "LOWER999", wantID: 2, wantOK: true},
		{name: "unknown code", code: "ZZZZZZZZ", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.FindByInviteCode(ctx, tc.code)
			if err != nil {
				t.Fatalf("FindByInviteCode(%q) error: %v", tc.code, err)
			}
			if !tc.wantOK {
				if got != nil {
					t.Fatalf("FindByInviteCode(%q) = %+v, want nil", tc.code, got)
				}
				return
			}
			if got == nil || got.ID != tc.wantID {
				t.Fatalf("FindByInviteCode(%q) = %+v, want user %d", tc.code, got, tc.wantID)
			}
		})
	}
}

// TestGormRepoFindByIDMapsColumns proves FindByID returns the stored row with
// every consumed column (id/invite_code/status/pid/pid_2) mapped onto the
// slice's User view, and nil,nil for an absent id.
func TestGormRepoFindByIDMapsColumns(t *testing.T) {
	repo := NewGormRepo(newGormTestDB(t,
		seedUser{ID: 3, InviteCode: "CODE000C", Status: StatusActive, PID: 2, PID2: 1},
	))
	ctx := context.Background()

	got, err := repo.FindByID(ctx, 3)
	if err != nil {
		t.Fatalf("FindByID(3) error: %v", err)
	}
	if got == nil {
		t.Fatal("FindByID(3) = nil, want user 3")
	}
	want := &User{ID: 3, InviteCode: "CODE000C", Status: StatusActive, PID: 2, PID2: 1}
	if *got != *want {
		t.Fatalf("FindByID(3) = %+v, want %+v", got, want)
	}

	if got, err := repo.FindByID(ctx, 999); err != nil || got != nil {
		t.Fatalf("FindByID(999) = (%+v, %v), want nil, nil", got, err)
	}
}

// TestGormRepoNonActiveInviterIgnored wires the service over the GORM adapter
// and proves the status===1 gate holds against real persisted rows: an active
// inviter resolves, a banned and a pending inviter both silently resolve to
// nil (issue #815 — indistinguishable to the caller), and the pid/pid_2
// mapping feeds BuildPidChain.
func TestGormRepoNonActiveInviterIgnored(t *testing.T) {
	svc := New(NewGormRepo(newGormTestDB(t,
		seedUser{ID: 1, InviteCode: "ACTIVE01", Status: StatusActive, PID: 9, PID2: 8},
		seedUser{ID: 2, InviteCode: "BANNED01", Status: StatusBanned},
		seedUser{ID: 3, InviteCode: "PENDING1", Status: StatusPending},
	)))
	ctx := context.Background()

	active, err := svc.ResolveInviter(ctx, "active01")
	if err != nil || active == nil || active.ID != 1 {
		t.Fatalf("ResolveInviter(active01) = (%+v, %v), want user 1", active, err)
	}
	// The GORM adapter's pid/pid_2 mapping is the input to BuildPidChain.
	if chain := BuildPidChain(active); chain != (PidChain{PID: 1, PID2: 9, PID3: 8}) {
		t.Fatalf("BuildPidChain(active) = %+v, want {1 9 8}", chain)
	}

	for _, tc := range []struct {
		name string
		code string
	}{
		{name: "banned inviter", code: "BANNED01"},
		{name: "pending inviter", code: "PENDING1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.ResolveInviter(ctx, tc.code)
			if err != nil {
				t.Fatalf("ResolveInviter(%q) error: %v", tc.code, err)
			}
			if got != nil {
				t.Fatalf("ResolveInviter(%q) = %+v, want nil (non-active inviter silently ignored)", tc.code, got)
			}
		})
	}
}

// TestGormRepoDBFaultInjection proves the adapter (and the service on top of
// it) surfaces a storage fault instead of swallowing it into a "no inviter"
// nil — a nil would silently credit no one during an outage and hide a real
// database failure. The fault is injected by closing the underlying SQL pool
// after a successful warm-up read.
func TestGormRepoDBFaultInjection(t *testing.T) {
	db := newGormTestDB(t, seedUser{ID: 1, InviteCode: "ABC12345", Status: StatusActive})
	repo := NewGormRepo(db)
	ctx := context.Background()

	// Warm-up: the pool is healthy and the row resolves.
	if got, err := repo.FindByInviteCode(ctx, "ABC12345"); err != nil || got == nil || got.ID != 1 {
		t.Fatalf("pre-fault FindByInviteCode = (%+v, %v), want user 1", got, err)
	}

	// Inject the fault: close the underlying SQL pool.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sql db: %v", err)
	}

	// The adapter must propagate the fault on both read paths.
	if _, err := repo.FindByInviteCode(ctx, "ABC12345"); err == nil {
		t.Fatal("FindByInviteCode after close = nil error, want storage fault")
	}
	if _, err := repo.FindByID(ctx, 1); err == nil {
		t.Fatal("FindByID after close = nil error, want storage fault")
	}

	// The service must propagate it, not convert it to a nil inviter.
	svc := New(repo)
	if _, err := svc.ResolveInviter(ctx, "ABC12345"); err == nil {
		t.Fatal("ResolveInviter after close = nil error, want storage fault propagated")
	}
	if _, err := svc.ResolveInviterByID(ctx, 1); err == nil {
		t.Fatal("ResolveInviterByID after close = nil error, want storage fault propagated")
	}
}
