package rebuild

import "context"

// Provider is the persistence boundary for the rebuild slice. The integrator
// implements it against the seven content tables (vod/art/manga/topic/actor/
// role/website); tests use an in-memory implementation.
//
// Both methods may return invisible rows (status != 1 or recycled_at set):
// the service owns the `status=1 AND recycled_at IS NULL` predicate so it stays
// testable without storage — the SQL adapter should also push the predicate
// down for efficiency (v11's buildUnion / fetchRowsForPage both embed it in the
// WHERE clause), giving the documented defensive double check.
type Provider interface {
	// Search returns the UNION hit rows for one module: content whose match
	// columns (columns) contain any of the LIKE patterns as a substring. Rows
	// may be in any order; the service filters visibility and sorts. Unknown
	// mids simply return no rows.
	Search(ctx context.Context, mid int8, columns []string, patterns []string) ([]Hit, error)
	// Rows returns the display rows for the given content ids in one module.
	// Rows for ids that do not exist (or that the adapter did not return) are
	// simply absent; the service re-establishes the caller's order and skips
	// the gaps (v11 fetchRowsForPage's `id IN (...)` + keyed re-emit).
	Rows(ctx context.Context, mid int8, ids []int32) ([]Row, error)
}

// Service implements the D04 rebuild slice: the seven-table UNION ALL LIKE
// live query (QueryOrderedIDs) and the second-chance visibility check
// (FetchRowsForPage).
type Service struct {
	provider Provider
}

// New returns a Service backed by provider.
func New(provider Provider) *Service {
	return &Service{provider: provider}
}

// QueryOrderedIDs rebuilds the ordered `{mid,id}` candidate list for a keyword
// by live-querying the given modules (the v11 `module=all` seven-table UNION
// ALL LIKE fallback). modules must already be resolved/validated upstream (the
// query package owns that rule); unknown module names are skipped. It matches
// each module's default match columns against the escaped `%wd%` LIKE pattern,
// drops invisible rows (status != 1 or recycled), merges the survivors by
// `updated_at DESC, mid ASC, id DESC`, and truncates to limit (values <= 0 use
// MaxCachedIDs).
func (s *Service) QueryOrderedIDs(ctx context.Context, modules []string, wd string, limit int) ([]OrderedID, error) {
	patterns := []string{LikePattern(wd)}

	var hits []Hit
	for _, module := range modules {
		mid, ok := MidForModule(module)
		if !ok {
			continue
		}
		got, err := s.provider.Search(ctx, mid, MatchColumns(module), patterns)
		if err != nil {
			return nil, err
		}
		for _, h := range got {
			if HitVisible(h) {
				hits = append(hits, h)
			}
		}
	}

	SortHits(hits)
	if limit <= 0 {
		limit = MaxCachedIDs
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}

	out := make([]OrderedID, len(hits))
	for i, h := range hits {
		out[i] = OrderedID{Mid: h.Mid, ID: h.ID}
	}
	return out, nil
}

// FetchRowsForPage fetches the display rows for an ordered `{mid,id}` page list
// and applies the second-chance visibility check: a row whose content was
// delisted (status != 1) or recycled (recycled_at set) after the id list was
// built — e.g. a stale Meili / `vod_search` result — is silently dropped, so it
// is never returned. Missing rows are skipped without error or back-fill,
// preserving the caller's order (v11 fetchRowsForPage).
func (s *Service) FetchRowsForPage(ctx context.Context, pageIDs []OrderedID) ([]Row, error) {
	if len(pageIDs) == 0 {
		return []Row{}, nil
	}

	// Group ids by mid, preserving the caller's order within each group.
	idsByMid := make(map[int8][]int32)
	midOrder := make([]int8, 0, len(pageIDs))
	for _, id := range pageIDs {
		if _, seen := idsByMid[id.Mid]; !seen {
			midOrder = append(midOrder, id.Mid)
		}
		idsByMid[id.Mid] = append(idsByMid[id.Mid], id.ID)
	}

	rowsByKey := make(map[OrderedID]Row, len(pageIDs))
	for _, mid := range midOrder {
		rows, err := s.provider.Rows(ctx, mid, idsByMid[mid])
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if !RowVisible(r) {
				// Second-chance visibility check: a delisted/recycled row must
				// not return even if its id is still in the stale id list.
				continue
			}
			rowsByKey[OrderedID{Mid: mid, ID: r.ID}] = r
		}
	}

	out := make([]Row, 0, len(pageIDs))
	for _, id := range pageIDs {
		if r, ok := rowsByKey[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}
