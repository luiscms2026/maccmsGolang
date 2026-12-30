// Package typedupe implements the D03 duplicate-category two-step slice
// (v11 issue #266, v10 ResourceHub::previewDuplicateTypes/cleanDuplicateTypes):
// the read-only preview that groups `type` rows by `(name, pid, mid)` and
// recommends a keep row per group, and the transactional clean that re-points
// content rows (`type_id`/`type_id_1`), child categories (`pid`) and other
// categories' `union_ids` to the kept row, deletes the duplicates and their
// `type_i18n` rows, and writes a `type_clean_backup` row with the deleted data
// and re-pointing manifest. It mirrors v11 TypeDuplicateService
// (app/common/service/TypeDuplicateService.php:36 preview / :84 clean / :138
// type_clean_backup) and the `POST /admin/types/duplicates/clean` validate
// bounds (app/common/validate/TypeDuplicateCleanValidate.php: actions <=100,
// each delete_ids <=100, strict positive ints).
//
// Judgement dimension is `name + pid + mid`. preview() is read-only; clean()
// runs the whole mutation as one transaction with row locks (the `lock(true)`
// reads of keep and delete rows), so the keep row must exist (else not_found),
// every delete id must exist (else not_found), every delete row must belong to
// the same group as the keep row (name/pid/mid equal, else validation_failed),
// and keep must not be among delete_ids (else validation_failed). Empty actions
// and over-limit actions fail with validation_failed. After commit the injected
// invalidators fire `bumpDomain('type')` and per-deleted-id page-cache
// invalidation, mirroring v11's post-commit `CacheKey::bumpDomain('type')` plus
// `PageCacheInvalidator::invalidateType` for each removed id.
//
// The package is self-contained and side-effect free: persistence is expressed
// through the Store / Cleaner interfaces so a later GORM adapter can plug the
// `type` / `type_i18n` / content tables / `type_clean_backup` table without
// touching this package; tests run against the in-memory store with synthetic
// values only. No database, network or real data is involved. The real
// Valkey/Meili/page-cache adapters are left to the integrator (待联调); a nil
// invalidator is a no-op.
package typedupe

import (
	"context"
	"errors"
	"sort"
	"time"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422 / 404 responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrValidationFailed maps to v11 validation_failed (422): empty actions,
	// over-limit actions/delete_ids, a keep id among delete_ids, or a delete
	// row whose name/pid/mid differs from the keep row (different group).
	ErrValidationFailed = errors.New("typedupe: validation_failed")
	// ErrNotFound maps to v11 not_found (404): a keep id or delete id that does
	// not exist.
	ErrNotFound = errors.New("typedupe: not_found")

	// ErrCleanUnsupported is returned by Service.Clean when the backing store
	// does not implement Cleaner (the transaction/row-lock clean slice is not
	// yet wired for that adapter — 待联调). It is a Go-side capability gap, not
	// a v11 machine code.
	ErrCleanUnsupported = errors.New("typedupe: store does not support clean")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Request bounds mirroring v11 TypeDuplicateCleanValidate (max:100 on actions
// and on each delete_ids; strict positive ints). The 65535 upper bound is a
// PHP id-column-width guard not reproduced for Go's int32 ids (same as the
// taxonomy package's normalizeIDs).
const (
	maxActions   = 100
	maxDeleteIDs = 100
)

// contentTableByMid maps a type mid to its content table, mirroring v11
// TypeDuplicateService::CONTENT_TABLES. Mids without a mapping (3=topic,
// 9=role) have no content table, so their duplicates have no content to
// re-point.
var contentTableByMid = map[int8]string{
	1:  "vod",
	2:  "art",
	8:  "actor",
	11: "website",
	12: "manga",
}

// Type is the full view of a `type` row needed by the duplicate slices. The
// maintained judgement reads sort/logo/pic/seo_des/seo_title/tpl/tpl_list/
// tpl_detail/tpl_play/tpl_down plus the raw `extend` JSON; the clean slice
// re-points content by mid, children by pid and other categories' `union_ids`,
// and the backup payload snapshots the whole deleted row. Extend is nil for a
// NULL column and otherwise carries the raw JSON string; UnionIDs is nil for a
// NULL column and otherwise carries the parsed id array (possibly empty).
type Type struct {
	ID        int32      `json:"id"`
	Name      string     `json:"name"`
	En        string     `json:"en"`
	Sort      int32      `json:"sort"`
	Mid       int8       `json:"mid"`
	Pid       int32      `json:"pid"`
	Status    int8       `json:"status"`
	Tpl       string     `json:"tpl"`
	TplList   string     `json:"tpl_list"`
	TplDetail string     `json:"tpl_detail"`
	TplPlay   string     `json:"tpl_play"`
	TplDown   string     `json:"tpl_down"`
	SeoKey    string     `json:"seo_key"`
	SeoDes    string     `json:"seo_des"`
	SeoTitle  string     `json:"seo_title"`
	UnionIDs  []int32    `json:"union_ids" gorm:"column:union_ids;serializer:json"`
	Extend    *string    `json:"extend"`
	Logo      string     `json:"logo"`
	Pic       string     `json:"pic"`
	JumpURL   string     `json:"jump_url"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// I18n is one `type_i18n` row, snapshotted into the backup payload before its
// deletion (v11 type_i18n columns: type_id/lang composite PK plus
// name/seo_key/seo_des/seo_title/status/source/updated_at).
type I18n struct {
	TypeID    int32      `json:"type_id"`
	Lang      string     `json:"lang"`
	Name      string     `json:"name"`
	SeoKey    string     `json:"seo_key"`
	SeoDes    string     `json:"seo_des"`
	SeoTitle  string     `json:"seo_title"`
	Status    int8       `json:"status"`
	Source    string     `json:"source"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// DupKey is one duplicate group identity: the (name, pid, mid) triple that
// more than one type row shares.
type DupKey struct {
	Name string
	Pid  int32
	Mid  int8
}

// PreviewItem is one duplicate row's summary in a preview group.
type PreviewItem struct {
	ID           int32
	En           string
	Sort         int32
	ContentCount int
	ChildCount   int
	Maintained   bool
}

// PreviewGroup is one duplicate group: its identity, the recommended keep id
// and the per-row summaries (already ordered by the recommendation rule).
type PreviewGroup struct {
	Name            string
	Pid             int32
	Mid             int8
	RecommendedKeep int32
	Items           []PreviewItem
}

// CleanAction is one keep+delete instruction submitted to clean.
type CleanAction struct {
	KeepID    int32   `json:"keep_id"`
	DeleteIDs []int32 `json:"delete_ids"`
}

// CleanOutcome is the full clean result including the deleted ids, which the
// service needs for per-id page-cache invalidation. The public CleanResult is
// this minus DeletedIDs (v11 unsets `ids` before returning).
type CleanOutcome struct {
	Deleted           int
	RepointedContent  int
	RepointedChildren int
	BackupID          int32
	DeletedIDs        []int32
}

// CleanResult is the public clean result, mirroring v11 clean()'s returned
// array after `unset($result['ids'])`.
type CleanResult struct {
	Deleted           int   `json:"deleted"`
	RepointedContent  int   `json:"repointed_content"`
	RepointedChildren int   `json:"repointed_children"`
	BackupID          int32 `json:"backup_id"`
}

// BackupPayload mirrors the type_clean_backup.payload JSON document (v11
// clean()'s json_encode with JSON_UNESCAPED_UNICODE): the deleted type rows,
// their deleted i18n rows, the submitted actions and the re-pointed counts.
type BackupPayload struct {
	Types     []Type          `json:"types"`
	I18n      []I18n          `json:"i18n"`
	Actions   []CleanAction   `json:"actions"`
	Repointed BackupRepointed `json:"repointed"`
}

// BackupRepointed is the re-pointing manifest inside the backup payload.
type BackupRepointed struct {
	Content  int `json:"content"`
	Children int `json:"children"`
	UnionIDs int `json:"union_ids"`
}

// Store is the persistence boundary for the preview slice and the read side of
// clean. A GORM adapter implements it in production; MemoryStore backs tests
// and local dev.
type Store interface {
	// DuplicateKeys returns the distinct (name, pid, mid) keys having more
	// than one type row (v11 GROUP BY ... HAVING count(*) > 1).
	DuplicateKeys(ctx context.Context) ([]DupKey, error)
	// FindGroup returns all types sharing (name, pid, mid), ordered by id
	// ascending (v11 `order('id','asc')`).
	FindGroup(ctx context.Context, name string, pid int32, mid int8) ([]*Type, error)
	// ContentCount returns the number of content rows whose type_id or
	// type_id_1 equals id in the table mapped by mid (0 when mid has no
	// content table), mirroring TypeDuplicateService::contentCount.
	ContentCount(ctx context.Context, mid int8, id int32) (int, error)
	// ChildCount returns the number of type rows whose pid equals id.
	ChildCount(ctx context.Context, id int32) (int, error)
}

// Cleaner is the store capability behind Service.Clean. It performs the whole
// v11 clean transaction body atomically — the row-locked keep read, the
// per-action validation (keep in delete_ids / empty ids / different group /
// missing rows), the content/children/union_ids re-pointing, the i18n+type
// deletion, and the type_clean_backup insert — and returns the outcome plus
// the deleted ids (for per-id page-cache invalidation). It is a separate
// interface from Store so adapters that have not wired the transaction/row-lock
// clean (待联调) keep compiling; Service.Clean reports that gap explicitly.
type Cleaner interface {
	Clean(ctx context.Context, actions []CleanAction, adminID int32) (CleanOutcome, error)
}

// CacheInvalidator is the write-after cache-domain invalidation sink reserved
// for the integrator. The production implementation bumps the `type` cache
// domain (v11 CacheKey::bumpDomain('type')). The real Valkey adapter is blocked
// for this slice (待联调); a nil CacheInvalidator is a no-op.
type CacheInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
}

// PageCacheInvalidator is the per-type page-cache invalidation sink reserved
// for the integrator (v11 PageCacheInvalidator::invalidateType for each removed
// id). The real adapter is blocked for this slice (待联调); nil is a no-op.
type PageCacheInvalidator interface {
	InvalidateType(ctx context.Context, id int32) error
}

// Service implements the D03 duplicate-category slice: the read-only preview
// and the transactional clean. The cache invalidators are injected
// dependencies, wired by the integrator; nil is a no-op.
type Service struct {
	store Store
	cache CacheInvalidator
	pages PageCacheInvalidator
}

// Option configures a Service.
type Option func(*Service)

// WithCacheInvalidator injects the write-after cache-domain invalidation sink.
func WithCacheInvalidator(c CacheInvalidator) Option {
	return func(s *Service) { s.cache = c }
}

// WithPageCacheInvalidator injects the per-type page-cache invalidation sink.
func WithPageCacheInvalidator(p PageCacheInvalidator) Option {
	return func(s *Service) { s.pages = p }
}

// New returns a Service backed by the given store, applying any options.
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Preview returns the duplicate groups and their recommended keep rows,
// mirroring v11 TypeDuplicateService::preview: group type rows by
// (name, pid, mid) with more than one member, compute each row's content_count
// (type_id + type_id_1 in its mid's content table), child_count (pid) and
// maintained flag (any of sort/logo/pic/seo_des/seo_title/tpl/tpl_list/
// tpl_detail/tpl_play/tpl_down non-empty, or a non-trivial extend), then order
// each group by maintained first, content_count descending, id ascending and
// recommend the first row's id. It is read-only.
func (s *Service) Preview(ctx context.Context) ([]PreviewGroup, error) {
	keys, err := s.store.DuplicateKeys(ctx)
	if err != nil {
		return nil, err
	}

	groups := make([]PreviewGroup, 0, len(keys))
	for _, k := range keys {
		rows, err := s.store.FindGroup(ctx, k.Name, k.Pid, k.Mid)
		if err != nil {
			return nil, err
		}
		if len(rows) < 2 {
			// Defensive: DuplicateKeys promised >1 member.
			continue
		}

		items := make([]PreviewItem, 0, len(rows))
		for _, row := range rows {
			cc, err := s.store.ContentCount(ctx, row.Mid, row.ID)
			if err != nil {
				return nil, err
			}
			child, err := s.store.ChildCount(ctx, row.ID)
			if err != nil {
				return nil, err
			}
			items = append(items, PreviewItem{
				ID:           row.ID,
				En:           row.En,
				Sort:         row.Sort,
				ContentCount: cc,
				ChildCount:   child,
				Maintained:   Maintained(row),
			})
		}
		sortPreviewItems(items)

		groups = append(groups, PreviewGroup{
			Name:            k.Name,
			Pid:             k.Pid,
			Mid:             k.Mid,
			RecommendedKeep: items[0].ID,
			Items:           items,
		})
	}
	return groups, nil
}

// Maintained reports whether a type row is "已维护", mirroring v11
// TypeDuplicateService::isMaintained: any of the MAINTAINED_FIELDS (sort,
// logo, pic, seo_des, seo_title, tpl, tpl_list, tpl_detail, tpl_play,
// tpl_down) is non-empty, or the raw extend JSON is neither NULL nor one of
// "" / "[]" / "{}" / "null". A non-zero sort counts (v11 `!empty`).
func Maintained(t *Type) bool {
	if t.Sort != 0 {
		return true
	}
	for _, f := range []string{t.Logo, t.Pic, t.SeoDes, t.SeoTitle, t.Tpl, t.TplList, t.TplDetail, t.TplPlay, t.TplDown} {
		if f != "" {
			return true
		}
	}
	if t.Extend == nil {
		return false
	}
	e := *t.Extend
	return e != "" && e != "[]" && e != "{}" && e != "null"
}

// sortPreviewItems orders items by the v11 recommendation rule: maintained
// first, then content_count descending, then id ascending (usort's comparator).
func sortPreviewItems(items []PreviewItem) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Maintained != b.Maintained {
			return a.Maintained
		}
		if a.ContentCount != b.ContentCount {
			return a.ContentCount > b.ContentCount
		}
		return a.ID < b.ID
	})
}

// Clean removes duplicate categories, mirroring v11 TypeDuplicateService::clean.
// It first applies the pure validate-layer bounds (empty actions, over-limit
// actions/delete_ids, non-positive ids → validation_failed), then delegates the
// whole transaction to the store's Cleaner (row-locked reads, group checks,
// re-pointing, deletion and backup insert). After a successful commit the
// injected invalidators fire bumpDomain('type') and per-deleted-id page-cache
// invalidation; a cache failure never undoes the committed write.
//
// A store that does not implement Cleaner returns ErrCleanUnsupported.
func (s *Service) Clean(ctx context.Context, actions []CleanAction, adminID int32) (CleanResult, error) {
	if len(actions) == 0 {
		return CleanResult{}, ErrValidationFailed
	}
	if len(actions) > maxActions {
		return CleanResult{}, ErrValidationFailed
	}
	for _, a := range actions {
		if a.KeepID <= 0 {
			return CleanResult{}, ErrValidationFailed
		}
		if len(a.DeleteIDs) > maxDeleteIDs {
			return CleanResult{}, ErrValidationFailed
		}
		for _, id := range a.DeleteIDs {
			if id <= 0 {
				return CleanResult{}, ErrValidationFailed
			}
		}
	}

	c, ok := s.store.(Cleaner)
	if !ok {
		return CleanResult{}, ErrCleanUnsupported
	}
	outcome, err := c.Clean(ctx, actions, adminID)
	if err != nil {
		return CleanResult{}, err
	}

	s.afterClean(ctx, outcome.DeletedIDs)

	return CleanResult{
		Deleted:           outcome.Deleted,
		RepointedContent:  outcome.RepointedContent,
		RepointedChildren: outcome.RepointedChildren,
		BackupID:          outcome.BackupID,
	}, nil
}

// afterClean fires the post-commit cache invalidation: one bumpDomain('type')
// and one per-type page-cache invalidation for each deleted id. Nil sinks are
// no-ops; a failed bump/invalidation is ignored here — the already-committed
// write must not be undone by a cache failure (observability is the
// integrator's concern).
func (s *Service) afterClean(ctx context.Context, deletedIDs []int32) {
	if s.cache != nil {
		_ = s.cache.BumpDomain(ctx, "type")
	}
	if s.pages != nil {
		for _, id := range deletedIDs {
			_ = s.pages.InvalidateType(ctx, id)
		}
	}
}

// dedupe collapses duplicate ids, preserving first-seen order (mirroring v11
// `array_values(array_unique(...))` in clean).
func dedupe(ids []int32) []int32 {
	seen := make(map[int32]struct{}, len(ids))
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// contains reports whether ids contains v.
func contains(ids []int32, v int32) bool {
	for _, id := range ids {
		if id == v {
			return true
		}
	}
	return false
}

// repointUnionIDs rewrites union_ids replacing every delID with keepID and
// de-duplicating in place, preserving first-seen order (v11 repointUnion's
// array_map + array_unique + array_values).
func repointUnionIDs(ids []int32, delID, keepID int32) []int32 {
	out := make([]int32, 0, len(ids))
	seen := make(map[int32]struct{}, len(ids))
	for _, v := range ids {
		if v == delID {
			v = keepID
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
