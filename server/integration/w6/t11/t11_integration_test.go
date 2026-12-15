// Package t11 is the wave-6 cross-package integration test for the read-only
// module server/integration/pageseo (05 SSR/SEO domain, canonical ↔ sitemap
// address consistency). It treats pageseo strictly as a black box — only its
// exported API is used — and wires it to the real service/ssr packages the way
// the v11 orchestrator does:
//
//	raw Host ──domains.Normalize/Resolve──▶ trusted DomainContext
//	DomainContext.SiteID ──seo.CanonicalDomain──▶ canonical domain
//	canonical domain + scheme ──pageseo.NewAddress──▶ canonical/sitemap URL
//	pageseo.SitemapURL ──sitemap.ShardBuffer──▶ <loc> 分片
//	canonical domain ──robots.Service──▶ robots.txt `Sitemap:` 行
//
// The point of this test is the cross-module invariant that pageseo's own
// white-box tests (same package, hand-built []seo.DomainRow) cannot observe:
// whatever domain the real resolver produces for a Host, the sitemap <loc>,
// the SEO canonical and the robots `Sitemap:` line must all converge on that
// same canonical domain and address.
//
// It deliberately does NOT re-test the white-box behaviors already covered by
// pageseo/pageseo_test.go (byte-identical canonical/sitemap for hand-built
// rows, direct mobile/canonical selection, direct scheme degradation). It only
// asserts what an outside module can observe across the package boundary.
package t11

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/pageseo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/robots"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemap"
)

// ——— 合成夹具 ————————————————————————————————————————————————————————————

func int64Ptr(v int64) *int64 { return &v }

// whitelist models one synthetic domain whitelist (status=1 rows in stored
// order). It provides both views the real v11 resolver exposes:
//
//   - rows: the ordered []seo.DomainRow for canonical/mobile selection
//     (seo.CanonicalDomain / seo.MobileDomain iterate in stored order, first
//     hit wins);
//   - byDomain: the map keyed by normalized domain for per-Host lookup
//     (domains.WhitelistProvider).
type whitelist struct {
	rows     []seo.DomainRow
	byDomain map[string]seo.DomainRow
}

func newWhitelist(rows []seo.DomainRow) *whitelist {
	m := make(map[string]seo.DomainRow, len(rows))
	for _, r := range rows {
		m[r.Domain] = r
	}
	return &whitelist{rows: rows, byDomain: m}
}

// Whitelist implements domains.WhitelistProvider.
func (w *whitelist) Whitelist(context.Context) (map[string]seo.DomainRow, error) {
	return w.byDomain, nil
}

// mainDomain is a synthetic domains.MainDomainProvider backed by a fixed value
// (the normalized host of site.url).
type mainDomain string

func (m mainDomain) MainDomain(context.Context) (string, error) { return string(m), nil }

// sink is an in-memory sitemap.Sink recording written objects in order,
// standing in for the object-storage default disk without touching filesystem
// or network. All data is synthetic.
type sink struct {
	objects map[string][]byte
	order   []string
}

func newSink() *sink { return &sink{objects: map[string][]byte{}} }

func (s *sink) Write(_ context.Context, key string, data []byte) error {
	if _, ok := s.objects[key]; !ok {
		s.order = append(s.order, key)
	}
	s.objects[key] = append([]byte(nil), data...)
	return nil
}

// baseURL is a synthetic robots.BaseURLProvider returning a fixed public base
// URL for the sitemap object storage.
type baseURL string

func (b baseURL) PublicBaseURL(context.Context) (string, error) { return string(b), nil }

// ——— 合成白名单与主域 ————————————————————————————————————————————————————

// canonicalWhitelist is the synthetic whitelist shared by the tests. Stored
// order is load-bearing: main.example is the default site, m.example the WAP
// variant, site-a.example a concrete site (bind_id=7).
func canonicalWhitelist() []seo.DomainRow {
	return []seo.DomainRow{
		{Domain: "main.example", BindType: seo.BindTypeSite},
		{Domain: "m.example", BindType: seo.BindTypeMobile},
		{Domain: "site-a.example", BindType: seo.BindTypeSite, BindID: int64Ptr(7)},
	}
}

// robotsContext maps a domains.DomainContext (from the real resolver) to the
// robots.DomainContext contract robots.Service.Render consumes. This is the one
// piece of glue the v11 integrator owns — the R04 note that the two
// DomainContext types must converge; it maps fields, it invents no rules.
func robotsContext(dc domains.DomainContext) robots.DomainContext {
	return robots.DomainContext{
		Domain:   dc.Domain,
		BindType: robots.BindType(dc.BindType),
		BindID:   dc.BindID,
		SiteID:   dc.SiteID,
		IsMobile: dc.IsMobile,
		Matched:  dc.Matched,
	}
}

// ——— 跨模块主循环：解析 Host → canonical → sitemap/robots 三者收敛 ———————

// TestResolvedHostFeedsCanonicalSitemapConsistently is the core cross-module
// acceptance: a raw Host resolves through the real DomainResolver, the resolved
// canonical domain feeds pageseo, and the sitemap <loc>, the SEO canonical and
// the robots `Sitemap:` line all converge on the same canonical address.
func TestResolvedHostFeedsCanonicalSitemapConsistently(t *testing.T) {
	rows := canonicalWhitelist()
	fx := newWhitelist(rows)
	resolver := domains.NewDomainResolver(fx, mainDomain("main.example"))

	// Raw Host with case/port variation must normalize to the whitelist key.
	dc, err := resolver.Resolve(context.Background(), "MAIN.Example:8080")
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if !dc.Matched || dc.BindType != seo.BindTypeSite || dc.IsMobile {
		t.Fatalf("resolved ctx = %+v, want matched site, not mobile", dc)
	}
	if dc.Domain != "main.example" {
		t.Fatalf("resolved Domain = %q, want main.example", dc.Domain)
	}

	// The canonical domain computed by seo over the ordered rows must agree
	// with the resolver's domain (both read the same synthetic whitelist).
	canonical := seo.CanonicalDomain(rows, "main.example", nil)
	if canonical != dc.Domain {
		t.Fatalf("seo.CanonicalDomain = %q, resolver Domain = %q, want equal", canonical, dc.Domain)
	}

	// scheme is the integrator-resolved canonicalScheme()/bestEffortScheme()
	// (still pending in pageseo; supplied here). The invariant under test: one
	// domain + one scheme ⇒ one address for canonical and sitemap alike.
	a := pageseo.NewAddress(rows, "main.example", "https", nil)
	if a.Domain() != dc.Domain {
		t.Fatalf("pageseo.Domain() = %q, want resolver Domain %q", a.Domain(), dc.Domain)
	}

	paths := []string{"/", "/type/drama.html", "/film/42-v2.htm"}
	for _, p := range paths {
		canon := a.CanonicalURL(p)
		loc := a.SitemapURL(p)
		if canon != "https://main.example"+p {
			t.Fatalf("CanonicalURL(%q) = %q, want https://main.example%s", p, canon, p)
		}
		if loc != canon {
			t.Fatalf("SitemapURL(%q) = %q, want canonical %q", p, loc, canon)
		}
		if !strings.Contains(loc, dc.Domain) {
			t.Fatalf("SitemapURL(%q) = %q must carry the canonical domain %q", p, loc, dc.Domain)
		}
	}

	// Build the sitemap through the real ShardBuffer and assert every <loc> is
	// the canonical URL (cross-package, not a re-model).
	snk := newSink()
	buf := sitemap.NewShardBuffer(a.Domain(), sitemap.DefaultChunkURLLimit, sitemap.DefaultChunkByteLimit, snk)
	for _, p := range paths {
		if err := buf.Append(context.Background(), a.SitemapURL(p)); err != nil {
			t.Fatalf("Append(%q): %v", p, err)
		}
	}
	if err := buf.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	shard := string(snk.objects[sitemap.ShardKey(a.Domain(), 1)])
	for _, p := range paths {
		if !strings.Contains(shard, "<loc>"+a.CanonicalURL(p)+"</loc>") {
			t.Fatalf("shard missing <loc>%s</loc>:\n%s", a.CanonicalURL(p), shard)
		}
	}

	// robots `Sitemap:` line must point at the same canonical domain's index.
	robotsSvc := robots.New(baseURL(sitemap.PublicBaseURL("https://static.example/")))
	body, err := robotsSvc.Render(context.Background(), robotsContext(dc))
	if err != nil {
		t.Fatalf("robots Render: %v", err)
	}
	wantLine := "Sitemap: " + a.SitemapIndexURL("https://static.example/")
	if !strings.Contains(body, wantLine) {
		t.Fatalf("robots = %q, want to contain %q", body, wantLine)
	}
}

// TestMobileHostExcludedFromSitemapCanonical verifies the mobile-Host path
// across the boundary: the WAP domain resolves is_mobile, but the canonical
// domain (and therefore every sitemap <loc> and canonical) stays on the main
// site domain, and the mobile robots.txt carries no `Sitemap:` line.
func TestMobileHostExcludedFromSitemapCanonical(t *testing.T) {
	rows := canonicalWhitelist()
	fx := newWhitelist(rows)
	resolver := domains.NewDomainResolver(fx, mainDomain("main.example"))

	dc, err := resolver.Resolve(context.Background(), "m.example")
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if !dc.IsMobile || dc.BindType != seo.BindTypeMobile {
		t.Fatalf("resolved ctx = %+v, want mobile", dc)
	}

	// Canonical domain never falls to the mobile row; mobile only surfaces via
	// seo.MobileDomain (the alternate link), never as the sitemap/canonical host.
	a := pageseo.NewAddress(rows, "main.example", "https", nil)
	if a.Domain() != "main.example" {
		t.Fatalf("pageseo.Domain() = %q, want main.example (never mobile)", a.Domain())
	}
	if got := seo.MobileDomain(rows, nil); got != "m.example" {
		t.Fatalf("seo.MobileDomain = %q, want m.example", got)
	}

	loc := a.SitemapURL("/film/42-v2.htm")
	if strings.Contains(loc, "m.example") {
		t.Fatalf("sitemap URL must not use the mobile domain, got %q", loc)
	}
	if !strings.Contains(loc, "main.example") {
		t.Fatalf("sitemap URL must use the main canonical domain, got %q", loc)
	}

	// Mobile robots: crawlable but no Sitemap line (v11 取舍 7).
	body, err := robots.New(baseURL("https://static.example")).Render(context.Background(), robotsContext(dc))
	if err != nil {
		t.Fatalf("robots Render(mobile): %v", err)
	}
	if strings.Contains(body, "Sitemap:") {
		t.Fatalf("mobile robots must not contain Sitemap:, got %q", body)
	}
	if !strings.Contains(body, "Allow: /") {
		t.Fatalf("mobile robots must stay crawlable, got %q", body)
	}
}

// TestForgedHostFallsBackNeverLeaks verifies the anti-poisoning contract across
// the boundary: a Host outside the whitelist resolves to the main-domain
// fallback (matched=false), and neither the canonical domain nor any address
// ever echoes the forged Host.
func TestForgedHostFallsBackNeverLeaks(t *testing.T) {
	rows := canonicalWhitelist()
	fx := newWhitelist(rows)
	resolver := domains.NewDomainResolver(fx, mainDomain("main.example"))

	dc, err := resolver.Resolve(context.Background(), "evil.example")
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if dc.Matched || dc.Domain != "main.example" || dc.IsMobile {
		t.Fatalf("resolved ctx = %+v, want unmatched fallback to main.example", dc)
	}

	a := pageseo.NewAddress(rows, "main.example", "https", nil)
	if a.Domain() != "main.example" {
		t.Fatalf("pageseo.Domain() = %q, want main.example", a.Domain())
	}
	for _, p := range []string{"/", "/film/42-v2.htm"} {
		if u := a.CanonicalURL(p); strings.Contains(u, "evil.example") {
			t.Fatalf("canonical leaked forged host: %q", u)
		}
		if u := a.SitemapURL(p); strings.Contains(u, "evil.example") {
			t.Fatalf("sitemap leaked forged host: %q", u)
		}
	}
}

// TestConcreteSiteResolutionMatchesCanonicalSiteID verifies the concrete-site
// path: resolving a concrete site's Host yields SiteID = bind_id, and feeding
// that SiteID into pageseo (via seo.CanonicalDomain) reproduces the same domain
// the resolver reported — the v11 canonicalDomain(?int $siteId) flow across two
// packages.
func TestConcreteSiteResolutionMatchesCanonicalSiteID(t *testing.T) {
	rows := canonicalWhitelist()
	fx := newWhitelist(rows)
	resolver := domains.NewDomainResolver(fx, mainDomain("main.example"))

	dc, err := resolver.Resolve(context.Background(), "site-a.example")
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if !dc.Matched || dc.SiteID == nil || *dc.SiteID != 7 {
		t.Fatalf("resolved ctx = %+v, want matched site_id=7", dc)
	}

	// seo.CanonicalDomain with the resolver's SiteID must land on the same
	// domain the resolver reported (no fallback to the first site row).
	canonical := seo.CanonicalDomain(rows, "main.example", dc.SiteID)
	if canonical != "site-a.example" {
		t.Fatalf("seo.CanonicalDomain(site 7) = %q, want site-a.example", canonical)
	}
	if canonical != dc.Domain {
		t.Fatalf("canonical %q != resolver Domain %q", canonical, dc.Domain)
	}

	a := pageseo.NewAddress(rows, "main.example", "https", dc.SiteID)
	if a.Domain() != "site-a.example" {
		t.Fatalf("pageseo.Domain() = %q, want site-a.example", a.Domain())
	}
	if got := a.CanonicalURL("/film/7-v2.htm"); got != "https://site-a.example/film/7-v2.htm" {
		t.Fatalf("CanonicalURL = %q, want https://site-a.example/film/7-v2.htm", got)
	}

	// An unbound concrete site (bind_id absent) resolves nothing: no domain, no
	// address — the resolver and pageseo agree on the empty result.
	unbound := pageseo.NewAddress(rows, "main.example", "https", int64Ptr(99))
	if unbound.Domain() != "" || unbound.SitemapURL("/x") != "" {
		t.Fatalf("unbound site Domain=%q SitemapURL=%q, want empty", unbound.Domain(), unbound.SitemapURL("/x"))
	}
}

// TestMainDomainFromSiteURLFallback verifies the fallback when the whitelist
// has no bind_type=site row: domains.MainDomain(site.url) produces the
// normalized main domain, and pageseo falls back to it (v11 canonicalDomain
// fallback), keeping canonical and sitemap on the same fallback host.
func TestMainDomainFromSiteURLFallback(t *testing.T) {
	// Whitelist with only a mobile row: no site row to win.
	noSite := []seo.DomainRow{{Domain: "m.example", BindType: seo.BindTypeMobile}}
	fx := newWhitelist(noSite)

	// site.url is normalized to the main domain via the real helper.
	main, ok := domains.MainDomain("https://Main.Example/")
	if !ok || main != "main.example" {
		t.Fatalf("MainDomain(site.url) = %q ok=%v, want main.example true", main, ok)
	}

	// Resolver falls back to that normalized main domain (matched=false).
	resolver := domains.NewDomainResolver(fx, mainDomain(main))
	dc, err := resolver.Resolve(context.Background(), "anything.example")
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if dc.Matched || dc.Domain != "main.example" {
		t.Fatalf("resolved ctx = %+v, want fallback to main.example", dc)
	}

	// pageseo with the same (no-site-row) whitelist + fallback main domain.
	a := pageseo.NewAddress(noSite, main, "https", nil)
	if a.Domain() != "main.example" {
		t.Fatalf("pageseo.Domain() = %q, want main.example fallback", a.Domain())
	}
	if got := a.CanonicalURL("/"); got != "https://main.example/" {
		t.Fatalf("CanonicalURL(/) = %q, want https://main.example/", got)
	}
	if got := a.SitemapURL("/"); got != a.CanonicalURL("/") {
		t.Fatalf("SitemapURL(/) = %q, want canonical %q", got, a.CanonicalURL("/"))
	}
}

// TestUntrustedSchemeDegradesUniformly verifies the untrusted-protocol path
// across the boundary: when the integrator supplies an empty scheme, both the
// canonical and sitemap addresses degrade to "" (never a guessed https), while
// the robots `Sitemap:` line — which points at the object-storage public URL,
// not the canonical scheme — still resolves via pageseo.SitemapIndexURL.
func TestUntrustedSchemeDegradesUniformly(t *testing.T) {
	rows := canonicalWhitelist()
	a := pageseo.NewAddress(rows, "main.example", "", nil)

	for _, p := range []string{"/", "/film/42-v2.htm"} {
		if a.CanonicalURL(p) != "" || a.SitemapURL(p) != "" {
			t.Fatalf("untrusted scheme: CanonicalURL(%q)=%q SitemapURL(%q)=%q, want empty", p, a.CanonicalURL(p), p, a.SitemapURL(p))
		}
	}

	// The sitemap index URL does not depend on the canonical scheme: it is the
	// object-storage public base + index key, matching the robots line.
	idx := a.SitemapIndexURL("https://static.example/")
	if idx != "https://static.example/sitemaps/main.example/sitemap-index.xml" {
		t.Fatalf("SitemapIndexURL = %q, want https://static.example/sitemaps/main.example/sitemap-index.xml", idx)
	}
	// pageseo.SitemapIndexURL must equal the independently composed
	// sitemap.PublicBaseURL + "/" + sitemap.IndexKey convention.
	if idx != sitemap.PublicBaseURL("https://static.example/")+"/"+sitemap.IndexKey(a.Domain()) {
		t.Fatalf("SitemapIndexURL %q must equal PublicBaseURL+IndexKey composition", idx)
	}
	if a.SitemapIndexPath() != sitemap.IndexKey(a.Domain()) {
		t.Fatalf("SitemapIndexPath = %q, want %q", a.SitemapIndexPath(), sitemap.IndexKey(a.Domain()))
	}
}

// TestRobotsSitemapLineRequiresNormalizedBaseURL documents the cross-module
// wiring requirement surfaced in the R04 review: pageseo.SitemapIndexURL
// self-normalizes a trailing-slash disk URL (via sitemap.PublicBaseURL), but
// robots.Service trusts its BaseURLProvider to be pre-normalized. The
// integrator must route the disk URL through sitemap.PublicBaseURL before
// handing it to robots, otherwise the robots line and pageseo diverge by a
// double slash. The positive assertion is that the correct wiring converges
// byte-for-byte; the counter-example asserts the raw URL would diverge.
func TestRobotsSitemapLineRequiresNormalizedBaseURL(t *testing.T) {
	rows := canonicalWhitelist()
	a := pageseo.NewAddress(rows, "main.example", "https", nil)
	dc := robots.DomainContext{Domain: "main.example", BindType: robots.BindTypeSite, Matched: true}

	raw := "https://static.example/"

	// Positive: integrator normalizes the disk URL before building robots.
	svc := robots.New(baseURL(sitemap.PublicBaseURL(raw)))
	body, err := svc.Render(context.Background(), dc)
	if err != nil {
		t.Fatalf("robots Render: %v", err)
	}
	if !strings.Contains(body, "Sitemap: "+a.SitemapIndexURL(raw)) {
		t.Fatalf("robots = %q, want to contain %q", body, "Sitemap: "+a.SitemapIndexURL(raw))
	}

	// Counter-example: feeding the raw (trailing-slash) URL straight to robots
	// produces a double-slash divergence from pageseo.SitemapIndexURL — the
	// exact pitfall the integrator wiring must avoid.
	rawSvc := robots.New(baseURL(raw))
	rawBody, err := rawSvc.Render(context.Background(), dc)
	if err != nil {
		t.Fatalf("robots Render(raw): %v", err)
	}
	divergent := "Sitemap: " + raw + "/sitemaps/main.example/sitemap-index.xml"
	if !strings.Contains(rawBody, divergent) {
		t.Fatalf("raw robots = %q, want the divergent double-slash line %q", rawBody, divergent)
	}
	if strings.Contains(rawBody, "Sitemap: "+a.SitemapIndexURL(raw)) {
		t.Fatalf("raw robots must diverge from pageseo.SitemapIndexURL, got %q", rawBody)
	}
}
