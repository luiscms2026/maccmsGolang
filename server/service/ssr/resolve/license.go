package resolve

import (
	"context"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
)

// VersionSource reads the current content tag version. It is the dependency
// boundary between the resolve licence (grant side) and the cachewrite state
// re-check (write side): both observe the SAME monotonic version so a stale
// backfill carrying an old version is discarded at write time.
//
// A production adapter is backed by a Valkey counter (SETNX 1 + INCR on
// content invalidation); a nil VersionSource means "no cache version source
// configured" and the issuer refuses to grant any licence.
type VersionSource interface {
	Current(ctx context.Context) (cachewrite.Version, error)
}

// LicenseConfig wires a LicenseIssuer. It holds only the cache-key and lease
// dimensions the resolve side must stamp onto a licence; the cachewrite
// service re-checks every one of them before writing.
type LicenseConfig struct {
	// AllowedKeys is the query-key whitelist that survives into the cache key
	// (pagekey.NormalizeQuery drops everything else). Empty means no query key
	// is cache-significant.
	AllowedKeys []string
	// HTMLDir and AdsVariant fold into the sixth template key component.
	HTMLDir    string
	AdsVariant string
	// TTL is the short-lived lease the licence grants. A zero TTL resolves to
	// defaultLicenseTTL.
	TTL time.Duration
	// PopedomFilter mirrors content_list.popedom_filter; it is stamped onto
	// the licence's Req so the write-side eligibility re-check re-derives the
	// bypass rules from the same inputs resolve saw.
	PopedomFilter bool
	// Now is the clock used for the lease expiry; nil means time.Now.
	Now func() time.Time
}

// queryToAny maps the HTTP query (map[string][]string) to the licence's
// map[string]any query form, taking the last value for a repeated key
// (PHP's $_GET scalar semantics). Only whitelisted keys survive into the
// cache key — the pagekey.NormalizeQuery step drops everything else.
func queryToAny(q map[string][]string) map[string]any {
	if len(q) == 0 {
		return nil
	}
	out := make(map[string]any, len(q))
	for k, vals := range q {
		if len(vals) == 0 {
			continue
		}
		out[k] = vals[len(vals)-1]
	}
	return out
}

// normalizeV10Query applies v11 ContentListQuery::normalizeV10ListParams to the
// licence query before it is stamped: a v10 `order` of asc/desc is the sort
// direction (→ `sort`), and a v10 `by` value is the order field (→ `order`).
// Without this, /actor?by=id would cache under the same key as /actor (the
// `by` key is dropped from the whitelist) while its canonical is /actor?order=id.
func normalizeV10Query(q map[string][]string) map[string][]string {
	out := make(map[string][]string, len(q)+1)
	for k, vs := range q {
		out[k] = append([]string(nil), vs...)
	}
	if vs, ok := out["order"]; ok && len(vs) > 0 {
		orderRaw := strings.ToLower(strings.TrimSpace(vs[len(vs)-1]))
		if orderRaw == "asc" || orderRaw == "desc" {
			if _, has := out["sort"]; !has {
				out["sort"] = []string{orderRaw}
			}
			delete(out, "order")
		}
	}
	if vs, ok := out["by"]; ok && len(vs) > 0 {
		if by := strings.TrimSpace(vs[len(vs)-1]); by != "" {
			out["order"] = []string{strings.ToLower(by)}
		}
		delete(out, "by")
	}
	return out
}

// defaultLicenseTTL is the short lease granted to a rendered miss. It is long
// enough for the SSR to render and echo the licence back, and short enough
// that a licence held by a stalled renderer expires before it can backfill a
// page long after the content changed.
const defaultLicenseTTL = 30 * time.Second

// LicenseIssuer grants the optional short-lived cache licence that the resolve
// endpoint returns alongside a miss. It never trusts the caller: the licence's
// Req is derived here (the wire contract does not yet carry user/preview
// context, so it is the guest/no-preview state), and the version is read from
// the VersionSource — not from any client input.
//
// A nil *LicenseIssuer (or a nil VersionSource) means "no cache configured":
// Issue returns nil and the resolve response carries no licence, exactly the
// F00 「不发放缓存许可」 behaviour.
type LicenseIssuer struct {
	policy        cachepolicy.Policy
	version       VersionSource
	allowedKeys   []string
	htmlDir       string
	adsVariant    string
	ttl           time.Duration
	popedomFilter bool
	now           func() time.Time
}

// NewLicenseIssuer returns a LicenseIssuer over the given policy and version
// source. cfg fills in the remaining lease/key dimensions.
func NewLicenseIssuer(policy cachepolicy.Policy, version VersionSource, cfg LicenseConfig) *LicenseIssuer {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = defaultLicenseTTL
	}
	return &LicenseIssuer{
		policy:        policy,
		version:       version,
		allowedKeys:   cfg.AllowedKeys,
		htmlDir:       cfg.HTMLDir,
		adsVariant:    cfg.AdsVariant,
		ttl:           ttl,
		popedomFilter: cfg.PopedomFilter,
		now:           now,
	}
}

// Issue returns the cache licence for a rendered miss, or nil when the page
// must not be written to the shared cache (cache disabled, a preview/popedom
// bypass, no site/domain, or the version source is unavailable). A version
// read failure is a best-effort degradation: it yields no licence but never
// fails the already-resolved page.
func (l *LicenseIssuer) Issue(ctx context.Context, site *Site, lang, routePath string, req Request, pageType cachepolicy.PageType, tags []string) *cachewrite.License {
	if l == nil || site == nil || site.Domain == "" {
		return nil
	}
	cacheReq := cachepolicy.Request{PopedomFilter: l.popedomFilter, Authenticated: req.MemberToken != ""}
	if l.policy.RenderOnly(cacheReq) || !l.policy.Shared(cacheReq) {
		return nil
	}
	if l.version == nil {
		return nil
	}
	version, err := l.version.Current(ctx)
	if err != nil {
		return nil
	}
	return &cachewrite.License{
		Domain:       site.Domain,
		Lang:         lang,
		Route:        routePath,
		Query:        queryToAny(normalizeV10Query(req.Query)),
		AllowedKeys:  l.allowedKeys,
		TemplatePack: site.Template,
		HTMLDir:      l.htmlDir,
		AdsVariant:   l.adsVariant,
		Req:          cacheReq,
		Tags:         tags,
		PageType:     pageType,
		Version:      version,
		ExpiresAt:    l.now().Add(l.ttl),
	}
}
