// Package invite implements the D08 「邀请关系合法性」 slice for the member
// domain (v11 UserInviteService::resolveInviter / resolveInviterById /
// buildPidChain / codeMatches, app/common/service/UserInviteService.php:154,
// :177, :197, :484).
//
// It owns exactly the rules that decide whether an invite relationship is
// valid — resolving the inviter from a submitted invite code or the legacy uid
// parameter, gating on the inviter's account status (only status===1 is a
// valid inviter), and building the one-time inherited three-level pid chain —
// and nothing else. Invite-code generation/assignment, invite_count crediting
// and downline listing/aggregation are separate slices.
//
// It is a pure, self-contained slice: the only I/O goes through the injected
// Repository (a GORM adapter in production, MemoryRepo in tests). It performs
// no database writes, cache, network, points or notification side effects, and
// it deliberately leaks nothing — an unknown code, an empty code and a code
// belonging to a pending/banned inviter all resolve to nil, exactly like v11
// (issue #815: the three cases are indistinguishable to the caller).
package invite

import (
	"context"
	"crypto/subtle"
	"strings"
)

// Account status values of a member (v11 user.status, tinyinteger unsigned).
const (
	StatusPending uint8 = 0 // 待激活
	StatusActive  uint8 = 1 // 正常
	StatusBanned  uint8 = 2 // 封禁
)

// User is the minimal member view this slice needs: identity (user.id,
// integer unsigned), the invite code (for exact matching), the account status
// and the two upstream parent columns (pid/pid_2) used to build a one-time
// inherited pid chain. A GORM adapter maps member-table rows onto it; only
// these fields are consumed by the slice.
type User struct {
	ID         uint32
	InviteCode string
	Status     uint8
	PID        uint32
	PID2       uint32
}

// PidChain is the one-time inherited three-level invite chain written onto a
// newly registered member (v11 user.pid / pid_2 / pid_3, all integer unsigned,
// default 0).
type PidChain struct {
	PID  uint32
	PID2 uint32
	PID3 uint32
}

// Repository is the persistence boundary for this slice. A GORM adapter
// implements it in production; MemoryRepo backs tests and local development.
type Repository interface {
	// FindByInviteCode returns the member whose stored invite_code matches
	// code under the member table's utf8mb4_0900_ai_ci collation (case- and
	// accent-insensitive), or nil when no such member exists. The service
	// passes the already-normalized (uppercased, trimmed) code here; the exact
	// byte gate is applied afterwards by CodeMatches.
	FindByInviteCode(ctx context.Context, code string) (*User, error)

	// FindByID returns the member with the given id, or nil when absent.
	FindByID(ctx context.Context, id uint32) (*User, error)
}

// Service implements the D08 invite-relationship slice.
type Service struct {
	repo Repository
}

// New returns a Service backed by the given repository.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// ResolveInviter mirrors v11 resolveInviter: it resolves the inviter for a
// submitted invite_code. A nil-code, a code that trims to empty, an unknown
// code, an exact-match failure and a non-active inviter (pending or banned)
// all yield a nil inviter and no error — the registration then proceeds
// without an invite relationship, and the three failure cases are
// indistinguishable (issue #815). A repository error is propagated.
func (s *Service) ResolveInviter(ctx context.Context, code string) (*User, error) {
	normalized := asciiUpper(strings.Trim(code, phpTrimChars))
	if normalized == "" {
		return nil, nil
	}

	inviter, err := s.repo.FindByInviteCode(ctx, normalized)
	if err != nil {
		return nil, err
	}
	if inviter == nil || !CodeMatches(inviter, normalized) || inviter.Status != StatusActive {
		return nil, nil
	}
	return inviter, nil
}

// ResolveInviterByID mirrors v11 resolveInviterById: it resolves the inviter
// for the legacy uid parameter. A non-positive id (id == 0 here; the HTTP
// adapter rejects negative values before converting to uint32), an unknown id
// and a non-active inviter all yield nil. A repository error is propagated.
func (s *Service) ResolveInviterByID(ctx context.Context, id uint32) (*User, error) {
	if id == 0 {
		return nil, nil
	}

	inviter, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if inviter == nil || inviter.Status != StatusActive {
		return nil, nil
	}
	return inviter, nil
}

// BuildPidChain mirrors v11 buildPidChain: the v10 one-time inheritance rule —
// pid = inviter, pid_2 = inviter.pid, pid_3 = inviter.pid_2. An inviter with
// no upstream parent leaves the corresponding position 0. A nil inviter yields
// the all-zero chain (the user table defaults).
func BuildPidChain(inviter *User) PidChain {
	if inviter == nil {
		return PidChain{}
	}
	return PidChain{
		PID:  inviter.ID,
		PID2: inviter.PID,
		PID3: inviter.PID2,
	}
}

// CodeMatches mirrors v11 codeMatches: the stored invite code must be
// non-empty and, after ASCII uppercasing, byte-equal to normalized (which the
// caller has already uppercased). The empty-string rejection is the issue
// #1100 hardening — under utf8mb4_0900_ai_ci ignorable characters (soft
// hyphen, etc.) compare equal to the empty string, so a SQL hit must be
// re-checked byte-for-byte before a member with a not-yet-generated (empty)
// code is credited as an inviter. The comparison is constant-time.
func CodeMatches(u *User, normalized string) bool {
	if u == nil {
		return false
	}
	stored := u.InviteCode
	if stored == "" {
		return false
	}

	up := asciiUpper(stored)
	if len(up) != len(normalized) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(up), []byte(normalized)) == 1
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r,
// NUL, \v), used to normalize a submitted invite code exactly as v11 does.
const phpTrimChars = " \t\n\r\x00\x0B"

// asciiUpper mirrors PHP strtoupper: it uppercases only ASCII a-z and leaves
// every other byte unchanged (unlike strings.ToUpper, which performs full
// Unicode case folding). Invite codes are generated from an ASCII alphabet,
// but the normalization must stay byte-faithful to v11 for any legacy value.
func asciiUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}
