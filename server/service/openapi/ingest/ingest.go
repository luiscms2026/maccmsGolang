// Package ingest implements the D17 「外部接收入库编排控制器」 slice: the
// orchestration behind `POST /api/ingest/:type` and `POST /openapi/v1/ingest/:type`
// (17-open.md §A6/§C/§G5; v11 app/common/service/provide/IngestService.php +
// app/api/controller/Ingest.php + app/openapi/controller/Ingest.php).
//
// It is an orchestration, not a copy of the ingest rules: every filtering /
// dedup / update / merge / cover decision is delegated to the already-delivered
// D10 pipeline (service/collect/ingest, v11 CollectIngestService::ingestItem).
// This package only owns:
//
//   - the :type → mid mapping (vod=1 / art=2 / manga=12; anything else is a
//     uniform 404 not_found, the Go-side fix for the v11 InvalidArgumentException
//     escaping as 500, see 17-open.md §H);
//   - the site-level `?key=` token gate: `ingest_token_<type>` compared with
//     hash_equals (constant time). An empty configured token never matches, so a
//     missing token config is equivalent to "endpoint closed" (17-open.md §A6);
//   - the per-(type, client-ip) fixed-window rate limit (fail-closed → 429);
//   - the `{"items":[...]}` payload validation (non-empty list, ≤50);
//   - building the synthetic collect row (id=0, never persisted) and mapping the
//     `vod_*`/`art_*`/`manga_*` payload fields to the normalized collect item,
//     including the per-item `type_id` → binding validation;
//   - dispatching the inserted/updated outcome to the collect.image downloader
//     (v11 CollectImageDispatcher::dispatchIngestResult, syncPicOpt=0).
//
// The /openapi/v1 variant stacks the application-level HMAC + scope + quota on
// top of the site-level token; that composition lives in openapi.go and reuses
// service/openapi/auth and service/openapi/quota. The shared envelope is
// `{"results":[{"index","outcome","id","message"},...]}`, byte-compatible with
// v11 IngestService::ingest.
//
// Everything the pipeline cannot decide in-process is injected through small
// interfaces (Config, TypeStore, Engine, ImageDispatcher, RateLimiter), so the
// integrator can wire the real ConfigService, the `type` table lookup, the
// collect/ingest engine, the image queue and the Valkey rate limiter without
// touching this package. Tests use in-memory doubles with synthetic values only.
package ingest

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
	collectingest "github.com/flipped-aurora/gin-vue-admin/server/service/collect/ingest"
)

// Machine codes carried by this package's errors (reference/raw/errors.tsv:
// Unauthenticated 401, NotFound 404, TooManyRequests 429, ValidationFailed 422).
const (
	CodeUnauthenticated  = "unauthenticated"
	CodeNotFound         = "not_found"
	CodeTooManyRequests  = "too_many_requests"
	CodeValidationFailed = "validation_failed"
)

// MaxItems is the per-request item ceiling (v11 IngestService::MAX_ITEMS).
const MaxItems = 50

// Sentinel errors, returned directly (unwrapped) so callers can use errors.Is.
var (
	// ErrUnauthenticated covers the site `?key=` token gate: an empty configured
	// token (endpoint closed) or a hash_equals mismatch (401 unauthenticated).
	ErrUnauthenticated = errors.New("openapi/ingest: unauthenticated")
	// ErrNotFound covers an unknown :type (vod/art/manga only).
	ErrNotFound = errors.New("openapi/ingest: not_found")
	// ErrTooManyRequests covers the per-(type, client-ip) rate limit, fail-closed.
	ErrTooManyRequests = errors.New("openapi/ingest: too_many_requests")
	// ErrValidationFailed covers the items payload shape (non-empty list, ≤50,
	// each element a JSON object).
	ErrValidationFailed = errors.New("openapi/ingest: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known rejections (an infrastructure error from a store/engine).
func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return CodeUnauthenticated
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// HTTPStatus maps err to its HTTP status. The four known rejections map to
// 401/404/429/422; anything else (a raw store/engine error) is 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return http.StatusUnauthorized
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrTooManyRequests):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrValidationFailed):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// Config reads the provide-scope site configuration and the collect-scope
// urlrole (v11 ConfigService::get('provide') / ConfigService::get('collect')).
// A nil Config makes the endpoint closed (no token) and all rule fields default,
// mirroring v11's (array)$value cast and empty-string fallbacks for absent keys.
type Config interface {
	// IngestToken returns provide.ingest_token_<type>. Empty means "closed":
	// no provided key can match (the hash_equals("", key) trap is explicit).
	IngestToken(t string) string
	// IngestOpt returns provide.ingest_opt_<type> (0 add+update / 1 no-update /
	// 2 no-add).
	IngestOpt(t string) int
	// IngestInRule returns provide.ingest_inrule_<type> (dedup letters).
	IngestInRule(t string) []string
	// IngestUpRule returns provide.ingest_uprule_<type> (update letters).
	IngestUpRule(t string) []string
	// CollectURLRole returns collect.urlrole (the full-site source-merge mode,
	// v11 issue #765); only consulted for vod.
	CollectURLRole() int
}

// TypeStore resolves whether a content type row exists with the given id and
// module (mid), for the per-item type_id validation (v11 IngestService::
// typeIdValid). A nil TypeStore disables type_id binding (items skip instead).
type TypeStore interface {
	// TypeExists reports whether a `type` row with id==typeID and mid==mid
	// exists. A not-found result is (false, nil); a store failure is an error.
	TypeExists(ctx context.Context, typeID int64, mid int) (bool, error)
}

// Engine is the ingest dedup pipeline boundary (v11 CollectIngestService::
// ingestItem). *collectingest.Service satisfies it; the integration adapter
// wires the real stores, dedup repository, processor, registry and dispatcher.
type Engine interface {
	// IngestItem runs the full ingest orchestration for one normalized item and
	// returns its outcome. A per-item failure is captured as OutcomeFailed, never
	// propagated (v11 top-level catch Throwable).
	IngestItem(ctx context.Context, c collectingest.Collect, item collectingest.Item) collectingest.Result
}

// ImageDispatcher enqueues a cover download for an inserted/updated outcome
// (v11 CollectImageDispatcher::dispatchIngestResult). *images.Dispatcher
// satisfies it; a nil dispatcher disables enqueue (queue not wired yet).
type ImageDispatcher interface {
	DispatchIngestResult(syncPicOpt int, result images.IngestResult) bool
}

// RateLimiter consumes the per-(type, client-ip) fixed-window bucket (v11
// IngestService::assertRateLimit: 60s / 30). It must be fail-closed: an
// over-limit count or an unavailable backend both surface as a non-nil error
// that Ingest maps to too_many_requests. A nil limiter disables rate limiting.
type RateLimiter interface {
	// Assert consumes one slot for (typ, clientIP) and returns nil when within
	// limits, or an error (over limit / backend down) otherwise.
	Assert(ctx context.Context, typ, clientIP string) error
}

// Request carries the inputs for one ingest call. Body is the raw POST body
// (`{"items":[...]}`), decoded after the site token and rate-limit gates so the
// rejection order matches v11 (unauthenticated → 429 → 422). ClientIP is the
// caller-supplied, already rate-limit-bucketed client address (IPv6 aggregated
// by the HTTP adapter).
type Request struct {
	Type     string
	Key      string // the `?key=` site token ("" when absent)
	ClientIP string
	Body     []byte
}

// Result is one per-item ingest outcome, byte-compatible with v11 IngestService
// result rows. ID/Message are pointers so an absent value marshals as JSON null.
type Result struct {
	Index   int     `json:"index"`
	Outcome string  `json:"outcome"`
	ID      *int64  `json:"id"`
	Message *string `json:"message"`
}

// Response is the shared envelope: {"results":[...]}.
type Response struct {
	Results []Result `json:"results"`
}

// Service is the ingest orchestration. It is immutable after construction and
// safe for concurrent use as long as the injected dependencies are.
type Service struct {
	cfg     Config
	types   TypeStore
	engine  Engine
	images  ImageDispatcher
	limiter RateLimiter
}

// Deps is the injectable dependency bundle for New.
type Deps struct {
	Config  Config
	Types   TypeStore
	Engine  Engine
	Images  ImageDispatcher // optional (nil disables cover enqueue)
	Limiter RateLimiter     // optional (nil disables rate limiting)
}

// New returns a Service over the given dependencies. Engine is required (nil
// panics: a controller without an ingest pipeline is a wiring error, refused at
// startup). Config/Types/Images/Limiter may be nil with the fallbacks documented
// on their interfaces.
func New(d Deps) *Service {
	if d.Engine == nil {
		panic("openapi/ingest: nil engine (the collect/ingest pipeline must be wired)")
	}
	return &Service{
		cfg:     d.Config,
		types:   d.Types,
		engine:  d.Engine,
		images:  d.Images,
		limiter: d.Limiter,
	}
}

// Ingest runs the site-level orchestration shared by /api/ingest/:type and the
// inner path of /openapi/v1/ingest/:type: type mapping → site token → rate
// limit → per-item ingest. The application-level HMAC + scope + quota for the
// openapi variant is layered on top by OpenAPI.Ingest.
func (s *Service) Ingest(ctx context.Context, req Request) (*Response, error) {
	mid, ok := midFor(req.Type)
	if !ok {
		return nil, ErrNotFound
	}

	if err := s.assertAuthorized(req.Type, req.Key); err != nil {
		return nil, err
	}
	if err := s.assertRateLimit(ctx, req.Type, req.ClientIP); err != nil {
		return nil, err
	}

	items, err := DecodeItems(req.Body)
	if err != nil {
		return nil, err
	}

	collect := s.buildCollectRow(mid, req.Type)

	results := make([]Result, 0, len(items))
	for index, raw := range items {
		typeID, fields, err := decodeItem(raw)
		if err != nil {
			return nil, ErrValidationFailed
		}

		row := collect
		if typeID > 0 {
			valid, err := s.typeIDValid(ctx, typeID, int(mid))
			if err != nil {
				return nil, err
			}
			if valid {
				row.Binding = map[string]int64{strconv.FormatInt(typeID, 10): typeID}
			}
		}

		outcome := s.engine.IngestItem(ctx, row, mapItem(req.Type, typeID, fields))
		if s.images != nil {
			s.images.DispatchIngestResult(0, toImagesResult(outcome))
		}

		results = append(results, Result{
			Index:   index,
			Outcome: outcome.Outcome,
			ID:      outcome.ID,
			Message: outcome.Message,
		})
	}

	return &Response{Results: results}, nil
}

// midFor maps a route :type to its content mid (v11 IngestService::MID). Unknown
// types yield ok=false → uniform 404 (17-open.md §H: the Go side collapses the
// v11 InvalidArgumentException into not_found).
func midFor(t string) (dedupe.Mid, bool) {
	switch t {
	case "vod":
		return dedupe.MidVod, true
	case "art":
		return dedupe.MidArt, true
	case "manga":
		return dedupe.MidManga, true
	default:
		return 0, false
	}
}

// assertAuthorized implements v11 IngestService::assertAuthorized: the receive
// endpoint always requires auth — an empty configured token is "closed" and
// never matches (the hash_equals("", key) trap is explicit). Comparison is
// constant-time (crypto/subtle).
func (s *Service) assertAuthorized(typ, providedKey string) error {
	var token string
	if s.cfg != nil {
		token = s.cfg.IngestToken(typ)
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(providedKey)) != 1 {
		return ErrUnauthenticated
	}
	return nil
}

// assertRateLimit consumes the per-(type, client-ip) bucket. Fail-closed: any
// limiter error (over limit or backend unavailable) maps to too_many_requests.
func (s *Service) assertRateLimit(ctx context.Context, typ, clientIP string) error {
	if s.limiter == nil {
		return nil
	}
	if err := s.limiter.Assert(ctx, typ, clientIP); err != nil {
		return ErrTooManyRequests
	}
	return nil
}

// buildCollectRow builds the synthetic collect row (v11 buildCollectRow): id=0
// (never persisted), filter/filter_from/filter_year never constrained, binding
// empty (filled per-item), rules from provide.ingest_*_<type>, urlrole from
// collect.urlrole for vod only.
func (s *Service) buildCollectRow(mid dedupe.Mid, typ string) collectingest.Collect {
	c := collectingest.Collect{
		Mid:        int(mid),
		Filter:     0,
		FilterFrom: nil,
		FilterYear: nil,
		Opt:        s.ingestOpt(typ),
		SyncPicOpt: 0,
		Binding:    map[string]int64{},
		InRule:     s.ingestInRule(typ),
		UpRule:     s.ingestUpRule(typ),
		URLRole:    0,
	}
	if mid == dedupe.MidVod && s.cfg != nil {
		c.URLRole = s.cfg.CollectURLRole()
	}
	return c
}

func (s *Service) ingestOpt(typ string) int {
	if s.cfg == nil {
		return 0
	}
	return s.cfg.IngestOpt(typ)
}

func (s *Service) ingestInRule(typ string) []string {
	if s.cfg == nil {
		return nil
	}
	return s.cfg.IngestInRule(typ)
}

func (s *Service) ingestUpRule(typ string) []string {
	if s.cfg == nil {
		return nil
	}
	return s.cfg.IngestUpRule(typ)
}

// typeIDValid resolves whether type_id refers to an existing `type` row of the
// target module. A nil TypeStore yields false (no error): the item then keeps
// the empty binding and the pipeline skips it with ReasonType, the same "not
// bound" semantics as v11.
func (s *Service) typeIDValid(ctx context.Context, typeID int64, mid int) (bool, error) {
	if s.types == nil {
		return false, nil
	}
	return s.types.TypeExists(ctx, typeID, mid)
}

// toImagesResult converts a collectingest.Result into the images.Dispatcher's
// input shape (int ids vs the collect tree's int64), mirroring the collect
// slice's own unexported conversion.
func toImagesResult(r collectingest.Result) images.IngestResult {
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
