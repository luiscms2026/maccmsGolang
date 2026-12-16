package share

import (
	"context"
	"time"
)

// Service implements the D11 share slice: the per-day dedup and counter
// accumulation of POST /api/share, and the admin share-logs list/delete.
type Service struct {
	repo    Repository
	counter Counter
	now     func() time.Time
}

// New returns a Service backed by repo. A nil counter falls back to a no-op so
// the dedup logic can be exercised without the async counter sink. now defaults
// to time.Now and is overridable for tests.
//
// now carries the server timezone for the share_date day boundary (v11
// date('Y-m-d', ...) runs in the PHP process default timezone); the integrator
// injects a now func in the configured location.
func New(repo Repository, counter Counter) *Service {
	if counter == nil {
		counter = noopCounter{}
	}
	return &Service{repo: repo, counter: counter, now: time.Now}
}

// Store implements POST /api/share. It mirrors v11 ShareService::store:
// anonymous shares are rejected (unauthenticated), an unknown mid is
// validation_failed, and the (user_id, mid, rid, share_date) row is upserted
// atomically — a duplicate is a no-op (no counter delta), a brand-new row
// accumulates vod.share_count only when mid=1. A counter failure is returned to
// the caller (the share_log row is already committed; the caller decides the
// degradation policy, matching the surfacing contract of the Go vod/live counter
// slices).
func (s *Service) Store(ctx context.Context, viewer *Viewer, ip string, req Request) error {
	if viewer == nil {
		return ErrUnauthenticated
	}
	if !IsKnownMid(req.MID) {
		return ErrValidationFailed
	}

	now := s.now()
	row := &Row{
		UserID:    viewer.ID,
		MID:       req.MID,
		RID:       req.RID,
		Platform:  req.Platform,
		IP:        ip,
		ShareDate: now.Format(ShareDateFormat),
		CreatedAt: now.Format(CreatedAtFormat),
	}
	created, err := s.repo.UpsertShare(ctx, row)
	if err != nil {
		return err
	}
	if created && req.MID == MIDVOD {
		if err := s.counter.IncrShare(ctx, req.RID); err != nil {
			return err
		}
	}
	return nil
}

// AdminList implements GET /admin/share-logs. It mirrors v11
// ShareService::adminList: page/perPage default to 1/20, the int filters
// (mid/rid/user_id) and the string filter (platform) apply only when present,
// and the page is ordered created_at desc then id desc. The user_name/
// user_portrait decoration (v11 AdminUserDisplay::attach) is left to the
// integrator (08-member user table).
func (s *Service) AdminList(ctx context.Context, q ListQuery) (*AdminListPage, error) {
	q.Page = normalizePage(q.Page)
	q.PerPage = normalizePerPage(q.PerPage)

	rows, total, err := s.repo.List(ctx, q)
	if err != nil {
		return nil, err
	}
	items := make([]AdminItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, AdminItem{
			ID:        r.ID,
			UserID:    r.UserID,
			MID:       r.MID,
			RID:       r.RID,
			Platform:  r.Platform,
			IP:        r.IP,
			ShareDate: r.ShareDate,
			CreatedAt: r.CreatedAt,
		})
	}
	return &AdminListPage{Items: items, Total: total, Page: q.Page, PerPage: q.PerPage}, nil
}

// AdminDelete implements DELETE /admin/share-logs. It mirrors v11
// ShareService::adminDelete: without all it deletes by the given (deduplicated)
// ids (an empty set is a no-op); with all it deletes by the filters with an
// id>0 guard so empty filters clear the whole table. Deleting logs never writes
// back share_count nor removes dynamics (v11 result preserved).
func (s *Service) AdminDelete(ctx context.Context, ids []int64, all bool, filters DeleteFilters) (int, error) {
	if !all {
		if len(ids) == 0 {
			return 0, nil
		}
		return s.repo.DeleteByIDs(ctx, dedupIDs(ids))
	}
	return s.repo.DeleteByFilters(ctx, filters)
}

// normalizePage clamps a 1-based page to at least 1.
func normalizePage(p int) int {
	if p < 1 {
		return 1
	}
	return p
}

// normalizePerPage clamps a per-page to at least 1, defaulting to v11's 20.
func normalizePerPage(p int) int {
	if p < 1 {
		return 20
	}
	return p
}

// dedupIDs returns ids with duplicates removed, preserving first-seen order,
// mirroring v11 adminDelete's array_values(array_unique($ids)).
func dedupIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// noopCounter is the nil-counter fallback: never records a delta.
type noopCounter struct{}

func (noopCounter) IncrShare(context.Context, int32) error { return nil }
