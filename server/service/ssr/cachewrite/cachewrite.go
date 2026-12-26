// Package cachewrite implements the server side of the D05 page-cache write
// contract (ai-development-spec.md §6, POST /internal/v1/pages/cache): it
// receives the licence that resolve granted together with the rendered result,
// re-checks the tag version, the site, the cache eligibility and the response
// size on the server — never trusting the caller — and only then writes.
//
// The invariants it enforces, mirroring v11's PageCacheGate::remember() write
// path and PageCacheService::put() semantics (cache.md §2, §4, §6):
//
//   - only a 200 response that declared itself cacheable is ever written;
//   - the preview/login bypass and shared flags are re-derived from the
//     cachepolicy package, so a preview or popedom-filtered request can never
//     publish personalised output into the shared cache;
//   - a stale tag version (an old render backfilled after a content commit),
//     an offline (下架) licence and an expired licence are all discarded;
//   - the response size is bounded (DefaultMaxBodyBytes) so a caller cannot
//     flood the cache with an unbounded body;
//   - the cache key is derived here from the trusted licence fields via the
//     pagekey package — the caller has no key field at all, so it can never
//     choose an arbitrary key (and a non-whitelisted query parameter or a
//     forged Host never enters the key);
//   - a failed write (state re-check or store error) never fails the already
//     rendered response: Write returns the body verbatim and reports the
//     decision in Outcome.Reason instead of returning an error that the HTTP
//     layer would have to turn into a 500.
//
// It is a pure service slice: no database, Valkey, config-store or HTTP
// dependency. The Store and StateChecker interfaces are the persistence and
// authoritative-state boundaries an integrator wires to Valkey and the
// content/site service.
package cachewrite

import (
	"context"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

// Version is a monotonically increasing tag version. A backfill carrying a
// version lower than the current tag version is stale and must be discarded,
// and the Store's compare-and-set additionally guarantees a delayed old
// render can never overwrite a newer one (cache.md §2/§5 "回填检查版本").
type Version int64

// ResponseType mirrors v11's cached-value response_type field (cache.md §4):
// the cached payload records json or html so the read side can replay the
// bytes without re-encoding.
const (
	ResponseTypeHTML = "html"
	ResponseTypeJSON = "json"
)

// DefaultMaxBodyBytes is the response-size ceiling enforced before a write.
// v11 has no explicit page-cache body cap; this is a server-side guard so an
// unbounded render cannot flood the shared cache or a node's memory. It is
// configurable via Config.MaxBodyBytes.
const DefaultMaxBodyBytes = 2 << 20 // 2 MiB

// statusOK is the only status the page cache ever writes (cache.md §6: 只缓存
// 200；非 200 也不写). It is exactly 200, not the 2xx range.
const statusOK = 200

// License is the short-lived cache permission granted by the resolve endpoint
// and echoed back by the SSR at write time. Every field is re-checked by the
// server before writing; the caller's copy is never trusted.
type License struct {
	// Domain is the whitelist-verified canonical site domain, never a raw
	// request Host. It is the first cache-key component (pagekey.KeyFromDomain
	// rejects an empty value). The StateChecker re-checks that it is still a
	// currently published site (站点复核).
	Domain string `json:"domain"`
	// Lang, Route, Query, AllowedKeys, TemplatePack, HTMLDir and AdsVariant are
	// the remaining key dimensions. Query holds the raw query; only AllowedKeys
	// survive into the key (pagekey.NormalizeQuery drops everything else).
	// HTMLDir and AdsVariant are folded into the sixth template key component
	// exactly like v11 templateKeyComponent(pack, html_dir, adsVariant).
	Lang         string         `json:"lang"`
	Route        string         `json:"route"`
	Query        map[string]any `json:"query,omitempty"`
	AllowedKeys  []string       `json:"allowed_keys,omitempty"`
	TemplatePack string         `json:"template_pack"`
	HTMLDir      string         `json:"html_dir,omitempty"`
	AdsVariant   string         `json:"ads_variant,omitempty"`
	SEOVariant   string         `json:"seo_variant,omitempty"`

	// Req is the request state resolve saw. It feeds both the key's single
	// authenticated bit (auth0/auth1) and the eligibility re-check.
	Req cachepolicy.Request `json:"req"`

	// Tags are the content tags (cache.md §5, e.g. content:vod:42,
	// category:vod:3, home) granted by resolve for this page. The server adds
	// the mandatory domain:{domain} tag itself; the production Store adapter
	// registers these tags with the key for invalidation.
	Tags []string `json:"tags,omitempty"`

	// PageType selects the TTL (cachepolicy.Policy.TTLFor).
	PageType cachepolicy.PageType `json:"page_type"`

	// Version is the tag version observed when the licence was granted.
	Version Version `json:"version"`

	// ExpiresAt is the licence's lease expiry (UTC). A zero time or a time not
	// strictly after now means the licence has expired and the write is
	// discarded (过期许可丢弃).
	ExpiresAt time.Time `json:"expires_at"`
}

// RenderOnly is shared by the issuer, both read paths and the write recheck.
func (l License) RenderOnly(policy cachepolicy.Policy) bool {
	return policy.RenderOnly(l.Req) || strings.TrimSpace(l.Domain) == "" || pagekey.RandomOrder(l.Query, l.AllowedKeys)
}

// TemplateKey binds the rendered head to both cache paths without changing
// the legacy key of pages that do not use the SEO projection.
func (l License) TemplateKey() string {
	key := pagekey.TemplateKeyComponent(l.TemplatePack, l.HTMLDir, l.AdsVariant)
	if l.SEOVariant != "" {
		key += "#seo=" + l.SEOVariant
	}
	return key
}

// Request is the server-side view of POST /internal/v1/pages/cache: the
// licence plus the render it produced. Nothing in it is trusted as-is.
type Request struct {
	License     License
	Body        []byte
	ContentType string
	// Status is the rendered HTTP status; only 200 is cacheable.
	Status int
	// Cacheable mirrors v11's cacheable!==false guard: a render that declared
	// itself non-cacheable is returned but never written (cache.md §2 #9).
	Cacheable bool
}

// Payload is the cache value written under the derived key, mirroring v11's
// {body, response_type} (cache.md §4).
type Payload struct {
	Body         []byte
	ResponseType string
	// Tags are the cache tags to register alongside the key (cache.md §5:
	// domain:{domain} is always included, plus the licensed content tags).
	Tags []string
}

// Reason is the write decision, reported in Outcome so the HTTP layer can
// distinguish a persisted cache entry from a discarded or failed write while
// still returning the generated response.
type Reason string

const (
	ReasonWritten          Reason = "written"
	ReasonNon200           Reason = "non_200"
	ReasonNotCacheable     Reason = "not_cacheable"
	ReasonBypass           Reason = "bypass"
	ReasonDisabled         Reason = "cache_disabled"
	ReasonNotShared        Reason = "not_shared"
	ReasonTooLarge         Reason = "response_too_large"
	ReasonLicenseExpired   Reason = "license_expired"
	ReasonStateUnavailable Reason = "state_unavailable"
	ReasonOffline          Reason = "offline"
	ReasonVersionStale     Reason = "version_stale"
	ReasonInvalidDomain    Reason = "invalid_domain"
	ReasonStoreFailure     Reason = "store_failure"
	ReasonStoreSkipped     Reason = "store_skipped"
)

// Outcome is what Write always returns — the generated response, verbatim,
// together with whether the cache entry was actually persisted and why.
//
// It deliberately carries no error: a failed backfill must not fail the
// already rendered response (回填失败不影响已生成响应). The HTTP layer replays
// Body with ContentType regardless of Reason; Reason is for audit/observability
// only.
type Outcome struct {
	Body        []byte
	ContentType string
	Written     bool
	Reason      Reason
}

// State is the server's authoritative re-check of a licensed page at write
// time.
type State struct {
	// Version is the current tag version. A licence whose version is lower is
	// stale and discarded.
	Version Version
	// Online reports whether the licensed site/content is still published.
	// false means the licence is offline (下架) and must be discarded.
	Online bool
}

// StateChecker is the authoritative-state boundary the server consults before
// writing. It re-checks the tag version and the published state so the server
// never trusts the licence's own copy of either. A production adapter is
// backed by the content/site service and the tag-version ledger.
type StateChecker interface {
	Check(ctx context.Context, lic License) (State, error)
}

// Store is the persistence boundary. Put is a compare-and-set on the version:
// it writes only when the key is absent or the currently stored version is
// strictly lower than version, and returns written=true only when it actually
// persisted. This is what makes a delayed old-version backfill unable to
// overwrite a newer render (旧版本回填不覆盖新版). The adapter owns the atomic
// compare-and-set (e.g. a Valkey Lua script).
type Store interface {
	Put(ctx context.Context, key string, version Version, payload Payload, ttl time.Duration) (written bool, err error)
}

// Service re-checks and writes page-cache entries.
type Service struct {
	policy       cachepolicy.Policy
	store        Store
	state        StateChecker
	now          func() time.Time
	maxBodyBytes int
}

// Config wires a Service. Policy, Store and State are the three boundaries;
// Now and MaxBodyBytes default to time.Now and DefaultMaxBodyBytes.
type Config struct {
	Policy       cachepolicy.Policy
	Store        Store
	State        StateChecker
	Now          func() time.Time
	MaxBodyBytes int
}

// New returns a Service. A nil Now or a non-positive MaxBodyBytes resolve to
// their defaults.
func New(cfg Config) *Service {
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxBodyBytes
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		policy:       cfg.Policy,
		store:        cfg.Store,
		state:        cfg.State,
		now:          now,
		maxBodyBytes: maxBody,
	}
}

// Write re-checks the licence and writes the render. It always returns the
// generated response in Outcome; it never returns an error, so a discarded or
// failed write cannot be surfaced as a 500 by the caller.
func (s *Service) Write(ctx context.Context, req Request) Outcome {
	out := Outcome{Body: req.Body, ContentType: req.ContentType, Reason: ReasonWritten}

	// 1. Only a 200 response is cached (cache.md §6).
	if req.Status != statusOK {
		out.Reason = ReasonNon200
		return out
	}
	// 2. cacheable !== false (access-password detail pages etc.).
	if !req.Cacheable {
		out.Reason = ReasonNotCacheable
		return out
	}
	// 3. Eligibility re-check, re-derived from cachepolicy (preview/popedom
	// bypass, master switch, shared flag) — never taken from the caller.
	if strings.TrimSpace(req.License.Domain) == "" {
		out.Reason = ReasonInvalidDomain
		return out
	}
	if req.License.RenderOnly(s.policy) {
		out.Reason = ReasonBypass
		return out
	}
	// cachepolicy.Policy exposes Shared but not Enabled; a guest request is
	// shared exactly when the master switch is on, so this is the public way
	// to read the switch without trusting the caller.
	if !s.policy.Shared(cachepolicy.Request{}) {
		out.Reason = ReasonDisabled
		return out
	}
	if !s.policy.Shared(req.License.Req) {
		out.Reason = ReasonNotShared
		return out
	}
	// 4. Response-size ceiling.
	if len(req.Body) > s.maxBodyBytes {
		out.Reason = ReasonTooLarge
		return out
	}
	// 5. Licence expiry.
	if !req.License.ExpiresAt.After(s.now()) {
		out.Reason = ReasonLicenseExpired
		return out
	}
	// 6. Server re-check of tag version and published state.
	if s.state == nil {
		out.Reason = ReasonStateUnavailable
		return out
	}
	state, err := s.state.Check(ctx, req.License)
	if err != nil {
		out.Reason = ReasonStateUnavailable
		return out
	}
	if !state.Online {
		out.Reason = ReasonOffline
		return out
	}
	// A licence is only valid for the exact tag version the server currently
	// holds: an older version is a stale backfill, and a future version is a
	// forged/mismatched licence. Both are version mismatches and must be
	// discarded without touching the cache key.
	if req.License.Version != state.Version {
		out.Reason = ReasonVersionStale
		return out
	}
	// 7. Derive the cache key from the trusted licence fields. The caller has
	// no key input, so it can never choose an arbitrary key; a non-whitelisted
	// query key or a forged Host never enters the key (pagekey).
	templateKey := req.License.TemplateKey()
	key, err := pagekey.KeyFromDomain(req.License.Domain, req.License.Lang, req.License.Route, req.License.Query, req.License.AllowedKeys, req.License.Req.Authenticated, templateKey)
	if err != nil {
		out.Reason = ReasonInvalidDomain
		return out
	}
	// 8. Conditional write (compare-and-set on version).
	if s.store == nil {
		out.Reason = ReasonStoreFailure
		return out
	}
	ttl := time.Duration(s.policy.TTLFor(req.License.PageType)) * time.Second
	payload := Payload{
		Body:         req.Body,
		ResponseType: responseType(req.ContentType),
		Tags:         pageTags(req.License.Domain, req.License.Tags),
	}
	written, err := s.store.Put(ctx, key, req.License.Version, payload, ttl)
	if err != nil {
		out.Reason = ReasonStoreFailure
		return out
	}
	if !written {
		out.Reason = ReasonStoreSkipped
		return out
	}
	out.Written = true
	return out
}

// pageTags returns the cache tags registered with a page write: the mandatory
// domain tag (cache.md §5: every successful put tags domain:{domain}) followed
// by the unique non-empty licensed tags in order. The caller cannot omit the
// domain tag.
func pageTags(domain string, extra []string) []string {
	tags := make([]string, 0, len(extra)+1)
	seen := make(map[string]bool, len(extra)+1)
	add := func(tag string) {
		if tag == "" || seen[tag] {
			return
		}
		seen[tag] = true
		tags = append(tags, tag)
	}
	add("domain:" + domain)
	for _, tag := range extra {
		add(tag)
	}
	return tags
}

// responseType maps a Content-Type to v11's response_type (json|html),
// mirroring the {body, response_type} cache value: anything JSON-flavoured is
// "json", everything else is replayed as "html" (cache.md §4).
func responseType(contentType string) string {
	if strings.Contains(strings.ToLower(contentType), "json") {
		return ResponseTypeJSON
	}
	return ResponseTypeHTML
}
