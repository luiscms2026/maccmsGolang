// Package dedupe implements the D03 「同名去重物理删除」 slice for art (文章)
// and manga (漫画): POST /admin/arts/dedupe and POST /admin/mangas/dedupe
// (issue #254). v11 routes both through the same entry — ArtService::
// deleteDuplicates (app/common/service/ArtService.php:1005) and MangaService::
// deleteDuplicates (app/common/service/MangaService.php:1198) — which both
// delegate to DuplicateNameCleaner::run (app/common/service/content/
// DuplicateNameCleaner.php). The controller validates the retain value with
// ContentDedupeValidate (`in:min,max`, default "min") before calling the
// service (app/admin/controller/Art.php:183, Manga.php:183).
//
// deleteDuplicates groups the non-recycled rows (recycled_at IS NULL) by name
// and keeps exactly one row per group — the smallest id when retain=min, the
// largest when retain=max — physically deleting every other row together with
// its related rows, reusing the content RecycleBin physical-delete semantics
// (the same deleteRelatedRows cascade as v11 ArtService::deleteRelatedRows /
// MangaService::deleteRelatedRows: *_i18n, content_tag, content_class,
// content_relation in both directions, plus manga_chapter for manga). Recycled
// rows never participate: they are neither kept nor deleted, and they do not
// turn an otherwise-single active row into a "duplicate". A name carried by
// zero or one active row is not a duplicate group, so nothing is deleted and
// nothing else is touched.
//
// The package owns the retain validation, the name grouping and the keep/delete
// decision. Persistence sits behind the Store interface: the production GORM
// adapter reuses the service/catalog/entity models and the content RecycleBin
// related-row cascade, while MemoryStore backs self-tests with synthetic rows
// only and no database or network. The name equality here is exact byte
// equality, matching what a single in-memory map can do; the v11 reference
// compares under the MySQL `name` column collation, which is the production
// GORM adapter's concern.
//
// Out of scope for this slice and left to the integrator (matching the other
// catalog slices): the HTTP routing / bearerAuth art.delete|manga.delete /
// shared response envelope, the production GORM adapter (entity models, the
// recycle→delete choreography and 1000-row chunking under deadlock retry, name
// collation equality), and the post-commit cache/Meili/page-cache side effects
// v11 fires after a physical delete (04/05/16 domains).
package dedupe

import (
	"context"
	"errors"
	"sort"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
)

// CodeValidationFailed is the single machine code for the retain rejection,
// matching v11 ErrorCode::ValidationFailed → HTTP 422.
const CodeValidationFailed = "validation_failed"

// Retain constants mirror v11 DuplicateNameCleaner::RETAIN_MIN / RETAIN_MAX.
const (
	RetainMin = "min"
	RetainMax = "max"
)

// ErrInvalidRetain reports a retain value outside the {min, max} set. It maps
// to CodeValidationFailed (422) and is returned before any store access, so a
// rejected request has no side effects.
var ErrInvalidRetain = errors.New("dedupe: retain must be min or max")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrInvalidRetain) {
		return CodeValidationFailed
	}
	return ""
}

// Entity identifies one catalog content module for the dedupe slice. Name is
// the primary table name; Mid is the content module id used to cascade
// content_tag / content_class / content_relation rows (v11 ArtService::MID=2,
// MangaService::MID=12). Only the two exported values are valid; the Mid
// constants are reused from the content package so the cascade stays aligned
// with the shared RecycleBinService module ids.
type Entity struct {
	Name string
	Mid  int8
}

// Art and Manga are the two catalog modules this slice serves. They reuse the
// content package's module ids so the related-row cascade (content_tag /
// content_class / content_relation with the right mid) cannot drift from the
// shared recycle-bin module table.
var (
	Art   = Entity{Name: "art", Mid: content.MidArt}
	Manga = Entity{Name: "manga", Mid: content.MidManga}
)

// Row is the minimal content-row state the dedupe decision needs: the primary
// id and the name used for grouping. It is the non-recycled projection of the
// art / manga main table (art.id / manga.id are integer, so int32 matches the
// catalog entity models).
type Row struct {
	ID   int32
	Name string
}

// Store is the persistence boundary for the dedupe slice. A GORM adapter
// implements it in production against the art / manga tables and their related
// rows, reusing the content RecycleBin physical-delete cascade; MemoryStore
// backs tests and local dev.
type Store interface {
	// ActiveRows returns the non-recycled rows of entity e (recycled_at IS
	// NULL). Recycled rows never participate in grouping and must be excluded
	// here.
	ActiveRows(ctx context.Context, e Entity) ([]Row, error)

	// PurgeCascade physically deletes the given ids of entity e and cascades
	// their related rows, returning the number of main-table rows actually
	// deleted. Unknown ids match no row and are ignored. The related rows must
	// be removed in the content RecycleBin delete scope — the entity's *_i18n
	// rows, content_tag and content_class rows for e.Mid, content_relation rows
	// where the row is the source or destination (e.Mid), and manga_chapter
	// rows for manga — before the main row, exactly as v11 deleteRelatedRows
	// does.
	PurgeCascade(ctx context.Context, e Entity, ids []int32) (int, error)
}

// Service is the D03 dedupe entry. It is a pure orchestrator over a Store and
// never touches storage directly.
type Service struct {
	store Store
}

// New builds a Service on the given store. A nil store fails every call (a
// misconfigured Service never silently reports success).
func New(store Store) *Service {
	if store == nil {
		store = nilStore{}
	}
	return &Service{store: store}
}

// DeleteDuplicates physically deletes the duplicate active rows of entity e by
// name, keeping the smallest (retain=min) or largest (retain=max) id per group.
// It returns the number of main-table rows physically deleted. An invalid
// retain yields ErrInvalidRetain (422) before any read; a store with no
// duplicate names returns 0 with no side effects. Store errors (including a
// failed cascade) propagate verbatim and are never swallowed or remapped.
func (s *Service) DeleteDuplicates(ctx context.Context, e Entity, retain string) (int, error) {
	if retain != RetainMin && retain != RetainMax {
		return 0, ErrInvalidRetain
	}

	rows, err := s.store.ActiveRows(ctx, e)
	if err != nil {
		return 0, err
	}

	ids := duplicatesToDelete(rows, retain)
	if len(ids) == 0 {
		return 0, nil
	}
	return s.store.PurgeCascade(ctx, e, ids)
}

// duplicatesToDelete returns, id-ascending, the rows that must be deleted: for
// every name carried by two or more active rows, all members except the
// retained one (min id for RetainMin, max id for RetainMax). Rows whose name
// has a single active member are never deleted. The result is deterministic
// and independent of the input order.
func duplicatesToDelete(rows []Row, retain string) []int32 {
	type group struct{ members []int32 }
	groups := make(map[string]*group)
	order := make([]string, 0)
	for _, r := range rows {
		g, ok := groups[r.Name]
		if !ok {
			g = &group{}
			groups[r.Name] = g
			order = append(order, r.Name)
		}
		g.members = append(g.members, r.ID)
	}

	var ids []int32
	for _, name := range order {
		members := groups[name].members
		if len(members) < 2 {
			continue
		}
		sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
		keep := members[0]
		if retain == RetainMax {
			keep = members[len(members)-1]
		}
		for _, id := range members {
			if id != keep {
				ids = append(ids, id)
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// errNotConfigured is returned by a nil store fallback so a misconfigured
// Service never silently succeeds.
var errNotConfigured = errors.New("dedupe: store not configured")

// nilStore is the nil-store fallback: every call fails.
type nilStore struct{}

func (nilStore) ActiveRows(context.Context, Entity) ([]Row, error) { return nil, errNotConfigured }
func (nilStore) PurgeCascade(context.Context, Entity, []int32) (int, error) {
	return 0, errNotConfigured
}
