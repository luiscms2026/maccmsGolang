package invitecode

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Store is the persistence boundary for the invite-code slice. A GORM adapter
// implements it in production over the `user` table; MemoryStore backs tests
// and local dev.
//
// The three write/read operations AssignIfEmpty / CodeTaken / CurrentCode map
// one-to-one onto the v11 assignCode SQL statements; AssignIfEmpty must be a
// single atomic conditional update so the affected===1 gate is race-free.
type Store interface {
	// CurrentCode returns the member's stored invite_code and whether the
	// member row exists. An empty code with exists=true means not-yet-generated.
	CurrentCode(ctx context.Context, userID uint32) (code string, exists bool, err error)

	// CodeTaken reports whether any member row already stores candidate (v11
	// `where invite_code=candidate` count > 0).
	CodeTaken(ctx context.Context, candidate string) (bool, error)

	// AssignIfEmpty performs the conditional write
	//
	//	UPDATE user SET invite_code=?, updated_at=NOW() WHERE id=? AND invite_code=''
	//
	// returning the affected row count: 1 when this request wrote the code, 0
	// when the row is absent or its invite_code was already set by a concurrent
	// write. It must be a single atomic statement.
	AssignIfEmpty(ctx context.Context, userID uint32, candidate string) (int64, error)

	// CountDownline returns the number of members whose level column
	// (level 1/2/3 → pid/pid_2/pid_3) equals userID.
	CountDownline(ctx context.Context, userID uint32, level int) (int64, error)

	// ListDownline returns the page of downline members at the given level,
	// ordered by created_at desc then id desc, projected onto the public
	// id/nick_name/created_at fields only.
	ListDownline(ctx context.Context, userID uint32, level int, offset, limit int) ([]Invitee, error)
}

// Member is one member-table row as the store sees it. ID is the primary key;
// InviteCode/NickName/CreatedAt are stored columns; PID/PID2/PID3 are the
// three-level parent chain columns used for downline queries. There is
// deliberately no Name/Email/Phone column here — the store cannot expose a
// login name or contact even by accident.
type Member struct {
	ID         uint32
	InviteCode string
	NickName   string
	CreatedAt  time.Time
	PID        uint32
	PID2       uint32
	PID3       uint32
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It mirrors the conditional-update and downline-query
// semantics of the `user` table under one mutex, which is the closest a
// non-database double can get to InnoDB's per-statement atomicity; the
// production GORM adapter must emit the real conditional UPDATE.
type MemoryStore struct {
	mu      sync.Mutex
	members map[uint32]*Member
	fail    error // test hook: when non-nil, every operation returns it
}

// NewMemoryStore returns an in-memory store seeded with the given members.
func NewMemoryStore(seed ...Member) *MemoryStore {
	m := &MemoryStore{members: make(map[uint32]*Member, len(seed))}
	for _, mem := range seed {
		cp := mem
		m.members[cp.ID] = &cp
	}
	return m
}

// Fail makes every Store operation return err until cleared with Fail(nil). It
// is the fault-injection hook proving the service propagates a storage failure
// instead of swallowing it.
func (m *MemoryStore) Fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

// CurrentCode implements Store.
func (m *MemoryStore) CurrentCode(_ context.Context, userID uint32) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return "", false, m.fail
	}
	mem, ok := m.members[userID]
	if !ok {
		return "", false, nil
	}
	return mem.InviteCode, true, nil
}

// CodeTaken implements Store. It matches the stored code exactly; the generated
// alphabet is uppercase-only, and the production utf8mb4_0900_ai_ci collation's
// case folding is the GORM adapter's responsibility (irrelevant for the ASCII
// uppercase codes this slice produces).
func (m *MemoryStore) CodeTaken(_ context.Context, candidate string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return false, m.fail
	}
	for _, mem := range m.members {
		if mem.InviteCode == candidate {
			return true, nil
		}
	}
	return false, nil
}

// AssignIfEmpty implements Store with the conditional-update semantics: it only
// writes when the member row exists and its invite_code is still empty.
func (m *MemoryStore) AssignIfEmpty(_ context.Context, userID uint32, candidate string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return 0, m.fail
	}
	mem, ok := m.members[userID]
	if !ok || mem.InviteCode != "" {
		return 0, nil
	}
	mem.InviteCode = candidate
	return 1, nil
}

// CountDownline implements Store.
func (m *MemoryStore) CountDownline(_ context.Context, userID uint32, level int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return 0, m.fail
	}
	var n int64
	for _, mem := range m.members {
		if parentID(mem, level) == userID {
			n++
		}
	}
	return n, nil
}

// ListDownline implements Store. It collects the matching rows, orders them by
// created_at desc then id desc (v11 listInvitees ORDER BY), applies the
// offset/limit page, and projects each row onto the three public fields.
func (m *MemoryStore) ListDownline(_ context.Context, userID uint32, level, offset, limit int) ([]Invitee, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}

	rows := make([]Member, 0)
	for _, mem := range m.members {
		if parentID(mem, level) == userID {
			rows = append(rows, *mem)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].CreatedAt.After(rows[j].CreatedAt)
		}
		return rows[i].ID > rows[j].ID
	})

	if offset >= len(rows) {
		return []Invitee{}, nil
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}

	out := make([]Invitee, 0, end-offset)
	for _, r := range rows[offset:end] {
		out = append(out, Invitee{ID: r.ID, NickName: r.NickName, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// Code returns the stored invite_code of a member (empty when absent). It is a
// test/local-dev helper for asserting the assigned code directly.
func (m *MemoryStore) Code(userID uint32) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	mem, ok := m.members[userID]
	if !ok {
		return ""
	}
	return mem.InviteCode
}

// parentID returns the pid column a downline query filters on for the given
// level (v11 listInvitees match: 1→pid, 2→pid_2, 3→pid_3).
func parentID(m *Member, level int) uint32 {
	switch level {
	case 1:
		return m.PID
	case 2:
		return m.PID2
	case 3:
		return m.PID3
	default:
		return 0
	}
}

// errNotConfigured is returned by a nil store fallback so a misconfigured
// Service never silently succeeds a read or a write path.
var errNotConfigured = errors.New("invitecode: store not configured")

// nilStore is the nil-store fallback: every operation fails.
type nilStore struct{}

func (nilStore) CurrentCode(context.Context, uint32) (string, bool, error) {
	return "", false, errNotConfigured
}
func (nilStore) CodeTaken(context.Context, string) (bool, error) {
	return false, errNotConfigured
}
func (nilStore) AssignIfEmpty(context.Context, uint32, string) (int64, error) {
	return 0, errNotConfigured
}
func (nilStore) CountDownline(context.Context, uint32, int) (int64, error) {
	return 0, errNotConfigured
}
func (nilStore) ListDownline(context.Context, uint32, int, int, int) ([]Invitee, error) {
	return nil, errNotConfigured
}
