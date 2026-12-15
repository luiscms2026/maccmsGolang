// Package binding implements the D10 collect type-mapping (分类绑定) rules: the
// three-level auto-bind matching (exact name -> custom `collect.vod_type_map`
// rule -> fuzzy `TypeMatchService` match, never overwriting an already-bound
// remote category) and the binding column write semantics (bindMany / bindMissing
// / unbind) with the target-type existence + mid-consistency guard
// (collect_binding_type_invalid).
//
// It mirrors v11 CollectTypeSyncService::matchUnbound / customRules and
// TypeMatchService::fuzzyMatch / parseSynonyms / formatSynonyms, plus
// CollectService::bindMany / bindMissing / unbind
// (app/common/service/collect/CollectTypeSyncService.php:171,
// app/common/service/TypeMatchService.php,
// app/common/service/collect/CollectService.php:350,389,430).
//
// The package is self-contained. The matching rules are pure functions over the
// already-fetched same-mid local types and the current binding map; the binding
// write rules are expressed through the Store interface so a later GORM adapter
// can plug the `collect.binding` JSON column and the `type` table without
// touching this package. Tests run against synthetic values only; no database,
// network or real data is involved.
//
// Out of scope for this slice and left to the integrator: the remote category
// fetch (CollectSourceClient), the deadlock-retry + row-lock transaction wrapper
// (v11 wraps every binding write in DeadlockRetry + Db::transaction with
// lock(true)), the full collect detail re-fetch after a write (bindMany/unbind
// return the detail row in v11; here they return the merged binding map), and
// the built-in `config/type_synonyms.php` factory table (the caller injects it,
// or the parsed `collect.type_synonyms`, through the synonyms argument).
package binding

import (
	"context"
	"errors"
	"sync"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 404/422 responses.
const (
	CodeNotFound           = "not_found"
	CodeBindingTypeInvalid = "collect_binding_type_invalid"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrNotFound           = errors.New("binding: not_found")
	ErrBindingTypeInvalid = errors.New("binding: collect_binding_type_invalid")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrBindingTypeInvalid):
		return CodeBindingTypeInvalid
	default:
		return ""
	}
}

// Store is the persistence boundary for the collect binding column. A GORM
// adapter implements it in production against the `collect` row (binding JSON
// column) and the `type` table; MemoryStore backs tests and local dev.
//
// The adapter owns the surrounding transaction and row lock: v11 runs each
// bindMany/bindMissing/unbind inside DeadlockRetry + Db::transaction with
// lock(true) on the collect row, so the Collect read, the TypeExists checks and
// the SaveBinding write must all happen in the same transaction with the row
// locked (mirroring taxonomy's Store contract).
type Store interface {
	// Collect returns the collect row's mid and its current binding map, or
	// ErrNotFound when the row does not exist.
	Collect(ctx context.Context, id int64) (mid int8, binding map[string]int64, err error)
	// TypeExists reports whether a local `type` row with the given id and mid
	// exists. bindMany rejects a target type that is missing or belongs to a
	// different mid with collect_binding_type_invalid.
	TypeExists(ctx context.Context, typeID int64, mid int8) (bool, error)
	// SaveBinding persists the binding map for the collect row. It is only
	// called for rows the service has already loaded via Collect; adapters
	// should still report ErrNotFound for a missing row.
	SaveBinding(ctx context.Context, id int64, binding map[string]int64) error
}

// Service implements the D10 collect binding write slice.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// BindMany merges the given remote-id -> local type-id bindings into the
// collect's binding map, validating that every target type id exists and
// belongs to the same mid as the collect (collect_binding_type_invalid
// otherwise). Unlike BindMissing it overwrites an existing positive binding for
// the same remote id (explicit manual bind). It returns the resulting binding
// map; v11 additionally returns the full formatted collect detail row, which is
// the adapter's re-fetch concern.
func (s *Service) BindMany(ctx context.Context, id int64, bindings map[string]int64) (map[string]int64, error) {
	mid, current, err := s.store.Collect(ctx, id)
	if err != nil {
		return nil, err
	}

	merged := cloneBinding(current)
	for remoteID, typeID := range bindings {
		exists, err := s.store.TypeExists(ctx, typeID, mid)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrBindingTypeInvalid
		}
		merged[remoteID] = typeID
	}

	if err := s.store.SaveBinding(ctx, id, merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// BindMissing fills only the unbound remote ids (auto-bind path): an existing
// positive binding is left untouched so a concurrent manual bind is never
// overwritten (v11 autoBind "绝不覆盖用户已设定的绑定"). The caller guarantees
// the target type ids exist and share the collect's mid (the auto-bind
// candidates were already queried by mid), so no per-target validation runs
// here. An empty bindings map is a no-op and performs no store access.
func (s *Service) BindMissing(ctx context.Context, id int64, bindings map[string]int64) error {
	if len(bindings) == 0 {
		return nil
	}

	_, current, err := s.store.Collect(ctx, id)
	if err != nil {
		return err
	}

	merged := cloneBinding(current)
	changed := false
	for remoteID, typeID := range bindings {
		if v, ok := merged[remoteID]; ok && v > 0 {
			continue
		}
		merged[remoteID] = typeID
		changed = true
	}
	if !changed {
		return nil
	}
	return s.store.SaveBinding(ctx, id, merged)
}

// Unbind removes bindings. With all=true the whole binding map is cleared and
// remoteIDs is ignored; otherwise only the given remote ids are removed. It
// returns the resulting binding map (empty when all=true).
func (s *Service) Unbind(ctx context.Context, id int64, remoteIDs []string, all bool) (map[string]int64, error) {
	_, current, err := s.store.Collect(ctx, id)
	if err != nil {
		return nil, err
	}

	merged := map[string]int64{}
	if !all {
		merged = cloneBinding(current)
		for _, remoteID := range remoteIDs {
			delete(merged, remoteID)
		}
	}

	if err := s.store.SaveBinding(ctx, id, merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// cloneBinding returns a defensive copy of b so callers cannot mutate stored
// state through a shared map reference.
func cloneBinding(b map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(b))
	for k, v := range b {
		out[k] = v
	}
	return out
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu      sync.RWMutex
	mid     map[int64]int8             // collect id -> mid
	binding map[int64]map[string]int64 // collect id -> binding
	types   map[int64]int8             // type id -> mid
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		mid:     make(map[int64]int8),
		binding: make(map[int64]map[string]int64),
		types:   make(map[int64]int8),
	}
}

// SeedCollect registers a collect row with the given mid and initial binding.
func (m *MemoryStore) SeedCollect(id int64, mid int8, binding map[string]int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mid[id] = mid
	m.binding[id] = cloneBinding(binding)
}

// SeedType registers a local type with the given id and mid.
func (m *MemoryStore) SeedType(id int64, mid int8) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.types[id] = mid
}

// Collect implements Store.
func (m *MemoryStore) Collect(_ context.Context, id int64) (int8, map[string]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mid, ok := m.mid[id]
	if !ok {
		return 0, nil, ErrNotFound
	}
	return mid, cloneBinding(m.binding[id]), nil
}

// TypeExists implements Store.
func (m *MemoryStore) TypeExists(_ context.Context, typeID int64, mid int8) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tm, ok := m.types[typeID]
	return ok && tm == mid, nil
}

// SaveBinding implements Store.
func (m *MemoryStore) SaveBinding(_ context.Context, id int64, binding map[string]int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.mid[id]; !ok {
		return ErrNotFound
	}
	m.binding[id] = cloneBinding(binding)
	return nil
}
