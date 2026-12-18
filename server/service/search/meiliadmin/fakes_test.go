package meiliadmin

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// ——— fake Meili Client ———

// fakeClient is an in-memory Client whose every method is scriptable, plus
// call recorders so tests can assert the request sequence and that a failed
// connectivity probe short-circuits the rest of status.
type fakeClient struct {
	mu sync.Mutex

	versionErr   error
	versionCalls int

	statsRes Stats
	statsErr error

	settingsRes Settings
	settingsErr error

	indexExistsRes bool
	indexExistsErr error

	ensureIndexErr error

	updateTaskUID int
	updateErr     error

	taskStatus string
	taskErr    error

	deleteAllErr   error
	deleteAllCalls int

	indexes   []Index
	listErr   error
	listCalls int

	deleteIndexErr error
	deleted        []string

	searchRes   SearchResult
	searchErr   error
	searchCalls []SearchParams

	addDocsErr error
	addedDocs  [][]map[string]any

	keyInfo KeyInfo
}

func (f *fakeClient) Version(context.Context) error {
	f.mu.Lock()
	f.versionCalls++
	f.mu.Unlock()
	return f.versionErr
}

func (f *fakeClient) Stats(context.Context, string) (Stats, error) {
	return f.statsRes, f.statsErr
}

func (f *fakeClient) GetSettings(context.Context, string) (Settings, error) {
	return f.settingsRes, f.settingsErr
}

func (f *fakeClient) IndexExists(context.Context, string) (bool, error) {
	return f.indexExistsRes, f.indexExistsErr
}

func (f *fakeClient) EnsureIndex(context.Context, string, string) error {
	return f.ensureIndexErr
}

func (f *fakeClient) UpdateSettings(context.Context, string, map[string]any) (int, error) {
	return f.updateTaskUID, f.updateErr
}

func (f *fakeClient) GetTask(context.Context, int) (string, error) {
	return f.taskStatus, f.taskErr
}

func (f *fakeClient) DeleteAllDocuments(context.Context, string) error {
	f.mu.Lock()
	f.deleteAllCalls++
	f.mu.Unlock()
	return f.deleteAllErr
}

func (f *fakeClient) ListIndexes(_ context.Context, _ int) ([]Index, error) {
	f.mu.Lock()
	f.listCalls++
	f.mu.Unlock()
	return f.indexes, f.listErr
}

func (f *fakeClient) DeleteIndex(_ context.Context, uid string) error {
	f.mu.Lock()
	f.deleted = append(f.deleted, uid)
	f.mu.Unlock()
	return f.deleteIndexErr
}

func (f *fakeClient) Search(_ context.Context, _ string, p SearchParams) (SearchResult, error) {
	f.mu.Lock()
	f.searchCalls = append(f.searchCalls, p)
	f.mu.Unlock()
	return f.searchRes, f.searchErr
}

func (f *fakeClient) AddOrUpdateDocuments(_ context.Context, _ string, docs []map[string]any) error {
	f.mu.Lock()
	f.addedDocs = append(f.addedDocs, docs)
	f.mu.Unlock()
	return f.addDocsErr
}

func (f *fakeClient) KeyInfo() KeyInfo { return f.keyInfo }

func (f *fakeClient) searchCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.searchCalls)
}

// ——— fake ContentSource ———

// fakeSource is an in-memory ContentSource: visible rows per mid, plus an
// optional first-call gate so a concurrent-reindex test can hold the lock.
type fakeSource struct {
	mu     sync.Mutex
	counts map[int]int
	rows   map[int][]meilisync.Row
	errors map[int]error // per-mid error returned by both VisibleCount and VisibleBatch

	blockOnce chan struct{} // when set, the first VisibleCount blocks until closed
	blocked   sync.Once
}

func newFakeSource() *fakeSource {
	return &fakeSource{counts: map[int]int{}, rows: map[int][]meilisync.Row{}, errors: map[int]error{}}
}

func (s *fakeSource) VisibleCount(_ context.Context, mid int) (int, error) {
	if s.blockOnce != nil {
		s.blocked.Do(func() { <-s.blockOnce })
	}
	if err := s.errors[mid]; err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if n, ok := s.counts[mid]; ok {
		return n, nil
	}
	return len(s.rows[mid]), nil
}

func (s *fakeSource) VisibleBatch(_ context.Context, mid int, afterID int, limit int) ([]meilisync.Row, error) {
	if err := s.errors[mid]; err != nil {
		return nil, err
	}
	s.mu.Lock()
	rows := append([]meilisync.Row(nil), s.rows[mid]...)
	s.mu.Unlock()

	sort.SliceStable(rows, func(i, j int) bool { return rowID(rows[i]) < rowID(rows[j]) })

	var out []meilisync.Row
	for _, r := range rows {
		if rowID(r) <= afterID {
			continue
		}
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// ——— fake LockStore ———

// memLockStore reproduces SET NX EX + release-Lua semantics with TTL expiry,
// against a controllable clock for the TTL-expiry test.
type memLockStore struct {
	mu   sync.Mutex
	now  func() time.Time
	keys map[string]memLockVal
}

type memLockVal struct {
	value  string
	expire time.Time
}

func newMemLockStore(now func() time.Time) *memLockStore {
	return &memLockStore{now: now, keys: map[string]memLockVal{}}
}

func (m *memLockStore) SetNX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.keys[key]; ok && m.now().Before(v.expire) {
		return false, nil
	}
	m.keys[key] = memLockVal{value: value, expire: m.now().Add(ttl)}
	return true, nil
}

func (m *memLockStore) CompareAndDelete(_ context.Context, key, expected string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.keys[key]
	if !ok {
		return false, nil
	}
	if m.now().After(v.expire) {
		delete(m.keys, key)
		return false, nil
	}
	if v.value != expected {
		return false, nil
	}
	delete(m.keys, key)
	return true, nil
}

func (m *memLockStore) Exists(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.keys[key]
	if !ok {
		return false, nil
	}
	if m.now().After(v.expire) {
		delete(m.keys, key)
		return false, nil
	}
	return true, nil
}

// ——— helpers ———

// newTestService builds a Service with a fake client + source + in-memory lock
// and the default naming (no prefix, lang default zh-Hans → content_zh-hans).
func newTestService(t *testing.T, client *fakeClient, src *fakeSource) *Service {
	t.Helper()
	naming := meilisync.NewIndexNaming(func() meilisync.Config {
		return meilisync.Config{IndexPrefix: "", DefaultLang: "zh-Hans"}
	})
	mapper := meilisync.NewDocumentMapper()
	reindex := NewReindexService(naming, client, mapper, src, meilisync.MeiliIndexSettings{})
	orphan := NewOrphanIndexService(naming, client)
	store := newMemLockStore(time.Now)
	lock := NewLock(store)
	svc := New(Deps{
		Naming:  naming,
		Client:  client,
		Reindex: reindex,
		Orphan:  orphan,
		Lock:    lock,
		Config:  func() Config { return Config{Enabled: true} },
	})
	return svc
}

func fullSettings() Settings {
	s := meilisync.MeiliIndexSettings{}
	return Settings{
		SearchableAttributes: append([]string(nil), s.SearchableAttributes()...),
		FilterableAttributes: append([]string(nil), s.FilterableAttributes()...),
	}
}
