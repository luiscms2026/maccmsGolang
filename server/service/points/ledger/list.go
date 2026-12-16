package ledger

import (
	"context"
	"sort"
	"time"
)

// ListResult is the paginated read-only ledger listing returned by List,
// mirroring v11 PointsLedgerService::myLedger / queryLedger's
// {items, total, page, per_page} shape. The A1 `GET /api/user/points` response
// additionally assembles `balance` (from the existing Balance method) and a
// `pagination.total_pages` field at the API layer, which is out of scope for
// this slice.
type ListResult struct {
	Items   []Entry
	Total   int64
	Page    int
	PerPage int
}

// LedgerLister is the optional read-only Store extension that backs List. A
// Store that does not implement it makes List return ErrInternal (fail closed);
// the mandatory Store methods are unchanged, so existing adapters that only
// implement Store (e.g. the wave-6 milestone/task/mall fixtures) keep compiling
// and List is simply unavailable to them.
//
// ListEntries returns every persisted ledger row for uid, unordered. The
// service owns biz_type / date filtering, id-DESC ordering and pagination so
// the semantics stay identical across every Store implementation.
type LedgerLister interface {
	ListEntries(ctx context.Context, uid int64) ([]Entry, error)
}

// List returns the user's ledger entries filtered by bizType (empty = all) and
// by the inclusive [startDate 00:00:00, endDate 23:59:59] created_at window,
// ordered by id DESC and paginated with a 1-based page. It is strictly
// read-only: it never touches user.points / points_froze and never writes a
// row. It does not check caller identity — that stays in the API layer (the
// v11 UserAuth middleware and the A1 controllers), which is out of scope for
// this slice.
//
// Errors mirror v11: an unpaired / unparseable / inverted date range or a
// page/per_page below 1 returns ErrValidation (validation_failed); a store
// without a LedgerLister returns ErrInternal (internal_error).
func (s *Service) List(ctx context.Context, uid int64, bizType, startDate, endDate string, page, perPage int) (*ListResult, error) {
	if err := validateListQuery(bizType, startDate, endDate, page, perPage); err != nil {
		return nil, err
	}

	lister, ok := s.store.(LedgerLister)
	if !ok {
		return nil, ErrInternal
	}
	rows, err := lister.ListEntries(ctx, uid)
	if err != nil {
		return nil, err
	}

	lo, hi := "", ""
	if startDate != "" {
		lo = startDate + " 00:00:00"
		hi = endDate + " 23:59:59"
	}

	filtered := make([]Entry, 0, len(rows))
	for _, e := range rows {
		if bizType != "" && e.BizType != bizType {
			continue
		}
		// Entry.CreatedAt is normalized to the fixed-width 'Y-m-d H:i:s' literal
		// at every Store boundary, so the lexicographic comparison below is
		// exactly the v11 SQL `created_at >= start 00:00:00 AND
		// created_at <= end 23:59:59` semantics.
		if lo != "" && (e.CreatedAt < lo || e.CreatedAt > hi) {
			continue
		}
		filtered = append(filtered, e)
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID > filtered[j].ID })

	total := int64(len(filtered))
	return &ListResult{
		Items:   pageSlice(filtered, page, perPage),
		Total:   total,
		Page:    page,
		PerPage: perPage,
	}, nil
}

// validateListQuery enforces the shape the v11 A1 controllers plus
// assertDateRange would enforce at the service boundary: page/per_page start at
// 1, and start_date/end_date must appear together, parse as Y-m-d and not be
// inverted. The query_range_max_days span cap stays out of scope (it reads the
// points config scope, which this slice does not yet wire).
func validateListQuery(bizType, startDate, endDate string, page, perPage int) error {
	if page < 1 || perPage < 1 {
		return ErrValidation
	}
	hasStart, hasEnd := startDate != "", endDate != ""
	if hasStart != hasEnd {
		return ErrValidation
	}
	if !hasStart {
		return nil
	}
	st, errSt := time.Parse("2006-01-02", startDate)
	en, errEn := time.Parse("2006-01-02", endDate)
	if errSt != nil || errEn != nil || en.Before(st) {
		return ErrValidation
	}
	return nil
}

// pageSlice returns the 1-based page slice of rows (already ordered id DESC),
// or an empty slice when the page is past the end.
func pageSlice(rows []Entry, page, perPage int) []Entry {
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []Entry{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}
