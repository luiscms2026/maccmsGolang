package actor

import (
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// renderIndex renders a page.Model through the exported RenderIndex entrypoint.
func renderIndex(t *testing.T, m page.Model) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderIndex(&sb, m); err != nil {
		t.Fatalf("RenderIndex: %v", err)
	}
	return sb.String()
}

// renderDetail renders a page.Model through the exported RenderDetail entrypoint.
func renderDetail(t *testing.T, m page.Model) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetail(&sb, m); err != nil {
		t.Fatalf("RenderDetail: %v", err)
	}
	return sb.String()
}

// TestRenderIndexModelAdaptsActorData drives the exported RenderIndex with a
// fully populated page.Model (page.Data.Actors projection) and asserts the
// adapter maps the shared SEO fields plus the actor-specific projection into
// real, escaped, no-JS first-screen HTML.
func TestRenderIndexModelAdaptsActorData(t *testing.T) {
	got := renderIndex(t, page.Model{
		Title:       `合成 <演员> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/actor?letter=A&page=1",
		Robots:      "index,follow",
		Data: page.Data{
			Actors: &page.ActorData{
				SiteName: "看剧站",
				Lang:     "zh-Hans",
				Keywords: "演员,明星",
				Alternates: []page.ActorAlternate{
					{Lang: "zh-Hans", Href: "/actor"},
					{Lang: "en", Href: "/en/actor"},
				},
				ListQuery: map[string]string{"letter": "A"},
				Pagination: page.ActorPagination{
					Page: 2, PerPage: 20, Total: 50, TotalPages: 3,
				},
				Items: []page.ActorCard{
					{ID: 1, Name: "张三 <b>危险</b>", URL: "/play/1/1/1.html", Pic: "/pic/1.jpg", Remarks: "内地 & 热", Blurb: "老戏骨", Area: "内地"},
					{ID: 2, Name: "李四 & 王五"},
				},
			},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;演员&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("m.Title + site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("m.Title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("m.Description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="演员,明星">`) {
		t.Errorf("actors.keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/actor?letter=A&amp;page=1">`) {
		t.Errorf("m.Canonical (amp escaped) missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("m.Robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("actors.lang missing from <html>:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/actor">`) {
		t.Errorf("actors.alternates missing:\n%s", got)
	}

	// Items adapt to the kanju list cards: URL/pic/remarks/blurb/area are
	// rendered and escaped; the card link is the server-resolved URL.
	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("item URL missing:\n%s", got)
	}
	if !strings.Contains(got, "张三 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "内地 &amp; 热") {
		t.Errorf("escaped remarks missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">老戏骨</span>`) {
		t.Errorf("blurb meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/2/1/1.html"`) {
		t.Errorf("url_play fallback for a card without URL missing:\n%s", got)
	}

	// Pagination adapts page/per_page/total/total_pages.
	if !strings.Contains(got, `<span class="k-pager__now">2 / 3</span>`) {
		t.Errorf("pagination page/total_pages not adapted:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=1" data-k-page="1">上一页`) {
		t.Errorf("prev pager link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=3" data-k-page="3">下一页`) {
		t.Errorf("next pager link missing:\n%s", got)
	}
}

// TestRenderIndexNilActors asserts a missing page.Data.Actors projection
// renders the server-side empty state (no grid/pager, no panic) rather than
// erroring, so a non-actor page model degrades gracefully.
func TestRenderIndexNilActors(t *testing.T) {
	got := renderIndex(t, page.Model{Title: "演员", Data: page.Data{}})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("nil Actors must render the empty-list placeholder:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") || strings.Contains(got, "k-pager") {
		t.Errorf("nil Actors must not render grid/cards/pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("nil Actors first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>演员</title>") {
		t.Errorf("m.Title must be used even with nil Actors:\n%s", got)
	}
}

// TestRenderDetailModelAdaptsActorData drives the exported RenderDetail with a
// fully populated page.Model and asserts the actor profile (name, cover,
// remarks, class tags, area, blurb, content) is mapped and escaped, with the
// pic→pic_thumb and blurb→sub fallbacks applied.
func TestRenderDetailModelAdaptsActorData(t *testing.T) {
	got := renderDetail(t, page.Model{
		Description: "合成描述",
		Canonical:   "https://example.test/actor/1.html",
		Robots:      "index,follow",
		Data: page.Data{
			Actors: &page.ActorData{
				SiteName:   "看剧站",
				Lang:       "zh-Hant",
				Keywords:   "演员,明星",
				Alternates: []page.ActorAlternate{{Lang: "en", Href: "/en/actor/1.html"}},
				Actor: &page.ActorCard{
					ID:       1,
					Name:     `合成 <演员> "姓名" & 详情`,
					PicThumb: "/pic/thumb.jpg", // Pic empty → PicThumb fallback
					Remarks:  "热播",
					Classes:  []string{"剧情", "悬疑"},
					Area:     "大陆",
					Sub:      "别名简介", // Blurb empty → Sub fallback
					Content:  "详情 <img src=x onerror=alert(1)> & 正文",
				},
				// v11 kanju actor detail never renders related_vods/roles.
				RelatedVods: []page.ActorCard{{ID: 9, Name: "作品", URL: "/play/9/1/1.html"}},
				Roles:       []page.ActorCard{{ID: 10, Name: "角色", URL: "/play/10/1/1.html"}},
			},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("actors.lang missing from <html>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="演员,明星">`) {
		t.Errorf("actors.keywords missing from detail <head>:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/actor/1.html">`) {
		t.Errorf("actors.alternates missing from detail <head>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}

	const escaped = "合成 &lt;演员&gt; &#34;姓名&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped actor name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("document title (name - site) missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/thumb.jpg" alt="`+escaped+`"`) {
		t.Errorf("pic_thumb fallback cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__tag">热播</span>`) {
		t.Errorf("remarks tag missing:\n%s", got)
	}
	for _, tag := range []string{"剧情", "悬疑"} {
		if !strings.Contains(got, "<span>"+tag+"</span>") {
			t.Errorf("class tag %q missing:\n%s", tag, got)
		}
	}
	if !strings.Contains(got, `<p class="k-detail__sub">大陆</p>`) {
		t.Errorf("area meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">别名简介</p>`) {
		t.Errorf("sub fallback blurb line missing:\n%s", got)
	}
	if !strings.Contains(got, "详情 &lt;img src=x onerror=alert(1)&gt; &amp; 正文") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("content markup must be escaped:\n%s", got)
	}

	// v11 kanju actor detail renders no related grid even though the
	// projection carries related_vods/roles.
	if strings.Contains(got, "k-sec") || strings.Contains(got, "相关结果") {
		t.Errorf("kanju actor detail must not render the related grid:\n%s", got)
	}
	if strings.Contains(got, "/play/9/1/1.html") || strings.Contains(got, "/play/10/1/1.html") {
		t.Errorf("related_vods/roles must not leak into the kanju detail output:\n%s", got)
	}
}

// TestRenderDetailNilActors asserts a missing page.Data.Actors projection
// renders the actor detail fallback (bar title "演员详情" + placeholder
// poster) without panicking.
func TestRenderDetailNilActors(t *testing.T) {
	got := renderDetail(t, page.Model{Title: "演员详情", Data: page.Data{}})

	if !strings.Contains(got, `<span class="k-page__bar-title">演员详情</span>`) {
		t.Errorf("nil Actors detail fallback bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">演员详情</h1>`) {
		t.Errorf("nil Actors detail fallback h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("nil Actors detail placeholder poster missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("nil Actors detail first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderDetailPicAndBlurbPrecedence asserts the explicit Pic/Blurb win over
// PicThumb/Sub (v11 `pic|default(pic_thumb)` and `blurb|default(sub)`).
func TestRenderDetailPicAndBlurbPrecedence(t *testing.T) {
	got := renderDetail(t, page.Model{Data: page.Data{Actors: &page.ActorData{
		Actor: &page.ActorCard{
			Name:     "演员",
			Pic:      "/pic/main.jpg",
			PicThumb: "/pic/thumb.jpg",
			Blurb:    "正式简介",
			Sub:      "别名简介",
		},
	}}})

	if !strings.Contains(got, `<img src="/pic/main.jpg"`) {
		t.Errorf("explicit Pic must win over PicThumb:\n%s", got)
	}
	if strings.Contains(got, `/pic/thumb.jpg`) {
		t.Errorf("PicThumb must not render when Pic is set:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">正式简介</p>`) {
		t.Errorf("explicit Blurb must win over Sub:\n%s", got)
	}
	if strings.Contains(got, "别名简介") {
		t.Errorf("Sub must not render when Blurb is set:\n%s", got)
	}
}

// TestRenderDetailUnsafeSchemeNeutralized asserts an unsafe scheme in a
// resolved card URL is neutralized by html/template rather than emitted.
func TestRenderDetailUnsafeSchemeNeutralized(t *testing.T) {
	got := renderDetail(t, page.Model{Data: page.Data{Actors: &page.ActorData{
		Actor: &page.ActorCard{Name: "演员", URL: "javascript:alert(1)"},
	}}})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}
