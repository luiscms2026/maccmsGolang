// Package typebatch implements the D03 catalog type batch-write slice: the
// PATCH /admin/types/batch (batchUpdate) and PATCH /admin/types/status
// (batchStatus) service bodies, mirroring v11 TypeService::batchUpdate /
// TypeService::batchStatus and their post-write cache invalidation
// (app/common/service/TypeService.php:582,702; app/admin/controller/Type.php:105,132).
//
// batchUpdate applies per-item field updates (name/en/sort/tpl/tpl_list/
// tpl_detail) in one all-or-nothing batch. name is defaulted to the unknown
// name ("未知", v11 Lang::get('type.unknown_name') in the default language)
// when blank; en is resolved exactly like the create/update slice (trim +
// lower-case for hand-filled values, pinyin fallback from the name, empty
// pinyin → validation_failed) and checked for global uniqueness — so any
// illegal item (missing id → not_found, duplicate en → type_en_duplicate,
// empty pinyin → validation_failed) rolls back the whole batch with no
// partial writes.
//
// batchStatus sets status on every id in one atomic update, validating
// status ∈ {0,1} first (anything else → validation_failed), and returns the
// deduplicated id count — so a replayed request reports a stable updated
// number while the persisted state is unchanged.
//
// Both write paths fire the injected CacheInvalidator after a successful write
// (v11 CacheKey::bumpDomain + PageCacheInvalidator::invalidateTypeTemplates/
// invalidateHome). The real Valkey / Meili / page-cache adapters are the
// integrator's concern and are deliberately not wired here; this package only
// depends on the interface, so tests run against a recording invalidator with
// synthetic values and no database, network or real data.
//
// Out of scope for this package (kept for later slices / cross-domain wiring):
// the HTTP adapter and permission points (type.update), the strict JSON decode
// that rejects unknown keys and explicit nulls, the field charset/length
// validation that v11 performs in TypeBatchItemValidate (en charset, name ≤60,
// sort 0..65535, tpl* ≤30), the `updated_at` timestamp (the GORM adapter sets
// it), and the real cache/index adapters.
package typebatch

import (
	"context"
	"errors"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
	CodeTypeEnDuplicate  = "type_en_duplicate"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("typebatch: validation_failed")
	ErrNotFound         = errors.New("typebatch: not_found")
	ErrEnDuplicate      = errors.New("typebatch: type_en_duplicate")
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
	case errors.Is(err, ErrEnDuplicate):
		return CodeTypeEnDuplicate
	default:
		return ""
	}
}

// phpTrimChars is PHP trim()'s default character list, used by the name
// empty-check and the en normalization (mirroring the same constant in the
// taxonomy and links slices).
const phpTrimChars = " \t\n\r\x00\x0B"

// unknownName is v11 Lang::get('type.unknown_name') for the default language
// (zh-Hans). The per-language unknown name is a config/i18n concern of the
// HTTP adapter; this slice pins the default-language value like the PHP
// default-language admin path does.
const unknownName = "未知"

// contentDomainByMid maps the module ids whose status change also invalidates a
// content cache domain, mirroring v11 invalidateStatusChange's [1,2,12] gate
// (vod/art/manga). Other mids (8=actor, 11=website) have no content-domain
// bump in the status path.
var contentDomainByMid = map[int8]string{
	1:  "vod",
	2:  "art",
	12: "manga",
}

// Type is the minimal view of a `type` row needed by the batch slices. It is
// deliberately smaller than the full table: batchUpdate touches name/en and the
// optional sort/tpl/tpl_list/tpl_detail, batchStatus touches status, and the
// invalidation needs mid/pid for the affected-set computation.
type Type struct {
	ID        int32
	Name      string
	En        string
	Sort      int32 // unsigned smallint 0..65535
	Mid       int8
	Pid       int32
	Status    int8
	Tpl       string
	TplList   string
	TplDetail string
}

// BatchUpdateItem is one entry of batchUpdate: the id to edit plus the
// submitted fields. A nil pointer means "not submitted" (merge with the
// existing row for sort/tpl/tpl_list/tpl_detail); Name and En are always
// resolved (name defaults to the unknown name, en is re-derived) mirroring v11
// batchUpdate, which unconditionally rewrites name/en.
type BatchUpdateItem struct {
	ID        int32
	Name      *string
	En        *string
	Sort      *int32
	Tpl       *string
	TplList   *string
	TplDetail *string
}

// BatchUpdate is one resolved, validated row update handed to the store. Name
// and En are the final values (always written); Sort/Tpl/TplList/TplDetail are
// non-nil only when submitted, so the store keeps the existing value otherwise.
type BatchUpdate struct {
	ID        int32
	Name      string
	En        string
	Sort      *int32
	Tpl       *string
	TplList   *string
	TplDetail *string
}

// Store is the persistence boundary for the batch-write slices. A GORM adapter
// implements it in production (against the `type` table, running BatchUpdate /
// BatchStatus inside a single transaction each); MemoryStore backs tests and
// local dev. It is a single write-capable interface because typebatch has no
// read-only counterpart to keep compiling: an adapter either supports the batch
// writes or is not wired at all.
type Store interface {
	// Find returns the type with the given id, or nil when it does not exist.
	Find(ctx context.Context, id int32) (*Type, error)
	// FindByEn returns the type whose en matches case-insensitively (matching
	// the `utf8mb4_0900_ai_ci` collation), or nil when none exists.
	FindByEn(ctx context.Context, en string) (*Type, error)
	// ChildrenOf returns every type whose pid is one of ids (used to compute
	// the affected set for status-change invalidation).
	ChildrenOf(ctx context.Context, ids []int32) ([]Type, error)
	// BatchUpdate applies every update atomically: either all rows are updated
	// or none are (the batch all-or-nothing contract). It returns ErrNotFound
	// when any id is missing.
	BatchUpdate(ctx context.Context, updates []BatchUpdate) error
	// BatchStatus sets status on every id atomically (all-or-nothing). It
	// returns ErrNotFound when any id is missing. status is already validated
	// to be 0 or 1 by the service.
	BatchStatus(ctx context.Context, ids []int32, status int8) error
}

// CacheInvalidator is the write-after cache-invalidation sink reserved for the
// integrator. v11 performs three distinct invalidation actions after a batch
// write:
//
//   - CacheKey::bumpDomain($domain) — bumps the `type` / `search` /
//     `legacy-search` / content (vod/art/manga) cache-version domains;
//   - PageCacheInvalidator::invalidateTypeTemplates($typeId, $mid) — drops the
//     page cache of one category and its detail/listing templates;
//   - PageCacheInvalidator::invalidateHome() — drops the home page cache.
//
// The real Valkey domain bumper and page-cache invalidator are wired by the
// integrator (待联调); a nil CacheInvalidator is a no-op, and a failed
// invalidation is ignored here because the write is already committed and must
// not be undone by a cache failure (the public read path degrades to a direct
// query when the cache is unavailable — observability is the integrator's
// concern).
type CacheInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateType(ctx context.Context, typeID int32, mid int8) error
	InvalidateHome(ctx context.Context) error
}

// PinyinFunc generates a URL alias from a name, mirroring v10 Pinyin::get (no
// separator, preserving case) with a rune-length cap. It is the pluggable
// boundary for the empty-en fallback: production wires the v10 pinyin table
// through taxonomy.Pinyin, while tests inject a synthetic table.
type PinyinFunc func(name string, maxLen int) string

// Service implements the D03 catalog type batch-write slice.
type Service struct {
	store       Store
	invalidator CacheInvalidator
	pinyin      PinyinFunc
}

// Option configures a Service.
type Option func(*Service)

// WithInvalidator injects the write-after cache-invalidation sink.
func WithInvalidator(c CacheInvalidator) Option {
	return func(s *Service) { s.invalidator = c }
}

// WithPinyin injects the pinyin fallback used to resolve an empty `en`.
func WithPinyin(p PinyinFunc) Option {
	return func(s *Service) { s.pinyin = p }
}

// New returns a Service backed by the given store, applying any options. A nil
// pinyin defaults to the ASCII-only fallback (taxonomy.Pinyin with an empty
// table), which keeps ASCII letters/digits and drops everything else.
func New(store Store, opts ...Option) *Service {
	s := &Service{
		store: store,
		pinyin: func(name string, maxLen int) string {
			return taxonomy.Pinyin(name, nil, maxLen)
		},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// BatchUpdate applies per-item field updates in one all-or-nothing batch,
// mirroring v11 TypeService::batchUpdate (TypeService.php:582). It returns the
// number of items processed (v11 `return count($items)` — duplicates are not
// collapsed for the count). Every item is validated (id positive, existence,
// name/en resolution, en uniqueness) before any write, and the store applies
// the resolved updates atomically, so one illegal item rolls back the whole
// batch with no partial success.
//
// en uniqueness mirrors v11's sequential in-transaction check: an en claimed by
// an earlier item in the same batch is treated as taken by a later item (the
// claimed set reproduces the "uncommitted write visible to the next check"
// behaviour of v11's single transaction).
func (s *Service) BatchUpdate(ctx context.Context, items []BatchUpdateItem) (int, error) {
	if len(items) == 0 {
		return 0, ErrValidationFailed
	}

	// Id positivity first (mirrors TypeBatchItemValidate's strict_pos_int): a
	// non-positive id is validation_failed, not not_found — the HTTP validate
	// layer rejects it with 422 before the service's existence check runs.
	for _, item := range items {
		if item.ID <= 0 {
			return 0, ErrValidationFailed
		}
	}

	// Existence (v11 `count($existing) !== count($ids)` → not_found): every
	// distinct id must exist. Duplicate ids collapse for the existence check
	// only; the batch still processes one update per item.
	distinct := dedupeIDs(itemIDs(items))
	for _, id := range distinct {
		if err := s.requireExists(ctx, id); err != nil {
			return 0, err
		}
	}

	updates := make([]BatchUpdate, 0, len(items))
	claimed := make(map[string]int32, len(items))
	for _, item := range items {
		name := ""
		if item.Name != nil {
			name = *item.Name
		}
		// v11 batchUpdate: a blank name is replaced by the unknown name
		// (only the empty-check trims; a non-blank name is kept verbatim).
		if strings.Trim(name, phpTrimChars) == "" {
			name = unknownName
		}

		en, err := s.resolveEn(item.En, name)
		if err != nil {
			return 0, err
		}
		if err := s.assertEnAvailable(ctx, en, item.ID, claimed); err != nil {
			return 0, err
		}
		claimed[strings.ToLower(en)] = item.ID

		updates = append(updates, BatchUpdate{
			ID:        item.ID,
			Name:      name,
			En:        en,
			Sort:      item.Sort,
			Tpl:       item.Tpl,
			TplList:   item.TplList,
			TplDetail: item.TplDetail,
		})
	}

	if err := s.store.BatchUpdate(ctx, updates); err != nil {
		return 0, err
	}

	s.afterBatchUpdate(ctx, distinct)
	return len(items), nil
}

// BatchStatus sets status on every id in one atomic update, mirroring v11
// TypeService::batchStatus (TypeService.php:702). status must be 0 or 1 (else
// validation_failed); ids are normalized (empty list or a non-positive id →
// validation_failed, duplicates collapsed); every id must exist (else
// not_found). It returns the deduplicated id count (v11 `return count($ids)`),
// so a replayed request reports the same stable updated number.
func (s *Service) BatchStatus(ctx context.Context, ids []int32, status int8) (int, error) {
	if status != 0 && status != 1 {
		return 0, ErrValidationFailed
	}
	ids, err := normalizeIDs(ids)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := s.requireExists(ctx, id); err != nil {
			return 0, err
		}
	}

	if err := s.store.BatchStatus(ctx, ids, status); err != nil {
		return 0, err
	}

	s.afterBatchStatus(ctx, ids)
	return len(ids), nil
}

// requireExists returns ErrNotFound when the id does not exist, mirroring v11's
// up-front `whereIn('id', $ids)->column('id')` existence guard.
func (s *Service) requireExists(ctx context.Context, id int32) error {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return err
	}
	if row == nil {
		return ErrNotFound
	}
	return nil
}

// resolveEn normalizes the en alias for a batch item, mirroring v11
// TypeService::resolveEn called without the generated flag (so hand-filled
// values are always lower-cased): trim, lower-case, then fall back to the
// pinyin generation from the (already-defaulted) name; an empty result is
// validation_failed.
func (s *Service) resolveEn(en *string, name string) (string, error) {
	resolved := ""
	if en != nil {
		resolved = strings.Trim(*en, phpTrimChars)
	}
	resolved = strings.ToLower(resolved)
	if resolved == "" {
		resolved = s.pinyin(name, taxonomy.EnMaxLength)
	}
	if resolved == "" {
		return "", ErrValidationFailed
	}
	return resolved, nil
}

// assertEnAvailable enforces the global en uniqueness for one batch item,
// excluding the item's own id and any en already claimed by an earlier item in
// the same batch (v11's sequential in-transaction uniqueness). The
// case-insensitive comparison is the store's responsibility (it matches the
// column collation); resolveEn has already lower-cased hand-filled values.
func (s *Service) assertEnAvailable(ctx context.Context, en string, selfID int32, claimed map[string]int32) error {
	existing, err := s.store.FindByEn(ctx, en)
	if err != nil {
		return err
	}
	if existing != nil && existing.ID != selfID {
		return ErrEnDuplicate
	}
	if owner, ok := claimed[strings.ToLower(en)]; ok && owner != selfID {
		return ErrEnDuplicate
	}
	return nil
}

// afterBatchUpdate fires the batch-update invalidation, mirroring v11
// batchUpdate's tail: bumpDomain('type') then invalidateTypeTemplates(id, mid)
// for every distinct id.
func (s *Service) afterBatchUpdate(ctx context.Context, ids []int32) {
	if s.invalidator == nil {
		return
	}
	_ = s.invalidator.BumpDomain(ctx, "type")
	for _, id := range ids {
		mid := int8(0)
		if row, err := s.store.Find(ctx, id); err == nil && row != nil {
			mid = row.Mid
		}
		_ = s.invalidator.InvalidateType(ctx, id, mid)
	}
}

// afterBatchStatus fires the status-change invalidation, mirroring v11
// invalidateStatusChange: bumpDomain('type') first, then the content-domain
// bumps for the affected mids (vod/art/manga only), then bumpDomain('search')
// and bumpDomain('legacy-search'), then invalidateTypeTemplates for every
// affected id (the ids plus their children), then invalidateHome().
func (s *Service) afterBatchStatus(ctx context.Context, ids []int32) {
	if s.invalidator == nil {
		return
	}
	_ = s.invalidator.BumpDomain(ctx, "type")

	// Affected set in deterministic order (ids first, then their children).
	seen := make(map[int32]struct{}, len(ids))
	var affectedIDs []int32
	var affectedMids []int8
	midSeen := make(map[int8]struct{})
	collect := func(id int32, mid int8) {
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		affectedIDs = append(affectedIDs, id)
		affectedMids = append(affectedMids, mid)
		if _, ok := midSeen[mid]; ok {
			return
		}
		midSeen[mid] = struct{}{}
		if domain, ok := contentDomainByMid[mid]; ok {
			_ = s.invalidator.BumpDomain(ctx, domain)
		}
	}

	for _, id := range ids {
		if row, err := s.store.Find(ctx, id); err == nil && row != nil {
			collect(id, row.Mid)
		}
	}
	if children, err := s.store.ChildrenOf(ctx, ids); err == nil {
		for _, c := range children {
			collect(c.ID, c.Mid)
		}
	}

	_ = s.invalidator.BumpDomain(ctx, "search")
	_ = s.invalidator.BumpDomain(ctx, "legacy-search")

	for i, id := range affectedIDs {
		_ = s.invalidator.InvalidateType(ctx, id, affectedMids[i])
	}
	_ = s.invalidator.InvalidateHome(ctx)
}

// normalizeIDs mirrors TypeService::normalizeIds for the batchStatus path: an
// empty list or any non-positive id is ErrValidationFailed, and the result is
// de-duplicated preserving order. (The v11 `> 65535` cap is a PHP-layer guard
// tied to its id column width and is not reproduced for Go's int32 ids.)
func normalizeIDs(ids []int32) ([]int32, error) {
	if len(ids) == 0 {
		return nil, ErrValidationFailed
	}
	seen := make(map[int32]struct{}, len(ids))
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, ErrValidationFailed
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// itemIDs extracts the id of every item, preserving order (duplicates kept —
// the existence check collapses them, the batch count does not).
func itemIDs(items []BatchUpdateItem) []int32 {
	ids := make([]int32, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

// dedupeIDs collapses duplicate ids, preserving first-seen order (mirroring v11
// `array_values(array_unique($ids))`).
func dedupeIDs(ids []int32) []int32 {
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
