// Package ingest implements the D10「采集入库编排」slice: the
// CollectIngestService::ingestItem orchestration
// (app/common/service/collect/CollectIngestService.php:140) that turns one
// normalized collect item into an inserted/updated/skipped/failed outcome.
//
// The flow is reproduced faithfully from v11:
//
//	名称过滤词 → 年份白名单 → 内容加工 → inrule 去重（FindExisting）
//	→ 未命中新增 / 命中按 uprule 字段级更新，opt 0/1/2 分支。
//
// The orchestration owns no rule of its own beyond the flow order, the opt
// branches and the skip reasons; every matching/update/merge/cover decision is
// delegated to the already-delivered read-only slices:
//
//   - dedupe   — inrule matching (FindExisting, BuildMatch, Match.Matches);
//   - updates  — vod field-level update plan (PlanVodUpdate) and the shared
//     FilterUprule/PicReplaceable/SplitList/Filled helpers;
//   - chapters — art pagination merge (MergeArtPages) and manga chapter-source
//     append-only merge (MergeMangaSources / ParseMangaSources);
//   - images   — the collect.image download gate (SyncPolicy/Dispatcher),
//     reused by IngestPage to enqueue a cover download after an
//     inserted/updated outcome.
//
// Everything the pipeline cannot decide in-process is injected through small
// interfaces so the integrator can wire the real ConfigService,
// VodService/ArtService/MangaService, player/downloader registry, queue driver
// and HTML sanitizer without touching this package. Tests use in-memory doubles
// with synthetic values only; no database, cache, network or external service
// is involved.
//
// Out of scope / 待联调 (pending wiring, all in the integration layer):
//
//   - actor/role/website (mid 8/9/11) entries are routed to an injected
//     ExtendedIngest (v11 ExtendedContentIngestService), which does not exist
//     in the Go tree yet;
//   - the pseudo-original content processing (v11 applyContentProcessing /
//     PseudoOriginalFilter) and the cloud auto-tagging (withAutoTags /
//     AutoTagService) are injected as Processor / AutoTagger, not implemented
//     here;
//   - the random initial counters (applyInitialCounters), the new-vod hot-search
//     append (appendCollectedVod), the i18n snapshot/restore around updates and
//     the content-check reset on url changes (recollectReset) are not wired.
package ingest

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
)

// Outcome values, byte-identical to v11 CollectIngestService::OUTCOME_*.
const (
	OutcomeInserted = "inserted"
	OutcomeUpdated  = "updated"
	OutcomeSkipped  = "skipped"
	OutcomeFailed   = "failed"
)

// Skip reasons, byte-identical to v11 CollectIngestService::SKIP_* (the values
// are the v10 model/collect/<key> message keys, issue #763).
const (
	ReasonName        = "name_err"
	ReasonType        = "type_err"
	ReasonNameFilter  = "name_in_filter_err"
	ReasonFilterYear  = "filter_year"
	ReasonNoAdd       = "not_check_add"
	ReasonNoUpdate    = "not_check_update"
	ReasonUpruleEmpty = "uprule_empty"
	ReasonLocked      = "data_lock"
	ReasonNotNeeded   = "not_need_update"
)

// Collect is the decoded `collect` row subset the orchestration reads (v11
// CollectIngestService::decodeCollect). JSON columns are already decoded to Go
// slices; Binding maps remote type ids to bound local type ids.
type Collect struct {
	Mid        int
	Filter     int
	FilterFrom []string
	FilterYear []int
	Opt        int
	SyncPicOpt int
	Binding    map[string]int64
	InRule     []string
	UpRule     []string
	URLRole    int
}

// Item is one normalized collect entry (v11 `array<string,string>`; field
// names mirror CollectSourceClient's normalized keys). Absent fields read "".
type Item map[string]string

// clone returns a shallow copy, mirroring v11's copy-on-write array semantics:
// the orchestration may rewrite the item (content processing, auto-tags)
// without mutating the caller's map.
func (it Item) clone() Item {
	out := make(Item, len(it))
	for k, v := range it {
		out[k] = v
	}
	return out
}

// Result is ingestItem's return value, mirroring v11's
// {outcome, id, mid, pic_url, message, reason?}. Pointer fields mirror PHP
// null: a nil pointer means the field is absent.
type Result struct {
	Outcome string
	ID      *int64
	Mid     *int
	PicURL  *string
	Message *string
	Reason  string
}

// toImagesResult converts Result into the images.Dispatcher's input shape
// (images.IngestResult uses int ids; this package uses int64 like the rest of
// the collect tree).
func (r Result) toImagesResult() images.IngestResult {
	ir := images.IngestResult{Outcome: r.Outcome, Message: r.Message}
	if r.ID != nil {
		v := int(*r.ID)
		ir.ID = &v
	}
	if r.Mid != nil {
		ir.Mid = r.Mid
	}
	if r.PicURL != nil {
		ir.PicURL = r.PicURL
	}
	return ir
}

// Config provides the collect-scope site configuration the orchestration reads
// (v11 ConfigService::get('collect')). The integrator wires the real
// ConfigService; tests use a synthetic double.
type Config interface {
	// FilterWords returns the site-level name-filter word list for mid's content
	// type (filter_vod / filter_art / filter_manga). Empty = no filtering.
	FilterWords(mid int) []string
	// DefaultStatus returns the ingest status for newly created content
	// (v11 status_<type>, default 0). Only applied on the insert path.
	DefaultStatus(mid int) int
}

// Processor applies v11 内容加工 (pseudo-original: name/content/player/area/
// lang rewrites and class merge) to the item before dedup. The real
// implementation (PseudoOriginalFilter + randomizer) lives outside this slice;
// a nil Processor is a no-op.
type Processor interface {
	Process(mid int, item Item) Item
}

// AutoTagger fetches cloud-generated tags for a collected vod/art entry
// (v11 AutoTagService::fetchForCollect). A nil AutoTagger skips tagging.
type AutoTagger interface {
	// FetchForCollect returns the tags for typ ("vod"/"art"), or nil to leave
	// the item's tags untouched.
	FetchForCollect(typ, name, content string, existingID *int64) []string
}

// SourceRegistry provides the registered player/downloader `flag` codes
// (v11 player/downloader tables). incomingGroups drops a source group whose
// flag is not registered — only registration matters, not enabled state
// (issue #803). kind is "play" or "down".
type SourceRegistry interface {
	Codes(kind string) []string
}

// ExtendedIngest handles actor/role/website (mid 8/9/11) entries, which v11
// routes to ExtendedContentIngestService (out of this slice). A nil Extended
// makes IngestItem return OutcomeFailed for those mids.
type ExtendedIngest interface {
	Ingest(ctx context.Context, c Collect, item Item) Result
}

// Service is the D10 ingest orchestration. It is immutable after construction
// and safe for concurrent use as long as the injected dependencies are.
type Service struct {
	repo     dedupe.Repository
	vod      VodStore
	art      ArtStore
	manga    MangaStore
	cfg      Config
	proc     Processor
	tagger   AutoTagger
	registry SourceRegistry
	extended ExtendedIngest
	dispatch *images.Dispatcher
	purify   func(string) string
}

// Deps is the injectable dependency bundle for New.
type Deps struct {
	Repo      dedupe.Repository
	Vod       VodStore
	Art       ArtStore
	Manga     MangaStore
	Config    Config
	Processor Processor
	Tagger    AutoTagger
	Registry  SourceRegistry
	Extended  ExtendedIngest
	Dispatch  *images.Dispatcher
	// Purify sanitizes item content for the `k` (content) comparison and the
	// art page merge (v11 HtmlSanitizer::purify). nil means identity.
	Purify func(string) string
}

// New builds a Service from its injected dependencies.
func New(d Deps) *Service {
	return &Service{
		repo:     d.Repo,
		vod:      d.Vod,
		art:      d.Art,
		manga:    d.Manga,
		cfg:      d.Config,
		proc:     d.Processor,
		tagger:   d.Tagger,
		registry: d.Registry,
		extended: d.Extended,
		dispatch: d.Dispatch,
		purify:   d.Purify,
	}
}

// IngestItem runs the full ingest orchestration for one item and returns the
// outcome. A failure inside any single item is always captured as
// OutcomeFailed (never propagated), matching v11's top-level catch Throwable,
// so one bad item never aborts the page.
func (s *Service) IngestItem(ctx context.Context, c Collect, item Item) (res Result) {
	switch c.Mid {
	case int(dedupe.MidActor), int(dedupe.MidRole), int(dedupe.MidWebsite):
		if s.extended != nil {
			return s.extended.Ingest(ctx, c, item)
		}
		return s.fail(fmt.Errorf("ingest: unsupported mid %d (extended-content path not wired)", c.Mid))
	}

	defer func() {
		if r := recover(); r != nil {
			res = s.fail(fmt.Errorf("ingest: panic: %v", r))
		}
	}()
	return s.doIngest(ctx, c, item)
}

// IngestPage ingests a page of items, collecting one Result per item and, for
// every inserted/updated outcome, delegating to the images.Dispatcher whether
// to enqueue the collect.image cover download. It never aborts on a single
// item's failure (v11 IngestJob semantics): each item is isolated.
func (s *Service) IngestPage(ctx context.Context, c Collect, items []Item) []Result {
	results := make([]Result, 0, len(items))
	for _, item := range items {
		res := s.IngestItem(ctx, c, item)
		if s.dispatch != nil {
			s.dispatch.DispatchIngestResult(c.SyncPicOpt, res.toImagesResult())
		}
		results = append(results, res)
	}
	return results
}

// skip builds a skipped result for reason.
func skip(reason string) Result {
	return Result{Outcome: OutcomeSkipped, Reason: reason}
}

// fail builds a failed result carrying the error message (v11 returns the
// throwable's message as `message`).
func (s *Service) fail(err error) Result {
	msg := err.Error()
	return Result{Outcome: OutcomeFailed, Message: &msg}
}

// matchesFilterWord mirrors v11 CollectIngestService::matchesFilterWord:
// case-insensitive substring match against the site-level filter words.
func matchesFilterWord(name string, words []string) bool {
	lower := strings.ToLower(name)
	for _, w := range words {
		if w != "" && strings.Contains(lower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// parseYear mirrors v11 doIngest's year pre-parse: only an all-digits string
// yields a usable year; anything else (including "" and "0" as distinct from
// the empty case) returns (0, false) meaning "no year". The distinction
// matters for the filter_year gate (year=0 is checked, a non-numeric year is
// not).
func parseYear(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	n, _ := strconv.Atoi(raw)
	return n, true
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func intPtr(v int) *int { return &v }

func nonEmptyPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
