// Package pagecache holds the D05 integration slice that composes the two
// pure page-cache slices already implemented in the service layer —
// service/ssr/pagekey (the six-component cache key) and service/ssr/cachepolicy
// (the TTL + preview/login bypass rules) — and verifies the site/theme variant
// isolation and bypass contract across the package boundary. No rule is
// re-modeled here; the invariants themselves stay in those two packages. This
// slice owns only the wiring (the v11 PageCacheGate::remember() decision order
// for the conditions the two slices cover) and the cross-package assertions.
//
// 站点/主题变体键（cache.md §3）：key 的 domain 分量必须是 DomainResolver 白名单
// 之后的库内规范站点值（绝不读原始 Host），template 分量必须编码激活主题包 +
// html_dir + ads 变体，因此同一路由在切换站点或主题时必然得到不同的缓存键。
//
// 绕过（cache.md §2）：预览（条件 1）与登录 + popedom_filter（条件 5）由
// cachepolicy.RenderOnly 判定；shared 写开关（条件 7 / §6）由 cachepolicy.Shared
// 判定。本切片断言两个包在组合后一致：只渲染请求不产键，键的 auth 位与 shared
// 判定对齐。
//
// 待联调：条件 4（缺 domainContext 时 PageCacheGate 层「只渲染」）属于未来的
// gate/request 包，不在 cachepolicy 切片内；此处缺 domain 由 pagekey.KeyFromDomain
// 以 ErrMissingDomain 显式报错（v11 keyFromRequest 抛 RuntimeException 的等价物，
// CachePoisoningRegressionTest 契约）。条件 2/3/6（ajax_*/htmx/order=rnd）、
// Valkey 读写、失效与真实 HTTP 渲染均待整合接线，见简报「待联调」清单。
package pagecache

import (
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

// pageContext bundles the two inputs the v11 gate receives from DomainResolver
// (the whitelist-verified canonical site domain) and from the site's template
// config (active pack + html_dir + ads variant). Values are synthetic.
type pageContext struct {
	domain     string
	pack       string
	htmlDir    string
	adsVariant string
}

// templateKey folds the three theme components into the sixth key component
// via pagekey.TemplateKeyComponent (the real call, not a re-implementation).
func (c pageContext) templateKey() string {
	return pagekey.TemplateKeyComponent(c.pack, c.htmlDir, c.adsVariant)
}

// decide composes the two service slices the way v11 PageCacheGate::remember()
// orders them for the conditions this slice owns: preview (1) and
// login+popedom_filter (5) render only; otherwise a key is built through the
// real KeyFromDomain (which rejects an empty domain with ErrMissingDomain,
// the service-level contract), and the shared flag (7 / §6) decides whether
// the response may be written.
func decide(pol cachepolicy.Policy, req cachepolicy.Request, c pageContext, lang, route string, rawQuery map[string]any, allowedKeys []string) (renderOnly, shared bool, key string, err error) {
	if pol.RenderOnly(req) {
		return true, false, "", nil
	}
	key, err = pagekey.KeyFromDomain(c.domain, lang, route, rawQuery, allowedKeys, req.Authenticated, c.templateKey())
	if err != nil {
		return false, false, "", err
	}
	return false, pol.Shared(req), key, nil
}

// TestD05 is the D05 domain entry for this integration slice.
func TestD05(t *testing.T) {
	t.Run("site_variant_keys", func(t *testing.T) {
		t.Run("distinct_sites_isolate", testSiteVariantDistinct)
		t.Run("missing_domain_errors", testSiteVariantMissingDomain)
	})
	t.Run("theme_variant_keys", func(t *testing.T) {
		t.Run("theme_pack_isolates", testThemePackIsolates)
		t.Run("html_dir_isolates", testThemeHtmlDirIsolates)
		t.Run("ads_variant_isolates", testThemeAdsVariantIsolates)
	})
	t.Run("bypass", func(t *testing.T) {
		t.Run("preview_render_only", testBypassPreview)
		t.Run("login_popedom_render_only", testBypassLoginPopedom)
		t.Run("shared_and_auth_bit_alignment", testBypassSharedAuthBit)
	})
}

// testSiteVariantDistinct verifies multi-site isolation: the same route,
// language, query and theme must yield a different cache key for each
// whitelist-verified canonical site, and each key carries its own site value
// verbatim (never a raw, unverified Host).
func testSiteVariantDistinct(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})
	req := cachepolicy.Request{}

	const lang, route = "zh-Hans", "/vod/123"
	rawQuery := map[string]any{"page": "2"}
	allowedKeys := []string{"page"}

	main := pageContext{domain: "main.example", pack: "default"}
	alt := pageContext{domain: "alt.example", pack: "default"}

	_, mainShared, mainKey, err := decide(pol, req, main, lang, route, rawQuery, allowedKeys)
	if err != nil {
		t.Fatalf("decide(main): %v", err)
	}
	_, altShared, altKey, err := decide(pol, req, alt, lang, route, rawQuery, allowedKeys)
	if err != nil {
		t.Fatalf("decide(alt): %v", err)
	}

	if mainKey == altKey {
		t.Fatalf("site switch must change the key: %q == %q", mainKey, altKey)
	}
	if !mainShared || !altShared {
		t.Fatalf("guest on an enabled cache must be shared: main=%t alt=%t", mainShared, altShared)
	}
	// The canonical domain is embedded verbatim in the readable key.
	if !strings.Contains(mainKey, "main.example|") {
		t.Fatalf("main key = %q, want the canonical site embedded", mainKey)
	}
	if !strings.Contains(altKey, "alt.example|") {
		t.Fatalf("alt key = %q, want the canonical site embedded", altKey)
	}
	// A raw, unverified Host is never part of the contract: KeyFromDomain has
	// no parameter for it, so a spoofed Host cannot leak into the key.
	if strings.Contains(mainKey, "evil.example") {
		t.Fatalf("spoofed host leaked into key: %q", mainKey)
	}
}

// testSiteVariantMissingDomain verifies the no-fallback contract: an empty
// domain (missing DomainResolver context) fails key building with
// ErrMissingDomain instead of silently falling back to a raw Host or any other
// local resolution.
func testSiteVariantMissingDomain(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})
	req := cachepolicy.Request{}

	_, _, _, err := decide(pol, req, pageContext{domain: "", pack: "default"}, "zh-Hans", "/vod/123", nil, nil)
	if !errors.Is(err, pagekey.ErrMissingDomain) {
		t.Fatalf("decide(empty domain) err = %v, want ErrMissingDomain", err)
	}
}

// testThemePackIsolates verifies theme-pack isolation: the same site, route
// and query must yield a different cache key when the active theme pack
// changes (default/kanju/lulu), and the pack is embedded in the key.
func testThemePackIsolates(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})
	req := cachepolicy.Request{}
	const lang, route = "zh-Hans", "/home"

	packs := map[string]string{"default": "default", "kanju": "kanju", "lulu": "lulu"}
	keys := make(map[string]string, len(packs))
	for name, pack := range packs {
		_, _, key, err := decide(pol, req, pageContext{domain: "main.example", pack: pack}, lang, route, nil, nil)
		if err != nil {
			t.Fatalf("decide(pack=%s): %v", name, err)
		}
		keys[name] = key
		if !strings.Contains(key, "tpl"+pack) {
			t.Fatalf("pack %s key = %q, want tpl%s embedded", name, key, pack)
		}
	}

	if keys["default"] == keys["kanju"] || keys["default"] == keys["lulu"] || keys["kanju"] == keys["lulu"] {
		t.Fatalf("theme pack change must change the key: %#v", keys)
	}
}

// testThemeHtmlDirIsolates verifies the html_dir variant: a non-empty html_dir
// must fold into the template component ({pack}/{html_dir}) and change the key.
func testThemeHtmlDirIsolates(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})
	req := cachepolicy.Request{}
	const lang, route = "zh-Hans", "/home"

	_, _, plain, err := decide(pol, req, pageContext{domain: "main.example", pack: "default"}, lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(plain): %v", err)
	}
	_, _, withDir, err := decide(pol, req, pageContext{domain: "main.example", pack: "default", htmlDir: "html"}, lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(html_dir): %v", err)
	}

	if plain == withDir {
		t.Fatalf("html_dir change must change the key: %q", plain)
	}
	if !strings.Contains(withDir, "tpldefault/html") {
		t.Fatalf("html_dir key = %q, want tpldefault/html embedded", withDir)
	}
}

// testThemeAdsVariantIsolates verifies the ads variant: a non-empty adsVariant
// must append #ads={目录} to the template component and change the key.
func testThemeAdsVariantIsolates(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})
	req := cachepolicy.Request{}
	const lang, route = "zh-Hans", "/home"

	_, _, plain, err := decide(pol, req, pageContext{domain: "main.example", pack: "default"}, lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(plain): %v", err)
	}
	_, _, withAds, err := decide(pol, req, pageContext{domain: "main.example", pack: "default", adsVariant: "mobile"}, lang, route, nil, nil)
	if err != nil {
		t.Fatalf("decide(ads): %v", err)
	}

	if plain == withAds {
		t.Fatalf("ads variant change must change the key: %q", plain)
	}
	if !strings.Contains(withAds, "tpldefault#ads=mobile") {
		t.Fatalf("ads key = %q, want tpldefault#ads=mobile embedded", withAds)
	}
}

// testBypassPreview verifies bypass condition 1: the theme designer preview
// renders only — no key is built and the response is never written, even when
// the cache is enabled and the visitor is a guest.
func testBypassPreview(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})

	renderOnly, shared, key, err := decide(pol, cachepolicy.Request{ThemeDesignPreview: true},
		pageContext{domain: "main.example", pack: "default"}, "zh-Hans", "/home", nil, nil)
	if err != nil {
		t.Fatalf("decide(preview): %v", err)
	}
	if !renderOnly {
		t.Fatal("preview must render only")
	}
	if shared {
		t.Fatal("preview must never write to the shared cache")
	}
	if key != "" {
		t.Fatalf("preview must not build a key, got %q", key)
	}
}

// testBypassLoginPopedom verifies bypass condition 5: an authenticated request
// with content_list.popedom_filter enabled renders only (member-group filtering
// must not leak personalised listings into the shared cache). The filter alone
// (guest) or the login state alone must not bypass.
func testBypassLoginPopedom(t *testing.T) {
	pol := cachepolicy.New(cachepolicy.Config{Enabled: true})
	c := pageContext{domain: "main.example", pack: "default"}

	cases := []struct {
		name string
		req  cachepolicy.Request
		want bool
	}{
		{"guest no filter", cachepolicy.Request{}, false},
		{"guest with filter", cachepolicy.Request{PopedomFilter: true}, false},
		{"authenticated no filter", cachepolicy.Request{Authenticated: true}, false},
		{"authenticated with filter", cachepolicy.Request{Authenticated: true, PopedomFilter: true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			renderOnly, _, key, err := decide(pol, tc.req, c, "zh-Hans", "/home", nil, nil)
			if err != nil {
				t.Fatalf("decide(%s): %v", tc.name, err)
			}
			if renderOnly != tc.want {
				t.Fatalf("renderOnly = %t, want %t", renderOnly, tc.want)
			}
			if tc.want && key != "" {
				t.Fatalf("render-only request must not build a key, got %q", key)
			}
			if !tc.want && key == "" {
				t.Fatalf("non-bypassed request must build a key")
			}
		})
	}
}

// testBypassSharedAuthBit verifies the shared flag (condition 7 / §6) and that
// the key's auth bit stays aligned with it: a guest on an enabled cache builds
// an auth0 key and may write; an authenticated request under the default
// disable_for_authenticated=true builds an auth1 key for the read path but is
// never written; a disabled cache never writes regardless of login state.
func testBypassSharedAuthBit(t *testing.T) {
	c := pageContext{domain: "main.example", pack: "default"}

	enabled := cachepolicy.New(cachepolicy.Config{Enabled: true})
	disabled := cachepolicy.New(cachepolicy.Config{Enabled: false})

	// Guest + enabled: shared write, auth0 key.
	_, shared, key, err := decide(enabled, cachepolicy.Request{}, c, "zh-Hans", "/home", nil, nil)
	if err != nil {
		t.Fatalf("decide(guest enabled): %v", err)
	}
	if !shared {
		t.Fatal("enabled + guest must be writable")
	}
	if !strings.Contains(key, "auth0") {
		t.Fatalf("guest key = %q, want auth0 bit", key)
	}

	// Authenticated + default disable_for_authenticated: read-only (auth1 key,
	// never written).
	_, shared, key, err = decide(enabled, cachepolicy.Request{Authenticated: true}, c, "zh-Hans", "/home", nil, nil)
	if err != nil {
		t.Fatalf("decide(auth default): %v", err)
	}
	if shared {
		t.Fatal("default disable_for_authenticated must block authenticated writes")
	}
	if !strings.Contains(key, "auth1") {
		t.Fatalf("authenticated key = %q, want auth1 bit", key)
	}

	// Disabled cache: never writable, guest or authenticated.
	if _, shared, _, err = decide(disabled, cachepolicy.Request{}, c, "zh-Hans", "/home", nil, nil); err != nil || shared {
		t.Fatalf("disabled guest shared = %t (err %v), want false", shared, err)
	}
	if _, shared, _, err = decide(disabled, cachepolicy.Request{Authenticated: true}, c, "zh-Hans", "/home", nil, nil); err != nil || shared {
		t.Fatalf("disabled authenticated shared = %t (err %v), want false", shared, err)
	}

	// Explicit opt-out (disable_for_authenticated=false) re-enables the write
	// for authenticated requests (only safe on routes verified to render no
	// personalised data, cache.md §6).
	optOut := cachepolicy.New(cachepolicy.Config{Enabled: true, DisableForAuthenticated: boolPtr(false)})
	if _, shared, _, err = decide(optOut, cachepolicy.Request{Authenticated: true}, c, "zh-Hans", "/home", nil, nil); err != nil || !shared {
		t.Fatalf("opt-out authenticated shared = %t (err %v), want true", shared, err)
	}
}

func boolPtr(b bool) *bool { return &b }
