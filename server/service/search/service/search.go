package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
)

// flightResultKeyPrefix mirrors v11 cacheKey->make('search', ”, 'ids:'.
// $searchKey). The domain cache versioning is the integrator's concern; this is
// the version-less suffix.
const flightResultKeyPrefix = "search:ids:"

// Search runs the three-tier degradation pipeline for GET /api/search.
//
// Gate and validation failures are returned as-is (guard.Error →
// search_disabled/search_verification_required/too_many_requests, or
// query.ErrValidationFailed → validation_failed) for the HTTP adapter to map
// 1:1. A store/cache failure degrades exactly as v11: a response-cache miss
// falls through to the rebuild, a response-cache write is best-effort, and the
// Meili gateway never returns an error (nil → MySQL fallback).
func (s *SearchService) Search(ctx context.Context, in Input) (Result, error) {
	cfg := normalizeConfig(s.config())

	// 1. Gate: rate limit → enabled → verify (guard.AssertAllowed).
	if err := s.guard.AssertAllowed(ctx, guard.Input{
		UserID:      in.UserID,
		IP:          in.IP,
		Query:       in.Raw,
		Lang:        in.Lang,
		VerifyToken: in.VerifyToken,
	}); err != nil {
		return Result{}, err
	}

	// 2. Validate + normalize.
	list, err := query.NormalizeList(in.Raw, query.ListOptions{MaxKeywordLength: cfg.MaxKeywordLength})
	if err != nil {
		return Result{}, err
	}

	// 3. Valkey response cache: a hit returns the cached result directly.
	identity := l2cache.MatchIdentity(cfg.MatchColumns)
	key := responseCacheKey(list, in.Lang, in.ExcludeTypeIDs, identity)
	if payload, ok := s.cacheGet(ctx, key); ok {
		if cached, err := decodeResult(payload); err == nil {
			return cached, nil
		}
		// A corrupt cached payload is treated as a miss (fall through).
	}

	// 4–9. Meili → vod_search → single-flight → UNION → rows.
	result, err := s.buildSearch(ctx, list, in.ExcludeTypeIDs, identity, cfg)
	if err != nil {
		return Result{}, err
	}

	// 10. Write the response cache (best-effort, v11 dataCache->put is silent).
	s.cacheSet(ctx, key, result, responseTTL(list, cfg))

	return result, nil
}

// buildSearch mirrors v11 SearchService::buildSearch: Meili first (ordered
// {mid,id} recall), else the MySQL path (resolveOrderedIds → module filter →
// page slice), then fetchRowsForPage's second-chance visibility check and the
// Meili total correction for rows the visibility check drops.
func (s *SearchService) buildSearch(ctx context.Context, list query.List, excludeTypeIDs []int, identity string, cfg Config) (Result, error) {
	offset := (list.Page - 1) * list.PerPage
	mids := midsForModules(list.Modules)

	var viaMeili *gateway.MeiliHits
	if s.gateway != nil {
		viaMeili, _ = s.gateway.Search(ctx, list.Wd, mids, list.PerPage, offset, true, excludeTypeIDs)
	}

	var pageIDs []rebuild.OrderedID
	var total int
	meili := viaMeili != nil

	if meili {
		pageIDs = hitsToOrderedIDs(viaMeili.Items)
		total = viaMeili.Total
	} else {
		ordered, err := s.resolveOrderedIDs(ctx, list.Wd, identity, cfg)
		if err != nil {
			return Result{}, err
		}
		filtered := filterIDsForModules(ordered, mids)
		total = len(filtered)
		pageIDs = pageSlice(filtered, offset, list.PerPage)
	}

	rows, err := s.rebuild.FetchRowsForPage(ctx, pageIDs)
	if err != nil {
		return Result{}, err
	}

	if meili {
		// v11: Meili's estimatedTotalHits does not know how many rows the
		// second-chance visibility check will drop. Correct total by the rows
		// dropped on this page so items and total never contradict.
		if dropped := len(pageIDs) - len(rows); total > dropped {
			total -= dropped
		} else {
			total = 0
		}
	}

	return Result{
		Items:   rowsToItems(rows),
		Total:   total,
		Page:    list.Page,
		PerPage: list.PerPage,
	}, nil
}

// resolveOrderedIDs mirrors v11 SearchService::resolveOrderedIds: the vod_search
// second-level cache read (fresh hit → in-place hit_count++), then the
// single-flight lock around the seven-table UNION + vod_search write. A search
// waiter that times out is rejected with too_many_requests + Retry-After
// (OverloadAs429=true).
func (s *SearchService) resolveOrderedIDs(ctx context.Context, wd, identity string, cfg Config) ([]rebuild.OrderedID, error) {
	profile := l2cache.ProfileNative

	// Second-level cache read before the lock (v11): a fresh hit short-circuits
	// the expensive UNION and increments hit_count in place.
	if cfg.L2CacheEnabled && s.l2 != nil {
		ids, hit, err := s.l2.Read(ctx, wd, profile, identity, cfg.CacheMinutes, s.now())
		if err != nil {
			return nil, err
		}
		if hit {
			return resultIDsToOrderedIDs(ids), nil
		}
	}

	if s.flight == nil {
		return s.computeOrderedIDs(ctx, wd, identity, cfg)
	}

	searchKey := l2cache.Key(wd, profile, identity)
	res, err := s.flight.Do(ctx, singleflight.Config{
		LockKey:       singleflight.LockKeyPrefix + searchKey,
		ResultKey:     flightResultKey(searchKey),
		OverloadAs429: true, // search: wait-timeout overload is 429, not self-query
		Wait:          cfg.FlightWait,
		Poll:          cfg.FlightPoll,
		Compute: func(ctx context.Context) (string, error) {
			ordered, err := s.computeOrderedIDs(ctx, wd, identity, cfg)
			if err != nil {
				return "", err
			}
			return encodeOrderedIDs(ordered), nil
		},
	})
	if err != nil {
		return nil, err
	}
	return decodeOrderedIDs(res.Payload), nil
}

// computeOrderedIDs runs the seven-table UNION over all modules and writes the
// vod_search second-level cache. It is the winner's (and a mis-wired
// flight-less service's) expensive step; the UNION queries all seven modules,
// not the caller's module filter (the filter runs afterwards, so one vod_search
// row covers every module combination of the same keyword).
func (s *SearchService) computeOrderedIDs(ctx context.Context, wd, identity string, cfg Config) ([]rebuild.OrderedID, error) {
	ordered, err := s.rebuild.QueryOrderedIDs(ctx, rebuild.Modules, wd, 0)
	if err != nil {
		return nil, err
	}
	if cfg.L2CacheEnabled && s.l2 != nil {
		if err := s.l2.Write(ctx, wd, l2cache.ProfileNative, identity, orderedIDsToResultIDs(ordered), s.now()); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

// ——— small helpers ———

func (s *SearchService) cacheGet(ctx context.Context, key string) ([]byte, bool) {
	if s.cache == nil {
		return nil, false
	}
	v, found, err := s.cache.Get(ctx, key)
	if err != nil || !found {
		return nil, false
	}
	return v, true
}

func (s *SearchService) cacheSet(ctx context.Context, key string, r Result, ttl time.Duration) {
	if s.cache == nil {
		return
	}
	_ = s.cache.Set(ctx, key, encodeResult(r), ttl)
}

// responseTTL returns the response-cache TTL: the data TTL, capped at the vod
// cap when the result contains vod (v11 min(VOD_PUBLIC_MAX_TTL_SECONDS,
// data_ttl)).
func responseTTL(list query.List, cfg Config) time.Duration {
	ttl := cfg.DataTTL
	if containsVod(list.Modules) && ttl > cfg.VodTTLCap {
		ttl = cfg.VodTTLCap
	}
	return ttl
}

// responseCacheKey builds the deterministic version-less response-cache key,
// mirroring v11 cacheKey->make('search', lang, 'index:' . cacheRest(...)). The
// JSON payload keys sort alphabetically exactly like v11 cacheRest's ksort, so
// the same request always lands on the same key. The content-domain version
// segment (v11 cacheKey->versions + make's ver slot) is the integrator's
// concern and is not included here.
func responseCacheKey(list query.List, lang string, excludeTypeIDs []int, identity string) string {
	hide := normalizeExclude(excludeTypeIDs)
	m := map[string]any{
		"match":    identity,
		"modules":  list.Modules,
		"page":     list.Page,
		"per_page": list.PerPage,
		"wd":       list.Wd,
	}
	if len(hide) > 0 {
		m["hide"] = hide
	}
	b, _ := json.Marshal(m) // encoding/json sorts map keys alphabetically
	return "search:" + lang + ":index:" + sha256hex(string(b))
}

func normalizeExclude(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out
}

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func containsVod(modules []string) bool {
	for _, m := range modules {
		if m == "vod" {
			return true
		}
	}
	return false
}

func midsForModules(modules []string) []int {
	mids := make([]int, 0, len(modules))
	for _, m := range modules {
		if mid, ok := rebuild.MidForModule(m); ok {
			mids = append(mids, int(mid))
		}
	}
	return mids
}

// filterIDsForModules keeps only entries whose mid is in mids (v11
// filterIdsForModules, run after resolveOrderedIds).
func filterIDsForModules(ordered []rebuild.OrderedID, mids []int) []rebuild.OrderedID {
	wanted := make(map[int8]bool, len(mids))
	for _, m := range mids {
		wanted[int8(m)] = true
	}
	out := make([]rebuild.OrderedID, 0, len(ordered))
	for _, id := range ordered {
		if wanted[id.Mid] {
			out = append(out, id)
		}
	}
	return out
}

func pageSlice(ids []rebuild.OrderedID, offset, perPage int) []rebuild.OrderedID {
	if offset >= len(ids) {
		return []rebuild.OrderedID{}
	}
	end := offset + perPage
	if end > len(ids) {
		end = len(ids)
	}
	return ids[offset:end]
}

// flightID is the wire shape of the single-flight payload (v11 decodeFlightIds:
// entries missing a positive mid/id are dropped).
type flightID struct {
	Mid int8  `json:"mid"`
	ID  int32 `json:"id"`
}

func encodeOrderedIDs(ids []rebuild.OrderedID) string {
	wire := make([]flightID, len(ids))
	for i, id := range ids {
		wire[i] = flightID{Mid: id.Mid, ID: id.ID}
	}
	b, _ := json.Marshal(wire)
	return string(b)
}

func decodeOrderedIDs(payload string) []rebuild.OrderedID {
	if payload == "" {
		return []rebuild.OrderedID{}
	}
	var wire []flightID
	if err := json.Unmarshal([]byte(payload), &wire); err != nil {
		return []rebuild.OrderedID{}
	}
	out := make([]rebuild.OrderedID, 0, len(wire))
	for _, w := range wire {
		if w.Mid > 0 && w.ID > 0 {
			out = append(out, rebuild.OrderedID{Mid: w.Mid, ID: w.ID})
		}
	}
	return out
}

func hitsToOrderedIDs(hits []gateway.Hit) []rebuild.OrderedID {
	out := make([]rebuild.OrderedID, 0, len(hits))
	for _, h := range hits {
		out = append(out, rebuild.OrderedID{Mid: int8(h.Mid), ID: int32(h.ID)})
	}
	return out
}

func resultIDsToOrderedIDs(ids []l2cache.ResultID) []rebuild.OrderedID {
	out := make([]rebuild.OrderedID, 0, len(ids))
	for _, id := range ids {
		out = append(out, rebuild.OrderedID{Mid: id.Mid, ID: id.ID})
	}
	return out
}

func orderedIDsToResultIDs(ids []rebuild.OrderedID) []l2cache.ResultID {
	out := make([]l2cache.ResultID, 0, len(ids))
	for _, id := range ids {
		out = append(out, l2cache.ResultID{Mid: id.Mid, ID: id.ID})
	}
	return out
}

func rowsToItems(rows []rebuild.Row) []Item {
	items := make([]Item, 0, len(rows))
	for _, r := range rows {
		items = append(items, Item{
			ID:        r.ID,
			Module:    rebuild.ModuleForMid(r.Mid),
			TypeID:    r.TypeID,
			Name:      r.Name,
			Pic:       r.Pic,
			PicThumb:  r.PicThumb,
			Remarks:   r.Remarks,
			Score:     r.Score,
			Hits:      r.Hits,
			UpdatedAt: r.UpdatedAt,
		})
	}
	return items
}

func encodeResult(r Result) []byte {
	b, _ := json.Marshal(r)
	return b
}

func decodeResult(payload []byte) (Result, error) {
	var r Result
	if err := json.Unmarshal(payload, &r); err != nil {
		return Result{}, err
	}
	return r, nil
}

// flightResultKey returns the single-flight result key for a searchKey.
func flightResultKey(searchKey string) string {
	return flightResultKeyPrefix + searchKey
}
