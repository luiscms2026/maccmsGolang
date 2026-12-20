package friendlinks

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, links []Link, image ImageResolver) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, links, image); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func TestSchemaMirrorsComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("Schema() has %d props, want 1", len(s))
	}
	num, ok := s["num"]
	if !ok {
		t.Fatalf("Schema() missing num, got %v", s)
	}
	if num.Type != "number" {
		t.Fatalf("num.Type = %q, want number", num.Type)
	}
	if num.Trait != "count" {
		t.Fatalf("num.Trait = %q, want count", num.Trait)
	}
	if num.Default != 50 {
		t.Fatalf("num.Default = %v, want 50", num.Default)
	}
	if num.Min == nil || *num.Min != 1 {
		t.Fatalf("num.Min = %v, want 1", num.Min)
	}
	if num.Max == nil || *num.Max != 100 {
		t.Fatalf("num.Max = %v, want 100", num.Max)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "friend_links" {
		t.Fatalf("ID = %q, want friend_links", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_friend_links" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" {
		t.Fatalf("category/kind = %q/%q, want chrome/chrome", m.Category, m.Kind)
	}
	if !m.Palette {
		t.Fatalf("palette = false, want true")
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	got := m.Context.PageTypes
	want := []string{"home", "list", "detail", "member", "rank", "gbook"}
	if len(got) != len(want) {
		t.Fatalf("pageTypes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pageTypes[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Context.Requires)
	}
	if len(m.Props) != 1 {
		t.Fatalf("meta props = %d, want 1", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Num != 50 {
		t.Fatalf("DefaultProps().Num = %d, want 50", p.Num)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps() invalid: %v", err)
	}
}

// ---- props: Validate (sanitizer contract) vs Normalize (template chain) ----

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		num  int
		want bool // true = valid
	}{
		{"min bound valid", 1, true},
		{"default valid", 50, true},
		{"max bound valid", 100, true},
		{"zero invalid (below min)", 0, false},
		{"negative invalid", -1, false},
		{"above max invalid", 101, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := (Props{Num: c.num}).Validate()
			if c.want && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !c.want && err == nil {
				t.Fatalf("Validate() = nil, want error for num=%d", c.num)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		name string
		in   int
		want int
	}{
		{"unset zero falls back to 50", 0, 50},
		{"negative falls back to 50", -3, 50},
		{"min preserved", 1, 1},
		{"default preserved", 50, 50},
		{"max preserved", 100, 100},
		// v11 template has no upper clamp: num above max passes through
		// (the schema max is enforced by Validate, not the render path).
		{"above max not clamped", 200, 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := (Props{Num: c.in}).Normalize()
			if got.Num != c.want {
				t.Fatalf("Normalize().Num = %d, want %d", got.Num, c.want)
			}
		})
	}
}

// ---- render: positive examples ---------------------------------------------

func TestRenderTextLinks(t *testing.T) {
	links := []Link{
		{Name: "百度", URL: "https://www.baidu.com", Type: 0},
		{Name: "示例站", URL: "/friend/example", Type: 2},
	}
	out := render(t, links, nil)

	if !strings.Contains(out, `<section class="pb-friend-links" data-component="friend_links">`) {
		t.Fatalf("missing section wrapper:\n%s", out)
	}
	if !strings.Contains(out, `<h2 class="pb-friend-links__title" data-lang="string_friend_link">友情链接</h2>`) {
		t.Errorf("missing block title:\n%s", out)
	}
	if got := strings.Count(out, `<li class="pb-friend-links__item">`); got != 2 {
		t.Fatalf("item count = %d, want 2:\n%s", got, out)
	}
	// rel/target are always emitted; title only when name is non-empty.
	if !strings.Contains(out, `rel="noopener noreferrer" target="_blank"`) {
		t.Errorf("missing rel/target:\n%s", out)
	}
	if !strings.Contains(out, `title="百度"`) {
		t.Errorf("missing title:\n%s", out)
	}
	// text link renders the name as anchor content, no --logo class, no img.
	if !strings.Contains(out, `class="pb-friend-links__link" href="https://www.baidu.com"`) {
		t.Errorf("text link markup wrong:\n%s", out)
	}
	if !strings.Contains(out, `>百度</a>`) {
		t.Errorf("text link content wrong:\n%s", out)
	}
	if strings.Contains(out, "pb-friend-links__link--logo") {
		t.Errorf("text links must not carry --logo class:\n%s", out)
	}
	if strings.Contains(out, "<img") {
		t.Errorf("text links must not emit <img>:\n%s", out)
	}
}

func TestRenderLogoLinks(t *testing.T) {
	links := []Link{
		{Name: "Logo站", URL: "https://logo.example", Type: 1, Logo: "https://cdn.example/logo.png"},
	}
	out := render(t, links, nil)

	if !strings.Contains(out, `class="pb-friend-links__link pb-friend-links__link--logo"`) {
		t.Errorf("logo link missing --logo class:\n%s", out)
	}
	if !strings.Contains(out, `<img class="pb-friend-link-logo" src="https://cdn.example/logo.png" alt="Logo站" decoding="async" loading="lazy">`) {
		t.Errorf("logo img markup wrong:\n%s", out)
	}
	if !strings.Contains(out, `title="Logo站"`) {
		t.Errorf("logo link with name must carry title:\n%s", out)
	}
}

func TestRenderLogoWithoutNameOmitsTitle(t *testing.T) {
	// A type-1 link with a logo but no name passes the filter (link_type==1 &&
	// logo!=""), but the title is omitted because link_name is empty; the img
	// alt is rendered empty.
	links := []Link{
		{Name: "", URL: "https://logo.example", Type: 1, Logo: "/logo.png"},
	}
	out := render(t, links, nil)

	if strings.Contains(out, `title=`) {
		t.Errorf("logo link without name must not emit title:\n%s", out)
	}
	if !strings.Contains(out, `alt=""`) {
		t.Errorf("logo link without name must emit empty alt:\n%s", out)
	}
}

// ---- render: negative examples (filter / empty / escaping) -----------------

func TestRenderFilter(t *testing.T) {
	links := []Link{
		{Name: "空URL被丢弃", URL: "", Type: 0},                                // dropped: empty url
		{Name: "图片链接缺logo", URL: "https://x", Type: 1, Logo: ""},           // dropped: type 1 without logo
		{Name: "", URL: "https://x", Type: 0},                              // dropped: text link without name
		{Name: "文字有效", URL: "https://ok.example", Type: 0},                 // kept
		{Name: "图片有效", URL: "https://ok.example", Type: 1, Logo: "/l.png"}, // kept
	}
	out := render(t, links, nil)

	if got := strings.Count(out, `<li class="pb-friend-links__item">`); got != 2 {
		t.Fatalf("kept item count = %d, want 2:\n%s", got, out)
	}
	if !strings.Contains(out, "文字有效") || !strings.Contains(out, "图片有效") {
		t.Errorf("kept links missing:\n%s", out)
	}
	if strings.Contains(out, "空URL被丢弃") || strings.Contains(out, "图片链接缺logo") {
		t.Errorf("dropped links rendered:\n%s", out)
	}
}

func TestRenderEmptyAndAllFiltered(t *testing.T) {
	// Empty list renders nothing.
	if out := render(t, nil, nil); out != "" {
		t.Fatalf("empty list must render nothing, got %q", out)
	}
	// Every link filtered out renders nothing.
	links := []Link{
		{Name: "a", URL: "", Type: 0},
		{Name: "b", URL: "https://x", Type: 1, Logo: ""},
		{Name: "", URL: "https://x", Type: 0},
	}
	if out := render(t, links, nil); out != "" {
		t.Fatalf("all-filtered list must render nothing, got %q", out)
	}
}

func TestRenderLogoResolution(t *testing.T) {
	links := []Link{
		{Name: "绝对", URL: "https://x", Type: 1, Logo: "https://cdn.example/a.png"},
		{Name: "协议相对", URL: "https://x", Type: 1, Logo: "//cdn.example/b.png"},
		{Name: "根路径", URL: "https://x", Type: 1, Logo: "/logo/c.png"},
		{Name: "裸路径", URL: "https://x", Type: 1, Logo: "upload/d.png"},
	}
	out := render(t, links, imageStub)

	for _, want := range []string{
		`src="https://cdn.example/a.png"`,        // absolute kept
		`src="//cdn.example/b.png"`,              // protocol-relative kept
		`src="/logo/c.png"`,                      // root path kept
		`src="https://img.example/upload/d.png"`, // bare path -> resolver
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}

	// nil resolver: bare path emitted unchanged (degraded fallback).
	outNil := render(t, []Link{{Name: "裸路径", URL: "https://x", Type: 1, Logo: "upload/d.png"}}, nil)
	if !strings.Contains(outNil, `src="upload/d.png"`) {
		t.Errorf("nil resolver must keep bare path unchanged:\n%s", outNil)
	}
}

func imageStub(logo string) string { return "https://img.example/" + logo }

func TestRenderEscapesXSS(t *testing.T) {
	links := []Link{
		{Name: `<script>alert('x')</script>`, URL: "javascript:alert(1)", Type: 0},
		{Name: "img", URL: "https://x", Type: 1, Logo: "javascript:alert(2)"},
	}
	out := render(t, links, nil)
	if strings.Contains(out, "<script>") {
		t.Errorf("name not escaped, raw <script> present:\n%s", out)
	}
	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: URL not neutralized:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("name not HTML-escaped:\n%s", out)
	}
}

func TestRenderWhitespaceTrim(t *testing.T) {
	// link_name / link_url / link_logo are trimmed before the filter and the
	// render (v11 `|trim`). A whitespace-only URL still drops the link.
	links := []Link{
		{Name: "  有空格  ", URL: "  https://x.example  ", Type: 0},
		{Name: "名字", URL: "   ", Type: 0},
	}
	out := render(t, links, nil)
	if !strings.Contains(out, `title="有空格"`) {
		t.Errorf("name not trimmed:\n%s", out)
	}
	if !strings.Contains(out, `href="https://x.example"`) {
		t.Errorf("url not trimmed:\n%s", out)
	}
	if got := strings.Count(out, `<li class="pb-friend-links__item">`); got != 1 {
		t.Fatalf("whitespace-only URL must be dropped; item count = %d, want 1:\n%s", got, out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	links := []Link{
		{Name: "甲", URL: "https://a.example", Type: 0},
		{Name: "乙", URL: "https://b.example", Type: 1, Logo: "/b.png"},
	}
	first := render(t, links, nil)
	for i := 0; i < 3; i++ {
		if got := render(t, links, nil); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	links := []Link{{Name: "示例", URL: "https://x.example", Type: 0}}
	out := render(t, links, nil)
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "mac_url(", "mac_link("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
