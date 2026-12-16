package typeextend

import (
	"context"
	"sync"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the `type` rows (mid/pid/extend), the
// `type_i18n.extend` translation rows (keyed by (id, lang), the default
// language never stored) and the options dictionary.
type MemoryStore struct {
	mu   sync.RWMutex
	byID map[int32]*TypeRow
	trs  map[int32]map[string]map[string]any
	opts map[string][]string
}

// NewMemoryStore returns an in-memory store seeded with the given types.
func NewMemoryStore(seed ...TypeRow) *MemoryStore {
	m := &MemoryStore{
		byID: make(map[int32]*TypeRow, len(seed)),
		trs:  make(map[int32]map[string]map[string]any),
		opts: make(map[string][]string),
	}
	for _, t := range seed {
		cp := t
		m.byID[cp.ID] = &cp
	}
	return m
}

// SetType records (or overwrites) a type row. It is a test/dev helper.
func (m *MemoryStore) SetType(t TypeRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := t
	m.byID[cp.ID] = &cp
}

// SetTranslationExtend records the type_i18n.extend JSON object for (id, lang).
// It is a test/dev helper; passing a nil or empty extend removes the row.
func (m *MemoryStore) SetTranslationExtend(id int32, lang string, extend map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(extend) == 0 {
		if m.trs[id] != nil {
			delete(m.trs[id], lang)
		}
		return
	}
	if m.trs[id] == nil {
		m.trs[id] = make(map[string]map[string]any)
	}
	m.trs[id][lang] = extend
}

// SetOption records the options-dictionary value for key. It is a test/dev
// helper.
func (m *MemoryStore) SetOption(key string, values []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opts[key] = values
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int32) (*TypeRow, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.byID[id]
	if !ok {
		return nil, false, nil
	}
	cp := *t
	return &cp, true, nil
}

// TranslationExtend implements Store.
func (m *MemoryStore) TranslationExtend(_ context.Context, id int32, lang string) (map[string]any, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	extend, ok := m.trs[id][lang]
	if !ok || len(extend) == 0 {
		return nil, false, nil
	}
	cp := make(map[string]any, len(extend))
	for k, v := range extend {
		cp[k] = v
	}
	return cp, true, nil
}

// Option implements Store.
func (m *MemoryStore) Option(_ context.Context, key string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.opts[key]
	if src == nil {
		return nil, nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out, nil
}
