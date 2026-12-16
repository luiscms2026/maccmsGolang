package suggestflow

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggest"
)

// Source is the candidate-query boundary for the suggest endpoint: it returns
// the candidate {mid,id} list for a keyword over the given modules, mirroring
// v11 buildSuggest's candidate step — the Meili gateway first, then the
// seven-table UNION ALL LIKE rebuild (resolveOrderedIds) as the fallback.
//
// The returned list may be in any order: the service re-ranks it through the
// suggest slice (popular/id). The production adapter is MeiliOrRebuildSource;
// tests use an in-memory fake.
type Source interface {
	Candidates(ctx context.Context, wd string, modules []string, limit int) ([]suggest.Candidate, error)
}

// MeiliOrRebuildSource is the production Source: it asks the Meili gateway for
// the ordered id recall first, and on a miss/unavailable (the gateway returns
// ok=false, folding breaker-open, disabled and request-failure into the same
// fallback) it rebuilds the candidate list via the seven-table UNION ALL LIKE
// query (rebuild.QueryOrderedIDs). This is v11 buildSuggest's
// meiliGateway->search(...) ?: orderSuggestIds(resolveOrderedIds(...)).
type MeiliOrRebuildSource struct {
	gateway *gateway.MeiliGateway
	rebuild *rebuild.Service
	// exclude returns the Meili type_id exclusion list (v11 meiliExclude());
	// nil means no exclusion.
	exclude func() []int
}

// NewMeiliOrRebuildSource returns a Source backed by g (Meili, may be nil to
// always fall back to MySQL) and r (the LIKE rebuild, required). exclude is the
// optional Meili type-exclusion provider (v11 meiliExclude); a nil exclude
// applies no exclusion.
func NewMeiliOrRebuildSource(g *gateway.MeiliGateway, r *rebuild.Service, exclude func() []int) *MeiliOrRebuildSource {
	return &MeiliOrRebuildSource{gateway: g, rebuild: r, exclude: exclude}
}

// Candidates implements Source. limit mirrors v11 buildSuggest's Meili limit
// (suggest_limit) and is only applied to the Meili recall; the MySQL fallback
// returns up to MaxCachedIDs candidates and leaves the limit to the suggest
// rank step, exactly as v11 resolveOrderedIds (MAX_CACHED_IDS) +
// orderSuggestIds (LIMIT suggest_limit).
func (s *MeiliOrRebuildSource) Candidates(ctx context.Context, wd string, modules []string, limit int) ([]suggest.Candidate, error) {
	var mids []int
	for _, m := range modules {
		if mid, ok := rebuild.MidForModule(m); ok {
			mids = append(mids, int(mid))
		}
	}

	if s.gateway != nil && len(mids) > 0 {
		if hits, ok := s.gateway.Search(ctx, wd, mids, limit, 0, true, s.excludeIDs()); ok {
			return fromGatewayHits(hits.Items), nil
		}
	}

	ids, err := s.rebuild.QueryOrderedIDs(ctx, modules, wd, 0)
	if err != nil {
		return nil, err
	}
	return fromOrderedIDs(ids), nil
}

func (s *MeiliOrRebuildSource) excludeIDs() []int {
	if s.exclude == nil {
		return nil
	}
	return s.exclude()
}

// fromGatewayHits converts Meili recall hits (mid int, id int) into the suggest
// candidate shape (mid int8, id int32).
func fromGatewayHits(hits []gateway.Hit) []suggest.Candidate {
	out := make([]suggest.Candidate, len(hits))
	for i, h := range hits {
		out[i] = suggest.Candidate{Mid: int8(h.Mid), ID: int32(h.ID)}
	}
	return out
}

// fromOrderedIDs converts the rebuild ordered id list into the suggest
// candidate shape (identical field layout, distinct type).
func fromOrderedIDs(ids []rebuild.OrderedID) []suggest.Candidate {
	out := make([]suggest.Candidate, len(ids))
	for i, id := range ids {
		out[i] = suggest.Candidate{Mid: id.Mid, ID: id.ID}
	}
	return out
}
