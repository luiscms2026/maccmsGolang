// This file implements the D03 catalog manga main-table CRUD slice on top of
// the chapter slice in chapter.go: List (with the recycled_at visibility
// filter), Detail, Create and Update (with type_id validation against the
// manga module and the name requirement). It mirrors v11
// MangaService::list/detail/create/update/save and its resolveType
// (app/common/service/MangaService.php).
//
// The chapter write stays in chapter.go: chapter_sources normalization
// (sid/nid range validation and missing-number allocation) and the
// `(manga_id, sid, nid)` unique-key guard are reused here unchanged. Create
// inserts the normalized rows, Update replaces the manga's chapter set
// (v11 writeChapters: delete-then-insert).
//
// Transaction boundary (v11 MangaService::save): chapter normalization runs
// before any main-table write — exactly as PHP runs normalizeChapterSources
// outside the Db::transaction — so an invalid or duplicate sid/nid rejects the
// request with zero side effects. The main-table write and the chapter write
// are then committed as one atomic unit owned by the MangaStore: a duplicate
// chapter (same manga, line and episode number) is surfaced as
// ErrDuplicateChapter and maps to validation_failed (422), with the main-table
// write rolled back. The GORM adapter implements Create/Update inside a single
// DB transaction; the in-memory store below provides the same rollback
// semantics for tests.
//
// The slice is self-contained: persistence is expressed through the MangaStore
// interface so a later GORM adapter can plug the `manga` / `manga_chapter`
// tables without touching this package. Tests run against in-memory stores
// with synthetic values only; no database, network or real data is involved.
//
// Out of scope here and left to the integrator (matching the other catalog
// slices): the full field validation (sub/en/letter/color/pic/content URL and
// byte guards, counter/uint fields, content sanitization), the chapter_from
// source-name derivation and its manga_chapter_from_too_long bound, the
// chapter read-back (buildChapterSources) that Detail would return, i18n
// (deferred to T28), recycle/restore/delete (deferred to T27), tags/classes/
// relations, and the cache/Meili/page-cache invalidation v11 fires after a
// successful write.
package manga

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// MID is the manga module id: a valid manga type_id must reference a `type`
// row whose mid equals MID (v11 MangaService::MID).
const MID int8 = 12

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeMangaTypeInvalid = "manga_type_invalid"
	CodeNotFound         = "not_found"
)

// Sentinel errors for the main-table CRUD. They are returned directly
// (unwrapped) so callers can use errors.Is; Code maps them back to their v11
// machine codes.
var (
	// ErrValidationFailed corresponds to v11 `validation_failed` (type_id
	// missing/null/non-positive on create, empty name, out-of-range
	// status/level/is_locked).
	ErrValidationFailed = errors.New("manga: validation_failed")
	// ErrMangaTypeInvalid corresponds to v11 `manga_type_invalid` (type_id does
	// not hit the `type` table, or its mid is not the manga module).
	ErrMangaTypeInvalid = errors.New("manga: manga_type_invalid")
	// ErrNotFound corresponds to v11 `not_found` (unknown id in detail/update,
	// or an update targeting a recycled row).
	ErrNotFound = errors.New("manga: not_found")

	// ErrTypeLookupRequired is returned when type_id is submitted but no type
	// lookup is wired (待联调). It is a Go-side capability gap, not a v11
	// machine code — the GORM adapter supplies the real `type` lookup.
	ErrTypeLookupRequired = errors.New("manga: type lookup not wired")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. The chapter slice's errors (duplicate chapter and
// sequence validation) all map to validation_failed, matching v11's 422 on an
// invalid or duplicate sid/nid.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrMangaTypeInvalid):
		return CodeMangaTypeInvalid
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrDuplicateChapter),
		errors.Is(err, ErrSequenceOutOfRange),
		errors.Is(err, ErrDuplicateSequence),
		errors.Is(err, ErrSequenceOverflow):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Manga is the minimal view of a `manga` main-table row this slice needs for
// CRUD. RecycledAt is the v11 soft-delete marker (`recycled_at`): non-nil means
// the row is in the recycle bin. List filters on it; Detail reads recycled rows
// too (v11 reads the recycle bin on GET); Update rejects a recycled row.
type Manga struct {
	ID         int32
	TypeID     int32
	TypeID1    int32
	Name       string
	Status     int8
	Level      int8
	IsLocked   int8
	RecycledAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Recycled reports whether the manga is currently in the recycle bin.
func (m Manga) Recycled() bool { return m.RecycledAt != nil }

// MangaFields is the resolved main-table field set written on create/update.
// It carries only the fields this slice validates and merges; the GORM adapter
// maps it onto the full manga table (remaining columns default to their v11
// values).
type MangaFields struct {
	TypeID   int32
	TypeID1  int32
	Name     string
	Status   int8
	Level    int8
	IsLocked int8
}

// MangaInput is the raw create/update input. A nil pointer means "not
// submitted" (merge semantics on update, default/required on create),
// mirroring v11's array_key_exists checks. Chapters is full-replace: nil is the
// empty chapter set, so an update without chapter_sources clears the manga's
// chapters (v11 normalizeChapterSources([]) + writeChapters).
type MangaInput struct {
	TypeID   *int32
	Name     *string
	Status   *int8
	Level    *int8
	IsLocked *int8
	Chapters []Source
}

// ListFilter is the manga list filter set. Nil pointers mean "no filter".
// Recycle selects the recycle-bin dimension: false returns non-recycled rows
// (`recycled_at IS NULL`), true returns recycled rows (`recycled_at IS NOT
// NULL`) — v11 applyFilter. The type_id filter matches either type_id or
// type_id_1 (the list-page semantics, not the batch exact-match).
type ListFilter struct {
	TypeID   *int32
	Level    *int8
	Status   *int8
	IsLocked *int8
	Recycle  bool
}

// TypeLookup reports the owning module (mid) and parent id (pid) of a `type`
// row. found is false when the type does not exist. The manga module id is MID;
// a type whose mid differs is not a valid manga category.
type TypeLookup func(ctx context.Context, id int32) (mid int8, pid int32, found bool, err error)

// MangaStore is the persistence boundary for the manga aggregate (main table
// plus its chapter rows). A GORM adapter implements it in production inside a
// single DB transaction; MangaMemoryStore backs tests and local dev. List
// applies the recycled_at filter and pagination, and orders by
// `updated_at DESC, id DESC` (v11 default order).
//
// Create and Update own the transaction boundary: the main-table write and the
// chapter write commit together or not at all. A chapter row that violates the
// `(manga_id, sid, nid)` unique key yields ErrDuplicateChapter and must leave
// the main table unchanged (v11 MangaService::save wraps persist in
// Db::transaction).
type MangaStore interface {
	List(ctx context.Context, f ListFilter, page, perPage int) (items []Manga, total int64, err error)
	FindByID(ctx context.Context, id int32) (*Manga, bool, error)
	// Create atomically inserts the main row and its chapter rows.
	Create(ctx context.Context, f MangaFields, chapters []ChapterRow) (*Manga, error)
	// Update atomically rewrites the main row and replaces its chapter set.
	Update(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow) (*Manga, error)
}

// MangaService implements the D03 manga main-table CRUD slice.
type MangaService struct {
	store      MangaStore
	lookupType TypeLookup
}

// NewMangaService returns a MangaService backed by store (the manga aggregate:
// main table plus chapters). lookupType resolves type_id against the `type`
// table; a nil lookup surfaces ErrTypeLookupRequired when type_id is submitted
// (the DB-backed check belongs to the integration layer).
func NewMangaService(store MangaStore, lookupType TypeLookup) *MangaService {
	return &MangaService{store: store, lookupType: lookupType}
}

// List returns the manga page filtered by f (including the recycled_at
// visibility dimension), ordered by `updated_at DESC, id DESC`. page is 1-based
// and perPage is the page size; the HTTP adapter validates their ranges (v11
// MangaListValidate), the store assumes valid positive values.
func (s *MangaService) List(ctx context.Context, f ListFilter, page, perPage int) ([]Manga, int64, error) {
	return s.store.List(ctx, f, page, perPage)
}

// Detail returns the manga row by id. Recycled rows are still readable here,
// matching v11 detail (回收站内也可读). Unknown ids return ErrNotFound.
func (s *MangaService) Detail(ctx context.Context, id int32) (*Manga, error) {
	m, found, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return m, nil
}

// Create validates the chapter set first (reusing Normalize), then resolves the
// type and name, then commits the main row and chapters as one atomic unit via
// the store. An invalid chapter set, a bad type_id or an empty name returns
// before any write, leaving no side effect; a duplicate chapter is rejected by
// the store with the main-table write rolled back.
func (s *MangaService) Create(ctx context.Context, in MangaInput) (*Manga, error) {
	rows, err := Normalize(in.Chapters)
	if err != nil {
		return nil, err
	}
	fields, err := s.resolveFields(ctx, in, nil)
	if err != nil {
		return nil, err
	}
	return s.store.Create(ctx, fields, rows)
}

// Update validates the chapter set first, then resolves the input against the
// existing row (unknown or recycled row -> not_found; submitted type_id
// re-validated, otherwise the existing type is kept), then commits the
// main-table update and the chapter-set replacement as one atomic unit.
func (s *MangaService) Update(ctx context.Context, id int32, in MangaInput) (*Manga, error) {
	rows, err := Normalize(in.Chapters)
	if err != nil {
		return nil, err
	}

	existing, found, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found || existing.RecycledAt != nil {
		return nil, ErrNotFound
	}

	fields, err := s.resolveFields(ctx, in, existing)
	if err != nil {
		return nil, err
	}
	return s.store.Update(ctx, id, fields, rows)
}

// resolveFields resolves the merged main-table field set from the input and, on
// update, the existing row.
func (s *MangaService) resolveFields(ctx context.Context, in MangaInput, existing *Manga) (MangaFields, error) {
	typeID, typeID1, err := s.resolveType(ctx, in.TypeID, existing)
	if err != nil {
		return MangaFields{}, err
	}
	name, err := resolveName(in.Name, existing)
	if err != nil {
		return MangaFields{}, err
	}

	isNew := existing == nil
	var exStatus, exLevel, exIsLocked int8
	if existing != nil {
		exStatus, exLevel, exIsLocked = existing.Status, existing.Level, existing.IsLocked
	}

	status, err := mergeInt8(in.Status, exStatus, isNew, 0, 1)
	if err != nil {
		return MangaFields{}, err
	}
	level, err := mergeInt8(in.Level, exLevel, isNew, 0, 9)
	if err != nil {
		return MangaFields{}, err
	}
	isLocked, err := mergeInt8(in.IsLocked, exIsLocked, isNew, 0, 1)
	if err != nil {
		return MangaFields{}, err
	}

	return MangaFields{
		TypeID:   typeID,
		TypeID1:  typeID1,
		Name:     name,
		Status:   status,
		Level:    level,
		IsLocked: isLocked,
	}, nil
}

// resolveType mirrors v11 MangaService::resolveType: type_id is required and
// strictly positive on create; a submitted type_id must hit the `type` table
// with mid == MID (otherwise manga_type_invalid) and its pid becomes type_id_1;
// an absent type_id on update keeps the existing (type_id, type_id_1).
func (s *MangaService) resolveType(ctx context.Context, in *int32, existing *Manga) (int32, int32, error) {
	if in == nil {
		if existing == nil {
			return 0, 0, ErrValidationFailed
		}
		return existing.TypeID, existing.TypeID1, nil
	}
	if *in <= 0 {
		return 0, 0, ErrValidationFailed
	}
	if s.lookupType == nil {
		return 0, 0, ErrTypeLookupRequired
	}
	mid, pid, found, err := s.lookupType(ctx, *in)
	if err != nil {
		return 0, 0, err
	}
	if !found || mid != MID {
		return 0, 0, ErrMangaTypeInvalid
	}
	return *in, pid, nil
}

// resolveName merges the name: create requires a non-empty trimmed name;
// update keeps the existing name when the input does not submit one. v11
// assertGuardedString trims before storing (name is stored trimmed).
func resolveName(in *string, existing *Manga) (string, error) {
	name := ""
	if in != nil {
		name = strings.TrimSpace(*in)
	} else if existing != nil {
		name = existing.Name
	}
	if name == "" {
		return "", ErrValidationFailed
	}
	return name, nil
}

// mergeInt8 resolves an optional tinyint field: a submitted value must be in
// [0, max]; an absent value defaults to def on create and keeps existing on
// update.
func mergeInt8(in *int8, existing int8, isNew bool, def, max int8) (int8, error) {
	if in != nil {
		if *in < 0 || *in > max {
			return 0, ErrValidationFailed
		}
		return *in, nil
	}
	if isNew {
		return def, nil
	}
	return existing, nil
}

// Replace implements the update-path chapter write on the chapter MemoryStore
// (defined here, not in chapter.go, so the chapter slice stays focused on
// insert + uniqueness). It atomically removes the manga's existing chapter rows
// and installs the new set, still enforcing the (manga_id, sid, nid) unique key
// within the new set (mirroring v11 writeChapters: delete-then-insert).
func (m *MemoryStore) Replace(_ context.Context, mangaID int32, rows []ChapterRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	set := make(map[chapterKey]struct{}, len(rows))
	for _, r := range rows {
		k := chapterKey{sid: r.SID, nid: r.NID}
		if _, dup := set[k]; dup {
			return fmt.Errorf("%w: manga %d sid %d nid %d", ErrDuplicateChapter, mangaID, r.SID, r.NID)
		}
		set[k] = struct{}{}
	}

	if len(set) == 0 {
		delete(m.rows, mangaID)
		return nil
	}
	m.rows[mangaID] = set
	return nil
}

// MangaMemoryStore is an in-memory MangaStore. It is intended for tests and
// local development only; it is not shared across processes and must not be
// used to persist real data. It composes the chapter MemoryStore from
// chapter.go so the `(manga_id, sid, nid)` unique key and the atomic
// Insert/Replace semantics are reused, not re-implemented.
type MangaMemoryStore struct {
	mu       sync.RWMutex
	rows     map[int32]*Manga
	chapters *MemoryStore
	next     int32
}

// NewMangaMemoryStore returns an in-memory manga store seeded with the given
// rows. The next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMangaMemoryStore(seed ...Manga) *MangaMemoryStore {
	m := &MangaMemoryStore{
		rows:     make(map[int32]*Manga, len(seed)),
		chapters: NewMemoryStore(),
		next:     1,
	}
	for _, r := range seed {
		cp := cloneManga(r)
		if cp.ID >= m.next {
			m.next = cp.ID + 1
		}
		m.rows[cp.ID] = &cp
	}
	return m
}

// cloneManga returns a defensive copy of r (including a fresh RecycledAt value)
// so callers cannot mutate stored state through a shared pointer.
func cloneManga(r Manga) Manga {
	cp := r
	if r.RecycledAt != nil {
		t := *r.RecycledAt
		cp.RecycledAt = &t
	}
	return cp
}

// List implements MangaStore: recycled_at visibility, optional filters
// (type_id matches type_id or type_id_1), `updated_at DESC, id DESC` ordering
// and pagination.
func (m *MangaMemoryStore) List(_ context.Context, f ListFilter, page, perPage int) ([]Manga, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	matched := make([]Manga, 0, len(m.rows))
	for _, r := range m.rows {
		if f.Recycle != r.Recycled() {
			continue
		}
		if f.TypeID != nil && r.TypeID != *f.TypeID && r.TypeID1 != *f.TypeID {
			continue
		}
		if f.Level != nil && r.Level != *f.Level {
			continue
		}
		if f.Status != nil && r.Status != *f.Status {
			continue
		}
		if f.IsLocked != nil && r.IsLocked != *f.IsLocked {
			continue
		}
		matched = append(matched, cloneManga(*r))
	}

	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].ID > matched[j].ID
	})

	total := int64(len(matched))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= len(matched) {
		return []Manga{}, total, nil
	}
	end := start + perPage
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], total, nil
}

// FindByID implements MangaStore.
func (m *MangaMemoryStore) FindByID(_ context.Context, id int32) (*Manga, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	cp := cloneManga(*r)
	return &cp, true, nil
}

// Create implements MangaStore atomically. It writes the chapter rows first
// (validating the `(manga_id, sid, nid)` unique key through the composed
// chapter store) and only then inserts the main row, so a duplicate chapter
// rejects the request with the main table untouched — the same observable
// result as a DB transaction that rolls back both writes. It assigns the next
// id and stamps created_at/updated_at.
func (m *MangaMemoryStore) Create(ctx context.Context, f MangaFields, chapters []ChapterRow) (*Manga, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := m.next
	if err := m.chapters.Insert(ctx, id, chapters); err != nil {
		return nil, err
	}

	now := time.Now()
	r := &Manga{
		ID:        id,
		TypeID:    f.TypeID,
		TypeID1:   f.TypeID1,
		Name:      f.Name,
		Status:    f.Status,
		Level:     f.Level,
		IsLocked:  f.IsLocked,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.next++
	m.rows[id] = r
	cp := cloneManga(*r)
	return &cp, nil
}

// Update implements MangaStore atomically. It replaces the chapter set first
// (validating the unique key) and only then applies the main-table fields, so
// a duplicate chapter leaves the main row unchanged. The service loads the row
// via FindByID first, so a missing row here is an internal inconsistency
// reported as ErrNotFound.
func (m *MangaMemoryStore) Update(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow) (*Manga, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}

	if err := m.chapters.Replace(ctx, id, chapters); err != nil {
		return nil, err
	}

	r.TypeID = f.TypeID
	r.TypeID1 = f.TypeID1
	r.Name = f.Name
	r.Status = f.Status
	r.Level = f.Level
	r.IsLocked = f.IsLocked
	r.UpdatedAt = time.Now()
	cp := cloneManga(*r)
	return &cp, nil
}
