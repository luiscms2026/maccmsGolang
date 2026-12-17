package cjnode

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is an in-memory implementation of both NodeStore and
// ContentStore. It is intended for tests and local development only; it is not
// shared across processes and must not be used to persist real data. The
// three conditional content operations (InsertURLIfNew, AdvanceContent,
// CompleteContent) and the node-delete cascade are all performed under a
// single mutex so their atomicity faithfully models the v11 single-transaction
// semantics.
type MemoryStore struct {
	mu       sync.RWMutex
	nodes    map[int64]Node
	nextNode int64
	contents map[int64]ContentRow
	nextCont int64
	history  map[string]string // md5 -> created_at
	now      func() string
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		nodes:    make(map[int64]Node),
		nextNode: 1,
		contents: make(map[int64]ContentRow),
		nextCont: 1,
		history:  make(map[string]string),
	}
}

// SetNow overrides the timestamp source (for deterministic created_at tests).
func (m *MemoryStore) SetNow(fn func() string) { m.now = fn }

func (m *MemoryStore) timestamp() string {
	if m.now != nil {
		return m.now()
	}
	return time.Now().Format("2006-01-02 15:04:05")
}

// SeedNode registers a pre-existing cj_node row (used by tests to stage update
// scenarios). The id is taken from node.ID.
func (m *MemoryStore) SeedNode(node Node) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if node.ID >= m.nextNode {
		m.nextNode = node.ID + 1
	}
	m.nodes[node.ID] = *cloneNode(&node)
}

// SeedContent registers a pre-existing cj_content row (used by tests to stage
// three-stage scenarios).
func (m *MemoryStore) SeedContent(row ContentRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID >= m.nextCont {
		m.nextCont = row.ID + 1
	}
	m.contents[row.ID] = cloneContentRow(row)
}

// SeedHistory registers a pre-existing cj_history fingerprint (used by tests to
// stage an already-collected URL).
func (m *MemoryStore) SeedHistory(url string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.history[URLFingerprint(url)] = m.timestamp()
}

// --- NodeStore ---

// FindNode implements NodeStore.
func (m *MemoryStore) FindNode(_ context.Context, id int64) (*Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.nodes[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneNode(&n), nil
}

// InsertNode implements NodeStore.
func (m *MemoryStore) InsertNode(_ context.Context, node Node) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextNode
	m.nextNode++
	node.ID = id
	ts := m.timestamp()
	if node.CreatedAt == "" {
		node.CreatedAt = ts
	}
	node.UpdatedAt = ts
	m.nodes[id] = *cloneNode(&node)
	return id, nil
}

// UpdateNode implements NodeStore.
func (m *MemoryStore) UpdateNode(_ context.Context, id int64, patch NodeWrite) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.nodes[id]
	if !ok {
		return ErrNotFound
	}
	applyPatch(&n, patch)
	n.UpdatedAt = m.timestamp()
	m.nodes[id] = *cloneNode(&n)
	return nil
}

// DeleteNode implements NodeStore: it removes the node and cascades its
// cj_content rows and their cj_history fingerprints (v11 CjNodeService::delete).
func (m *MemoryStore) DeleteNode(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.nodes[id]; !ok {
		return ErrNotFound
	}
	for _, c := range m.contents {
		if c.NodeID == id {
			delete(m.history, URLFingerprint(c.URL))
			delete(m.contents, c.ID)
		}
	}
	delete(m.nodes, id)
	return nil
}

// ListNode implements NodeStore.
func (m *MemoryStore) ListNode(_ context.Context, page, perPage int) ([]Node, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total := int64(len(m.nodes))
	nodes := make([]Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		nodes = append(nodes, *cloneNode(&n))
	}
	sortNodesDesc(nodes)

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= len(nodes) {
		return []Node{}, total, nil
	}
	end := start + perPage
	if end > len(nodes) {
		end = len(nodes)
	}
	return nodes[start:end], total, nil
}

// --- ContentStore ---

// ListContentIDs implements ContentStore.
func (m *MemoryStore) ListContentIDs(_ context.Context, nodeID int64, status, limit int) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := m.contentIDsAsc(nodeID, status)
	if limit >= 0 && limit < len(ids) {
		ids = ids[:limit]
	}
	return ids, nil
}

// ListContentIDsIn implements ContentStore.
func (m *MemoryStore) ListContentIDsIn(_ context.Context, nodeID int64, status int, ids []int64) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	want := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	out := make([]int64, 0, len(ids))
	for _, id := range m.contentIDsAsc(nodeID, status) {
		if _, ok := want[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
}

// ListContentIDsAfter implements ContentStore.
func (m *MemoryStore) ListContentIDsAfter(_ context.Context, nodeID int64, status int, afterID int64, limit int) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := m.contentIDsAsc(nodeID, status)
	out := make([]int64, 0, limit)
	for _, id := range ids {
		if id > afterID {
			out = append(out, id)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// contentIDsAsc returns the ascending-by-id ids of the node's rows in the
// given status. Caller must hold at least the read lock.
func (m *MemoryStore) contentIDsAsc(nodeID int64, status int) []int64 {
	ids := make([]int64, 0)
	for _, c := range m.contents {
		if c.NodeID == nodeID && c.Status == status {
			ids = append(ids, c.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// InsertURLIfNew implements ContentStore: it claims the md5(url) history slot
// and, only when it is new, inserts a status=1 content row.
func (m *MemoryStore) InsertURLIfNew(_ context.Context, nodeID int64, url, title string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	md5 := URLFingerprint(url)
	if _, exists := m.history[md5]; exists {
		return false, nil
	}
	m.history[md5] = m.timestamp()
	id := m.nextCont
	m.nextCont++
	m.contents[id] = ContentRow{
		ID:        id,
		NodeID:    nodeID,
		Status:    StatusPendingContent,
		URL:       url,
		Title:     title,
		Data:      map[string]any{},
		CreatedAt: m.timestamp(),
	}
	return true, nil
}

// AdvanceContent implements ContentStore: status 1→2 conditional update.
func (m *MemoryStore) AdvanceContent(_ context.Context, contentID int64, data map[string]any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.contents[contentID]
	if !ok || c.Status != StatusPendingContent {
		return false, nil
	}
	c.Status = StatusPendingPublish
	c.Data = cloneData(data)
	m.contents[contentID] = c
	return true, nil
}

// CompleteContent implements ContentStore: status 2→3 conditional update.
func (m *MemoryStore) CompleteContent(_ context.Context, contentID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.contents[contentID]
	if !ok || c.Status != StatusPendingPublish {
		return false, nil
	}
	c.Status = StatusPublished
	m.contents[contentID] = c
	return true, nil
}

// ListContent implements ContentStore.
func (m *MemoryStore) ListContent(_ context.Context, nodeID int64, status *int, page, perPage int) ([]ContentRow, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := make([]ContentRow, 0)
	for _, c := range m.contents {
		if c.NodeID != nodeID {
			continue
		}
		if status != nil && c.Status != *status {
			continue
		}
		rows = append(rows, cloneContentRow(c))
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	total := int64(len(rows))

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []ContentRow{}, total, nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end], total, nil
}

// FindContent implements ContentStore.
func (m *MemoryStore) FindContent(_ context.Context, id int64) (*ContentRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.contents[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := cloneContentRow(c)
	return &cp, nil
}

// DeleteContent implements ContentStore: delete the node's rows (all, or the
// given ids that belong to the node) and cascade their cj_history fingerprints.
func (m *MemoryStore) DeleteContent(_ context.Context, nodeID int64, ids []int64, all bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := 0
	if all {
		for id, c := range m.contents {
			if c.NodeID == nodeID {
				delete(m.history, URLFingerprint(c.URL))
				delete(m.contents, id)
				deleted++
			}
		}
		return deleted, nil
	}
	want := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	for id, c := range m.contents {
		if c.NodeID != nodeID {
			continue
		}
		if _, ok := want[id]; !ok {
			continue
		}
		delete(m.history, URLFingerprint(c.URL))
		delete(m.contents, id)
		deleted++
	}
	return deleted, nil
}

// --- helpers ---

func cloneContentRow(c ContentRow) ContentRow {
	c.Data = cloneData(c.Data)
	return c
}

func cloneData(d map[string]any) map[string]any {
	if d == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(d))
	for k, v := range d {
		out[k] = v
	}
	return out
}
