package t16

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/invite"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database with the minimal `user` table
// shape the invite relationship touches (id, invite_code, status, pid, pid_2,
// pid_3). All data is synthetic; the file lives in t.TempDir() and is removed
// automatically.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "invite.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	if err := db.Exec(`
		CREATE TABLE "user" (
			id INTEGER PRIMARY KEY,
			invite_code TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 0,
			pid INTEGER NOT NULL DEFAULT 0,
			pid_2 INTEGER NOT NULL DEFAULT 0,
			pid_3 INTEGER NOT NULL DEFAULT 0
		)
	`).Error; err != nil {
		t.Fatalf("create table user: %v", err)
	}
	return db
}

// seedMember inserts one synthetic member row with an explicit id.
func seedMember(t *testing.T, db *gorm.DB, r memberRow) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO "user" (id, invite_code, status, pid, pid_2, pid_3) VALUES (?, ?, ?, ?, ?, ?)`,
		r.ID, r.InviteCode, r.Status, r.PID, r.PID2, r.PID3,
	).Error; err != nil {
		t.Fatalf("seed member %d: %v", r.ID, err)
	}
}

// loadMember reads one member row by id, failing the test when absent. It
// returns the full projection including pid_3, which invite.User deliberately
// does not carry (BuildPidChain derives pid_3 from pid_2).
func loadMember(t *testing.T, db *gorm.DB, id uint32) memberRow {
	t.Helper()
	var r memberRow
	if err := db.Where("id = ?", id).First(&r).Error; err != nil {
		t.Fatalf("load member %d: %v", id, err)
	}
	return r
}

// countMembers returns the number of member rows.
func countMembers(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&memberRow{}).Count(&n).Error; err != nil {
		t.Fatalf("count members: %v", err)
	}
	return n
}

// TestD08 is the D08 member-domain entry for this slice. It proves the GORM
// wiring of the read-only invite service against a real database handle: code
// and id resolution, the status gate, the one-time three-level chain written
// back into the user table, and the slice's read-only contract.
func TestD08(t *testing.T) {
	t.Run("resolve_inviter_over_gorm", testResolveInviterOverGorm)
	t.Run("resolve_inviter_by_id_over_gorm", testResolveInviterByIDOverGorm)
	t.Run("chain_round_trip_into_user_table", testChainRoundTripIntoUserTable)
	t.Run("service_is_read_only", testServiceIsReadOnly)
}

// testResolveInviterOverGorm wires invite.New over NewGormRepo and checks the
// code path end-to-end: the GORM adapter resolves codes case-insensitively
// (COLLATE NOCASE) and the service still applies its exact-match and status
// gates on top. The pure-rule matrix lives in service/member/invite's own
// tests; here we only assert the wiring reproduces those outcomes over SQL.
func testResolveInviterOverGorm(t *testing.T) {
	db := newTestDB(t)
	seedMember(t, db, memberRow{ID: 1, InviteCode: "ABC12345", Status: invite.StatusActive})
	seedMember(t, db, memberRow{ID: 2, InviteCode: "lower999", Status: invite.StatusActive}) // stored lowercase (legacy)
	seedMember(t, db, memberRow{ID: 3, InviteCode: "BANNED99", Status: invite.StatusBanned})
	seedMember(t, db, memberRow{ID: 4, InviteCode: "PENDING1", Status: invite.StatusPending})
	seedMember(t, db, memberRow{ID: 5, InviteCode: "", Status: invite.StatusActive}) // code not yet generated

	svc := invite.New(NewGormRepo(db))
	ctx := context.Background()

	cases := []struct {
		name    string
		code    string
		wantID  uint32
		wantNil bool
	}{
		{name: "exact active code", code: "ABC12345", wantID: 1},
		{name: "lowercase submission matches via collation", code: "abc12345", wantID: 1},
		{name: "surrounding whitespace trimmed", code: "  ABC12345\n", wantID: 1},
		{name: "stored lowercase legacy code", code: "LOWER999", wantID: 2},
		{name: "empty code", code: "", wantNil: true},
		{name: "whitespace-only code", code: " \t\n", wantNil: true},
		{name: "unknown code", code: "ZZZZZZZZ", wantNil: true},
		{name: "banned inviter", code: "BANNED99", wantNil: true},
		{name: "pending inviter", code: "PENDING1", wantNil: true},
		{name: "soft hyphen not credited to empty code", code: "\u00AD", wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.ResolveInviter(ctx, tc.code)
			if err != nil {
				t.Fatalf("ResolveInviter(%q) error: %v", tc.code, err)
			}
			if tc.wantNil {
				if got != nil {
					t.Fatalf("ResolveInviter(%q) = %+v, want nil", tc.code, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("ResolveInviter(%q) = nil, want user %d", tc.code, tc.wantID)
			}
			if got.ID != tc.wantID {
				t.Fatalf("ResolveInviter(%q).ID = %d, want %d", tc.code, got.ID, tc.wantID)
			}
			// The adapter returns the stored code verbatim, so the caller can
			// see the raw column value (uppercased by the service's gate only).
			if got.ID == 2 && got.InviteCode != "lower999" {
				t.Fatalf("stored code for member 2 = %q, want verbatim %q", got.InviteCode, "lower999")
			}
		})
	}
}

// testResolveInviterByIDOverGorm checks the legacy uid path over GORM.
func testResolveInviterByIDOverGorm(t *testing.T) {
	db := newTestDB(t)
	seedMember(t, db, memberRow{ID: 1, InviteCode: "ABC12345", Status: invite.StatusActive})
	seedMember(t, db, memberRow{ID: 3, InviteCode: "BANNED99", Status: invite.StatusBanned})
	seedMember(t, db, memberRow{ID: 4, InviteCode: "PENDING1", Status: invite.StatusPending})

	svc := invite.New(NewGormRepo(db))
	ctx := context.Background()

	cases := []struct {
		name    string
		id      uint32
		wantID  uint32
		wantNil bool
	}{
		{name: "active inviter", id: 1, wantID: 1},
		{name: "banned inviter", id: 3, wantNil: true},
		{name: "pending inviter", id: 4, wantNil: true},
		{name: "unknown id", id: 999, wantNil: true},
		{name: "zero id", id: 0, wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.ResolveInviterByID(ctx, tc.id)
			if err != nil {
				t.Fatalf("ResolveInviterByID(%d) error: %v", tc.id, err)
			}
			if tc.wantNil {
				if got != nil {
					t.Fatalf("ResolveInviterByID(%d) = %+v, want nil", tc.id, got)
				}
				return
			}
			if got == nil || got.ID != tc.wantID {
				t.Fatalf("ResolveInviterByID(%d) = %+v, want user %d", tc.id, got, tc.wantID)
			}
		})
	}
}

// testChainRoundTripIntoUserTable proves the registration-side contract: the
// invite slice resolves an inviter and derives a one-time three-level chain,
// and that chain round-trips into the pid/pid_2/pid_3 columns a registration
// owner would write. A → B → C with D joining via C's code yields D =
// (C, B, A); joining via A's code yields (A, 0, 0); no inviter yields all
// zeros.
func testChainRoundTripIntoUserTable(t *testing.T) {
	db := newTestDB(t)
	seedMember(t, db, memberRow{ID: 1, InviteCode: "CODE000A", Status: invite.StatusActive})
	seedMember(t, db, memberRow{ID: 2, InviteCode: "CODE000B", Status: invite.StatusActive, PID: 1})
	seedMember(t, db, memberRow{ID: 3, InviteCode: "CODE000C", Status: invite.StatusActive, PID: 2, PID2: 1})

	svc := invite.New(NewGormRepo(db))
	ctx := context.Background()

	register := func(code string, newID uint32) memberRow {
		t.Helper()
		inviter, err := svc.ResolveInviter(ctx, code)
		if err != nil {
			t.Fatalf("ResolveInviter(%q) error: %v", code, err)
		}
		chain := invite.BuildPidChain(inviter)
		row := memberRow{
			ID:         newID,
			InviteCode: "", // invite-code generation is a separate slice
			Status:     invite.StatusActive,
			PID:        chain.PID,
			PID2:       chain.PID2,
			PID3:       chain.PID3,
		}
		seedMember(t, db, row)
		return loadMember(t, db, newID)
	}

	// D joins with C's code: pid/pid_2/pid_3 = C/B/A.
	d := register("CODE000C", 4)
	if d.PID != 3 || d.PID2 != 2 || d.PID3 != 1 {
		t.Fatalf("D chain = (%d,%d,%d), want (3,2,1)", d.PID, d.PID2, d.PID3)
	}

	// E joins with A's code: pid/pid_2/pid_3 = A/0/0.
	e := register("CODE000A", 5)
	if e.PID != 1 || e.PID2 != 0 || e.PID3 != 0 {
		t.Fatalf("E chain = (%d,%d,%d), want (1,0,0)", e.PID, e.PID2, e.PID3)
	}

	// F joins with an unknown code: no inviter → all-zero chain (user-table
	// defaults), indistinguishable from a banned/pending inviter (issue #815).
	f := register("NOPE0000", 6)
	if f.PID != 0 || f.PID2 != 0 || f.PID3 != 0 {
		t.Fatalf("F chain = (%d,%d,%d), want (0,0,0)", f.PID, f.PID2, f.PID3)
	}
}

// testServiceIsReadOnly confirms the read-only contract: the invite service
// performs no writes, so its resolution calls never mutate the user table.
func testServiceIsReadOnly(t *testing.T) {
	db := newTestDB(t)
	seedMember(t, db, memberRow{ID: 1, InviteCode: "ABC12345", Status: invite.StatusActive})
	seedMember(t, db, memberRow{ID: 3, InviteCode: "BANNED99", Status: invite.StatusBanned})

	svc := invite.New(NewGormRepo(db))
	ctx := context.Background()

	for _, code := range []string{"ABC12345", "abc12345", "BANNED99", "", "NOPE0000"} {
		if _, err := svc.ResolveInviter(ctx, code); err != nil {
			t.Fatalf("ResolveInviter(%q) error: %v", code, err)
		}
	}
	for _, id := range []uint32{1, 3, 0, 999} {
		if _, err := svc.ResolveInviterByID(ctx, id); err != nil {
			t.Fatalf("ResolveInviterByID(%d) error: %v", id, err)
		}
	}

	if n := countMembers(t, db); n != 2 {
		t.Fatalf("member count after resolution = %d, want 2 (read-only)", n)
	}
	// The resolved rows are byte-identical to the seeds.
	if r := loadMember(t, db, 1); r.InviteCode != "ABC12345" || r.Status != invite.StatusActive || r.PID != 0 {
		t.Fatalf("member 1 mutated: %+v", r)
	}
	if r := loadMember(t, db, 3); r.Status != invite.StatusBanned {
		t.Fatalf("member 3 mutated: %+v", r)
	}
}
