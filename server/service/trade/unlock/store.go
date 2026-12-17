package unlock

import (
	"context"
	"sync"
)

// Store is the persistence boundary for the content_unlock write path. A GORM
// adapter implements it in production (owning the single DB transaction that
// v11 ContentUnlockService::unlock wraps in Db::transaction); MemoryStore backs
// tests and local dev.
type Store interface {
	// IsUnlocked reports whether the normalized coordinate
	// (user, mid, dimension, targetID, sid, nid) already has a content_unlock
	// row. It is the read half of the already-unlocked fast path (v11
	// ContentUnlockService::isUnlocked).
	IsUnlocked(ctx context.Context, userID int64, mid, dimension string, targetID uint32, sid, nid int) (bool, error)

	// Unlock runs the atomic purchase transaction for a validated request. It
	// must, in order:
	//
	//  1. deduct -req.Points through ledger.Record with biz type
	//     content_unlock and the content-unlock idempotency key
	//     (req.IdempotencyKey). A replay of an already-committed key must
	//     return Replayed=true with no re-deduction and no content_unlock row
	//     written; a ledger failure (points_insufficient_balance / not_found)
	//     must return verbatim with no state change;
	//  2. on a fresh deduction insert the content_unlock row keyed by
	//     (user_id, mid, dimension, target_id, sid, nid) — the unique key
	//     uk_user_content. A duplicate insert (the defensive v11
	//     DuplicateException catch) must not fail the call and must not change
	//     the outcome's already/replay signal, which is always the ledger's
	//     idempotent-replay flag.
	Unlock(ctx context.Context, req UnlockRequest, ledger Ledger) (UnlockOutcome, error)
}

// unlockKey is the content_unlock unique-key tuple (uk_user_content covers
// user_id, mid, dimension, target_id, sid, nid).
type unlockKey struct {
	userID    int64
	mid       string
	dimension string
	targetID  uint32
	sid       int
	nid       int
}

func makeKey(userID int64, mid, dimension string, targetID uint32, sid, nid int) unlockKey {
	return unlockKey{userID: userID, mid: mid, dimension: dimension, targetID: targetID, sid: sid, nid: nid}
}

// unlockRow is one persisted content_unlock row. The points column is the
// paid-points snapshot (v11 content_unlock.points).
type unlockRow struct {
	UserID    int64
	Mid       string
	Dimension string
	TargetID  uint32
	Sid       int
	Nid       int
	Points    int64
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Unlock
// holds the store lock for its whole body, so the ledger deduction and the
// content_unlock insert run atomically — the in-memory analogue of the
// adapter's single DB transaction, and what makes two concurrent same-key
// unlocks yield exactly one deduction and one row.
type MemoryStore struct {
	mu   sync.Mutex
	rows map[unlockKey]unlockRow
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[unlockKey]unlockRow)}
}

// SeedUnlocked pre-inserts a content_unlock row for the given normalized
// coordinate. It is a test/dev helper for pre-seeding the already-unlocked
// state (the fast path).
func (m *MemoryStore) SeedUnlocked(userID int64, mid, dimension string, targetID uint32, sid, nid int, points int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[makeKey(userID, mid, dimension, targetID, sid, nid)] = unlockRow{
		UserID:    userID,
		Mid:       mid,
		Dimension: dimension,
		TargetID:  targetID,
		Sid:       sid,
		Nid:       nid,
		Points:    points,
	}
}

// IsUnlocked implements Store.
func (m *MemoryStore) IsUnlocked(_ context.Context, userID int64, mid, dimension string, targetID uint32, sid, nid int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[makeKey(userID, mid, dimension, targetID, sid, nid)]
	return ok, nil
}

// Unlock implements Store.
func (m *MemoryStore) Unlock(ctx context.Context, req UnlockRequest, ledger Ledger) (UnlockOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := UnlockOutcome{Points: req.Points}

	rec, err := ledger.Record(ctx, req.UserID, BizContentUnlock, req.IdempotencyKey, -req.Points, req.IdempotencyKey, UnlockRemark)
	if err != nil {
		return UnlockOutcome{}, err
	}
	out.LedgerID = rec.ID
	out.Replayed = rec.Replayed
	if rec.Replayed {
		return out, nil
	}

	// Defensive: v11 catches a DuplicateException on the content_unlock insert
	// and continues without changing the already/replay signal. This branch
	// should be unreachable in practice (the ledger idempotency key and the
	// content_unlock unique key cover the same granularity), but it mirrors the
	// v11 catch exactly: the row is not duplicated and the outcome keeps the
	// ledger's replay flag.
	k := makeKey(req.UserID, req.Mid, req.Dimension, req.TargetID, req.Sid, req.Nid)
	if _, exists := m.rows[k]; !exists {
		m.rows[k] = unlockRow{
			UserID:    req.UserID,
			Mid:       req.Mid,
			Dimension: req.Dimension,
			TargetID:  req.TargetID,
			Sid:       req.Sid,
			Nid:       req.Nid,
			Points:    req.Points,
		}
	}
	return out, nil
}

// RowCount returns the number of persisted content_unlock rows, for test
// assertions.
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// Rows returns a defensive copy of every persisted content_unlock row in no
// guaranteed order, for test assertions.
func (m *MemoryStore) Rows() []unlockRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]unlockRow, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out
}

// Find returns the stored content_unlock row for the normalized coordinate and
// whether it exists, for test assertions.
func (m *MemoryStore) Find(userID int64, mid, dimension string, targetID uint32, sid, nid int) (unlockRow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[makeKey(userID, mid, dimension, targetID, sid, nid)]
	return r, ok
}
