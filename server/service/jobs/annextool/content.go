package annextool

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// ContentRow is one content-table row the init tool scans and the localize tool
// rewrites. Pics maps a field name (pic / pic_thumb / pic_slide) to its raw
// value; Content is the body that may contain <img> tags.
type ContentRow struct {
	Table     string
	ID        int64
	Pics      map[string]string
	Content   string
	UpdatedAt time.Time // zero = unset (used by the localize scope=date filter)
}

// ContentStore is the content-table persistence surface. It exposes raw field
// values; path normalization (own-disk URL, relative upload path, <img>
// extraction) and conditional-write rules stay in this package.
type ContentStore interface {
	// Rows returns the content rows for table ordered by id ascending.
	Rows(ctx context.Context, table string) ([]ContentRow, error)
	// UpdateField conditionally rewrites field (pic / pic_thumb / pic_slide /
	// content) from→to on row id, reporting whether the field still held from
	// (false = concurrent edit, skip).
	UpdateField(ctx context.Context, table string, id int64, field, from, to string) (bool, error)
}

// midToTable mirrors v11 ImageFieldScope::TABLES: the seven core content
// modules (manga is known but excluded from the localize whitelist).
var midToTable = map[int32]string{
	annex.MidVod:     "vod",
	annex.MidArt:     "art",
	annex.MidTopic:   "topic",
	annex.MidActor:   "actor",
	annex.MidRole:    "role",
	annex.MidWebsite: "website",
	annex.MidManga:   "manga",
}

// tableForMid returns the content table for a module mid, or "" when unknown.
func tableForMid(mid int32) string { return midToTable[mid] }

// localizeMids is the POST /admin/images/localize whitelist (v11
// ImageFieldScope::LOCALIZE_TABLES): the v10 module list, deliberately without
// manga.
var localizeMids = []int32{
	annex.MidVod, annex.MidArt, annex.MidTopic,
	annex.MidActor, annex.MidRole, annex.MidWebsite,
}

// isLocalizeSupported reports whether mid is in the localize whitelist.
func isLocalizeSupported(mid int32) bool {
	for _, m := range localizeMids {
		if m == mid {
			return true
		}
	}
	return false
}

// initScanSpec is one content table the init tool scans (v11
// AnnexToolService::INIT_SCAN).
type initScanSpec struct {
	table   string
	pics    []string
	content bool
}

// initScanTables lists the tables and fields the init tool scans, in scan
// order.
var initScanTables = []initScanSpec{
	{table: "vod", pics: []string{"pic", "pic_thumb", "pic_slide"}, content: true},
	{table: "art", pics: []string{"pic", "pic_thumb", "pic_slide"}, content: true},
	{table: "topic", pics: []string{"pic", "pic_thumb", "pic_slide"}, content: true},
	{table: "manga", pics: []string{"pic", "pic_thumb", "pic_slide"}, content: true},
	{table: "actor", pics: []string{"pic"}, content: true},
	{table: "role", pics: []string{"pic"}, content: true},
	{table: "website", pics: []string{"pic"}, content: true},
	{table: "type", pics: []string{"pic"}, content: false},
}

// MemoryContentStore is an in-memory ContentStore for tests and local dev.
type MemoryContentStore struct {
	mu   sync.RWMutex
	rows map[string]map[int64]*ContentRow
}

// NewMemoryContentStore returns an empty in-memory content store.
func NewMemoryContentStore() *MemoryContentStore {
	return &MemoryContentStore{rows: make(map[string]map[int64]*ContentRow)}
}

// Seed inserts (or overwrites) a content row (test helper). pics may be nil.
func (m *MemoryContentStore) Seed(table string, id int64, pics map[string]string, content string) {
	m.SeedRow(table, ContentRow{Table: table, ID: id, Pics: pics, Content: content})
}

// SeedRow inserts (or overwrites) a full content row (test helper, allows
// setting UpdatedAt for the scope=date filter).
func (m *MemoryContentStore) SeedRow(table string, r ContentRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tm := m.rows[table]
	if tm == nil {
		tm = make(map[int64]*ContentRow)
		m.rows[table] = tm
	}
	cp := make(map[string]string, len(r.Pics))
	for k, v := range r.Pics {
		cp[k] = v
	}
	r.Table = table
	r.Pics = cp
	tm[r.ID] = &r
}

// Rows implements ContentStore.
func (m *MemoryContentStore) Rows(_ context.Context, table string) ([]ContentRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tm := m.rows[table]
	ids := make([]int64, 0, len(tm))
	for id := range tm {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]ContentRow, 0, len(ids))
	for _, id := range ids {
		r := tm[id]
		cp := ContentRow{Table: r.Table, ID: r.ID, Content: r.Content, UpdatedAt: r.UpdatedAt, Pics: make(map[string]string, len(r.Pics))}
		for k, v := range r.Pics {
			cp.Pics[k] = v
		}
		out = append(out, cp)
	}
	return out, nil
}

// UpdateField implements ContentStore.
func (m *MemoryContentStore) UpdateField(_ context.Context, table string, id int64, field, from, to string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tm := m.rows[table]
	r, ok := tm[id]
	if !ok {
		return false, nil
	}
	if field == "content" {
		if r.Content != from {
			return false, nil
		}
		r.Content = to
		return true, nil
	}
	if r.Pics[field] != from {
		return false, nil
	}
	r.Pics[field] = to
	return true, nil
}
