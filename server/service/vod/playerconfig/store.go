package playerconfig

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// Row is the union row of the three dictionary tables. Only the columns a kind
// actually carries are populated by build; the formatter reads the same subset.
// Target/ParseURL/IsParse/Tip are top-level columns of player only (downloader
// carries them inside Options).
type Row struct {
	ID        int32
	Code      string
	Name      string
	ShowName  string
	Status    int
	Sort      int
	Target    int
	ParseURL  string
	IsParse   int
	Tip       string
	Options   Options
	CreatedAt *time.Time
	UpdatedAt *time.Time
}

// Store is the persistence boundary for the three dictionary tables plus their
// reference checks (vod_play_source / vod_down_source). A GORM adapter
// implements it in production; MemoryStore backs tests and local development.
//
// Codes are matched case-insensitively (the utf8mb4_0900_ai_ci collation of the
// code / flag / server columns). Insert reports ErrCodeConflict on the uk_code
// unique-key conflict; the service maps it to the kind's *code_duplicate code.
type Store interface {
	// List returns rows ordered by (sort ASC, id ASC), paginated.
	List(ctx context.Context, kind Kind, page, perPage int) ([]Row, int, error)
	// FindByCode returns the row with the given code (case-insensitive), or
	// found=false.
	FindByCode(ctx context.Context, kind Kind, code string) (*Row, bool, error)
	// Insert creates a row. A code collision (uk_code) returns ErrCodeConflict.
	Insert(ctx context.Context, kind Kind, row Row) error
	// Update rewrites the row identified by row.ID; code is not changed (v11
	// updates by id). It is only called for rows the service already loaded.
	Update(ctx context.Context, kind Kind, row Row) error

	// LockedFind returns the stored codes (original case) among the given
	// normalized codes, locked for update, in request order. It is the analogue
	// of v11 whereIn('code', codes)->lock(true)->column('code').
	LockedFind(ctx context.Context, kind Kind, codes []string) ([]string, error)
	// Referenced reports, per stored code (keyed by lower-case), whether any of
	// the reference tables refs has a row referencing that code.
	Referenced(ctx context.Context, kind Kind, refs [][2]string, storedCodes []string) (map[string]bool, error)
	// DeleteByCodes removes the rows with the given stored codes.
	DeleteByCodes(ctx context.Context, kind Kind, storedCodes []string) error
	// UpdateSorts sets sort for each lower-case code in sorts; returns the count
	// of rows updated.
	UpdateSorts(ctx context.Context, kind Kind, sorts map[string]int) (int, error)
	// UpdateFields sets the given fields for the stored codes; returns the count
	// of rows updated. codes are the stored (original-case) codes.
	UpdateFields(ctx context.Context, kind Kind, storedCodes []string, fields map[string]any) (int, error)
	// UpdateOptionsIsParse rewrites options.is_parse for the stored codes
	// (downloader batch is_parse), returning the count of rows updated.
	UpdateOptionsIsParse(ctx context.Context, kind Kind, storedCodes []string, isParse int) (int, error)
}

// BatchDeleteResult is the v11 deleteSkipping return shape.
type BatchDeleteResult struct {
	Deleted []string          `json:"deleted"`
	Skipped []BatchDeleteSkip `json:"skipped"`
}

// BatchDeleteSkip is one skipped code and its reason (not_found | in_use).
type BatchDeleteSkip struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. Codes
// and reference columns are matched case-insensitively.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[Kind]map[string]*Row // key: lower(code)
	ids  map[Kind]map[int32]string
	next map[Kind]int32
	// refs models the reference tables: kind -> reference table/column ->
	// lower(flag/server value) -> count.
	refs map[Kind]map[string]map[string]int
}

// NewMemoryStore returns an in-memory store seeded with the given rows. All
// three kinds are pre-initialized so every method is safe under RLock without
// lazy map writes. The next assigned id per kind is one past the largest seed
// id.
func NewMemoryStore(seed ...SeededRow) *MemoryStore {
	m := &MemoryStore{
		rows: make(map[Kind]map[string]*Row, 3),
		ids:  make(map[Kind]map[int32]string, 3),
		next: make(map[Kind]int32, 3),
		refs: make(map[Kind]map[string]map[string]int, 3),
	}
	for _, k := range []Kind{KindPlayer, KindPlayServer, KindDownloader} {
		m.rows[k] = map[string]*Row{}
		m.ids[k] = map[int32]string{}
		m.refs[k] = map[string]map[string]int{}
	}
	for _, s := range seed {
		m.insert(s.Kind, s.Row)
	}
	return m
}

// SeededRow pairs a row with the kind it belongs to, for NewMemoryStore.
type SeededRow struct {
	Kind Kind
	Row  Row
}

// MemoryStore must be created via NewMemoryStore, which pre-initializes the
// per-kind maps; the zero value is not usable.

func (m *MemoryStore) insert(kind Kind, r Row) {

	if r.ID >= m.next[kind] {
		m.next[kind] = r.ID + 1
	}
	cp := r
	key := strings.ToLower(cp.Code)
	if old, ok := m.rows[kind][key]; ok {
		delete(m.ids[kind], old.ID)
	}
	m.rows[kind][key] = &cp
	m.ids[kind][cp.ID] = key
}

// Reference records that reference table/column has a row referencing code
// (test/dev helper standing in for a vod_play_source / vod_down_source row).
func (m *MemoryStore) Reference(kind Kind, table, column, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.refs[kind][table] == nil {
		m.refs[kind][table] = map[string]int{}
	}
	m.refs[kind][table][strings.ToLower(code)]++
}

// Unreference removes one reference (test/dev helper).
func (m *MemoryStore) Unreference(kind Kind, table, column, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if t, ok := m.refs[kind][table]; ok {
		key := strings.ToLower(code)
		if t[key] <= 1 {
			delete(t, key)
		} else {
			t[key]--
		}
	}
}

// List implements Store.
func (m *MemoryStore) List(_ context.Context, kind Kind, page, perPage int) ([]Row, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	all := make([]*Row, 0, len(m.rows[kind]))
	for _, r := range m.rows[kind] {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Sort != all[j].Sort {
			return all[i].Sort < all[j].Sort
		}
		return all[i].ID < all[j].ID
	})
	total := len(all)
	start := (page - 1) * perPage
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	end := start + perPage
	if end > total {
		end = total
	}
	out := make([]Row, 0, end-start)
	for _, r := range all[start:end] {
		out = append(out, *r)
	}
	return out, total, nil
}

// FindByCode implements Store.
func (m *MemoryStore) FindByCode(_ context.Context, kind Kind, code string) (*Row, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	r, ok := m.rows[kind][strings.ToLower(code)]
	if !ok {
		return nil, false, nil
	}
	cp := *r
	return &cp, true, nil
}

// Insert implements Store.
func (m *MemoryStore) Insert(_ context.Context, kind Kind, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := strings.ToLower(row.Code)
	if _, ok := m.rows[kind][key]; ok {
		return ErrCodeConflict
	}
	row.ID = m.next[kind]
	m.next[kind]++
	m.rows[kind][key] = &row
	m.ids[kind][row.ID] = key
	return nil
}

// Update implements Store (by id, code unchanged).
func (m *MemoryStore) Update(_ context.Context, kind Kind, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key, ok := m.ids[kind][row.ID]
	if !ok {
		return ErrNotFound
	}
	// Keep the stored code (never rewrite via update) and its index key.
	row.Code = m.rows[kind][key].Code
	cp := row
	m.rows[kind][key] = &cp
	return nil
}

// LockedFind implements Store.
func (m *MemoryStore) LockedFind(_ context.Context, kind Kind, codes []string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]string, 0, len(codes))
	seen := map[string]bool{}
	for _, c := range codes {
		key := strings.ToLower(c)
		if seen[key] {
			continue
		}
		if r, ok := m.rows[kind][key]; ok {
			out = append(out, r.Code)
			seen[key] = true
		}
	}
	return out, nil
}

// Referenced implements Store.
func (m *MemoryStore) Referenced(_ context.Context, kind Kind, refs [][2]string, storedCodes []string) (map[string]bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string]bool, len(storedCodes))
	for _, code := range storedCodes {
		key := strings.ToLower(code)
		for _, ref := range refs {
			if m.refs[kind][ref[0]][key] > 0 {
				result[key] = true
				break
			}
		}
	}
	return result, nil
}

// DeleteByCodes implements Store.
func (m *MemoryStore) DeleteByCodes(_ context.Context, kind Kind, storedCodes []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, code := range storedCodes {
		key := strings.ToLower(code)
		if r, ok := m.rows[kind][key]; ok {
			delete(m.ids[kind], r.ID)
			delete(m.rows[kind], key)
		}
	}
	return nil
}

// UpdateSorts implements Store.
func (m *MemoryStore) UpdateSorts(_ context.Context, kind Kind, sorts map[string]int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	updated := 0
	for key, sortVal := range sorts {
		if r, ok := m.rows[kind][key]; ok {
			r.Sort = sortVal
			r.UpdatedAt = &now
			updated++
		}
	}
	return updated, nil
}

// UpdateFields implements Store.
func (m *MemoryStore) UpdateFields(_ context.Context, kind Kind, storedCodes []string, fields map[string]any) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	updated := 0
	for _, code := range storedCodes {
		r, ok := m.rows[kind][strings.ToLower(code)]
		if !ok {
			continue
		}
		applyFields(r, fields)
		r.UpdatedAt = &now
		updated++
	}
	return updated, nil
}

// UpdateOptionsIsParse implements Store.
func (m *MemoryStore) UpdateOptionsIsParse(_ context.Context, kind Kind, storedCodes []string, isParse int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	updated := 0
	for _, code := range storedCodes {
		r, ok := m.rows[kind][strings.ToLower(code)]
		if !ok {
			continue
		}
		if r.Options == nil {
			r.Options = Options{}
		}
		r.Options["is_parse"] = isParse
		r.UpdatedAt = &now
		updated++
	}
	return updated, nil
}

// applyFields writes the fields map onto a Row's top-level columns. Only the
// columns that exist are recognized (status/sort/target/parse_url/is_parse/tip).
func applyFields(r *Row, fields map[string]any) {
	for k, v := range fields {
		switch k {
		case "status":
			r.Status = v.(int)
		case "sort":
			r.Sort = v.(int)
		case "target":
			r.Target = v.(int)
		case "parse_url":
			r.ParseURL = v.(string)
		case "is_parse":
			r.IsParse = v.(int)
		case "tip":
			r.Tip = v.(string)
		}
	}
}

// Snapshot returns a defensive copy of all rows of a kind (test/dev helper).
func (m *MemoryStore) Snapshot(kind Kind) []Row {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Row, 0, len(m.rows[kind]))
	for _, r := range m.rows[kind] {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
