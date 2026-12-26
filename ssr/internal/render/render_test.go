package render

import (
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func TestProjectedImages(t *testing.T) {
	for _, name := range []string{"default/actor/detail", "kanju/actor/detail", "lulu/actor/detail", "page.html"} {
		const pic = "https://images.example/portrait"
		const body = `<p>Bio<img src="/cms/proxy?u=https://images.example/inline"></p>`
		m := page.Model{Template: name, Title: "Alex", Data: page.Data{BodyHTML: body}}
		if name == "page.html" {
			m.Data.Cover = pic
		} else {
			m.Data.Actors = &page.ActorData{Actor: &page.ActorCard{ID: 1, Name: "Alex", Pic: pic, Content: "Bio"}}
		}
		var out strings.Builder
		if err := Render(&out, m); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `src="`+pic+`"`) || strings.Count(out.String(), body) != 1 {
			t.Fatalf("%s: missing projected images: %s", name, out.String())
		}
	}
}

func TestRenderProjectedHead(t *testing.T) {
	const social = `<meta property="og:type" content="profile"><script type="application/ld+json">{"@type":"Person"}</script>`
	for _, name := range []string{"page.html", "default/actor/detail", "lulu/actor/detail"} {
		m := page.Model{Template: name, Title: "Alex", Social: social, DocumentTitle: `AI </title>`, Keywords: `A&B`}
		if name != "page.html" {
			m.Data.Actors = &page.ActorData{Actor: &page.ActorCard{ID: 1, Name: "Alex", Pic: "/local.jpg"}}
		}
		var out strings.Builder
		if err := Render(&out, m); err != nil {
			t.Fatal(err)
		}
		head, _, ok := strings.Cut(out.String(), "</head>")
		if !ok || !strings.Contains(head, social) || strings.Count(head, `property="og:type"`) != 1 || strings.Contains(head, `property="og:image"`) {
			t.Fatalf("%s: missing or duplicated social projection: %s", name, head)
		}
		if name == "page.html" && (!strings.Contains(head, `<title>AI &lt;/title&gt;</title>`) || !strings.Contains(head, `name="keywords" content="A&amp;B"`) || !strings.Contains(out.String(), `<h1>Alex</h1>`)) {
			t.Fatal(out.String())
		}
	}
}

func TestRenderEscapesAndRenders(t *testing.T) {
	var sb strings.Builder
	err := Render(&sb, page.Model{
		Template:  "page.html",
		Title:     "合成 <标题>",
		Canonical: "https://example.test/x.html",
		Data: page.Data{
			Items: []page.Item{{Title: "项 <b>1</b>", URL: "/p/1"}},
		},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := sb.String()
	if !strings.Contains(got, "合成 &lt;标题&gt;") {
		t.Errorf("title not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>1</b>") {
		t.Errorf("item markup not escaped:\n%s", got)
	}
}

// TestRenderNoJSFirstScreenTitle asserts the title is present and escaped in
// both <title> and <h1>, served server-side without any <script> dependency.
func TestRenderNoJSFirstScreenTitle(t *testing.T) {
	const title = `合成 <影片> "标题" & 详情`
	var sb strings.Builder
	if err := Render(&sb, page.Model{Template: "page.html", Title: title}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := sb.String()

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	// html/template escapes < > & " in text context.
	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1>"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderBodyContentNoJS asserts first-screen body items are escaped and the
// empty-list fallback is rendered, all without JavaScript.
func TestRenderBodyContentNoJS(t *testing.T) {
	var sb strings.Builder
	if err := Render(&sb, page.Model{
		Template: "page.html",
		Title:    "列表页",
		Data: page.Data{
			Items: []page.Item{
				{Title: "第一集 <b>危险</b>", URL: "/play/1.html"},
				{Title: "第二集 & 续集", URL: "/play/2.html"},
			},
		},
	}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := sb.String()

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("body must not depend on JavaScript:\n%s", got)
	}

	// Empty list falls back to the server-rendered placeholder.
	var empty strings.Builder
	if err := Render(&empty, page.Model{Template: "page.html", Title: "空列表"}); err != nil {
		t.Fatalf("Render empty: %v", err)
	}
	if !strings.Contains(empty.String(), "暂无内容") {
		t.Errorf("empty-list placeholder missing:\n%s", empty.String())
	}
}

// TestRenderLinkEscaping asserts attribute URLs are escaped and unsafe schemes
// are neutralized by html/template's contextual URL filtering.
func TestRenderLinkEscaping(t *testing.T) {
	var sb strings.Builder
	if err := Render(&sb, page.Model{
		Template:  "page.html",
		Title:     "链接页",
		Canonical: "https://example.test/x.html?a=1&b=2",
		Data: page.Data{
			Items: []page.Item{
				{Title: "带参数", URL: "/p/1?x=1&y=2"},
				{Title: "危险协议", URL: "javascript:alert(1)"},
			},
			Prev: "/list?page=1&sort=desc",
			Next: "/list?page=3&sort=desc",
		},
	}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := sb.String()

	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/x.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `rel="prev" href="/list?page=1&amp;sort=desc"`) {
		t.Errorf("ampersand in prev href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/list?page=3&amp;sort=desc"`) {
		t.Errorf("ampersand in next href not escaped:\n%s", got)
	}
	// html/template replaces unsafe URL schemes with #ZgotmplZ instead of
	// emitting an executable javascript: link.
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderUnknownTemplate(t *testing.T) {
	var sb strings.Builder
	err := Render(&sb, page.Model{Template: "missing.html", Title: "x"})
	if err == nil {
		t.Fatal("expected error for unknown template")
	}
	if !strings.Contains(err.Error(), "unknown template") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestRenderDispatchesActorTemplates proves the shared dispatcher routes the
// <theme>/actor/{index,detail} template names to the per-theme actor adapter
// entrypoints (default/kanju/lulu), rendering a real first screen from the
// shared page.Model (not the generic templates/*.html lookup).
func TestRenderDispatchesActorTemplates(t *testing.T) {
	cases := []struct {
		template string
		want     string
	}{
		{"default/actor/index", "演员"},
		{"default/actor/detail", "演员"},
		{"kanju/actor/index", "演员"},
		{"kanju/actor/detail", "演员"},
		{"lulu/actor/index", "演员"},
		{"lulu/actor/detail", "演员"},
	}
	for _, c := range cases {
		var sb strings.Builder
		path := "/actor?by=time&page=2"
		if strings.HasSuffix(c.template, "/detail") {
			path = "/actor/1.html"
		}
		m := page.Model{
			Template:  c.template,
			Canonical: path,
			Title:     "演员",
			Data: page.Data{Actors: &page.ActorData{
				Alternates: []page.ActorAlternate{{Lang: "en", Href: "/en" + path}},
				SiteName:   "主站",
				Lang:       "zh-Hans",
				Items:      []page.ActorCard{{ID: 1, Name: "测试演员", URL: "/actor/1.html"}},
				Actor:      &page.ActorCard{ID: 1, Name: "测试演员", URL: "/actor/1.html"},
			}},
		}
		if err := Render(&sb, m); err != nil {
			t.Fatalf("Render(%s): %v", c.template, err)
		}
		href := strings.ReplaceAll(path, "&", "&amp;")
		if !strings.Contains(sb.String(), `rel="canonical" href="`+href+`"`) ||
			!strings.Contains(sb.String(), `rel="alternate" hreflang="en" href="/en`+href+`"`) {
			t.Fatalf("Render(%s) lost relative links: %s", c.template, sb.String())
		}
		if !strings.Contains(sb.String(), c.want) {
			t.Fatalf("Render(%s) missing %q:\n%s", c.template, c.want, sb.String())
		}
		if strings.Contains(sb.String(), "<script") {
			t.Fatalf("Render(%s) first screen must not depend on JS", c.template)
		}
	}
}
