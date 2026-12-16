// Package websiterepeat implements the D03 website-directory (网址导航)
// repeat-name dedupe: deleteRepeats(retain) groups the non-recycled websites
// by name, keeps the min or max id per duplicate group, and physically
// deletes the rest. It mirrors v11 WebsiteService::deleteRepeats
// (app/common/service/WebsiteService.php:998) and the POST
// /admin/websites/repeat/delete controller (app/admin/controller/
// Website.php:118, issue #245 — v10 `del?repeat=1&retain=min|max`):
//
//   - retain must be "min" or "max", otherwise validation_failed (HTTP 422);
//   - grouping only considers rows with recycled_at IS NULL — recycled rows
//     never make a name "duplicate", mirroring the repeat=1 list's判定;
//   - each group with more than one row keeps the min (or max) id and
//     physically deletes the others through the same locked purge path as the
//     recycle-bin physical delete, including the related-row cascade
//     (website_i18n, content_tag/content_class with mid=11);
//   - the result is {deleted, groups}: deleted is the number of rows actually
//     physically removed, groups is the number of duplicate name groups; when
//     there are no duplicates both are 0 and nothing is deleted;
//   - after a non-empty purge the injected invalidator bumps the `website`
//     cache domain and invalidates each deleted item's page-cache tags
//     (v11 afterPurge's bumpDomain + invalidateContentMany; the Meili sync and
//     own-disk image cleanup are the integrator's cascade concerns and are out
//     of scope here).
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `website` / `website_i18n` /
// `content_tag` / `content_class` tables without touching this package, and
// the cache/page-cache invalidation is expressed through the injected
// Invalidator. Tests run against an in-memory store with synthetic values
// only; no database, network or real data is involved.
package websiterepeat

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Domain is the cache domain and page-cache domain name v11 passes to
// bumpDomain / invalidateContentMany for website rows (WebsiteService::MID's
// table name, "website").
const Domain = "website"

// CodeValidationFailed is the v11 machine code for an invalid retain value
// (ErrorCode::ValidationFailed), mapped to HTTP 422 by the integrator.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed corresponds to v11 `validation_failed`: retain is not
// "min" or "max", so no grouping or deletion happens.
var ErrValidationFailed = errors.New("websiterepeat: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// Row is the minimal website row state the repeat dedupe needs: the id, the
// name (the grouping key) and the owning type_id (the page-cache category tag
// invalidated after a physical delete). A nil RecycledAt means the row is
// visible (recycled_at IS NULL); the store only returns visible rows from
// NonRecycled, so recycled rows never participate in dedup detection.
type Row struct {
	ID         int32
	Name       string
	TypeID     int32
	RecycledAt *time.Time
}

// Store is the persistence boundary for the repeat-name dedupe. A GORM adapter
// implements it in production against the `website` table (and its related
// rows); MemoryStore backs tests and local dev. Purge must reuse the same
// physical-delete-and-cascade path as the recycle-bin physical delete — v11
// purgeLockedRows(ids, requireRecycled=false) plus deleteRelatedRows — so
// website_i18n / content_tag / content_class rows are removed together with
// each website row.
type Store interface {
	// NonRecycled returns every visible website row (recycled_at IS NULL).
	// Ordering is not required: the service groups and selects the keep/target
	// ids itself.
	NonRecycled(ctx context.Context) ([]Row, error)
	// Purge physically deletes the given website ids and cascades their
	// related rows, returning the ids actually deleted in ascending order. Ids
	// that do not exist are ignored (a row recycled or removed by a concurrent
	// writer between NonRecycled and Purge simply drops out of the result).
	Purge(ctx context.Context, ids []int32) ([]int32, error)
}

// Invalidator is the write-after cache/page-cache invalidation sink reserved
// for the integrator, mirroring v11 WebsiteService::afterPurge. The production
// adapter bumps the `website` cache domain (CacheKey::bumpDomain) and
// invalidates each deleted item's page-cache tags (PageCacheInvalidator::
// invalidateContentMany with domain "website" and category_id = type_id). A
// nil Invalidator is a no-op; the service ignores a failed invalidation,
// matching v11's best-effort afterPurge (deletion already committed).
type Invalidator interface {
	// BumpDomain bumps the read-cache domain version (domain is always
	// Domain = "website").
	BumpDomain(ctx context.Context, domain string) error
	// InvalidateContent invalidates the page-cache tags of one deleted item:
	// its detail page, its category list page (categoryID is always the
	// website's type_id, matching v11), and the home tag.
	InvalidateContent(ctx context.Context, domain string, id int, categoryID *int) error
}

// Result is the deleteRepeats outcome, mirroring v11's
// array{deleted: int, groups: int}.
type Result struct {
	// Deleted is the number of rows physically removed.
	Deleted int
	// Groups is the number of name groups that had more than one visible row
	// (the duplicate groups).
	Groups int
}

// Service implements the D03 website repeat-name dedupe slice.
type Service struct {
	store       Store
	invalidator Invalidator
}

// Option configures a Service.
type Option func(*Service)

// WithInvalidator injects the write-after cache/page-cache invalidation sink.
func WithInvalidator(inv Invalidator) Option {
	return func(s *Service) { s.invalidator = inv }
}

// New returns a Service backed by store, applying any options. A nil store must
// not be passed.
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// DeleteRepeats groups the non-recycled websites by name and, for each name
// that appears more than once, keeps the min (retain="min") or max
// (retain="max") id and physically deletes the rest. An invalid retain returns
// ErrValidationFailed and performs no work; when there are no duplicates it
// returns {Deleted: 0, Groups: 0} without deleting or invalidating anything.
// On success it returns the number of rows deleted and the number of duplicate
// groups, after firing the injected invalidator (when wired).
func (s *Service) DeleteRepeats(ctx context.Context, retain string) (Result, error) {
	keepMin, err := normalizeRetain(retain)
	if err != nil {
		return Result{}, err
	}

	rows, err := s.store.NonRecycled(ctx)
	if err != nil {
		return Result{}, err
	}

	targets, groups := repeatTargets(rows, keepMin)
	if len(targets) == 0 {
		return Result{Deleted: 0, Groups: groups}, nil
	}

	deleted, err := s.store.Purge(ctx, targets)
	if err != nil {
		return Result{}, err
	}

	s.invalidate(ctx, deletedRows(rows, deleted))

	return Result{Deleted: len(deleted), Groups: groups}, nil
}

// normalizeRetain validates retain, mirroring v11's strict in_array against
// ['min', 'max']: exactly "min" keeps the smallest id, exactly "max" keeps the
// largest id, anything else is validation_failed.
func normalizeRetain(retain string) (keepMin bool, err error) {
	switch retain {
	case "min":
		return true, nil
	case "max":
		return false, nil
	default:
		return false, ErrValidationFailed
	}
}

// repeatTargets groups the visible rows by name and returns the ids to delete
// (every row of a duplicate group except the kept one, ascending) plus the
// number of duplicate groups. A group is "duplicate" only when more than one
// visible row shares the name; single-row names contribute nothing.
func repeatTargets(rows []Row, keepMin bool) (targets []int32, groups int) {
	byName := make(map[string][]Row, len(rows))
	for _, r := range rows {
		byName[r.Name] = append(byName[r.Name], r)
	}

	for _, group := range byName {
		if len(group) < 2 {
			continue
		}
		groups++

		keepID := group[0].ID
		for _, r := range group[1:] {
			if keepMin {
				if r.ID < keepID {
					keepID = r.ID
				}
			} else if r.ID > keepID {
				keepID = r.ID
			}
		}

		for _, r := range group {
			if r.ID != keepID {
				targets = append(targets, r.ID)
			}
		}
	}

	sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
	return targets, groups
}

// deletedRows projects the actually-deleted ids back to their full rows so the
// invalidator receives each item's type_id. Rows absent from the visible set
// (not possible for ids Purge reported as deleted) are skipped.
func deletedRows(rows []Row, deleted []int32) []Row {
	byID := make(map[int32]Row, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	out := make([]Row, 0, len(deleted))
	for _, id := range deleted {
		if r, ok := byID[id]; ok {
			out = append(out, r)
		}
	}
	return out
}

// invalidate fires the cache-domain bump once and the per-item page-cache
// invalidation for every deleted row, mirroring v11 afterPurge. A nil
// invalidator or an empty set is a no-op; failures are ignored (best-effort).
func (s *Service) invalidate(ctx context.Context, rows []Row) {
	if s.invalidator == nil || len(rows) == 0 {
		return
	}
	_ = s.invalidator.BumpDomain(ctx, Domain)
	for _, r := range rows {
		categoryID := int(r.TypeID)
		_ = s.invalidator.InvalidateContent(ctx, Domain, int(r.ID), &categoryID)
	}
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
// persist real data. Names are compared exactly (no MySQL collation), so
// case/accent equivalence is deliberately not emulated here. Related rows
// (website_i18n / content_tag / content_class) are not modelled: they carry no
// information the dedupe rules need and their cascade deletion is the GORM
// adapter's concern.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int32]*Row
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(seed ...Row) *MemoryStore {
	m := &MemoryStore{rows: make(map[int32]*Row, len(seed))}
	for _, r := range seed {
		cp := cloneRow(r)
		m.rows[cp.ID] = &cp
	}
	return m
}

// NonRecycled implements Store: it returns the visible rows (recycled_at IS
// NULL), excluding recycle-bin rows.
func (m *MemoryStore) NonRecycled(_ context.Context) ([]Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Row, 0, len(m.rows))
	for _, r := range m.rows {
		if r.RecycledAt == nil {
			out = append(out, cloneRow(*r))
		}
	}
	return out, nil
}

// Purge implements Store: it physically deletes the existing rows among ids
// (ignoring missing ids) and returns the deleted ids ascending. Related-row
// cascade is the GORM adapter's concern and is not modelled here.
func (m *MemoryStore) Purge(_ context.Context, ids []int32) ([]int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := make([]int32, 0, len(ids))
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			deleted = append(deleted, id)
		}
	}
	sort.Slice(deleted, func(i, j int) bool { return deleted[i] < deleted[j] })
	return deleted, nil
}
