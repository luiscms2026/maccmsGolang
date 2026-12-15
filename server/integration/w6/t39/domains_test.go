package t39

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/robots"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

// int64ptr builds a bind_id value for a domain row.
func int64ptr(v int64) *int64 { return &v }

// domainFixtures is the single synthetic whitelist shared by every test. It
// keeps BOTH shapes the real data source must yield: the ordered slice used by
// seo.CanonicalDomain/MobileDomain (stored select order) and the map used by
// the domains.WhitelistProvider (keyed by normalized domain). Holding both in
// one fixture is what lets this slice assert the two modules never disagree.
type domainFixtures struct {
	rows       []seo.DomainRow
	byDomain   map[string]seo.DomainRow
	mainDomain string
}

// newDomainFixtures builds a whitelist covering all four bind types: default
// main site, its mobile (WAP) alias, a concrete site + its own mobile alias,
// and a type/topic content binding. All values are synthetic.
func newDomainFixtures() domainFixtures {
	rows := []seo.DomainRow{
		{Domain: "main.example", BindType: seo.BindTypeSite},
		{Domain: "m.example.com", BindType: seo.BindTypeMobile, BindID: int64ptr(1)},
		{Domain: "site-a.example", BindType: seo.BindTypeSite, BindID: int64ptr(7)},
		{Domain: "m-a.example.com", BindType: seo.BindTypeMobile, BindID: int64ptr(7)},
		{Domain: "type.example", BindType: seo.BindTypeType, BindID: int64ptr(9)},
		{Domain: "topic.example", BindType: seo.BindTypeTopic, BindID: int64ptr(11)},
	}
	byDomain := make(map[string]seo.DomainRow, len(rows))
	for _, r := range rows {
		byDomain[r.Domain] = r
	}
	return domainFixtures{rows: rows, byDomain: byDomain, mainDomain: "main.example"}
}

// whitelistProvider is the synthetic in-memory WhitelistProvider standing in
// for the production Valkey→MySQL→empty adapter (DomainResolver::loadWhitelist):
// the whole whitelist is loaded once and keyed by its normalized domain.
type whitelistProvider struct {
	byDomain map[string]seo.DomainRow
}

func (p *whitelistProvider) Whitelist(context.Context) (map[string]seo.DomainRow, error) {
	out := make(map[string]seo.DomainRow, len(p.byDomain))
	for k, v := range p.byDomain {
		out[k] = v
	}
	return out, nil
}

// mainDomainProvider is the synthetic MainDomainProvider returning the
// normalized host of site.url (v11 mainDomain()).
type mainDomainProvider struct{ domain string }

func (p mainDomainProvider) MainDomain(context.Context) (string, error) { return p.domain, nil }

// baseURLProvider is the synthetic robots.BaseURLProvider returning the sitemap
// object-storage public base URL (already trailing-slash trimmed).
type baseURLProvider struct{ url string }

func (p baseURLProvider) PublicBaseURL(context.Context) (string, error) { return p.url, nil }

// resolver builds a wired DomainResolver over the fixture whitelist.
func (f domainFixtures) resolver() *domains.DomainResolver {
	return domains.NewDomainResolver(
		&whitelistProvider{byDomain: f.byDomain},
		mainDomainProvider{domain: f.mainDomain},
	)
}

// resolve resolves a raw Host and fails the test on error.
func (f domainFixtures) resolve(t *testing.T, host string) domains.DomainContext {
	t.Helper()
	dc, err := f.resolver().Resolve(context.Background(), host)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", host, err)
	}
	return dc
}

// robotsService builds a robots.Service over a synthetic sitemap base URL.
func robotsService() *robots.Service {
	return robots.New(baseURLProvider{url: "https://static.example"})
}

// TestD05 is the D05 integration entry for 主域与移动域选择. It runs the
// cross-module acceptance this slice owns: G02 (robots 按域) and G06
// (canonical/mobile 一致性), plus the C 状态机 anchor that a type/topic
// binding never leaks its id into site_id while the canonical main domain is
// unaffected.
func TestD05(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("robots_main_vs_mobile_selection", testRobotsMainVsMobileSelection)
		t.Run("spoofed_host_never_leaks_into_output", testSpoofedHostNeverLeaks)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("resolve_agrees_with_canonical_and_mobile", testResolveAgreesWithCanonicalAndMobile)
		t.Run("concrete_site_mobile_alternate", testConcreteSiteMobileAlternate)
	})
	t.Run("C", func(t *testing.T) {
		t.Run("type_topic_never_leak_site_id_and_canonical_unaffected", testTypeTopicNoSiteIDLeak)
	})
}

// testRobotsMainVsMobileSelection anchors 05-ssr.md G2: the SAME resolved
// domain context that domains.Resolve produces drives robots.Render, so the
// main domain gets a Sitemap: line pointing at its own index while the mobile
// domain stays crawlable (Allow: /) but emits no Sitemap: line. The mobile
// flag is not inferred from the Host here — it flows from the whitelist row's
// bind_type.
func testRobotsMainVsMobileSelection(t *testing.T) {
	f := newDomainFixtures()
	svc := robotsService()

	main := f.resolve(t, "main.example")
	if !main.Matched || main.BindType != seo.BindTypeSite || main.IsMobile {
		t.Fatalf("main resolve = %+v, want matched site (not mobile)", main)
	}
	mainBody, err := svc.Render(context.Background(), toRobotsContext(main))
	if err != nil {
		t.Fatalf("Render(main): %v", err)
	}
	if !strings.Contains(mainBody, "Sitemap: https://static.example/sitemaps/main.example/sitemap-index.xml") {
		t.Fatalf("main robots missing its Sitemap line:\n%s", mainBody)
	}
	if !strings.Contains(mainBody, "Allow: /") {
		t.Fatalf("main robots must stay crawlable (Allow: /):\n%s", mainBody)
	}

	mobile := f.resolve(t, "m.example.com")
	if !mobile.Matched || mobile.BindType != seo.BindTypeMobile || !mobile.IsMobile {
		t.Fatalf("mobile resolve = %+v, want matched mobile", mobile)
	}
	mobileBody, err := svc.Render(context.Background(), toRobotsContext(mobile))
	if err != nil {
		t.Fatalf("Render(mobile): %v", err)
	}
	if strings.Contains(mobileBody, "Sitemap:") {
		t.Fatalf("mobile robots must not contain a Sitemap: line:\n%s", mobileBody)
	}
	if !strings.Contains(mobileBody, "Allow: /") {
		t.Fatalf("mobile robots must stay crawlable (Allow: /):\n%s", mobileBody)
	}
}

// testSpoofedHostNeverLeaks anchors v11 取舍 3 (Host 头不可信) across modules:
// a forged Host that is not a whitelist key resolves to the main-domain
// fallback, and neither the robots output nor the seo canonical/mobile
// selection ever echoes the forged value. The raw Host is a one-shot lookup
// key only.
func testSpoofedHostNeverLeaks(t *testing.T) {
	f := newDomainFixtures()
	svc := robotsService()

	spoofs := []string{
		"evil.example",
		"main.example.evil.com",
		"m.example.com.evil.org",
		"www.main.example",
	}
	for _, host := range spoofs {
		dc := f.resolve(t, host)
		if dc.Matched {
			t.Fatalf("spoofed host %q must not match the whitelist, got %+v", host, dc)
		}
		if dc.Domain != f.mainDomain {
			t.Fatalf("spoofed host %q resolved Domain=%q, want fallback %q", host, dc.Domain, f.mainDomain)
		}

		body, err := svc.Render(context.Background(), toRobotsContext(dc))
		if err != nil {
			t.Fatalf("Render(%q): %v", host, err)
		}
		if strings.Contains(body, "evil") || strings.Contains(body, "www.main.example") {
			t.Fatalf("spoofed host %q leaked into robots output:\n%s", host, body)
		}

		// The canonical/mobile selection is built from the trusted rows only,
		// so a forged Host can never steer it either.
		canonical := seo.CanonicalDomain(f.rows, f.mainDomain, nil)
		mobile := seo.MobileDomain(f.rows, nil)
		if strings.Contains(canonical, "evil") || strings.Contains(mobile, "evil") {
			t.Fatalf("spoofed host %q leaked into seo selection: canonical=%q mobile=%q", host, canonical, mobile)
		}
	}
}

// testResolveAgreesWithCanonicalAndMobile anchors 05-ssr.md C (SEO 元数据域名差异)
// and the wave5 待联调 item that domains.WhitelistProvider returns a map while
// seo needs the ordered slice: given the same whitelist, domains.Resolve (map
// lookup) and seo.CanonicalDomain/MobileDomain (ordered slice) must pick the
// same main and mobile domain. canonical 恒为 bind_type=site 主域, mobile 为
// bind_type=mobile 域.
func testResolveAgreesWithCanonicalAndMobile(t *testing.T) {
	f := newDomainFixtures()

	canonical := seo.CanonicalDomain(f.rows, f.mainDomain, nil)
	mobile := seo.MobileDomain(f.rows, nil)
	if canonical != "main.example" || mobile != "m.example.com" {
		t.Fatalf("seo selection = canonical %q / mobile %q, want main.example / m.example.com", canonical, mobile)
	}

	main := f.resolve(t, "main.example")
	if main.Domain != canonical {
		t.Fatalf("Resolve(main) Domain=%q, want canonical %q", main.Domain, canonical)
	}
	if main.IsMobile || main.BindType != seo.BindTypeSite {
		t.Fatalf("Resolve(main) = %+v, want non-mobile site", main)
	}

	m := f.resolve(t, "m.example.com")
	if m.Domain != mobile {
		t.Fatalf("Resolve(mobile) Domain=%q, want mobile %q", m.Domain, mobile)
	}
	if !m.IsMobile || m.BindType != seo.BindTypeMobile {
		t.Fatalf("Resolve(mobile) = %+v, want mobile", m)
	}
	if m.Domain == canonical {
		t.Fatalf("mobile domain %q must differ from canonical %q", m.Domain, canonical)
	}
}

// testConcreteSiteMobileAlternate anchors seo.CanonicalDomain/MobileDomain(?int $siteId)
// composed with domains.Resolve's derived SiteID: a concrete site (site_id=7)
// resolves its own main domain and its own mobile alternate, and Resolve's
// SiteID for that host equals the siteID seo is selecting for.
func testConcreteSiteMobileAlternate(t *testing.T) {
	f := newDomainFixtures()
	siteID := int64(7)

	canonical := seo.CanonicalDomain(f.rows, f.mainDomain, &siteID)
	mobile := seo.MobileDomain(f.rows, &siteID)
	if canonical != "site-a.example" || mobile != "m-a.example.com" {
		t.Fatalf("concrete site 7 selection = canonical %q / mobile %q, want site-a.example / m-a.example.com", canonical, mobile)
	}

	site := f.resolve(t, "site-a.example")
	if site.Domain != canonical || site.BindType != seo.BindTypeSite || site.IsMobile {
		t.Fatalf("Resolve(site-a) = %+v, want site %q", site, canonical)
	}
	if site.SiteID == nil || *site.SiteID != siteID {
		t.Fatalf("Resolve(site-a) SiteID=%v, want %d", site.SiteID, siteID)
	}

	alt := f.resolve(t, "m-a.example.com")
	if alt.Domain != mobile || alt.BindType != seo.BindTypeMobile || !alt.IsMobile {
		t.Fatalf("Resolve(m-a) = %+v, want mobile %q", alt, mobile)
	}
	if alt.SiteID == nil || *alt.SiteID != siteID {
		t.Fatalf("Resolve(m-a) SiteID=%v, want %d", alt.SiteID, siteID)
	}
	if alt.Domain == site.Domain {
		t.Fatalf("mobile alternate %q must differ from site domain %q", alt.Domain, site.Domain)
	}
}

// testTypeTopicNoSiteIDLeak anchors 05-ssr.md C (site_id 仅 site/mobile 派生)
// at the cross-module level: a type/topic binding keeps its bind_id but must
// never leak it into site_id, and the canonical main domain is unaffected by
// the presence of type/topic rows in the same whitelist.
func testTypeTopicNoSiteIDLeak(t *testing.T) {
	f := newDomainFixtures()

	typ := f.resolve(t, "type.example")
	if typ.BindType != seo.BindTypeType || typ.IsMobile {
		t.Fatalf("Resolve(type) = %+v, want type binding", typ)
	}
	if typ.SiteID != nil {
		t.Fatalf("type binding leaked bind_id into site_id: %v", *typ.SiteID)
	}
	if typ.BindID == nil || *typ.BindID != 9 {
		t.Fatalf("type bind_id = %v, want 9", typ.BindID)
	}

	topic := f.resolve(t, "topic.example")
	if topic.BindType != seo.BindTypeTopic || topic.SiteID != nil || topic.IsMobile {
		t.Fatalf("Resolve(topic) = %+v, want topic binding with nil site_id", topic)
	}

	// The canonical main domain must still be the bind_type=site row — type and
	// topic rows in the same whitelist never become the canonical domain.
	if got := seo.CanonicalDomain(f.rows, f.mainDomain, nil); got != "main.example" {
		t.Fatalf("canonical with type/topic rows = %q, want main.example", got)
	}
	if got := seo.MobileDomain(f.rows, nil); got != "m.example.com" {
		t.Fatalf("mobile with type/topic rows = %q, want m.example.com", got)
	}
}
