package emptystate

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// knownAll is a LangKnown resolver that reports every key known (the text is
// always the key's default Chinese), for data-lang emission tests.
func knownAll(string, string) bool { return true }

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "empty_state" {
		t.Fatalf("ID = %q, want empty_state", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_empty_state" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "list" || m.Kind != "empty" {
		t.Fatalf("Category/Kind = %q/%q, want list/empty", m.Category, m.Kind)
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	wantPageTypes := "home,list,detail,member,rank,gbook,play,special"
	if strings.Join(m.Context.PageTypes, ",") != wantPageTypes {
		t.Fatalf("PageTypes = %v, want %q", m.Context.PageTypes, wantPageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 9 {
		t.Fatalf("schema prop count = %d, want 9", len(s))
	}

	title := s["title"]
	if title.Type != "string" || title.Trait != "title" || title.Default != "暂无内容" {
		t.Fatalf("title schema = %+v", title)
	}
	if s["title_lang"].Type != "string" || s["title_lang"].Default != "" {
		t.Fatalf("title_lang schema = %+v", s["title_lang"])
	}
	if s["hint"].Type != "string" || s["hint"].Trait != "hint" {
		t.Fatalf("hint schema = %+v", s["hint"])
	}

	preset := s["preset"]
	if preset.Type != "enum" || preset.Trait != "empty_preset" {
		t.Fatalf("preset schema = %+v", preset)
	}
	if strings.Join(preset.Values, ",") != ",filter,member,compact,developing,maintain" {
		t.Fatalf("preset values = %v", preset.Values)
	}

	showArt := s["show_art"]
	if showArt.Type != "boolean" || showArt.Default != true {
		t.Fatalf("show_art schema = %+v", showArt)
	}
	if s["cta_text"].Type != "string" || s["cta_url"].Type != "string" {
		t.Fatalf("cta schema = %+v / %+v", s["cta_text"], s["cta_url"])
	}

	illustration := s["illustration"]
	if illustration.Type != "enum" || illustration.Trait != "illustration" {
		t.Fatalf("illustration schema = %+v", illustration)
	}
	if strings.Join(illustration.Values, ",") != "svg,image" || illustration.Default != "svg" {
		t.Fatalf("illustration values/default = %v / %v", illustration.Values, illustration.Default)
	}

	image := s["image"]
	if image.Type != "image" || image.Trait != "empty_image" {
		t.Fatalf("image schema = %+v", image)
	}

	// hint_lang / cta_text_lang are runtime i18n keys, not designer props, and
	// must not leak into the schema (they are absent from component.json).
	if _, ok := s["hint_lang"]; ok {
		t.Fatalf("schema must not declare hint_lang (runtime prop)")
	}
	if _, ok := s["cta_text_lang"]; ok {
		t.Fatalf("schema must not declare cta_text_lang (runtime prop)")
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefaultStructure(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `<div class="pb-empty-state" data-component="empty_state" role="status">`) {
		t.Fatalf("default render missing wrapper: %q", out)
	}
	if !strings.Contains(out, `<div class="pb-empty-state__art" aria-hidden="true">`) {
		t.Fatalf("default render missing art block: %q", out)
	}
	if !strings.Contains(out, `class="pb-empty-state__svg"`) {
		t.Fatalf("default render missing inline svg: %q", out)
	}
	if !strings.Contains(out, `<p class="pb-empty-state__title">暂无内容</p>`) {
		t.Fatalf("default render missing default title: %q", out)
	}
	// No hint/cta by default.
	if strings.Contains(out, `pb-empty-state__hint`) || strings.Contains(out, `pb-empty-state__cta`) {
		t.Fatalf("default render must not emit hint/cta: %q", out)
	}
}

func TestRenderZeroValuePropsFallBack(t *testing.T) {
	// A zero-value Props (title/hint/cta empty, ShowArt nil, illustration empty)
	// must fall back to the component.json defaults via the `|default` chain.
	out := render(t, Config{Props: Props{}, Context: Context{Path: "/"}})
	if !strings.Contains(out, `<p class="pb-empty-state__title">暂无内容</p>`) {
		t.Fatalf("zero-value props must default the title: %q", out)
	}
	if !strings.Contains(out, `class="pb-empty-state__svg"`) {
		t.Fatalf("zero-value illustration must default to svg: %q", out)
	}
	if !strings.Contains(out, `class="pb-empty-state__art"`) {
		t.Fatalf("zero-value show_art must default to on: %q", out)
	}
}

// ---- title i18n ------------------------------------------------------------

func TestRenderDefaultTitleLangFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.LangKnown = knownAll
	out := render(t, cfg)
	// title_lang empty + title still default → string_empty_default, and the
	// resolver reports the default Chinese → data-lang emitted.
	if !strings.Contains(out, `<p class="pb-empty-state__title" data-lang="string_empty_default">暂无内容</p>`) {
		t.Fatalf("default title must emit data-lang=string_empty_default: %q", out)
	}
}

func TestRenderTitleLangNoResolver(t *testing.T) {
	// A nil LangKnown means "no i18n dictionary": the fallback key is computed
	// but no data-lang is emitted (degraded, mirroring media_related_panel).
	out := render(t, DefaultConfig())
	if strings.Contains(out, `data-lang=`) {
		t.Fatalf("nil LangKnown must not emit data-lang: %q", out)
	}
}

func TestRenderCustomTitleKeepsEmptyLang(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "暂无符合条件的影片"
	cfg.Props.TitleLang = ""
	cfg.LangKnown = knownAll
	out := render(t, cfg)
	// The string_empty_default fallback only applies when the title is exactly
	// 暂无内容; a custom title with empty title_lang emits no data-lang.
	if strings.Contains(out, `data-lang=`) {
		t.Fatalf("custom title with empty title_lang must not emit data-lang: %q", out)
	}
	if !strings.Contains(out, `暂无符合条件的影片`) {
		t.Fatalf("custom title missing: %q", out)
	}
}

func TestRenderExplicitTitleLang(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "暂无内容"
	cfg.Props.TitleLang = "string_no_have"
	cfg.LangKnown = func(_, lang string) bool { return lang == "string_no_have" }
	out := render(t, cfg)
	if !strings.Contains(out, `data-lang="string_no_have"`) {
		t.Fatalf("explicit title_lang must emit data-lang: %q", out)
	}
}

func TestRenderUnknownTitleLangSuppressed(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "暂无内容"
	cfg.Props.TitleLang = "string_unknown"
	cfg.LangKnown = func(_, lang string) bool { return lang == "string_no_have" }
	out := render(t, cfg)
	if strings.Contains(out, `data-lang=`) {
		t.Fatalf("unknown title_lang must not emit data-lang: %q", out)
	}
}

// ---- art / illustration ----------------------------------------------------

func TestRenderShowArtFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowArt = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `pb-empty-state__art`) {
		t.Fatalf("show_art=false must not emit the art block: %q", out)
	}
	if !strings.Contains(out, `<p class="pb-empty-state__title">暂无内容</p>`) {
		t.Fatalf("title must still render with show_art=false: %q", out)
	}
}

func TestRenderPresetClass(t *testing.T) {
	for _, preset := range []string{"filter", "member", "compact", "developing", "maintain"} {
		cfg := DefaultConfig()
		cfg.Props.Preset = preset
		out := render(t, cfg)
		if !strings.Contains(out, `pb-empty-state--`+preset) {
			t.Fatalf("preset=%s must add the modifier class: %q", preset, out)
		}
	}
	// empty preset → no modifier class.
	out := render(t, DefaultConfig())
	if strings.Contains(out, `pb-empty-state--`) {
		t.Fatalf("empty preset must not add a modifier class: %q", out)
	}
}

func TestRenderPresetDevelopingImage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Preset = PresetDeveloping
	cfg.Context.PathTpl = "https://cdn.example.com/theme/"
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="pb-empty-state__img" src="https://cdn.example.com/theme/asset/img/ui/developing.webp" alt="" width="96" height="96" decoding="async">`) {
		t.Fatalf("developing preset must emit the developing image: %q", out)
	}
	if strings.Contains(out, `pb-empty-state__svg`) {
		t.Fatalf("developing preset must not emit the svg: %q", out)
	}
}

func TestRenderPresetMaintainImage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Preset = PresetMaintain
	cfg.Context.PathTpl = "/theme/"
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="pb-empty-state__img" src="/theme/asset/img/ui/maintain.webp"`) {
		t.Fatalf("maintain preset must emit the maintain image: %q", out)
	}
}

func TestRenderIllustrationImageFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Illustration = IllustrationImage
	cfg.Context.PathTpl = "/theme/"
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="pb-empty-state__img" src="/theme/asset/img/ui/empty.webp"`) {
		t.Fatalf("illustration=image without image must emit the empty image: %q", out)
	}
}

func TestRenderIllustrationRuntimeDefault(t *testing.T) {
	// pb_empty_illustration overrides the svg default when the prop is empty.
	cfg := DefaultConfig()
	cfg.Props.Illustration = ""
	cfg.Context.EmptyIllustration = IllustrationImage
	cfg.Context.PathTpl = "/theme/"
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="pb-empty-state__img" src="/theme/asset/img/ui/empty.webp"`) {
		t.Fatalf("pb_empty_illustration=image must switch to <img>: %q", out)
	}
}

func TestRenderImageOverridesPresetFallback(t *testing.T) {
	// preset=developing forces illustration=image; an explicit image overrides
	// the developing.webp fallback.
	cfg := DefaultConfig()
	cfg.Props.Preset = PresetDeveloping
	cfg.Props.Illustration = IllustrationImage
	cfg.Props.Image = "https://example.com/custom.png"
	out := render(t, cfg)
	if !strings.Contains(out, `src="https://example.com/custom.png"`) {
		t.Fatalf("an explicit image must override the preset fallback: %q", out)
	}
	if strings.Contains(out, `developing.webp`) {
		t.Fatalf("preset fallback must not apply when an image is set: %q", out)
	}
}

func TestRenderImageIgnoredWhenNotIllustrationImage(t *testing.T) {
	// v11 renders the <img> only when illustration resolves to "image"; an
	// image prop with the default svg illustration is ignored (the SVG is
	// shown). This is the exact template branch, locked down as a negative
	// case so a future "helpful" auto-switch does not change the semantics.
	cfg := DefaultConfig()
	cfg.Props.Image = "https://example.com/custom.png"
	out := render(t, cfg)
	if strings.Contains(out, `<img`) {
		t.Fatalf("image with illustration=svg must not emit <img>: %q", out)
	}
	if !strings.Contains(out, `class="pb-empty-state__svg"`) {
		t.Fatalf("image with illustration=svg must still emit the svg: %q", out)
	}
}

func TestRenderImageSrcResolution(t *testing.T) {
	pathTpl := "/theme/"
	cases := []struct {
		name  string
		image string
		want  string
		imgFn func(string) string
	}{
		{"http absolute", "http://a/b.png", "http://a/b.png", nil},
		{"https absolute", "https://a/b.png", "https://a/b.png", nil},
		{"protocol relative", "//a/b.png", "//a/b.png", nil},
		{"root relative", "/x.png", "/x.png", nil},
		{"asset prefix", "asset/foo.png", "/theme/asset/foo.png", nil},
		{"pb prefix", "page-builder-components/foo.png", "/theme/page-builder-components/foo.png", nil},
		{"mac_url_img", "uploads/foo.png", "https://img.example.com/uploads/foo.png",
			func(s string) string { return "https://img.example.com/" + s }},
		{"no resolver", "uploads/foo.png", "uploads/foo.png", nil},
	}
	for _, c := range cases {
		cfg := DefaultConfig()
		cfg.Props.Illustration = IllustrationImage
		cfg.Props.Image = c.image
		cfg.Context.PathTpl = pathTpl
		cfg.ImgURL = c.imgFn
		out := render(t, cfg)
		if !strings.Contains(out, `src="`+c.want+`"`) {
			t.Fatalf("%s: image src = %q, want %q", c.name, out, c.want)
		}
	}
}

func TestRenderImageTrimmed(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Illustration = IllustrationImage
	cfg.Props.Image = "  /x.png  "
	out := render(t, cfg)
	if !strings.Contains(out, `src="/x.png"`) {
		t.Fatalf("image must be trimmed: %q", out)
	}
}

// ---- hint / cta ------------------------------------------------------------

func TestRenderHint(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Hint = "试试调整筛选条件"
	cfg.Props.HintLang = "pb_list_empty_hint"
	cfg.LangKnown = knownAll
	out := render(t, cfg)
	if !strings.Contains(out, `<p class="pb-empty-state__hint" data-lang="pb_list_empty_hint">试试调整筛选条件</p>`) {
		t.Fatalf("hint render missing: %q", out)
	}
}

func TestRenderCTA(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.CtaText = "去看看"
	cfg.Props.CtaTextLang = "pb_list_empty_cta"
	cfg.Props.CtaURL = "/vod/index"
	cfg.LangKnown = knownAll
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="pb-empty-state__cta" href="/vod/index" data-lang="pb_list_empty_cta">去看看</a>`) {
		t.Fatalf("cta render missing: %q", out)
	}
}

func TestRenderCTAURLDefaults(t *testing.T) {
	// cta_url empty → maccms.path → "/".
	cfg := DefaultConfig()
	cfg.Props.CtaText = "返回"
	out := render(t, cfg)
	if !strings.Contains(out, `<a class="pb-empty-state__cta" href="/">返回</a>`) {
		t.Fatalf("cta_url must default to /: %q", out)
	}

	// maccms.path provided → used as the cta_url default.
	cfg = DefaultConfig()
	cfg.Props.CtaText = "返回"
	cfg.Context.Path = "/zh-Hans"
	out = render(t, cfg)
	if !strings.Contains(out, `<a class="pb-empty-state__cta" href="/zh-Hans">返回</a>`) {
		t.Fatalf("cta_url must default to maccms.path: %q", out)
	}
}

// ---- escaping (negative cases) ---------------------------------------------

func TestRenderEscapesText(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = `<script>alert('x')</script>`
	cfg.Props.Hint = `<b>bold</b>`
	cfg.Props.CtaText = `<img src=x onerror=alert(1)>`
	cfg.LangKnown = knownAll
	out := render(t, cfg)
	if strings.Contains(out, "<script>") || strings.Contains(out, "<b>") || strings.Contains(out, "<img") {
		t.Fatalf("text props not escaped: %q", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("title not HTML-escaped: %q", out)
	}
}

func TestRenderEscapesAttributes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Title = "暂无内容"
	cfg.Props.TitleLang = `x" onmouseover="y`
	cfg.LangKnown = func(_, lang string) bool { return lang == `x" onmouseover="y` }
	out := render(t, cfg)
	if strings.Contains(out, `onmouseover="`) {
		t.Fatalf("title_lang not attribute-escaped: %q", out)
	}
	if !strings.Contains(out, "&#34;") {
		t.Fatalf("title_lang quotes not escaped: %q", out)
	}
}

func TestRenderSanitizesUnsafeURLs(t *testing.T) {
	// cta_url javascript: scheme is rejected by html/template's URL filter.
	cfg := DefaultConfig()
	cfg.Props.CtaText = "点我"
	cfg.Props.CtaURL = "javascript:alert(1)"
	out := render(t, cfg)
	if strings.Contains(out, "javascript:") {
		t.Fatalf("cta_url javascript: scheme not sanitized: %q", out)
	}

	// image javascript: scheme is rejected too.
	cfg = DefaultConfig()
	cfg.Props.Illustration = IllustrationImage
	cfg.Props.Image = "javascript:alert(1)"
	out = render(t, cfg)
	if strings.Contains(out, "javascript:") {
		t.Fatalf("image javascript: scheme not sanitized: %q", out)
	}
}

// ---- validation ------------------------------------------------------------

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		p    Props
		ok   bool
	}{
		{"defaults", DefaultProps(), true},
		{"zero unset", Props{}, true},
		{"preset empty", Props{Preset: ""}, true},
		{"preset filter", Props{Preset: "filter"}, true},
		{"preset member", Props{Preset: "member"}, true},
		{"preset compact", Props{Preset: "compact"}, true},
		{"preset developing", Props{Preset: "developing"}, true},
		{"preset maintain", Props{Preset: "maintain"}, true},
		{"preset unknown", Props{Preset: "banana"}, false},
		{"illustration empty", Props{Illustration: ""}, true},
		{"illustration svg", Props{Illustration: "svg"}, true},
		{"illustration image", Props{Illustration: "image"}, true},
		{"illustration unknown", Props{Illustration: "icon"}, false},
	}
	for _, c := range cases {
		err := c.p.Validate()
		if c.ok && err != nil {
			t.Fatalf("%s: unexpected error %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("%s: expected error, got nil", c.name)
		}
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Hint = "hint"
	cfg.Props.CtaText = "cta"
	cfg.LangKnown = knownAll
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Hint = "hint"
	cfg.Props.CtaText = "cta"
	cfg.LangKnown = knownAll
	out := render(t, cfg)
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_", "pb_empty_illustration"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q: %q", forbidden, out)
		}
	}
}
