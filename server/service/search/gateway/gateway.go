package gateway

import (
	"context"
	"strconv"
	"strings"
)

// Mid constants for the seven content types indexable into Meili, mirroring
// v11 MeiliMid (authoritative, do not change):
// 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga.
const (
	MidVod     = 1
	MidArt     = 2
	MidTopic   = 3
	MidActor   = 8
	MidRole    = 9
	MidWebsite = 11
	MidManga   = 12
)

// typedMids are the modules whose content rows share the `type` taxonomy table
// and therefore participate in the type_id exclusion filter (v11
// MeiliSearchGateway::TYPED_MIDS). Only vod/art/manga.
var typedMids = [3]int{MidVod, MidArt, MidManga}

// RecallLimit is the Meili list-recall ceiling (issue #837, v11
// MeiliSearchGateway::RECALL_LIMIT, Meili default pagination.maxTotalHits).
const RecallLimit = 1000

// Hit is one ordered Meili recall result {mid, id}. mid is the content module
// id and id is the content primary key (the `rid` field of the Meili document,
// mapped to id in the v11 response shape).
type Hit struct {
	Mid int
	ID  int
}

// MeiliHits is the ordered recall result returned by a successful Search,
// mirroring v11's `{items: [{mid,id}], total: int}`.
type MeiliHits struct {
	// Items preserves Meili's relevance order.
	Items []Hit
	// Total is Meili's estimatedTotalHits, or len(Items) when the response
	// omitted it.
	Total int
}

// Config is the meili configuration slice the gateway needs. The integrator
// resolves it from config.meili (enabled / search_only_wd) and MeiliIndexNaming
// (index_uid), via Valkey-backed ConfigService.
type Config struct {
	// Enabled mirrors meili.enabled. false → Search returns (nil, false).
	Enabled bool
	// SearchOnlyWd mirrors meili.search_only_wd. When true only pure keyword
	// queries (pure=true) are routed to Meili; any query with text filters
	// returns (nil, false) so the caller keeps the original MySQL conditions.
	SearchOnlyWd bool
	// IndexUID is the content index uid computed by the index naming service
	// (v11 MeiliIndexNaming::contentIndexUid).
	IndexUID string
}

// ConfigProvider supplies the meili config snapshot. It must be cheap and must
// not panic; the gateway calls it on every Search.
type ConfigProvider func() Config

// Client is the Meilisearch HTTP boundary. The production adapter performs the
// POST /indexes/{uid}/search request and decodes the JSON; any failure
// (unreachable, timeout, non-2xx, undecodable body) must return a non-nil
// error. Only hits carrying both mid and rid are surfaced.
type Client interface {
	Search(ctx context.Context, uid string, params SearchParams) (SearchResponse, error)
}

// SearchParams is the Meili search request body the gateway builds, mirroring
// MeiliSearchGateway::search's $params. AttributesToRetrieve is fixed to
// ["mid", "rid"] — full rows are still fetched from MySQL, so only the id
// recall is taken from Meili.
type SearchParams struct {
	Q                    string
	Filter               string
	Limit                int
	Offset               int
	AttributesToRetrieve []string
}

// SearchResponse is the decoded Meili /search response the gateway consumes.
type SearchResponse struct {
	// Hits are the raw hits in Meili relevance order.
	Hits []RawHit
	// EstimatedTotalHits is Meili's estimatedTotalHits; nil when the response
	// omitted it (the gateway then falls back to len(Hits)).
	EstimatedTotalHits *int
}

// RawHit is one raw Meili hit, limited to the two fields the gateway needs.
type RawHit struct {
	Mid int
	Rid int
}

// Logger is the minimal logging boundary. The gateway logs failures at error
// level (v11 Log::record(..., 'error')) and the breaker-open short-circuit at
// notice level (v11 Log::record(..., 'notice')).
type Logger interface {
	Errorf(format string, args ...any)
	Noticef(format string, args ...any)
}

// MeiliGateway orchestrates the Meili query path: whether to use Meili at all,
// the breaker short-circuit, the search request, the {mid,id} mapping, and the
// breaker accounting — all failure handling internal, so Search never returns
// an error.
type MeiliGateway struct {
	config  ConfigProvider
	breaker *MeiliBreaker
	client  Client
	logger  Logger
}

// NewGateway returns a MeiliGateway. A nil logger is replaced with a no-op
// logger so a mis-wired gateway cannot panic.
func NewGateway(config ConfigProvider, breaker *MeiliBreaker, client Client, logger Logger) *MeiliGateway {
	if logger == nil {
		logger = nopLogger{}
	}
	return &MeiliGateway{config: config, breaker: breaker, client: client, logger: logger}
}

// Search asks Meili for the ordered id recall of wd. It returns (nil, false)
// when Meili is not enabled, the query is not a pure keyword query under
// search_only_wd, the breaker is open, or the request failed — every one of
// those means the caller must fall back to MySQL. A non-nil result with ok=true
// is the ordered {mid,id} recall. Search never returns an error and never
// panics: config reads, breaker reads, HTTP and Valkey accounting failures are
// all caught here, logged, and folded into ok=false.
func (g *MeiliGateway) Search(ctx context.Context, wd string, mids []int, limit, offset int, pure bool, excludeTypeIDs []int) (*MeiliHits, bool) {
	cfg := g.config()

	if !cfg.Enabled {
		return nil, false
	}
	if cfg.SearchOnlyWd && !pure {
		return nil, false
	}

	open, err := g.breaker.IsOpen(ctx)
	if err != nil {
		g.logger.Errorf("meili 查询失败 wd=%s mids=%s: %v", wd, joinComma(mids), err)
		g.safeRecordFailure(ctx)
		return nil, false
	}
	if open {
		g.logger.Noticef("meili 熔断中，本次查询直接回退 MySQL")
		return nil, false
	}

	resp, err := g.client.Search(ctx, cfg.IndexUID, SearchParams{
		Q:                    wd,
		Filter:               buildFilter(mids, excludeTypeIDs),
		Limit:                limit,
		Offset:               offset,
		AttributesToRetrieve: []string{"mid", "rid"},
	})
	if err != nil {
		g.logger.Errorf("meili 查询失败 wd=%s mids=%s: %v", wd, joinComma(mids), err)
		g.safeRecordFailure(ctx)
		return nil, false
	}

	mapped := mapResponse(resp)
	g.safeRecordSuccess(ctx)
	return mapped, true
}

// safeRecordSuccess clears the failure counter after a successful query. The
// accounting failure must not turn an already-successful recall into a failure,
// so it only logs (v11 safeRecordSuccess).
func (g *MeiliGateway) safeRecordSuccess(ctx context.Context) {
	if err := g.breaker.RecordSuccess(ctx); err != nil {
		g.logger.Errorf("meili 熔断计数重置失败（Valkey 不可用）：%v", err)
	}
}

// safeRecordFailure records a failure and logs the open transition. A Valkey
// failure here must not prevent the MySQL fallback, so it only logs (v11
// safeRecordFailure).
func (g *MeiliGateway) safeRecordFailure(ctx context.Context) {
	tripped, err := g.breaker.RecordFailure(ctx)
	if err != nil {
		g.logger.Errorf("meili 熔断计数更新失败（Valkey 不可用）：%v", err)
		return
	}
	if tripped {
		g.logger.Errorf("meili 熔断开启：连续失败已达到阈值，冷却期内查询直接回退 MySQL")
	}
}

// mapResponse converts a Meili response into the ordered {mid,id} recall,
// mapping the document's `rid` field to `id` and preserving Meili relevance
// order (v11 mapResponse). Hits missing mid/rid are skipped, matching v11's
// `isset($hit['mid'], $hit['rid'])` guard; a decoded Go zero value means the
// field was absent (valid content mids/ids are positive).
func mapResponse(resp SearchResponse) *MeiliHits {
	items := make([]Hit, 0, len(resp.Hits))
	for _, h := range resp.Hits {
		if h.Mid <= 0 || h.Rid <= 0 {
			continue
		}
		items = append(items, Hit{Mid: h.Mid, ID: h.Rid})
	}
	total := len(items)
	if resp.EstimatedTotalHits != nil {
		total = *resp.EstimatedTotalHits
	}
	return &MeiliHits{Items: items, Total: total}
}

// buildFilter builds the Meili filter expression: the mid allow-list OR, plus,
// when excludeTypeIDs is non-empty and at least one mid is a typed module
// (vod/art/manga), the NOT clause hiding those type ids. Mirrors v11
// MeiliSearchGateway::buildFilter.
func buildFilter(mids []int, excludeTypeIDs []int) string {
	filter := joinMidOR(mids)
	if len(excludeTypeIDs) == 0 {
		return filter
	}

	var typed []int
	for _, m := range mids {
		if isTypedMid(m) {
			typed = append(typed, m)
		}
	}
	if len(typed) == 0 {
		return filter
	}

	typedExpr := joinMidOR(typed)
	ids := joinComma(excludeTypeIDs)
	return "(" + filter + ") AND NOT ((" + typedExpr + ") AND type_id IN [" + ids + "])"
}

func isTypedMid(mid int) bool {
	for _, t := range typedMids {
		if t == mid {
			return true
		}
	}
	return false
}

func joinMidOR(mids []int) string {
	parts := make([]string, len(mids))
	for i, m := range mids {
		parts[i] = "mid = " + strconv.Itoa(m)
	}
	return strings.Join(parts, " OR ")
}

func joinComma(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ", ")
}

// nopLogger is the nil-logger fallback.
type nopLogger struct{}

func (nopLogger) Errorf(string, ...any)  {}
func (nopLogger) Noticef(string, ...any) {}
