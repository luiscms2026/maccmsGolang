package pageseo

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/robots"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemap"
)

// int64Ptr builds a bind_id value for a domain row.
func int64Ptr(v int64) *int64 { return &v }

// sink is an in-memory sitemap.Sink that records the written objects in order,
// standing in for the object-storage default disk without touching the
// filesystem or network. All data is synthetic.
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

// baseURL is a synthetic robots.BaseURLProvider.
type baseURL struct{ url string }

func (b baseURL) PublicBaseURL(context.Context) (string, error) { return b.url, nil }

// TestD05 is the D05 domain entry. It runs the acceptance slices this
// integration package owns: G06 (sitemap address consistency with canonical)
// and the robots "Sitemap:" line consistency that anchors the same canonical
// domain + object key (docs/reference/domains/05-ssr.md G2/G6).
func TestD05(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("sitemap_canonical_byte_identical", testD05G06SitemapCanonicalByteIdentical)
		t.Run("sitemap_uses_canonical_domain_not_mobile", testD05G06SitemapUsesCanonicalDomain)
		t.Run("concrete_site_resolves_own_domain", testD05G06ConcreteSite)
		t.Run("untrusted_scheme_or_domain_degrades", testD05G06UntrustedDegrades)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("robots_sitemap_line_matches_index_key", testD05G02RobotsSitemapLineMatchesIndexKey)
		t.Run("sitemap_index_url_degrades_unconfigured", testD05G02SitemapIndexURLDegrades)
	})
}

// testD05G06SitemapCanonicalByteIdentical is the core G6 acceptance: build a
// sitemap through the real sitemap.ShardBuffer from Address.SitemapURL, then
// verify every <loc> is byte-identical to Address.CanonicalURL for the same
// content path (v11 UrlRuleAddressConsistencyHttpTest.php 第 1、3 步).
func testD05G06SitemapCanonicalByteIdentical(t *testing.T) {
	rows := []seo.DomainRow{
		{Domain: "main.example", BindType: seo.BindTypeSite},
		{Domain: "m.example", BindType: seo.BindTypeMobile},
	}
	a := NewAddress(rows, "", "https", nil)

	// v11 的 site 域 sitemap 收首页 + 分类 + 影片，路径来自同一 url_rule；
	// 这里把已由 url_rule 生成的路径直接交给共享构造器。
	paths := []string{"/", "/type/drama.html", "/film/42-v2.htm"}

	s := newSink()
	b := sitemap.NewShardBuffer(a.Domain(), sitemap.DefaultChunkURLLimit, sitemap.DefaultChunkByteLimit, s)
	for _, p := range paths {
		if err := b.Append(context.Background(), a.SitemapURL(p)); err != nil {
			t.Fatalf("Append(%q): %v", p, err)
		}
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	shard := string(s.objects[sitemap.ShardKey(a.Domain(), 1)])
	for _, p := range paths {
		want := a.CanonicalURL(p)
		// 逐字相等：sitemap <loc> 与 canonical 是同一个地址（两两互比，而非
		// 各自等于同一字面量）。
		if got := a.SitemapURL(p); got != want {
			t.Fatalf("SitemapURL(%q) = %q, want canonical %q", p, got, want)
		}
		// 这些路径无 &，XML 转义为恒等；断言分片里真实出现该 <loc>。
		if !strings.Contains(shard, "<loc>"+want+"</loc>") {
			t.Fatalf("shard missing <loc>%s</loc>:\n%s", want, shard)
		}
	}

	// 分片对象键按 canonical 域命名（与 canonical 同域，不按移动域）。
	if got := sitemap.ShardKey(a.Domain(), 1); got != "sitemaps/main.example/sitemap-1.xml" {
		t.Fatalf("shard key = %q, want sitemaps/main.example/sitemap-1.xml", got)
	}
}

// testD05G06SitemapUsesCanonicalDomain pins v11 取舍 7 + G6 的域侧约定：canonical
// 恒取 bind_type=site 主域，sitemap 的 site 域用同一个 canonical 域，绝不
// 采信移动域或原始 Host（本构造器结构性没有 Host 输入）。
func testD05G06SitemapUsesCanonicalDomain(t *testing.T) {
	rows := []seo.DomainRow{
		{Domain: "main.example", BindType: seo.BindTypeSite},
		{Domain: "m.example", BindType: seo.BindTypeMobile},
	}
	a := NewAddress(rows, "", "https", nil)

	if a.Domain() != "main.example" {
		t.Fatalf("Domain() = %q, want main.example (first bind_type=site row)", a.Domain())
	}
	if got := seo.MobileDomain(rows, nil); got != "m.example" {
		t.Fatalf("MobileDomain() = %q, want m.example", got)
	}

	got := a.SitemapURL("/film/42-v2.htm")
	if !strings.Contains(got, "main.example") {
		t.Fatalf("sitemap URL must use the canonical main domain, got %q", got)
	}
	if strings.Contains(got, "m.example") {
		t.Fatalf("sitemap URL must not use the mobile domain, got %q", got)
	}
}

// testD05G06ConcreteSite pins v11 canonicalDomain(?int $siteId): a concrete
// site resolves its own bind_type=site row (no fallback to the first site row
// or mainDomain), and an unbound site yields no domain/address.
func testD05G06ConcreteSite(t *testing.T) {
	rows := []seo.DomainRow{
		{Domain: "main.example", BindType: seo.BindTypeSite},
		{Domain: "site-a.example", BindType: seo.BindTypeSite, BindID: int64Ptr(7)},
		{Domain: "site-b.example", BindType: seo.BindTypeSite, BindID: int64Ptr(8)},
	}

	if got := NewAddress(rows, "", "https", nil).Domain(); got != "main.example" {
		t.Fatalf("default site Domain() = %q, want main.example", got)
	}
	concrete := NewAddress(rows, "", "https", int64Ptr(7))
	if concrete.Domain() != "site-a.example" {
		t.Fatalf("site 7 Domain() = %q, want site-a.example", concrete.Domain())
	}
	if got := concrete.CanonicalURL("/film/7-v2.htm"); got != "https://site-a.example/film/7-v2.htm" {
		t.Fatalf("site 7 canonical = %q", got)
	}

	// 未绑定具体站点不回落主域（v11 无回落），也不生成地址。
	unbound := NewAddress(rows, "", "https", int64Ptr(99))
	if unbound.Domain() != "" {
		t.Fatalf("unbound site Domain() = %q, want empty (no fallback)", unbound.Domain())
	}
	if unbound.SitemapURL("/x") != "" {
		t.Fatalf("unbound site SitemapURL = %q, want empty", unbound.SitemapURL("/x"))
	}
}

// testD05G06UntrustedDegrades pins v11's "协议不可信/无域时不生成地址"降级：
// 空 scheme 或空 canonical 域 ⇒ 空 URL，绝不猜 https 或回显路径。
func testD05G06UntrustedDegrades(t *testing.T) {
	// 协议不可信（scheme=""）。
	a := NewAddress([]seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}}, "", "", nil)
	if a.SitemapURL("/") != "" || a.CanonicalURL("/") != "" {
		t.Fatalf("untrusted scheme must degrade to empty URL, got SitemapURL=%q CanonicalURL=%q",
			a.SitemapURL("/"), a.CanonicalURL("/"))
	}

	// 无 site 行且 site.url 主域为空 ⇒ 无 canonical 域。
	b := NewAddress(nil, "", "https", nil)
	if b.Domain() != "" || b.SitemapURL("/") != "" {
		t.Fatalf("no canonical domain must degrade, Domain=%q URL=%q", b.Domain(), b.SitemapURL("/"))
	}

	// 无 site 行但 site.url 主域可用 ⇒ 回落主域（v11 canonicalDomain 回落）。
	c := NewAddress(nil, "main.example", "https", nil)
	if c.Domain() != "main.example" || c.CanonicalURL("/") != "https://main.example/" {
		t.Fatalf("fallback to mainDomain failed: Domain=%q URL=%q", c.Domain(), c.CanonicalURL("/"))
	}
}

// testD05G02SitemapIndexURLDegrades pins the v11 SitemapObjectKeys::
// publicBaseUrl() null semantics (object-storage public base URL unset ⇒ no
// absolute index address, so robots omits the Sitemap: line) and the matching
// degradation when the canonical domain is empty. The positive anchor is
// already covered by robots_sitemap_line_matches_index_key; this subtest only
// adds the failure path.
func testD05G02SitemapIndexURLDegrades(t *testing.T) {
	a := NewAddress([]seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}}, "", "https", nil)

	// 对象存储 base URL 未配置 ⇒ 无绝对索引地址（v11 publicBaseUrl(): null）。
	if got := a.SitemapIndexURL(""); got != "" {
		t.Fatalf("SitemapIndexURL(\"\") = %q, want empty (unconfigured disk)", got)
	}
	// 仅斜杠的 URL 去尾后为空 ⇒ 同样降级，不产出带双斜杠的畸形地址。
	if got := a.SitemapIndexURL("///"); got != "" {
		t.Fatalf("SitemapIndexURL(\"///\") = %q, want empty", got)
	}

	// canonical 域为空（无可解析域）⇒ 无绝对索引地址，即使 base URL 可用。
	empty := NewAddress(nil, "", "https", nil)
	if got := empty.SitemapIndexURL("https://static.example"); got != "" {
		t.Fatalf("empty-domain SitemapIndexURL = %q, want empty", got)
	}
}

// testD05G02RobotsSitemapLineMatchesIndexKey anchors R09 P2: robots.Service 内联
// 的 "Sitemap:" 行必须与本切片 SitemapIndexURL（同一 canonical 域 + 同一
// sitemap.IndexKey 约定）逐字一致，且移动域不附 Sitemap 行。
func testD05G02RobotsSitemapLineMatchesIndexKey(t *testing.T) {
	rows := []seo.DomainRow{
		{Domain: "main.example", BindType: seo.BindTypeSite},
		{Domain: "m.example", BindType: seo.BindTypeMobile},
	}
	a := NewAddress(rows, "", "https", nil)

	// R09 P2 注 1：robots.Service 信任 BaseURLProvider 已去尾斜杠（实现
	// SitemapObjectKeys::publicBaseUrl() 语义）。正确的接线应把 publicBaseUrl()
	// 的去尾斜杠结果交给 provider，因此这里喂给 robots 的是去斜杠后的值。
	svc := robots.New(baseURL{url: "https://static.example"})

	got, err := svc.Render(context.Background(), robots.DomainContext{
		Domain:   a.Domain(),
		BindType: robots.BindTypeSite,
		Matched:  true,
	})
	if err != nil {
		t.Fatalf("Render(site): %v", err)
	}

	// 本切片 SitemapIndexURL 对原始 disk URL 自行去尾斜杠（sitemap.
	// PublicBaseURL），与去斜杠后的 provider 值收敛到同一行。
	want := "Sitemap: " + a.SitemapIndexURL("https://static.example/")
	if !strings.Contains(got, want) {
		t.Fatalf("robots = %q, want to contain %q", got, want)
	}
	if a.SitemapIndexPath() != "sitemaps/main.example/sitemap-index.xml" {
		t.Fatalf("SitemapIndexPath() = %q", a.SitemapIndexPath())
	}
	if a.SitemapIndexURL("https://static.example/") != "https://static.example/sitemaps/main.example/sitemap-index.xml" {
		t.Fatalf("SitemapIndexURL() = %q", a.SitemapIndexURL("https://static.example/"))
	}

	// 反例：移动域 robots 不得出现 Sitemap 行（v11 取舍 7）。
	mobile, err := svc.Render(context.Background(), robots.DomainContext{
		Domain:   "m.example",
		BindType: robots.BindTypeMobile,
		IsMobile: true,
		Matched:  true,
	})
	if err != nil {
		t.Fatalf("Render(mobile): %v", err)
	}
	if strings.Contains(mobile, "Sitemap:") {
		t.Fatalf("mobile robots must not contain Sitemap:, got %q", mobile)
	}
	if !strings.Contains(mobile, "Allow: /") {
		t.Fatalf("mobile robots must stay crawlable (Allow: /), got %q", mobile)
	}
}
