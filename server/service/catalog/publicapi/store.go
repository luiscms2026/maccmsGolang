package publicapi

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/article"
)

// Store is the persistence boundary for the public API slice. A GORM + Valkey
// adapter implements it in production: List/FindPublic read the six main
// tables (applying the status/recycled_at visibility), IncrementHits applies
// the four hit counters in one atomic update, Vote/ClearVote hold the
// per-identity vote/score state and the content counters in one transaction
// (v11's atomic read-old-write-new, ContentVoteService::swapMemberVote), and
// FindPassword/SetUnlock/IsUnlocked back the password-unlock evidence. The
// in-memory store below provides the same semantics for tests and local dev.
//
// All counter mutations are synchronous and atomic here (the v11 async
// CounterBuffer flush is the integrator's concern; this slice keeps the
// counters on the row and applies them under one lock/transaction).
type Store interface {
	// List returns the public page of rows matching f and q, ordered by
	// q.Order/q.Sort, plus the total count. Only publicly visible rows
	// (status=1 and not recycled) are considered.
	List(ctx context.Context, kind Kind, f ListFilter, q ListQuery) (ListResult, error)
	// FindPublic returns the publicly visible row by id, or nil when the row
	// is missing or not visible (status != 1 or recycled).
	FindPublic(ctx context.Context, kind Kind, id int32) (*Row, error)
	// IncrementHits increments the four hit counters of the visible row and
	// returns the post-increment snapshot. ok is false when the row is
	// invisible/missing (the service maps that to not_found).
	IncrementHits(ctx context.Context, kind Kind, id int32) (HitSnapshot, bool, error)
	// Vote atomically records the identity's value for (kind, id, action) and
	// applies the resulting counter delta to the row. It returns the previous
	// stored value (nil = never voted/scored) and ok=false when the row is
	// recycled or missing. v11 ContentVoteService excludes only the recycle
	// bin for digg/score, so status is NOT consulted here: a pending/hidden
	// (status=0) row still accepts the vote. For ActionDigg newValue is 0
	// (down) or 1 (up); for ActionScore it is the submitted score.
	Vote(ctx context.Context, kind Kind, id int32, action Action, identity string, newValue int32) (old *int32, ok bool, err error)
	// ClearVote atomically removes the identity's digg state for (kind, id)
	// and applies the reverse counter delta to the row. It returns the
	// previous stored value (nil = never voted) and ok=false when the row is
	// recycled or missing (status is not consulted, as for Vote). It is used
	// for DirectionCancel.
	ClearVote(ctx context.Context, kind Kind, id int32, identity string) (old *int32, ok bool, err error)
	// FindPassword returns the stored pwd for the row and whether the row
	// exists and is not recycled (v11 PasswordUnlockService reads rows
	// excluding the recycle bin only; status is not consulted). A row with an
	// empty pwd still reports exists=true.
	FindPassword(ctx context.Context, kind Kind, id int32) (pwd string, exists bool, err error)
	// SetUnlock records the unlock evidence for (kind, id, identity) valid for
	// ttl. It returns ErrDependencyUnavailable when the state store is
	// unavailable (fail-closed, v11 PasswordUnlockService::verify).
	SetUnlock(ctx context.Context, kind Kind, id int32, identity string, ttl time.Duration) error
	// IsUnlocked reports whether a non-expired unlock evidence exists for
	// (kind, id, identity).
	IsUnlocked(ctx context.Context, kind Kind, id int32, identity string) (bool, error)
}

// voteKey identifies one piece of per-identity vote/score state.
type voteKey struct {
	kind     Kind
	id       int32
	action   Action
	identity string
}

// unlockKey identifies one piece of per-identity password-unlock evidence.
type unlockKey struct {
	kind     Kind
	id       int32
	identity string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. All mutations happen under a single mutex, giving the
// atomic read-old-write-new semantics the vote path needs.
type MemoryStore struct {
	mu      sync.RWMutex
	rows    map[Kind]map[int32]*Row
	votes   map[voteKey]int32
	unlocks map[unlockKey]time.Time
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(seed ...Row) *MemoryStore {
	m := &MemoryStore{
		rows:    make(map[Kind]map[int32]*Row),
		votes:   make(map[voteKey]int32),
		unlocks: make(map[unlockKey]time.Time),
	}
	for _, r := range seed {
		m.seed(r)
	}
	return m
}

func (m *MemoryStore) seed(r Row) {
	cp := cloneRow(r)
	if m.rows[cp.Kind] == nil {
		m.rows[cp.Kind] = make(map[int32]*Row)
	}
	m.rows[cp.Kind][cp.ID] = &cp
}

// cloneRow returns a defensive copy of r (including a fresh RecycledAt) so
// callers cannot mutate stored state through a shared pointer.
func cloneRow(r Row) Row {
	cp := r
	if r.RecycledAt != nil {
		t := *r.RecycledAt
		cp.RecycledAt = &t
	}
	return cp
}

// rowLocked returns the visible row by (kind, id) without locking; the caller
// must hold the appropriate lock. It returns nil when missing or not visible
// (status != 1 or recycled). It backs the read (List/FindPublic) and hit
// paths, which require status=1.
func (m *MemoryStore) rowLocked(kind Kind, id int32) *Row {
	byID := m.rows[kind]
	if byID == nil {
		return nil
	}
	r, ok := byID[id]
	if !ok || !r.Visible() {
		return nil
	}
	return r
}

// rowVotable returns the row by (kind, id) without locking for the vote/score
// path; the caller must hold the appropriate lock. It returns nil only when
// the row is missing or recycled. Unlike rowLocked it does NOT consult
// status: v11 ContentVoteService::isVisible only excludes the recycle bin
// (recycled_at IS NULL), so pending/hidden (status=0) content still accepts
// digg/score.
func (m *MemoryStore) rowVotable(kind Kind, id int32) *Row {
	byID := m.rows[kind]
	if byID == nil {
		return nil
	}
	r, ok := byID[id]
	if !ok || r.Recycled() {
		return nil
	}
	return r
}

// List implements Store. It filters, orders and paginates the visible rows.
func (m *MemoryStore) List(_ context.Context, kind Kind, f ListFilter, q ListQuery) (ListResult, error) {
	m.mu.RLock()
	byID := m.rows[kind]
	matched := make([]Row, 0, len(byID))
	for _, r := range byID {
		if !r.Visible() {
			continue
		}
		if f.TypeID != nil && r.TypeID != *f.TypeID && r.TypeID1 != *f.TypeID {
			continue
		}
		if f.Level != nil && r.Level != *f.Level {
			continue
		}
		if f.Wd != nil && *f.Wd != "" {
			w := *f.Wd
			if !strings.Contains(r.Name, w) && !strings.Contains(r.Sub, w) && !strings.Contains(r.En, w) {
				continue
			}
		}
		matched = append(matched, cloneRow(*r))
	}
	m.mu.RUnlock()

	sort.SliceStable(matched, func(i, j int) bool {
		return compareRows(matched[i], matched[j], q.Order, q.Sort) > 0
	})

	total := int64(len(matched))
	page, perPage := q.Page, q.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start > len(matched) {
		start = len(matched)
	}
	end := start + perPage
	if end > len(matched) {
		end = len(matched)
	}

	items := make([]Item, 0, end-start)
	for _, r := range matched[start:end] {
		items = append(items, itemFromRow(r))
	}
	return ListResult{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// FindPublic implements Store.
func (m *MemoryStore) FindPublic(_ context.Context, kind Kind, id int32) (*Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r := m.rowLocked(kind, id)
	if r == nil {
		return nil, nil
	}
	cp := cloneRow(*r)
	return &cp, nil
}

// IncrementHits implements Store atomically.
func (m *MemoryStore) IncrementHits(_ context.Context, kind Kind, id int32) (HitSnapshot, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rowLocked(kind, id)
	if r == nil {
		return HitSnapshot{}, false, nil
	}
	r.Hits++
	r.HitsDay++
	r.HitsWeek++
	r.HitsMonth++
	return HitSnapshot{Hits: r.Hits, HitsDay: r.HitsDay, HitsWeek: r.HitsWeek, HitsMonth: r.HitsMonth}, true, nil
}

// Vote implements Store atomically.
func (m *MemoryStore) Vote(_ context.Context, kind Kind, id int32, action Action, identity string, newValue int32) (*int32, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rowVotable(kind, id)
	if r == nil {
		return nil, false, nil
	}

	key := voteKey{kind: kind, id: id, action: action, identity: identity}
	old, seen := m.votes[key]

	switch action {
	case ActionDigg:
		if !seen {
			m.votes[key] = newValue
			applyDigg(r, nil, newValue)
			return nil, true, nil
		}
		if old == newValue {
			return &old, true, nil
		}
		m.votes[key] = newValue
		applyDigg(r, &old, newValue)
		return &old, true, nil
	case ActionScore:
		if !seen {
			m.votes[key] = newValue
			applyScore(r, nil, newValue)
			return nil, true, nil
		}
		if old == newValue {
			return &old, true, nil
		}
		m.votes[key] = newValue
		applyScore(r, &old, newValue)
		return &old, true, nil
	default:
		return nil, false, nil
	}
}

// ClearVote implements Store atomically (digg cancel only).
func (m *MemoryStore) ClearVote(_ context.Context, kind Kind, id int32, identity string) (*int32, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rowVotable(kind, id)
	if r == nil {
		return nil, false, nil
	}

	key := voteKey{kind: kind, id: id, action: ActionDigg, identity: identity}
	old, seen := m.votes[key]
	if !seen {
		return nil, true, nil
	}
	delete(m.votes, key)
	applyDigg(r, &old, -1)
	return &old, true, nil
}

// FindPassword implements Store.
func (m *MemoryStore) FindPassword(_ context.Context, kind Kind, id int32) (string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	byID := m.rows[kind]
	if byID == nil {
		return "", false, nil
	}
	r, ok := byID[id]
	if !ok || r.Recycled() {
		return "", false, nil
	}
	return r.Pwd, true, nil
}

// SetUnlock implements Store.
func (m *MemoryStore) SetUnlock(_ context.Context, kind Kind, id int32, identity string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unlocks[unlockKey{kind: kind, id: id, identity: identity}] = time.Now().Add(ttl)
	return nil
}

// IsUnlocked implements Store. It prunes expired evidence.
func (m *MemoryStore) IsUnlocked(_ context.Context, kind Kind, id int32, identity string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := unlockKey{kind: kind, id: id, identity: identity}
	exp, ok := m.unlocks[key]
	if !ok {
		return false, nil
	}
	if !time.Now().Before(exp) {
		delete(m.unlocks, key)
		return false, nil
	}
	return true, nil
}

// applyDigg applies the digg counter delta to r. old is the previous stored
// value (nil = never voted); newValue is the new direction value (0=down,
// 1=up), or -1 to clear.
func applyDigg(r *Row, old *int32, newValue int32) {
	if old != nil {
		decDiggField(r, *old)
	}
	if newValue == 1 {
		r.Up++
	} else if newValue == 0 {
		r.Down++
	}
}

func decDiggField(r *Row, v int32) {
	if v == 1 {
		r.Up--
	} else {
		r.Down--
	}
}

// applyScore applies the score counter delta to r. old is the previous stored
// value (nil = never scored); newValue is the submitted score.
func applyScore(r *Row, old *int32, newValue int32) {
	if old == nil {
		r.ScoreAll += newValue
		r.ScoreNum++
		return
	}
	r.ScoreAll += newValue - *old
}

// itemFromRow projects a Row into a list Item, deriving the displayed score
// and the art page count.
func itemFromRow(r Row) Item {
	pc := int32(0)
	if r.Kind == KindArt {
		pc = int32(pageCount(r.Content))
	}
	return Item{
		ID:        r.ID,
		TypeID:    r.TypeID,
		Name:      r.Name,
		Sub:       r.Sub,
		En:        r.En,
		Hits:      r.Hits,
		HitsDay:   r.HitsDay,
		HitsWeek:  r.HitsWeek,
		HitsMonth: r.HitsMonth,
		Up:        r.Up,
		Down:      r.Down,
		Score:     r.Score(),
		ScoreNum:  r.ScoreNum,
		PageCount: pc,
		UpdatedAt: r.UpdatedAt,
	}
}

// compareRows returns >0 when a should sort before b, honouring the order key
// and the sort direction, with id as the final tie-break (id DESC for the
// default desc direction).
func compareRows(a, b Row, order, sort string) int {
	asc := sort == "asc"
	var cmp int
	switch order {
	case "id":
		cmp = cmpInt(a.ID, b.ID)
	case "hits":
		cmp = cmpInt(a.Hits, b.Hits)
	case "hits_day":
		cmp = cmpInt(a.HitsDay, b.HitsDay)
	case "hits_week":
		cmp = cmpInt(a.HitsWeek, b.HitsWeek)
	case "hits_month":
		cmp = cmpInt(a.HitsMonth, b.HitsMonth)
	case "score":
		cmp = cmpFloat(a.Score(), b.Score())
	case "up":
		cmp = cmpInt(a.Up, b.Up)
	case "down":
		cmp = cmpInt(a.Down, b.Down)
	default: // "", "time", "time_add" -> updated_at
		cmp = cmpTime(a.UpdatedAt, b.UpdatedAt)
	}
	if cmp == 0 {
		cmp = cmpInt(a.ID, b.ID)
	}
	if asc {
		return -cmp
	}
	return cmp
}

func cmpInt(a, b int32) int {
	switch {
	case a > b:
		return 1
	case a < b:
		return -1
	default:
		return 0
	}
}

func cmpFloat(a, b float64) int {
	switch {
	case a > b:
		return 1
	case a < b:
		return -1
	default:
		return 0
	}
}

func cmpTime(a, b time.Time) int {
	switch {
	case a.After(b):
		return 1
	case a.Before(b):
		return -1
	default:
		return 0
	}
}

// pageCount returns the number of $$$-joined content segments (0 for empty),
// mirroring the v11 SQL expression used for the art list page_count.
func pageCount(content string) int {
	if content == "" {
		return 0
	}
	return strings.Count(content, article.Separator) + 1
}
