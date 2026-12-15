package sign

import (
	"context"
	"sort"
	"sync"
)

// signRowKey is the sign_log composite primary key (user_id, sign_date).
type signRowKey struct {
	userID   int64
	signDate string
}

// claimedKey is the sign_milestone_log composite primary key
// (user_id, milestone_id).
type claimedKey struct {
	userID      int64
	milestoneID int64
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not persist real data. It emulates the
// exact semantics the GORM adapter must provide: Checkin rejects a duplicate
// (user_id, sign_date) with ErrAlreadySigned, and the read methods return
// deterministic, ordered results. Fault-injection knobs (the *Err fields) let
// tests exercise the service's error propagation.
type MemoryStore struct {
	mu         sync.Mutex
	rows       map[signRowKey]int
	milestones []Milestone
	claimed    map[claimedKey]bool

	// Fault injection: when non-nil, the corresponding method returns this
	// error instead of doing its work. They are test-only knobs.
	checkinErr     error
	serialErr      error
	signedDatesErr error
	milestonesErr  error
	claimedErr     error
}

// compile-time assertion that MemoryStore implements Store.
var _ Store = (*MemoryStore)(nil)

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		rows:    make(map[signRowKey]int),
		claimed: make(map[claimedKey]bool),
	}
}

// SeedSign persists a sign_log row for (userID, signDate) with serialDays,
// overwriting any existing row. It is a test/dev helper for pre-seeding a
// streak.
func (m *MemoryStore) SeedSign(userID int64, signDate string, serialDays int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[signRowKey{userID: userID, signDate: signDate}] = serialDays
}

// SeedMilestone appends an enabled milestone and keeps the list sorted by days
// ascending (the v11 display order: sort asc then days asc; tests seed a single
// sort tier). It is a test/dev helper.
func (m *MemoryStore) SeedMilestone(ms Milestone) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.milestones = append(m.milestones, ms)
	sort.SliceStable(m.milestones, func(i, j int) bool {
		return m.milestones[i].Days < m.milestones[j].Days
	})
}

// SeedClaimed marks milestoneID as already claimed by userID. It is a test/dev
// helper.
func (m *MemoryStore) SeedClaimed(userID, milestoneID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claimed[claimedKey{userID: userID, milestoneID: milestoneID}] = true
}

// Checkin implements Store.
func (m *MemoryStore) Checkin(_ context.Context, userID int64, signDate string, serialDays int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.checkinErr != nil {
		return m.checkinErr
	}
	key := signRowKey{userID: userID, signDate: signDate}
	if _, exists := m.rows[key]; exists {
		return ErrAlreadySigned
	}
	m.rows[key] = serialDays
	return nil
}

// SerialDays implements Store.
func (m *MemoryStore) SerialDays(_ context.Context, userID int64, signDate string) (int, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.serialErr != nil {
		return 0, false, m.serialErr
	}
	sd, ok := m.rows[signRowKey{userID: userID, signDate: signDate}]
	return sd, ok, nil
}

// SignedDates implements Store.
func (m *MemoryStore) SignedDates(_ context.Context, userID int64, from, to string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.signedDatesErr != nil {
		return nil, m.signedDatesErr
	}
	out := make([]string, 0)
	for k := range m.rows {
		if k.userID == userID && k.signDate >= from && k.signDate <= to {
			out = append(out, k.signDate)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Milestones implements Store.
func (m *MemoryStore) Milestones(_ context.Context) ([]Milestone, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.milestonesErr != nil {
		return nil, m.milestonesErr
	}
	out := make([]Milestone, len(m.milestones))
	copy(out, m.milestones)
	return out, nil
}

// ClaimedMilestoneIDs implements Store.
func (m *MemoryStore) ClaimedMilestoneIDs(_ context.Context, userID int64) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimedErr != nil {
		return nil, m.claimedErr
	}
	out := make([]int64, 0)
	for k := range m.claimed {
		if k.userID == userID {
			out = append(out, k.milestoneID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// SignRowCount returns the number of persisted sign_log rows. It is a test
// assertion helper.
func (m *MemoryStore) SignRowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// SignRows returns a defensive copy of the persisted sign_log rows keyed by
// (userID, signDate). It is a test assertion helper.
func (m *MemoryStore) SignRows() map[signRowKey]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[signRowKey]int, len(m.rows))
	for k, v := range m.rows {
		out[k] = v
	}
	return out
}
