package contentseo

import (
	"context"
	"errors"
	"sync"
	"time"
)

// DateTimeLayout is the v11 `date('Y-m-d H:i:s')` layout used for the
// seo_ai_result created_at / updated_at columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// Store is the persistence boundary for the content-SEO slice. The integrator
// implements it against the vod/art/manga content tables, the content taxonomy
// (type / content_tag) and the seo_ai_result table; MemoryStore backs tests
// and local dev. The GORM adapter is left to the integrator (same stance as the
// sibling ai/suggestion, ai/cover and ai/contentgen slices).
type Store interface {
	// FindContent returns the content row for (mid, rid), or (nil, false, nil)
	// when absent. Content is the raw column snapshot (name/sub/content/blurb/
	// year/area/lang); the service strips tags and $$$ from Content.
	FindContent(ctx context.Context, mid, rid int64) (*Content, bool, error)
	// ClassNames returns the category (class) names for (mid, rid) in display
	// order (v11 ContentTaxonomyReader::classNames).
	ClassNames(ctx context.Context, mid, rid int64) ([]string, error)
	// TagNames returns the tag names for (mid, rid) (v11 ContentTaxonomyReader::tagNames).
	TagNames(ctx context.Context, mid, rid int64) ([]string, error)
	// FindResult returns the seo_ai_result row for (mid, rid, lang), or
	// (nil, nil) when none.
	FindResult(ctx context.Context, mid, rid int64, lang string) (*Row, error)
	// UpsertResult inserts or updates the seo_ai_result row keyed by the
	// (mid, rid, lang) unique key. On insert it must assign id and created_at
	// (obj_uuid = ''); on update it must keep id and created_at and refresh the
	// remaining columns (v11 persist()).
	UpsertResult(ctx context.Context, row Row) error
}

type contentKey struct {
	mid int64
	rid int64
}

type resultKey struct {
	mid  int64
	rid  int64
	lang string
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the (mid, rid, lang) unique key of seo_ai_result: an
// UpsertResult on an existing key updates the row in place (keeping id and
// created_at), a new key inserts with an assigned id and created_at.
type MemoryStore struct {
	mu      sync.Mutex
	nextID  int64
	content map[contentKey]*Content
	classes map[contentKey][]string
	tags    map[contentKey][]string
	results map[resultKey]*Row

	// Now produces the created_at timestamp used by UpsertResult on insert.
	// Override in tests. Defaults to UTC now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		nextID:  1,
		content: make(map[contentKey]*Content),
		classes: make(map[contentKey][]string),
		tags:    make(map[contentKey][]string),
		results: make(map[resultKey]*Row),
		Now:     func() time.Time { return time.Now().UTC() },
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now().UTC()
}

// SeedContent inserts (or replaces) the content row for (mid, rid). Test/dev helper.
func (m *MemoryStore) SeedContent(mid, rid int64, c Content) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := c
	m.content[contentKey{mid: mid, rid: rid}] = &cp
}

// SeedClassNames sets the category names for (mid, rid). Test/dev helper.
func (m *MemoryStore) SeedClassNames(mid, rid int64, names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.classes[contentKey{mid: mid, rid: rid}] = cloneStrings(names)
}

// SeedTagNames sets the tag names for (mid, rid). Test/dev helper.
func (m *MemoryStore) SeedTagNames(mid, rid int64, names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tags[contentKey{mid: mid, rid: rid}] = cloneStrings(names)
}

// FindContent implements Store.
func (m *MemoryStore) FindContent(_ context.Context, mid, rid int64) (*Content, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.content[contentKey{mid: mid, rid: rid}]
	if !ok {
		return nil, false, nil
	}
	cp := *c
	return &cp, true, nil
}

// ClassNames implements Store.
func (m *MemoryStore) ClassNames(_ context.Context, mid, rid int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneStrings(m.classes[contentKey{mid: mid, rid: rid}]), nil
}

// TagNames implements Store.
func (m *MemoryStore) TagNames(_ context.Context, mid, rid int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneStrings(m.tags[contentKey{mid: mid, rid: rid}]), nil
}

// FindResult implements Store.
func (m *MemoryStore) FindResult(_ context.Context, mid, rid int64, lang string) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.results[resultKey{mid: mid, rid: rid, lang: lang}]
	if !ok {
		return nil, nil
	}
	cp := *r
	return &cp, nil
}

// UpsertResult implements Store. It emulates the (mid, rid, lang) unique key:
// an existing row is updated in place (id/created_at preserved), a new row gets
// an assigned id and a fresh created_at with obj_uuid cleared (v11 persist()).
func (m *MemoryStore) UpsertResult(_ context.Context, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := resultKey{mid: row.Mid, rid: row.RID, lang: row.Lang}
	if existing, ok := m.results[key]; ok {
		row.ID = existing.ID
		row.CreatedAt = existing.CreatedAt
		row.ObjUUID = existing.ObjUUID
		m.results[key] = &row
		return nil
	}
	row.ID = m.nextID
	m.nextID++
	row.CreatedAt = m.now().Format(DateTimeLayout)
	row.ObjUUID = ""
	m.results[key] = &row
	return nil
}

// RowCount returns the number of stored seo_ai_result rows. Test helper.
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.results)
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// nilStore is the nil-store fallback: every operation fails (fail closed).
type nilStore struct{}

func (nilStore) FindContent(context.Context, int64, int64) (*Content, bool, error) {
	return nil, false, errors.New("contentseo: store not configured")
}
func (nilStore) ClassNames(context.Context, int64, int64) ([]string, error) {
	return nil, errors.New("contentseo: store not configured")
}
func (nilStore) TagNames(context.Context, int64, int64) ([]string, error) {
	return nil, errors.New("contentseo: store not configured")
}
func (nilStore) FindResult(context.Context, int64, int64, string) (*Row, error) {
	return nil, errors.New("contentseo: store not configured")
}
func (nilStore) UpsertResult(context.Context, Row) error {
	return errors.New("contentseo: store not configured")
}
