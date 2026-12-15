// Package t10 is the wave-6 cross-package verification of the read-only
// wave-5 integration slice server/integration/pagecache (D05 "站点和主题变体键
// 及绕过测试"). The slice itself composes two service packages —
// service/ssr/pagekey (six-component key) and service/ssr/cachepolicy (TTL +
// preview/login bypass) — over directly-injected canonical domain strings.
//
// This package closes the structural gap flagged in the R04 review (P2-2): the
// slice's "a spoofed Host never enters the key" assertion had no real Host
// input because its wiring helper has no Host parameter. Here the third real
// module, service/ssr/domains (DomainResolver), is wired into the same gate
// composition, so the domain component of the key now comes from the actual
// whitelist-verified resolution of a raw request Host — the genuine
// cross-package chain an integrator will mount:
//
//	raw Host ──domains.DomainResolver.Resolve──▶ DomainContext.Domain
//	         ──pagekey.KeyFromDomain───────────▶ six-component cache key
//	         ──cachepolicy.RenderOnly/Shared───▶ bypass + write flag
//
// No rule is re-modeled and no implementation is fabricated: every invariant
// lives in the three real service packages; this slice owns only the wiring
// order (v11 PageCacheGate::remember() conditions 1/5/7 for the parts the two
// policy slices cover) and the assertions. Remaining gate conditions
// (ajax_*/htmx/order=rnd/condition-4 render-only), Valkey read/write and
// invalidation, and real HTTP rendering are out of scope (see 待联调 in the
// wave log); the current service contract for a missing domain is
// pagekey.ErrMissingDomain, not a fabricated condition-4 render-only.
package t10

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

func int64Ptr(v int64) *int64 { return &v }

// staticWhitelist is a synthetic, in-memory WhitelistProvider: enabled domain
// rows keyed by their normalized domain column. All values are synthetic.
type staticWhitelist map[string]seo.DomainRow

func (w staticWhitelist) Whitelist(context.Context) (map[string]seo.DomainRow, error) {
	return map[string]seo.DomainRow(w), nil
}

// staticMainDomain is a synthetic MainDomainProvider returning a fixed
// normalized site.url host (possibly empty).
type staticMainDomain string

func (m staticMainDomain) MainDomain(context.Context) (string, error) { return string(m), nil }

// gate is the three-module composition under test: the real DomainResolver
// plus the real cache policy, feeding the real key builder.
type gate struct {
	resolver *domains.DomainResolver
	policy   cachepolicy.Policy
}

// newGate wires the synthetic whitelist and main domain through the real
// resolver and an enabled policy (disable_for_authenticated defaulting to the
// safe true).
func newGate(wl map[string]seo.DomainRow, mainDomain string) *gate {
	return &gate{
		resolver: domains.NewDomainResolver(staticWhitelist(wl), staticMainDomain(mainDomain)),
		policy:   cachepolicy.New(cachepolicy.Config{Enabled: true}),
	}
}

// decide mirrors the v11 PageCacheGate::remember() order for the conditions
// the two policy slices cover: preview (1) and login+popedom_filter (5) render
// only; otherwise the raw Host is resolved to a canonical domain and a key is
// built through the real KeyFromDomain (which rejects an empty domain with
// ErrMissingDomain — the current service-level contract, not a fabricated
// condition-4 render-only); finally the shared flag (7 / §6) is computed.
func (g *gate) decide(ctx context.Context, rawHost string, req cachepolicy.Request, pack, htmlDir, adsVariant, lang, route string, rawQuery map[string]any, allowedKeys []string) (renderOnly, shared bool, key string, err error) {
	if g.policy.RenderOnly(req) {
		return true, false, "", nil
	}
	dc, err := g.resolver.Resolve(ctx, rawHost)
	if err != nil {
		return false, false, "", err
	}
	key, err = pagekey.KeyFromDomain(dc.Domain, lang, route, rawQuery, allowedKeys, req.Authenticated, pagekey.TemplateKeyComponent(pack, htmlDir, adsVariant))
	if err != nil {
		return false, false, "", err
	}
	return false, g.policy.Shared(req), key, nil
}

// whitelistFixture is the synthetic whitelist used across the tests.
func whitelistFixture() map[string]seo.DomainRow {
	return map[string]seo.DomainRow{
		"main.example":  {Domain: "main.example", BindType: seo.BindTypeSite},
		"m.example.com": {Domain: "m.example.com", BindType: seo.BindTypeMobile, BindID: int64Ptr(1)},
		"site2.example": {Domain: "site2.example", BindType: seo.BindTypeSite, BindID: int64Ptr(2)},
	}
}

// TestD05 is the D05 domain entry for the wave-6 cross-package verification.
func TestD05(t *testing.T) {
	t.Run("host_form_variants_converge", testHostFormVariantsConverge)
	t.Run("spoofed_host_never_enters_key", testSpoofedHostNeverEntersKey)
	t.Run("site_isolation_via_resolver", testSiteIsolationViaResolver)
	t.Run("theme_variants_via_resolver", testThemeVariantsViaResolver)
	t.Run("bypass_via_resolver", testBypassViaResolver)
	t.Run("missing_main_domain_errors", testMissingMainDomainErrors)
}

// testHostFormVariantsConverge verifies the anti-poisoning rule end-to-end:
// every textual form of the same canonical site (case, trailing dot, host:port)
// must resolve to the whitelist-verified value and produce the byte-identical
// cache key. The key component is the normalized whitelist key, never a raw
// Host spelling.
func testHostFormVariantsConverge(t *testing.T) {
	g := newGate(whitelistFixture(), "main.example")
	ctx := context.Background()
	const lang, route = "zh-Hans", "/vod/123"

	forms := []string{
		"main.example",
		"MAIN.EXAMPLE.",
		"Main.Example",
		"main.example:8080",
	}
	keys := make(map[string]string, len(forms))
	for _, host := range forms {
		dc, err := g.resolver.Resolve(ctx, host)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", host, err)
		}
		if !dc.Matched || dc.Domain != "main.example" {
			t.Fatalf("Resolve(%q) = %+v, want matched canonical main.example", host, dc)
		}
		_, _, key, err := g.decide(ctx, host, cachepolicy.Request{}, "default", "", "", lang, route, nil, nil)
		if err != nil {
			t.Fatalf("decide(%q): %v", host, err)
		}
		keys[host] = key
	}

	base := keys["main.example"]
	for _, host := range forms {
		if keys[host] != base {
			t.Fatalf("host form %q key = %q, want canonical key %q", host, keys[host], base)
		}
	}
	if !strings.Contains(base, "main.example|") {
		t.Fatalf("key = %q, want canonical domain embedded", base)
	}
}

// testSpoofedHostNeverEntersKey verifies the CachePoisoningRegressionTest
// contract with a real Host: a Host that is not in the whitelist falls back to
// the configured main domain, so the resulting key carries the main domain and
// never contains the forged Host.
func testSpoofedHostNeverEntersKey(t *testing.T) {
	g := newGate(whitelistFixture(), "main.example")
	ctx := context.Background()
	const lang, route = "zh-Hans", "/home"

	dc, err := g.resolver.Resolve(ctx, "evil.example")
	if err != nil {
		t.Fatalf("Resolve(evil.example): %v", err)
	}
	if dc.Matched {
		t.Fatalf("evil.example unexpectedly matched whitelist: %+v", dc)
	}
	if dc.Domain != "main.example" {
		t.Fatalf("fallback domain = %q, want main.example", dc.Domain)
	}

	_, _, key, err := g.decide(ctx, "evil.example", cachepolicy.Request{}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(evil.example): %v", err)
	}
	if !strings.Contains(key, "main.example|") {
		t.Fatalf("fallback key = %q, want main domain embedded", key)
	}
	if strings.Contains(key, "evil.example") {
		t.Fatalf("forged Host leaked into key: %q", key)
	}

	// The forged Host must not leak into the key even when it normalizes to a
	// valid-looking form (uppercase + port): the whitelist lookup key and the
	// returned domain are still the canonical value.
	_, _, key2, err := g.decide(ctx, "EVIL.EXAMPLE:443", cachepolicy.Request{}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(EVIL.EXAMPLE:443): %v", err)
	}
	if strings.Contains(key2, "evil.example") || strings.Contains(key2, "EVIL.EXAMPLE") {
		t.Fatalf("forged Host leaked into key: %q", key2)
	}
}

// testSiteIsolationViaResolver verifies multi-site isolation with the resolver
// in the loop: main site, a second whitelisted site and the mobile/WAP domain
// must each produce a distinct cache key for the same route, because the key
// component is the resolved canonical domain.
func testSiteIsolationViaResolver(t *testing.T) {
	g := newGate(whitelistFixture(), "main.example")
	ctx := context.Background()
	const lang, route = "zh-Hans", "/home"

	hosts := map[string]string{
		"main":   "main.example",
		"second": "site2.example",
		"mobile": "m.example.com",
	}
	keys := make(map[string]string, len(hosts))
	for name, host := range hosts {
		dc, err := g.resolver.Resolve(ctx, host)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", host, err)
		}
		if !dc.Matched {
			t.Fatalf("%s host %q not matched: %+v", name, host, dc)
		}
		_, _, key, err := g.decide(ctx, host, cachepolicy.Request{}, "default", "", "", lang, route, nil, nil)
		if err != nil {
			t.Fatalf("decide(%q): %v", host, err)
		}
		keys[name] = key
		if !strings.Contains(key, dc.Domain+"|") {
			t.Fatalf("%s key = %q, want %q embedded", name, key, dc.Domain)
		}
	}

	if keys["main"] == keys["second"] || keys["main"] == keys["mobile"] || keys["second"] == keys["mobile"] {
		t.Fatalf("resolved sites must isolate keys: %#v", keys)
	}
}

// testThemeVariantsViaResolver cross-checks the theme variant isolation of the
// pagecache slice with the domain now supplied by the resolver: pack, html_dir
// and ads variants still fold into the sixth component and change the key.
func testThemeVariantsViaResolver(t *testing.T) {
	g := newGate(whitelistFixture(), "main.example")
	ctx := context.Background()
	const host, lang, route = "main.example", "zh-Hans", "/home"

	_, _, base, err := g.decide(ctx, host, cachepolicy.Request{}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(base): %v", err)
	}

	cases := []struct {
		name     string
		pack     string
		htmlDir  string
		ads      string
		contains string
	}{
		{"pack", "kanju", "", "", "tplkanju"},
		{"html_dir", "default", "html", "", "tpldefault/html"},
		{"ads", "default", "", "mobile", "tpldefault#ads=mobile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, key, err := g.decide(ctx, host, cachepolicy.Request{}, tc.pack, tc.htmlDir, tc.ads, lang, route, nil, nil)
			if err != nil {
				t.Fatalf("decide(%s): %v", tc.name, err)
			}
			if key == base {
				t.Fatalf("%s variant must change the key: %q", tc.name, key)
			}
			if !strings.Contains(key, tc.contains) {
				t.Fatalf("%s key = %q, want %q embedded", tc.name, key, tc.contains)
			}
		})
	}
}

// testBypassViaResolver verifies that the bypass rules still hold with the
// resolver wired in: preview (condition 1) and login+popedom_filter
// (condition 5) render only (no key, never written), and the shared flag /
// auth bit stay aligned with the resolved-domain key.
func testBypassViaResolver(t *testing.T) {
	g := newGate(whitelistFixture(), "main.example")
	ctx := context.Background()
	const host, lang, route = "main.example", "zh-Hans", "/home"

	// Preview renders only.
	renderOnly, shared, key, err := g.decide(ctx, host, cachepolicy.Request{ThemeDesignPreview: true}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(preview): %v", err)
	}
	if !renderOnly || shared || key != "" {
		t.Fatalf("preview = renderOnly %t shared %t key %q, want render-only", renderOnly, shared, key)
	}

	// Login + popedom_filter renders only.
	renderOnly, shared, key, err = g.decide(ctx, host, cachepolicy.Request{Authenticated: true, PopedomFilter: true}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(login+popedom): %v", err)
	}
	if !renderOnly || shared || key != "" {
		t.Fatalf("login+popedom = renderOnly %t shared %t key %q, want render-only", renderOnly, shared, key)
	}

	// Guest builds an auth0 key and may write.
	_, shared, key, err = g.decide(ctx, host, cachepolicy.Request{}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(guest): %v", err)
	}
	if !shared || !strings.Contains(key, "auth0") {
		t.Fatalf("guest shared = %t key = %q, want shared auth0", shared, key)
	}

	// Authenticated (default disable_for_authenticated=true) builds auth1 but
	// never writes.
	_, shared, key, err = g.decide(ctx, host, cachepolicy.Request{Authenticated: true}, "default", "", "", lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(auth): %v", err)
	}
	if shared || !strings.Contains(key, "auth1") {
		t.Fatalf("auth shared = %t key = %q, want read-only auth1", shared, key)
	}
}

// testMissingMainDomainErrors verifies the current service-level contract when
// no canonical domain is available: an unregistered Host with an unset main
// domain resolves to an empty Domain, and key building reports
// ErrMissingDomain (the v11 keyFromRequest RuntimeException equivalent) rather
// than silently falling back to the raw Host.
func testMissingMainDomainErrors(t *testing.T) {
	g := newGate(whitelistFixture(), "")
	ctx := context.Background()

	dc, err := g.resolver.Resolve(ctx, "unknown.example")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if dc.Domain != "" {
		t.Fatalf("domain = %q, want empty (unset main domain)", dc.Domain)
	}

	_, _, _, err = g.decide(ctx, "unknown.example", cachepolicy.Request{}, "default", "", "", "zh-Hans", "/home", nil, nil)
	if !errors.Is(err, pagekey.ErrMissingDomain) {
		t.Fatalf("decide(no domain) err = %v, want ErrMissingDomain", err)
	}
}
