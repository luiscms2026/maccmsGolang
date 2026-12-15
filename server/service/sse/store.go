package sse

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store is the single seam between the pure SSE logic and Valkey. It bundles
// exactly the operations the SSE infrastructure needs: the global event-id
// counter, per-channel replay windows, Pub/Sub fan-out and the per-node lease
// sorted sets. The production ValkeyStore (go-redis + Lua) and the in-memory
// MemStore both implement it; tests run against MemStore.
type Store interface {
	// Sequence returns the next value of the global monotonic event-id counter
	// (Valkey INCR sse:seq). Ids are strictly increasing across all channels.
	Sequence(ctx context.Context) (int64, error)

	// WindowAppend writes ev into channel's replay window, trimming to
	// windowSize and refreshing the window TTL to ttlSec seconds. ev.ID must
	// already be set. It is atomic: the payload, index and trim marker move
	// together (Lua in Valkey, mutex-guarded in MemStore).
	WindowAppend(ctx context.Context, channel string, ev Event, windowSize, ttlSec int) error

	// WindowSince returns the window entries with id > lastID in ascending
	// order, plus the current trim marker (0 = never trimmed). Entries whose
	// index survives but whose payload expired are skipped (caller falls back
	// to resync/full pull), mirroring v11 EventWindow::readSince().
	WindowSince(ctx context.Context, channel string, lastID int64) (events []Event, trim int64, err error)

	// Publish broadcasts the serialized payload to channel's subscribers
	// (Valkey PUBLISH sse:chan:<channel>).
	Publish(ctx context.Context, channel, payload string) error

	// LeaseAcquire tries to take a connection slot for connID on node, first
	// purging expired leases (score <= now). Returns false when the node is at
	// maxConns. The lease expires at now+leaseTTL unless renewed.
	LeaseAcquire(ctx context.Context, node, connID string, leaseTTL int64, now, maxConns int64) (bool, error)
	// LeaseRenew extends connID's lease to now+leaseTTL (no-op if unknown).
	LeaseRenew(ctx context.Context, node, connID string, leaseTTL, now int64) error
	// LeaseRelease removes connID's slot (normal connection end).
	LeaseRelease(ctx context.Context, node, connID string) error
	// LeaseCount returns the live slot count on node after purging expired.
	LeaseCount(ctx context.Context, node string, now int64) (int64, error)
}

// PublishedMessage records one Publish call on MemStore, for assertions about
// the three-step publish order and payload.
type PublishedMessage struct {
	Channel string
	Payload string
}

// MemStore is the in-memory Store implementation. It models the exact Valkey
// semantics (sorted-set window with trim marker, lease sorted set) in pure Go,
// so it both serves as the synthetic test backend and as an in-process
// reference implementation. All access is mutex-guarded.
type MemStore struct {
	mu     sync.Mutex
	seq    int64
	wins   map[string]*memWindow
	pub    []PublishedMessage
	leases map[string]map[string]int64 // node -> connID -> expireAt (unix sec)
	nowFn  func() int64
}

type memWindow struct {
	idx       map[int64]struct{} // sorted-set members (id)
	data      map[int64]string   // hash field id -> payload JSON
	trim      int64              // max evicted id; 0 = never trimmed
	expiresAt int64              // unix sec; 0 = no TTL (not yet appended)
}

// NewMemStore returns an empty MemStore using the wall clock for window TTL.
func NewMemStore() *MemStore {
	return NewMemStoreWithClock(func() int64 { return time.Now().Unix() })
}

// NewMemStoreWithClock returns an empty MemStore using the given clock for
// window TTL expiry (injectable for deterministic tests).
func NewMemStoreWithClock(now func() int64) *MemStore {
	return &MemStore{
		wins:   map[string]*memWindow{},
		leases: map[string]map[string]int64{},
		nowFn:  now,
	}
}

// Published returns a copy of the recorded Publish calls (for assertions).
func (m *MemStore) Published() []PublishedMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PublishedMessage, len(m.pub))
	copy(out, m.pub)
	return out
}

func (m *MemStore) Sequence(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	return m.seq, nil
}

func (m *MemStore) WindowAppend(_ context.Context, channel string, ev Event, windowSize, ttlSec int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	w := m.windowLocked(channel)
	payload, err := marshalPayload(ev)
	if err != nil {
		return err
	}

	w.idx[ev.ID] = struct{}{}
	w.data[ev.ID] = string(payload)

	if windowSize > 0 && len(w.idx) > windowSize {
		overflow := len(w.idx) - windowSize
		ids := sortedKeys(w.idx)
		evicted := ids[:overflow]
		for _, id := range evicted {
			delete(w.idx, id)
			delete(w.data, id)
			if id > w.trim {
				w.trim = id
			}
		}
	}

	if ttlSec > 0 {
		w.expiresAt = m.nowFn() + int64(ttlSec)
	}
	return nil
}

func (m *MemStore) WindowSince(_ context.Context, channel string, lastID int64) ([]Event, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	w := m.windowLocked(channel)
	events := make([]Event, 0)
	for _, id := range sortedKeys(w.idx) {
		if id <= lastID {
			continue
		}
		raw, ok := w.data[id]
		if !ok {
			// Index hit but payload gone: skip (client falls back to resync).
			continue
		}
		ev, err := unmarshalPayload([]byte(raw))
		if err != nil {
			continue
		}
		events = append(events, ev)
	}
	return events, w.trim, nil
}

func (m *MemStore) Publish(_ context.Context, channel, payload string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pub = append(m.pub, PublishedMessage{Channel: channel, Payload: payload})
	return nil
}

func (m *MemStore) LeaseAcquire(_ context.Context, node, connID string, leaseTTL int64, now, maxConns int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	leases := m.nodeLeasesLocked(node)
	for id, exp := range leases {
		if exp <= now {
			delete(leases, id)
		}
	}
	if int64(len(leases)) >= maxConns {
		return false, nil
	}
	leases[connID] = now + leaseTTL
	return true, nil
}

func (m *MemStore) LeaseRenew(_ context.Context, node, connID string, leaseTTL, now int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	leases := m.nodeLeasesLocked(node)
	if _, ok := leases[connID]; ok {
		leases[connID] = now + leaseTTL
	}
	return nil
}

func (m *MemStore) LeaseRelease(_ context.Context, node, connID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.nodeLeasesLocked(node), connID)
	return nil
}

func (m *MemStore) LeaseCount(_ context.Context, node string, now int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	leases := m.nodeLeasesLocked(node)
	for id, exp := range leases {
		if exp <= now {
			delete(leases, id)
		}
	}
	return int64(len(leases)), nil
}

// windowLocked returns (and lazily creates) the channel window, purging it if
// its TTL has expired. Callers must hold m.mu.
func (m *MemStore) windowLocked(channel string) *memWindow {
	w, ok := m.wins[channel]
	if !ok {
		w = &memWindow{idx: map[int64]struct{}{}, data: map[int64]string{}}
		m.wins[channel] = w
		return w
	}
	if w.expiresAt != 0 && m.nowFn() >= w.expiresAt {
		w = &memWindow{idx: map[int64]struct{}{}, data: map[int64]string{}}
		m.wins[channel] = w
	}
	return w
}

// nodeLeasesLocked returns (and lazily creates) the node lease set. Callers
// must hold m.mu.
func (m *MemStore) nodeLeasesLocked(node string) map[string]int64 {
	leases, ok := m.leases[node]
	if !ok {
		leases = map[string]int64{}
		m.leases[node] = leases
	}
	return leases
}

func sortedKeys(idx map[int64]struct{}) []int64 {
	keys := make([]int64, 0, len(idx))
	for id := range idx {
		keys = append(keys, id)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}
