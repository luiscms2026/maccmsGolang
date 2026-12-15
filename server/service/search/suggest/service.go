package suggest

import "context"

// Provider is the persistence boundary for the suggest slice. The integrator
// implements it against the seven content tables (vod/art/manga/topic/actor/
// role/website), applying the visibility predicate (status=1 AND recycled_at
// IS NULL, plus each module's type-visibility filter); tests use an in-memory
// implementation.
type Provider interface {
	// Rows returns the visible rows for the given module ids. It must return
	// at most one row per id (v11 gets this for free from `id IN (...)`), and
	// may return rows in any order: Rank owns both ordering and the limit so
	// those stay a service concern and the slice stays testable without
	// storage.
	Rows(ctx context.Context, mid int8, ids []int32) ([]Row, error)
}

// Service implements the D04 search-suggest slice: candidate de-duplication,
// per-module fetch and the final rank/limit.
type Service struct {
	provider Provider
}

// New returns a Service backed by provider.
func New(provider Provider) *Service {
	return &Service{provider: provider}
}

// Suggest returns the de-duplicated, ordered, limited suggestion candidates
// for an already-resolved {mid, id} candidate list (the `module` name -> mid
// resolution happens upstream, in the query layer). limit is clamped to >= 1,
// mirroring v11 buildSuggest's max(1, suggest_limit). order selects the
// popular-vs-id sort (see Order).
func (s *Service) Suggest(ctx context.Context, candidates []Candidate, order Order, limit int) ([]Candidate, error) {
	if limit < 1 {
		limit = 1
	}

	unique := Dedupe(candidates)
	byMid := make(map[int8][]int32, len(unique))
	for _, c := range unique {
		byMid[c.Mid] = append(byMid[c.Mid], c.ID)
	}

	var rows []Row
	for mid, ids := range byMid {
		got, err := s.provider.Rows(ctx, mid, ids)
		if err != nil {
			return nil, err
		}
		rows = append(rows, got...)
	}

	return Rank(rows, order, limit), nil
}
