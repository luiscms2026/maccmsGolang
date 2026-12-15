// Package domains implements the D05 multi-domain resolution slice, focused
// on the "main domain vs mobile domain" selection: given a raw request Host,
// it resolves the effective domain context — whether the Host hit the
// `domain` table whitelist (a main-site, mobile/WAP, type or topic binding)
// or fell back to the configured main site domain.
//
// It mirrors v11's app/common/service/DomainResolver::resolve() (阶段 14
// 计划任务包 14A, v11 取舍 3「Host 头不可信」). The core rules are:
//
//   - the raw Host is only ever used as a one-shot, in-memory lookup key after
//     normalization; it is never returned, never spliced into a cache key and
//     never matched against in its original form (anti cache-poisoning);
//   - a whitelist hit returns the canonical `domain` column value (the
//     normalized whitelist key), the row's bind_type/bind_id, a derived
//     site_id (only site/mobile bindings point at the site table) and
//     is_mobile (bind_type == mobile);
//   - a miss — or an illegal Host — falls back to the main domain (the
//     normalized host of site.url) with bind_type=site, bind_id/site_id nil,
//     is_mobile=false, matched=false. A fallback is never a rejection: the
//     whitelist is not an access-control boundary in v11.
//
// The package is split into a pure, stateless core (Normalize, MainDomain,
// Select) that carries no database, cache, config or HTTP dependency, and a
// thin DomainResolver that wires two provider interfaces so the integrator can
// back it with the Valkey-cached `domain` whitelist and the ConfigService
// site.url value. Canonical/mobile domain selection for SEO (which needs the
// ordered whitelist, not a lookup map) lives in the sibling seo package.
package domains

import (
	"context"
	"net/url"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

// DomainContext is the resolved domain context produced by DomainResolver,
// mirroring v11 DomainResolver::resolve()'s return array:
//
//	{domain, bind_type, bind_id, site_id, is_mobile, matched}
//
// Domain is always a whitelist or configuration value — never the raw request
// Host. BindID is nil when the row targets no concrete object; SiteID is the
// bind_id when (and only when) bind_type is site/mobile, else nil.
type DomainContext struct {
	Domain   string
	BindType string
	BindID   *int64
	SiteID   *int64
	IsMobile bool
	Matched  bool
}

// WhitelistProvider is the dependency boundary for the `domain` table's
// enabled (status=1) rows, keyed by their normalized domain. It mirrors v11
// DomainResolver::loadWhitelist(): one whole-whitelist cache entry, not one
// cache key per requested Host (anti cache-key inflation).
//
// A production adapter owns the Valkey→MySQL→empty degradation documented in
// DomainResolver.php「Valkey 降级语义」: it should never turn an unavailable
// backend into a hard error, but return the best available whitelist — empty
// when both backends fail, which makes Resolve fall back to the main domain.
type WhitelistProvider interface {
	// Whitelist returns all enabled domain rows keyed by normalized domain.
	// The key is authoritative: it is the normalized `domain` column value.
	Whitelist(ctx context.Context) (map[string]seo.DomainRow, error)
}

// MainDomainProvider is the dependency boundary for the main site domain: the
// normalized host of ConfigService site.url. An empty string (no error) means
// site.url is unset or unparseable — the fallback context then has an empty
// Domain, exactly like v11's mainDomain() returning null.
type MainDomainProvider interface {
	MainDomain(ctx context.Context) (string, error)
}

// DomainResolver resolves raw request Hosts to a trusted DomainContext.
type DomainResolver struct {
	whitelist  WhitelistProvider
	mainDomain MainDomainProvider
}

// NewDomainResolver returns a DomainResolver. A nil provider is treated as an
// always-empty whitelist / always-unset main domain, which is safe: every
// request then resolves to the empty-domain fallback.
func NewDomainResolver(whitelist WhitelistProvider, mainDomain MainDomainProvider) *DomainResolver {
	return &DomainResolver{whitelist: whitelist, mainDomain: mainDomain}
}

// Resolve resolves a raw request Host. It is the Go port of v11
// DomainResolver::resolve().
//
//   - an illegal Host short-circuits to the fallback without ever loading the
//     whitelist (v11 does the same: normalize() === null skips loadWhitelist);
//   - a whitelist-provider error degrades to an empty whitelist — the fallback
//     path — never a hard error (anti-fragility: an unavailable Valkey/MySQL
//     must not 5xx every read-only request);
//   - a main-domain-provider error is returned, since the main domain is the
//     essential fallback value and cannot be fabricated.
func (r *DomainResolver) Resolve(ctx context.Context, rawHost string) (DomainContext, error) {
	normalized, ok := Normalize(rawHost)

	if ok && r.whitelist != nil {
		whitelist, err := r.whitelist.Whitelist(ctx)
		if err != nil {
			whitelist = nil // degrade to "no rows registered": fall back to main domain
		}
		if row, hit := whitelist[normalized]; hit {
			return resolveHit(normalized, row), nil
		}
	}

	if r.mainDomain == nil {
		return resolveFallback(""), nil
	}
	mainDomain, err := r.mainDomain.MainDomain(ctx)
	if err != nil {
		return DomainContext{}, err
	}
	return resolveFallback(mainDomain), nil
}

// Select is the pure, stateless selection core: it resolves an already
// normalized host against the whitelist and returns the hit or the main-domain
// fallback. It is exported so callers that already hold the normalized host
// and the whitelist (for example a cache-key builder) can reuse it without a
// DomainResolver instance.
//
// normalized is expected to be the output of Normalize; an empty string is
// treated as "illegal Host" and resolves straight to the fallback. mainDomain
// is the normalized site.url host (possibly empty).
func Select(whitelist map[string]seo.DomainRow, mainDomain, normalized string) DomainContext {
	if normalized != "" {
		if row, hit := whitelist[normalized]; hit {
			return resolveHit(normalized, row)
		}
	}
	return resolveFallback(mainDomain)
}

// MainDomain mirrors v11 DomainResolver::mainDomain(): it parses the host out
// of site.url (ConfigService site scope `url` key) and normalizes it. ok is
// false — meaning "no main domain configured" — when site.url is empty or its
// host cannot be parsed/normalized.
//
// This is a pure helper; a MainDomainProvider adapter uses it to turn the
// configured site.url string into the normalized value Resolve falls back to.
func MainDomain(siteURL string) (string, bool) {
	if siteURL == "" {
		return "", false
	}
	u, err := url.Parse(siteURL)
	if err != nil {
		return "", false
	}
	host := u.Hostname()
	if host == "" {
		return "", false
	}
	return Normalize(host)
}

// resolveHit builds the matched context. The returned Domain is the normalized
// whitelist key (never the raw Host), mirroring v11's `$safe[$domain] =
// ... + ['domain' => $domain]`: the key is authoritative even if a cached row
// carried a mismatched domain column.
func resolveHit(domain string, row seo.DomainRow) DomainContext {
	bindType := row.BindType
	if bindType == "" {
		// WHITELIST_ROW_SAFE_DEFAULTS: a cached row missing bind_type is treated
		// as the most conservative value, site — never mobile.
		bindType = seo.BindTypeSite
	}
	return DomainContext{
		Domain:   domain,
		BindType: bindType,
		BindID:   row.BindID,
		SiteID:   siteIDFromBind(bindType, row.BindID),
		IsMobile: bindType == seo.BindTypeMobile,
		Matched:  true,
	}
}

// resolveFallback builds the "未命中白名单" context, identical to v11's
// fallback branch.
func resolveFallback(mainDomain string) DomainContext {
	return DomainContext{
		Domain:   mainDomain,
		BindType: seo.BindTypeSite,
		Matched:  false,
	}
}

// siteIDFromBind mirrors v11 DomainResolver::siteIdFromBind(): only site and
// mobile bindings point bind_id at the site table; type/topic bindings point
// at type/topic tables and must never leak their id into site_id.
func siteIDFromBind(bindType string, bindID *int64) *int64 {
	if bindType == seo.BindTypeSite || bindType == seo.BindTypeMobile {
		return bindID
	}
	return nil
}
