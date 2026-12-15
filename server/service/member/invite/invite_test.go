package invite

import (
	"context"
	"errors"
	"testing"
)

func TestCodeMatches(t *testing.T) {
	cases := []struct {
		name       string
		stored     string
		normalized string
		want       bool
	}{
		{name: "exact match", stored: "ABC12345", normalized: "ABC12345", want: true},
		{name: "stored lowercase is uppercased", stored: "abc12345", normalized: "ABC12345", want: true},
		{name: "mismatch", stored: "ABC12345", normalized: "ABC12346", want: false},
		{name: "length differs", stored: "ABC12345", normalized: "ABC123", want: false},
		{name: "empty stored never matches", stored: "", normalized: "", want: false},
		{name: "empty stored never matches non-empty", stored: "", normalized: "ABC12345", want: false},
		// issue #1100: ignorable chars must not be credited to an empty code.
		{name: "soft hyphen stored vs empty", stored: "\u00AD", normalized: "", want: false},
		{name: "soft hyphen appended to input rejected", stored: "ABC12345", normalized: "ABC12345\u00AD", want: false},
		{name: "soft hyphen prepended to input rejected", stored: "ABC12345", normalized: "\u00ADABC12345", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CodeMatches(&User{InviteCode: tc.stored}, tc.normalized)
			if got != tc.want {
				t.Fatalf("CodeMatches(%q, %q) = %v, want %v", tc.stored, tc.normalized, got, tc.want)
			}
		})
	}

	t.Run("nil user", func(t *testing.T) {
		if CodeMatches(nil, "ABC12345") {
			t.Fatal("CodeMatches(nil) = true, want false")
		}
	})
}

func TestBuildPidChain(t *testing.T) {
	t.Run("nil inviter", func(t *testing.T) {
		got := BuildPidChain(nil)
		if got != (PidChain{}) {
			t.Fatalf("BuildPidChain(nil) = %+v, want zero chain", got)
		}
	})

	t.Run("root inviter without upstream", func(t *testing.T) {
		got := BuildPidChain(&User{ID: 7})
		want := PidChain{PID: 7}
		if got != want {
			t.Fatalf("BuildPidChain = %+v, want %+v", got, want)
		}
	})

	t.Run("one-time inheritance", func(t *testing.T) {
		got := BuildPidChain(&User{ID: 3, PID: 2, PID2: 1})
		want := PidChain{PID: 3, PID2: 2, PID3: 1}
		if got != want {
			t.Fatalf("BuildPidChain = %+v, want %+v", got, want)
		}
	})
}

// repoSeed builds the synthetic members used across the resolve tests.
func repoSeed() *MemoryRepo {
	return NewMemoryRepo(
		User{ID: 1, InviteCode: "ABC12345", Status: StatusActive},
		User{ID: 2, InviteCode: "lower999", Status: StatusActive}, // stored lowercase (legacy)
		User{ID: 3, InviteCode: "BANNED99", Status: StatusBanned},
		User{ID: 4, InviteCode: "PENDING1", Status: StatusPending},
		User{ID: 5, InviteCode: "", Status: StatusActive}, // code not yet generated
	)
}

func TestResolveInviter(t *testing.T) {
	cases := []struct {
		name    string
		code    string
		wantID  uint32
		wantNil bool
	}{
		{name: "exact active code", code: "ABC12345", wantID: 1},
		{name: "lowercase submission matches", code: "abc12345", wantID: 1},
		{name: "surrounding whitespace trimmed", code: "  ABC12345\n", wantID: 1},
		{name: "stored lowercase legacy code", code: "LOWER999", wantID: 2},
		{name: "empty code", code: "", wantNil: true},
		{name: "whitespace-only code", code: " \t\n\r\x00\x0B", wantNil: true},
		{name: "unknown code", code: "ZZZZZZZZ", wantNil: true},
		{name: "banned inviter", code: "BANNED99", wantNil: true},
		{name: "pending inviter", code: "PENDING1", wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(repoSeed())
			got, err := svc.ResolveInviter(context.Background(), tc.code)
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
		})
	}

	t.Run("soft hyphen not credited to empty code", func(t *testing.T) {
		svc := New(repoSeed())
		got, err := svc.ResolveInviter(context.Background(), "\u00AD")
		if err != nil {
			t.Fatalf("ResolveInviter error: %v", err)
		}
		if got != nil {
			t.Fatalf("ResolveInviter(soft hyphen) = %+v, want nil", got)
		}
	})
}

func TestResolveInviterByID(t *testing.T) {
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
			svc := New(repoSeed())
			got, err := svc.ResolveInviterByID(context.Background(), tc.id)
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

// TestInviteChainComposition reproduces the v11 three-level chain test: A
// invites B, B invites C, C invites D; D's chain is C/B/A and A's own chain is
// all zero.
func TestInviteChainComposition(t *testing.T) {
	svc := New(NewMemoryRepo(
		User{ID: 1, InviteCode: "CODE000A", Status: StatusActive},
		User{ID: 2, InviteCode: "CODE000B", Status: StatusActive, PID: 1},
		User{ID: 3, InviteCode: "CODE000C", Status: StatusActive, PID: 2, PID2: 1},
	))

	invA, err := svc.ResolveInviter(context.Background(), "CODE000A")
	if err != nil || invA == nil {
		t.Fatalf("resolve A: %v, %+v", err, invA)
	}
	invB, err := svc.ResolveInviter(context.Background(), "CODE000B")
	if err != nil || invB == nil {
		t.Fatalf("resolve B: %v, %+v", err, invB)
	}
	invC, err := svc.ResolveInviter(context.Background(), "CODE000C")
	if err != nil || invC == nil {
		t.Fatalf("resolve C: %v, %+v", err, invC)
	}

	// D joins with C's code: pid/pid_2/pid_3 = C/B/A.
	gotD := BuildPidChain(invC)
	wantD := PidChain{PID: 3, PID2: 2, PID3: 1}
	if gotD != wantD {
		t.Fatalf("D chain = %+v, want %+v", gotD, wantD)
	}

	// B joins with A's code: pid/pid_2/pid_3 = A/0/0.
	gotB := BuildPidChain(invA)
	wantB := PidChain{PID: 1}
	if gotB != wantB {
		t.Fatalf("B chain = %+v, want %+v", gotB, wantB)
	}

	// A's own chain is all zero (leaf inviter).
	if invA.PID != 0 || invA.PID2 != 0 {
		t.Fatalf("A upstream = (%d, %d), want (0, 0)", invA.PID, invA.PID2)
	}
}

// errRepo is a Repository whose lookups fail with a fixed error. It proves the
// service propagates persistence failures to the caller (v11 lets the
// underlying DB exception bubble up) instead of swallowing them into a
// "no inviter" nil, which would silently credit no one during an outage and
// hide a real storage fault.
type errRepo struct{ err error }

func (r *errRepo) FindByInviteCode(context.Context, string) (*User, error) { return nil, r.err }
func (r *errRepo) FindByID(context.Context, uint32) (*User, error)         { return nil, r.err }

// fixedCodeRepo returns the given member for any lookup. It isolates the
// service's CodeMatches byte gate: a production utf8mb4_0900_ai_ci lookup can
// match an ignorable-character input (soft hyphen, etc.) against the empty
// invite_code default, and the service must reject that row byte-for-byte
// before crediting it as an inviter (issue #1100).
type fixedCodeRepo struct{ user *User }

func (r *fixedCodeRepo) FindByInviteCode(context.Context, string) (*User, error) { return r.user, nil }
func (r *fixedCodeRepo) FindByID(context.Context, uint32) (*User, error)         { return r.user, nil }

func TestResolveInviterRepositoryError(t *testing.T) {
	sentinel := errors.New("synthetic db failure")
	svc := New(&errRepo{err: sentinel})

	if _, err := svc.ResolveInviter(context.Background(), "ABC12345"); !errors.Is(err, sentinel) {
		t.Fatalf("ResolveInviter error = %v, want sentinel %v", err, sentinel)
	}
}

func TestResolveInviterByIDRepositoryError(t *testing.T) {
	sentinel := errors.New("synthetic db failure")
	svc := New(&errRepo{err: sentinel})

	if _, err := svc.ResolveInviterByID(context.Background(), 1); !errors.Is(err, sentinel) {
		t.Fatalf("ResolveInviterByID error = %v, want sentinel %v", err, sentinel)
	}
}

// TestResolveInviterRejectsEmptyStoredCode exercises issue #1100 through the
// full service path (not just CodeMatches in isolation): a collation hit can
// return a member whose invite_code is still the empty default, and the
// service must reject that row via CodeMatches' empty-string byte gate.
func TestResolveInviterRejectsEmptyStoredCode(t *testing.T) {
	svc := New(&fixedCodeRepo{user: &User{ID: 5, InviteCode: "", Status: StatusActive}})

	// Soft hyphen (U+00AD) is an ai_ci ignorable character: under
	// utf8mb4_0900_ai_ci it compares equal to the empty string, so the lookup
	// above legitimately returns the empty-code member. The service must not
	// credit that member as an inviter.
	got, err := svc.ResolveInviter(context.Background(), "\u00AD")
	if err != nil {
		t.Fatalf("ResolveInviter error: %v", err)
	}
	if got != nil {
		t.Fatalf("ResolveInviter(soft hyphen) = %+v, want nil (empty stored code)", got)
	}
}
