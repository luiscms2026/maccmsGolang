// Package classes implements the D03 catalog extended-class dictionary slice:
// per-module (mid) name de-duplication on create and update
// (class_name_duplicate), reference protection on delete (class_in_use) and on
// a mid change (class_mid_locked). It mirrors v11 KlassService::create/
// update/delete (app/common/service/KlassService.php:50,128,176) and the
// unique key `uk (mid, name)` on the `class` table.
//
// The slice is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `class` / `content_class`
// tables without touching this package. Name normalization is delegated to the
// tags package (tags.NormalizeName), mirroring v11 KlassService's explicit
// reuse of TagService::normalizeName() instead of duplicating the
// whitespace-collapse rules.
//
// Out of scope for this slice (kept for later slices / cross-domain wiring):
// resolveIds/attachIds (the content_class write-back owned by content slices),
// recount (use_count is stored but never maintained here, matching v11 until
// the recount command runs), and the MySQL utf8mb4_0900_ai_ci name collation
// (the in-memory store compares names exactly; the DB adapter owns collation
// equivalence).
package classes

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
)

// nameMaxLength mirrors KlassService::assertNameValid (`mb_strlen($name) > 60`).
const nameMaxLength = 60

// Mid identifies a content module that may own a class dictionary entry.
// Unlike content_relation's target modules, the class dictionary also admits
// mid=0 (the `type` taxonomy).
type Mid int8

// AllowedMids mirrors KlassService::ALLOWED_MID, the modules that may own a
// class entry.
var AllowedMids = []Mid{0, 1, 2, 3, 8, 9, 11, 12}

// IsAllowedMid reports whether mid is a module that may own a class entry.
func IsAllowedMid(mid Mid) bool {
	for _, m := range AllowedMids {
		if m == mid {
			return true
		}
	}
	return false
}

// Service-level sentinel errors, mapped from v11 ErrorCode machine names.
// Detail is wrapped via fmt.Errorf with %w where needed so callers can use
// errors.Is.
var (
	// ErrValidationFailed corresponds to v11 `validation_failed` (empty name,
	// over-long name, or a mid outside the allowed set).
	ErrValidationFailed = errors.New("classes: validation_failed")
	// ErrClassNameDuplicate corresponds to v11 `class_name_duplicate` (a
	// (mid, name) pair already exists).
	ErrClassNameDuplicate = errors.New("classes: class_name_duplicate")
	// ErrClassInUse corresponds to v11 `class_in_use` (deleting a class still
	// referenced by content_class).
	ErrClassInUse = errors.New("classes: class_in_use")
	// ErrClassMidLocked corresponds to v11 `class_mid_locked` (changing a
	// referenced class's mid).
	ErrClassMidLocked = errors.New("classes: class_mid_locked")
	// ErrNotFound corresponds to v11 `not_found` (unknown id in update/delete).
	ErrNotFound = errors.New("classes: not_found")
)

// ErrNameConflict is surfaced by Store.Insert/Update when the (mid, name)
// unique key is taken. It is the in-memory analogue of MySQL's uk_mid_name
// duplicate-key error and is mapped to ErrClassNameDuplicate by the service
// (including the concurrent-writer race window).
var ErrNameConflict = errors.New("classes: store uk_mid_name conflict")

// Class is the minimal view of a `class` row needed by the dedupe/in-use
// rules and the admin list view (id, name, mid, use_count, matching v11
// KlassService::format).
type Class struct {
	ID       int32
	Name     string
	Mid      Mid
	UseCount int32
}

// Page is the List result. Total counts every row matching the mid filter (not
// just the current page), mirroring v11 KlassService::list's {items, total}
// shape.
type Page struct {
	Items []Class
	Total int
}

// ListQuery is the List filter/pagination input. Mid is nil for "no filter"
// (all modules); a non-nil Mid narrows the result to that module's dictionary
// only. Page is 1-indexed and PerPage is the page size; the HTTP adapter
// enforces page>=1 and the per_page bound, mirroring v11 Pagination, so the
// service treats an out-of-range page as an empty page rather than an error.
type ListQuery struct {
	Mid     *Mid
	Page    int
	PerPage int
}

// Store is the persistence boundary for the class dictionary. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev. The
// adapter owns the transaction and row lock (v11 wraps update/delete in
// Db::transaction with lock(true)); the service performs the same pre-check and
// maps the store's constraint conflicts, exactly as tags does for uk_slug.
type Store interface {
	// FindByName returns the class with the given (mid, name), or found=false.
	FindByName(ctx context.Context, mid Mid, name string) (*Class, bool, error)
	// FindByID returns the class with the given id, or found=false.
	FindByID(ctx context.Context, id int32) (*Class, bool, error)
	// List returns all classes ordered by id ascending, optionally narrowed to
	// a single mid when mid is non-nil (mirroring v11 `order('id','asc')` with
	// the optional `where('mid', $mid)`). Pagination is a service concern.
	List(ctx context.Context, mid *Mid) ([]Class, error)
	// Insert creates a class row, returning ErrNameConflict when the (mid,
	// name) unique key is taken.
	Insert(ctx context.Context, name string, mid Mid) (*Class, error)
	// Update rewrites name/mid of the class id, returning ErrNameConflict when
	// another row holds the new (mid, name) pair and ErrNotFound when id is
	// unknown.
	Update(ctx context.Context, id int32, name string, mid Mid) (*Class, error)
	// Referenced reports whether any content_class row references one of ids.
	Referenced(ctx context.Context, ids []int32) (bool, error)
	// Delete removes the classes with the given ids.
	Delete(ctx context.Context, ids []int32) error
}

// Service implements the D03 extended-class dictionary slice.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// List returns the classes ordered by id ascending, optionally narrowed to a
// single mid, paginated. Total counts every row matching the mid filter (not
// just the current page), mirroring v11 KlassService::list. The mid value is
// not re-validated here: v11 validates `mid` in the HTTP layer
// (KlassListValidate, strict uint plus the allowed set) and the service just
// applies the filter, so an out-of-set mid simply matches no rows.
func (s *Service) List(ctx context.Context, q ListQuery) (Page, error) {
	rows, err := s.store.List(ctx, q.Mid)
	if err != nil {
		return Page{}, err
	}
	items := paginate(rows, q.Page, q.PerPage)
	return Page{Items: items, Total: len(rows)}, nil
}

// Create normalizes and validates the name and mid, rejects a duplicate
// (mid, name) pair, then inserts the row. A name taken by a concurrent writer
// (uk_mid_name conflict after the pre-check passed) is mapped to
// ErrClassNameDuplicate, not a 500.
func (s *Service) Create(ctx context.Context, name string, mid Mid) (*Class, error) {
	name = tags.NormalizeName(name)
	if !IsAllowedMid(mid) {
		return nil, ErrValidationFailed
	}
	if err := validateName(name); err != nil {
		return nil, err
	}
	if err := s.assertNameAvailable(ctx, mid, name, nil); err != nil {
		return nil, err
	}

	c, err := s.store.Insert(ctx, name, mid)
	if errors.Is(err, ErrNameConflict) {
		return nil, ErrClassNameDuplicate
	}
	return c, err
}

// Update normalizes and validates name/mid, then rewrites the row. Changing a
// referenced class's mid is rejected with ErrClassMidLocked (name-only renames
// stay allowed); a name that collides with another row in the target mid is
// rejected with ErrClassNameDuplicate.
func (s *Service) Update(ctx context.Context, id int32, name string, mid Mid) (*Class, error) {
	name = tags.NormalizeName(name)
	if !IsAllowedMid(mid) {
		return nil, ErrValidationFailed
	}
	if err := validateName(name); err != nil {
		return nil, err
	}

	current, found, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	if mid != current.Mid {
		inUse, err := s.store.Referenced(ctx, []int32{id})
		if err != nil {
			return nil, err
		}
		if inUse {
			return nil, ErrClassMidLocked
		}
	}
	if err := s.assertNameAvailable(ctx, mid, name, &id); err != nil {
		return nil, err
	}

	c, err := s.store.Update(ctx, id, name, mid)
	if errors.Is(err, ErrNameConflict) {
		return nil, ErrClassNameDuplicate
	}
	return c, err
}

// Delete removes unreferenced classes. If any id is unknown the whole batch is
// rejected with ErrNotFound; if any id is still referenced by content_class the
// whole batch is rejected with ErrClassInUse (same all-or-nothing language as
// the v11 tag/type in-use checks). Duplicate ids are collapsed first.
func (s *Service) Delete(ctx context.Context, ids []int32) error {
	ids = dedupe(ids)
	for _, id := range ids {
		if _, found, err := s.store.FindByID(ctx, id); err != nil {
			return err
		} else if !found {
			return ErrNotFound
		}
	}
	inUse, err := s.store.Referenced(ctx, ids)
	if err != nil {
		return err
	}
	if inUse {
		return ErrClassInUse
	}
	return s.store.Delete(ctx, ids)
}

// assertNameAvailable enforces the (mid, name) uniqueness, excluding selfID
// for updates (mirroring v11 KlassService::assertNameAvailable).
func (s *Service) assertNameAvailable(ctx context.Context, mid Mid, name string, selfID *int32) error {
	existing, found, err := s.store.FindByName(ctx, mid, name)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if selfID != nil && existing.ID == *selfID {
		return nil
	}
	return ErrClassNameDuplicate
}

// validateName enforces the normalized-name bounds: non-empty and at most
// nameMaxLength runes (KlassService::assertNameValid uses mb_strlen).
func validateName(name string) error {
	if name == "" || utf8.RuneCountInString(name) > nameMaxLength {
		return ErrValidationFailed
	}
	return nil
}

// paginate slices rows for a 1-indexed page of perPage items. A page past the
// end returns an empty (non-nil) slice; page or perPage below 1 also return an
// empty slice (the HTTP adapter enforces page>=1 and the per_page bound,
// mirroring v11 Pagination).
func paginate(rows []Class, page, perPage int) []Class {
	if page < 1 || perPage < 1 {
		return []Class{}
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []Class{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}

// dedupe collapses duplicate ids, preserving first-seen order (mirroring v11
// `array_values(array_unique($ids))`).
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
