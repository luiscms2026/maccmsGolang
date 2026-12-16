// Package links implements the D03 catalog friend-link public list slice:
// GET /api/links' filtering (only enabled rows, status=1, optionally narrowed
// by type) and ordering (sort ASC, id ASC), plus the per-language name
// resolution with its `name_fallback` flag. It mirrors v11
// LinkService::publicList / formatPublicItem / pick
// (app/common/service/LinkService.php) and the `type` query-parameter gate in
// app/api/controller/Link.php:29.
//
// The slice is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `link` / `link_i18n` tables
// without touching this package. Tests run against the in-memory store with
// synthetic values only; no database, network or real data is involved.
//
// The admin CRUD slice (create/update/delete/delete-many/update-many), the
// field-level validation, the back-link check and the write-after
// `bumpDomain('link')` cache-invalidation sink live in admin.go. Out of scope
// for the package (kept for later slices / cross-domain wiring): the admin
// list endpoint with its `status`/`wd` filters, the HTTP adapter/routing and
// permission points, caching itself (Valkey TTL is the integrator's concern;
// the v11 read path degrades to a direct query when the cache is unavailable),
// the i18n write on create/update, and the `Content-Language` response header
// (the HTTP adapter echoes `lang`). The `type` validation belongs here because
// "type must be 0/1 or absent, otherwise 422" is the public-list filter
// contract and there is no existing links validate package to host it.
package links

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// Machine code carried by this package's errors, matching the v11 error string
// so the HTTP adapter can map it 1:1 to a 422 response.
const CodeTypeInvalid = "validation_failed"

// ErrTypeInvalid is returned by ParseTypeFilter when the raw `type` query
// parameter is neither absent nor "0"/"1". It maps to v11 `validation_failed`.
var ErrTypeInvalid = errors.New("links: type must be 0 or 1")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrTypeInvalid):
		return CodeTypeInvalid
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Link is the minimal view of a `link` row needed by the public list. Status
// distinguishes enabled (1) from disabled (0) rows; ListPublic only returns
// enabled rows. Type is the link position (0=home page, 1=inner page) and
// Sort is the signed SMALLINT ordering value (smaller comes first).
type Link struct {
	ID     int32
	Type   int8
	Name   string
	URL    string
	Logo   string
	Sort   int16
	Status int8
}

// LinkPublic is the public-list response item. It deliberately omits `status`,
// matching v11 formatPublicItem (the ApiLinkHttpTest asserts status is absent).
type LinkPublic struct {
	ID           int32
	Type         int8
	Name         string
	NameFallback bool
	URL          string
	Logo         string
	Sort         int16
}

// Store is the persistence boundary for the public-list slice. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// ListPublic returns enabled links (status=1), optionally narrowed to a
	// single type when typeFilter is non-nil. Ordering is not required: the
	// service sorts the result (SortLinks) so ordering stays a service concern.
	ListPublic(ctx context.Context, typeFilter *int8) ([]Link, error)
	// Names returns the link_i18n name for each id in lang. A missing id or an
	// empty name means "no translation", which the service falls back to the
	// default-language name (matching v11 pick's null-or-empty check).
	Names(ctx context.Context, ids []int32, lang string) (map[int32]string, error)
}

// Service implements the D03 friend-link slice: the public list plus the admin
// CRUD, field-level validation and back-link check (admin.go). The fetcher and
// invalidator are injected dependencies, wired by the integrator; nil is a
// no-op fetcher / no-op invalidation.
type Service struct {
	store       Store
	admin       AdminStore
	fetcher     Fetcher
	invalidator CacheInvalidator
}

// Option configures a Service.
type Option func(*Service)

// WithFetcher injects the back-link HTTP fetcher (v11 SafeHttpClient).
func WithFetcher(f Fetcher) Option {
	return func(s *Service) { s.fetcher = f }
}

// WithInvalidator injects the write-after cache-invalidation sink.
func WithInvalidator(c CacheInvalidator) Option {
	return func(s *Service) { s.invalidator = c }
}

// New returns a Service backed by the given store, applying any options. The
// admin CRUD slice is available only when store also implements AdminStore
// (MemoryStore does; a public-read-only adapter does not, and admin calls then
// report ErrAdminUnsupported).
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store}
	if a, ok := store.(AdminStore); ok {
		s.admin = a
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ParseTypeFilter parses the raw `type` query parameter of GET /api/links.
// An empty raw value yields nil (no filter); "0" and "1" yield the
// corresponding filter; anything else yields ErrTypeInvalid (HTTP 422). This
// mirrors v11 app/api/controller/Link.php:29, which accepts only the strings
// "0"/"1" (PHP's in_array also lists the ints 0/1 defensively, but a query
// parameter always arrives as a string at this boundary).
func ParseTypeFilter(raw string) (*int8, error) {
	if raw == "" {
		return nil, nil
	}
	switch raw {
	case "0":
		v := int8(0)
		return &v, nil
	case "1":
		v := int8(1)
		return &v, nil
	default:
		return nil, ErrTypeInvalid
	}
}

// SortLinks orders rows by sort ASC, id ASC in place, matching v11
// `order('sort', 'asc')->order('id', 'asc')`. The pair (sort, id) is a total
// order because id is the primary key, so the result is deterministic even for
// equal sort values.
func SortLinks(rows []Link) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Sort != rows[j].Sort {
			return rows[i].Sort < rows[j].Sort
		}
		return rows[i].ID < rows[j].ID
	})
}

// PublicList returns the enabled public links ordered by sort ASC, id ASC,
// optionally narrowed to a single type, with `name` resolved for lang and
// defaultLang:
//
//   - lang == defaultLang: name is the row's own name and NameFallback is
//     always false (the default language never "falls back").
//   - lang != defaultLang: the link_i18n name for lang is used when present
//     and non-empty; otherwise the default-language name is returned with
//     NameFallback = true.
//
// The typeFilter must already be validated (ParseTypeFilter); an out-of-range
// value simply matches no rows, mirroring how v11 filters by `type` without
// re-checking the value in the service.
func (s *Service) PublicList(ctx context.Context, typeFilter *int8, lang, defaultLang string) ([]LinkPublic, error) {
	rows, err := s.store.ListPublic(ctx, typeFilter)
	if err != nil {
		return nil, err
	}

	useDefault := lang == defaultLang
	var names map[int32]string
	if !useDefault && len(rows) > 0 {
		ids := make([]int32, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		names, err = s.store.Names(ctx, ids, lang)
		if err != nil {
			return nil, err
		}
	}

	SortLinks(rows)

	out := make([]LinkPublic, len(rows))
	for i, r := range rows {
		name, fallback := pickName(useDefault, r.Name, names[r.ID])
		out[i] = LinkPublic{
			ID:           r.ID,
			Type:         r.Type,
			Name:         name,
			NameFallback: fallback,
			URL:          r.URL,
			Logo:         r.Logo,
			Sort:         r.Sort,
		}
	}
	return out, nil
}

// pickName mirrors v11 LinkService::pick: use the default value when the
// language is the default language or when there is no (or an empty)
// translation; otherwise use the translation. The second result is the
// name_fallback flag, which is true only when a non-default language falls
// back to the default-language name.
func pickName(useDefault bool, defaultValue, translated string) (string, bool) {
	if useDefault || translated == "" {
		return defaultValue, !useDefault
	}
	return translated, false
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	byID   map[int32]*Link
	names  map[string]map[int32]string
	nextID int32
}

// NewMemoryStore returns an in-memory store seeded with the given links. The
// next auto-increment id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Link) *MemoryStore {
	m := &MemoryStore{
		byID:   make(map[int32]*Link, len(seed)),
		names:  make(map[string]map[int32]string),
		nextID: 1,
	}
	for _, l := range seed {
		cp := l
		if cp.ID >= m.nextID {
			m.nextID = cp.ID + 1
		}
		m.byID[cp.ID] = &cp
	}
	return m
}

// SetName records the link_i18n name for (id, lang). It is a test/dev helper.
func (m *MemoryStore) SetName(id int32, lang, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.names[lang] == nil {
		m.names[lang] = make(map[int32]string)
	}
	m.names[lang][id] = name
}

// ListPublic implements Store.
func (m *MemoryStore) ListPublic(_ context.Context, typeFilter *int8) ([]Link, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Link, 0, len(m.byID))
	for _, l := range m.byID {
		if l.Status != 1 {
			continue
		}
		if typeFilter != nil && l.Type != *typeFilter {
			continue
		}
		out = append(out, *l)
	}
	return out, nil
}

// Names implements Store.
func (m *MemoryStore) Names(_ context.Context, ids []int32, lang string) (map[int32]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	src := m.names[lang]
	out := make(map[int32]string, len(ids))
	for _, id := range ids {
		if src == nil {
			continue
		}
		if name, ok := src[id]; ok {
			out[id] = name
		}
	}
	return out, nil
}

// FindByID implements AdminStore.
func (m *MemoryStore) FindByID(_ context.Context, id int32) (*Link, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	l, ok := m.byID[id]
	if !ok {
		return nil, false, nil
	}
	cp := *l
	return &cp, true, nil
}

// Insert implements AdminStore, assigning the next auto-increment id.
func (m *MemoryStore) Insert(_ context.Context, attrs LinkAttrs) (*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	l := &Link{
		ID:     m.nextID,
		Type:   attrs.Type,
		Name:   attrs.Name,
		URL:    attrs.URL,
		Logo:   attrs.Logo,
		Sort:   attrs.Sort,
		Status: attrs.Status,
	}
	m.byID[l.ID] = l
	cp := *l
	return &cp, nil
}

// Update implements AdminStore.
func (m *MemoryStore) Update(_ context.Context, id int32, attrs LinkAttrs) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	l.Type = attrs.Type
	l.Name = attrs.Name
	l.URL = attrs.URL
	l.Logo = attrs.Logo
	l.Sort = attrs.Sort
	l.Status = attrs.Status
	return nil
}

// UpdateMany implements AdminStore: applies every update under one lock so the
// batch is atomic (all-or-nothing).
func (m *MemoryStore) UpdateMany(_ context.Context, updates []LinkUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range updates {
		l, ok := m.byID[u.ID]
		if !ok {
			return ErrNotFound
		}
		l.Type = u.Attrs.Type
		l.Name = u.Attrs.Name
		l.URL = u.Attrs.URL
		l.Logo = u.Attrs.Logo
		l.Sort = u.Attrs.Sort
		l.Status = u.Attrs.Status
	}
	return nil
}

// DeleteMany implements AdminStore: physically deletes the links and cascades
// their link_i18n names, returning the number of link rows deleted.
func (m *MemoryStore) DeleteMany(_ context.Context, ids []int32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, id := range ids {
		if _, ok := m.byID[id]; !ok {
			continue
		}
		delete(m.byID, id)
		for lang := range m.names {
			delete(m.names[lang], id)
		}
		n++
	}
	return n, nil
}
