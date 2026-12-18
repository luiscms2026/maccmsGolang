package shortdrama

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store for tests and local development. It
// simulates the published vod subset and the like-count / viewer-vote lookups
// with synthetic data only; it must not be used to persist real data.
type MemoryStore struct {
	mu        sync.Mutex
	vods      map[int64]Vod
	published map[int64]bool
	ups       map[int64]int64             // vod id -> up count
	votes     map[string]map[int64]string // identity -> (vod id -> direction)
	feedErr   error
	likeErr   error
	voteErr   error
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		vods:      make(map[int64]Vod),
		published: make(map[int64]bool),
		ups:       make(map[int64]int64),
		votes:     make(map[string]map[int64]string),
	}
}

// SeedVod adds a vod row. published controls whether the row is returned by
// FeedVods (published = status==1 && recycled_at IS NULL); an unpublished row
// models a delisted / pending / rejected / draft / scheduled vod (下架).
func (m *MemoryStore) SeedVod(id int64, name string, hits int64, published bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vods[id] = Vod{ID: id, Name: name, Hits: hits}
	m.published[id] = published
}

// SetLikeCount sets the displayed up count for a vod id.
func (m *MemoryStore) SetLikeCount(id, up int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ups[id] = up
}

// SetViewerVote sets the vote direction for an identity on a vod id. Pass ""
// to clear.
func (m *MemoryStore) SetViewerVote(identity string, id int64, direction string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.votes[identity] == nil {
		m.votes[identity] = make(map[int64]string)
	}
	if direction == "" {
		delete(m.votes[identity], id)
		return
	}
	m.votes[identity][id] = direction
}

// SetFeedErr installs a test hook returned by FeedVods.
func (m *MemoryStore) SetFeedErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.feedErr = err
}

// SetLikeErr installs a test hook returned by LikeCounts.
func (m *MemoryStore) SetLikeErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.likeErr = err
}

// SetVoteErr installs a test hook returned by ViewerVotes.
func (m *MemoryStore) SetVoteErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.voteErr = err
}

// FeedVods implements Store: published vods of typeID after `after`, ordered
// hits DESC, id DESC. The MemoryStore is type-agnostic (every seeded published
// vod belongs to any positive type id), which is sufficient to test the
// service's cursor and enrichment logic; the real type filter lives in the
// GORM adapter.
func (m *MemoryStore) FeedVods(_ context.Context, typeID int64, after Cursor, limit int) ([]Vod, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.feedErr != nil {
		return nil, m.feedErr
	}
	if typeID <= 0 {
		return nil, nil
	}
	var rows []Vod
	for _, v := range m.vods {
		if !m.published[v.ID] {
			continue
		}
		// Strictly-after the cursor under ORDER BY hits DESC, id DESC: a row
		// is skipped when it sorts at or before `after`. The zero cursor means
		// "from the beginning", so no row is skipped.
		if after != (Cursor{}) && (v.Hits > after.Hits || (v.Hits == after.Hits && v.ID >= after.ID)) {
			continue
		}
		rows = append(rows, v)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Hits != rows[j].Hits {
			return rows[i].Hits > rows[j].Hits
		}
		return rows[i].ID > rows[j].ID
	})
	if limit <= 0 {
		return []Vod{}, nil
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// LikeCounts implements Store.
func (m *MemoryStore) LikeCounts(_ context.Context, ids []int64) (map[int64]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.likeErr != nil {
		return nil, m.likeErr
	}
	out := make(map[int64]int64, len(ids))
	for _, id := range ids {
		if up, ok := m.ups[id]; ok {
			out[id] = up
		}
	}
	return out, nil
}

// ViewerVotes implements Store.
func (m *MemoryStore) ViewerVotes(_ context.Context, ids []int64, userID int64, identity string) (map[int64]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.voteErr != nil {
		return nil, m.voteErr
	}
	out := make(map[int64]string)
	byIdentity := m.votes[identity]
	for _, id := range ids {
		if dir, ok := byIdentity[id]; ok {
			out[id] = dir
		}
	}
	return out, nil
}
