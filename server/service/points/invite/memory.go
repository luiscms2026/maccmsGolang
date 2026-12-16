package invite

import (
	"context"
	"sync"
)

// This file holds the in-memory test/local doubles for every persistence and
// injection boundary the invite slices depend on. They are not shared across
// processes and must not be used to persist real data. Each double emulates
// the exact semantics the production adapter must provide.

// ---------------------------------------------------------------------------
// Commission store
// ---------------------------------------------------------------------------

// MemoryCommissionStore is an in-memory CommissionStore.
type MemoryCommissionStore struct {
	mu     sync.Mutex
	chains map[int64]PidChain
	rows   map[int64]CommissionRow
}

// compile-time assertion that MemoryCommissionStore implements CommissionStore.
var _ CommissionStore = (*MemoryCommissionStore)(nil)

// NewMemoryCommissionStore returns an empty in-memory CommissionStore.
func NewMemoryCommissionStore() *MemoryCommissionStore {
	return &MemoryCommissionStore{
		chains: make(map[int64]PidChain),
		rows:   make(map[int64]CommissionRow),
	}
}

// SeedChain registers a buyer's pid chain. It is a test helper.
func (m *MemoryCommissionStore) SeedChain(buyerID int64, chain PidChain) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.chains[buyerID] = chain
}

// SeedCommission registers an invite_commission row for reversal. It is a test
// helper.
func (m *MemoryCommissionStore) SeedCommission(ledgerID int64, row CommissionRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[ledgerID] = row
}

// BuyerChain implements CommissionStore.
func (m *MemoryCommissionStore) BuyerChain(_ context.Context, buyerID int64) (PidChain, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.chains[buyerID]
	return c, ok, nil
}

// FindCommission implements CommissionStore.
func (m *MemoryCommissionStore) FindCommission(_ context.Context, ledgerID int64) (CommissionRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[ledgerID]
	return r, ok, nil
}

// ---------------------------------------------------------------------------
// Milestone store
// ---------------------------------------------------------------------------

// MemoryMilestoneStore is an in-memory MilestoneStore.
type MemoryMilestoneStore struct {
	mu     sync.Mutex
	states map[int64]InviteState
}

var _ MilestoneStore = (*MemoryMilestoneStore)(nil)

// NewMemoryMilestoneStore returns an empty in-memory MilestoneStore.
func NewMemoryMilestoneStore() *MemoryMilestoneStore {
	return &MemoryMilestoneStore{states: make(map[int64]InviteState)}
}

// SeedState registers an inviter's invite_count / invite_reward_level. It is a
// test helper.
func (m *MemoryMilestoneStore) SeedState(inviterID int64, state InviteState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[inviterID] = state
}

// State returns the stored InviteState and whether it exists, for assertions.
func (m *MemoryMilestoneStore) State(inviterID int64) (InviteState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.states[inviterID]
	return s, ok
}

// InviteState implements MilestoneStore.
func (m *MemoryMilestoneStore) InviteState(_ context.Context, inviterID int64) (InviteState, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.states[inviterID]
	return s, ok, nil
}

// SetRewardLevel implements MilestoneStore.
func (m *MemoryMilestoneStore) SetRewardLevel(_ context.Context, inviterID int64, level int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.states[inviterID]
	if !ok {
		return nil
	}
	s.RewardLevel = level
	m.states[inviterID] = s
	return nil
}

// MemoryGroupGranter is an in-memory GroupGranter double.
type MemoryGroupGranter struct {
	mu    sync.Mutex
	names map[int64]string // group_id -> display name
	errs  map[int64]error  // group_id -> injected error (e.g. upgrade.ErrGroupUpgradeInvalid)
}

var _ GroupGranter = (*MemoryGroupGranter)(nil)

// NewMemoryGroupGranter returns an empty in-memory GroupGranter.
func NewMemoryGroupGranter() *MemoryGroupGranter {
	return &MemoryGroupGranter{
		names: make(map[int64]string),
		errs:  make(map[int64]error),
	}
}

// SeedGroup maps a group id to its display name. It is a test helper.
func (m *MemoryGroupGranter) SeedGroup(groupID int64, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.names[groupID] = name
}

// FailGroup injects an error for a group id (e.g. upgrade.ErrGroupUpgradeInvalid).
// It is a test helper.
func (m *MemoryGroupGranter) FailGroup(groupID int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errs[groupID] = err
}

// GrantFree implements GroupGranter.
func (m *MemoryGroupGranter) GrantFree(_ context.Context, _ int64, groupID int64, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err, ok := m.errs[groupID]; ok {
		return "", err
	}
	return m.names[groupID], nil
}

// ---------------------------------------------------------------------------
// Inviter resolver
// ---------------------------------------------------------------------------

// MemoryInviterResolver is an in-memory InviterResolver.
type MemoryInviterResolver struct {
	mu     sync.Mutex
	byCode map[string]int64 // normalized code -> active inviter id
	ids    map[int64]bool   // existing member ids (any status)
}

var _ InviterResolver = (*MemoryInviterResolver)(nil)

// NewMemoryInviterResolver returns an empty in-memory InviterResolver.
func NewMemoryInviterResolver() *MemoryInviterResolver {
	return &MemoryInviterResolver{
		byCode: make(map[string]int64),
		ids:    make(map[int64]bool),
	}
}

// SeedActiveCode maps a normalized invite code to an active inviter id. It is
// a test helper.
func (m *MemoryInviterResolver) SeedActiveCode(normalizedCode string, userID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byCode[normalizedCode] = userID
	m.ids[userID] = true
}

// SeedID registers an existing member id (any status) for the uid path. It is
// a test helper.
func (m *MemoryInviterResolver) SeedID(userID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ids[userID] = true
}

// FindActiveByCode implements InviterResolver (exact, case-sensitive key match
// on the already-normalized code).
func (m *MemoryInviterResolver) FindActiveByCode(_ context.Context, normalizedCode string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	uid, ok := m.byCode[normalizedCode]
	return uid, ok, nil
}

// FindByID implements InviterResolver.
func (m *MemoryInviterResolver) FindByID(_ context.Context, userID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.ids[userID]
	return ok, nil
}

// ---------------------------------------------------------------------------
// Fixed-window counter
// ---------------------------------------------------------------------------

// MemoryFixedWindowCounter is an in-memory FixedWindowCounter: a simple
// per-(domain, identity) monotonic counter with no expiry (tests drive the
// identity's date part explicitly). It is not shared across processes and must
// not enforce limits in production.
type MemoryFixedWindowCounter struct {
	mu     sync.Mutex
	counts map[string]int
}

var _ FixedWindowCounter = (*MemoryFixedWindowCounter)(nil)

// NewMemoryFixedWindowCounter returns an empty in-memory counter.
func NewMemoryFixedWindowCounter() *MemoryFixedWindowCounter {
	return &MemoryFixedWindowCounter{counts: make(map[string]int)}
}

// IncrementFixedWindow implements FixedWindowCounter.
func (m *MemoryFixedWindowCounter) IncrementFixedWindow(_ context.Context, domain, identity string, _ int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := domain + ":" + identity
	m.counts[key]++
	return m.counts[key], nil
}

// Count returns the current counter value for (domain, identity), for
// assertions.
func (m *MemoryFixedWindowCounter) Count(domain, identity string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counts[domain+":"+identity]
}
