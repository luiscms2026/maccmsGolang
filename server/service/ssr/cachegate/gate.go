// Package cachegate implements the D05 page-cache read-side gate and the tag
// invalidation entry points: the Go equivalents of v11's
// app/common/util/PageCacheGate.php (the remember() orchestration) and
// app/common/service/PageCacheInvalidator.php (the tag system).
//
// It is the "consuming gate" the cachepolicy package documents (cachepolicy/
// bypass.go: "ajax_* fragments, htmx, a missing domain context, order=rnd are
// ... handled by the consuming gate"): it glues the sibling slices into a
// single read-side entry point and fills in the four remaining bypass
// conditions the policy slice does not own — the v10 ajax_* fragment, the htmx
// HX-Request fragment, a missing/empty domain context, and the random order
// (cache.md §2 conditions 2, 3, 4 and 6). The theme-design preview and the
// login/popedom_filter bypass (conditions 1 and 5) and the shared flag
// (condition 7) come from cachepolicy.Policy; the six-component key from
// pagekey; the read from cachestore; the write from cachewrite; the tag names
// from PageCacheInvalidator (invalidator.go in this package).
//
// remember() reproduces v11 PageCacheGate::remember() (PageCacheGate.php:
// 104-198) in the same order:
//
//  1. theme-design preview → render-only (cachepolicy.RenderOnly);
//  2. v10 ajax_* fragment → render-only;
//  3. htmx HX-Request fragment → render-only;
//  4. domain context missing/empty → render-only;
//  5. authenticated under content_list.popedom_filter → render-only
//     (cachepolicy.RenderOnly);
//  6. order=rnd → render-only;
//  7. build the key (pagekey.BuildKey) and read it (cachestore.Get): on a
//     valid hit, replay the stored bytes verbatim without querying or
//     rendering;
//  8. otherwise render through the supplied closure (which must own the whole
//     query chain — query, 404 verdict, model assembly and render);
//  9. when shared && status 200 && cacheable !== false, write back through
//     cachewrite and tag the entry with PageCacheInvalidator.DomainTag so a
//     template switch / online edit can clear the whole domain with one
//     invalidation (cache.md §5).
//
// Read and write are separate boundaries: the Reader is the cachestore
// adapter's Get, the Writer is the cachewrite service's re-checking Write. The
// gate owns only the orchestration and never re-implements either half.
//
// The v11 analytics side-channel (issue #734, {content_ref, type_id}) is not
// reproduced here: it is a B01 analytics/埋点 dimension that the SSR analytics
// layer owns, and it does not change the cached bytes or the replay content
// type (cache.md §8 待核验 4).
package cachegate

import (
	"context"
	"encoding/json"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

// StatusOK is the only HTTP status the page cache ever writes (cache.md §6:
// 只缓存 200；非 200 也不写). It is exactly 200, not the whole 2xx range.
const StatusOK = 200

// OrderRandom mirrors v11 ContentListOrder::RANDOM ('rnd'): a random-ordering
// list request must never read from or write to the page cache (cache.md §2
// condition 6, issue #649).
const OrderRandom = "rnd"

// Reader is the gate's read boundary: it returns the raw cached value for a
// logical key (the serialized {body, response_type} JSON), hit=false on a
// genuine or a degraded miss. *cachestore.Service satisfies it; its Get
// already degrades a read failure to hit=false and re-applies the store
// prefix internally.
type Reader interface {
	Get(ctx context.Context, key string) (value string, hit bool, err error)
}

// Writer is the gate's write boundary: it re-checks the licence and persists
// the rendered response, never failing the response. *cachewrite.Service
// satisfies it.
type Writer interface {
	Write(ctx context.Context, req cachewrite.Request) cachewrite.Outcome
}

// Request is the per-request input to Remember. It carries the cachewrite
// licence (which holds every key dimension and the write-side lease) plus the
// two gate bypass signals the licence does not carry.
type Request struct {
	// License is the short-lived cache licence the resolve side granted for
	// this page. Its fields are the only inputs used to build the cache key
	// and to write back, so the caller can never choose an arbitrary key, and
	// a non-whitelisted query parameter or a forged Host never enters the key.
	License cachewrite.License

	// AjaxTemplate is true for a v10 ajax_* fragment request (v11
	// $request->ajaxTemplate !== null). Fragments never read from or write to
	// the page cache (cache.md §2 condition 2).
	AjaxTemplate bool

	// HtmxRequest is true for an htmx HX-Request: true fragment request (v11
	// ThemeRenderer::isHtmxRequest). Fragments never read from or write to the
	// page cache (cache.md §2 condition 3).
	HtmxRequest bool
}

// RenderResult is what the render closure produces for a miss. Cacheable is a
// pointer so a nil value keeps v11's `cacheable ?? true` default: the page is
// cacheable unless the closure explicitly returns false (e.g. an
// access-password detail page whose visibility depends on the caller's unlock
// state — cache.md §2 condition 9, issue #805).
type RenderResult struct {
	// Body is the rendered response bytes.
	Body []byte
	// ContentType is the response Content-Type (used for the write-side
	// response_type and the replayed Content-Type).
	ContentType string
	// Status is the rendered HTTP status; only exactly StatusOK is written
	// back (cache.md §6).
	Status int
	// Cacheable is nil (=cacheable, v11 default) or an explicit *bool.
	Cacheable *bool
	// Tags are the content tags the render computed (cache.md §5, e.g. home,
	// content:vod:42). They are passed through to the write side.
	Tags []string
}

// cacheable resolves the v11 `cacheable !== false` guard: nil and true both
// mean cacheable; an explicit false means not cacheable.
func (r RenderResult) cacheable() bool {
	return r.Cacheable == nil || *r.Cacheable
}

// RenderFn renders a cache miss. It must contain the whole data-query chain
// (query → 404 verdict → model assembly → render), exactly like v11's
// remember() contract, so a cache hit skips the query entirely.
type RenderFn func(ctx context.Context) (RenderResult, error)

// Result is what Remember returns: the response bytes plus the read/write
// disposition.
type Result struct {
	// Body and ContentType are the bytes to serve: the replayed cache entry
	// on a hit, or the freshly rendered response on a miss.
	Body        []byte
	ContentType string
	// Replayed reports whether Body came from a cache hit rather than the
	// render closure.
	Replayed bool
	// Written reports whether a rendered miss was persisted to the cache.
	Written bool
	// Reason is the cachewrite write decision. It is "" when no write was
	// attempted (bypass, not shared, non-200, not cacheable, or no writer).
	Reason cachewrite.Reason
}

// Gate is the page-cache read-side entry point (v11 PageCacheGate).
type Gate struct {
	policy cachepolicy.Policy
	reader Reader
	writer Writer
}

// Config wires a Gate. Policy is the single policy source (RenderOnly/Shared/
// TTLFor); Reader and Writer are the read and write persistence boundaries.
type Config struct {
	Policy cachepolicy.Policy
	Reader Reader
	Writer Writer
}

// New returns a Gate. A nil Reader degrades to always-miss (the gate renders
// on every request); a nil Writer means a miss is never written back. Both are
// safe defaults that never panic, so a partially-wired gate cannot take the
// page down.
func New(cfg Config) *Gate {
	return &Gate{policy: cfg.Policy, reader: cfg.Reader, writer: cfg.Writer}
}

// Remember orchestrates one page request: bypass → key → read → hit replay,
// else render → write back when shared and cacheable. It returns an error only
// when the render closure fails; every bypass and every cache degradation
// renders fresh and returns the rendered bytes, never an error the caller
// would have to map to a 5xx.
func (g *Gate) Remember(ctx context.Context, req Request, render RenderFn) (Result, error) {
	lic := req.License
	cacheReq := lic.Req

	// Conditions 1 & 5 (preview / login+popedom_filter) — cachepolicy.RenderOnly.
	if g.policy.RenderOnly(cacheReq) {
		return g.renderOnly(ctx, render)
	}
	// Condition 2 — v10 ajax_* fragment.
	if req.AjaxTemplate {
		return g.renderOnly(ctx, render)
	}
	// Condition 3 — htmx HX-Request fragment.
	if req.HtmxRequest {
		return g.renderOnly(ctx, render)
	}
	// Condition 4 — domain context missing/empty (cache infrastructure
	// degraded): render but never read/write.
	if lic.Domain == "" {
		return g.renderOnly(ctx, render)
	}
	// Condition 6 — order=rnd, only when "order" is a cache-significant key
	// (v11: in_array('order', $allowedQueryKeys) && get('order') === RANDOM).
	if contains(lic.AllowedKeys, "order") && queryScalar(lic.Query, "order") == OrderRandom {
		return g.renderOnly(ctx, render)
	}

	// Condition 7 read half: build the six-component key and read it.
	key, err := pagekey.KeyFromDomain(
		lic.Domain, lic.Lang, lic.Route, lic.Query, lic.AllowedKeys,
		lic.Req.Authenticated, pagekey.TemplateKeyComponent(lic.TemplatePack, lic.HTMLDir, lic.AdsVariant),
	)
	if err != nil {
		// An empty domain was handled above; any other key error is a degraded
		// infrastructure path, so render-only rather than fail.
		return g.renderOnly(ctx, render)
	}
	if g.reader != nil {
		value, hit, _ := g.reader.Get(ctx, key)
		if hit {
			if body, contentType, ok := decodePayload(value); ok {
				return Result{Body: body, ContentType: contentType, Replayed: true}, nil
			}
			// Corrupt/unparseable payload: fall through to a fresh render.
		}
	}

	// Conditions 8/9: render (the closure owns the whole query chain), then
	// decide whether to write back.
	rr, err := render(ctx)
	if err != nil {
		return Result{}, err
	}

	shared := g.policy.Shared(cacheReq)
	if !shared || rr.Status != StatusOK || !rr.cacheable() {
		return Result{Body: rr.Body, ContentType: rr.ContentType}, nil
	}
	if g.writer == nil {
		return Result{Body: rr.Body, ContentType: rr.ContentType}, nil
	}

	// Append the whole-domain tag (PageCacheInvalidator::domainTag) so a
	// template switch / online edit clears the whole domain with one
	// invalidation (cache.md §5). cachewrite re-adds domain:{domain} itself,
	// so the append here is explicit and deduplicated on the write side.
	lic.Tags = append(lic.Tags, DomainTag(lic.Domain))

	out := g.writer.Write(ctx, cachewrite.Request{
		License:     lic,
		Body:        rr.Body,
		ContentType: rr.ContentType,
		Status:      rr.Status,
		Cacheable:   rr.cacheable(),
	})
	return Result{
		Body:        out.Body,
		ContentType: out.ContentType,
		Written:     out.Written,
		Reason:      out.Reason,
	}, nil
}

// renderOnly renders through the closure and returns its response without ever
// reading or writing the cache (v11 PageCacheGate::renderOnly).
func (g *Gate) renderOnly(ctx context.Context, render RenderFn) (Result, error) {
	rr, err := render(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{Body: rr.Body, ContentType: rr.ContentType}, nil
}

// Read is the read-only half of Remember for the split server/SSR topology:
// the server resolve side checks the cache for a licence-shaped key and, on a
// hit, returns the replayed body without rendering. It reproduces the same
// bypass conditions and key assembly Remember uses; a nil reader, a degraded
// read, a corrupt payload or a bypass always yields hit=false (never an error).
func (g *Gate) Read(ctx context.Context, lic cachewrite.License) (body []byte, contentType string, hit bool) {
	if g.reader == nil {
		return nil, "", false
	}
	// order=rnd bypass (cache.md §2 condition 6).
	if contains(lic.AllowedKeys, "order") && queryScalar(lic.Query, "order") == OrderRandom {
		return nil, "", false
	}
	key, err := pagekey.KeyFromDomain(
		lic.Domain, lic.Lang, lic.Route, lic.Query, lic.AllowedKeys,
		lic.Req.Authenticated, pagekey.TemplateKeyComponent(lic.TemplatePack, lic.HTMLDir, lic.AdsVariant),
	)
	if err != nil {
		return nil, "", false
	}
	value, found, _ := g.reader.Get(ctx, key)
	if !found {
		return nil, "", false
	}
	if b, ct, ok := decodePayload(value); ok {
		return b, ct, true
	}
	return nil, "", false
}

// cachedPayload is the v11 page-cache value shape {body, response_type}
// (cache.md §4). The pointer fields mirror v11 PageCacheGate::isCachedPayload,
// which requires body and response_type to both be present strings.
type cachedPayload struct {
	Body         *string `json:"body"`
	ResponseType *string `json:"response_type"`
}

// decodePayload validates and unwraps a cached value. It mirrors v11
// PageCacheGate::isCachedPayload + replay: body and response_type must both be
// present; the replayed Content-Type is application/json for a json response
// and text/html otherwise, and the stored bytes are replayed verbatim (never
// re-encoded, so a JSON body is not double-encoded).
func decodePayload(value string) (body []byte, contentType string, ok bool) {
	var p cachedPayload
	if err := json.Unmarshal([]byte(value), &p); err != nil {
		return nil, "", false
	}
	if p.Body == nil || p.ResponseType == nil {
		return nil, "", false
	}
	contentType = "text/html; charset=utf-8"
	if *p.ResponseType == cachewrite.ResponseTypeJSON {
		contentType = "application/json; charset=utf-8"
	}
	return []byte(*p.Body), contentType, true
}

// contains reports whether list contains want.
func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// queryScalar returns the string form of a raw query value, "" when the key is
// absent or the stored value is not a string. It mirrors v11 $request->get()
// scalar semantics for the order bypass check.
func queryScalar(query map[string]any, key string) string {
	v, ok := query[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}
