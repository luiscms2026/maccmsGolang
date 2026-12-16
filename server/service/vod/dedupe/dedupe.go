// Package dedupe implements the D02 「同名去重物理删除」 slice for
// POST /admin/vods/dedupe (v11 Vod.php:223 → VodService::deleteDuplicates,
// app/common/service/VodService.php:1675 → DuplicateNameCleaner,
// app/common/service/content/DuplicateNameCleaner.php).
//
// deleteDuplicates groups the non-recycled vod rows by name and keeps exactly
// one row per group — the smallest id when retain=min, the largest when
// retain=max — physically deleting every other row together with its
// split-table children. Recycled rows never participate: they are neither kept
// nor deleted, and they do not turn an otherwise-single active row into a
// "duplicate". A name carried by zero or one active row is not a duplicate
// group, so nothing is deleted and nothing else is touched.
//
// The package owns the retain validation, the name grouping and the keep/delete
// decision. Persistence sits behind the Store interface: the production GORM
// adapter reuses the service/vod/entity models and the deletecascade split-table
// order (vod_play_url → vod_play_source → vod_down_url → vod_down_source →
// vod_person → vod_plot → vod_i18n → vod), while MemoryStore backs self-tests
// with synthetic rows only and no database or network.
//
// v11 DuplicateNameCleaner recycles the doomed ids and then calls the normal
// VodService::delete cascade (so a chunked recycle→delete per 1000 rows); the net
// observable effect is "doomed rows physically deleted with their split tables
// cleared, the retained row untouched", which is exactly what Store.DeleteCascade
// must produce. The recycle-then-delete choreography and the 1000-row chunking
// under deadlock retry are the production adapter's concern (as are the post-
// commit cache/Meili/page-cache side effects of the 04/05/16 domains and the D03
// content_tag/content_class rows, which are outside this slice).
//
// The name equality here is exact byte equality, matching what a single in-memory
// double can do; the v11 reference compares under the MySQL `name` column
// collation, which is the production GORM adapter's concern (the same nuance the
// deletecascade slice already notes for the D03 association tables).
package dedupe

import (
	"context"
	"errors"
	"sort"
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

// Service is the D02 dedupe entry. It is a pure orchestrator over a Store and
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

// DeleteDuplicates physically deletes the duplicate active rows by name,
// keeping the smallest (retain=min) or largest (retain=max) id per group. It
// returns the number of main-table rows physically deleted. An invalid retain
// yields ErrInvalidRetain (422) before any read; a store with no duplicate
// names returns 0 with no side effects. Store errors (including a failed
// cascade) propagate verbatim and are never swallowed or remapped.
func (s *Service) DeleteDuplicates(ctx context.Context, retain string) (int, error) {
	if retain != RetainMin && retain != RetainMax {
		return 0, ErrInvalidRetain
	}

	rows, err := s.store.ActiveRows(ctx)
	if err != nil {
		return 0, err
	}

	ids := duplicatesToDelete(rows, retain)
	if len(ids) == 0 {
		return 0, nil
	}
	return s.store.DeleteCascade(ctx, ids)
}

// duplicatesToDelete returns, id-ascending, the rows that must be deleted: for
// every name carried by two or more active rows, all members except the
// retained one (min id for RetainMin, max id for RetainMax). Rows whose name
// has a single active member are never deleted. The result is deterministic
// and independent of the input order.
func duplicatesToDelete(rows []ActiveRow, retain string) []uint32 {
	type group struct{ members []uint32 }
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

	var ids []uint32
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

func (nilStore) ActiveRows(context.Context) ([]ActiveRow, error) { return nil, errNotConfigured }
func (nilStore) DeleteCascade(context.Context, []uint32) (int, error) {
	return 0, errNotConfigured
}
