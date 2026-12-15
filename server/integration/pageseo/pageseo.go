// Package pageseo is the D05 integration slice for canonical/sitemap address
// consistency (docs/reference/domains/05-ssr.md G6: 「sitemap 地址一致性」).
//
// It composes the existing ssr packages — seo (canonical/mobile domain
// resolution) and sitemap (object keys, shard buffer) — into the single
// orchestration v11 reaches by having SitemapBuildService::pageUrl() and
// SeoMetaService::canonicalUrl() both read the same
// DomainResolver::canonicalDomain()/canonicalScheme() and the same
// UrlRuleService::build() path (v11
// tests/Feature/Seo/UrlRuleAddressConsistencyHttpTest.php: 同一条内容，地址
// 逐字相等). This slice owns only that consistency anchor — one canonical
// domain, one scheme, one content path ⇒ one absolute address for both the
// sitemap <loc> and the SEO canonical — so a divergence is structurally
// impossible rather than merely "both happen to match a literal".
//
// Out of scope here and left to later wiring (待联调):
//
//   - the url_rule content-path builder (UrlRuleService::build /
//     buildFromResolved): callers hand an already-built content path here;
//   - the install_dir prefix (v11 InstallDir::prefix): the caller applies it
//     to the path, exactly once, before handing it to this slice;
//   - DomainResolver's whitelist load and canonicalScheme()/bestEffortScheme()
//     resolution: rows/scheme are supplied by the integrator;
//   - the per-domain build orchestrator (type/topic dangling-bind skip, mobile
//     exclusion, manifest/index rendering and stale-shard cleanup) — this
//     slice covers only the bind_type=site canonical scope, which is the
//     address every sitemap <loc> and every canonical share.
package pageseo

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemap"
)

// Address is the shared absolute-address builder. Both v11 call sites — the
// sitemap <loc> generation and the SEO canonical — must render the SAME value
// for the same content; collapsing them onto one builder makes divergence
// structurally impossible.
type Address struct {
	scheme string
	domain string
}

// NewAddress resolves the canonical domain once via seo.CanonicalDomain and
// pairs it with the caller-resolved canonical scheme.
//
//   - rows: the normalized status=1 domain whitelist in stored order;
//   - mainDomain: the normalized site.url host, used only as the default-site
//     fallback when no bind_type=site row exists;
//   - scheme: v11 DomainResolver::canonicalScheme(), already resolved by the
//     integrator. "" means "protocol untrusted" — every URL then degrades to
//     "" (v11's null return), never a guessed address;
//   - siteID: v11's ?int $siteId. nil = default site (first bind_type=site
//     row, fallback to mainDomain); non-nil = concrete site (first
//     bind_type=site row whose bind_id equals siteID, NO fallback).
func NewAddress(rows []seo.DomainRow, mainDomain, scheme string, siteID *int64) Address {
	return Address{scheme: scheme, domain: seo.CanonicalDomain(rows, mainDomain, siteID)}
}

// Domain returns the resolved canonical domain ("" = none resolved).
func (a Address) Domain() string { return a.domain }

// CanonicalURL renders the SEO canonical absolute URL for a content path that
// has already been produced by the shared url_rule builder. It returns "" when
// the scheme or domain is untrusted/unavailable, mirroring v11's "no
// canonical" degradation.
func (a Address) CanonicalURL(path string) string { return a.url(path) }

// SitemapURL renders the sitemap <loc> for the same content path. It is
// CanonicalURL by construction — the G6 guarantee that sitemap and canonical
// emit the identical address for the same content.
func (a Address) SitemapURL(path string) string { return a.url(path) }

// SitemapIndexPath returns the object-storage key path
// "sitemaps/{domain}/sitemap-index.xml" keyed by the canonical domain — the
// single convention shared by the robots.txt "Sitemap:" line and the sitemap
// index object (v11 RobotsService::sitemapIndexUrl + SitemapObjectKeys::
// indexKey).
func (a Address) SitemapIndexPath() string { return sitemap.IndexKey(a.domain) }

// SitemapIndexURL returns the public absolute URL of the sitemap index
// ({publicBaseUrl}/sitemaps/{domain}/sitemap-index.xml), or "" when the
// object-storage public base URL or the canonical domain is unset.
func (a Address) SitemapIndexURL(diskURL string) string {
	base := sitemap.PublicBaseURL(diskURL)
	if base == "" || a.domain == "" {
		return ""
	}
	return base + "/" + sitemap.IndexKey(a.domain)
}

func (a Address) url(path string) string {
	if a.scheme == "" || a.domain == "" {
		return ""
	}
	return a.scheme + "://" + a.domain + path
}
