package recommendflow

import (
	"context"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
)

// memRepo is an in-memory recommend.Repository for tests.
type memRepo struct {
	prefer    map[int64][]int16
	cands     map[int][]recommend.Candidate
	preferErr error
	candsErr  error

	// candidateCalls records how many times Candidates was invoked (per mid),
	// used to assert cache hits skip the compute step.
	mu             sync.Mutex
	candidateCalls map[int]int
}

func (m *memRepo) PreferTypeIDs(_ context.Context, userID int64) ([]int16, error) {
	if m.preferErr != nil {
		return nil, m.preferErr
	}
	return append([]int16(nil), m.prefer[userID]...), nil
}

func (m *memRepo) Candidates(_ context.Context, mid int, typeIDs []int16) ([]recommend.Candidate, error) {
	if m.candsErr != nil {
		return nil, m.candsErr
	}
	m.mu.Lock()
	if m.candidateCalls == nil {
		m.candidateCalls = map[int]int{}
	}
	m.candidateCalls[mid]++
	m.mu.Unlock()

	all := m.cands[mid]
	if len(typeIDs) == 0 {
		return append([]recommend.Candidate(nil), all...), nil
	}
	want := make(map[int16]struct{}, len(typeIDs))
	for _, id := range typeIDs {
		want[id] = struct{}{}
	}
	out := make([]recommend.Candidate, 0, len(all))
	for _, c := range all {
		if _, ok := want[c.TypeID]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memRepo) candidateCallCount(mid int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.candidateCalls[mid]
}

// memCache is an in-memory Cache.
type memCache struct {
	mu      sync.Mutex
	entries map[string][]recommend.Item
	fail    error
}

func newMemCache() *memCache {
	return &memCache{entries: map[string][]recommend.Item{}}
}

func (m *memCache) Get(_ context.Context, key string) ([]recommend.Item, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, false, m.fail
	}
	items, ok := m.entries[key]
	if !ok {
		return nil, false, nil
	}
	return append([]recommend.Item(nil), items...), true, nil
}

func (m *memCache) Set(_ context.Context, key string, items []recommend.Item, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.entries[key] = append([]recommend.Item(nil), items...)
	return nil
}

func (m *memCache) keyCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

// memVersion is an in-memory Version.
type memVersion struct {
	mu   sync.Mutex
	vers map[string]int64
}

func newMemVersion() *memVersion {
	return &memVersion{vers: map[string]int64{}}
}

func (v *memVersion) Version(_ context.Context, domain string) (int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ver := v.vers[domain]
	if ver == 0 {
		return 1, nil
	}
	return ver, nil
}

// bump increments the domain version (v11 bumpDomain semantics: missing → 2,
// else +1), so the next cache key changes.
func (v *memVersion) bump(domain string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.vers[domain] == 0 {
		v.vers[domain] = 2
		return
	}
	v.vers[domain]++
}

// memRateStore is an in-memory RateStore reproducing the v11 INCR+EXPIRE Lua
// semantics with window expiry, plus a fail field to simulate a Valkey outage.
type memRateStore struct {
	mu     sync.Mutex
	counts map[string]int64
	expiry map[string]time.Time
	now    func() time.Time
	fail   error
}

func newMemRateStore(now func() time.Time) *memRateStore {
	if now == nil {
		now = time.Now
	}
	return &memRateStore{
		counts: map[string]int64{},
		expiry: map[string]time.Time{},
		now:    now,
	}
}

func (m *memRateStore) IncrementFixedWindow(_ context.Context, key string, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return 0, m.fail
	}
	now := m.now()
	if exp, ok := m.expiry[key]; ok && !now.Before(exp) {
		delete(m.counts, key)
		delete(m.expiry, key)
	}
	m.counts[key]++
	if _, ok := m.expiry[key]; !ok {
		m.expiry[key] = now.Add(window)
	}
	return m.counts[key], nil
}

func (m *memRateStore) TTL(_ context.Context, key string, window time.Duration) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return window
	}
	now := m.now()
	exp, ok := m.expiry[key]
	if !ok || !now.Before(exp) {
		return window
	}
	return exp.Sub(now)
}

// recordingLimiter is a Limiter that records every Assert call, for asserting
// that an invalid mid is rejected without touching the rate window.
type recordingLimiter struct {
	calls int
	err   error
}

func (l *recordingLimiter) Assert(_ context.Context, _ string) error {
	l.calls++
	return l.err
}
