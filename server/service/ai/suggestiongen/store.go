package suggestiongen

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
)

// Store is the persistence boundary for the suggestion generation slice. It
// covers only the operations that Generate/Regenerate need and that the sibling
// `suggestion.Repository` does not provide: reading one raw row, auto-picking
// content candidates, and the conditional failed-row rebind. The integrator
// implements it against the ai_suggestion and content (vod/art/manga) tables;
// tests use MemoryStore.
type Store interface {
	// Find returns the raw row by id, or (nil, nil) when absent.
	Find(ctx context.Context, id int64) (*suggestion.Suggestion, error)
	// PickContent returns up to limit content rids (status=1, not recycled)
	// that have no ai_suggestion row for (mid, type) of any status — v11
	// pickPending (issue #48): rejected/revoked rows never re-surface. Order is
	// content id DESC. limit < 1 returns nothing.
	PickContent(ctx context.Context, mid int64, typ string, limit int) ([]int64, error)
	// RebindFailed conditionally rebinds a failed pending row to a new task:
	// the equivalent of UPDATE ai_suggestion SET ai_task_id=?, prompt_version=?,
	// model=?, suggested_value=NULL, generation_error=NULL, confidence=NULL,
	// updated_at=? WHERE id=? AND status=pending AND ai_task_id=<oldTaskID>.
	// A 0-row match (concurrent regenerate/process won, or the row is gone) is
	// returned as ErrNotFailed (v11 rebindFailedRow → ai_suggestion_not_failed).
	RebindFailed(ctx context.Context, id int64, oldTaskID int64, in RebindInput) error
}

// contentKey is the (mid, rid) identity of one content row.
type contentKey struct {
	mid int64
	rid int64
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// emulates the semantics the GORM adapter must provide: pick excludes any
// suggestion row (all statuses), RebindFailed is a conditional update keyed on
// (id, status=pending, ai_task_id=old), and a single mutex serializes access.
type MemoryStore struct {
	mu          sync.Mutex
	nextID      int64
	suggestions map[int64]*suggestion.Suggestion
	pickable    map[contentKey]struct{}

	// Now produces the created_at / updated_at timestamps used by SeedSuggestion
	// defaults. Override in tests. Defaults to UTC now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		suggestions: make(map[int64]*suggestion.Suggestion),
		pickable:    make(map[contentKey]struct{}),
		nextID:      1,
		Now:         func() time.Time { return time.Now().UTC() },
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now().UTC()
}

// SeedContent marks the content row (mid, rid) as an auto-pick candidate when
// pickable is true (v11 content.status=1 AND recycled_at IS NULL), or removes it
// from the candidate set when false. Test/dev helper.
func (m *MemoryStore) SeedContent(mid, rid int64, pickable bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := contentKey{mid: mid, rid: rid}
	if pickable {
		m.pickable[k] = struct{}{}
	} else {
		delete(m.pickable, k)
	}
}

// SeedSuggestion inserts an arbitrary raw row and returns its assigned id. It
// lets tests stage a failed pending row (generation_error set) without going
// through Enqueue. Test/dev helper.
func (m *MemoryStore) SeedSuggestion(row suggestion.Suggestion) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.nextID
	}
	if row.ID >= m.nextID {
		m.nextID = row.ID + 1
	}
	if row.CreatedAt == "" {
		row.CreatedAt = m.now().Format(suggestion.DateTimeLayout)
	}
	if row.UpdatedAt == "" {
		row.UpdatedAt = row.CreatedAt
	}
	m.suggestions[row.ID] = cloneSuggestion(&row)
	return row.ID
}

// Snapshot returns a defensive copy of the row by id, or nil. Test helper.
func (m *MemoryStore) Snapshot(id int64) *suggestion.Suggestion {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.suggestions[id]
	if r == nil {
		return nil
	}
	return cloneSuggestion(r)
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int64) (*suggestion.Suggestion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.suggestions[id]
	if r == nil {
		return nil, nil
	}
	return cloneSuggestion(r), nil
}

// PickContent implements Store. Candidates are the pickable content rows for
// mid whose rid has no suggestion row for (mid, type) of any status, ordered by
// rid DESC and capped at limit (v11 pickPending id DESC LIMIT batch_size).
func (m *MemoryStore) PickContent(_ context.Context, mid int64, typ string, limit int) ([]int64, error) {
	if limit < 1 {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	suggested := make(map[int64]struct{})
	for _, r := range m.suggestions {
		if r.Mid == mid && r.Type == typ {
			suggested[r.RID] = struct{}{}
		}
	}

	rids := make([]int64, 0)
	for k := range m.pickable {
		if k.mid != mid {
			continue
		}
		if _, ok := suggested[k.rid]; ok {
			continue
		}
		rids = append(rids, k.rid)
	}
	sort.Slice(rids, func(i, j int) bool { return rids[i] > rids[j] })
	if len(rids) > limit {
		rids = rids[:limit]
	}
	return rids, nil
}

// RebindFailed implements Store. The conditional update is applied under the
// store mutex; a missing row or a (status, ai_task_id) mismatch returns
// ErrNotFailed, mirroring v11's 0-row conditional UPDATE.
func (m *MemoryStore) RebindFailed(_ context.Context, id int64, oldTaskID int64, in RebindInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	r := m.suggestions[id]
	if r == nil || r.Status != suggestion.StatusPending || r.AITaskID != oldTaskID {
		return ErrNotFailed
	}
	r.AITaskID = in.AITaskID
	r.PromptVersion = in.PromptVersion
	r.Model = in.Model
	r.SuggestedValue = nil
	r.GenerationError = nil
	r.Confidence = nil
	r.UpdatedAt = in.UpdatedAt
	return nil
}

// cloneSuggestion returns a defensive copy of a row (pointer fields are copied
// by value, so mutation of the copy cannot reach the stored row).
func cloneSuggestion(r *suggestion.Suggestion) *suggestion.Suggestion {
	if r == nil {
		return nil
	}
	c := *r
	c.SuggestedValue = cloneStringPtr(r.SuggestedValue)
	c.GenerationError = cloneStringPtr(r.GenerationError)
	c.Confidence = cloneFloatPtr(r.Confidence)
	c.ProcessedBy = cloneIntPtr(r.ProcessedBy)
	c.ProcessedAt = cloneStringPtr(r.ProcessedAt)
	c.RevertedBy = cloneIntPtr(r.RevertedBy)
	c.RevertedAt = cloneStringPtr(r.RevertedAt)
	return &c
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneIntPtr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
