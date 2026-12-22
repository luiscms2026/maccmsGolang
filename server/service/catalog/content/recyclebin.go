// Package content implements the D03 shared recycle-bin service
// (RecycleBinService) for the six catalog content entities: art (文章), manga
// (漫画), actor (演员), role (角色), topic (专题) and website (网址导航).
//
// All six entities use the timestamp soft delete `recycled_at` — never GORM's
// `deleted_at` — so "recycled" means `recycled_at IS NOT NULL` and "visible"
// means `recycled_at IS NULL`. The three operations reproduce v11
// RecycleBinService::recycle/restore (app/common/service/content/
// RecycleBinService.php:36,54) plus each entity's physical delete gate
// (ArtService::delete, MangaService::delete, ActorService::delete,
// RoleService::delete, TopicService::delete, WebsiteService::delete):
//
//   - Recycle sets recycled_at = now only on rows that are not yet recycled
//     (`WHERE id IN (...) AND recycled_at IS NULL`). Rows already recycled and
//     ids that do not exist are not counted, so the operation is idempotent.
//   - Restore clears recycled_at only on rows that are recycled
//     (`WHERE id IN (...) AND recycled_at IS NOT NULL`), likewise idempotent.
//   - Delete physically removes rows only from the recycle bin. If any id
//     refers to an existing non-recycled row the whole batch is rejected with
//     the entity's `<entity>_not_in_recycle` 422 machine code and nothing is
//     deleted (all-or-nothing; v11 never "deletes the ones it can"). Ids that
//     do not exist are ignored.
//
// Public visibility folds the two conditions the front end applies
// (`status = 1 AND recycled_at IS NULL`); Visible is the shared predicate.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface so a later GORM adapter can plug the six tables
// without touching this package; until then tests run against an in-memory
// store with synthetic values only.
//
// Out of scope for this slice and left to the integrator: the cache
// bumpDomain / Meili sync / page-cache invalidation that v11 fires after a
// successful recycle/restore/delete, the per-entity related-row cascade
// (art_i18n, content_tag, content_class, content_relation, vod_person, …),
// the own-disk image cleanup, and create/update/dedupe/batch CRUD.
package content

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Module ids shared by content_relation / MeiliSyncService (v11
// MeiliMid::ART/TOPIC/ACTOR/ROLE/WEBSITE/MANGA).
const (
	MidArt     int8 = 2
	MidTopic   int8 = 3
	MidActor   int8 = 8
	MidRole    int8 = 9
	MidWebsite int8 = 11
	MidManga   int8 = 12
)

// Machine codes for the per-entity physical-delete gate (v11 ErrorCode:
// ArtNotInRecycle, MangaNotInRecycle, ActorNotInRecycle, RoleNotInRecycle,
// TopicNotInRecycle, WebsiteNotInRecycle), all mapped to HTTP 422.
const (
	CodeArtNotInRecycle     = "art_not_in_recycle"
	CodeMangaNotInRecycle   = "manga_not_in_recycle"
	CodeActorNotInRecycle   = "actor_not_in_recycle"
	CodeRoleNotInRecycle    = "role_not_in_recycle"
	CodeTopicNotInRecycle   = "topic_not_in_recycle"
	CodeWebsiteNotInRecycle = "website_not_in_recycle"
)

// Entity identifies one catalog content module for the recycle-bin service.
// Name is the primary table name and, for these six modules, is also the
// cache-bump domain v11 passes to RecycleBinService (the two are always equal
// at every call site). Mid is the MeiliMid module id, and NotInRecycle is the
// 422 machine code raised when a physical-delete batch contains a live row.
type Entity struct {
	Name         string
	Mid          int8
	NotInRecycle string
}

// The six catalog content entities in v11 order of their not_in_recycle
// error-code declaration.
var (
	Art     = Entity{Name: "art", Mid: MidArt, NotInRecycle: CodeArtNotInRecycle}
	Manga   = Entity{Name: "manga", Mid: MidManga, NotInRecycle: CodeMangaNotInRecycle}
	Actor   = Entity{Name: "actor", Mid: MidActor, NotInRecycle: CodeActorNotInRecycle}
	Role    = Entity{Name: "role", Mid: MidRole, NotInRecycle: CodeRoleNotInRecycle}
	Topic   = Entity{Name: "topic", Mid: MidTopic, NotInRecycle: CodeTopicNotInRecycle}
	Website = Entity{Name: "website", Mid: MidWebsite, NotInRecycle: CodeWebsiteNotInRecycle}
)

// Recycled reports whether a content row is currently in the recycle bin. It
// matches v11's `recycled_at !== null` test: any non-NULL value, regardless of
// its timestamp, means "recycled"; nil means "visible with respect to recycle".
func Recycled(recycledAt *time.Time) bool { return recycledAt != nil }

// Visible reports whether a content row is publicly visible on the front end.
// It is the shared 02/03 visibility口径: status enabled (1) and not recycled
// (`status = 1 AND recycled_at IS NULL`). The same two conditions apply to all
// six entities — for website, status 1 is the "已审/收录" approved state.
func Visible(status int8, recycledAt *time.Time) bool {
	return status == 1 && recycledAt == nil
}

// NotInRecycleError is the structured physical-delete eligibility failure. It
// carries only the entity's machine code: v11 throws the bare
// ApiException(ErrorCode::<Entity>NotInRecycle) and never names which id
// failed, so the store executor and the HTTP adapter get only the code.
type NotInRecycleError struct {
	Code string
}

func (e *NotInRecycleError) Error() string { return e.Code }

// NotInRecycleCode returns the machine code of a NotInRecycleError, or "" when
// err is not one. It is the cheap assertion hook for tests and HTTP adapters.
func NotInRecycleCode(err error) string {
	var ne *NotInRecycleError
	if errors.As(err, &ne) {
		return ne.Code
	}
	return ""
}

// Store is the persistence boundary for the shared recycle/restore/delete
// rules. A GORM adapter implements it in production against the six content
// tables (art/manga/actor/role/topic/website) and their related rows;
// MemoryStore backs tests and local dev. Each method receives the table name so
// one adapter serves all entities, mirroring v11 RecycleBinService's
// `$table` parameter.
type Store interface {
	// Recycle sets recycled_at = at on the non-recycled rows among ids in
	// table and returns how many rows were actually updated. Rows already
	// recycled and ids that do not exist are not counted (v11 whereNull
	// guard), making the operation idempotent.
	Recycle(ctx context.Context, table string, ids []int32, at time.Time) (int64, error)
	// Restore clears recycled_at on the recycled rows among ids in table and
	// returns how many rows were actually updated (v11 whereNotNull guard).
	Restore(ctx context.Context, table string, ids []int32) (int64, error)
	// PurgeRecycled physically deletes the recycled rows among ids in table
	// (and, in the production adapter, their related rows). It is
	// all-or-nothing: if any id refers to an existing non-recycled row it
	// deletes nothing and reports hasLive=true so the service can reject the
	// whole batch; ids that do not exist are ignored. It returns the rows
	// actually deleted in ascending id order, each with its category id
	// (type_id, 0 when the table has no channel column).
	PurgeRecycled(ctx context.Context, table string, ids []int32) (deleted []Purged, hasLive bool, err error)
}

// WriteInvalidator is the write-after cache/index invalidation sink for
// recycle/restore/delete, mirroring v11 RecycleBinService::recycle/restore and
// the per-entity delete tail (ActorService::delete etc.):
//
//   - CacheKey::bumpDomain($domain) — bumps the content-list cache version;
//   - PageCacheInvalidator::invalidateContent($domain, $id, $categoryId) —
//     drops content:{domain}:{id}, category:{domain}:{categoryId} and home
//     page-cache tags;
//   - MeiliSyncService::syncMany($mid, $ids) — best-effort incremental sync.
//
// recycle/restore only bump the domain + Meili (v11 RecycleBinService does not
// touch the page cache); delete additionally invalidates the content/home tags
// per deleted id. The category tag on delete is NOT covered here because the
// Store contract returns only the deleted ids, not each row's type_id — the
// per-entity type_id enrichment (invalidateContentMany with category_id) is a
// contract gap the integrator must close (see the delete call site).
//
// The real Valkey domain bumper, page-cache invalidator and Meili client are
// wired by the integrator (待联调); a nil WriteInvalidator is a no-op and a
// failed invalidation is swallowed (the write is already committed).
type WriteInvalidator interface {
	// BumpDomain bumps the named cache-version domain (v11 CacheKey::bumpDomain).
	BumpDomain(ctx context.Context, domain string) error
	// InvalidateContent drops the content/category/home page-cache tags for one
	// content id (v11 PageCacheInvalidator::invalidateContent). categoryID may
	// be nil when no category is known.
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	// SyncMeili triggers the best-effort incremental Meili sync for the given
	// module and ids (v11 MeiliSyncService::syncOne/syncMany). It never fails.
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// Service implements the D03 shared recycle-bin service. The now function is
// the injected clock so recycle timestamps are deterministic in tests; it
// defaults to time.Now.
type Service struct {
	store       Store
	now         func() time.Time
	invalidator WriteInvalidator
}

// Option customizes a Service.
type Option func(*Service)

// WithInvalidator injects the write-after cache/index invalidation sink. A nil
// sink is a no-op.
func WithInvalidator(w WriteInvalidator) Option {
	return func(s *Service) { s.invalidator = w }
}

// New returns a Service backed by store. A nil store must not be passed; tests
// may override the unexported now field to fix the clock.
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Recycle moves the given rows of entity e into the recycle bin by setting
// recycled_at to the current time. Only rows already visible
// (`recycled_at IS NULL`) among ids are affected; rows already recycled or
// missing are ignored, so a second Recycle over the same ids changes zero rows.
// It returns the number of rows changed.
func (s *Service) Recycle(ctx context.Context, e Entity, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := s.store.Recycle(ctx, e.Name, ids, s.now())
	if err != nil {
		return 0, err
	}
	if n > 0 {
		s.bumpAndSync(ctx, e, ids)
	}
	return n, nil
}

// Restore moves the given rows of entity e back to visible by clearing
// recycled_at. Only rows currently recycled (`recycled_at IS NOT NULL`) among
// ids are affected; rows already visible or missing are ignored. It returns
// the number of rows changed.
func (s *Service) Restore(ctx context.Context, e Entity, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := s.store.Restore(ctx, e.Name, ids)
	if err != nil {
		return 0, err
	}
	if n > 0 {
		s.bumpAndSync(ctx, e, ids)
	}
	return n, nil
}

// Delete physically removes the given rows of entity e. Only rows already in
// the recycle bin are deleted; if any id refers to an existing non-recycled
// row the whole batch is rejected with e.NotInRecycle (v11
// `<entity>_not_in_recycle`, HTTP 422) and nothing is deleted. Ids that do not
// exist are ignored. It returns the number of rows deleted.
func (s *Service) Delete(ctx context.Context, e Entity, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	deleted, hasLive, err := s.store.PurgeRecycled(ctx, e.Name, ids)
	if err != nil {
		return 0, err
	}
	if hasLive {
		return 0, &NotInRecycleError{Code: e.NotInRecycle}
	}
	if len(deleted) > 0 {
		s.bumpAndSync(ctx, e, ids)
		s.invalidateContents(ctx, e, deleted)
	}
	return int64(len(deleted)), nil
}

// Purged is one physically-deleted row: its id and its category id (type_id;
// 0 when the table has no channel column), needed for the write-after
// category page-cache invalidation (v11 invalidateContentMany category_id).
type Purged struct {
	ID     int32
	TypeID int32
}

// bumpAndSync fires the domain bump + Meili sync shared by recycle/restore/delete
// (v11 RecycleBinService::recycle/restore: bumpDomain($domain) + syncMeili).
func (s *Service) bumpAndSync(ctx context.Context, e Entity, ids []int32) {
	if s.invalidator == nil {
		return
	}
	_ = s.invalidator.BumpDomain(ctx, e.Name)
	s.invalidator.SyncMeili(ctx, int(e.Mid), ids)
}

// invalidateContents fires the per-id content/category/home page-cache
// invalidation after a physical delete (v11 ArtService::delete
// invalidateContentMany with category_id = type_id). Rows without a channel
// column pass a nil categoryID.
func (s *Service) invalidateContents(ctx context.Context, e Entity, deleted []Purged) {
	if s.invalidator == nil {
		return
	}
	for _, p := range deleted {
		var categoryID *int32
		if p.TypeID != 0 {
			categoryID = &p.TypeID
		}
		_ = s.invalidator.InvalidateContent(ctx, e.Name, p.ID, categoryID)
	}
}

// Row is the minimal content-row state the recycle/restore/delete/visibility
// rules need: the id, the status (1 = enabled/approved) and the recycled_at
// soft-delete marker.
type Row struct {
	ID         int32
	Status     int8
	TypeID     int32
	RecycledAt *time.Time
}

// cloneRow returns a defensive copy of r (including a fresh RecycledAt value)
// so callers cannot mutate stored state through a shared pointer.
func cloneRow(r Row) Row {
	cp := r
	if r.RecycledAt != nil {
		t := *r.RecycledAt
		cp.RecycledAt = &t
	}
	return cp
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Related rows (i18n / content_tag / content_class /
// content_relation) are not modelled: they carry no information the
// recycle/restore/delete rules need and their deletion is the GORM adapter's
// concern.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[string]map[int32]*Row
}

// NewMemoryStore returns an empty in-memory store. Seed it with Add before use.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[string]map[int32]*Row)}
}

// Add seeds (or overwrites) the given rows under table. It is a test/dev
// helper; the production GORM adapter reads and writes the real tables instead.
func (m *MemoryStore) Add(table string, rows ...Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.rows[table]
	if !ok {
		t = make(map[int32]*Row)
		m.rows[table] = t
	}
	for _, r := range rows {
		cp := cloneRow(r)
		t[cp.ID] = &cp
	}
}

// Recycle implements Store.
func (m *MemoryStore) Recycle(_ context.Context, table string, ids []int32, at time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var changed int64
	for _, id := range ids {
		if r, ok := m.rows[table][id]; ok && r.RecycledAt == nil {
			t := at
			r.RecycledAt = &t
			changed++
		}
	}
	return changed, nil
}

// Restore implements Store.
func (m *MemoryStore) Restore(_ context.Context, table string, ids []int32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var changed int64
	for _, id := range ids {
		if r, ok := m.rows[table][id]; ok && r.RecycledAt != nil {
			r.RecycledAt = nil
			changed++
		}
	}
	return changed, nil
}

// PurgeRecycled implements Store. The all-or-nothing check runs before any
// deletion, matching v11's lock-then-verify-then-delete transaction: if any
// existing row among ids is not recycled, nothing is deleted and hasLive is
// true.
func (m *MemoryStore) PurgeRecycled(_ context.Context, table string, ids []int32) ([]Purged, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	t := m.rows[table]
	for _, id := range ids {
		if r, ok := t[id]; ok && r.RecycledAt == nil {
			return nil, true, nil
		}
	}
	deleted := make([]Purged, 0, len(ids))
	for _, id := range ids {
		if r, ok := t[id]; ok {
			delete(t, id)
			deleted = append(deleted, Purged{ID: id, TypeID: r.TypeID})
		}
	}
	sort.Slice(deleted, func(i, j int) bool { return deleted[i].ID < deleted[j].ID })
	return deleted, false, nil
}
