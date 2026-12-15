// Package category implements the D13 live-category CRUD and channel-migration
// slice (v11 LiveCategoryService,
// app/common/service/LiveCategoryService.php:19-206).
//
// It owns exactly the rules named in the task — the top-level write whitelist
// (name/en/pic/sort/status), the guarded-string/number validation, the `en`
// slug fallback, and the delete rule that moves a category's channels to
// cate_id=0 (无分类) before physically deleting the row (issue #799) — and
// nothing else.
//
// The write path is split in two layers, mirroring v11's controller→service
// flow:
//
//   - Decode validates a raw JSON payload strictly: the only allowed keys are
//     name/en/pic/sort/status (unknown keys, incl. pid/mid, are rejected);
//     name/en/pic must be strings trimmed with PHP's default charlist, capped
//     at their column widths in runes and free of format/control characters;
//     pic, when non-empty, must carry an IMAGE_URL_SCHEMES scheme; sort/status
//     must pass ConcernsStrictIntegers::strictUint within their ranges. Every
//     rejection carries the single machine code validation_failed.
//   - Service applies the create/update defaults and the `en` slug fallback
//     (Pinyin::slug, injected as SlugFunc because the transliteration step is a
//     separate dependency wired by the integrator), then persists through the
//     Store.
//
// Persistence is expressed through the Store interface so a later GORM adapter
// can plug the live_category / live tables without touching this package. The
// delete migration — UPDATE live SET cate_id=0 WHERE cate_id=id, then DELETE
// the category, atomically — is a Store method so the adapter owns the
// transaction/row-lock; MemoryStore backs tests with synthetic values only.
//
// Out of scope for this slice (left to the integrator / sibling slices): the
// live channel write/list/detail slices, page-cache invalidation
// (bumpDomain('live_category'|'live')), DiskImageCleaner attachment cleanup,
// created_at/updated_at timestamps (owned by the adapter), and the HTTP/route
// 422/404 mapping.
package category

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// CodeValidationFailed is the generic 422 machine code for every write
// validation rejection in this slice (v11 ErrorCode::ValidationFailed). It is
// aliased from the shared vod/sources guard package to keep one definition.
const CodeValidationFailed = sources.CodeValidationFailed

// ValidationError is a structured write-validation failure carrying the single
// machine code CodeValidationFailed.
type ValidationError = sources.ValidationError

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	return sources.ValidationCode(err)
}

// CodeNotFound is the v11 machine code for the 404 raised when a category id
// does not exist (ErrorCode::NotFound → HTTP 404).
const CodeNotFound = "not_found"

// ErrNotFound mirrors v11 ErrorCode::NotFound (404) for Detail and Delete on a
// missing category id.
var ErrNotFound = errors.New("live_category: not_found")

// Code returns the v11 machine code for err: "validation_failed" for a
// ValidationError, "not_found" for ErrNotFound, and "" otherwise.
func Code(err error) string {
	if c := ValidationCode(err); c != "" {
		return c
	}
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// Column-width and range caps mirroring v11 LiveCategoryService constants.
const (
	// NameMaxLength is NAME_MAX_LENGTH (live_category.name varchar(100)).
	NameMaxLength = 100
	// EnMaxLength is EN_MAX_LENGTH (live_category.en varchar(100)).
	EnMaxLength = 100
	// PicMaxLength is PIC_MAX_LENGTH (live_category.pic varchar(1024)).
	PicMaxLength = 1024
	// SortMax is the smallint-unsigned column width of live_category.sort.
	SortMax = 65535
)

// ImageSchemes is the scheme whitelist for live_category.pic
// (v11 UrlSchemeGuard::IMAGE_URL_SCHEMES): generic http/https plus v10's
// `mac:` placeholder protocol (issue #701).
var ImageSchemes = []string{"http", "https", "mac"}

// Category is the minimal view of a live_category row needed by this slice:
// identity, display name, URL alias, picture, sort order and status.
type Category struct {
	ID     uint32
	Name   string
	En     string
	Pic    string
	Sort   uint32
	Status uint8
}

// Patch is the decoded, validated write payload. A nil field means "absent from
// the request"; the Service then keeps the existing value (update) or applies
// the v11 default (create). Every non-nil field is already guarded.
type Patch struct {
	Name   *string
	En     *string
	Pic    *string
	Sort   *uint32
	Status *uint8
}

// SlugFunc transliterates a name into its lowercase hyphenated alias, bounded
// to maxLen runes, mirroring v11 `Pinyin::slug($name, $maxLen)`. It returns ""
// when the name transliterates to nothing. A nil SlugFunc means the
// transliteration dependency is not wired yet and yields "" for every name
// (the integrator wires the real pinyin/transliteration step later).
type SlugFunc func(name string, maxLen int) string

// Store is the persistence boundary for the category CRUD + channel-migration
// slice. A GORM adapter implements it in production against the live_category /
// live tables; MemoryStore backs tests and local dev.
type Store interface {
	// Find returns the category with the given id, or (nil, nil) when it does
	// not exist.
	Find(ctx context.Context, id uint32) (*Category, error)
	// Create inserts a new category row (assigning its id) and returns the
	// persisted row.
	Create(ctx context.Context, c *Category) (*Category, error)
	// Update persists the category row identified by c.ID and returns the
	// persisted row. It is only called for rows the service has loaded via
	// Find; adapters should still report a missing row as (nil, nil).
	Update(ctx context.Context, c *Category) (*Category, error)
	// DeleteMigratesChannels removes the category row and, in the same
	// transaction, moves every live channel with cate_id == id to cate_id 0
	// (无分类), returning the number of moved channels — v11
	// LiveCategoryService::delete (issue #799). found=false means the category
	// did not exist; the adapter owns the row lock and transaction (v11
	// `lock(true)` + Db::transaction).
	DeleteMigratesChannels(ctx context.Context, id uint32) (moved int, found bool, err error)
	// List returns the page of categories ordered by sort ASC, id ASC, plus the
	// total row count (v11 LiveCategoryService::list). page is 1-based.
	List(ctx context.Context, page, perPage int) (items []Category, total int, err error)
}

// Service implements the D13 live-category CRUD + channel-migration slice.
type Service struct {
	store Store
	slug  SlugFunc
}

// New returns a Service backed by the given store. slug is the transliteration
// step for the `en` fallback and may be nil (see SlugFunc).
func New(store Store, slug SlugFunc) *Service {
	return &Service{store: store, slug: slug}
}

// Create validates and persists a new category from the decoded patch. It
// applies the v11 create defaults (sort=0, status=1), resolves the `en` alias
// (slug fallback when empty) and requires a non-blank name.
func (s *Service) Create(ctx context.Context, p Patch) (*Category, error) {
	return s.save(ctx, nil, p)
}

// Update validates and persists changes to the category identified by id,
// keeping existing values for fields absent from the patch.
func (s *Service) Update(ctx context.Context, id uint32, p Patch) (*Category, error) {
	existing, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotFound
	}
	return s.save(ctx, existing, p)
}

// save merges the patch over the existing row (nil for create), applies the
// defaults and the slug fallback, then persists. The guard rules for present
// fields have already run in Decode; this layer owns the v11 merge semantics:
//
//   - name: required non-blank (absent on create → validation_failed);
//   - en: absent keeps existing / empty falls back to slug(name);
//   - pic: absent keeps existing;
//   - sort: absent keeps existing (create default 0);
//   - status: absent keeps existing (create default 1).
func (s *Service) save(ctx context.Context, existing *Category, p Patch) (*Category, error) {
	name, err := mergeName(p.Name, existing)
	if err != nil {
		return nil, err
	}

	en, err := mergeEn(p.En, existing, name, s.slug)
	if err != nil {
		return nil, err
	}

	pic := mergePic(p.Pic, existing)
	sortVal := mergeSort(p.Sort, existing)
	statusVal := mergeStatus(p.Status, existing)

	row := &Category{Name: name, En: en, Pic: pic, Sort: sortVal, Status: statusVal}
	if existing == nil {
		return s.store.Create(ctx, row)
	}
	row.ID = existing.ID
	updated, err := s.store.Update(ctx, row)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	return updated, nil
}

// Detail returns the category with the given id, or ErrNotFound.
func (s *Service) Detail(ctx context.Context, id uint32) (*Category, error) {
	c, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrNotFound
	}
	return c, nil
}

// List returns a page of categories ordered by sort ASC, id ASC, plus the total
// count. page is 1-based; page/per_page bounds are validated at the HTTP layer
// (v11 LiveCategoryListValidate), not here.
func (s *Service) List(ctx context.Context, page, perPage int) ([]Category, int, error) {
	return s.store.List(ctx, page, perPage)
}

// Delete physically deletes the category and moves its channels to cate_id=0
// (无分类), returning the number of moved channels. A missing id is ErrNotFound
// (404), matching v11 LiveCategoryService::delete.
func (s *Service) Delete(ctx context.Context, id uint32) (int, error) {
	moved, found, err := s.store.DeleteMigratesChannels(ctx, id)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, ErrNotFound
	}
	return moved, nil
}

// mergeName resolves the final name: an absent field keeps the existing value;
// a blank final name (which on create means an absent/blank input) is rejected.
// The present-value guard (trim, length, format chars, non-blank) has already
// run in Decode, so a non-nil p.Name is guaranteed non-blank.
func mergeName(name *string, existing *Category) (string, error) {
	var v string
	if name != nil {
		v = *name
	} else if existing != nil {
		v = existing.Name
	}
	if v == "" {
		return "", &ValidationError{Code: CodeValidationFailed}
	}
	return v, nil
}

// mergeEn resolves the final en alias: absent keeps existing, then an empty
// value falls back to the slug transliteration of the resolved name (v11
// resolveEn).
func mergeEn(en *string, existing *Category, name string, slug SlugFunc) (string, error) {
	v := ""
	switch {
	case en != nil:
		v = *en
	case existing != nil:
		v = existing.En
	}
	if v == "" && slug != nil {
		v = slug(name, EnMaxLength)
	}
	return v, nil
}

// mergePic resolves the final pic: absent keeps existing, otherwise uses the
// guarded present value (scheme check already done in Decode).
func mergePic(pic *string, existing *Category) string {
	if pic != nil {
		return *pic
	}
	if existing != nil {
		return existing.Pic
	}
	return ""
}

// mergeSort resolves the final sort: absent keeps existing, create defaults 0.
func mergeSort(sort *uint32, existing *Category) uint32 {
	if sort != nil {
		return *sort
	}
	if existing != nil {
		return existing.Sort
	}
	return 0
}

// mergeStatus resolves the final status: absent keeps existing, create defaults
// 1 (启用), mirroring v11 persist.
func mergeStatus(status *uint8, existing *Category) uint8 {
	if status != nil {
		return *status
	}
	if existing != nil {
		return existing.Status
	}
	return 1
}
