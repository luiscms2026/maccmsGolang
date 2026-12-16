// Package actor implements the D03 catalog actor slice: the `recycled_at`
// soft-delete visibility rules (List/Recycle/Restore) and the management CRUD
// read/write paths (Detail/Create/Update) with the `type_id` validation. It
// mirrors v11 ActorService (app/common/service/ActorService.php) for the
// create/update/detail/list rules and RecycleBinService::recycle/restore
// (app/common/service/content/RecycleBinService.php) for the recycle bin.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `actor` table without touching
// this package. The cross-table `type_id` check is expressed through the
// injected TypeLookup hook (the DB adapter supplies the `type` table lookup; a
// nil hook skips that lookup, matching the relations/roles packages'
// contract-test mode). Tests run against the in-memory store and synthetic
// hooks only; no database, network or real data is involved.
//
// Out of scope for this slice and left to other tasks:
//   - the recycle/restore/delete operations themselves are deferred to T27
//     (shared RecycleBinService); this package only keeps the actor-level
//     Recycle/Restore/List visibility semantics already present;
//   - i18n (actor_i18n read/write, fallback) is deferred to T28;
//   - tags/classes resolution (TagService/KlassService, mid=8) and the
//     cache/Meili/page-cache invalidation that v11 fires after a successful
//     save are left to the integrator;
//   - the remaining text fields (sex/color/blurb/remarks/area/height/weight/
//     birthday/birth_area/blood/starsign/school/works/tpl/jump_url/content/
//     made_at), the en pinyin fallback, the letter derivation, the hits/score
//     counters and the FormatCharGuard control-character check are not modelled
//     here (kept for later field-completion slices);
//   - the strict JSON integer form (rejecting 1.5 / "1e3" / "01") and the
//     JSON null-vs-absent distinction are the decode/validate layer's job,
//     mirroring v11 ConcernsStrictIntegers.
package actor

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MID is the actor module id shared by the type / content_tag / content_class
// tables (v11 ActorService::MID = 8).
const MID int8 = 8

// Field width limits mirrored from v11 ActorService (the `actor` table column
// widths). phpTrimChars is PHP trim()'s default character list.
const (
	nameMaxLen  = 255
	enMaxLen    = 255
	aliasMaxLen = 255
	letterMax   = 1
	picMaxLen   = 1024

	levelMax    = 9
	isLockedMax = 1
	statusMax   = 1

	phpTrimChars = " \t\n\r\x00\x0B"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses (validation_failed
// and actor_type_invalid are 422; not_found is 404).
const (
	CodeValidationFailed = "validation_failed"
	CodeActorTypeInvalid = "actor_type_invalid"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("actor: validation_failed")
	ErrTypeInvalid      = errors.New("actor: actor_type_invalid")
	ErrNotFound         = errors.New("actor: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTypeInvalid):
		return CodeActorTypeInvalid
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// TypeInfo is the minimal view of a `type` row the type_id validation needs:
// the module (Mid) and the derived parent (Pid, 0 = top-level).
type TypeInfo struct {
	Mid int8
	Pid int32
}

// TypeLookup resolves a type id to its type row. A nil hook skips the
// existence/mid check (contract-test mode); the DB adapter supplies the real
// `type` table lookup. It returns (nil, nil) when the type does not exist.
type TypeLookup func(ctx context.Context, id int32) (*TypeInfo, error)

// Actor is the actor row view needed by the recycle rules and the management
// CRUD. A nil RecycledAt means the row is visible (`recycled_at IS NULL`); a
// non-nil RecycledAt means the row is in the recycle bin.
type Actor struct {
	ID         int32
	TypeID     int32
	TypeID1    int32
	Name       string
	En         string
	Alias      string
	Letter     string
	Pic        string
	Level      int8
	IsLocked   int8
	Status     int8
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Recycled reports whether the actor is currently in the recycle bin.
func (a Actor) Recycled() bool {
	return a.RecycledAt != nil
}

// Store is the persistence boundary for the actor recycle rules and the
// management CRUD. A GORM adapter implements it in production; MemoryStore
// backs tests and local dev. Each write method applies the same conditional
// semantics as the current query so a row already in the desired state is
// never counted twice.
type Store interface {
	// ListVisible returns actors with `recycled_at IS NULL`.
	ListVisible(ctx context.Context) ([]Actor, error)
	// ListRecycled returns actors with `recycled_at IS NOT NULL`.
	ListRecycled(ctx context.Context) ([]Actor, error)
	// SetRecycled sets `recycled_at = at` on the visible rows among ids and
	// returns the number of rows changed.
	SetRecycled(ctx context.Context, ids []int32, at time.Time) (int64, error)
	// ClearRecycled sets `recycled_at = NULL` on the recycled rows among ids
	// and returns the number of rows changed.
	ClearRecycled(ctx context.Context, ids []int32) (int64, error)
	// Find returns the actor with the given id, or nil when it does not exist.
	Find(ctx context.Context, id int32) (*Actor, error)
	// Create inserts a new actor row and returns the persisted row with its
	// assigned id.
	Create(ctx context.Context, a *Actor) (*Actor, error)
	// Update persists changes to the actor row identified by a.ID and returns
	// the persisted row. It is only called for rows the service has already
	// loaded via Find; adapters should still report a missing row as nil.
	Update(ctx context.Context, a *Actor) (*Actor, error)
}

// CreateInput is the input to Create. TypeID and Name are required; the
// remaining fields default to their v11 create defaults (empty strings, 0 for
// the uint fields). Field-level shape validation (length, uint range) happens
// in Create, mirroring ActorService::persist.
type CreateInput struct {
	TypeID   int32
	Name     string
	En       string
	Alias    string
	Letter   string
	Pic      string
	Level    int8
	IsLocked int8
	Status   int8
}

// UpdateInput is the input to Update. Each pointer is nil when the field is
// absent from the request (keep the current value) and non-nil when present;
// the explicit JSON null-vs-absent distinction is the decode layer's job. An
// absent TypeID keeps the current value; a present TypeID must be positive and
// hit a mid=8 `type` row (otherwise actor_type_invalid).
type UpdateInput struct {
	TypeID   *int32
	Name     *string
	En       *string
	Alias    *string
	Letter   *string
	Pic      *string
	Level    *int8
	IsLocked *int8
	Status   *int8
}

// Service implements the D03 actor slice.
type Service struct {
	store Store
	now   func() time.Time
	types TypeLookup
}

// New returns a Service backed by the given store with no type lookup wired
// (contract-test mode: type_id is validated for presence and positivity but
// the `type` row existence/mid check is skipped). A nil now defaults to
// time.Now.
func New(store Store, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, now: now}
}

// NewWithTypes returns a Service that also validates type_id against the
// injected type lookup. A nil types behaves like New.
func NewWithTypes(store Store, now func() time.Time, types TypeLookup) *Service {
	s := New(store, now)
	s.types = types
	return s
}

// Detail returns the actor with the given id, or ErrNotFound when it does not
// exist. It does not filter recycled rows, matching v11 ActorService::detail
// (which reads the row regardless of recycle state).
func (s *Service) Detail(ctx context.Context, id int32) (*Actor, error) {
	a, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, ErrNotFound
	}
	return a, nil
}

// Create validates the input and inserts a new actor row. type_id must be a
// strictly positive id that hits a mid=8 `type` row (otherwise
// actor_type_invalid); an absent/non-positive type_id or an empty/over-long
// name fails with validation_failed. type_id_1 is derived from the type's pid.
// It returns the persisted row.
func (s *Service) Create(ctx context.Context, in CreateInput) (*Actor, error) {
	typeID1, err := s.resolveType(ctx, in.TypeID)
	if err != nil {
		return nil, err
	}

	name, err := guardString(in.Name, nameMaxLen)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrValidationFailed
	}

	en, err := guardString(in.En, enMaxLen)
	if err != nil {
		return nil, err
	}
	alias, err := guardString(in.Alias, aliasMaxLen)
	if err != nil {
		return nil, err
	}
	letter, err := guardString(in.Letter, letterMax)
	if err != nil {
		return nil, err
	}
	pic, err := guardString(in.Pic, picMaxLen)
	if err != nil {
		return nil, err
	}
	if !uintInRange(int8(in.Level), levelMax) || !uintInRange(int8(in.IsLocked), isLockedMax) || !uintInRange(int8(in.Status), statusMax) {
		return nil, ErrValidationFailed
	}

	a := &Actor{
		TypeID:    in.TypeID,
		TypeID1:   typeID1,
		Name:      name,
		En:        en,
		Alias:     alias,
		Letter:    letter,
		Pic:       pic,
		Level:     in.Level,
		IsLocked:  in.IsLocked,
		Status:    in.Status,
		UpdatedAt: s.now(),
	}
	return s.store.Create(ctx, a)
}

// Update applies a partial change to the actor identified by id. Only the
// fields present in the input are changed; a missing/recycled row returns
// ErrNotFound, an invalid type_id returns ErrTypeInvalid, and an empty/over-
// long name returns ErrValidationFailed. Re-applying the same input is
// idempotent (the persisted fields do not change).
func (s *Service) Update(ctx context.Context, id int32, in UpdateInput) (*Actor, error) {
	cur, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if cur == nil || cur.Recycled() {
		return nil, ErrNotFound
	}

	if in.TypeID != nil {
		typeID1, err := s.resolveType(ctx, *in.TypeID)
		if err != nil {
			return nil, err
		}
		cur.TypeID = *in.TypeID
		cur.TypeID1 = typeID1
	}
	if in.Name != nil {
		name, err := guardString(*in.Name, nameMaxLen)
		if err != nil {
			return nil, err
		}
		if name == "" {
			return nil, ErrValidationFailed
		}
		cur.Name = name
	}
	if in.En != nil {
		en, err := guardString(*in.En, enMaxLen)
		if err != nil {
			return nil, err
		}
		cur.En = en
	}
	if in.Alias != nil {
		alias, err := guardString(*in.Alias, aliasMaxLen)
		if err != nil {
			return nil, err
		}
		cur.Alias = alias
	}
	if in.Letter != nil {
		letter, err := guardString(*in.Letter, letterMax)
		if err != nil {
			return nil, err
		}
		cur.Letter = letter
	}
	if in.Pic != nil {
		pic, err := guardString(*in.Pic, picMaxLen)
		if err != nil {
			return nil, err
		}
		cur.Pic = pic
	}
	if in.Level != nil {
		if !uintInRange(*in.Level, levelMax) {
			return nil, ErrValidationFailed
		}
		cur.Level = *in.Level
	}
	if in.IsLocked != nil {
		if !uintInRange(*in.IsLocked, isLockedMax) {
			return nil, ErrValidationFailed
		}
		cur.IsLocked = *in.IsLocked
	}
	if in.Status != nil {
		if !uintInRange(*in.Status, statusMax) {
			return nil, ErrValidationFailed
		}
		cur.Status = *in.Status
	}

	cur.UpdatedAt = s.now()
	return s.store.Update(ctx, cur)
}

// resolveType implements ActorService::resolveType for a provided type_id: a
// non-positive id fails with validation_failed; a type that does not exist or
// does not belong to the actor module (mid != 8) fails with actor_type_invalid;
// otherwise it returns the type's pid as the derived type_id_1. With no type
// lookup wired (nil hook), the existence/mid check is skipped and type_id_1
// stays 0.
func (s *Service) resolveType(ctx context.Context, typeID int32) (int32, error) {
	if typeID <= 0 {
		return 0, ErrValidationFailed
	}
	if s.types == nil {
		return 0, nil
	}
	t, err := s.types(ctx, typeID)
	if err != nil {
		return 0, err
	}
	if t == nil || t.Mid != MID {
		return 0, ErrTypeInvalid
	}
	return t.Pid, nil
}

// Recycle moves visible actors into the recycle bin by setting recycled_at to
// the current time. Only rows already visible (`recycled_at IS NULL`) among ids
// are affected; rows already recycled or missing are ignored. It returns the
// number of rows changed.
func (s *Service) Recycle(ctx context.Context, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.store.SetRecycled(ctx, ids, s.now())
}

// Restore moves recycled actors back to visible by clearing recycled_at. Only
// rows currently recycled (`recycled_at IS NOT NULL`) among ids are affected;
// rows already visible or missing are ignored. It returns the number of rows
// changed.
func (s *Service) Restore(ctx context.Context, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.store.ClearRecycled(ctx, ids)
}

// List returns actors filtered by recycle-bin visibility, matching the current
// query's recycle filter: recycle=false returns visible rows, recycle=true
// returns rows in the recycle bin.
func (s *Service) List(ctx context.Context, recycle bool) ([]Actor, error) {
	if recycle {
		return s.store.ListRecycled(ctx)
	}
	return s.store.ListVisible(ctx)
}

// guardString trims the value with PHP's default trim characters and rejects
// an over-long value (rune count). The FormatCharGuard control-character check
// is not modelled here.
func guardString(s string, max int) (string, error) {
	s = strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(s) > max {
		return "", ErrValidationFailed
	}
	return s, nil
}

// uintInRange reports whether v is within [0, max], mirroring the v11
// strict-uint field range checks (level 0..9, is_locked 0..1, status 0..1).
func uintInRange(v int8, max int8) bool {
	return v >= 0 && v <= max
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	actors map[int32]*Actor
	next   int32
}

// NewMemoryStore returns an in-memory store seeded with the given actors. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Actor) *MemoryStore {
	m := &MemoryStore{actors: make(map[int32]*Actor, len(seed)), next: 1}
	for _, a := range seed {
		m.put(a)
	}
	return m
}

// put stores a defensive copy of a so callers cannot mutate stored state.
func (m *MemoryStore) put(a Actor) {
	cp := cloneActor(a)
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.actors[cp.ID] = &cp
}

// cloneActor returns a defensive copy of a (including a fresh RecycledAt
// value) so callers cannot mutate stored state through a shared pointer.
func cloneActor(a Actor) Actor {
	cp := a
	if a.RecycledAt != nil {
		t := *a.RecycledAt
		cp.RecycledAt = &t
	}
	return cp
}

// ListVisible implements Store.
func (m *MemoryStore) ListVisible(ctx context.Context) ([]Actor, error) {
	return m.list(ctx, false)
}

// ListRecycled implements Store.
func (m *MemoryStore) ListRecycled(ctx context.Context) ([]Actor, error) {
	return m.list(ctx, true)
}

// list filters by recycle state and applies the current query ordering:
// `updated_at DESC, id DESC`.
func (m *MemoryStore) list(_ context.Context, recycled bool) ([]Actor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Actor, 0, len(m.actors))
	for _, a := range m.actors {
		if a.Recycled() == recycled {
			out = append(out, cloneActor(*a))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// SetRecycled implements Store.
func (m *MemoryStore) SetRecycled(_ context.Context, ids []int32, at time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var changed int64
	for _, id := range ids {
		a, ok := m.actors[id]
		if !ok || a.RecycledAt != nil {
			continue
		}
		t := at
		a.RecycledAt = &t
		changed++
	}
	return changed, nil
}

// ClearRecycled implements Store.
func (m *MemoryStore) ClearRecycled(_ context.Context, ids []int32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var changed int64
	for _, id := range ids {
		a, ok := m.actors[id]
		if !ok || a.RecycledAt == nil {
			continue
		}
		a.RecycledAt = nil
		changed++
	}
	return changed, nil
}

// Find implements Store. It returns a defensive copy, or nil when the id does
// not exist.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Actor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.actors[id]
	if !ok {
		return nil, nil
	}
	cp := cloneActor(*a)
	return &cp, nil
}

// Create implements Store. It assigns the next id and stores a defensive copy.
func (m *MemoryStore) Create(_ context.Context, a *Actor) (*Actor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneActor(*a)
	cp.ID = m.next
	m.next++
	m.actors[cp.ID] = &cp
	ret := cloneActor(cp)
	return &ret, nil
}

// Update implements Store. It rewrites the row identified by a.ID. It returns
// (nil, nil) when the row does not exist; the service never reaches this
// because it loads the row via Find first.
func (m *MemoryStore) Update(_ context.Context, a *Actor) (*Actor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.actors[a.ID]; !ok {
		return nil, nil
	}
	cp := cloneActor(*a)
	m.actors[cp.ID] = &cp
	ret := cloneActor(cp)
	return &ret, nil
}
