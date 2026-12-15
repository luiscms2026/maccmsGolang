// Package robots implements the per-domain robots.txt rendering slice (D05).
//
// It mirrors v11's app/common/service/seo/RobotsService (阶段 14「SEO、
// 静态化、多域名」计划任务包 14C, v11 取舍 5): a multi-domain site must not
// share a single robots.txt, otherwise domains that should not be indexed get
// published together. The output differs by the resolved domain's bind_type:
//
//   - site/type/topic/mobile all render "Allow: /" — the mobile domain must
//     remain crawlable, otherwise the alternate/canonical cross-links that
//     SeoMetaService emits for duplicate-content handling become invisible to
//     search engines (independent-review round 1 P1 rework);
//   - the only per-domain difference is the "Sitemap:" line: every non-mobile
//     bind_type points at its own sitemap index, and bind_type=mobile emits no
//     "Sitemap:" line at all.
//
// Render deliberately does not read the HTTP Host header: its input is the
// DomainContext already resolved by the upstream DomainResolver (not yet
// ported to Go), so a spoofed Host can only ever produce one of the two
// trusted results (whitelist hit / fallback to the main domain). The only
// other input is the sitemap object-storage public base URL, supplied through
// a small dependency boundary so this package stays free of any database,
// cache, config-store or HTTP dependency.
package robots

import (
	"context"
	"strings"
)

// BindType enumerates the domain bind types stored in the domain.bind_type
// column (v11 DomainService ALLOWED_KEYS: site|type|topic|mobile).
type BindType string

const (
	BindTypeSite   BindType = "site"
	BindTypeType   BindType = "type"
	BindTypeTopic  BindType = "topic"
	BindTypeMobile BindType = "mobile"
)

// DomainContext is the resolved domain context produced by DomainResolver
// (upstream, not yet implemented in Go). Render trusts this already-resolved
// value and never re-parses a Host header.
//
// The Go DomainContext is defined here for now so this package can build
// against a contract before DomainResolver lands; the integrator wiring
// DomainResolver should move (or alias) this type to a shared ssr package.
type DomainContext struct {
	Domain   string
	BindType BindType
	BindID   *int64
	SiteID   *int64
	IsMobile bool
	Matched  bool
}

// BaseURLProvider is the dependency boundary for the sitemap object storage's
// public read base URL. It mirrors SitemapObjectKeys::publicBaseUrl(): the
// filesystem.default disk's `url`, trailing slashes trimmed, and the empty
// string when not configured. An empty result means "no Sitemap: line can be
// produced" — Render degrades to the four fixed lines, it does not error.
//
// The integrator wires this to the equivalent of the filesystem config source
// (pending the Go ConfigService/SitemapObjectKeys port).
type BaseURLProvider interface {
	PublicBaseURL(ctx context.Context) (string, error)
}

// Service renders robots.txt for a resolved domain context.
type Service struct {
	baseURL BaseURLProvider
}

// New returns a Service. baseURL may be nil, which is treated exactly like an
// unconfigured sitemap base URL: the "Sitemap:" line is omitted.
func New(baseURL BaseURLProvider) *Service {
	return &Service{baseURL: baseURL}
}

// Render returns the robots.txt body for the resolved domain context.
//
// The fixed lines are identical for every domain:
//
//	User-agent: *
//	Allow: /
//	Disallow: /admin/
//	Disallow: /api/
//
// For any bind_type other than mobile, a trailing blank line and
// "Sitemap: {base}/sitemaps/{domain}/sitemap-index.xml" are appended when
// both the domain and the sitemap base URL are non-empty. The mobile domain
// never gets a Sitemap: line. The body is always newline-terminated.
//
// A non-nil error is returned only when the BaseURLProvider lookup fails;
// that is surfaced rather than silently degrading, so the caller can decide
// how to serve a robots.txt whose Sitemap line could not be resolved.
func (s *Service) Render(ctx context.Context, dc DomainContext) (string, error) {
	lines := []string{
		"User-agent: *",
		"Allow: /",
		"Disallow: /admin/",
		"Disallow: /api/",
	}

	if dc.BindType != BindTypeMobile {
		url, err := s.sitemapIndexURL(ctx, dc.Domain)
		if err != nil {
			return "", err
		}
		if url != "" {
			lines = append(lines, "", "Sitemap: "+url)
		}
	}

	return strings.Join(lines, "\n") + "\n", nil
}

// sitemapIndexURL mirrors RobotsService::sitemapIndexUrl(): nil/empty domain
// or an unconfigured sitemap base URL both yield "", signalling "no Sitemap
// line". The domain is trusted to be a DomainResolver-normalized value
// ([a-z0-9.-]), safe to splice into the object key path.
func (s *Service) sitemapIndexURL(ctx context.Context, domain string) (string, error) {
	if domain == "" || s.baseURL == nil {
		return "", nil
	}

	base, err := s.baseURL.PublicBaseURL(ctx)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", nil
	}

	return base + "/sitemaps/" + domain + "/sitemap-index.xml", nil
}
