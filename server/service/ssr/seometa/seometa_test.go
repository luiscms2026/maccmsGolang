package seometa

import (
	"context"
	"strconv"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// --- synthetic providers (no database / network / credentials) ---
type fakeSiteStore struct {
	def   SiteInfo
	byID  map[int64]SiteInfo
	found map[int64]bool
	err   error
}

func (f *fakeSiteStore) Site(_ context.Context, siteID *int64) (SiteInfo, error) {
	if f.err != nil {
		return SiteInfo{}, f.err
	}
	if siteID == nil {
		return f.def, nil
	}
	if s, ok := f.byID[*siteID]; ok {
		return s, nil
	}
	// v11: a missing specific site falls back to the default-site fields.
	return f.def, nil
}

type fakeType struct {
	id   int64
	name string
}

type fakeContentStore struct {
	types   map[string]fakeType
	details map[string]DetailValues
	err     error
}

func (f *fakeContentStore) Type(_ context.Context, en string) (TypeInfo, bool, error) {
	if f.err != nil {
		return TypeInfo{}, false, f.err
	}
	t, ok := f.types[en]
	if !ok {
		return TypeInfo{}, false, nil
	}
	return TypeInfo{ID: t.id, Name: t.name}, true, nil
}

func (f *fakeContentStore) Detail(_ context.Context, kind string, id int64) (DetailValues, bool, error) {
	if f.err != nil {
		return DetailValues{}, false, f.err
	}
	key := kind + ":" + strconv.FormatInt(id, 10)
	dv, ok := f.details[key]
	return dv, ok, nil
}

type fakeDomains struct {
	rows       []seo.DomainRow
	mainDomain string
	siteURL    string
	err        error
}

func (f *fakeDomains) Rows(context.Context) ([]seo.DomainRow, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

func (f *fakeDomains) MainDomain(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.mainDomain, nil
}

func (f *fakeDomains) SiteURL(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.siteURL, nil
}

// memAliasStore backs urlrule's id_mode=1 degradations in tests.
type memAliasStore struct {
	visibleEn map[urlrule.Kind]map[int64]string
}

func (m *memAliasStore) EnByID(_ context.Context, _ urlrule.Kind, _ int64) (string, error) {
	return "", urlrule.ErrNotFound
}

func (m *memAliasStore) IDByEn(_ context.Context, _ urlrule.Kind, _ string) (int64, error) {
	return 0, urlrule.ErrNotFound
}

func (m *memAliasStore) VisibleEnByID(_ context.Context, kind urlrule.Kind, id int64) (string, error) {
	if byID, ok := m.visibleEn[kind]; ok {
		if en, ok := byID[id]; ok {
			return en, nil
		}
	}
	return "", urlrule.ErrNotFound
}

// newHarness builds a Service over a real urlrule.Service (factory default
// config: id_mode=0, .html suffix) with synthetic providers.
func newHarness(cfg urlrule.Config, sites *fakeSiteStore, content *fakeContentStore, domains *fakeDomains, langs Langs) *Service {
	urlRule := urlrule.New(cfg, &memAliasStore{visibleEn: map[urlrule.Kind]map[int64]string{
		urlrule.KindType: {5: "drama"},
	}})
	return New(urlRule, sites, content, domains, DefaultTemplates(), langs)
}

// --- pure helpers ---

func TestRenderTemplate(t *testing.T) {
	got := RenderTemplate("{site_name} - {type_name}", map[string]string{
		"site_name": "主站",
		"type_name": "喜剧",
		"year":      "2024",
	})
	if got != "主站 - 喜剧" {
		t.Fatalf("RenderTemplate = %q, want 主站 - 喜剧", got)
	}
	// no placeholder → unchanged; placeholder without value → left as-is.
	if got := RenderTemplate("hello", map[string]string{"a": "b"}); got != "hello" {
		t.Fatalf("RenderTemplate(no placeholder) = %q", got)
	}
	if got := RenderTemplate("", map[string]string{"a": "b"}); got != "" {
		t.Fatalf("RenderTemplate(empty) = %q", got)
	}
}

func TestURLHelpers(t *testing.T) {
	if got := BestEffortScheme("https://a.test"); got != "https" {
		t.Fatalf("BestEffortScheme(https) = %q", got)
	}
	if got := BestEffortScheme("http://a.test"); got != "http" {
		t.Fatalf("BestEffortScheme(http) = %q", got)
	}
	if got := BestEffortScheme(""); got != "https" {
		t.Fatalf("BestEffortScheme(empty) = %q, want https fallback", got)
	}

	if got := CanonicalScheme("https://main.example", "main.example", "main.example"); got != "https" {
		t.Fatalf("CanonicalScheme(trusted) = %q", got)
	}
	if got := CanonicalScheme("https://main.example", "main.example", "other.example"); got != "" {
		t.Fatalf("CanonicalScheme(mismatched host) = %q, want empty", got)
	}
	if got := CanonicalScheme("", "main.example", "main.example"); got != "" {
		t.Fatalf("CanonicalScheme(unset url) = %q, want empty", got)
	}

	if got := AuthorityFor("https://main.example", "main.example", "main.example"); got != "main.example" {
		t.Fatalf("AuthorityFor(default port) = %q", got)
	}
	if got := AuthorityFor("https://main.example:8443", "main.example", "main.example"); got != "main.example:8443" {
		t.Fatalf("AuthorityFor(non-default port) = %q", got)
	}
	if got := AuthorityFor("https://main.example:8443", "main.example", "other.example"); got != "other.example" {
		t.Fatalf("AuthorityFor(bound domain) = %q", got)
	}
}

// --- TestD05 domain entry ---

func TestD05(t *testing.T) {
	t.Run("V42683/seo_meta_home", testMetaHome)
	t.Run("V42683/seo_meta_detail", testMetaDetail)
	t.Run("V42683/entity_missing_placeholders_empty_no_error", testMetaEntityMissing)
	t.Run("V42683/type_page_placeholder_and_canonical", testMetaType)
	t.Run("V42683/type_page_id_mode0_reencode", testMetaTypeIDMode0)
	t.Run("V42683/untrusted_scheme_omits_canonical", testMetaUntrustedScheme)
	t.Run("V42683/canonical_always_main_domain", testMetaMainDomain)
	t.Run("V42683/mobile_alternate", testMetaMobileAlternate)
	t.Run("V42683/hreflang_single_language_empty", testHreflangSingleLanguage)
	t.Run("V42683/hreflang_multiple_languages", testHreflangMultipleLanguages)
	t.Run("V42683/hreflang_home_multiple_languages", testHreflangHomeMultipleLanguages)
	t.Run("V42683/hreflang_other_route_empty", testHreflangOtherRoute)
	t.Run("G06/canonical_same_address_as_sitemap", testG06CanonicalSitemap)
}

func testMetaHome(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站", Keywords: "kw", Description: "desc"}}
	domains := &fakeDomains{
		rows: []seo.DomainRow{
			{Domain: "main.example", BindType: seo.BindTypeSite},
			{Domain: "m.example", BindType: seo.BindTypeMobile},
		},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, &fakeContentStore{}, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/", nil)
	if err != nil {
		t.Fatalf("Meta(/) = %v", err)
	}
	if meta.Title != "主站" {
		t.Fatalf("title = %q, want 主站", meta.Title)
	}
	if meta.Canonical != "https://main.example/" {
		t.Fatalf("canonical = %q, want https://main.example/", meta.Canonical)
	}
	if len(meta.Alternate) != 1 || meta.Alternate[0].Domain != "m.example" ||
		meta.Alternate[0].Href != "https://m.example/" ||
		meta.Alternate[0].Media != AlternateMedia {
		t.Fatalf("alternate = %+v, want m.example https://m.example/ media=%q", meta.Alternate, AlternateMedia)
	}
	if meta.OG.Type != "website" || meta.OG.Title != meta.Title || meta.OG.URL != meta.Canonical {
		t.Fatalf("og = %+v", meta.OG)
	}
}

func testMetaDetail(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{
		"vod:42": {Name: "星际穿越", TypeName: "科幻", Year: "2014"},
	}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42", nil)
	if err != nil {
		t.Fatalf("Meta(/vod/42) = %v", err)
	}
	if meta.Title != "星际穿越 - 主站" {
		t.Fatalf("title = %q, want 星际穿越 - 主站", meta.Title)
	}
	if meta.Canonical != "https://main.example/vod/42.html" {
		t.Fatalf("canonical = %q, want https://main.example/vod/42.html", meta.Canonical)
	}
}

func testMetaEntityMissing(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	// 反例：实体不存在 → 占位为空、不报错、不生成 canonical/alternate。
	meta, err := svc.Meta(context.Background(), "/vod/999", nil)
	if err != nil {
		t.Fatalf("Meta(/vod/999) should not error, got %v", err)
	}
	if meta.Title != " - 主站" {
		t.Fatalf("title = %q, want \" - 主站\" (empty {name})", meta.Title)
	}
	if meta.Canonical != "" {
		t.Fatalf("canonical = %q, want empty (no canonical for missing entity)", meta.Canonical)
	}
	if len(meta.Alternate) != 0 {
		t.Fatalf("alternate = %+v, want empty", meta.Alternate)
	}
}

func testMetaType(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{types: map[string]fakeType{"drama": {id: 5, name: "喜剧"}}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	// type_id_mode=1: the raw slug is the reversible form (v11 buildTypeLink).
	cfg := urlrule.DefaultConfig()
	cfg.IDModes[urlrule.KindType] = 1
	svc := newHarness(cfg, sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/type/drama.html", nil)
	if err != nil {
		t.Fatalf("Meta(/type/drama.html) = %v", err)
	}
	if meta.Title != "喜剧 - 主站" {
		t.Fatalf("title = %q, want 喜剧 - 主站", meta.Title)
	}
	if meta.Canonical != "https://main.example/type/drama.html" {
		t.Fatalf("canonical = %q, want https://main.example/type/drama.html", meta.Canonical)
	}
}

func testMetaTypeIDMode0(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{types: map[string]fakeType{"drama": {id: 5, name: "喜剧"}}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	// type_id_mode=0：{en} 取数字主键，canonical 必须重新编码为 /type/5.html
	// （与 sitemap buildContentPath 的 resolveAlias('type', id, rawAlias) 同址）。
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/type/5.html", nil)
	if err != nil {
		t.Fatalf("Meta(/type/5.html) = %v", err)
	}
	if meta.Title != "喜剧 - 主站" {
		t.Fatalf("title = %q, want 喜剧 - 主站", meta.Title)
	}
	if meta.Canonical != "https://main.example/type/5.html" {
		t.Fatalf("canonical = %q, want https://main.example/type/5.html (id_mode=0 re-encode)", meta.Canonical)
	}
}

func testMetaUntrustedScheme(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{"vod:42": {Name: "星际穿越"}}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "other.example", // site.url points at a different host
		siteURL:    "https://other.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42", nil)
	if err != nil {
		t.Fatalf("Meta = %v", err)
	}
	// site.url host != canonical domain → 协议不可信 → 不生成 canonical。
	if meta.Canonical != "" {
		t.Fatalf("canonical = %q, want empty (untrusted scheme)", meta.Canonical)
	}
}

func testMetaMainDomain(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{"vod:42": {Name: "星际穿越"}}}
	domains := &fakeDomains{
		rows: []seo.DomainRow{
			{Domain: "m.example", BindType: seo.BindTypeMobile},
			{Domain: "main.example", BindType: seo.BindTypeSite},
		},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42", nil)
	if err != nil {
		t.Fatalf("Meta = %v", err)
	}
	if meta.Canonical != "https://main.example/vod/42.html" {
		t.Fatalf("canonical = %q, want main domain (not mobile)", meta.Canonical)
	}
	if len(meta.Alternate) != 1 || meta.Alternate[0].Domain != "m.example" {
		t.Fatalf("alternate = %+v, want m.example", meta.Alternate)
	}
}

func testMetaMobileAlternate(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{"vod:42": {Name: "星际穿越"}}}
	domains := &fakeDomains{
		rows: []seo.DomainRow{
			{Domain: "main.example", BindType: seo.BindTypeSite},
			{Domain: "m.example", BindType: seo.BindTypeMobile},
		},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42", nil)
	if err != nil {
		t.Fatalf("Meta = %v", err)
	}
	if len(meta.Alternate) != 1 {
		t.Fatalf("alternate = %+v, want 1 entry", meta.Alternate)
	}
	a := meta.Alternate[0]
	if a.Domain != "m.example" || a.Href != "https://m.example/vod/42.html" || a.Media != "only screen and (max-width: 640px)" {
		t.Fatalf("alternate = %+v", a)
	}
}

func testHreflangSingleLanguage(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{"vod:42": {Name: "星际穿越"}}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42", nil)
	if err != nil {
		t.Fatalf("Meta = %v", err)
	}
	if meta.Hreflang != nil {
		t.Fatalf("hreflang = %+v, want nil (single-language site)", meta.Hreflang)
	}
}

func testHreflangMultipleLanguages(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{"vod:42": {Name: "星际穿越"}}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, content, domains, Langs{Enabled: []string{"zh-Hans", "en"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42", nil)
	if err != nil {
		t.Fatalf("Meta = %v", err)
	}
	want := []Hreflang{
		{Lang: "zh-Hans", Href: "https://main.example/vod/42.html"},
		{Lang: "en", Href: "https://main.example/en/vod/42.html"},
		{Lang: "x-default", Href: "https://main.example/vod/42.html"},
	}
	if len(meta.Hreflang) != len(want) {
		t.Fatalf("hreflang = %+v, want %+v", meta.Hreflang, want)
	}
	for i := range want {
		if meta.Hreflang[i] != want[i] {
			t.Fatalf("hreflang[%d] = %+v, want %+v", i, meta.Hreflang[i], want[i])
		}
	}
}

func testHreflangHomeMultipleLanguages(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, &fakeContentStore{}, domains, Langs{Enabled: []string{"zh-Hans", "en"}, Default: "zh-Hans"})

	// home uses the bare root as its hreflang base (v11 buildHreflang 固定根路径基准).
	meta, err := svc.Meta(context.Background(), "/", nil)
	if err != nil {
		t.Fatalf("Meta(/) = %v", err)
	}
	want := []Hreflang{
		{Lang: "zh-Hans", Href: "https://main.example/"},
		{Lang: "en", Href: "https://main.example/en"},
		{Lang: "x-default", Href: "https://main.example/"},
	}
	if len(meta.Hreflang) != len(want) {
		t.Fatalf("hreflang = %+v, want %+v", meta.Hreflang, want)
	}
	for i := range want {
		if meta.Hreflang[i] != want[i] {
			t.Fatalf("hreflang[%d] = %+v, want %+v", i, meta.Hreflang[i], want[i])
		}
	}
}

func testHreflangOtherRoute(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	svc := newHarness(urlrule.DefaultConfig(), sites, &fakeContentStore{}, domains, Langs{Enabled: []string{"zh-Hans", "en"}, Default: "zh-Hans"})

	// /search is unparseable by url_rule → "other" → home bucket, no hreflang.
	meta, err := svc.Meta(context.Background(), "/search", nil)
	if err != nil {
		t.Fatalf("Meta(/search) = %v", err)
	}
	if meta.Hreflang != nil {
		t.Fatalf("hreflang = %+v, want nil for other route", meta.Hreflang)
	}
}

// testG06CanonicalSitemap is the G6 acceptance: the SEO canonical and the
// sitemap <loc> share the same url_rule builder, so for the same content they
// are the same address (v11 UrlRuleAddressConsistencyHttpTest).
func testG06CanonicalSitemap(t *testing.T) {
	sites := &fakeSiteStore{def: SiteInfo{Name: "主站"}}
	content := &fakeContentStore{details: map[string]DetailValues{"vod:42": {Name: "星际穿越"}}}
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	cfg := urlrule.DefaultConfig()
	urlRule := urlrule.New(cfg, nil)
	svc := newHarness(cfg, sites, content, domains, Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	meta, err := svc.Meta(context.Background(), "/vod/42.html", nil)
	if err != nil {
		t.Fatalf("Meta = %v", err)
	}

	// The sitemap builder produces the content path through the same
	// url_rule.Build (SitemapBuildService::buildContentPath).
	sitemapPath, err := urlRule.Build(context.Background(), urlrule.KindVod, urlrule.Params{"id": int64(42)})
	if err != nil {
		t.Fatalf("urlrule.Build(vod, 42) = %v", err)
	}
	want := "https://main.example" + sitemapPath
	if meta.Canonical != want {
		t.Fatalf("canonical = %q, want sitemap address %q", meta.Canonical, want)
	}
}
