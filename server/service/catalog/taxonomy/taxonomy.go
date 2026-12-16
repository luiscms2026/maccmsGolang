// Package taxonomy implements the D03 catalog type-create, type-move and
// type-delete slices: the `en` normalization rules (hand-filled values are
// trimmed and lower-cased; an empty value falls back to a pinyin-generated
// alias and fails with validation_failed when that is empty too), the global
// `en` uniqueness check (type_en_duplicate), the parent/child legality and
// cycle rules (type_parent_invalid), the update/move path that reuses them
// (not_found for a missing row), the delete path with its content guard
// (type_has_content) and orphan promotion, and the move-content path that
// transfers content between same-mid categories (bulk type_id/type_id_1
// rewrite, replay idempotent). It mirrors v11
// TypeService::create/update/delete/moveContent / resolveEn /
// assertEnAvailable / assertParentValid
// (app/common/service/TypeService.php:359,383,465,492,518,644,1070).
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `type` table without touching
// this package. Tests run against the in-memory store with synthetic values
// only; no database, network or real data is involved.
//
// v11 `type.en` has only the non-unique `idx_en` index
// (20260910000003_create_taxonomy_tables.php), so this slice performs the same
// application-level pre-check as TypeService::assertEnAvailable and maps a
// collision to type_en_duplicate. The GORM adapter owns the surrounding
// transaction/row locking; if a later migration adds a unique index, the
// adapter must map that constraint error to the same code.
package taxonomy

import (
	"context"
	"errors"
	"strings"
)

// EnMaxLength is the `type.en` column width (varchar(60), see
// 20260910000003_create_taxonomy_tables.php).
const EnMaxLength = 60

// phpTrimChars is PHP trim()'s default character list, used by
// TypeService::resolveEn and Pinyin::get.
const phpTrimChars = " \t\n\r\x00\x0B"

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422 responses.
const (
	CodeValidationFailed  = "validation_failed"
	CodeTypeEnDuplicate   = "type_en_duplicate"
	CodeTypeParentInvalid = "type_parent_invalid"
	CodeTypeHasContent    = "type_has_content"
	CodeNotFound          = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("taxonomy: validation_failed")
	ErrEnDuplicate      = errors.New("taxonomy: type_en_duplicate")
	ErrParentInvalid    = errors.New("taxonomy: type_parent_invalid")
	ErrTypeHasContent   = errors.New("taxonomy: type_has_content")
	ErrNotFound         = errors.New("taxonomy: not_found")

	// ErrDeleteUnsupported is returned by Service.Delete when the backing store
	// does not implement Deleter (the transaction/row-lock delete slice is not
	// yet wired for that adapter — 待联调). It is a Go-side capability gap, not
	// a v11 machine code.
	ErrDeleteUnsupported = errors.New("taxonomy: store does not support delete")

	// ErrMoveUnsupported is returned by Service.MoveContent when the backing
	// store does not implement Mover (the transaction/row-lock content-transfer
	// slice is not yet wired for that adapter — 待联调). It is a Go-side
	// capability gap, not a v11 machine code.
	ErrMoveUnsupported = errors.New("taxonomy: store does not support move content")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrEnDuplicate):
		return CodeTypeEnDuplicate
	case errors.Is(err, ErrParentInvalid):
		return CodeTypeParentInvalid
	case errors.Is(err, ErrTypeHasContent):
		return CodeTypeHasContent
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Type is the minimal view of a `type` row needed by the create/update slices:
// the identity (ID), the display name, the URL alias (En), the module (Mid) and
// the parent (Pid, 0 = top-level).
type Type struct {
	ID   int32
	Name string
	En   string
	Mid  int8
	Pid  int32
}

// TypeCreateInput is the input to Create. En may be empty; the service then
// falls back to a pinyin-generated alias. EnAsGenerated marks the alias as
// already machine-generated (collection sync), which skips the lower-casing
// step so v10 casing is preserved (issue #518). Charset/length validation of
// `en` (a-z0-9-, max 60) and the `mid` allow-list happen at the API/validate
// layer, mirroring v11 TypeValidate, not here.
type TypeCreateInput struct {
	Name          string
	En            string
	Mid           int8
	Pid           int32
	EnAsGenerated bool
}

// TypeUpdateInput is the input to Update. En may be empty (falls back to
// pinyin); there is no EnAsGenerated escape hatch because v11
// TypeService::update always resolves the submitted en as hand-filled
// (resolveEn is called without the generated flag), so it is lower-cased.
type TypeUpdateInput struct {
	Name string
	En   string
	Mid  int8
	Pid  int32
}

// Store is the persistence boundary for the type-create and type-move slices. A
// GORM adapter implements it in production; MemoryStore backs tests and local
// dev.
type Store interface {
	// FindByEn returns the type whose en matches case-insensitively (matching
	// the `utf8mb4_0900_ai_ci` collation), or nil when none exists.
	FindByEn(ctx context.Context, en string) (*Type, error)
	// Find returns the type with the given id, or nil when it does not exist.
	Find(ctx context.Context, id int32) (*Type, error)
	// HasChildren reports whether any type has pid == id.
	HasChildren(ctx context.Context, id int32) (bool, error)
	// Create inserts a new type row and returns the persisted row with its
	// assigned id.
	Create(ctx context.Context, t *Type) (*Type, error)
	// Update persists changes to the type row identified by t.ID and returns
	// the persisted row. It is only called for rows the service has already
	// loaded via Find; adapters should still report a missing row.
	Update(ctx context.Context, t *Type) (*Type, error)
	// SyncVodParent mirrors TypeService::update's `vod.type_id_1` sync: when a
	// mid=1 type's pid changes (old and new mid both 1), every vod row whose
	// type_id equals typeID must get type_id_1 = parentID. The adapter must run
	// Update and SyncVodParent in the same transaction (v11 does both inside
	// Db::transaction).
	SyncVodParent(ctx context.Context, typeID, parentID int32) error
}

// PinyinFunc generates a URL alias from a name, mirroring v10 Pinyin::get (no
// separator, preserving case) with a rune-length cap. It is the pluggable
// boundary for the empty-en fallback: production wires the v10 pinyin table
// through the Pinyin function in pinyin.go, while tests inject a synthetic
// table.
type PinyinFunc func(name string, maxLen int) string

// Service implements the D03 catalog type-create slice.
type Service struct {
	store  Store
	pinyin PinyinFunc
}

// New returns a Service backed by the given store. A nil pinyin defaults to the
// ASCII-only fallback (Pinyin with an empty table), which keeps ASCII letters
// and digits and drops everything else.
func New(store Store, pinyin PinyinFunc) *Service {
	if pinyin == nil {
		pinyin = func(name string, maxLen int) string { return Pinyin(name, nil, maxLen) }
	}
	return &Service{store: store, pinyin: pinyin}
}

// Create validates the parent relationship, resolves and normalizes the `en`
// alias and enforces its global uniqueness, then persists the row. On failure
// it returns ErrParentInvalid, ErrValidationFailed or ErrEnDuplicate and
// performs no write.
func (s *Service) Create(ctx context.Context, in TypeCreateInput) (*Type, error) {
	if err := s.ValidateParent(ctx, in.Pid, in.Mid, nil); err != nil {
		return nil, err
	}

	en, err := s.resolveEn(in.Name, in.En, in.EnAsGenerated)
	if err != nil {
		return nil, err
	}
	if err := s.assertEnAvailable(ctx, en, nil); err != nil {
		return nil, err
	}

	return s.store.Create(ctx, &Type{Name: in.Name, En: en, Mid: in.Mid, Pid: in.Pid})
}

// Update applies a change to the type identified by id, including moving it in
// the tree (a pid change). It reuses ValidateParent for the parent/cycle
// legality rules and resolveEn/assertEnAvailable for the alias, mirroring v11
// TypeService::update (app/common/service/TypeService.php:383).
//
// v11 P2.11: changing a type's own mid while it still has children is
// rejected, because its children's mid must stay consistent with the parent
// (they were created under assertParentValid rule 4) and this case is not
// reachable through ValidateParent when pid == 0 (that path short-circuits).
func (s *Service) Update(ctx context.Context, id int32, in TypeUpdateInput) (*Type, error) {
	cur, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, ErrNotFound
	}

	if cur.Mid != in.Mid {
		hasChildren, err := s.store.HasChildren(ctx, id)
		if err != nil {
			return nil, err
		}
		if hasChildren {
			return nil, ErrParentInvalid
		}
	}

	if err := s.ValidateParent(ctx, in.Pid, in.Mid, &id); err != nil {
		return nil, err
	}

	en, err := s.resolveEn(in.Name, in.En, false)
	if err != nil {
		return nil, err
	}
	if err := s.assertEnAvailable(ctx, en, &id); err != nil {
		return nil, err
	}

	updated, err := s.store.Update(ctx, &Type{ID: id, Name: in.Name, En: en, Mid: in.Mid, Pid: in.Pid})
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	// v11 TypeService::update: a vod category whose parent changed keeps its
	// vod rows' derived parent in sync (`type_id_1` = new pid). Both old and
	// new mid must be 1; other module tables have no derived parent update in
	// v11 update.
	if cur.Mid == 1 && in.Mid == 1 && cur.Pid != in.Pid {
		if err := s.store.SyncVodParent(ctx, id, in.Pid); err != nil {
			return nil, err
		}
	}
	return updated, nil
}

// Deleter is the store capability behind Service.Delete. It performs the whole
// v11 TypeService::delete slice atomically — the row-locked read, the per-mid
// content check (type_has_content), the orphan promotion (pid=0) with its
// derived-parent reset (type_id_1=0) and the row removal — mirroring
// TypeService.php:518's Db::transaction. It is a separate interface from Store
// so adapters that have not wired the transaction/row-lock delete (the
// catalogtree GormStore, 待联调) keep compiling; Service.Delete reports that
// gap explicitly.
type Deleter interface {
	// Delete removes the types identified by ids. ids must already be
	// normalized (non-empty, positive, de-duplicated) by Service.Delete. It
	// returns ErrNotFound when any id is missing, ErrTypeHasContent when any
	// type has a content row (type_id or type_id_1 equals it) in the table
	// mapped by its mid, and otherwise performs the deletion plus orphan
	// promotion atomically.
	Delete(ctx context.Context, ids []int32) error
}

// Delete removes the types identified by ids, mirroring v11 TypeService::delete
// (TypeService.php:518). ids are normalized first: an empty list or a
// non-positive id fails with ErrValidationFailed, and duplicates are collapsed.
// The store then performs the whole deletion atomically in one transaction (via
// Deleter): every id must exist (else ErrNotFound), any type whose mid maps to a
// content table and has content rows with type_id or type_id_1 equal to it fails
// with ErrTypeHasContent, the remaining children of the deleted set are promoted
// to top-level (pid=0) with their content rows' derived parent reset to 0, and
// the rows are removed.
//
// A store that does not implement Deleter returns ErrDeleteUnsupported.
func (s *Service) Delete(ctx context.Context, ids []int32) error {
	ids, err := normalizeIDs(ids)
	if err != nil {
		return err
	}
	d, ok := s.store.(Deleter)
	if !ok {
		return ErrDeleteUnsupported
	}
	return d.Delete(ctx, ids)
}

// Mover is the store capability behind Service.MoveContent. It performs the v11
// TypeService::moveContent transaction body atomically — the target re-read
// (mid=1 under LOCK IN SHARE MODE), the content row selection (`type_id IN ids
// OR type_id_1 IN ids`, row-locked `lock(true)`) and the bulk rewrite
// (`type_id = target, type_id_1 = target.pid`) — and returns the number of
// content rows rewritten. Replay is idempotent: a second identical call finds
// no rows still pointing at the sources and returns 0. It is a separate
// interface from Store so adapters that have not wired the transaction/row-lock
// move (the catalogtree GormStore, 待联调) keep compiling; Service.MoveContent
// reports that gap explicitly.
type Mover interface {
	// MoveContent rewrites every content row in table whose type_id or
	// type_id_1 equals any of ids to type_id = targetID and
	// type_id_1 = the target's current pid, and returns the number of rows
	// rewritten. targetID is guaranteed by Service.MoveContent to be a positive
	// id not present in ids, with the same mid as every id in ids. The adapter
	// must run this inside one transaction with row locks, re-read the target
	// under lock (v11 LOCK IN SHARE MODE for mid=1) and report ErrNotFound when
	// the target has vanished.
	MoveContent(ctx context.Context, table string, ids []int32, targetID int32) (int64, error)
}

// MoveContent transfers content between categories, mirroring v11
// TypeService::moveContent (app/common/service/TypeService.php:644): the source
// ids' content rows — whose type_id or type_id_1 matches any source id, in the
// table mapped by their mid — are rewritten in bulk to type_id = target and
// type_id_1 = target.pid, with no row-count limit, returning the number of rows
// moved. Replay is idempotent: after the first call no content row still points
// at the sources, so the second call returns 0.
//
// Validation mirrors v11's order: empty/non-positive ids or target in ids →
// ErrValidationFailed; a missing target or any missing source → ErrNotFound
// (checked before the mid comparison, matching v11's `count($sources) !=
// count($ids)` guard); any source whose mid differs from the target's →
// ErrValidationFailed; a mid with no content table (3=topic, 9=role) →
// ErrValidationFailed.
//
// A store that does not implement Mover returns ErrMoveUnsupported.
func (s *Service) MoveContent(ctx context.Context, ids []int32, target int32) (int64, error) {
	ids, err := normalizeIDs(ids)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if id == target {
			return 0, ErrValidationFailed
		}
	}

	targetRow, err := s.store.Find(ctx, target)
	if err != nil {
		return 0, err
	}

	// Read every source up-front (v11 `Type::whereIn('id', $ids)->column('mid')`).
	// Existence is gathered first so a missing source wins over a mid mismatch,
	// matching v11's `count($sources) !== count($ids)` → not_found guard.
	sourceMids := make([]int8, 0, len(ids))
	missing := false
	for _, id := range ids {
		src, err := s.store.Find(ctx, id)
		if err != nil {
			return 0, err
		}
		if src == nil {
			missing = true
			continue
		}
		sourceMids = append(sourceMids, src.Mid)
	}
	if targetRow == nil || missing {
		return 0, ErrNotFound
	}

	mid := targetRow.Mid
	for _, sm := range sourceMids {
		if sm != mid {
			return 0, ErrValidationFailed
		}
	}
	table := contentTableByMid[mid]
	if table == "" {
		return 0, ErrValidationFailed
	}

	m, ok := s.store.(Mover)
	if !ok {
		return 0, ErrMoveUnsupported
	}
	return m.MoveContent(ctx, table, ids, target)
}

// normalizeIDs mirrors TypeService::normalizeIds for the delete and
// move-content paths: an empty list or any non-positive id is
// ErrValidationFailed, and the result is de-duplicated preserving order. (The
// v11 `> 65535` cap is a PHP-layer guard tied to its id column width and is
// not reproduced for Go's int32 ids.)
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

// ValidateParent checks the parent/child legality rules shared by create and
// update (TypeService::assertParentValid):
//
//   - pid == 0 is a top-level type and is always valid;
//   - a self-reference (pid == selfID) is invalid;
//   - a parent that does not exist, is itself a child (pid != 0, forbidding
//     three-level nesting) or belongs to a different mid is invalid;
//   - for an update (selfID non-nil), moving a type that already has children
//     under a new parent is invalid.
//
// selfID is nil for create.
func (s *Service) ValidateParent(ctx context.Context, pid int32, mid int8, selfID *int32) error {
	if pid == 0 {
		return nil
	}

	if selfID != nil && pid == *selfID {
		return ErrParentInvalid
	}

	parent, err := s.store.Find(ctx, pid)
	if err != nil {
		return err
	}
	if parent == nil || parent.Pid != 0 || parent.Mid != mid {
		return ErrParentInvalid
	}

	if selfID != nil {
		hasChildren, err := s.store.HasChildren(ctx, *selfID)
		if err != nil {
			return err
		}
		if hasChildren {
			return ErrParentInvalid
		}
	}

	return nil
}

// resolveEn normalizes the en alias (TypeService::resolveEn). Hand-filled
// values are trimmed and lower-cased; an empty value falls back to the pinyin
// generation and is rejected with validation_failed when that is empty too.
func (s *Service) resolveEn(name, en string, enAsGenerated bool) (string, error) {
	en = strings.Trim(en, phpTrimChars)
	if !enAsGenerated {
		en = strings.ToLower(en)
	}
	if en == "" {
		en = s.pinyin(name, EnMaxLength)
	}
	if en == "" {
		return "", ErrValidationFailed
	}
	return en, nil
}

// assertEnAvailable enforces the global en uniqueness (TypeService.php:492),
// excluding selfID for updates. The case-insensitive comparison is the store's
// responsibility (it matches the column collation); resolveEn has already
// lower-cased hand-filled values, and generated values rely on the
// case-insensitive lookup.
func (s *Service) assertEnAvailable(ctx context.Context, en string, selfID *int32) error {
	existing, err := s.store.FindByEn(ctx, en)
	if err != nil {
		return err
	}
	if existing == nil {
		return nil
	}
	if selfID != nil && existing.ID == *selfID {
		return nil
	}
	return ErrEnDuplicate
}
