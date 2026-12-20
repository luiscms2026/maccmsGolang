package mediaintropanel

import (
	"bytes"
	"strings"
	"testing"
)

// helpers ---------------------------------------------------------------------

func render(t *testing.T, p Props, s Subject, r *Resolvers) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p, s, r); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func knownAll() *Resolvers {
	return &Resolvers{LangKnown: func(title, lang string) bool { return true }}
}

func knownLang(lang string) *Resolvers {
	return &Resolvers{LangKnown: func(title, l string) bool { return l == lang }}
}

// schema ----------------------------------------------------------------------

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 2 {
		t.Fatalf("Schema() has %d props, want 2", len(s))
	}
	title, ok := s["title"]
	if !ok || title.Type != "string" || title.Trait != "title" {
		t.Fatalf("title schema = %+v, want string/title", title)
	}
	if title.Default != "剧情简介" {
		t.Fatalf("title default = %v, want 剧情简介", title.Default)
	}
	lang, ok := s["title_lang"]
	if !ok || lang.Type != "string" || lang.Trait != "title_lang" {
		t.Fatalf("title_lang schema = %+v, want string/title_lang", lang)
	}
	if lang.Default != "string_vod_synopsis" {
		t.Fatalf("title_lang default = %v, want string_vod_synopsis", lang.Default)
	}
	if _, ok := s["id"]; ok {
		t.Fatalf("id must not be in Schema() (not declared in component.json)")
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "media_intro_panel" {
		t.Fatalf("ID = %q, want media_intro_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_media_intro_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("category/kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if len(m.Context.PageTypes) != 2 || m.Context.PageTypes[0] != "detail" || m.Context.PageTypes[1] != "play" {
		t.Fatalf("pageTypes = %v, want [detail play]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Context.Requires)
	}
	if len(m.Props) != 2 {
		t.Fatalf("meta props = %d, want 2", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	want := Props{Title: "剧情简介", TitleLang: "string_vod_synopsis", ID: "media-intro"}
	if p != want {
		t.Fatalf("DefaultProps() = %+v, want %+v", p, want)
	}
}

// normalize -------------------------------------------------------------------

func TestNormalizeProps(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*Props)
		want  func(*Props)
	}{
		{"defaults unchanged", func(*Props) {}, func(*Props) {}},
		{"empty title falls back", func(p *Props) { p.Title = "" }, func(*Props) {}},
		{"empty title_lang falls back", func(p *Props) { p.TitleLang = "" }, func(*Props) {}},
		{"empty id falls back", func(p *Props) { p.ID = "" }, func(*Props) {}},
		{"whitespace title kept verbatim (no trim)", func(p *Props) { p.Title = "  " }, func(p *Props) { p.Title = "  " }},
		{"custom values preserved", func(p *Props) { p.Title = "简介"; p.TitleLang = "x"; p.ID = "intro" },
			func(p *Props) { p.Title = "简介"; p.TitleLang = "x"; p.ID = "intro" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := DefaultProps()
			c.tweak(&in)
			got := NormalizeProps(in)
			want := DefaultProps()
			c.want(&want)
			if got != want {
				t.Fatalf("NormalizeProps() = %+v, want %+v", got, want)
			}
		})
	}
}

// subject content precedence --------------------------------------------------

func TestSubjectContentPrecedence(t *testing.T) {
	if got := (Subject{}).Content(); got != "" {
		t.Fatalf("empty subject Content() = %q, want empty", got)
	}
	if got := (Subject{VodContent: "v", ArtContent: "a", MangaContent: "m"}).Content(); got != "v" {
		t.Fatalf("Content() = %q, want vod first", got)
	}
	if got := (Subject{ArtContent: "a", MangaContent: "m"}).Content(); got != "a" {
		t.Fatalf("Content() = %q, want art when vod empty", got)
	}
	if got := (Subject{MangaContent: "m"}).Content(); got != "m" {
		t.Fatalf("Content() = %q, want manga fallback", got)
	}
}

// render ----------------------------------------------------------------------

func TestRenderVodContent(t *testing.T) {
	out := render(t, DefaultProps(), Subject{VodContent: "<p>剧情</p>"}, knownAll())
	for _, want := range []string{
		`<section class="pb-media-intro media-panel media-panel--cinema" id="media-intro">`,
		`<h2 class="media-panel__title" data-lang="string_vod_synopsis">剧情简介</h2>`,
		`<div class="media-panel__body"><p>剧情</p></div>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "data-component") {
		t.Errorf("v11 media_intro_panel has no data-component attribute:\n%s", out)
	}
}

func TestRenderArtAndMangaFallback(t *testing.T) {
	// vod empty -> art content used.
	out := render(t, DefaultProps(), Subject{ArtContent: "<p>文章</p>"}, nil)
	if !strings.Contains(out, `<div class="media-panel__body"><p>文章</p></div>`) {
		t.Errorf("art fallback content missing:\n%s", out)
	}
	// vod + art empty -> manga content used.
	out = render(t, DefaultProps(), Subject{MangaContent: "<p>漫画</p>"}, nil)
	if !strings.Contains(out, `<div class="media-panel__body"><p>漫画</p></div>`) {
		t.Errorf("manga fallback content missing:\n%s", out)
	}
}

func TestRenderEmptyContentWritesNothing(t *testing.T) {
	out := render(t, DefaultProps(), Subject{}, knownAll())
	if out != "" {
		t.Fatalf("empty content must render nothing, got %q", out)
	}
	// whitespace-only content is also treated as absent by the template's
	// `{% if content %}` (Twig truthiness) — but Go keeps it verbatim unless
	// empty; the v11 `|default('')` only fills the empty string, so an
	// all-whitespace rich body is still emitted as-is by the SSR layer. We only
	// assert the exact-empty case here, matching Subject.Content's contract.
	if got := (Subject{VodContent: ""}).Content(); got != "" {
		t.Fatalf("empty vod content = %q", got)
	}
}

func TestRenderCustomProps(t *testing.T) {
	p := Props{Title: "故事梗概", TitleLang: "string_gsgg", ID: "story-intro"}
	out := render(t, p, Subject{VodContent: "<p>x</p>"}, knownAll())
	if !strings.Contains(out, `id="story-intro"`) {
		t.Errorf("custom id missing:\n%s", out)
	}
	if !strings.Contains(out, `<h2 class="media-panel__title" data-lang="string_gsgg">故事梗概</h2>`) {
		t.Errorf("custom title/lang missing:\n%s", out)
	}
}

func TestRenderDataLangGate(t *testing.T) {
	// Unknown key -> no data-lang.
	out := render(t, DefaultProps(), Subject{VodContent: "<p>x</p>"}, knownLang("other"))
	if strings.Contains(out, "data-lang=") {
		t.Errorf("unknown lang must not emit data-lang:\n%s", out)
	}
	// nil resolver -> no data-lang.
	out = render(t, DefaultProps(), Subject{VodContent: "<p>x</p>"}, nil)
	if strings.Contains(out, "data-lang=") {
		t.Errorf("nil resolver must not emit data-lang:\n%s", out)
	}
	// Known key -> data-lang present.
	out = render(t, DefaultProps(), Subject{VodContent: "<p>x</p>"}, knownAll())
	if !strings.Contains(out, `data-lang="string_vod_synopsis"`) {
		t.Errorf("known lang must emit data-lang:\n%s", out)
	}
}

func TestRenderEscapesTitle(t *testing.T) {
	p := DefaultProps()
	p.Title = `<script>alert('x')</script>`
	p.TitleLang = `x" onmouseover="y`
	p.ID = `x" onfocus="y`
	out := render(t, p, Subject{VodContent: "<p>x</p>"}, knownAll())
	if strings.Contains(out, "<script>") {
		t.Errorf("title not escaped, raw <script> present:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("title not HTML-escaped:\n%s", out)
	}
	if strings.Contains(out, `onmouseover="`) || strings.Contains(out, `onfocus="`) {
		t.Errorf("title_lang / id not attribute-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&#34;") {
		t.Errorf("attribute values not quote-escaped:\n%s", out)
	}
}

func TestRenderContentVerbatim(t *testing.T) {
	// CMS-authored rich HTML must pass through verbatim (v11 |raw), never
	// escaped by the component.
	content := `<div class="intro"><strong>大胆</strong>内容</div>`
	out := render(t, DefaultProps(), Subject{VodContent: content}, nil)
	if !strings.Contains(out, content) {
		t.Errorf("rich content not emitted verbatim:\n%s", out)
	}
}

func TestRenderIDDefaultsWhenEmpty(t *testing.T) {
	// Empty id via NormalizeProps path: Render must fall back to media-intro.
	p := DefaultProps()
	p.ID = ""
	out := render(t, p, Subject{VodContent: "<p>x</p>"}, nil)
	if !strings.Contains(out, `id="media-intro"`) {
		t.Errorf("empty id must default to media-intro:\n%s", out)
	}
}
